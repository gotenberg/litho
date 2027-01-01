package shape

import (
	"context"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/stroke"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// ArrowKind is an arrowhead kind (ECMA-376 Part 1, 20.1.10.33
// ST_LineEndType).
type ArrowKind uint8

// The arrowhead kinds.
const (
	ArrowNone ArrowKind = iota
	// ArrowTriangle is a filled triangle (triangle).
	ArrowTriangle
	// ArrowStealth is a triangle notched at its base (stealth).
	ArrowStealth
	// ArrowDiamond is a diamond centred on the line's end (diamond).
	ArrowDiamond
	// ArrowOval is an ellipse centred on the line's end (oval).
	ArrowOval
	// ArrowOpen is an open V of the line's width (arrow).
	ArrowOpen
)

// ArrowSize is an arrowhead's width or length (20.1.10.32
// ST_LineEndWidth, 20.1.10.34 ST_LineEndLength).
type ArrowSize uint8

// The arrowhead sizes; the zero value is medium, the default.
const (
	ArrowMedium ArrowSize = iota
	ArrowSmall
	ArrowLarge
)

// Arrowhead is the arrowhead at one end of a line.
type Arrowhead struct {
	// Outline, when set, draws the end in place of Kind.
	Outline *LineEnd
	// Kind is the arrowhead's outline, [ArrowNone] for none.
	Kind ArrowKind
	// Width and Length are its size across and along the line.
	Width, Length ArrowSize
}

// Line is a stroke as plain values, for [Stroke].
type Line struct {
	// Width is the line width in points; Color its colour.
	Width float64
	Color typeset.Color
	// Dash is the dash array in points, nil for a solid line ([PresetDash]
	// resolves a preset).
	Dash []float64
	// Cap and Join are the line's caps and joins.
	Cap  typeset.LineCap
	Join typeset.LineJoin
	// Head and Tail are the arrowheads at the start of the first subpath
	// and at the end of the last one (20.1.8.38 headEnd, 20.1.8.57
	// tailEnd).
	Head, Tail Arrowhead
	// Compound draws a line as parallel bands (20.1.2.2.24 ln cmpd): a
	// solid line's bands filled, a dashed one's each dashed when
	// DashBands is set, as PowerPoint prints them, else the dashed line
	// single, as Word prints it.
	Compound  Compound
	DashBands bool
	// Hairline strokes the line at [hairlineWidth], Width then being the
	// width its dashes and arrowheads are sized for.
	Hairline bool
}

// drawn reports whether h draws anything.
func (h Arrowhead) drawn() bool { return h.Kind != ArrowNone || h.Outline != nil }

// hairlineWidth returns the width the hairline l strokes at: a PDF zero-width
// line, the thinnest the device draws, as LibreOffice strokes a hairline
// without arrowheads; 0.1 point, the line width it sets at the top of every
// page and leaves in place, for one with an arrowhead at either end.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf66228.odp's outlines and connector and
//     sd/tdf127267DashOnHairline.odp's dashed line, hairlines without
//     arrowheads, stroke at "0 w"; sd/tdf99213-target-missing.odp's three
//     hairlines with arrowheads stroke at the page's "0.1 w".
//   - probe, ods: Calc strokes a hairline with markers at the page's "0.1 w",
//     one whose marker the document does not define at "0 w".
func hairlineWidth(l Line) float64 {
	if l.Head.drawn() || l.Tail.drawn() {
		return 0.1
	}
	return 0
}

// presetDashes are the dash and gap lengths of the preset dashes of
// ECMA-376 Part 1, 20.1.10.48 ST_PresetLineDashVal, in line widths, as
// LibreOffice reads them (oox lineproperties.cxx, lclConvertPresetDash)
// and Word, Excel and PowerPoint print them.
var presetDashes = map[string][]float64{ // a read-only spec table, ECMA-376 Part 1, 20.1.10.48.
	"dot": {1, 3}, "dash": {4, 3}, "dashDot": {4, 3, 1, 3},
	"lgDash": {8, 3}, "lgDashDot": {8, 3, 1, 3}, "lgDashDotDot": {8, 3, 1, 3, 1, 3},
	"sysDot": {1, 1}, "sysDash": {3, 1}, "sysDashDot": {3, 1, 1, 1}, "sysDashDotDot": {3, 1, 1, 1, 1, 1},
}

// PresetDash returns the dash array in points of the preset dash name
// (ECMA-376 Part 1, 20.1.10.48) for a line width wide: each length a
// multiple of the width. It returns nil for "solid" and an unknown name; a
// zero width dashes at 1 point.
func PresetDash(name string, width float64) []float64 {
	rel, ok := presetDashes[name]
	if !ok {
		return nil
	}
	if !numeric.PositiveFinite(width) {
		width = 1
	}
	out := make([]float64, len(rel))
	for i, v := range rel {
		out[i] = v * width
	}
	return out
}

// minArrowBase is the line width an arrowhead is sized from at least,
// 0.7 mm, as LibreOffice sizes one (oox lineproperties.cxx,
// lclPushMarkerProperties: 70 hundredths of a millimetre).
const minArrowBase = 70.0 / hundredthMMPerPoint

// arrowFactor returns the multiple of the base width an arrowhead size
// makes, the open arrow's a half larger.
func arrowFactor(s ArrowSize, open bool) float64 {
	f := 3.0
	switch s {
	case ArrowSmall:
		f = 2
	case ArrowLarge:
		f = 5
	case ArrowMedium:
	}
	if open {
		f += 0.5
	}
	return f
}

// Stroke returns the fragments that stroke the outline ops with l: the
// line with its width, colour, dash, cap and join, and its arrowheads as
// filled outlines, as LibreOffice draws a DrawingML line (oox
// lineproperties.cxx): an arrowhead is as wide as 2, 3 or 5 times the
// line width (2.5, 3.5, 5.5 for the open arrow), at least 0.7 mm, and as
// long by the same factors; the triangle, stealth and open arrow have
// their tip at the line's end, the diamond and the oval their centre, and
// the line stops just short of the arrowhead's base, notch or centre. A
// straight line its arrowheads cover whole is its arrowheads alone. A closed
// subpath has no arrowheads. An end of an outline of its own is placed as
// [PlaceEnds] says, on every open subpath. A zero width strokes nothing. A
// compound line is its bands ([CompoundBands]), with flat ends. What it returns
// may share ops. The budget of ctx is charged for the ends of an outline of
// their own and for the copy of a line an arrowhead shortens.
func Stroke(ctx context.Context, ops []typeset.PathOp, l Line) []typeset.Fragment {
	if len(ops) == 0 || !numeric.PositiveFinite(l.Width) {
		return nil
	}
	if l.Head.Outline != nil || l.Tail.Outline != nil {
		// The line reaches under its ends: a transparent one is drawn opaque
		// in a group of its transparency, so that none of it shows twice.
		alpha := l.Color.A
		l.Color.A = 1
		line, out := PlaceEnds(ctx, ops, l.Head.Outline, l.Tail.Outline, l.Color)
		if len(line) > 0 {
			out = append(strokeLine(line, l), out...)
		}
		if alpha < 1 {
			return []typeset.Fragment{&typeset.Group{Transform: typeset.Identity, Opacity: alpha, Transparency: &typeset.TransparencyGroup{}, Content: out}}
		}
		return out
	}
	line := ops
	if l.Head.Kind != ArrowNone || l.Tail.Kind != ArrowNone {
		// A copy, so shortening leaves the caller's outline alone.
		if !takeOutline(ctx, len(ops)) {
			return nil // the refusal stops the conversion
		}
		line = slices.Clone(ops)
	}
	var heads []typeset.Fragment
	base := math.Max(l.Width, minArrowBase)
	// Both ends are read before either is shortened: an arrowhead longer than
	// the line leaves the other end no direction.
	start, startDir, startOpen := startTangent(line)
	end, endDir, endOpen := endTangent(line)
	if l.Head.Kind != ArrowNone && startOpen {
		frag, back := arrowhead(l.Head, l.Width, base, start, startDir, l.Color)
		heads = append(heads, frag)
		shortenStart(line, back)
	}
	if l.Tail.Kind != ArrowNone && endOpen {
		frag, back := arrowhead(l.Tail, l.Width, base, end, endDir, l.Color)
		heads = append(heads, frag)
		shortenEnd(line, back)
	}
	if len(heads) > 0 && len(line) == 2 && line[1].Kind == typeset.LineTo {
		if _, _, ok := endTangent(line); !ok {
			return heads
		}
	}
	return append(strokeLine(line, l), heads...)
}

// strokeLine returns the fragments that stroke line with l, its ends left
// out.
func strokeLine(line []typeset.PathOp, l Line) []typeset.Fragment {
	if l.Compound != CompoundSingle && (len(l.Dash) == 0 || l.DashBands) {
		if bands := CompoundBands(line, l); bands != nil {
			return bands
		}
	}
	width := l.Width
	if l.Hairline {
		width = hairlineWidth(l)
	}
	return []typeset.Fragment{&typeset.Path{Ops: line, Stroke: &typeset.Stroke{
		Color: l.Color, Width: width, Cap: l.Cap, Join: l.Join, Dash: l.Dash,
	}}}
}

// startTangent returns the start of the first subpath and the unit
// direction pointing out of the line there, when the subpath is open.
func startTangent(ops []typeset.PathOp) (typeset.Point, typeset.Point, bool) {
	if len(ops) < 2 || ops[0].Kind != typeset.MoveTo {
		return typeset.Point{}, typeset.Point{}, false
	}
	for _, op := range ops[1:] {
		if op.Kind == typeset.MoveTo {
			break
		}
		if op.Kind == typeset.ClosePath {
			return typeset.Point{}, typeset.Point{}, false
		}
	}
	p0 := ops[0].P[0]
	for _, q := range nextPoints(ops[1]) {
		if d, ok := unit(p0.X-q.X, p0.Y-q.Y); ok {
			return p0, d, true
		}
	}
	return typeset.Point{}, typeset.Point{}, false
}

// nextPoints returns the points an operation heads through, in order.
func nextPoints(op typeset.PathOp) []typeset.Point {
	switch op.Kind {
	case typeset.LineTo:
		return op.P[:1]
	case typeset.CurveTo:
		return op.P[:]
	case typeset.MoveTo, typeset.ClosePath:
	}
	return nil
}

// endTangent returns the end of the last subpath and the unit direction
// pointing out of the line there, when the subpath is open.
func endTangent(ops []typeset.PathOp) (typeset.Point, typeset.Point, bool) {
	last := ops[len(ops)-1]
	if last.Kind == typeset.ClosePath || last.Kind == typeset.MoveTo || len(ops) < 2 {
		return typeset.Point{}, typeset.Point{}, false
	}
	var pts []typeset.Point
	if prev := ops[len(ops)-2]; prev.Kind != typeset.ClosePath {
		pts = append(pts, pathEnd(prev))
	}
	end := pathEnd(last)
	if last.Kind == typeset.CurveTo {
		pts = append([]typeset.Point{last.P[1], last.P[0]}, pts...)
	}
	for _, q := range pts {
		if d, ok := unit(end.X-q.X, end.Y-q.Y); ok {
			return end, d, true
		}
	}
	return typeset.Point{}, typeset.Point{}, false
}

// unit returns (x, y) scaled to length 1, false for a null vector.
func unit(x, y float64) (typeset.Point, bool) {
	n := detmath.Hypot(x, y)
	if n < 1e-9 || !numeric.Finite(n) {
		return typeset.Point{}, false
	}
	return typeset.Point{X: x / n, Y: y / n}, true
}

// shortenStart moves the first point back along the line by d.
func shortenStart(ops []typeset.PathOp, d float64) {
	if d <= 0 {
		return
	}
	p0 := ops[0].P[0]
	q := nextPoints(ops[1])
	if len(q) == 0 {
		return
	}
	dir, ok := unit(q[0].X-p0.X, q[0].Y-p0.Y)
	if !ok {
		return
	}
	d = math.Min(d, detmath.Hypot(q[len(q)-1].X-p0.X, q[len(q)-1].Y-p0.Y))
	ops[0].P[0] = typeset.Point{X: p0.X + float64(dir.X*d), Y: p0.Y + float64(dir.Y*d)}
	if ops[1].Kind == typeset.CurveTo {
		ops[1].P[0] = typeset.Point{X: ops[1].P[0].X + float64(dir.X*d), Y: ops[1].P[0].Y + float64(dir.Y*d)}
	}
}

// shortenEnd moves the last point back along the line by d, or by the length
// of the last segment when d passes it: a point moved past the segment's start
// would draw it on the other side.
func shortenEnd(ops []typeset.PathOp, d float64) {
	if d <= 0 {
		return
	}
	i := len(ops) - 1
	_, dir, ok := endTangent(ops)
	if !ok {
		return
	}
	d = math.Min(d, segmentLength(ops[i-1], ops[i]))
	if ops[i].Kind == typeset.CurveTo {
		ops[i].P[2] = typeset.Point{X: ops[i].P[2].X - float64(dir.X*d), Y: ops[i].P[2].Y - float64(dir.Y*d)}
		ops[i].P[1] = typeset.Point{X: ops[i].P[1].X - float64(dir.X*d), Y: ops[i].P[1].Y - float64(dir.Y*d)}
		return
	}
	ops[i].P[0] = typeset.Point{X: ops[i].P[0].X - float64(dir.X*d), Y: ops[i].P[0].Y - float64(dir.Y*d)}
}

// segmentLength returns the length of the segment op draws from the end of
// prev, of a curve that of its control polygon, which is no shorter.
func segmentLength(prev, op typeset.PathOp) float64 {
	q := pathEnd(prev)
	n := 0.0
	for _, p := range nextPoints(op) {
		n += detmath.Hypot(p.X-q.X, p.Y-q.Y)
		q = p
	}
	return n
}

// pathEnd returns the point op, which closes no subpath, ends at.
func pathEnd(op typeset.PathOp) typeset.Point {
	if op.Kind == typeset.CurveTo {
		return op.P[2]
	}
	return op.P[0]
}

// arrowPolygons are LibreOffice's arrowhead outlines in a 100 by 100
// space, the tip at (50, 0) and the base at y 100 (oox lineproperties.cxx,
// lclPushMarkerProperties); the open arrow's depends on the line width
// and is built by openArrow.
var arrowPolygons = map[ArrowKind][][2]float64{ // a read-only table of LibreOffice's marker outlines.
	ArrowTriangle: {{50, 0}, {100, 100}, {0, 100}},
	ArrowStealth:  {{50, 0}, {100, 100}, {50, 60}, {0, 100}},
	ArrowDiamond:  {{50, 0}, {100, 50}, {50, 100}, {0, 50}},
	ArrowOval: {
		{50, 0},
		{75, 7},
		{93, 25},
		{100, 50},
		{93, 75},
		{75, 93},
		{50, 100},
		{25, 93},
		{7, 75},
		{0, 50},
		{7, 25},
		{25, 7},
	},
}

// openArrow returns the open arrow's outline for a line w wide, its
// arrowhead aw wide (oox lineproperties.cxx, XML_arrow).
func openArrow(w, aw float64) [][2]float64 {
	h := math.Max(100*0.5*w/aw, 1)
	return [][2]float64{
		{50, 0},
		{100, 100 - float64(h*1.5)},
		{100 - float64(h*1.5), 100},
		{50 + h, 5.5 * h},
		{50 + h, 100},
		{50 - h, 100},
		{50 - h, 5.5 * h},
		{h * 1.5, 100},
		{0, 100 - float64(h*1.5)},
	}
}

// arrowhead returns the filled arrowhead a at tip pointing along dir, and
// how far the line is shortened under it.
func arrowhead(a Arrowhead, w, base float64, tip, dir typeset.Point, c typeset.Color) (typeset.Fragment, float64) {
	open := a.Kind == ArrowOpen
	aw := arrowFactor(a.Width, open) * base
	al := arrowFactor(a.Length, open) * base
	poly := arrowPolygons[a.Kind]
	if open {
		poly = openArrow(w, aw)
	}
	centred := a.Kind == ArrowDiamond || a.Kind == ArrowOval
	// The outline's y runs back from the tip along -dir; x across it.
	nx, ny := -dir.Y, dir.X
	shift := 0.0
	if centred {
		shift = float64(al / 2)
	}
	ops := make([]typeset.PathOp, 0, len(poly)+1)
	for i, p := range poly {
		across := (p[0] - 50) / 100 * aw
		back := float64(p[1]/100*al) - shift
		pt := typeset.Point{X: tip.X - float64(dir.X*back) + float64(nx*across), Y: tip.Y - float64(dir.Y*back) + float64(ny*across)}
		k := typeset.LineTo
		if i == 0 {
			k = typeset.MoveTo
		}
		ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{pt}})
	}
	ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	return &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: c}}, max(0, float64(arrowDock[a.Kind]*al)-float64(aw/15))
}

