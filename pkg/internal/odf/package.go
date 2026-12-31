package odf

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/offcrypto"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// encryptedPackage is the entry of LibreOffice's whole-package encryption
// (ODF 1.4 extended mode, LibreOffice 24.2 and later): one encrypted
// entry holding the zip archive of the document, beside the mimetype and
// a manifest that describes it alone.
const encryptedPackage = "encrypted-package"

// Options configure [Open]. The zero value opens a document stored in the
// clear.
type Options struct {
	// Password opens the encrypted entries of a package (ODF 1.3, Part 2,
	// 3.4). Empty, an encrypted entry fails with office.ErrEncrypted; a
	// wrong password fails alike. A flat document is never encrypted and
	// ignores it.
	Password string
	// MaxParsed caps the compressed bytes of the entries a conversion
	// parses (office.CheckParsedBytes), zero for no cap.
	MaxParsed int64
}

// The media types of the ODF documents (ODF 1.3, Part 2, 3.3 and Part 3,
// Appendix C).
const (
	MimeText                 = "application/vnd.oasis.opendocument.text"
	MimeTextTemplate         = "application/vnd.oasis.opendocument.text-template"
	MimeSpreadsheet          = "application/vnd.oasis.opendocument.spreadsheet"
	MimePresentation         = "application/vnd.oasis.opendocument.presentation"
	MimeTextMaster           = "application/vnd.oasis.opendocument.text-master"
	MimeTextWeb              = "application/vnd.oasis.opendocument.text-web"
	MimeSpreadsheetTemplate  = "application/vnd.oasis.opendocument.spreadsheet-template"
	MimePresentationTemplate = "application/vnd.oasis.opendocument.presentation-template"
	MimeGraphics             = "application/vnd.oasis.opendocument.graphics"
	MimeGraphicsTemplate     = "application/vnd.oasis.opendocument.graphics-template"
)

// ManifestEntry is one manifest:file-entry of META-INF/manifest.xml (ODF
// 1.3, Part 2, 4.3).
type ManifestEntry struct {
	// FullPath is the entry's path in the package, "/" for the package
	// itself.
	FullPath string
	// MediaType is its media type, "" when the manifest gives none.
	MediaType string
	// Version is the ODF version of a document entry.
	Version string
	// Size is the uncompressed size of an encrypted entry, 0 when absent.
	Size int64
	// Encryption holds the entry's manifest:encryption-data, nil for an
	// entry stored in the clear.
	Encryption *EncryptionData
}

// EncryptionData is the manifest:encryption-data of an encrypted entry
// (ODF 1.3, Part 2, 4.8 to 4.12), each value as the manifest spells it:
// base64 for the binary ones, decimal for the numbers, "" when absent.
// It is what a decryptor needs to open the entry with a password; the
// decryptor decodes and checks the values.
type EncryptionData struct {
	// ChecksumType and Checksum are manifest:checksum-type and
	// manifest:checksum: the digest of the start of the decrypted entry.
	ChecksumType, Checksum string
	// AlgorithmName and InitialisationVector are manifest:algorithm's
	// manifest:algorithm-name and manifest:initialisation-vector (4.9).
	AlgorithmName, InitialisationVector string
	// StartKeyGenerationName and StartKeySize are
	// manifest:start-key-generation's manifest:start-key-generation-name
	// and manifest:key-size (4.11).
	StartKeyGenerationName, StartKeySize string
	// KeyDerivationName, KeySize, IterationCount and Salt are
	// manifest:key-derivation's attributes (4.10).
	KeyDerivationName, KeySize, IterationCount, Salt string
	// Argon2Iterations, Argon2Memory and Argon2Lanes are the Argon2id
	// parameters of manifest:key-derivation: loext:argon2-iterations,
	// argon2-memory and argon2-lanes as LibreOffice 24.2 and later writes
	// them, or their manifest: namespace spelling.
	Argon2Iterations, Argon2Memory, Argon2Lanes string
	// Size is the file entry's manifest:size, the entry's size before
	// encryption.
	Size string
}

