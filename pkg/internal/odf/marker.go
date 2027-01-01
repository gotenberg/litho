package odf

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The widths of a line end whose style states none, which ODF 1.3 Part 3,
// 20.143 and 20.146 leave to the application: 200 of the application's
// drawing units, Writer's twip and the others' hundredth of a millimeter.
//
// # Corpus evidence
//
//   - probe, odg, odp, ods: Arrow and Square markers of no stated width
//     print 0.2 cm wide.
//   - probe, odt: they print 10 points wide.
const (
	MarkerWidth       = 200 * 72 / 2540.0
	WriterMarkerWidth = 10.0
)

// markerOutline is what a draw:marker draws, in the units of its path data.
type markerOutline struct {
	ops []typeset.PathOp
	// box is the box of ops.
	box typeset.Rect
	// extremes are the points its box is taken from wherever a line puts it.
	extremes []typeset.Point
	// cut is how far below the top of box a line that comes from below
	// stops.
	cut float64
	// whole is false for path data read up to its first error.
	whole bool
}

// lineCut is how far short of a line end's outline a line reaches into it,
// as a share of the outline's width: LibreOffice draws the line that much
// under the outline, so that no gap shows between the two.
const lineCut = 1.0 / 15

// LineEnd returns what draw:marker-<end> of graphic properties p draws at a
// line's end, end being "start" or "end" (ODF 1.3, Part 3, 20.143 to
// 20.148): the marker's outline, whatever its svg:viewBox, its own box
// scaled to draw:marker-<end>-width across the line, or to width when p
// states none, and in proportion along it. The top of the outline's box is at
// the line's end, or its center under draw:marker-<end>-center. The line
// stops at the bottom of the box. Where the outline has its top on its axis,
// the line goes on through holes and gaps to the part of the outline that
// holds the top.
//
// It returns nil for a line end p does not name and one that draws nothing.
// report is told of a named one that draws nothing or in part. The budget of
// ctx is charged for the outline, once for the lines it ends.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: the four applications print the same line
//     ends. A marker drawn in the middle quarter of its viewBox prints as
//     wide as one that fills it. A line stops at a fifteenth of the
//     marker's width inside a triangle, a square and a centered triangle.
//     An undefined marker prints nothing.
//   - probe, odg: a line goes through the hole of a square ring to its
//     front side, through the lower of two triangles to the upper one, and
//     to the notch of a notched arrow; it stops at the bottom of a triangle
//     whose top lies off its axis, of a shape whose front part does not
//     touch the axis, and of an outline whose notch or hole is a curve that
//     crosses the axis between its ends.
func (d *DrawStyles) LineEnd(ctx context.Context, p Props, end string, width float64, report func(construct string, code warn.Code, effect warn.Effect, msg string)) *shape.LineEnd {
	name := p.Get("draw:marker-" + end)
	if name == "" {
		return nil
	}
	if w, ok := Length(p.Get("draw:marker-" + end + "-width")); ok && numeric.PositiveFinite(w) {
		width = w
	}
	o := d.Markers[name].outline(ctx)
	e := o.lineEnd(width, p.Get("draw:marker-"+end+"-center") == "true")
	if e == nil {
		report("line-marker", warn.PartMalformed, warn.Omitted, "a line end whose marker the document does not define, or whose outline has no width or no height in whole units, is not drawn")
		return nil
	}
	if !o.whole {
		report("line-marker", warn.PartMalformed, warn.Approximated, "a line end is drawn up to the first error in its marker's outline")
	}
	return e
}

