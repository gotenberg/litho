package slides

import (
	"context"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// tentSigma returns the standard deviation of a tent of radius r, in r's
// unit: a triangle of half-width r has variance r^2/6. It sizes the grid
// of an effect Impress blurs by a tent, as [effect.Plan] takes a blur by
// its deviation.
func tentSigma(r float64) float64 {
	return r / math.Sqrt(6)
}

// imageOn returns the bitmap img placed over g's area, in slide
// coordinates, encoded at once so the bitmap is dropped; nil when ctx
// ends first.
func imageOn(ctx context.Context, g officefx.Grid, img image.Image) typeset.Fragment {
	f, err := g.Image(ctx, img)
	if err != nil {
		return nil
	}
	return f
}

// silhouette is what a shape paints, as the filters see it: its painted
// paths in slide coordinates and their bounds there.
type silhouette struct {
	paths  []effect.Path
	colors []typeset.Color
	// flat is false when a path paints a shading, a tiling or a picture,
	// or stands for a clip that covers its group, which a soft edge's
	// bitmap cannot redraw in one color.
	flat bool
	// filled is true when a path is filled or a picture or a clip covers
	// an area, false for lines alone.
	filled bool
	bounds typeset.Rect
}

// silhouetteOf returns the silhouette of frags drawn under m (their
// coordinates to the slide's): each path filled or stroked, each picture
// its rectangle, each clipped group its clip, or what it paints when the
// clip is a rectangle around it ([insideClip]), as for the lines under the
// text of a table's cell in a clip open past the slide. Text is left out: its
// glyphs have no outline here. Every path covers by the non-zero rule,
// its subpaths summed by direction, as Impress's silhouettes do.
func silhouetteOf(frags []typeset.Fragment, m typeset.Matrix) *silhouette {
	return silhouetteLined(frags, m, 1, false)
}

// silhouetteLined returns the silhouette of frags as [silhouetteOf] does,
// each stroke at share times its width, and with clips set each clipped group
// covering its clip whatever it paints there, as Impress's do.
func silhouetteLined(frags []typeset.Fragment, m typeset.Matrix, share float64, clips bool) *silhouette {
	s := &silhouette{flat: true}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	add := func(ops []typeset.PathOp, width float64, c typeset.Color, tr typeset.Matrix) {
		ops = typeset.MapOps(ops, tr)
		width *= math.Sqrt(math.Abs(float64(tr.A*tr.D) - float64(tr.B*tr.C)))
		hw := float64(width / 2)
		for _, op := range ops {
			for _, p := range op.P[:op.Kind.Points()] {
				x0, y0, x1, y1 = min(x0, p.X-hw), min(y0, p.Y-hw), max(x1, p.X+hw), max(y1, p.Y+hw)
			}
		}
		s.paths = append(s.paths, effect.Path{Ops: ops, Width: width})
		s.colors = append(s.colors, c)
	}
	var walk func(fs []typeset.Fragment, tr typeset.Matrix)
	walk = func(fs []typeset.Fragment, tr typeset.Matrix) {
		for _, f := range fs {
			switch f := f.(type) {
			case *typeset.Path:
				if f.Fill != nil {
					if f.Fill.Shading != nil || f.Fill.Tiling != nil {
						s.flat = false
					}
					s.filled = true
					add(f.Ops, 0, f.Fill.Color, tr)
				}
				if f.Stroke != nil && f.Stroke.Width > 0 {
					add(f.Ops, f.Stroke.Width*share, f.Stroke.Color, tr)
				}
			case *typeset.Image:
				s.flat, s.filled = false, true
				add(typeset.RectOps(f.Rect), 0, typeset.Color{A: 1}, tr)
			case *typeset.Group:
				t := f.Transform.OrIdentity()
				if f.Clip != nil {
					in := silhouetteLined(f.Content, t.Then(tr), share, clips)
					if in == nil && !clips {
						continue
					}
					if clip := pathBounds(f.Clip.Ops, t.Then(tr)); clips || !isBox(f.Clip.Ops) || !insideClip(in.bounds, clip) {
						// A clipped fill, a picture or a gradient in its
						// shape, covers its clip.
						s.flat, s.filled = false, true
						add(f.Clip.Ops, 0, typeset.Color{A: 1}, t.Then(tr))
						continue
					}
					s.flat, s.filled = s.flat && in.flat, s.filled || in.filled
					s.paths, s.colors = append(s.paths, in.paths...), append(s.colors, in.colors...)
					x0, y0 = min(x0, in.bounds.X), min(y0, in.bounds.Y)
					x1, y1 = max(x1, in.bounds.X+in.bounds.Width), max(y1, in.bounds.Y+in.bounds.Height)
					continue
				}
				walk(f.Content, t.Then(tr))
			}
		}
	}
	walk(frags, m)
	w, h := x1-x0, y1-y0
	if len(s.paths) == 0 || !numeric.Positive(w) || !numeric.Positive(h) {
		return nil
	}
	s.bounds = typeset.Rect{X: x0, Y: y0, Width: w, Height: h}
	return s
}

// insideClip reports whether what a clipped group paints, within in,
// stands inside the bounds clip of its clip, short of them across or down:
// a fill or a picture cut to a shape reaches them on all sides.
func insideClip(in, clip typeset.Rect) bool {
	const tol = 0.01
	return in.X >= clip.X-tol && in.X+in.Width <= clip.X+clip.Width+tol &&
		in.Y >= clip.Y-tol && in.Y+in.Height <= clip.Y+clip.Height+tol &&
		(in.Width < clip.Width-tol || in.Height < clip.Height-tol)
}

// isBox reports whether ops trace one rectangle along the axes, as
// [rectOps] does: the only clip whose bounds tell what it lets through.
func isBox(ops []typeset.PathOp) bool {
	if len(ops) != 5 || ops[0].Kind != typeset.MoveTo || ops[4].Kind != typeset.ClosePath {
		return false
	}
	for _, op := range ops[1:4] {
		if op.Kind != typeset.LineTo {
			return false
		}
	}
	a, b, c, d := ops[0].P[0], ops[1].P[0], ops[2].P[0], ops[3].P[0]
	return a.Y == b.Y && b.X == c.X && c.Y == d.Y && d.X == a.X ||
		a.X == b.X && b.Y == c.Y && c.X == d.X && d.Y == a.Y
}

// pathBounds returns the bounds of the points of ops mapped through m.
func pathBounds(ops []typeset.PathOp, m typeset.Matrix) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range ops {
		for _, p := range op.P[:op.Kind.Points()] {
			x, y := m.ApplyXY(p.X, p.Y)
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
	}
	return typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// filledAsDrawn returns the silhouette's paths filled by the rule a shape's
// geometry fills by ([shape.FillRule]), which leaves the hole of two rings
// drawn in one direction open.
func (s *silhouette) filledAsDrawn() []effect.Path {
	out := slices.Clone(s.paths)
	for i := range out {
		out[i].Rule = effect.EvenOdd
	}
	return out
}

// coverage returns the silhouette's coverage on g, its paths moved by tr
// in slide coordinates first.
func (s *silhouette) coverage(ctx context.Context, g officefx.Grid, tr typeset.Matrix) (*effect.Surface, error) {
	return g.Coverage(ctx, s.paths, tr)
}

// minDeterminant is the smallest determinant a transform inverts with:
// one closer to zero flattens the shape to a line, whose inverse is not
// finite.
const minDeterminant = 1e-12

// invert returns the inverse of m, false when m is singular.
func invert(m typeset.Matrix) (typeset.Matrix, bool) {
	// Each product is rounded on its own, as in [typeset.Matrix.Then].
	det := float64(m.A*m.D) - float64(m.B*m.C)
	if !numeric.Finite(det) || math.Abs(det) <= minDeterminant {
		return typeset.Matrix{}, false
	}
	return typeset.Matrix{
		A: m.D / det, B: -m.B / det, C: -m.C / det, D: m.A / det,
		E: (float64(m.C*m.F) - float64(m.D*m.E)) / det, F: (float64(m.B*m.E) - float64(m.A*m.F)) / det,
	}, true
}

// effectPlan is the effects of one shape: what paints them, in slide
// coordinates, whose rules draw them and how many times its glow and soft
// edge apply.
type effectPlan struct {
	s   *Shape
	sil *silhouette
	// shadowSil is the silhouette a blurred shadow is drawn from:
	// [officefx.Rules.ShadowLine] of its lines on PowerPoint's rules, sil on
	// Impress's.
	shadowSil *silhouette
	area      typeset.Rect
	impress   bool
	twice     bool
	// page counts the pixels of the slide's effect bitmaps; reduced warns
	// once one is drawn coarser than its rule.
	page    *effect.Page
	reduced func()
	// bitmaps holds the bitmaps drawn so far, nil to draw each.
	bitmaps *effectBitmaps
}

// grid returns the grid of an effect over box whose blur has standard
// deviation sigma points, after growing or shrinking by morph points, by
// the engine's rule on both programs' rules ([officefx.PlanGrid]), or a
// coarser one, with a warning, once the slide's effect bitmaps have taken
// their pixels ([officefx.Grid.Fit]). It returns false for an area too small
// to draw.
func (p *effectPlan) grid(box typeset.Rect, sigma, morph float64) (officefx.Grid, bool) {
	g, reduced, ok := officefx.PlanGrid(box, sigma, morph)
	if !ok {
		return officefx.Grid{}, false
	}
	g, coarse := g.Fit(p.page)
	if reduced || coarse {
		p.reduced()
	}
	return g, true
}

// effectReduced warns that effects are drawn at a lower resolution.
func (b *builder) effectReduced() {
	b.warn(warn.LimitReached, warn.Approximated, "effects past the pixels an effect bitmap may hold are drawn at a lower resolution")
}

// effectsTwice reports whether Impress applies the glow and the soft edge
// of s twice: a shape of the rectangle preset (a PresentationML rect,
// text boxes included, and an OpenDocument custom shape of type
// rectangle), which Impress draws through a rectangle carrying the
// effects inside the custom shape that carries them again. A shape of no
// geometry, an OpenDocument draw:rect, applies them once. The second glow
// is the glow of the first one's outline, two radii out; the second soft
// edge squares the first one's fade.
//
// # Corpus evidence
//
//   - probe, pptx: in Impress, sd/effectOrder's rectangle prints two glow bitmaps, over its
//     box grown by one and by two glow radii, the outer one opaque from
//     one radius out; a rectangle, a text box and a turned rectangle with
//     a glow print two, the presets roundRect, flowChartProcess,
//     snip1Rect, triangle, ellipse, diamond and a custom rectangle one.
//   - probe, pptx: in Impress, sd/shape-soft-edges's rectangle fades as the square of a
//     single soft edge: 64 of 255 at the radius, 128 a quarter radius
//     further in; its diamond fades once.
//   - probe, odp: a draw:custom-shape of type rectangle with a glow prints two
//     glow bitmaps, a draw:rect one.
func effectsTwice(s *Shape) bool {
	g := s.Geometry
	return s.Kind == KindGeometry && g != nil && g.Preset == "rect" && g.Custom == nil
}

// effects returns what paints under the geometry shape s for its effects
// (ECMA-376 Part 1, 20.1.8.45 outerShdw, 20.1.8.32 glow, 20.1.8.53
// softEdge; ODF 1.3 Part 3, 20.158 draw:shadow with LibreOffice's
// loext:shadow-blur, loext:glow-radius and loext:softedge-radius), paths
// being the shape's paths in its box, m mapping its parent's coordinates
// to the slide's; the paths the builder still fills and strokes: none
// when the bitmap of a soft edge, a blur or a fill overlay stands for
// them; and what paints over the shape's fills and under its lines: its
// inner shadow (ECMA-376 Part 1, 20.1.8.40 innerShdw).
//
// Both programs paint, from the bottom: the shadow of everything above it,
// the glows, then the shape with its soft edge, then its text. A blurred
// shadow, a glow and a soft edge are bitmaps over the slide area they
// reach, clipped to the slide grown by their radius; a hard shadow is a
// copy of the shape's fill, line and text in the shadow's colour. Impress
// blurs the bitmaps by a tent, PowerPoint by a Gaussian; litho draws both
// at the resolution [effect.Plan] gives the blur, not at either program's
// own (Impress's 720 pixels an inch within 250,000 pixels a bitmap,
// PowerPoint's 100 pixels an inch): one rule for every format.
//
// # Corpus evidence
//
//   - probe, pptx: in Impress, sd/effectOrder's rectangle with a glow and a shadow prints the
//     shadow (a bitmap of the shape and both glows, at 40% opacity), the
//     outer glow, the glow, then the rectangle.
func (b *builder) effects(s *Shape, paths []shape.Path, box typeset.Rect, m typeset.Matrix, txt *textResult) ([]typeset.Fragment, []shape.Path, []typeset.Fragment) {
	if s.Shadow == nil && s.Glow == nil && !numeric.Positive(s.SoftEdge) && s.InnerShadow == nil && s.Reflection == nil && s.Blur == nil && s.FillOverlay == nil {
		return nil, paths, nil
	}
	s = turnedShadow(s)
	if b.doc.Effects == EffectsPowerPoint {
		s = translucentShadow(s)
	}
	s = b.cameraShadow(s, box, m)
	sm := shapeMatrix(s, box)
	toSlide := sm.Then(m)
	var own, fills []typeset.Fragment
	for _, p := range paths {
		if p.Fill {
			f := b.fill(&s.Fill, box, p.Ops, p.Mode)
			own = append(own, f...)
			fills = append(fills, f...)
		}
		if p.Stroke {
			own = append(own, b.stroke(&s.Line, p.Ops)...)
		}
	}
	inner := b.innerShadow(s, fills, toSlide)
	var text []typeset.Fragment
	if txt != nil {
		text = group(textMatrix(s, box, txt.block).Then(invertOr(sm)), txt.frags)
	}
	under, drawn := b.paintEffects(s, own, text, box, toSlide, b.doc.Effects == EffectsImpress && effectsTwice(s))
	if drawn != nil {
		return append(append(under, drawn...), inner...), nil, nil
	}
	return under, paths, inner
}

// invertOr returns the inverse of m, the identity when m is singular.
func invertOr(m typeset.Matrix) typeset.Matrix {
	if inv, ok := invert(m); ok {
		return inv
	}
	return typeset.Identity
}

// contentEffects returns frags, a picture's or a table's in the shape's
// box, with what paints under them for s's shadow, glow and reflection, m
// mapping the parent's coordinates to the slide's. A picture's silhouette
// is its rectangle, a table's its borders and fills, never its text, which
// a table's shadow leaves out. On PowerPoint's rules a picture with a soft
// edge, a blur or a fill overlay is drawn as one bitmap in its place,
// which takes the picture's place in the structure tree; a table's are not
// drawn, nor a soft edge on Impress's rules.
//
// # Corpus evidence
//
//   - probe, pptx: a picture with a shadow blurred over 6 pt prints its
//     shadow as a bitmap of its box grown by 6 pt, opaque inside.
//   - libreoffice/pptx: oox/table-shadow prints its table's borders again
//     10 pt down and right in the shadow's red, its text once.
//   - litho/pptx: effects-glow-softedge-reflection prints in PowerPoint its
//     picture with a soft edge of 15 pt as one bitmap, faded at its edges.
func (b *builder) contentEffects(s *Shape, frags []typeset.Fragment, m typeset.Matrix) []typeset.Fragment {
	if s.Shadow == nil && s.Glow == nil && !numeric.Positive(s.SoftEdge) && s.Reflection == nil && s.Blur == nil && s.FillOverlay == nil {
		return frags
	}
	s = b.cameraShadow(turnedShadow(s), s.Box, m)
	t := *s
	if s.Kind != KindPicture || b.doc.Effects == EffectsImpress {
		if s.SoftEdge > 0 || (b.doc.Effects == EffectsPowerPoint && (s.Blur != nil || s.FillOverlay != nil)) {
			b.warn(warn.ContentUnsupported, warn.Approximated, "the soft edge, blur or fill overlay of "+named("shape", s.Name)+" is not drawn")
		}
		t.SoftEdge, t.Blur, t.FillOverlay = 0, nil, nil
	}
	sm := shapeMatrix(s, s.Box)
	under, drawn := b.paintEffects(&t, withoutText(frags), nil, s.Box, sm.Then(m), false)
	if drawn != nil {
		adopt(drawn, figureOf(frags, s.Kind == KindPicture))
		return append(under, drawn...)
	}
	return append(under, frags...)
}

// figureOf returns the structure element the first picture of frags hangs
// from, nil for none. With vector set, frags are a picture shape's and a
// path or text its vector drawing paints names the picture's Figure too.
func figureOf(frags []typeset.Fragment, vector bool) *typeset.StructElem {
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Image:
			if f.Parent != nil {
				return f.Parent
			}
		case *typeset.Path:
			if vector && f.Parent != nil {
				return f.Parent
			}
		case *typeset.Text:
			if vector && f.Parent != nil {
				return f.Parent
			}
		case *typeset.Group:
			if p := figureOf(f.Content, vector); p != nil {
				return p
			}
		}
	}
	return nil
}

