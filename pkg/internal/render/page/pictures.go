package page

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"maps"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/recent"
)

// Pictures keeps the images the renders of one conversion decode more than once
// ([Options.Pictures]), whatever document each reads them from: a picture of
// several filtered elements is written in a document for each. An image is known
// by a digest of its data, and kept from its second decoding on: most are
// decoded once.
//
// What it keeps counts in the memory budget of the conversion as memory it can do
// without ([limits.Budget.ChargeSpare]), at most a share of it. The values a
// render computes do not depend on it. A Pictures is safe for concurrent use.
//
// # Corpus evidence
//
//   - probe, html: of 200 filtered image elements of 20 by 20 pixels that show
//     one PNG file of 9 million pixels, 19 MB of it, each took 430 ms, 330 of
//     them to decode it.
type Pictures struct {
	budget *limits.Budget

	mu     sync.Mutex
	seen   map[pictureDigest]bool
	recent recent.Cache[pictureDigest, *picture]
}

// pictureDigest is the digest of an image and of all its decoding reads.
type pictureDigest [sha256.Size]byte

const (
	// picturesShare divides the memory budget into the bytes of the pictures
	// kept: 128 MiB under the default. Memory guard, not spec-mandated: it holds
	// a photograph of 24 million pixels.
	picturesShare = 8
	// minSharedPixels is the size from which a picture is kept: a smaller one is
	// decoded faster than it is looked up.
	minSharedPixels = 1 << 16
	// maxSeenPictures caps the digests of the images decoded once. Anti-DoS
	// guard, not spec-mandated: 256 KiB of them. An image past it is decoded
	// each time.
	maxSeenPictures = 1 << 13
	// maxDigestValues caps the values an image's dictionary leads to. Anti-DoS
	// guard, not spec-mandated: those of a picture with an ICC profile and a
	// soft mask are some 30.
	maxDigestValues = 256
)

// NewPictures returns a Pictures of the conversion whose budget is b.
func NewPictures(b *limits.Budget) *Pictures {
	return &Pictures{budget: b, seen: map[pictureDigest]bool{}}
}

// get returns the picture kept under d, nil for none.
func (ps *Pictures) get(d pictureDigest) *picture {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	p, _ := ps.recent.Get(d) // nil when it is not kept
	return p
}

// sharedPicture returns the picture kept under d, nil for none or for one that
// is not shared.
func (r *renderer) sharedPicture(d pictureDigest, shared bool) *picture {
	if !shared {
		return nil
	}
	return r.allPictures.get(d)
}

// keep keeps p under d where it fits, from the second time it is asked to.
func (ps *Pictures) keep(d pictureDigest, p *picture) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if !ps.seen[d] {
		if len(ps.seen) < maxSeenPictures {
			ps.seen[d] = true
		}
		return
	}
	limit := ps.budget.Limits().MaxConvertMemoryBytes / picturesShare
	n := p.bytes()
	if _, ok := ps.recent.Get(d); ok || n > limit {
		return
	}
	ps.shrink(limit - n)
	if ps.budget.ChargeSpare(n, "pictures drawn again", ps.Drop) {
		ps.recent.Put(d, p, n, limit)
	}
}

// Drop drops every picture kept.
func (ps *Pictures) Drop() {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.shrink(0)
}

func (ps *Pictures) shrink(limit int64) {
	held := ps.recent.Held()
	ps.recent.Shrink(limit)
	ps.budget.ReleaseSpare(held - ps.recent.Held())
}

// errNoDigest is why an image has no digest: its dictionary leads to too much.
var errNoDigest = errors.New("no digest")

// digest returns the digest of the image p.stream as s paints it, false for one
// that is not shared: a small one, one read for the size it is drawn at, or one
// whose colors depend on the resources (ISO 32000-1, 8.6.5.6). maxPixels is the
// size from which a mask is read so.
func (r *renderer) digest(s *scope, p *picture, ref ast.PdfIndirectRef, width, height int, maxPixels int64) (pictureDigest, bool) {
	var d pictureDigest
	if r.allPictures == nil || ref.ObjectNum == 0 || p.reduced || int64(width)*int64(height) < minSharedPixels || r.masksPastPixels(p.stream.Dict, maxPixels) {
		return d, false
	}
	if spaces, err := document.ResolveDict(r.ctx, r.doc, s.resources["ColorSpace"]); err != nil || len(spaces) > 0 {
		return d, false
	}
	w := digester{r: r, h: sha256.New(), left: maxDigestValues}
	intent, set := r.imageIntent()
	if set {
		w.number(1 + int64(intent))
	}
	if err := w.value(p.stream); err != nil {
		return d, false
	}
	w.h.Sum(d[:0])
	return d, true
}

// digester writes values into a digest, the objects they name in place of their
// references.
type digester struct {
	r *renderer
	h hash.Hash
	// left is how many more values it writes.
	left int
}

func (w *digester) number(n int64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n)) //nolint:gosec // the bits alone matter
	_, _ = w.h.Write(b[:])                         // a hash never fails
}

func (w *digester) bytes(b []byte) {
	w.number(int64(len(b)))
	_, _ = w.h.Write(b) // a hash never fails
}

func (w *digester) value(v ast.PdfObject) error {
	if w.left--; w.left < 0 {
		return errNoDigest
	}
	if ref, ok := v.(ast.PdfIndirectRef); ok {
		var err error
		if v, err = document.ResolveObject(w.r.ctx, w.r.doc, ref); err != nil {
			return err
		}
	}
	switch v := v.(type) {
	case ast.PdfDict:
		w.number(-1)
		w.number(int64(len(v)))
		for _, name := range slices.SortedFunc(maps.Keys(v), cmp.Compare[ast.PdfName]) {
			w.bytes([]byte(name))
			if err := w.value(v[name]); err != nil {
				return err
			}
		}
	case ast.PdfArray:
		w.number(-2)
		w.number(int64(len(v)))
		for _, e := range v {
			if err := w.value(e); err != nil {
				return err
			}
		}
	case ast.PdfStream:
		w.number(-3)
		if err := w.value(v.Dict); err != nil {
			return err
		}
		data, err := v.UnkeptLoader()(w.r.ctx)
		if err != nil {
			return err
		}
		w.bytes(data)
	case nil:
		w.number(-4)
	default:
		w.bytes([]byte(v.String()))
	}
	return nil
}
