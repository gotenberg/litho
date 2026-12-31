package office

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// MaxPackageEntries caps the entries of an OpenDocument package at 65,536. A
// document holds a few dozen, one with many images a few hundred. Anti-DoS
// guard, not spec-mandated: APPNOTE.TXT allows 2^64 in ZIP64, and every
// entry costs a central directory record read up front.
const MaxPackageEntries = 1 << 16

const (
	// directoryByteCost is what the reader and a package's tables hold of a
	// byte of the central directory: about 250 bytes for an entry, whose
	// record takes at least 47 (APPNOTE.TXT, 4.3.12).
	directoryByteCost = 6
	// freeDirectory is the bytes of a central directory that are not charged:
	// those of about a thousand entries, more than a document holds.
	freeDirectory = 1 << 16
)

// OpenZip reads the central directory of the zip archive src holds, whose
// entries take memory before any of them is read: past [freeDirectory] bytes
// they are charged to mem as they are read, until the conversion ends. It
// fails with [ErrMalformed] for what is no zip archive, and with mem's refusal.
func OpenZip(mem *limits.Budget, src io.ReaderAt, size int64) (*zip.Reader, error) {
	dir := &directoryReader{src: src, mem: mem, free: freeDirectory}
	zr, err := zip.NewReader(dir, size)
	if limits.Stops(err) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: not a zip package: %w", ErrMalformed, err)
	}
	dir.open = true
	return zr, nil
}

// directoryReader is the archive [OpenZip] opens. Once open, the entries of
// the archive are read through it, at no charge.
type directoryReader struct {
	src  io.ReaderAt
	mem  *limits.Budget
	free int
	open bool
}

func (d *directoryReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := d.src.ReadAt(p, off)
	if d.open {
		return n, err
	}
	charged := max(n-d.free, 0)
	d.free = max(d.free-n, 0)
	if refused := d.mem.ChargeUnits(int64(charged), directoryByteCost, "the entries of a package"); refused != nil {
		return 0, refused
	}
	return n, err
}

// EntryRoom returns how many bytes one entry of a package may inflate to,
// read whole or as it inflates: [models.Limits.MaxConvertMemoryBytes], for
// a document's parts hold most of their bytes in what the conversion keeps
// of them, and the bound litho puts on one decoded PDF stream without a
// budget. A deflate stream inflates up to about a thousand times its size,
// and the comments and white space of a part cost nothing but time.
func EntryRoom(mem *limits.Budget) int64 {
	if mem == nil {
		return limits.DefaultMaxStreamBytes
	}
	return mem.Limits().MaxConvertMemoryBytes
}

// EntryTooLarge refuses the conversion for the package entry name, which
// inflates past [EntryRoom].
func EntryTooLarge(mem *limits.Budget, name string) error {
	return mem.Refuse(fmt.Errorf("%w: inflating the package entry %s would pass the limit of %d bytes", limits.ErrMemoryBudget, warn.Shown(name), EntryRoom(mem)))
}

// ReadEntry reads rc, the package entry name of compressed bytes, whole; size
// is what its header declares, 0 for unknown, a hint alone. The bytes are
// charged to the memory budget as they are read, which bounds what the entry
// adds: past the bytes mem has left, or past compressed when that is more, it
// refuses the conversion. The charge is given back on return, for the caller to
// charge what it keeps of them. It returns ctx's error when ctx ends first.
//
// A deflate stream inflates to about 1,032 times its size at most, and a real
// entry can come close: a drawing of one repeated record does. No ratio is
// refused for itself.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf109137.docx: word/media/image1.emf, a
//     drawing of 1.3 MB, is stored in 1,601 bytes.
func ReadEntry(ctx context.Context, mem *limits.Budget, rc io.Reader, name string, compressed, size uint64) ([]byte, error) {
	data, held, err := HoldEntry(ctx, mem, rc, name, compressed, size)
	mem.Release(held)
	return data, err
}

// maxDeflateRatio is the most bytes a byte of a deflate stream inflates to,
// rounded up: a match of 258 bytes takes two bits (RFC 1951, 3.2).
const maxDeflateRatio = 1032

// HoldEntry is [ReadEntry] for a caller that keeps the bytes: their charge,
// held, is the caller's to give back.
func HoldEntry(ctx context.Context, mem *limits.Budget, rc io.Reader, name string, compressed, size uint64) (data []byte, held int64, err error) {
	return Hold(ctx, mem, rc, "the package entry "+warn.Shown(name), compressed, size)
}

