package shape

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// PaintKind is how an area is painted.
type PaintKind uint8

// The paint kinds (ECMA-376 Part 1, 20.1.8 the fill properties; ODF 1.3
// Part 3, 20.182 draw:fill).
const (
	PaintNone PaintKind = iota
	PaintSolid
	PaintGradient
	PaintPicture
	PaintPattern
)

// Paint is a fill as plain values, for [Fill].
type Paint struct {
	// Kind says which of the fields below paint.
	Kind PaintKind
	// Color is a PaintSolid's colour, a PaintPattern's foreground, and
	// the colour a PaintPicture is painted over: the outline is filled
	// with it first, at its own alpha, unless that alpha is 0.
	Color typeset.Color
	// Background is a PaintPattern's background.
	Background typeset.Color
	// Stops are a PaintGradient's stops, by position in [0, 1]; Angle
	// is a linear gradient's direction in degrees, clockwise from the
	// positive x axis (20.1.8.41 lin ang); Radial makes the gradient run
	// from the box's centre, stop 0, to its corners, stop 1, instead,
	// along ellipses.
	Stops  []typeset.ColorStop
	Angle  float64
	Radial bool
	// Scaled turns a linear gradient's direction with the proportions of
	// the box, as if it were drawn in a square stretched to the box: at 45
	// degrees each colour runs along the parallel to the box's diagonal.
	Scaled bool
	// Circle makes a Radial gradient run along circles instead, from the
	// centre of the rectangle Tile, stop 0, to its corners, stop 1
	// (20.1.10.67 ST_PathShadeType circle). Tile is that rectangle's
	// insets from the box's left, top, right and bottom edges as
	// fractions of the box's width and height, a negative one past the
	// box (20.1.8.59 tileRect); the zero value, and a rectangle of no
	// area, is the box.
	Circle bool
	Tile   [4]float64
	// Rect makes the gradient run from a point of the box, stop 0, to its
	// edges, stop 1, along rectangles (20.1.10.67 ST_PathShadeType rect);
	// it takes over Radial. Off is where that point, or the centre of the
	// ellipses of a Radial gradient, which keep their size, lies from the
	// box's centre, in halves of its width and height, from -1 to 1.
	Rect bool
	Off  [2]float64
	// Rings, when set, makes a PaintGradient run along them instead of the
	// above.
	Rings *Rings
	// Picture is a PaintPicture's image, stretched over the box unless
	// TileWidth and TileHeight, in points, are both positive, which
	// repeat it from the box's corner at that size.
	Picture               *typeset.ImageSource
	TileWidth, TileHeight float64
	// FillRect is the rectangle a stretched picture fills: its insets
	// from the box's left, top, right and bottom edges as fractions of
	// the box's width and height, a negative one past the box, cut off
	// (20.1.8.30 fillRect). The zero value is the box.
	FillRect [4]float64
	// Opacity is a PaintPicture's constant alpha, from 0 to 1, as
	// [typeset.Group] reads it: zero is replaced by 1.
	Opacity float64
	// Upright is the turn, in degrees clockwise, that the box's owner
	// applies to it and a stretched PaintPicture or a linear
	// PaintGradient does not follow: the picture is stretched over the
	// bounding box of the box so turned, and the gradient runs across it,
	// upright on the page, about the box's centre. Zero turns the fill
	// with the box.
	Upright float64
	// Page makes a PaintGradient keep upright on the page whatever turns,
	// mirrors or skews the shape it fills ([Paint.Placed]), and run over the
	// bounds of its outlines there instead of the box.
	Page PageFit
	// place and span are those of Placed: the transform the outlines are
	// painted under, and their bounds on the page, nil for those of the one
	// outline filled.
	place typeset.Matrix
	span  *typeset.Rect
	// ctx carries the budget the rings of the paint and its recolored stops
	// are charged to, nil for none.
	ctx context.Context //nolint:containedctx // A paint is placed for one drawing, which its context lasts for.
	// Pattern is a PaintPattern's preset (20.1.10.51 ST_PresetPatternVal:
	// "pct50", "dkUpDiag", ...).
	Pattern string
	// Fade, when set, is a PaintGradient that makes the fill as opaque at each
	// point as its own stops are there ([Faded]); nil for none.
	Fade *Paint
}

// PageFit is what an upright gradient runs over on the page.
type PageFit uint8

// The page fits: none, for a gradient that turns with its box, the bounds of
// all the outlines of its shape, filled or not, and those of the outline it
// fills alone.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: linear, rectangular, ellipsoid and radial
//     gradients of turned, skewed and upside-down rectangles, ellipses,
//     polygons and custom shapes print upright, across the bounds of the
//     outline and not of its box. The gradient of a custom shape of two paths
//     runs across both, an unfilled one included, and its opacity gradient
//     across each.
const (
	PageFitNone PageFit = iota
	PageFitShape
	PageFitOutline
)