// withoutText returns frags without their text runs, groups copied.
func withoutText(frags []typeset.Fragment) []typeset.Fragment {
	var out []typeset.Fragment
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Text:
		case *typeset.Group:
			g := *f
			g.Content = withoutText(f.Content)
			out = append(out, &g)
		default:
			out = append(out, f)
		}
	}
	return out
}

// paintEffects returns, in the coordinates of own, what paints under it
// for the effects of s, own being what s paints and text its text, both
// mapped to the slide by toSlide, box the shape's box there; and, when a
// soft edge, a blur or a fill overlay drew own as a bitmap, that bitmap to
// paint instead of own.
func (b *builder) paintEffects(s *Shape, own, text []typeset.Fragment, box typeset.Rect, toSlide typeset.Matrix, twice bool) ([]typeset.Fragment, []typeset.Fragment) {
	back, ok := invert(toSlide)
	if !ok {
		return nil, nil
	}
	cast := own
	if s.Text != nil && s.Text.ShapeGlyphs {
		cast = append(append([]typeset.Fragment(nil), own...), text...)
	}
	sil := silhouetteLined(cast, toSlide, 1, b.doc.Effects == EffectsImpress)
	sw, sh := b.slideSize(b.slide)
	if sil == nil {
		if s.Shadow != nil && s.Shadow.Opacity > 0 && len(text) > 0 && !numeric.Positive(s.Shadow.Blur) && !s.Shadow.ShapeOnly {
			return group(back, b.hardShadow(b.ctx, s.Shadow, nil, text, toSlide, typeset.Rect{})), nil
		}
		if len(text) == 0 {
			return nil, nil
		}
		var top []typeset.Fragment
		p := b.textEffectPlan(s, typeset.Rect{Width: sw, Height: sh})
		if s.Reflection != nil && b.doc.Effects == EffectsPowerPoint {
			// PowerPoint reflects the text of a shape that paints nothing
			// else, mirrored about the shape's box.
			if r := toSlide.Bounds(box); numeric.Positive(r.Width) && numeric.Positive(r.Height) {
				p.sil = &silhouette{bounds: r}
				if img := p.reflection(b.ctx, text, toSlide); img != nil {
					top = append(top, img)
				}
			}
		}
		if s.Shadow != nil && s.Shadow.Blur > 0 {
			if b.doc.Effects == EffectsImpress || s.Shadow.ShapeOnly {
				b.warn(warn.ContentUnsupported, warn.Approximated, "the shadow of the text of "+named("shape", s.Name)+" is not drawn")
			} else if img := p.textShadow(b.ctx, text, toSlide, typeset.Rect{}); img != nil {
				top = append(top, img)
			}
		}
		return group(back, top), nil
	}
	shadowSil := sil
	if b.doc.Effects == EffectsPowerPoint && sil.filled {
		if ss := silhouetteLined(cast, toSlide, officefx.PowerPoint.ShadowLine, false); ss != nil {
			shadowSil = ss
		}
	}
	p := &effectPlan{
		s: s, sil: sil, shadowSil: shadowSil, area: typeset.Rect{Width: sw, Height: sh},
		impress: b.doc.Effects == EffectsImpress, twice: twice, page: &b.effectPixels, reduced: b.effectReduced, bitmaps: &b.effectBitmaps,
	}
	var top []typeset.Fragment
	var drawn []typeset.Fragment
	if s.Reflection != nil && !p.impress {
		content := append(append([]typeset.Fragment(nil), own...), text...)
		if img := p.reflection(b.ctx, content, toSlide); img != nil {
			top = append(top, img)
		}
	}
	switch {
	case !p.impress && (s.Blur != nil || s.FillOverlay != nil || s.SoftEdge > 0 && !sil.flat):
		if img := p.contentBitmap(b.ctx, own, b.overlay(s, box), toSlide); img != nil {
			drawn = []typeset.Fragment{img}
		} else {
			b.warn(warn.ContentUnsupported, warn.Omitted, "the blur, fill overlay or soft edge of "+named("shape", s.Name)+" is not drawn")
		}
	case s.SoftEdge > 0:
		if img := p.softEdge(b.ctx); img != nil {
			drawn = []typeset.Fragment{img}
		} else {
			b.warn(warn.ContentUnsupported, warn.Approximated, "the soft edge of "+named("shape", s.Name)+" is not drawn: its fill is not a single colour")
		}
	}
	var glows []typeset.Fragment
	if g := s.Glow; g != nil && g.Radius > 0 && g.Opacity > 0 {
		if twice {
			if img := p.glow(b.ctx, true); img != nil {
				glows = append(glows, img)
			}
		}
		if img := p.glow(b.ctx, false); img != nil {
			glows = append(glows, img)
		}
	}
	if sh := s.Shadow; sh != nil && sh.Opacity > 0 {
		if sh.Blur > 0 {
			if img := p.shadow(b.ctx); img != nil {
				top = append(top, img)
			}
			switch {
			case len(text) == 0:
			case p.impress:
				b.warn(warn.ContentUnsupported, warn.Approximated, "the shadow of the text of "+named("shape", s.Name)+" is not drawn")
			case !sh.ShapeOnly && (s.Text == nil || !s.Text.ShapeGlyphs):
				if img := p.textShadow(b.ctx, text, toSlide, sil.bounds); img != nil {
					top = append(top, img)
				}
			}
		} else {
			hard := own
			if drawn != nil {
				hard = nil
			}
			copied := func(c *Shadow) []typeset.Fragment {
				if c.ShapeOnly {
					return hard
				}
				return append(append([]typeset.Fragment(nil), hard...), text...)
			}
			if u := s.ShadowUnder; u != nil && u.Opacity > 0 {
				top = append(top, b.hardShadow(b.ctx, u, glows, copied(u), toSlide, sil.bounds)...)
			}
			top = append(top, b.hardShadow(b.ctx, sh, glows, copied(sh), toSlide, sil.bounds)...)
			if drawn != nil {
				top = append(top, b.castBitmap(b.ctx, drawn[0], sh, sil.bounds)...)
			}
		}
	}
	top = append(top, glows...)
	if drawn != nil {
		return group(back, top), group(back, drawn)
	}
	return group(back, top), nil
}

