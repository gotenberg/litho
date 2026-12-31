package layout

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// clipPathOf returns the clips of b's clip-path in flow coordinates, the
// content showing inside every one, none for no clip-path, and false when
// the clip-path clips everything away (CSS Masking 1, 5.1). A clip is a
// clipping path (ISO 32000-1, 8.5.4) and needs no group of its own.
//
// # Corpus evidence
//
//   - probe, html: Chromium writes a clip-path of each basic shape, of a
//     box alone and of a url() to a clipPath element as a clipping path
//     (W n) around the element's painting, with no transparency group,
//     and draws an element whose url() names no element unclipped.
func (p *painter) clipPathOf(b *box) ([]*typeset.Path, bool) {
	c := b.st.ClipPath
	if c.None() {
		return nil, true
	}
	if c.URL != "" {
		return p.clipURL(b, c.URL)
	}
	r, radii := p.referenceBox(b, c.Box)
	if c.Shape == nil {
		if r.Width <= 0 || r.Height <= 0 {
			return nil, false
		}
		return []*typeset.Path{{Ops: typeset.RoundedRectOps(r, radii), Fill: &typeset.Fill{}}}, true
	}
	clip, ok := svg.BasicShape(c.Shape, r)
	if !ok {
		return nil, false
	}
	return []*typeset.Path{clip}, true
}

// referenceBox returns b's reference box g in flow coordinates, its
// relative offset in force, and the radii of its corners (CSS Masking 1,
// 5.1: a box alone clips with its corner shaping).
func (p *painter) referenceBox(b *box, g css.GeometryBox) (typeset.Rect, [4][2]float64) {
	if b.kind == kindInline {
		r, radii, _ := p.inlineReference(b, g) // an element on no line has an empty reference box
		return r, radii
	}
	r := p.borderRect(b)
	radii := radiiOf(b, r.Width, r.Height)
	switch g {
	case css.GeoBorder:
	case css.GeoPadding:
		r, radii = insetRect(r, radii, b.bd)
	case css.GeoContent:
		r, radii = insetRect(r, radii, addSides(b.bd, b.pd))
	case css.GeoMargin:
		m := shapeMargins(b)
		r = typeset.Rect{X: r.X - m[css.Left], Y: r.Y - m[css.Top], Width: r.Width + m[css.Left] + m[css.Right], Height: r.Height + m[css.Top] + m[css.Bottom]}
		// CSS Masking 1, 5.1 takes the margin box of CSS Shapes 1, 5.
		radii = marginRadii(r, radii, m)
	}
	return r, radii
}

// shapeMargins returns the margins of b's margin box as a reference box:
// its used margins, except that the horizontal margins of a block in
// normal flow are the specified ones, not the one CSS 2.1, 10.3.3 stretches
// to fill an over-constrained line, as Chromium measures the margin box.
//
// # Corpus evidence
//
//   - wpt: css-masking/clip-path/clip-path-polygon-008: Chromium 156's
//     screenshot places polygon() percentages of the margin-box of a 200px
//     wide margin box in an 800px window against 200px, not against the
//     stretched right margin.
func shapeMargins(b *box) [4]float64 {
	m := b.m
	st := b.st
	if b.parent == nil || b.inline || b.float != css.FloatNone || b.abs || b.isItem() || b.tpart != partNone ||
		st.Margin[css.Left].Kind == css.Auto || st.Margin[css.Right].Kind == css.Auto {
		return m
	}
	// The used margins and border box fill the containing block.
	cbw := b.borderW() + m[css.Left] + m[css.Right]
	m[css.Left], m[css.Right] = resolve(st.Margin[css.Left], cbw), resolve(st.Margin[css.Right], cbw)
	return m
}

// clipURL returns the clips of the clipPath element url names, for b;
// none when url names no clipPath element, which leaves b unclipped (CSS
// Masking 1, 5.1). A clip path of several regions, which one clipping
// path cannot unite, clips with its first.
func (p *painter) clipURL(b *box, url string) ([]*typeset.Path, bool) {
	if p.e.opts.ClipSource == nil {
		return nil, true
	}
	r, _ := p.referenceBox(b, css.GeoBorder)
	regions, found := p.e.opts.ClipSource(p.e.ctx, url, r)
	if !found {
		return nil, true
	}
	if len(regions) == 0 || len(regions[0]) == 0 {
		return nil, false
	}
	if len(regions) > 1 {
		p.e.warnOnce(warn.ContentUnsupported, warn.Approximated, "a clip path whose shapes differ in clip rule or carry clip paths of their own clips with its first region alone", r.Y)
	}
	return regions[0], true
}

// clipsRect reports an absolutely positioned box that clip clips: clip
// applies to absolutely positioned elements alone (CSS 2.2, 11.1.2).
func clipsRect(b *box) bool {
	return b.abs && b.st.Clip.Set && b.parent != nil
}

// clipRectOf returns the rectangle clip cuts from b's border box r, each
// offset from r's top left, auto the box's own edge (CSS 2.2, 11.1.2).
func clipRectOf(b *box, r typeset.Rect) typeset.Rect {
	e := b.st.Clip.Edges
	edge := func(d css.Dimension, auto float64) float64 {
		if d.Kind == css.Auto {
			return auto
		}
		return resolve(d, 0)
	}
	top, right, bottom, left := edge(e[css.Top], 0), edge(e[css.Right], r.Width), edge(e[css.Bottom], r.Height), edge(e[css.Left], 0)
	return typeset.Rect{X: r.X + left, Y: r.Y + top, Width: right - left, Height: bottom - top}
}
