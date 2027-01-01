package typeset

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// DefaultPictureHold is the compressed picture bytes a [PictureStore]
// keeps in memory when its hold is zero: 8 MiB. Memory guard, not
// spec-mandated: a document with a few photographs, a 12-megapixel JPEG
// being 3 to 6 MiB, makes no temp file, and past it a document's pictures
// cost memory one at a time, as they are encoded or written.
const DefaultPictureHold = 8 << 20

// PictureStore holds the compressed bytes of one conversion's pictures,
// the JPEG files and Flate samples of every [ImageSource] [EncodeImage]
// and [JPEGImage] make under a context that carries it: the first bytes
// up to its hold in memory, the rest in a temp file read back when the
// picture is decoded or written. A picture's bytes are the same wherever
// they are kept, so the output is too.
//
// A PictureStore is safe for concurrent use. [PictureStore.Close] removes
// its file: the sources it holds cannot be read after it.
type PictureStore struct {
	dir   string
	spool *writer.Spool
	mu    sync.Mutex
	hold  int64
	held  int64

	// drawings holds the sources of [EncodeDrawing] by size and by a hash of
	// their bytes under seed.
	drawMu   sync.Mutex
	drawings map[drawingKey][]*ImageSource
	seed     maphash.Seed
}

// drawingKey is the size of a picture and the hash of its streams.
type drawingKey struct {
	w, h int
	hash uint64
}

// drawingCost is what the store holds for a source of [EncodeDrawing], its
// streams aside: its key, its entry and the source.
const drawingCost = 384

// share keeps src, as [keep] does, unless the store has a source of
// [EncodeDrawing] with the same bytes, which it returns.
func (s *PictureStore) share(ctx context.Context, src *ImageSource) (*ImageSource, error) {
	var h maphash.Hash
	h.SetSeed(s.seed)
	for _, r := range []io.Reader{src.samplesReader(), src.alphaReader()} {
		if _, err := io.Copy(&h, r); err != nil {
			return nil, fmt.Errorf("reading the picture: %w", err)
		}
	}
	k := drawingKey{w: src.Width, h: src.Height, hash: h.Sum64()}
	s.drawMu.Lock()
	defer s.drawMu.Unlock()
	for _, known := range s.drawings[k] {
		same, err := sameBytes(known.samplesReader(), src.samplesReader())
		if err == nil && same {
			same, err = sameBytes(known.alphaReader(), src.alphaReader())
		}
		if err != nil {
			return nil, err
		}
		if same {
			return known, nil
		}
	}
	if err := limits.BudgetFrom(ctx).ChargeUnits(1, drawingCost, "encoded pictures"); err != nil {
		return nil, fmt.Errorf("keeping the picture: %w", err)
	}
	if err := keep(ctx, src); err != nil {
		return nil, err
	}
	if s.drawings == nil {
		s.drawings = map[drawingKey][]*ImageSource{}
	}
	s.drawings[k] = append(s.drawings[k], src)
	return src, nil
}

// sameBytes reports whether a and b read the same bytes.
func sameBytes(a, b io.Reader) (bool, error) {
	var x, y [4096]byte
	for {
		n, errA := io.ReadFull(a, x[:])
		m, errB := io.ReadFull(b, y[:])
		if !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
		// A read that ends short is at the end of its stream.
		ended := func(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }
		switch err := cmp.Or(errA, errB); {
		case err == nil:
		case ended(errA) && ended(errB):
			return true, nil
		default:
			return false, fmt.Errorf("reading the picture: %w", err)
		}
	}
}

// pictureStoreKey addresses the PictureStore [WithPictureStore] installs
// on a context.
type pictureStoreKey struct{}

// WithPictureStore returns a context carrying a new PictureStore whose file
// goes in dir, the operating system's temporary directory when dir is
// empty, and which keeps hold bytes in memory: [DefaultPictureHold] when
// hold is zero, every byte when hold is negative. The caller closes the
// store once the document it built is written, on every path.
func WithPictureStore(ctx context.Context, dir string, hold int64) (context.Context, *PictureStore) {
	if hold == 0 {
		hold = DefaultPictureHold
	}
	s := &PictureStore{dir: dir, spool: writer.NewSpool(dir), hold: hold, seed: maphash.MakeSeed()}
	return context.WithValue(ctx, pictureStoreKey{}, s), s
}

// pictureStoreFrom returns the PictureStore ctx carries, nil for none.
func pictureStoreFrom(ctx context.Context) *PictureStore {
	s, _ := ctx.Value(pictureStoreKey{}).(*PictureStore)
	return s
}

// Close removes the store's file, if it made one.
func (s *PictureStore) Close() error {
	if s == nil {
		return nil
	}
	if err := s.spool.Close(); err != nil {
		return fmt.Errorf("closing the picture store: %w", err)
	}
	return nil
}