// shadowMatrix returns the shadow's transform in slide coordinates: the
// skew, then the scale, about the centre of bounds, then the offsets
// (ECMA-376 Part 1, 20.1.8.45 outerShdw: kx, ky, sx, sy, dist and dir,
// which the reader resolves into the skew, the scale and the offsets,
// turned with the shape by [turnedShadow] when the shadow turns with it).
// A shape in a 3-D scene casts it lying flat, and the camera shows both.
//
// # Corpus evidence
//
//   - litho/pptx: effects-shadow's shadow skewed by kx -13.34 degrees and
//     scaled by sy -23% about the bottom left: PowerPoint's soft mask
//     against the skew then the scale rms 2.29 levels (at most 10.3)
//     over the bitmap after the best shift; against the scale then the
//     skew 17.91, against either with the angle negated 21.23 and 13.66,
//     against no skew 16.03.
//   - probe, pptx: in Impress, two rectangles turned 30 degrees with a
//     shadow 20 pt to the right print the same shadow bitmap 20 pt to the
//     right of each, whether rotWithShape is 0 or 1.
//   - govdocs/pptx: 216/216691.pptx, slide 12, an arrow 600 points long the
//     camera turns to point down and right, its shadow scaled by sy 23% and
//     skewed by kx 20 degrees about the bottom right: PowerPoint prints the
//     shadow along the arrow's lower edge, where one cast by the turned
//     arrow would cross the slide a quarter as steep.
func shadowMatrix(sh *Shadow, bounds typeset.Rect) typeset.Matrix {
	sx, sy := sh.ScaleX, sh.ScaleY
	if sx == 0 || !numeric.Finite(sx) {
		sx = 1
	}
	if sy == 0 || !numeric.Finite(sy) {
		sy = 1
	}
	if sh.camera != nil {
		bounds = sh.flat
	}
	cx, cy := bounds.X+float64(bounds.Width/2), bounds.Y+float64(bounds.Height/2)
	m := typeset.Translate(-cx, -cy)
	if kx, ky := skewTan(sh.SkewX), skewTan(sh.SkewY); kx != 0 || ky != 0 {
		m = m.Then(typeset.Matrix{A: 1, B: ky, C: kx, D: 1})
	}
	m = m.Then(typeset.Matrix{A: sx, D: sy})
	m = m.Then(typeset.Translate(cx+sh.OffsetX, cy+sh.OffsetY))
	if sh.camera != nil {
		m = invertOr(*sh.camera).Then(m).Then(*sh.camera)
	}
	return m
}

