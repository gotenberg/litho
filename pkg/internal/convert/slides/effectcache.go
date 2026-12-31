package slides

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxKeptBitmaps caps the effect bitmaps a conversion draws once for all its
// slides. Anti-DoS guard, not spec-mandated: a deck repeats the few shapes of
// its masters and layouts, and a bitmap past the cap is drawn each time.
const maxKeptBitmaps = 1024

// effectBitmaps holds the effect bitmaps a conversion has drawn, by all they
// are drawn from: a shape of a master or a layout prints on every slide of it,
// and its effects are drawn, and written to the PDF, once. It holds no pixels
// of its own, a document keeping every [typeset.ImageSource] until it is
// written.
type effectBitmaps struct {
	drawn map[[sha256.Size]byte]*typeset.ImageSource
	// pictures numbers the pictures the keys name, which it keeps so that
	// none gives its address to another.
	pictures map[*typeset.ImageSource]uint64
	// cast holds the pictures in the colors of the hard shadows they cast
	// ([builder.castPicture]), nil for one that casts none.
	cast map[castKey]*typeset.ImageSource
}

// castKey is a picture and the color of its hard shadow.
type castKey struct {
	picture *typeset.ImageSource
	color   [3]uint8
}

// castKeyOf returns the key of what src casts in the color c.
func castKeyOf(src *typeset.ImageSource, c typeset.Color) castKey {
	rgb := effect.ColorOf(c)
	return castKey{src, [3]uint8{rgb.R, rgb.G, rgb.B}}
}

// keepCast keeps what the picture of k casts, up to [maxKeptBitmaps] of them.
func (e *effectBitmaps) keepCast(k castKey, src *typeset.ImageSource) {
	if len(e.cast) >= maxKeptBitmaps {
		return
	}
	if e.cast == nil {
		e.cast = map[castKey]*typeset.ImageSource{}
	}
	e.cast[k] = src
}

// bitmap returns the bitmap draw draws on g for the effect kind of the plan,
// or the one drawn before from the same contents, mapped by m, the same plan
// and the same extra values; nil when draw fails. What a slide's bitmaps count
// against its pixels does not depend on it ([effectPlan.grid]).
func (p *effectPlan) bitmap(ctx context.Context, kind string, g officefx.Grid, m typeset.Matrix, contents [][]typeset.Fragment, draw func() (*image.NRGBA, error), extra ...float64) typeset.Fragment {
	key, ok := p.key(kind, g, m, contents, extra)
	if ok {
		if src := p.bitmaps.drawn[key]; src != nil {
			return &typeset.Image{Rect: g.Box, Source: src}
		}
	}
	img, err := draw()
	if err != nil {
		return nil
	}
	f := imageOn(ctx, g, img)
	if im, drawn := f.(*typeset.Image); ok && drawn && len(p.bitmaps.drawn) < maxKeptBitmaps {
		if p.bitmaps.drawn == nil {
			p.bitmaps.drawn = map[[sha256.Size]byte]*typeset.ImageSource{}
		}
		p.bitmaps.drawn[key] = im.Source
	}
	return f
}

// key returns the key of a bitmap of the plan ([effectPlan.bitmap]), false
// for one drawn from what a key does not tell apart, a text among it.
func (p *effectPlan) key(kind string, g officefx.Grid, m typeset.Matrix, contents [][]typeset.Fragment, extra []float64) ([sha256.Size]byte, bool) {
	var sum [sha256.Size]byte
	if p.bitmaps == nil {
		return sum, false
	}
	k := &bitmapKey{h: sha256.New(), bitmaps: p.bitmaps}
	k.values(kind, g, m, p.area, p.impress, p.twice, p.s.Kind, p.s.SoftEdge)
	k.nums(extra...)
	for _, sh := range []*Shadow{p.s.Shadow, p.s.InnerShadow} {
		if sh == nil {
			k.values("none")
			continue
		}
		c := *sh
		if c.camera != nil {
			k.values("camera", *c.camera)
			c.camera = nil
		}
		k.values(c)
	}
	if gl := p.s.Glow; gl != nil {
		k.values("glow", *gl)
	}
	if bl := p.s.Blur; bl != nil {
		k.values("blur", *bl)
	}
	if fo := p.s.FillOverlay; fo != nil {
		k.values("overlay", fo.Mode)
	}
	k.silhouette(p.sil)
	if p.shadowSil != p.sil {
		k.silhouette(p.shadowSil)
	}
	for _, c := range contents {
		if !k.fragments(c) {
			return sum, false
		}
	}
	k.h.Sum(sum[:0])
	return sum, true
}