// arrowDock is where the line meets an arrowhead, as a share of its
// length from the line's end: the base of a triangle or an open arrow,
// the notch of a stealth arrow, the centre of a diamond or an oval, which
// sit centred on the end. LibreOffice stops the line a fifteenth of the
// arrowhead's width short of it.
//
// # Corpus evidence
//
//   - probe, pptx: in the pinned image's PDF, a 2.01 pt line under
//     triangles 6.04 and 4.03 pt long and 6.04 and 10.06 pt wide stops
//     5.64 and 3.35 pt from their tips, under stealth arrows 3.23 and
//     1.76 pt, and 2.61 and 1.33 pt short of the centres of diamonds and
//     ovals of the same sizes.
var arrowDock = map[ArrowKind]float64{ // a read-only table of LibreOffice's marker docking.
	ArrowTriangle: 1, ArrowOpen: 1, ArrowStealth: 0.6, ArrowDiamond: 0.5, ArrowOval: 0.5,
}

// strokeTolerance is the flattening tolerance of a stroke outline, as a
// share of the outline's diagonal: fine enough that the curve's facets do
// not show at print sizes.
const strokeTolerance = 1e-4

// GradientStroke returns the fragments that stroke the outline ops with l,
// painted with p over box: the outlines of the line, its bands and its
// arrowheads ([StrokeOutlines]) filled with p, as a gradient line (ECMA-376
// Part 1, 20.1.2.2.24 ln with a gradFill) paints. nil when the stroke paints
// nothing or its outline cannot be built. An outline the budget of ctx cannot
// hold refuses it ([stroke.Outline]).
func GradientStroke(ctx context.Context, ops []typeset.PathOp, l Line, p Paint, box typeset.Rect) []typeset.Fragment {
	fill := typeset.Fill{Color: p.Color}
	if p.Kind == PaintGradient {
		stops, _ := NormalStops(p.Stops)
		if len(stops) == 0 {
			return nil
		}
		fill.Color, fill.Shading = stops[0].Color, gradientShading(box, stops, p)
		if fill.Shading != nil {
			fill.Color = typeset.Color{}
		}
	}
	var out []typeset.Fragment
	for _, o := range StrokeOutlines(ctx, ops, l) {
		f := fill
		f.Rule = o.Fill.Rule
		o.Fill = &f
		out = append(out, o)
	}
	return out
}