// cameraShadow returns s, fitted to box and drawn on the slide by m, with the
// map of its 3-D scene's camera on its shadows, under PowerPoint's rules; s
// itself without a scene, a shadow or a map that inverts.
func (b *builder) cameraShadow(s *Shape, box typeset.Rect, m typeset.Matrix) *Shape {
	if s.Scene == nil || s.Shadow == nil || b.doc.Effects != EffectsPowerPoint {
		return s
	}
	flat := flatMatrix(s, box).Then(m)
	back, ok := invert(flat)
	if !ok {
		return s
	}
	camera := back.Then(shapeMatrix(s, box).Then(m))
	if _, ok := invert(camera); !ok {
		return s
	}
	turned := func(sh *Shadow) *Shadow {
		if sh == nil {
			return nil
		}
		t := *sh
		t.camera, t.flat = &camera, flat.Bounds(box)
		return &t
	}
	c := *s
	c.Shadow, c.ShadowUnder = turned(s.Shadow), turned(s.ShadowUnder)
	return &c
}

// skewTan returns the tangent of a skew of deg degrees, deg clamped to
// [-maxSkew, maxSkew]; 0 for an angle that is not finite.
func skewTan(deg float64) float64 {
	if !numeric.Finite(deg) || deg == 0 {
		return 0
	}
	return detmath.Tan(min(max(deg, -maxSkew), maxSkew) * math.Pi / 180)
}

// translucentShadow returns s with its outer shadow's opacity times the
// alpha of its one paint when that is a translucent solid fill, or a
// translucent line around no fill, as PowerPoint casts the shadow of a shape
// that lets the page show through; s itself otherwise.
//
// # Corpus evidence
//
//   - probe, pptx: a box of white at 50% alpha, no line, casting a black
//     shadow at 60% blurred 6 points, prints the shadow D8D8D8 under the
//     box and BABABA where it passes the box's edge: a shadow at 30%,
//     where one at 60% prints B0B0B0 under the box.
//   - libreoffice/docx ooxmlexport/tdf143219ContourWrap_stroke_shadow.docx:
//     Word casts the shadow of a rectangle of a line alone at the line's
//     alpha.
func translucentShadow(s *Shape) *Shape {
	sh := s.Shadow
	a := s.Fill.Color.A
	lined := s.Line.Color.A > 0 && (s.Line.Hairline || numeric.Positive(s.Line.Width))
	if lined && s.Fill.Kind == FillNone {
		a = s.Line.Color.A
	} else if lined || s.Fill.Kind != FillSolid {
		return s
	}
	if sh == nil || !(a < 1) || !(a >= 0) {
		return s
	}
	t := *sh
	t.Opacity = float64(sh.Opacity * a)
	c := *s
	c.Shadow = &t
	return &c
}

// turnedShadow returns s with its shadow's offsets turned clockwise by
// the shape's rotation when the shadow turns with the shape (ECMA-376
// Part 1, 20.1.8.45 outerShdw rotWithShape: "whether the shadow rotates
// with the shape if the shape is rotated"), else s itself. Impress keeps
// the slide's offsets either way; PowerPoint, the judge of PresentationML,
// turns them.
//
// # Corpus evidence
//
//   - litho/pptx: effects-shadow prints in PowerPoint the shadow of its
//     right arrow turned a quarter turn, 15 pt toward 0 degrees with
//     rotWithShape 1, 15 pt below the arrow.
func turnedShadow(s *Shape) *Shape {
	sh := s.Shadow
	if sh == nil || !sh.RotateWithShape || s.Rotation == 0 || !numeric.Finite(s.Rotation) {
		return s
	}
	sin, cos := detmath.Sincos(s.Rotation * math.Pi / 180)
	t := *sh
	t.OffsetX, t.OffsetY = float64(sh.OffsetX*cos)-float64(sh.OffsetY*sin), float64(sh.OffsetX*sin)+float64(sh.OffsetY*cos)
	c := *s
	c.Shadow = &t
	return &c
}

// hardShadow returns a hard shadow: a copy of frags (mapped to the slide
// by toSlide) and of the glow bitmaps (in slide coordinates) in the
// shadow's colour, moved by the shadow's transform, at its opacity, in
// slide coordinates.
func (b *builder) hardShadow(ctx context.Context, sh *Shadow, glows, frags []typeset.Fragment, toSlide typeset.Matrix, bounds typeset.Rect) []typeset.Fragment {
	if bounds.Width == 0 && bounds.Height == 0 {
		bounds = toSlide.Bounds(typeset.Rect{})
	}
	c := typeset.Color(sh.Color)
	c.A = 1
	var content []typeset.Fragment
	for _, g := range glows {
		if img, ok := g.(*typeset.Image); ok {
			content = append(content, b.castPicture(ctx, img, c)...)
		}
	}
	content = append(content, group(toSlide, b.outlinedText(b.cast(ctx, frags, c, sh.KeepAlpha)))...)
	if len(content) == 0 {
		return nil
	}
	g := &typeset.Group{Transform: shadowMatrix(sh, bounds), Opacity: min(sh.Opacity, 1), Content: content}
	return []typeset.Fragment{g}
}

// outlinedText returns frags with each text run drawn as its glyph
// outlines, filled, and stroked when the run is, in its colour: a hard
// shadow's copy of a shape's text, which PowerPoint's PDF holds as no
// text, the shadowed text reading once (ISO 32000-1, 14.8.2.2: the copy
// is no content of the document's text). An invisible run, which draws
// nothing, and the runs of a face without outlines are left out.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf111789.pptx, a shape of text with an outer
//     shadow: PowerPoint's page text holds "Text shape with shadow" once.
//   - poi/pptx: slideshow/prProps.pptx holds each of the labels of its
//     three shadowed shapes once.
func (b *builder) outlinedText(frags []typeset.Fragment) []typeset.Fragment {
	out := frags[:0:0]
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if v.Invisible {
				continue
			}
			ops := b.outlines.Run(nil, v)
			if len(ops) == 0 {
				continue
			}
			p := &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: v.Color}}
			if v.Stroke > 0 {
				p.Stroke = &typeset.Stroke{Color: v.Color, Width: v.Stroke}
			}
			out = append(out, p)
		case *typeset.Group:
			g := *v
			g.Content = b.outlinedText(v.Content)
			out = append(out, &g)
		default:
			out = append(out, f)
		}
	}
	return out
}

// castBitmap returns the hard shadow of the bitmap f that stands for the
// shape, in slide coordinates: its alpha in the shadow's color, moved by the
// shadow's transform about bounds and faded.
func (b *builder) castBitmap(ctx context.Context, f typeset.Fragment, sh *Shadow, bounds typeset.Rect) []typeset.Fragment {
	img, ok := f.(*typeset.Image)
	if !ok {
		return nil
	}
	c := typeset.Color(sh.Color)
	c.A = 1
	content := b.castPicture(ctx, img, c)
	if len(content) == 0 {
		return nil
	}
	return []typeset.Fragment{&typeset.Group{Transform: shadowMatrix(sh, bounds), Opacity: min(sh.Opacity, 1), Content: content}}
}