// Placed returns p for a shape of the outlines paths painted under the
// transform place, up to a move, which the [Paint.Page] of p and of its fade
// need: without it they are taken as painted upright. The rings of the gradient
// and the stops made for a fade or a shade of it are charged to the budget of
// ctx ([limits.TakeDrawn]), whose refusal leaves them out and stops the
// conversion.
func (p Paint) Placed(ctx context.Context, place typeset.Matrix, paths []Path) Paint {
	if p.Fade != nil {
		p.Fade = new(p.Fade.Placed(ctx, place, paths))
	}
	p.ctx = ctx
	place.E, place.F = 0, 0
	p.place, p.span = place, nil
	if p.Page != PageFitShape {
		return p
	}
	for _, path := range paths {
		b, ok := typeset.OpsBounds(typeset.MapOps(path.Ops, place))
		switch {
		case !ok:
		case p.span == nil:
			p.span = &b
		default:
			p.span = new(p.span.Union(b))
		}
	}
	return p
}

// onPage returns what fills the outline ops with the gradient p, drawn upright
// on the page and mapped back.
func (p Paint) onPage(ops []typeset.PathOp) []typeset.Fragment {
	place := p.place.OrIdentity()
	back, ok := place.Invert()
	if !ok {
		// An area flat on the page shows no fill.
		return nil
	}
	ops = typeset.MapOps(ops, place)
	box, ok := typeset.OpsBounds(ops)
	if !ok {
		return nil
	}
	if p.span != nil {
		box = *p.span
	}
	p.Page = PageFitNone
	out := Fill(ops, box, p)
	if place == typeset.Identity || len(out) == 0 {
		return out
	}
	return []typeset.Fragment{&typeset.Group{Transform: back, Opacity: 1, Content: out}}
}

// Fill returns the fragments that paint the interior of the outline ops,
// fitted to box, with p, filled by [FillRule]:
//
//   - a solid colour as a flat fill;
//   - a gradient as a [typeset.Shading]: linear across the box at the
//     angle, the axis long enough that the corners of the box, or of the
//     bounding box an upright one is drawn in, meet stops 0 and 1, or
//     radial as an ellipse or a circle; a box with no area paints its first
//     stop;
//   - a picture stretched over the box, or tiled, clipped to the outline,
//     over p.Color when that has any alpha;
//   - a pattern as its background, then its foreground: the line
//     patterns (horizontal, vertical, diagonal, grids, crosses) as lines
//     at the preset's pitch and weight, the others as the foreground at
//     the preset's ink coverage.
//
// A color or a gradient that is transparent throughout paints nothing, and so
// does an outline that encloses no area, a line: a renderer would draw its
// zero-width fill as a hairline. A picture's source rectangle and tile
// alignment are not modelled, nor is the turn of a radial gradient's box.
//
// Fill takes no context: it reads ops in passes linear in their length,
// and makes at most [maxPictureTiles] tiles or [maxPatternLines] pattern
// lines.
func Fill(ops []typeset.PathOp, box typeset.Rect, p Paint) []typeset.Fragment {
	if !hasArea(ops) {
		return nil
	}
	if fade := p.Fade; fade != nil {
		p.Fade = nil
		return Faded(ops, box, *fade, Fill(ops, box, p))
	}
	flat := func(c typeset.Color) *typeset.Path {
		return &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: c, Rule: FillRule}}
	}
	switch p.Kind {
	case PaintSolid:
		if p.Color.A <= 0 {
			return nil
		}
		return []typeset.Fragment{flat(p.Color)}
	case PaintGradient:
		if p.Page != PageFitNone {
			return p.onPage(ops)
		}
		stops, _ := NormalStops(p.Stops)
		if !slices.ContainsFunc(stops, func(s typeset.ColorStop) bool { return s.Color.A > 0 }) {
			return nil
		}
		if p.Rings != nil {
			return p.Rings.fill(p.ctx, ops, box, stops)
		}
		if p.Rect {
			if frags := rectGradient(ops, box, stops, p.Off); frags != nil {
				return frags
			}
		}
		sh := gradientShading(box, stops, p)
		if sh == nil {
			return Fill(ops, box, Paint{Kind: PaintSolid, Color: stops[0].Color})
		}
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule, Shading: sh}}}
	case PaintPicture:
		if p.Picture == nil || box.Width <= 0 || box.Height <= 0 {
			return nil
		}
		var content []typeset.Fragment
		if upright(p) && !tiled(p) {
			content = uprightPicture(box, p)
		} else {
			content = pictureTiles(box, p)
		}
		pic := &typeset.Group{
			Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule}},
			Opacity: p.Opacity,
			Content: content,
		}
		if p.Color.A > 0 {
			return []typeset.Fragment{flat(p.Color), pic}
		}
		return []typeset.Fragment{pic}
	case PaintPattern:
		return patternFill(ops, box, p, flat)
	case PaintNone:
	}
	return nil
}