// Package is an opened ODF document: a zip package or a flat XML document
// (ODF 1.3, Part 2, 3, and Part 3, 2.1.2). It is safe for concurrent use.
type Package struct {
	// MimeType is the document's media type: the mimetype entry, else the
	// manifest's root entry, else the flat document's office:mimetype.
	MimeType string
	// Flat reports a single XML document: Content, Styles, Meta and
	// Settings are then its one root, office:document.
	Flat bool
	// Manifest lists META-INF/manifest.xml's entries in order; empty for
	// a flat document.
	Manifest []ManifestEntry
	// Content, Styles, Meta and Settings are the roots of content.xml,
	// styles.xml, meta.xml and settings.xml (ODF 1.3, Part 3, 3.1), nil
	// for a document the package does not hold.
	Content, Styles, Meta, Settings *Element

	// content is what the tree of Content holds of the memory budget,
	// given back by [Package.DropContent].
	content *office.TreeHold

	files    map[string]*zip.File
	enc      map[string]*EncryptionData
	password string
	mu       sync.Mutex
	// parsed holds what each entry that is not parsed again was parsed into:
	// a padded one ([office.PaddedPart]) and a malformed one.
	parsed map[string]parsedEntry
	// charts holds the charts [ParseChart] was asked for twice, by their
	// directory, and those it was asked for once, nil.
	charts map[string]*chart.Chart
	// mediaTypes holds the media types of Manifest, by the entry's name.
	mediaTypes map[string]string
}

// parsedEntry is what an entry was parsed into.
type parsedEntry struct {
	root *Element
	err  error
}

// zipMagic starts a zip archive's first local file header.
var zipMagic = []byte("PK\x03\x04")

// Open reads the ODF document data: a zip package (told by its first
// bytes), else a flat XML document. A package needs content.xml; a flat
// document an office:document root.
//
// The encrypted entries of a package (ODF 1.3, Part 2, 3.4: every entry
// whose manifest entry holds a manifest:encryption-data) are decrypted
// with opts.Password through offcrypto when they are read: content.xml,
// styles.xml, meta.xml and settings.xml by Open, the others by
// [Package.ReadFile]. A package LibreOffice encrypted whole, its one
// encrypted-package entry holding the document's zip archive, is
// decrypted and opened in its place.
//
// It fails with office.ErrMalformed for anything else, office.ErrEncrypted
// when opts.Password is empty or does not open an encrypted entry Open
// reads, limits.ErrInputTooLarge past the caps, and ctx's error when ctx
// ends first.
func Open(ctx context.Context, data []byte, opts Options) (*Package, error) {
	return OpenSource(ctx, office.NewSource(data), opts)
}

// OpenSource opens the ODF document src holds, as [Open] opens data,
// reading a package where it lies: in memory or in its temp file. A flat
// document is read whole.
func OpenSource(ctx context.Context, src *office.Source, opts Options) (*Package, error) {
	if bytes.HasPrefix(src.Head(len(zipMagic)), zipMagic) {
		return openZip(ctx, src, opts, true)
	}
	if err := office.CheckWholeSource(src.Size(), opts.MaxParsed); err != nil {
		return nil, err
	}
	data, err := src.Bytes(ctx)
	if err != nil {
		return nil, err
	}
	return openFlat(ctx, data)
}

// openFlat parses a flat XML document (ODF 1.3, Part 3, 2.1.2).
func openFlat(ctx context.Context, data []byte) (*Package, error) {
	root, hold, err := parseXML(ctx, office.NewTokenReader(bytes.NewReader(data), limits.BudgetFrom(ctx)))
	if err != nil {
		return nil, err
	}
	if !root.Is(NSOffice, "document") {
		return nil, fmt.Errorf("%w: the root element is not office:document", office.ErrMalformed)
	}
	return &Package{
		MimeType: root.A(NSOffice, "mimetype"),
		Flat:     true,
		Content:  root, Styles: root, Meta: root, Settings: root,
		content: hold,
	}, nil
}