// cast returns a copy of frags in the one color c as [officefx.Recolor] makes
// it, but for its pictures: one with transparency casts what it shows
// ([builder.castPicture]), not its rectangle. So do the bitmaps that hold the
// soft shadow or the glow of a text, which reach past its glyphs.
//
// A picture past the pixels the hard shadows of a slide or of the document may
// hold casts its rectangle, with a warning.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: v2FxTestFiles/ForTestCase/typical.pptx, slide 8, a banner
//     of letters with a soft shadow, itself under a hard one at half the
//     opacity: in PowerPoint's PDF the gray beside the banner holds the blurred
//     end of the last letter's shadow alone, where the rectangle of the blur
//     would be an even strip beside it.
//   - probe, odp: LibreOffice prints the hard shadow of a shape filled with a
//     picture that is opaque on its left half, half transparent in a quarter
//     and empty in the rest full, half as strong and not at all there.
func (b *builder) cast(ctx context.Context, frags []typeset.Fragment, c typeset.Color, keepAlpha bool) []typeset.Fragment {
	var out []typeset.Fragment
	for i, f := range frags {
		switch f := f.(type) {
		case *typeset.Group:
			g := *f
			g.Content = b.cast(ctx, f.Content, c, keepAlpha)
			out = append(out, &g)
			continue
		case *typeset.Image:
			src := f.Source
			if src == nil || src.Opaque() {
				break
			}
			_, known := b.effectBitmaps.cast[castKeyOf(src, c)]
			if known || b.takeCast(src) {
				out = append(out, b.castPicture(ctx, f, c)...)
				continue
			}
			_, page := b.doc.nouns()
			b.warn(warn.LimitReached, warn.Approximated, "the hard shadows of pictures past the pixels those of a "+page+" or of the document may hold are drawn as rectangles")
		}
		out = append(out, officefx.Recolor(frags[i:i+1], c, keepAlpha)...)
	}
	return out
}

// takeCast accounts the pixels of src, a picture to draw in the color of a hard
// shadow, and reports true, or reports false without accounting them when they
// would pass the bounds of the effects of a slide or of a document
// ([effect.MaxPagePixels], [effect.MaxDocumentPixels]). It counts them apart
// from those of the effects, which keep their resolution.
func (b *builder) takeCast(src *typeset.ImageSource) bool {
	n := int64(src.Width) * int64(src.Height)
	if n > effect.MaxPagePixels-b.castPixels || n > effect.MaxDocumentPixels-b.castTotal {
		return false
	}
	b.castPixels += n
	b.castTotal += n
	return true
}

// castPicture returns the picture f in the one color c, its alpha kept: what
// it casts as a hard shadow. Nothing for one of a size no picture has, with a
// warning. The end of ctx or of the memory budget ends the conversion.
func (b *builder) castPicture(ctx context.Context, f *typeset.Image, c typeset.Color) []typeset.Fragment {
	if f.Source == nil {
		return nil
	}
	k := castKeyOf(f.Source, c)
	src, known := b.effectBitmaps.cast[k]
	if !known {
		var err error
		if src, err = f.Source.Silhouette(ctx, k.color); err != nil && !limits.Stop(ctx, err) {
			b.warn(warn.ContentUnsupported, warn.Approximated, "the shadow of a picture that cannot be read is not drawn")
		}
		b.effectBitmaps.keepCast(k, src)
	}
	if src == nil {
		return nil
	}
	return []typeset.Fragment{&typeset.Image{Rect: f.Rect, Source: src}}
}

// glowMask returns a glow's coverage on g of the silhouette moved by tr:
// on PowerPoint's rules [officefx.Rules.GlowMask]; on Impress's the
// silhouette made opaque wherever it paints, grown by a square of half the
// radius and blurred by a tent of that half, so it fades to nothing one
// radius out (LibreOffice's GlowPrimitive2D). The outer glow of Impress's
// rectangle grows the outline of the first glow instead.
func (p *effectPlan) glowMask(ctx context.Context, g officefx.Grid, tr typeset.Matrix, outer bool) (*effect.Surface, error) {
	base, err := p.sil.coverage(ctx, g, tr)
	if err != nil {
		return nil, err
	}
	defer base.Release()
	r := p.s.Glow.Radius
	if !p.impress {
		return officefx.PowerPoint.GlowMask(ctx, g, base, r)
	}
	half, k := g.Whole(r/2), effect.TentKernel(g.Span(r/2))
	if err := effect.Threshold(base, 1); err != nil {
		return nil, err
	}
	inner, err := impressGrown(ctx, base, half, k)
	if err != nil || !outer {
		return inner, err
	}
	defer inner.Release()
	if err := effect.Composite(ctx, base, inner, effect.Over); err != nil {
		return nil, err
	}
	if err := effect.Threshold(base, 1); err != nil {
		return nil, err
	}
	return impressGrown(ctx, base, half, k)
}

// glowSize returns the deviation of a glow's blur and how far it grows
// the silhouette, in points, for its grid ([effectPlan.grid]), as
// [effectPlan.glowMask] draws it.
func (p *effectPlan) glowSize() (sigma, morph float64) {
	r := p.s.Glow.Radius
	if p.impress {
		return tentSigma(r / 2), r / 2
	}
	return officefx.PowerPoint.GlowSize(r)
}

// impressGrown returns a copy of the coverage cov grown by a square of n
// pixels and blurred by k.
func impressGrown(ctx context.Context, cov *effect.Surface, n int, k effect.Kernel) (*effect.Surface, error) {
	out, err := cov.Clone(ctx)
	if err != nil {
		return nil, err
	}
	err = effect.Dilate(ctx, out, n, n)
	if err == nil {
		err = officefx.BlurEdge(ctx, out, k)
	}
	if err != nil {
		out.Release()
		return nil, err
	}
	return out, nil
}

// glow returns the bitmap of the shape's glow in slide coordinates, the
// outer one of a glow applied twice when outer is set, nil when it covers
// nothing.
//
// # Corpus evidence
//
//   - probe, pptx: in Impress, sd/shape-glow-effect's oval with a glow of 11 pt at 40% prints
//     a bitmap over its outline grown by 11 pt, at 102 of 255 inside the
//     outline, fading to 0 at the bitmap's edge over 30 pixels at 2.7
//     pixels a point.
func (p *effectPlan) glow(ctx context.Context, outer bool) typeset.Fragment {
	gl := p.s.Glow
	reach := gl.Radius
	if outer {
		reach *= 2
	}
	box, ok := p.sil.bounds.Grow(reach).Intersect(p.area.Grow(gl.Radius))
	if !ok {
		return nil
	}
	sigma, morph := p.glowSize()
	g, ok := p.grid(box, sigma, morph)
	if !ok {
		return nil
	}
	return p.bitmap(ctx, "glow", g, typeset.Identity, nil, func() (*image.NRGBA, error) {
		mask, err := p.glowMask(ctx, g, typeset.Identity, outer)
		if err != nil {
			return nil, err
		}
		defer mask.Release()
		c := typeset.Color(gl.Color)
		c.A = min(gl.Opacity, 1)
		return officefx.Tinted(ctx, mask, c)
	}, reach)
}

// softMask returns a soft edge's coverage on g: its fade
// ([effectPlan.softFade]) times the silhouette's own coverage.
func (p *effectPlan) softMask(ctx context.Context, g officefx.Grid, tr typeset.Matrix) (*effect.Surface, error) {
	return p.softFade(ctx, g, tr, true)
}

// softFade returns the fade of a soft edge on g, the silhouette moved by
// tr: on PowerPoint's rules [officefx.Rules.SoftFade]; on Impress's the
// silhouette made opaque wherever it paints, shrunk by a square of the
// radius and blurred by a tent of it, so it fades from the outline to
// opaque two radii in (LibreOffice's SoftEdgePrimitive2D; ECMA-376 Part 1,
// 20.1.8.53 softEdge), squared when Impress applies it twice. It is times
// the silhouette's coverage when withCoverage is set: content whose alpha
// holds the coverage already takes the fade alone.
func (p *effectPlan) softFade(ctx context.Context, g officefx.Grid, tr typeset.Matrix, withCoverage bool) (*effect.Surface, error) {
	cov, err := p.sil.coverage(ctx, g, tr)
	if err != nil {
		return nil, err
	}
	defer cov.Release()
	r := p.s.SoftEdge
	var fade *effect.Surface
	if p.impress {
		fade, err = impressFade(ctx, g, cov, r, p.twice)
	} else {
		fade, err = officefx.PowerPoint.SoftFade(ctx, g, cov, r)
	}
	if err != nil {
		return nil, err
	}
	if withCoverage {
		// The coverage In the fade: the fade times the coverage.
		if err := effect.Composite(ctx, fade, cov, effect.In); err != nil {
			fade.Release()
			return nil, err
		}
	}
	return fade, nil
}