// Faded returns content, which fills the outline ops fitted to box, as opaque
// at each point as the gradient fade is there: a group under a soft mask that
// holds the gradient in gray, white where it is opaque (ISO 32000-1, 11.5.3).
func Faded(ops []typeset.PathOp, box typeset.Rect, fade Paint, content []typeset.Fragment) []typeset.Fragment {
	area, ok := typeset.OpsBounds(ops)
	if len(content) == 0 || !ok {
		return content
	}
	if fade.Page != PageFitNone && fade.span == nil {
		// The bounds of the outline on the page, not those of area there.
		if b, ok := typeset.OpsBounds(typeset.MapOps(ops, fade.place.OrIdentity())); ok {
			fade.span = &b
		}
	}
	fade = fade.recolored(func(c typeset.Color) typeset.Color { return typeset.Color{R: c.A, G: c.A, B: c.A, A: 1} })
	return []typeset.Fragment{&typeset.Group{
		Opacity: 1,
		Transparency: &typeset.TransparencyGroup{Mask: &typeset.SoftMask{
			Kind: typeset.MaskLuminosity, Content: Fill(typeset.RectOps(area), box, fade),
		}},
		Content: content,
	}}
}

// hasArea reports whether the outline ops encloses any area: the
// shoelace sum of each subpath over its points, Bézier control points
// included, taken from the subpath's first point, is not zero.
func hasArea(ops []typeset.PathOp) bool {
	var area, sub float64
	var first, last typeset.Point
	open := false
	add := func(p typeset.Point) {
		// From the subpath's first point: far from the origin, the
		// products of absolute coordinates cancel to nothing.
		ax, ay := last.X-first.X, last.Y-first.Y
		bx, by := p.X-first.X, p.Y-first.Y
		sub += float64(ax*by) - float64(bx*ay)
		last = p
	}
	closeSub := func() {
		if open {
			add(first)
			area += math.Abs(sub)
		}
		sub, open = 0, false
	}
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			closeSub()
			first, last, open = op.P[0], op.P[0], true
		case typeset.LineTo:
			add(op.P[0])
		case typeset.CurveTo:
			add(op.P[0])
			add(op.P[1])
			add(op.P[2])
		case typeset.ClosePath:
			closeSub()
		}
	}
	closeSub()
	return area > 1e-9
}

// NormalStops returns the stops in sorted by position, clamped to [0, 1],
// with a stop at each end, as a shading needs; nil for none. More than
// [typeset.MaxShadingStops] are fitted ([typeset.FitStops]): sampled then says
// whether they show other colors. Stops that need none of this are returned as
// they are, for every outline filled with one list to share it: don't change
// them.
//
// [Fill] and [GradientStroke] say nothing of stops sampled here: a reader holds
// a gradient to that many and warns of the ones past them, and what is left is
// at most the two ends just added.
func NormalStops(in []typeset.ColorStop) (stops []typeset.ColorStop, sampled bool) {
	if normal(in) {
		return in, false
	}
	s := make([]typeset.ColorStop, 0, len(in)+2)
	for _, st := range in {
		if !numeric.Finite(st.Offset) {
			continue
		}
		st.Offset = math.Max(0, math.Min(1, st.Offset))
		s = append(s, st)
	}
	if len(s) == 0 {
		return nil, false
	}
	slices.SortStableFunc(s, func(a, b typeset.ColorStop) int { return cmp.Compare(a.Offset, b.Offset) })
	if s[0].Offset > 0 {
		s = append([]typeset.ColorStop{{Offset: 0, Color: s[0].Color}}, s...)
	}
	if last := s[len(s)-1]; last.Offset < 1 || len(s) == 1 {
		s = append(s, typeset.ColorStop{Offset: 1, Color: last.Color})
	}
	return typeset.FitStops(s)
}

// normal reports whether a shading takes stops as they are ([NormalStops]).
func normal(stops []typeset.ColorStop) bool {
	n := len(stops)
	if n < 2 || n > typeset.MaxShadingStops || stops[0].Offset != 0 || stops[n-1].Offset != 1 {
		return false
	}
	for i, s := range stops[1:] {
		if !(stops[i].Offset <= s.Offset) {
			return false
		}
	}
	return true
}