// openZip reads a zip package (ODF 1.3, Part 2, 3). outer allows the
// whole-package encryption: the package it decrypts is opened with outer
// false, so an encrypted package nests once at most.
func openZip(ctx context.Context, src *office.Source, opts Options, outer bool) (*Package, error) {
	password := opts.Password
	zr, err := zip.NewReader(src, src.Size())
	if err != nil {
		return nil, fmt.Errorf("%w: reading the zip archive: %w", office.ErrMalformed, err)
	}
	if len(zr.File) > office.MaxPackageEntries {
		return nil, fmt.Errorf("%w: more than %d package entries", limits.ErrInputTooLarge, office.MaxPackageEntries)
	}
	if err := office.CheckParsedBytes(zr.File, opts.MaxParsed); err != nil {
		return nil, err
	}
	p := &Package{files: make(map[string]*zip.File, len(zr.File)), enc: map[string]*EncryptionData{}, mediaTypes: map[string]string{}, password: password}
	for _, f := range zr.File {
		name := strings.TrimPrefix(path.Clean("/"+f.Name), "/")
		if _, dup := p.files[name]; !dup {
			p.files[name] = f
		}
	}
	if mt, err := p.readRaw(ctx, "mimetype"); err == nil {
		p.MimeType = strings.TrimSpace(string(mt))
	} else if !errors.Is(err, errNoEntry) {
		return nil, err
	}
	if m, err := p.readRaw(ctx, "META-INF/manifest.xml"); err == nil {
		if err := p.parseManifest(ctx, m); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, errNoEntry) {
		return nil, err
	}
	if p.enc[encryptedPackage] != nil && !p.Has("content.xml") {
		if !outer {
			return nil, fmt.Errorf("%w: an encrypted package inside an encrypted package", office.ErrMalformed)
		}
		inner, err := p.ReadFile(ctx, encryptedPackage)
		if err != nil {
			return nil, err
		}
		// The decrypted archive is held as long as the package it opens.
		if err := limits.BudgetFrom(ctx).ChargeUnits(int64(len(inner)), 1, "the decrypted package"); err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(inner, zipMagic) {
			return nil, fmt.Errorf("%w: the encrypted package is not a zip archive", office.ErrMalformed)
		}
		q, err := openZip(ctx, office.NewSource(inner), Options{Password: password, MaxParsed: opts.MaxParsed}, false)
		if err != nil {
			return nil, fmt.Errorf("opening the encrypted package: %w", err)
		}
		if q.MimeType == "" {
			q.MimeType = p.MimeType
		}
		return q, nil
	}
	for _, d := range []struct {
		name string
		dst  **Element
		hold **office.TreeHold
		need bool
	}{
		{"content.xml", &p.Content, &p.content, true},
		{"styles.xml", &p.Styles, nil, false},
		{"meta.xml", &p.Meta, nil, false},
		{"settings.xml", &p.Settings, nil, false},
	} {
		if err := p.parseEntry(ctx, d.name, d.dst, d.hold, d.need); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// parseEntry parses the XML document of the entry name into dst, and what
// its tree holds of the memory budget into hold when hold is not nil,
// failing when need is set and the package does not hold it.
func (p *Package) parseEntry(ctx context.Context, name string, dst **Element, hold **office.TreeHold, need bool) error {
	el, h, err := p.parseFile(ctx, name)
	if errors.Is(err, errNoEntry) {
		if need {
			return fmt.Errorf("%w: the package has no %s", office.ErrMalformed, warn.Shown(name))
		}
		return nil
	}
	if err != nil {
		return err
	}
	*dst = el
	if hold != nil {
		*hold = h
	}
	return nil
}

// DropContent empties el, an element of the tree of Content, of its
// attributes and its content, and gives back to the memory budget what
// the tree no longer needs, as an [office.TreeHold] does: the content's
// nodes, never the bytes of the strings, which the caller may keep. The
// caller holds no element of the content, nor anything that keeps one
// alive: the content is garbage once el lets it go.
func (p *Package) DropContent(el *Element) {
	if el == nil {
		return
	}
	var cost, cover int64
	stack := append([]*Element(nil), el.Children...)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		c, v := e.charge()
		cost, cover = cost+c, cover+v
		stack = append(stack, e.Children...)
	}
	el.Attr, el.Children = nil, nil
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.content != nil {
		p.content.Drop(cost, cover)
	}
}

// ParseFile parses the XML document of the entry name as [ParseXML] does.
// An entry stored in the clear is parsed as it inflates, one token at a
// time, so no copy of it is held; an
// encrypted one is decrypted whole first, since its checksum covers the
// whole entry (ODF 1.3, Part 2, 4.8.1). It fails as [Package.ReadFile] and
// [ParseXML] do, the parse errors naming the entry.
func (p *Package) ParseFile(ctx context.Context, name string) (*Element, error) {
	el, _, err := p.parseFile(ctx, name)
	return el, err
}

// parseFile is [Package.ParseFile], returning what the tree holds of the
// memory budget.
func (p *Package) parseFile(ctx context.Context, name string) (*Element, *office.TreeHold, error) {
	name = cleanName(name)
	p.mu.Lock()
	kept, ok := p.parsed[name]
	p.mu.Unlock()
	if ok {
		return kept.root, new(office.TreeHold), kept.err
	}
	var in *office.TokenReader
	read := func() int64 { return 0 }
	if ed := p.enc[name]; ed != nil {
		data, err := p.readEncrypted(ctx, name, ed)
		if err != nil {
			return nil, nil, err
		}
		// The decrypted entry is held while it is parsed.
		mem := limits.BudgetFrom(ctx)
		if err := mem.ChargeUnits(int64(len(data)), 1, "decrypted package parts"); err != nil {
			return nil, nil, fmt.Errorf("reading %s: %w", warn.Shown(name), err)
		}
		defer mem.Release(int64(len(data)))
		in = office.NewTokenReader(bytes.NewReader(data), limits.BudgetFrom(ctx))
	} else {
		rc, err := p.open(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = rc.Close() }() // a read-only zip entry reports nothing worth handling on close
		in = office.NewTokenReader(rc, limits.BudgetFrom(ctx))
		read = rc.Inflated
	}
	el, hold, err := parseXML(ctx, in)
	if err != nil {
		err = fmt.Errorf("parsing %s: %w", warn.Shown(name), err)
		// Kept whatever the entry's size: a document that names a malformed
		// object many times asks for it again each time. A cancellation says
		// nothing about the entry.
		if errors.Is(err, office.ErrMalformed) && ctx.Err() == nil {
			p.keep(name, nil, err)
		}
		return nil, nil, err
	}
	if office.PaddedPart(read(), hold) {
		p.keep(name, el, nil)
		hold = new(office.TreeHold) // kept as long as the package
	}
	return el, hold, nil
}

// keep keeps what the entry name was parsed into.
func (p *Package) keep(name string, root *Element, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.parsed == nil {
		p.parsed = map[string]parsedEntry{}
	}
	p.parsed[name] = parsedEntry{root, err}
}

// errNoEntry reports a package entry that does not exist.
var errNoEntry = fmt.Errorf("%w: no such package entry", office.ErrMalformed)

// IsNotExist reports whether err is [Package.ReadFile]'s error for an
// entry the package does not hold.
func IsNotExist(err error) bool { return errors.Is(err, errNoEntry) }

// Has reports whether the package holds the entry name.
func (p *Package) Has(name string) bool {
	_, ok := p.files[cleanName(name)]
	return ok
}

// cleanName returns the package path of an entry reference, relative to
// the package root: "./Pictures/a.png" and "/Pictures/a.png" are
// "Pictures/a.png" (ODF 1.3, Part 2, 3.7, IRIs relative to the package).
func cleanName(name string) string {
	return strings.TrimPrefix(path.Clean("/"+name), "/")
}

// Encryption returns the encryption data of the entry name, nil for an
// entry stored in the clear.
func (p *Package) Encryption(name string) *EncryptionData {
	return p.enc[cleanName(name)]
}

// ReadFile returns the uncompressed bytes of the entry name, decrypted
// with [Options.Password] when the manifest marks it encrypted. It fails
// with an error [IsNotExist] reports for an entry the package does not
// hold; office.ErrEncrypted for an encrypted one when the password is
// empty or does not open it; limits.ErrInputTooLarge past what ctx's
// memory budget has left ([office.ReadEntry]); and ctx's error when ctx
// ends first.
func (p *Package) ReadFile(ctx context.Context, name string) ([]byte, error) {
	name = cleanName(name)
	if ed := p.enc[name]; ed != nil {
		return p.readEncrypted(ctx, name, ed)
	}
	return p.readRaw(ctx, name)
}

// readEncrypted decrypts the entry name (ODF 1.3, Part 2, 3.4): its
// stored bytes, which the archive holds STORED (3.4.1), go to offcrypto
// with the manifest's parameters.
func (p *Package) readEncrypted(ctx context.Context, name string, ed *EncryptionData) ([]byte, error) {
	if p.password == "" {
		return nil, fmt.Errorf("%w: the package entry %s is encrypted and no password was given", office.ErrEncrypted, warn.Shown(name))
	}
	f := p.files[name]
	if f == nil {
		return nil, fmt.Errorf("%w: %s", errNoEntry, warn.Shown(name))
	}
	if f.Method != zip.Store {
		return nil, fmt.Errorf("%w: the encrypted package entry %s is compressed, not STORED", office.ErrMalformed, warn.Shown(name))
	}
	rc, err := f.OpenRaw()
	if err != nil {
		return nil, fmt.Errorf("%w: opening the package entry %s: %w", office.ErrMalformed, warn.Shown(name), err)
	}
	stored, err := office.ReadEntry(ctx, limits.BudgetFrom(ctx), rc, name, f.CompressedSize64, f.CompressedSize64)
	if limits.Stops(err) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: reading the package entry %s: %w", office.ErrMalformed, warn.Shown(name), err)
	}
	data, err := offcrypto.OpenODFEntry(ctx, stored, ed.params(), p.password)
	if err != nil {
		return nil, fmt.Errorf("decrypting the package entry %s: %w", warn.Shown(name), err)
	}
	return data, nil
}