// impressFade returns Impress's fade of a soft edge of radius r on g from
// the coverage cov, squared when twice is set.
func impressFade(ctx context.Context, g officefx.Grid, cov *effect.Surface, r float64, twice bool) (*effect.Surface, error) {
	fade, err := cov.Clone(ctx)
	if err != nil {
		return nil, err
	}
	n := g.Whole(r)
	err = effect.Threshold(fade, 1)
	if err == nil {
		err = effect.Erode(ctx, fade, n, n)
	}
	if err == nil {
		err = officefx.BlurEdge(ctx, fade, effect.TentKernel(g.Span(r)))
	}
	if err == nil && twice {
		err = square(ctx, fade)
	}
	if err != nil {
		fade.Release()
		return nil, err
	}
	return fade, nil
}

// softSize returns the deviation of a soft edge's blur and how far it
// shrinks the silhouette, in points, for its grid ([effectPlan.grid]), as
// [effectPlan.softFade] draws it.
func (p *effectPlan) softSize() (sigma, morph float64) {
	r := p.s.SoftEdge
	if p.impress {
		return tentSigma(r), r
	}
	return officefx.PowerPoint.SoftSize(r)
}

// square multiplies the coverage of s by itself, in place.
func square(ctx context.Context, s *effect.Surface) error {
	c, err := s.Clone(ctx)
	if err != nil {
		return err
	}
	defer c.Release()
	return effect.Composite(ctx, s, c, effect.In)
}

// softEdge returns the shape drawn as a bitmap whose alpha fades over the
// soft edge's radius, in slide coordinates; nil when the shape paints a
// shading or a picture, which the bitmap cannot redraw, or covers
// nothing.
//
// # Corpus evidence
//
//   - probe, pptx: in Impress, sd/shape-soft-edges's diamond and rectangle print as bitmaps
//     of their outlines' bounds, the line inside, the text on top; the
//     rectangle, 10 pt soft, is transparent 3 pt in and opaque 20 pt in.
func (p *effectPlan) softEdge(ctx context.Context) typeset.Fragment {
	if !p.sil.flat {
		return nil
	}
	box, ok := p.sil.bounds.Intersect(p.area.Grow(2 * p.s.SoftEdge))
	if !ok {
		return nil
	}
	sigma, morph := p.softSize()
	g, ok := p.grid(box, sigma, morph)
	if !ok {
		return nil
	}
	return p.bitmap(ctx, "soft edge", g, typeset.Identity, nil, func() (*image.NRGBA, error) {
		return p.softEdgeImage(ctx, g)
	})
}

// softEdgeImage paints the silhouette's paths in their colours on g, each
// over the ones before, and gives each painted pixel the soft edge's
// alpha in place of its own, which the soft edge's coverage already holds.
func (p *effectPlan) softEdgeImage(ctx context.Context, g officefx.Grid) (*image.NRGBA, error) {
	paint, err := g.Surface(ctx, effect.RGBA)
	if err != nil {
		return nil, err
	}
	defer paint.Release()
	for i, path := range p.sil.paths {
		cov, err := g.Coverage(ctx, []effect.Path{path}, typeset.Identity)
		if err != nil {
			return nil, err
		}
		layer, err := effect.Tint(ctx, cov, effect.ColorOf(p.sil.colors[i]))
		cov.Release()
		if err != nil {
			return nil, err
		}
		err = effect.Composite(ctx, paint, layer, effect.Over)
		layer.Release()
		if err != nil {
			return nil, err
		}
	}
	fade, err := p.softMask(ctx, g, typeset.Identity)
	if err != nil {
		return nil, err
	}
	defer fade.Release()
	if err := typeset.ChargeImage(ctx, g.W, g.H, color.NRGBAModel); err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, g.W, g.H))
	for i, v := range fade.Pix {
		px, out := paint.Pix[4*i:4*i+4:4*i+4], img.Pix[4*i:4*i+4:4*i+4]
		if a := px[3]; a != 0 {
			out[0], out[1], out[2], out[3] = officefx.Unpremultiply(px[0], a), officefx.Unpremultiply(px[1], a), officefx.Unpremultiply(px[2], a), v
		}
	}
	return img, nil
}

// shadow returns the bitmap of the shape's blurred shadow in slide
// coordinates: everything the shape paints but its text, glows and soft
// edge included, moved by the shadow's transform, blurred over its
// radius, in its colour at its opacity (LibreOffice's ShadowPrimitive2D:
// the content's own alpha, not made opaque, blurred by a stack blur of
// the radius; ECMA-376 Part 1, 20.1.8.45 outerShdw, which PowerPoint
// blurs by a Gaussian of a third of the radius); nil when it covers
// nothing.
//
// # Corpus evidence
//
//   - probe, pptx: in Impress, sd/shape-blur-effect's oval prints its shadow, blurred 11 pt,
//     as a bitmap over the oval's outline moved by the shadow's 34 pt and
//     grown by 11 pt, ramping from 0 to opaque over 22 pt about the
//     outline, 32 of 255 a quarter of the way.
//   - probe, pptx: a rectangle reaching past the slide's right edge prints its
//     shadow's bitmap cut 6 pt, its blur, past the edge.
//   - litho/pptx: effects-shadow prints in PowerPoint its shadows blurred
//     4 and 20 pt as bitmaps whose alpha along a row through the middle
//     rises as a Gaussian of deviation 1.31 and 6.6 pt, a third of the
//     radius, centred on the outline.
//   - libreoffice/pptx: sd/effectOrder prints in PowerPoint the shadow of
//     its rectangle with a glow over the glow too: 40 of 255 where the glow
//     is, the glow's 40% of the shadow's 102.
func (p *effectPlan) shadow(ctx context.Context) typeset.Fragment {
	sh := p.s.Shadow
	tr := shadowMatrix(sh, p.sil.bounds)
	reach := p.sil.bounds
	if gl := p.s.Glow; gl != nil && gl.Radius > 0 && gl.Opacity > 0 {
		if p.twice {
			reach = reach.Grow(2 * gl.Radius)
		} else {
			reach = reach.Grow(gl.Radius)
		}
	}
	box, ok := tr.Bounds(reach).Grow(sh.Blur).Intersect(p.area.Grow(sh.Blur))
	if !ok {
		return nil
	}
	g, ok := p.grid(box, p.shadowSigma(), 0)
	if !ok {
		return nil
	}
	return p.bitmap(ctx, "shadow", g, typeset.Identity, nil, func() (*image.NRGBA, error) {
		mask, err := p.shadowMask(ctx, g, tr)
		if err != nil {
			return nil, err
		}
		defer mask.Release()
		c := typeset.Color(sh.Color)
		c.A = min(sh.Opacity, 1)
		return officefx.Tinted(ctx, mask, c)
	})
}

// shadowMask returns the coverage of the shadow on g, the silhouette moved
// by tr: the soft edge's coverage, or the silhouette's, with the glows at
// their opacity over it, blurred by the shadow's radius.
func (p *effectPlan) shadowMask(ctx context.Context, g officefx.Grid, tr typeset.Matrix) (*effect.Surface, error) {
	var mask *effect.Surface
	var err error
	if p.s.SoftEdge > 0 && p.sil.flat {
		mask, err = p.softMask(ctx, g, tr)
	} else {
		mask, err = p.shadowSil.coverage(ctx, g, tr)
	}
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*effect.Surface, error) {
		mask.Release()
		return nil, err
	}
	if gl := p.s.Glow; gl != nil && gl.Radius > 0 && gl.Opacity > 0 {
		lut := effect.OpacityTransfer(gl.Opacity).Table()
		for _, outer := range []bool{false, true} {
			if outer && !p.twice {
				continue
			}
			m, err := p.glowMask(ctx, g, tr, outer)
			if err != nil {
				return fail(err)
			}
			for i, v := range m.Pix {
				m.Pix[i] = lut[v]
			}
			err = effect.Composite(ctx, mask, m, effect.Over)
			m.Release()
			if err != nil {
				return fail(err)
			}
		}
	}
	k := officefx.Gaussian(g.Span(p.s.Shadow.Blur / 3))
	if p.impress {
		k = effect.TentKernel(g.Span(p.s.Shadow.Blur))
	}
	if err := officefx.BlurEdge(ctx, mask, k); err != nil {
		return fail(err)
	}
	return mask, nil
}