// recolored returns p with each color of its stops passed through f, in a list
// of its own, which is charged to the budget the paint is drawn under
// ([Paint.Placed]). One the budget refuses leaves p without stops and stops the
// conversion.
func (p Paint) recolored(f func(typeset.Color) typeset.Color) Paint {
	in := p.Stops
	p.Stops = nil
	if p.ctx != nil && !limits.TakeDrawn(p.ctx, 1, typeset.StopsCost(len(in)), "gradient stops") {
		return p
	}
	p.Stops = make([]typeset.ColorStop, len(in))
	for i, s := range in {
		p.Stops[i] = typeset.ColorStop{Offset: s.Offset, Color: f(s.Color)}
	}
	return p
}

// minGradientHalf is half the shortest gradient drawn, in points: a gradient
// across a level line comes out this short of zero, not zero, from the cosine
// of its angle.
const minGradientHalf = 1e-6

// gradientShading returns the shading of p, a gradient of the stops stops,
// over box, nil when the box has no length the gradient runs along: a level
// line's box has no height and takes a gradient along it, not one across it.
func gradientShading(box typeset.Rect, stops []typeset.ColorStop, p Paint) *typeset.Shading {
	if box.Width < 0 || box.Height < 0 || p.Radial && (box.Width == 0 || box.Height == 0) || !numeric.Finite(p.Angle) {
		return nil
	}
	if p.Radial {
		// The unit circle scaled to the outermost ellipse or circle.
		m := typeset.Matrix{
			A: box.Width / math.Sqrt2, D: box.Height / math.Sqrt2,
			E: placedAt(box.X, box.Width, p.Off[0]), F: placedAt(box.Y, box.Height, p.Off[1]),
		}
		if p.Circle {
			m = circleThrough(box, p.Tile)
		}
		return &typeset.Shading{Kind: typeset.Radial, ToRadius: 1, Stops: stops, Transform: m}
	}
	cx, cy := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	a := p.Angle * math.Pi / 180
	dx, dy := detmath.Cos(a), detmath.Sin(a)
	w, h, sin, cos := box.Width, box.Height, 0.0, 1.0
	if upright(p) {
		w, h, sin, cos = turnedBox(box, p.Upright)
	}
	if p.Scaled && w > 0 && h > 0 { // A level line has no proportions.
		dx, dy = dx*h, dy*w
		n := detmath.Hypot(dx, dy)
		dx, dy = dx/n, dy/n
	}
	half := (float64(w*math.Abs(dx)) + float64(h*math.Abs(dy))) / 2
	if half <= minGradientHalf {
		return nil
	}
	// Turned back by Upright, as uprightPicture turns its picture.
	dx, dy = float64(dx*cos)+float64(dy*sin), float64(dy*cos)-float64(dx*sin)
	return &typeset.Shading{
		Kind:  typeset.Axial,
		From:  typeset.Point{X: cx - float64(dx*half), Y: cy - float64(dy*half)},
		To:    typeset.Point{X: cx + float64(dx*half), Y: cy + float64(dy*half)},
		Stops: stops,
	}
}

// placedAt returns the place off halves of size from the middle of the side
// of a box from start, size long, on the box.
func placedAt(start, size, off float64) float64 {
	return start + float64(size/2*(1+max(-1, min(1, off))))
}

// circleThrough returns the unit circle's map onto the circle through the
// corners of the rectangle of insets tile in box ([Paint] Tile), of the box
// for one of no area.
func circleThrough(box typeset.Rect, tile [4]float64) typeset.Matrix {
	x, y := box.X+float64(tile[0]*box.Width), box.Y+float64(tile[1]*box.Height)
	w, h := box.X+box.Width-float64(tile[2]*box.Width)-x, box.Y+box.Height-float64(tile[3]*box.Height)-y
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		x, y, w, h = box.X, box.Y, box.Width, box.Height
	}
	r := detmath.Hypot(w, h) / 2
	return typeset.Matrix{A: r, D: r, E: x + float64(w/2), F: y + float64(h/2)}
}