// StrokeOutlines returns what [Stroke] draws of the outline ops as filled
// paths: the outline of the line, or of its bands, and its arrowheads, each to
// fill by its rule; nil when they paint nothing or cannot be built. An outline
// the budget of ctx cannot hold refuses it ([stroke.Outline]).
func StrokeOutlines(ctx context.Context, ops []typeset.PathOp, l Line) []*typeset.Path {
	var out []*typeset.Path
	l.Color.A = 1 // one path a part, no group
	for _, f := range Stroke(ctx, ops, l) {
		p, ok := f.(*typeset.Path)
		if !ok {
			continue
		}
		if s := p.Stroke; s != nil {
			// The outline is empty for a line its arrowheads leave no length.
			o := StrokeOutline(limits.BudgetFrom(ctx), p.Ops, Line{Width: s.Width, Cap: s.Cap, Join: s.Join, Dash: s.Dash})
			p = &typeset.Path{Ops: o, Fill: &typeset.Fill{Rule: typeset.NonZero}}
		}
		if len(p.Ops) > 0 {
			out = append(out, p)
		}
	}
	return out
}

// StrokeOutline returns the outline of ops stroked with the width, dash,
// cap and join of l, to fill by the nonzero rule, arrowheads and compound
// bands left out; nil when the stroke paints nothing or its outline
// cannot be built. An outline mem cannot hold refuses it ([stroke.Outline]).
func StrokeOutline(mem *limits.Budget, ops []typeset.PathOp, l Line) []typeset.PathOp {
	st := stroke.Style{Width: l.Width, Cap: stroke.Cap(l.Cap), Join: stroke.Join(l.Join), MiterLimit: stroke.DefaultMiterLimit, Dash: l.Dash}
	res, err := strokeOutline(ops, st, func(p geom.Path, tolerance float64) (geom.Path, error) {
		return stroke.Outline(mem, p, st, geom.Identity, tolerance)
	})
	if err != nil {
		// A refusal stops the conversion, which reports it. An outline that
		// cannot be built, as one of points that are not finite, paints
		// nothing.
		return nil
	}
	return res
}