// keep counts src's bytes against the output bound of ctx's budget and
// decides where they live: in memory, charged to ctx's budget as the
// document holds them until it is written, while the store's hold allows,
// else in the store's file. Without a store they stay in memory.
func keep(ctx context.Context, src *ImageSource) error {
	st := src.stored
	if st == nil {
		st = &storedPicture{}
	}
	n := int64(len(src.JPEG)) + int64(len(src.Samples)) + int64(len(src.Alpha)) + st.samples.Len() + st.alpha.Len()
	// The bytes are those the file stores: counted now, the conversion
	// stops before it encodes the next picture.
	if err := limits.BudgetFrom(ctx).ChargeOutput(n, "encoded pictures"); err != nil {
		return fmt.Errorf("keeping the picture: %w", err)
	}
	if l := src.Layout; l != nil {
		// The palette and the profile stay in memory wherever the
		// samples go.
		held := int64(len(l.Palette)) + int64(len(l.ICC))
		if err := limits.BudgetFrom(ctx).ChargeUnits(held, 1, "encoded pictures"); err != nil {
			return fmt.Errorf("keeping the picture: %w", err)
		}
	}
	s := pictureStoreFrom(ctx)
	if s == nil || !s.spills(n) && src.stored == nil {
		if err := limits.BudgetFrom(ctx).ChargeUnits(n, 1, "encoded pictures"); err != nil {
			return fmt.Errorf("keeping the picture: %w", err)
		}
		return nil
	}
	for _, b := range []struct {
		data []byte
		dst  *writer.Blob
	}{{src.JPEG, &st.jpeg}, {src.Samples, &st.samples}, {src.Alpha, &st.alpha}} {
		if len(b.data) == 0 {
			continue
		}
		blob, err := s.spool.Put(b.data)
		if err != nil {
			return fmt.Errorf("keeping the picture: %w", err)
		}
		*b.dst = blob
	}
	src.stored = st
	src.JPEG, src.Samples, src.Alpha = nil, nil, nil
	return nil
}

// spills reports whether n more bytes go to the file: once the bytes held
// in memory would pass the hold, every later picture goes there.
func (s *PictureStore) spills(n int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hold < 0 || s.held+n <= s.hold {
		s.held += n
		return false
	}
	s.held = s.hold
	return true
}

// storedPicture is where the bytes of an [ImageSource] kept in a
// [PictureStore]'s file are: its JPEG file, or its samples and alpha.
type storedPicture struct {
	jpeg, samples, alpha writer.Blob
}

// pack gives s its compressed samples and alpha: the bytes in memory, and
// the blobs a [rowDeflater] put in the store's file already.
func (s *ImageSource) pack(samples, alpha packed) {
	s.Samples, s.Alpha = samples.data, alpha.data
	if samples.blob.Len() > 0 || alpha.blob.Len() > 0 {
		s.stored = &storedPicture{samples: samples.blob, alpha: alpha.blob}
	}
}

// IsJPEG reports whether s is a JPEG file written as it is, wherever its
// bytes are kept.
func (s *ImageSource) IsJPEG() bool {
	return len(s.JPEG) > 0 || s.stored != nil && s.stored.jpeg.Len() > 0
}

// hasSamples reports whether s holds compressed samples.
func (s *ImageSource) hasSamples() bool {
	return len(s.Samples) > 0 || s.stored != nil && s.stored.samples.Len() > 0
}

// alphaHolder returns the picture that holds the alpha of s: s, or the one it
// is a silhouette of.
func (s *ImageSource) alphaHolder() *ImageSource {
	if s.alphaOf != nil {
		return s.alphaOf
	}
	return s
}

// alphaBits returns the depth of the alpha of s, for an s that has one.
func (s *ImageSource) alphaBits() int {
	if l := s.alphaHolder().Layout; l != nil {
		return l.AlphaBits
	}
	return 8
}

// hasAlpha reports whether s holds a compressed alpha.
func (s *ImageSource) hasAlpha() bool {
	s = s.alphaHolder()
	return s.Alpha != nil || s.stored != nil && s.stored.alpha.Len() > 0
}

// jpegReader, samplesReader and alphaReader read s's bytes from memory or
// from the store's file.
func (s *ImageSource) jpegReader() io.Reader {
	if s.stored != nil {
		return s.stored.jpeg.Reader()
	}
	return bytes.NewReader(s.JPEG)
}

func (s *ImageSource) samplesReader() io.Reader {
	if s.stored != nil {
		return s.stored.samples.Reader()
	}
	return bytes.NewReader(s.Samples)
}

func (s *ImageSource) alphaReader() io.Reader {
	s = s.alphaHolder()
	if s.stored != nil {
		return s.stored.alpha.Reader()
	}
	return bytes.NewReader(s.Alpha)
}

// stream returns the stream with dict of the bytes data or blob: data from
// memory when s keeps it there, else the blob from the store's file, which
// the serializer copies to the output in pieces.
func (s *ImageSource) stream(dict ast.PdfDict, data []byte, blob func(*storedPicture) writer.Blob) ast.PdfStream {
	if s.stored == nil {
		return ast.NewLazyStream(dict, func(context.Context) ([]byte, error) { return data, nil })
	}
	b := blob(s.stored)
	return ast.NewLazyStreamReader(dict, b.Len(), b.Bytes, b.Reader)
}