// rectGradient returns a rectangle path gradient over box clipped to ops:
// the four triangles between the point off of the box ([Paint] Off) and its
// edges, each shaded from the point, stop 0, to its edge, stop 1. nil when
// the box has no area.
//
// # Corpus evidence
//
//   - litho/docx shapes-fills-lines: Word fills a path rect gradient of
//     FFC000 at 0 and 7030A0 at 1 orange at the centre and purple at every
//     edge, the seams running from the corners to the centre.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/O12_templates/Brochure_TP10072667.dotx:
//     Word fills a rectangle whose point is its bottom left corner in two
//     triangles, a seam running from that corner to the opposite one.
//   - openxmlsdk/xlsx O14ISOStrict/Excel/xl8galry.xlsx: Excel fills the
//     chart area of a path rect gradient whose fillToRect is l and b 100%
//     from its top right corner.
func rectGradient(ops []typeset.PathOp, box typeset.Rect, stops []typeset.ColorStop, off [2]float64) []typeset.Fragment {
	if box.Width <= 0 || box.Height <= 0 {
		return nil
	}
	c := typeset.Point{X: placedAt(box.X, box.Width, off[0]), Y: placedAt(box.Y, box.Height, off[1])}
	var content []typeset.Fragment
	tl, tr := typeset.Point{X: box.X, Y: box.Y}, typeset.Point{X: box.X + box.Width, Y: box.Y}
	br, bl := typeset.Point{X: tr.X, Y: box.Y + box.Height}, typeset.Point{X: box.X, Y: box.Y + box.Height}
	tri := func(a, b typeset.Point, edge typeset.Point) {
		if edge == c {
			// The point lies on the edge.
			return
		}
		content = append(content, &typeset.Path{
			Ops: []typeset.PathOp{
				{Kind: typeset.MoveTo, P: [3]typeset.Point{c}},
				{Kind: typeset.LineTo, P: [3]typeset.Point{a}},
				{Kind: typeset.LineTo, P: [3]typeset.Point{b}},
				{Kind: typeset.ClosePath},
			},
			Fill: &typeset.Fill{Rule: typeset.NonZero, Shading: &typeset.Shading{Kind: typeset.Axial, From: c, To: edge, Stops: stops}},
		})
	}
	tri(tl, tr, typeset.Point{X: c.X, Y: box.Y})
	tri(tr, br, typeset.Point{X: tr.X, Y: c.Y})
	tri(br, bl, typeset.Point{X: c.X, Y: br.Y})
	tri(bl, tl, typeset.Point{X: box.X, Y: c.Y})
	return []typeset.Fragment{&typeset.Group{
		Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule}},
		Content: content,
	}}
}

// maxPictureTiles is the copies of a tiled picture past which they are drawn as
// one tiling pattern ([Tiled]).
const maxPictureTiles = 4096

// MaxTileCells caps the cells of a tiling pattern over its area, which a
// reader paints one by one. Anti-DoS guard, not spec-mandated: a slide tiled
// with a 2-point texture takes about 120,000 cells. Past the cap a square cell
// on a 960 by 540 point slide is under a point across, too small to show a
// texture: [Fill] doubles its size until the cells fit.
//
// # Corpus evidence
//
//   - All corpora: the smallest texture a slide tiles is of 2 points.
const MaxTileCells = 1 << 20

// Tiled returns the path filling area with a tiling pattern (ISO 32000-1,
// 8.7.3.1) of one cell, at the place and size of cell, that content draws from
// (0, 0).
func Tiled(area, cell typeset.Rect, content []typeset.Fragment) *typeset.Path {
	return &typeset.Path{Ops: typeset.RectOps(area), Fill: &typeset.Fill{Tiling: &typeset.Tiling{
		Content: content, Width: cell.Width, Height: cell.Height, XStep: cell.Width, YStep: cell.Height,
		Transform: typeset.Translate(cell.X, cell.Y),
	}}}
}

// pictureTiles places a picture fill's image over box.
func pictureTiles(box typeset.Rect, p Paint) []typeset.Fragment {
	tw, th := p.TileWidth, p.TileHeight
	if tiled(p) && tilesOver(box, tw, th) > maxPictureTiles {
		tw, th, _ = TileSize(box, tw, th)
		return []typeset.Fragment{Tiled(box, typeset.Rect{X: box.X, Y: box.Y, Width: tw, Height: th}, []typeset.Fragment{&typeset.Image{Rect: typeset.Rect{Width: tw, Height: th}, Source: p.Picture}})}
	} else if tiled(p) {
		var out []typeset.Fragment
		for y := box.Y; y < box.Y+box.Height; y += th {
			for x := box.X; x < box.X+box.Width; x += tw {
				out = append(out, &typeset.Image{Rect: typeset.Rect{X: x, Y: y, Width: tw, Height: th}, Source: p.Picture})
				if !moves(x, tw) {
					break
				}
			}
			if !moves(y, th) {
				break
			}
		}
		return out
	}
	r := box
	if f := p.FillRect; f != [4]float64{} {
		fw, fh := 1-f[0]-f[2], 1-f[1]-f[3]
		if fw > 0 && fh > 0 {
			r = typeset.Rect{
				X: float64(box.X + float64(f[0]*box.Width)), Y: float64(box.Y + float64(f[1]*box.Height)),
				Width: float64(fw * box.Width), Height: float64(fh * box.Height),
			}
		}
	}
	return []typeset.Fragment{&typeset.Image{Rect: r, Source: p.Picture}}
}