// bitmapKey writes what a bitmap is drawn from to a hash. Each list is
// written after its length, so that two different ones never write the same.
type bitmapKey struct {
	h       hash.Hash
	bitmaps *effectBitmaps
	buf     []byte
}

// values writes values that hold no pointer, a float in the digits that read
// back as it.
func (k *bitmapKey) values(vs ...any) {
	for _, v := range vs {
		fmt.Fprintf(k.h, "%v\x00", v)
	}
}

// nums writes numbers bit by bit.
func (k *bitmapKey) nums(vs ...float64) {
	k.buf = binary.LittleEndian.AppendUint64(k.buf[:0], uint64(len(vs)))
	for _, v := range vs {
		k.buf = binary.LittleEndian.AppendUint64(k.buf, math.Float64bits(v))
	}
	k.h.Write(k.buf) // hash.Hash writes never fail
}

// ops writes the operators of a path.
func (k *bitmapKey) ops(ops []typeset.PathOp) {
	k.nums(float64(len(ops)))
	for _, op := range ops {
		k.nums(float64(op.Kind), op.P[0].X, op.P[0].Y, op.P[1].X, op.P[1].Y, op.P[2].X, op.P[2].Y)
	}
}

// silhouette writes a silhouette.
func (k *bitmapKey) silhouette(s *silhouette) {
	if s == nil {
		k.values("none")
		return
	}
	k.values(s.flat, s.filled, s.bounds, len(s.paths), s.colors)
	for _, p := range s.paths {
		k.path(p)
	}
}

// path writes a path of a silhouette.
func (k *bitmapKey) path(p effect.Path) {
	k.values(p.Width, p.Rule)
	k.ops(p.Ops)
}

// fragments writes fragments, false when one is neither a path, a picture nor
// a plain group of them.
func (k *bitmapKey) fragments(frags []typeset.Fragment) bool {
	k.nums(float64(len(frags)))
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Path:
			if !k.drawnPath(f) {
				return false
			}
		case *typeset.Image:
			k.values("image", f.Rect, k.picture(f.Source))
		case *typeset.Group:
			if f.Transparency != nil || f.Late != nil {
				return false
			}
			k.values("group", f.Transform, f.Opacity, f.Blend, f.OnPaper, f.Clip != nil)
			if f.Clip != nil && !k.drawnPath(f.Clip) {
				return false
			}
			if !k.fragments(f.Content) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// drawnPath writes a path with its paints, false as [bitmapKey.fragments].
func (k *bitmapKey) drawnPath(p *typeset.Path) bool {
	k.values("path", p.Fill != nil, p.Stroke != nil)
	k.ops(p.Ops)
	if p.Stroke != nil {
		k.values(*p.Stroke)
	}
	if p.Fill == nil {
		return true
	}
	k.values(p.Fill.Color, p.Fill.Rule, p.Fill.Shading != nil, p.Fill.Tiling != nil)
	if p.Fill.Shading != nil {
		k.values(*p.Fill.Shading)
	}
	if t := p.Fill.Tiling; t != nil {
		k.values(t.Width, t.Height, t.XStep, t.YStep, t.Transform, t.Key)
		if t.Draw != nil && t.Key == nil {
			return false
		}
		return k.fragments(t.Content)
	}
	return true
}

// picture returns the number of the picture src among those the keys name.
func (k *bitmapKey) picture(src *typeset.ImageSource) uint64 {
	n, ok := k.bitmaps.pictures[src]
	if !ok {
		if k.bitmaps.pictures == nil {
			k.bitmaps.pictures = map[*typeset.ImageSource]uint64{}
		}
		n = uint64(len(k.bitmaps.pictures))
		k.bitmaps.pictures[src] = n
	}
	return n
}