// Hold reads r whole as [HoldEntry] does, what naming its bytes in a refusal.
func Hold(ctx context.Context, mem *limits.Budget, r io.Reader, what string, stored, size uint64) (data []byte, held int64, err error) {
	defer func() {
		if err != nil {
			mem.Release(held)
			data, held = nil, 0
		}
	}()
	least := int64(min(stored, limits.DefaultMaxStreamBytes)) //nolint:gosec // fits int64: at most DefaultMaxStreamBytes
	left := max(EntryRoom(mem)-mem.Held(), 0)
	charged := left >= least
	grow := func(n int64) error {
		if !charged {
			// Nothing past the bytes of the source that holds them, which are
			// charged.
			if n > least {
				return mem.Refuse(fmt.Errorf("%w: holding %s would pass the limit of %d bytes", limits.ErrMemoryBudget, what, EntryRoom(mem)))
			}
			return nil
		}
		if mem == nil && n > left {
			return fmt.Errorf("%w: %s takes more than %d bytes", limits.ErrInputTooLarge, what, left)
		}
		if err := mem.Charge(n-held, what); err != nil {
			return err
		}
		held = n
		return nil
	}
	room := max(left, least)
	n := min(int64(min(size, uint64(room))), least*maxDeflateRatio) //nolint:gosec // fits: room is at least 0, and least under 2^28
	n = min(max(n, bytes.MinRead), room)
	if err := grow(n); err != nil {
		return nil, held, err
	}
	// One byte more than was declared tells the end without a larger buffer.
	data = make([]byte, 0, n+1)
	for {
		if err := ctx.Err(); err != nil {
			return nil, held, err
		}
		k, err := r.Read(data[len(data):cap(data)])
		data = data[:len(data)+k]
		// io.EOF alone ends the data: a failed read may wrap it.
		if err == io.EOF && int64(len(data)) <= n {
			return data, held, nil
		}
		if err != nil && err != io.EOF {
			return nil, held, err
		}
		if len(data) == cap(data) {
			if charged && mem != nil {
				room = EntryRoom(mem) - mem.Held() + held // others may have given back memory
			}
			n = min(max(2*n, 1), max(room, n+1))
			if err := grow(n); err != nil {
				return nil, held, err
			}
			data = append(make([]byte, 0, n+1), data...)
			if err != nil {
				return data, held, nil
			}
		}
	}
}

// minPaddedPart and paddedShare bound what [PaddedPart] reports: a part of at
// least minPaddedPart inflated bytes whose tree is charged at most one byte in
// paddedShare of them.
const (
	minPaddedPart = 1 << 20
	paddedShare   = 16
)

// PaddedPart reports whether a part of n inflated bytes is mostly white space,
// comments and markup its tree, whose charge h holds, keeps nothing of. A package
// keeps the tree of such a part, for one that names it many times would inflate
// it as many times: a thousandth of its bytes is enough to store it. A nil h is
// a part that left no tree.
func PaddedPart(n int64, h *TreeHold) bool {
	return n >= minPaddedPart && (h == nil || h.held <= n/paddedShare)
}

// passedExtensions are the extensions of the parts a package conversion
// does not parse as a document: pictures, written as they are or decoded
// within the picture caps, embedded fonts, embedded objects and media.
// Every other part counts as parsed ([ParsedPart]). A binary workbook names
// its own parts as embedded objects are named (.bin), so those count when their
// bytes show what they are ([ParsedBytes.Add]).
var passedExtensions = map[string]bool{
	"jpg": true, "jpeg": true, "jpe": true, "jfif": true, "png": true, "gif": true, "bmp": true,
	"dib": true, "tif": true, "tiff": true, "emf": true, "wmf": true, "emz": true, "wmz": true,
	"wdp": true, "jxr": true, "hdp": true, "webp": true, "ico": true, "pcx": true, "pict": true,
	"odttf": true, "ttf": true, "otf": true, "fntdata": true, "bin": true, "ole": true,
	"mp3": true, "mp4": true, "m4a": true, "wav": true, "wma": true, "wmv": true, "avi": true, "mov": true,
	"ttc": true, "otc": true, "woff": true, "woff2": true,
	"m4v": true, "ogg": true, "oga": true, "ogv": true, "opus": true, "webm": true,
}

// ParsedPart reports whether the package entry name is one a conversion
// parses as a part of the document (XML, relationships, VML, text), as
// opposed to a picture, a font, an embedded object or a medium it reads
// as a file.
func ParsedPart(name string) bool {
	ext := path.Ext(name)
	if ext == "" {
		return true
	}
	return !passedExtensions[strings.ToLower(ext[1:])]
}

// CheckWholeSource fails with [limits.ErrInputTooLarge] when a source of
// size bytes that is no zip package, and so is read and parsed whole (a
// compound file, a flat XML document), passes maxBytes; zero or less checks
// nothing.
func CheckWholeSource(size, maxBytes int64) error {
	if maxBytes > 0 && size > maxBytes {
		return limits.SourceTooLong(maxBytes)
	}
	return nil
}

// CheckParsedBytes fails with [limits.ErrInputTooLarge] when the
// compressed bytes of the parsed entries of files ([ParsedPart]), as the
// package's central directory states them, pass maxBytes; zero or less
// checks nothing. A directory that states more than its entries hold is
// refused for what it states, as a reader of those entries would fail.
func CheckParsedBytes(files []*zip.File, maxBytes int64) error {
	_, err := CountParsedBytes(files, maxBytes)
	return err
}

// ParsedBytes counts the compressed bytes of the parts a conversion parses
// against a cap. The zero value has none.
type ParsedBytes struct {
	max int64
	sum uint64
}

// CountParsedBytes returns the count [CheckParsedBytes] checks, and fails as
// it does. A package whose format parses parts of other names adds each as it
// meets it ([ParsedBytes.Add]).
func CountParsedBytes(files []*zip.File, maxBytes int64) (ParsedBytes, error) {
	p := ParsedBytes{max: maxBytes}
	for _, f := range files {
		if ParsedPart(f.Name) {
			if err := p.Add(f.CompressedSize64); err != nil {
				return p, err
			}
		}
	}
	return p, nil
}

// Add counts a part of n compressed bytes. It fails with
// [limits.ErrInputTooLarge] past the cap.
func (p *ParsedBytes) Add(n uint64) error {
	if p.max <= 0 {
		return nil
	}
	// Compared before the sum, which a ZIP64 size would wrap around.
	if n > uint64(p.max)-p.sum {
		return limits.InputPast(p.max, fmt.Errorf("%w: the parts the conversion parses take more than %d bytes", limits.ErrInputTooLarge, p.max))
	}
	p.sum += n
	return nil
}