// readRaw reads the entry name as stored, decompressed.
func (p *Package) readRaw(ctx context.Context, name string) ([]byte, error) {
	rc, err := p.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }() // a read-only zip entry reports nothing worth handling on close
	data, err := office.ReadEntry(ctx, limits.BudgetFrom(ctx), rc, name, p.files[name].CompressedSize64, p.files[name].UncompressedSize64)
	if err != nil {
		return nil, err // the entry's errors name it already
	}
	return data, nil
}

// open opens the entry name for reading as it inflates, as
// [office.OpenEntry] does.
func (p *Package) open(ctx context.Context, name string) (*office.EntryReader, error) {
	f := p.files[name]
	if f == nil {
		return nil, fmt.Errorf("%w: %s", errNoEntry, warn.Shown(name))
	}
	return office.OpenEntry(ctx, f, name)
}

// parseManifest reads META-INF/manifest.xml (ODF 1.3, Part 2, 4).
func (p *Package) parseManifest(ctx context.Context, data []byte) error {
	root, err := ParseXML(ctx, data)
	if err != nil {
		return fmt.Errorf("parsing the manifest: %w", err)
	}
	if !root.Is(NSManifest, "manifest") {
		return fmt.Errorf("%w: the manifest's root is not manifest:manifest", office.ErrMalformed)
	}
	for _, fe := range root.All(NSManifest, "file-entry") {
		e := ManifestEntry{
			FullPath:  fe.A(NSManifest, "full-path"),
			MediaType: fe.A(NSManifest, "media-type"),
			Version:   fe.A(NSManifest, "version"),
		}
		if s, err := strconv.ParseInt(fe.A(NSManifest, "size"), 10, 64); err == nil && s > 0 {
			e.Size = s
		}
		if ed := fe.Child(NSManifest, "encryption-data"); ed != nil {
			e.Encryption = parseEncryption(fe, ed)
			if e.FullPath != "/" {
				p.enc[cleanName(e.FullPath)] = e.Encryption
			}
		}
		if e.FullPath == "/" && p.MimeType == "" {
			p.MimeType = e.MediaType
		}
		p.Manifest = append(p.Manifest, e)
		name := cleanName(e.FullPath)
		if _, listed := p.mediaTypes[name]; !listed {
			p.mediaTypes[name] = e.MediaType
		}
	}
	return nil
}