// shadowSigma returns the deviation of the shadow's blur in points, for
// its grid ([effectPlan.grid]): a third of the radius on PowerPoint's
// rules, the deviation of the tent of the radius on Impress's.
func (p *effectPlan) shadowSigma() float64 {
	if p.impress {
		return tentSigma(p.s.Shadow.Blur)
	}
	return p.s.Shadow.Blur / 3
}

// textEffectPlan returns the plan of the effects of s, a shape that paints
// nothing but its text, on PowerPoint's rules over the slide area.
func (b *builder) textEffectPlan(s *Shape, area typeset.Rect) *effectPlan {
	return &effectPlan{
		s: s, area: area, page: &b.effectPixels, reduced: b.effectReduced,
	}
}

// textShadow returns the blurred outer shadow the shape's text casts on
// PowerPoint's rules (ECMA-376 Part 1, 20.1.8.45 outerShdw in the shape's
// effect list): the glyphs as they paint, text the text in the
// coordinates toSlide maps to the slide, drawn by [effect.Paint] through
// the shadow's transform about bounds (the shape's silhouette; the text's
// own reach when the shape paints nothing else), blurred by a Gaussian of
// a third of the radius at the radius the shape states, whatever the
// text's size, in the shadow's colour. It paints under the shape, so an
// opaque fill hides the part behind it; nil when nothing is drawn. The
// bitmap is an artifact and the text stays text.
//
// # Corpus evidence
//
//   - litho/pptx: deck-pitch prints in PowerPoint each card's shadow,
//     blurred 6 pt, 2 pt down at 20%, as two bitmaps under the card's
//     fill: the card's, and its text's over the lines' box; the edge of
//     the 60 pt "68%" rises from 10% to 90% over 5.3 pt, a Gaussian of
//     2.06 pt (a third of 6 pt is 2; the run rule's (size/80)^(2/3) would
//     give 1.65), and its 18 pt line reaches half the shadow's alpha.
func (p *effectPlan) textShadow(ctx context.Context, text []typeset.Fragment, toSlide typeset.Matrix, bounds typeset.Rect) typeset.Fragment {
	sh := p.s.Shadow
	reach, ok := textReach(text, toSlide)
	if !ok {
		return nil
	}
	if !numeric.Positive(bounds.Width) || !numeric.Positive(bounds.Height) {
		bounds = reach
	}
	tr := shadowMatrix(sh, bounds)
	box, ok := tr.Bounds(reach).Grow(sh.Blur).Intersect(p.area.Grow(sh.Blur))
	if !ok {
		return nil
	}
	sigma := sh.Blur / 3
	g, ok := p.grid(box, sigma, 0)
	if !ok {
		return nil
	}
	surfaces, err := effect.Paint(ctx, []effect.Content{{Fragments: text, Transform: toSlide.Then(tr), Grid: g.Place(), W: g.W, H: g.H}})
	if err != nil {
		return nil
	}
	cov, err := effect.AlphaOf(ctx, surfaces[0])
	surfaces[0].Release()
	if err != nil {
		return nil
	}
	defer cov.Release()
	if err := officefx.BlurEdge(ctx, cov, officefx.Gaussian(g.Span(sigma))); err != nil {
		return nil
	}
	c := typeset.Color(sh.Color)
	c.A = min(sh.Opacity, 1)
	img, err := officefx.Tinted(ctx, cov, c)
	if err != nil {
		return nil
	}
	return imageOn(ctx, g, img)
}

// textReach returns the slide area the runs of text may paint, mapped by
// m: each run's advances grown by its size across and from its ascent to
// its descent, as no glyph of a face reaches further; false for no run.
func textReach(frags []typeset.Fragment, m typeset.Matrix) (typeset.Rect, bool) {
	var out typeset.Rect
	found := false
	add := func(r typeset.Rect) {
		if !found {
			out, found = r, true
			return
		}
		out = out.Union(r)
	}
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Text:
			if len(f.Glyphs) == 0 || !numeric.PositiveFinite(f.Size) {
				continue
			}
			x0, x1 := math.Inf(1), math.Inf(-1)
			for _, g := range f.Glyphs {
				x0, x1 = min(x0, g.X), max(x1, g.X)
			}
			hs := f.HScale
			if hs == 0 {
				hs = 1
			}
			r := typeset.Rect{
				X: f.Origin.X + float64(x0*hs) - f.Size, Y: f.Origin.Y - float64(1.5*f.Size),
				Width: float64((x1-x0)*hs) + 2*f.Size, Height: 2 * f.Size,
			}
			add(m.Bounds(r))
		case *typeset.Group:
			t := f.Transform.OrIdentity()
			if r, ok := textReach(f.Content, t.Then(m)); ok {
				add(r)
			}
		}
	}
	return out, found && numeric.Positive(out.Width) && numeric.Positive(out.Height)
}

// innerShadow returns the bitmap of the inner shadow of s over its fills
// (ECMA-376 Part 1, 20.1.8.40 innerShdw), in the coordinates of fills,
// which toSlide maps to the slide: what lies outside the fills' silhouette
// moved against the shadow's offsets, blurred by a Gaussian of a third of
// its radius, kept where the silhouette is, in its colour at its opacity.
// It returns nil for a shape without one or without a fill, and on
// Impress's rules, which draw none.
//
// # Corpus evidence
//
//   - litho/pptx: effects-shadow prints in PowerPoint its inner shadow
//     blurred 5 pt, 4 pt toward 225 degrees, at 50% black as a bitmap over
//     the rounded rectangle's fill and under its line, darkest along the
//     top and left edges, half dark 2.9 pt in; its inner shadow blurred
//     15 pt with no offset fades from 82 of 255 at the outline, at 70%.
//   - litho/pptx: effects-shadow's two inner shadows, inside the fill's
//     straight edges, against PowerPoint's soft masks after the best
//     shift: the whole fill as the silhouette rms 0.54 and 1.14 levels,
//     the fill less its line of 1 pt 0.62 and 2.49. The shadow without an
//     offset, which fades from every edge, decides it. PowerPoint's
//     bitmaps sit 0.45 to 0.55 pt right of and below the shape, as its
//     outer shadows' do (up to 0.4 pt right, 0.4 to 0.5 pt below), which a
//     shadow faded on two sides cannot tell from a smaller silhouette.
//   - openxmlsdk/pptx: the panel of the theme Foundry, a fill of 65% alpha
//     under a black inner shadow blurred 9 pt, prints 0.76 of the
//     brightness of what is under it far from its edges in
//     webPr-WebProperties-Navigation and MultiChoiceTest_TP10165953.potx: the
//     shadow of a silhouette of 65% alpha is 35% black there, kept at 65%.
func (b *builder) innerShadow(s *Shape, fills []typeset.Fragment, toSlide typeset.Matrix) []typeset.Fragment {
	sh := s.InnerShadow
	if sh == nil || sh.Opacity <= 0 || len(fills) == 0 || b.doc.Effects == EffectsImpress {
		return nil
	}
	back, ok := invert(toSlide)
	if !ok {
		return nil
	}
	sil := silhouetteOf(fills, toSlide)
	if sil == nil {
		return nil
	}
	p := &effectPlan{
		s: s, sil: sil, page: &b.effectPixels, reduced: b.effectReduced, bitmaps: &b.effectBitmaps,
	}
	dx, dy := sh.OffsetX, sh.OffsetY
	margin := detmath.Hypot(dx, dy) + max(sh.Blur, 0)
	if !numeric.Finite(margin) {
		return nil
	}
	g, ok := p.grid(sil.bounds.Grow(margin), sh.Blur/3, 0)
	if !ok {
		return nil
	}
	alpha := 1.0
	if s.Fill.Kind == FillSolid {
		alpha = min(max(s.Fill.Color.A, 0), 1)
	}
	img := p.bitmap(b.ctx, "inner shadow", g, typeset.Identity, nil, func() (*image.NRGBA, error) {
		cov, err := sil.coverage(b.ctx, g, typeset.Identity)
		if err != nil {
			return nil, err
		}
		if alpha < 1 {
			if err := officefx.FadeCoverage(b.ctx, g, cov, alpha); err != nil {
				cov.Release()
				return nil, err
			}
		}
		mask, err := officefx.InnerMask(b.ctx, g, cov, dx, dy, sh.Blur)
		cov.Release()
		if err != nil {
			return nil, err
		}
		defer mask.Release()
		c := typeset.Color(sh.Color)
		c.A = min(sh.Opacity, 1)
		return officefx.Tinted(b.ctx, mask, c)
	}, alpha)
	if img == nil {
		return nil
	}
	return group(back, []typeset.Fragment{img})
}