// outline returns what m draws, read once for the lines it ends; nothing for
// a nil m or one the budget of ctx refuses. The budget is charged for its
// commands and, while they are read into operators, for those too; the charge
// of the commands stays for the operators kept.
func (m *Marker) outline(ctx context.Context) *markerOutline {
	if m == nil {
		return &markerOutline{}
	}
	m.once.Do(func() {
		mem := limits.BudgetFrom(ctx)
		cmds, whole := parsePathData(mem, m.D)
		o, own := &m.drawn, typeset.Rect{Width: 1, Height: 1}
		o.whole = whole
		var drawn limits.Drawn
		defer drawn.Release(mem)
		// A view of the size of its box leaves the path in its own units.
		for _, p := range shape.Paths(limits.WithDrawn(ctx, &drawn), &shape.Geometry{Custom: &shape.Custom{View: &own, Paths: []shape.PathDef{{Fill: shape.FillNone, Stroke: true, Cmds: cmds}}}}, own) {
			o.ops = wholeUnits(p.Ops)
		}
		o.box, _ = typeset.OpsBounds(o.ops)
		o.cut = markerCut(o.ops, o.box)
		o.extremes = shape.Extremes(ctx, o.ops)
	})
	return &m.drawn
}

// wholeUnits rounds the points of ops to whole numbers in place, the units
// LibreOffice reads a marker's outline in. An outline narrower than half a unit
// has no width in them.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: a triangle from 0.4 to 4.4 across and 3.4
//     high prints as one of 4 by 3 units, and relative commands add up before
//     they are rounded. The corners -2.5 and 2.5 round to -3 and 3, and the
//     control points of a curve round too.
//   - probe, odg: a triangle 0.5 wide prints as one 1 wide, one 0.1 wide
//     prints nothing, and one 10,000,000 times as long as it is wide prints.
func wholeUnits(ops []typeset.PathOp) []typeset.PathOp {
	for i := range ops {
		for j, p := range ops[i].P {
			ops[i].P[j] = typeset.Point{X: math.Round(p.X), Y: math.Round(p.Y)}
		}
	}
	return ops
}

// lineEnd returns the line end of o, width wide, its center or the top of its
// box on the line's end; nil for an outline without a width or a height.
func (o *markerOutline) lineEnd(width float64, center bool) *shape.LineEnd {
	k := width / o.box.Width
	if !numeric.PositiveFinite(o.box.Width) || !numeric.PositiveFinite(o.box.Height) {
		return nil
	}
	e := &shape.LineEnd{Ops: o.ops, Extremes: o.extremes, Width: width, Length: float64(o.box.Height * k), Cut: float64(o.cut * k)}
	forward := 0.0
	if center {
		forward = float64(e.Length / 2)
		e.Length -= forward
		e.Cut = e.Length
	}
	e.Cut = max(0, e.Cut-float64(width*lineCut))
	e.Fit = typeset.Matrix{A: k, D: k, E: -float64((o.box.X + float64(o.box.Width/2)) * k), F: -float64(o.box.Y*k) - forward}
	return e
}

// markerCut returns how far below the top of its box the outline ops lets a
// line that comes from below along the middle of box go, as
// [DrawStyles.LineEnd] says.
func markerCut(ops []typeset.PathOp, box typeset.Rect) float64 {
	axis := box.X + float64(box.Width/2)
	slack := float64(1e-6 * box.Width)
	// first is the highest crossing of the axis, and next the highest one
	// below the top.
	first, next, below := math.Inf(1), math.Inf(1), float64(1e-6*box.Height)
	cross := func(y float64) {
		first = min(first, y)
		if y > below {
			next = min(next, y)
		}
	}
	meet := func(p typeset.Point) {
		if math.Abs(p.X-axis) <= slack {
			cross(p.Y - box.Y)
		}
	}
	side := func(p, q typeset.Point) {
		meet(p)
		meet(q)
		if (p.X-axis)*(q.X-axis) < 0 {
			cross(p.Y + float64((q.Y-p.Y)*((axis-p.X)/(q.X-p.X))) - box.Y)
		}
	}
	var start, cur typeset.Point
	for i, op := range ops {
		switch op.Kind {
		case typeset.MoveTo:
			if i > 0 {
				// An outline fills closed.
				side(cur, start)
			}
			start, cur = op.P[0], op.P[0]
		case typeset.LineTo:
			side(cur, op.P[0])
			cur = op.P[0]
		case typeset.CurveTo:
			meet(op.P[2])
			cur = op.P[2]
		case typeset.ClosePath:
			side(cur, start)
			cur = start
		}
	}
	side(cur, start)
	if first > below {
		return box.Height
	}
	return min(next, box.Height)
}