// parseEncryption reads a manifest:encryption-data element (ODF 1.3,
// Part 2, 4.8 to 4.12) of the file entry fe.
func parseEncryption(fe, ed *Element) *EncryptionData {
	argon := func(k *Element, local string) string {
		if v, ok := k.Lookup(NSLOExt, local); ok {
			return v
		}
		return k.A(NSManifest, local)
	}
	d := &EncryptionData{
		ChecksumType: ed.A(NSManifest, "checksum-type"),
		Checksum:     ed.A(NSManifest, "checksum"),
		Size:         fe.A(NSManifest, "size"),
	}
	if a := ed.Child(NSManifest, "algorithm"); a != nil {
		d.AlgorithmName = a.A(NSManifest, "algorithm-name")
		d.InitialisationVector = a.A(NSManifest, "initialisation-vector")
	}
	if s := ed.Child(NSManifest, "start-key-generation"); s != nil {
		d.StartKeyGenerationName = s.A(NSManifest, "start-key-generation-name")
		d.StartKeySize = s.A(NSManifest, "key-size")
	}
	if k := ed.Child(NSManifest, "key-derivation"); k != nil {
		d.KeyDerivationName = k.A(NSManifest, "key-derivation-name")
		d.KeySize = k.A(NSManifest, "key-size")
		d.IterationCount = k.A(NSManifest, "iteration-count")
		d.Salt = k.A(NSManifest, "salt")
		d.Argon2Iterations = argon(k, "argon2-iterations")
		d.Argon2Memory = argon(k, "argon2-memory")
		d.Argon2Lanes = argon(k, "argon2-lanes")
	}
	return d
}

// Section returns the child office:name of the document root of part:
// office:styles, office:automatic-styles, office:master-styles,
// office:font-face-decls, office:body or office:meta. nil when absent.
func Section(part *Element, name string) *Element {
	return part.Child(NSOffice, name)
}

// params returns the parameters offcrypto reads, field for field.
func (d *EncryptionData) params() offcrypto.ODFParams {
	return offcrypto.ODFParams{
		Size:         d.Size,
		ChecksumType: d.ChecksumType, Checksum: d.Checksum,
		AlgorithmName: d.AlgorithmName, InitialisationVector: d.InitialisationVector,
		StartKeyGenerationName: d.StartKeyGenerationName, StartKeySize: d.StartKeySize,
		KeyDerivationName: d.KeyDerivationName, KeySize: d.KeySize, IterationCount: d.IterationCount, Salt: d.Salt,
		Argon2Iterations: d.Argon2Iterations, Argon2Memory: d.Argon2Memory, Argon2Lanes: d.Argon2Lanes,
	}
}