// tiled reports a picture paint that repeats its picture.
func tiled(p Paint) bool {
	return numeric.PositiveFinite(p.TileWidth) && numeric.PositiveFinite(p.TileHeight)
}

// upright reports whether p does not follow the turn of its box.
func upright(p Paint) bool {
	return numeric.Finite(p.Upright) && math.Mod(p.Upright, 360) != 0
}

// turnedBox returns the size of the bounding box of box turned by turn
// degrees, and the turn's sine and cosine.
func turnedBox(box typeset.Rect, turn float64) (w, h, sin, cos float64) {
	sin, cos = detmath.SincosDegrees(turn)
	w = math.Abs(float64(box.Width*cos)) + math.Abs(float64(box.Height*sin))
	h = math.Abs(float64(box.Width*sin)) + math.Abs(float64(box.Height*cos))
	return w, h, sin, cos
}

// uprightPicture returns the stretched picture of p over the bounding
// box of box turned by p.Upright about its centre, turned back by as
// much, so that it stands upright once its owner turns box.
func uprightPicture(box typeset.Rect, p Paint) []typeset.Fragment {
	w, h, sin, cos := turnedBox(box, p.Upright)
	cx, cy := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	bb := typeset.Rect{X: cx - float64(w/2), Y: cy - float64(h/2), Width: w, Height: h}
	// The turn back, -Upright, about the centre: y runs downward, so a
	// clockwise turn by t maps (x, y) to (x cos t - y sin t, x sin t +
	// y cos t).
	m := typeset.Matrix{A: cos, B: -sin, C: sin, D: cos}
	m.E = cx - float64(m.A*cx) - float64(m.C*cy)
	m.F = cy - float64(m.B*cx) - float64(m.D*cy)
	return []typeset.Fragment{&typeset.Group{Transform: m, Content: pictureTiles(bb, p)}}
}

// moves reports whether adding step to the coordinate v changes it. Far
// enough from the origin a small step rounds back to v, and a loop that
// steps across a box there would never end.
func moves(v, step float64) bool { return v+step != v }

// patternPixel is the size of one pixel of a preset pattern's 8 by 8
// tile: Office draws the tile at 96 pixels to the inch.
const patternPixel = 0.75

// linePattern is a preset pattern drawn as lines: each direction's lines
// every pitch pixels, weight pixels wide, dashed when dash is set.
type linePattern struct {
	horz, vert, down, up bool
	pitch, weight        float64
	dash                 bool
}

// linePatterns are the line patterns of 20.1.10.51, by name, as their 8 by
// 8 tiles draw them. A diagonal's weight counts the pixels it inks along a
// row, so its stroke is that weight over the square root of 2.
//
// # Corpus evidence
//
//   - litho/pptx: fill-pattern's PowerPoint reference inks a quarter of
//     ltDnDiag, half of dkDnDiag and three eighths of wdDnDiag, and 0.175
//     of dnDiag and upDiag, which this table draws as lines 1.4 pixels wide
//     every 8; drawn so, every line swatch's mean grey lies within 11 of
//     the reference's on 255 but diagCross's, 18 lighter.
var linePatterns = map[string]linePattern{ // a read-only spec table, ECMA-376 Part 1, 20.1.10.51.
	"horz": {horz: true, pitch: 8, weight: 1}, "vert": {vert: true, pitch: 8, weight: 1},
	"ltHorz": {horz: true, pitch: 4, weight: 1}, "ltVert": {vert: true, pitch: 4, weight: 1},
	"dkHorz": {horz: true, pitch: 4, weight: 2}, "dkVert": {vert: true, pitch: 4, weight: 2},
	"narHorz": {horz: true, pitch: 2, weight: 1}, "narVert": {vert: true, pitch: 2, weight: 1},
	"dashHorz": {horz: true, pitch: 4, weight: 1, dash: true}, "dashVert": {vert: true, pitch: 4, weight: 1, dash: true},
	"dnDiag": {down: true, pitch: 8, weight: 1.4}, "upDiag": {up: true, pitch: 8, weight: 1.4},
	"ltDnDiag": {down: true, pitch: 4, weight: 1}, "ltUpDiag": {up: true, pitch: 4, weight: 1},
	"dkDnDiag": {down: true, pitch: 4, weight: 2}, "dkUpDiag": {up: true, pitch: 4, weight: 2},
	"wdDnDiag": {down: true, pitch: 8, weight: 3}, "wdUpDiag": {up: true, pitch: 8, weight: 3},
	"dashDnDiag": {down: true, pitch: 4, weight: 1, dash: true}, "dashUpDiag": {up: true, pitch: 4, weight: 1, dash: true},
	"cross": {horz: true, vert: true, pitch: 8, weight: 1}, "lgGrid": {horz: true, vert: true, pitch: 8, weight: 1},
	"smGrid": {horz: true, vert: true, pitch: 4, weight: 1}, "diagCross": {down: true, up: true, pitch: 8, weight: 1},
}