// strokeOutline returns the outline of ops stroked with st, which outline makes
// within a tolerance, to fill by the nonzero rule; nil when the stroke paints
// nothing.
func strokeOutline(ops []typeset.PathOp, st stroke.Style, outline func(p geom.Path, tolerance float64) (geom.Path, error)) ([]typeset.PathOp, error) {
	if len(ops) == 0 || !numeric.PositiveFinite(st.Width) {
		return nil, nil
	}
	var path geom.Path
	pt := func(q typeset.Point) geom.Point { return geom.Point{X: q.X, Y: q.Y} }
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range ops {
		for _, q := range op.P {
			if op.Kind != typeset.ClosePath {
				x0, y0, x1, y1 = math.Min(x0, q.X), math.Min(y0, q.Y), math.Max(x1, q.X), math.Max(y1, q.Y)
			}
		}
		switch op.Kind {
		case typeset.MoveTo:
			path.MoveTo(pt(op.P[0]))
		case typeset.LineTo:
			path.LineTo(pt(op.P[0]))
		case typeset.CurveTo:
			path.CubicTo(pt(op.P[0]), pt(op.P[1]), pt(op.P[2]))
		case typeset.ClosePath:
			path.Close()
		}
	}
	diag := detmath.Hypot(x1-x0, y1-y0) + st.Width
	if !numeric.PositiveFinite(diag) {
		return nil, nil
	}
	out, err := outline(path, diag*strokeTolerance)
	if err != nil {
		return nil, err
	}
	res := make([]typeset.PathOp, 0, len(out.Ops))
	i := 0
	next := func() typeset.Point {
		q := out.Pts[i]
		i++
		return typeset.Point{X: q.X, Y: q.Y}
	}
walk:
	for _, op := range out.Ops {
		switch op {
		case geom.MoveTo, geom.LineTo:
			if i >= len(out.Pts) {
				break walk
			}
			k := typeset.MoveTo
			if op == geom.LineTo {
				k = typeset.LineTo
			}
			res = append(res, typeset.PathOp{Kind: k, P: [3]typeset.Point{next()}})
		case geom.CubicTo:
			if i+3 > len(out.Pts) {
				break walk
			}
			a, b := next(), next()
			res = append(res, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{a, b, next()}})
		case geom.Close:
			res = append(res, typeset.PathOp{Kind: typeset.ClosePath})
		}
	}
	return res, nil
}