// reflection returns the bitmap of the shape's reflection in slide
// coordinates (ECMA-376 Part 1, 20.1.8.50 reflection): content, what the
// shape paints with its text, in the coordinates toSlide maps to the
// slide, drawn by [effect.Paint] through the reflection's scale and
// offsets, blurred by a Gaussian of a third of its radius, faded from its
// start opacity to its end opacity between its positions along its fade
// direction across the copy; nil when it covers nothing.
//
// # Corpus evidence
//
//   - litho/pptx: effects-glow-softedge-reflection prints in PowerPoint
//     each reflection as a bitmap of the shape mirrored about its bottom,
//     at 100 pixels an inch, under the shape and under its shadow and glow.
func (p *effectPlan) reflection(ctx context.Context, content []typeset.Fragment, toSlide typeset.Matrix) typeset.Fragment {
	rf := p.s.Reflection
	if rf.StartOpacity <= 0 && rf.EndOpacity <= 0 {
		return nil
	}
	mirror := shadowMatrix(&Shadow{ScaleX: rf.ScaleX, ScaleY: rf.ScaleY, OffsetX: rf.OffsetX, OffsetY: rf.OffsetY}, p.sil.bounds)
	copied := mirror.Bounds(p.sil.bounds)
	blurRad := max(rf.Blur, 0)
	box, ok := copied.Grow(blurRad).Intersect(p.area.Grow(blurRad))
	if !ok {
		return nil
	}
	g, ok := p.grid(box, blurRad/3, 0)
	if !ok {
		return nil
	}
	surfaces, err := effect.Paint(ctx, []effect.Content{{
		Fragments: content, Transform: toSlide.Then(mirror),
		Grid: g.Place(), W: g.W, H: g.H,
	}})
	if err != nil {
		return nil
	}
	s := surfaces[0]
	defer s.Release()
	if err := officefx.BlurEdge(ctx, s, officefx.Gaussian(g.Span(blurRad/3))); err != nil {
		return nil
	}
	x0, y0, x1, y1 := fadeLine(copied, rf)
	px := g.Pixels()
	sx0, sy0 := px.ApplyXY(x0, y0)
	sx1, sy1 := px.ApplyXY(x1, y1)
	if err := effect.AlphaRamp(ctx, s, sx0, sy0, sx1, sy1, rf.StartOpacity, rf.EndOpacity); err != nil {
		return nil
	}
	img, err := officefx.Straight(ctx, s)
	if err != nil {
		return nil
	}
	return imageOn(ctx, g, img)
}

// fadeLine returns where a reflection's fade starts and ends in slide
// points: along its fade direction across the copy r, at its start and end
// positions of the copy's extent that way.
func fadeLine(r typeset.Rect, rf *Reflection) (x0, y0, x1, y1 float64) {
	sin, cos := detmath.Sincos(rf.FadeDir * math.Pi / 180)
	if !numeric.Finite(sin) || !numeric.Finite(cos) {
		sin, cos = 1, 0
	}
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	// The copy's extent along the direction, from its centre.
	half := float64((float64(math.Abs(cos)*r.Width) + float64(math.Abs(sin)*r.Height)) / 2)
	at := func(pos float64) (float64, float64) {
		t := -half + float64(pos*2*half)
		return cx + float64(t*cos), cy + float64(t*sin)
	}
	x0, y0 = at(rf.StartPos)
	x1, y1 = at(rf.EndPos)
	return x0, y0, x1, y1
}

// contentBitmap returns the shape drawn as a bitmap in slide coordinates
// for the effects that read what it paints (ECMA-376 Part 1, 20.1.8.15
// blur, 20.1.8.29 fillOverlay, and 20.1.8.53 softEdge over a shading or
// a picture), applied in the order of the effect list: own, what the
// shape paints but its text, in the coordinates toSlide maps to the
// slide, drawn by [effect.Paint], blurred by a Gaussian of a third of the
// blur's radius, blended with over, what the overlay paints ([overlay]),
// over the shape's outline, then faded by the soft edge. A blur that grows
// reaches its radius past the shape's bounds; one that does not is cut
// there. It returns nil when nothing is drawn.
//
// # Corpus evidence
//
//   - litho/pptx: effects-glow-softedge-reflection prints in PowerPoint its
//     blurred rectangle, its rectangle under a multiplied red overlay and
//     its picture with a soft edge each as one bitmap in place of the
//     shape, the blurred one over its box grown by the radius.
func (p *effectPlan) contentBitmap(ctx context.Context, own, over []typeset.Fragment, toSlide typeset.Matrix) typeset.Fragment {
	s := p.s
	var reach, sigma, morph float64
	if bl := s.Blur; bl != nil {
		sigma = bl.Radius / 3
		if bl.Grow {
			reach = bl.Radius
		}
	}
	if s.SoftEdge > 0 {
		if sg := s.SoftEdge / 3; sigma == 0 || sg < sigma {
			sigma = sg
		}
		_, morph = officefx.PowerPoint.SoftSize(s.SoftEdge)
	}
	box, ok := p.sil.bounds.Grow(reach).Intersect(p.area.Grow(reach))
	if !ok {
		return nil
	}
	g, ok := p.grid(box, sigma, morph)
	if !ok {
		return nil
	}
	return p.bitmap(ctx, "content", g, toSlide, [][]typeset.Fragment{own, over}, func() (*image.NRGBA, error) {
		contents := []effect.Content{{Fragments: own, Transform: toSlide, Grid: g.Place(), W: g.W, H: g.H}}
		if len(over) > 0 {
			contents = append(contents, effect.Content{Fragments: over, Transform: toSlide, Grid: g.Place(), W: g.W, H: g.H})
		}
		surfaces, err := effect.Paint(ctx, contents)
		if err != nil {
			return nil, err
		}
		for _, sf := range surfaces {
			defer sf.Release()
		}
		out := surfaces[0]
		if bl := s.Blur; bl != nil {
			if err := officefx.BlurContent(ctx, g, out, bl.Radius); err != nil {
				return nil, err
			}
		}
		if len(over) > 0 {
			// The overlay fills the shape its fill does, whatever that fill's
			// alpha; over a picture, or what a blur has spread, it paints where
			// they do.
			var cover *effect.Surface
			if s.Kind != KindPicture && s.Blur == nil {
				if cover, err = g.Coverage(ctx, p.sil.filledAsDrawn(), typeset.Identity); err != nil {
					return nil, err
				}
				defer cover.Release()
			}
			if err := officefx.OverlayContent(ctx, out, surfaces[1], cover, officefx.BlendOf(s.FillOverlay.Mode)); err != nil {
				return nil, err
			}
		}
		if s.SoftEdge > 0 {
			if err := p.fadeContent(ctx, g, out); err != nil {
				return nil, err
			}
		}
		return officefx.Straight(ctx, out)
	})
}

// overlay returns what the fill overlay of s paints, nil for none: its fill
// fitted to box, the shape's box, over that box and its size around it, so
// that a path past the box is overlaid too.
//
// # Corpus evidence
//
//   - govdocs/pptx: 216/216690.pptx, 216/216691.pptx and 242/242658.pptx
//     print the band at the foot of their slides in PowerPoint with a
//     multiplied gradient of seven stops over its own gradient.
func (b *builder) overlay(s *Shape, box typeset.Rect) []typeset.Fragment {
	if s.FillOverlay == nil {
		return nil
	}
	return b.fill(&s.FillOverlay.Fill, box, typeset.RectOps(box.Grow(max(box.Width, box.Height))), shape.FillNorm)
}

// fadeContent fades the content surface c by the shape's soft edge, in
// place: each pixel times the fade, which leaves the content's own
// coverage to its alpha.
func (p *effectPlan) fadeContent(ctx context.Context, g officefx.Grid, c *effect.Surface) error {
	fade, err := p.softFade(ctx, g, typeset.Identity, false)
	if err != nil {
		return err
	}
	defer fade.Release()
	return effect.Mask(ctx, c, fade)
}