// patternCoverage is the share of a preset pattern's tile its foreground
// inks, for the patterns drawn as a blend (20.1.10.51), as Office prints
// them: the percentage presets do not ink their nominal share.
//
// # Corpus evidence
//
//   - litho/pptx: fill-pattern's PowerPoint reference, each swatch's mean
//     grey between its background's and its foreground's, inks pct5 0.04,
//     pct10 0.07, pct20 0.13, pct25 0.25, pct30 0.38, pct40 0.47, pct50
//     0.50, pct60 0.63, pct70 0.75, pct75 0.88, pct80 0.94, pct90 0.97, and
//     the shares this table gives the others to within 0.01.
var patternCoverage = map[string]float64{ // a read-only table of Office's preset tiles, ECMA-376 Part 1, 20.1.10.51.
	"pct5": 0.04, "pct10": 0.07, "pct20": 0.13, "pct25": 0.25, "pct30": 0.38, "pct40": 0.47,
	"pct50": 0.50, "pct60": 0.63, "pct70": 0.75, "pct75": 0.88, "pct80": 0.94, "pct90": 0.97,
	"smCheck": 0.5, "lgCheck": 0.5, "dotGrid": 0.13, "smConfetti": 0.13, "lgConfetti": 0.375,
	"horzBrick": 0.37, "diagBrick": 0.18, "solidDmnd": 0.41, "openDmnd": 0.24, "dotDmnd": 0.09,
	"plaid": 0.51, "sphere": 0.59, "weave": 0.31, "divot": 0.10, "shingle": 0.19, "wave": 0.21,
	"trellis": 0.75, "zigZag": 0.25,
}

// maxPatternLines caps the lines of a line pattern, as [manyPatternLines]
// counts them. Anti-DoS guard, not spec-mandated: the finest presets, their
// lines 1.5 points apart, are drawn line by line over a box whose width and
// height add up to 1536 points, more than those of an A4 page. Past it a
// tiling pattern repeats the lines of one cell ([lineTiling]).
const maxPatternLines = 4096

// patternFill paints a preset pattern.
func patternFill(ops []typeset.PathOp, box typeset.Rect, p Paint, flat func(typeset.Color) *typeset.Path) []typeset.Fragment {
	// A transparent colour paints nothing, and the backend refuses it.
	var out []typeset.Fragment
	if p.Background.A > 0 {
		out = append(out, flat(p.Background))
	}
	if p.Color.A <= 0 {
		return out
	}
	if lp, ok := linePatterns[p.Pattern]; ok {
		w := lp.weight * patternPixel
		if lp.down || lp.up {
			w /= math.Sqrt2
		}
		stroke := &typeset.Stroke{Color: p.Color, Width: w}
		if lp.dash {
			stroke.Dash = []float64{4 * patternPixel, 4 * patternPixel}
		}
		if t := lineTiling(box, lp, stroke); t != nil {
			return append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule, Tiling: t}})
		}
		if lines := patternLines(box, lp); lines != nil {
			return append(out, &typeset.Group{
				Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule}},
				Content: []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: stroke}},
			})
		}
	}
	cov, ok := patternCoverage[p.Pattern]
	if !ok {
		if lp, isLine := linePatterns[p.Pattern]; isLine {
			cov = math.Min(1, lp.weight/lp.pitch*(btoi(lp.horz)+btoi(lp.vert)+btoi(lp.down)+btoi(lp.up)))
		} else {
			cov = 0.5
		}
	}
	return append(out, &typeset.Group{Opacity: cov, Content: []typeset.Fragment{flat(p.Color)}})
}

// btoi is 1 for true.
func btoi(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// PatternBlended reports whether [Fill] paints the line pattern preset name
// over box as a blend: a box so large that the largest cell of its lines
// ([lineCell]) repeats past [MaxTileCells].
func PatternBlended(name string, box typeset.Rect) bool {
	lp, ok := linePatterns[name]
	return ok && manyPatternLines(box, lp) && lineCell(box, lp) == 0
}

// lineCell returns the side of the square cell that repeats the lines of lp
// over box in at most [MaxTileCells] cells, a multiple of the pitch and of the
// length of a dash and its gap, 0 when its own lines pass [maxPatternLines].
func lineCell(box typeset.Rect, lp linePattern) float64 {
	side := float64(2 * lp.pitch * patternPixel)
	side, _, _ = TileSize(box, side, side)
	if manyPatternLines(typeset.Rect{Width: side, Height: side}, lp) {
		return 0
	}
	return side
}

// lineTiling returns the tiling pattern of the lines of lp over box, stroked
// with stroke, nil when they are drawn line by line or as a blend. A dash of a
// diagonal is as long as the four pixels of a row it inks, so that it repeats
// with the cell.
func lineTiling(box typeset.Rect, lp linePattern, stroke *typeset.Stroke) *typeset.Tiling {
	if !(box.Width > 0) || !(box.Height > 0) || !manyPatternLines(box, lp) {
		return nil
	}
	side := lineCell(box, lp)
	if side == 0 {
		return nil
	}
	st := *stroke
	if lp.dash && (lp.down || lp.up) {
		st.Dash = []float64{4 * patternPixel * math.Sqrt2, 4 * patternPixel * math.Sqrt2}
	}
	// The lines start and end a pitch past the cell, which clips them.
	step := float64(lp.pitch * patternPixel)
	lines := patternLines(typeset.Rect{X: -step, Y: -step, Width: side + float64(2*step), Height: side + float64(2*step)}, lp)
	return &typeset.Tiling{
		Content: []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: &st}},
		Width:   side, Height: side, XStep: side, YStep: side,
		Transform: typeset.Translate(box.X, box.Y),
	}
}

// manyPatternLines reports whether a line pattern over box counts more than
// [maxPatternLines] lines: four directions, each a pitch apart along the box's
// width and height together, whatever directions the pattern draws.
func manyPatternLines(box typeset.Rect, lp linePattern) bool {
	return (box.Width+box.Height)/float64(lp.pitch*patternPixel)*4 > maxPatternLines
}

// patternLines returns the lines of a line pattern over box, nil past
// maxPatternLines.
func patternLines(box typeset.Rect, lp linePattern) []typeset.PathOp {
	step := float64(lp.pitch * patternPixel)
	if box.Width <= 0 || box.Height <= 0 || manyPatternLines(box, lp) {
		return nil
	}
	pt := func(x, y float64) [3]typeset.Point { return [3]typeset.Point{{X: x, Y: y}} }
	var ops []typeset.PathOp
	line := func(x0, y0, x1, y1 float64) {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: pt(x0, y0)}, typeset.PathOp{Kind: typeset.LineTo, P: pt(x1, y1)})
	}
	x0, y0, x1, y1 := box.X, box.Y, box.X+box.Width, box.Y+box.Height
	if lp.horz {
		for y := y0 + float64(step/2); y < y1; y += step {
			line(x0, y, x1, y)
			if !moves(y, step) {
				break
			}
		}
	}
	if lp.vert {
		for x := x0 + float64(step/2); x < x1; x += step {
			line(x, y0, x, y1)
			if !moves(x, step) {
				break
			}
		}
	}
	// Diagonals at 45 degrees, a pitch apart along each axis.
	if lp.down {
		for d := -box.Height; d < box.Width; d += step {
			line(x0+d, y0, x0+d+box.Height, y1)
		}
	}
	if lp.up {
		for d := 0.0; d < box.Width+box.Height; d += step {
			line(x0+d, y0, x0+d-box.Height, y1)
		}
	}
	return ops
}

// Shaded returns p as a path's fill mode m paints it: each of its colors, but
// for those of a picture, as [Shade] returns it.
func (p Paint) Shaded(m FillMode) Paint {
	if m == FillNorm {
		return p
	}
	p.Color, p.Background = Shade(p.Color, m), Shade(p.Background, m)
	if len(p.Stops) == 0 {
		return p
	}
	return p.recolored(func(c typeset.Color) typeset.Color { return Shade(c, m) })
}

// Shade returns the color c as a path's fill mode m paints it: as many tenths
// of the way to white or to black, or c itself for the modes that say neither.
func Shade(c typeset.Color, m FillMode) typeset.Color {
	if m == FillNorm || m == FillNone {
		return c
	}
	t, f := 1.0, float64(m)/10
	if m < 0 {
		t, f = 0, -f
	}
	return typeset.Color{R: c.R + float64((t-c.R)*f), G: c.G + float64((t-c.G)*f), B: c.B + float64((t-c.B)*f), A: c.A}
}
