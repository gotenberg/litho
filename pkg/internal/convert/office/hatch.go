package office

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// HatchStyle is how many sets of lines a hatch draws (ODF 1.3, Part 3,
// 19.218 draw:style of draw:hatch).
type HatchStyle uint8

// The hatch styles: one set of lines; two crossing at a right angle;
// three, the third 45 degrees counterclockwise of the first, or clockwise
// of it for HatchTripleBack.
const (
	HatchSingle HatchStyle = iota
	HatchDouble
	HatchTriple
	HatchTripleBack
)

// ParseHatchStyle returns the hatch style of a draw:style value, single
// for any value but double and triple.
func ParseHatchStyle(v string) HatchStyle {
	switch v {
	case "double":
		return HatchDouble
	case "triple":
		return HatchTriple
	}
	return HatchSingle
}

// HatchLineWidth is the width of a hatch's lines, in points: the hairline
// LibreOffice strokes them with, 0.1 point in its PDF.
const HatchLineWidth = 0.1

// hatchMinDistance is how close LibreOffice sets the lines of a hatch at most,
// in points: three pixels of its 720 dots per inch.
const hatchMinDistance = 0.3

// maxHatchLines is the lines of a hatch over one area past which each set is
// drawn as a tiling pattern of [hatchCellLines] of them, which a reader
// repeats. Anti-DoS guard, not spec-mandated: a triple hatch of lines a
// millimeter apart over a slide takes about 1000.
const (
	maxHatchLines  = 1 << 10
	hatchCellLines = 1 << 6
)

// maxHatchCells caps the cells of such a pattern, which a reader paints one
// by one, all sets together. Anti-DoS guard, not spec-mandated: three sets of
// lines 0.3 points apart take about 37,500 over the largest page. Past the
// cap the area is painted in the hatch's color, as opaque as its lines cover
// it.
const maxHatchCells = 1 << 16

// blend is a hatch drawn as a blend, for its warning.
type blend struct{}

// Warnings returns the warning.
func (blend) Warnings() []typeset.Warning {
	return []typeset.Warning{{Code: warn.LimitReached, Effect: warn.Approximated, Message: "a hatch takes too many lines and is drawn as a blend of its color"}}
}

// Hatch is a fill of parallel lines (ODF 1.3, Part 3, 16.42.5 draw:hatch):
// its style, the points between the lines of a set, the angle of the first
// set in degrees counterclockwise from the horizontal, and the color.
type Hatch struct {
	Style           HatchStyle
	Distance, Angle float64
	Color           typeset.Color
}

// Draw returns the lines of h over the area ops encloses within r by
// [shape.FillRule], clipped to it, every set through r's top-left corner, as
// LibreOffice lays a hatch on the area it fills. onPage is the transform the
// area is painted under, up to a move: the lines keep their angle and their
// distance on the page whatever it turns, mirrors or skews, and pass through
// the top-left corner of the bounds of r there. Lines are 0.3 points apart at
// least, those of a hatch that states no distance included. Past
// [maxHatchCells] the area is painted in a blend instead, with a warning to the
// collector of ctx ([svg.Collect]). Draw returns nil for a transparent hatch,
// an area that is not finite and lines the budget of ctx cannot hold, which
// refuses them.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Writer draws the
//     hatch of a page and of a frame in 0.1-point lines through the
//     area's top-left corner; draw:rotation 30 degrees of a triple hatch
//     prints sets at 30, 120 and 165 degrees.
//   - probe, odg, odp, odt, ods: the triple hatch of a drawing shape prints
//     sets at 30, 120 and 75 degrees.
//   - probe, odg, odp, odt, ods: rectangles, ellipses, polygons and custom
//     shapes turned 20, 25, 35, 90 and 180 degrees, mirrored or skewed print
//     their lines at the hatch's own angle, through the top-left corner of the
//     bounds of their turned box; a custom shape whose outline keeps clear of
//     its box prints them through the corner of the box.
//   - probe, odg, odp, odt, ods: a square within a square, both outlines
//     running the same way round, is left bare by the lines and by the color
//     under them, as by a solid fill.
//   - probe, odg, odp, odt, ods: hatches of no draw:distance and of one of 0,
//     -0.3, 0.001 and 0.005 cm print their lines 0.30 to 0.32 points apart.
func (h Hatch) Draw(ctx context.Context, ops []typeset.PathOp, r typeset.Rect, onPage typeset.Matrix) []typeset.Fragment {
	if !(h.Color.A > 0) || !numeric.Finite(h.Distance) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) || !numeric.Finite(r.Width) || !numeric.Finite(r.Height) {
		return nil
	}
	h.Distance = max(h.Distance, hatchMinDistance)
	onPage.E, onPage.F = 0, 0
	back, ok := onPage.Invert()
	if !ok {
		// An area flat on the page shows no line.
		return nil
	}
	set := h.over(onPage.Bounds(r))
	stroke := &typeset.Stroke{Color: h.Color, Width: HatchLineWidth}
	switch count := set.count(); {
	case math.IsNaN(count):
		return nil
	case count > maxHatchCells*hatchCellLines:
		svg.Collect(ctx, blend{}, "")
		bare := 1.0
		for range set.lines {
			bare *= 1 - HatchLineWidth/h.Distance
		}
		h.Color.A *= 1 - bare
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: h.Color, Rule: shape.FillRule}}}
	case count > maxHatchLines:
		if !takeLines(ctx, int64(len(set.lines))*hatchCellLines) {
			return nil
		}
		out := make([]typeset.Fragment, len(set.lines))
		for i, l := range set.lines {
			out[i] = &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: shape.FillRule, Tiling: set.tiling(l, h.Distance, stroke, back)}}
		}
		return out
	}
	lines := set.ops(ctx, h.Distance)
	if lines == nil {
		return nil
	}
	drawn := []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: stroke}}
	if onPage != typeset.Identity {
		drawn = []typeset.Fragment{&typeset.Group{Transform: back, Opacity: 1, Content: drawn}}
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: typeset.Identity, Opacity: 1,
		Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: shape.FillRule}},
		Content: drawn,
	}}
}

// hatchSets are the sets of lines of a hatch over an area of center cx and cy,
// each line spanning its diagonal, twice reach, both ways, for a clip to cut.
type hatchSets struct {
	cx, cy, reach float64
	lines         []hatchSet
}

// hatchSet is one set: the sine and cosine of its angle, the offset o from the
// center along its normal of the line through the area's top-left corner, and
// the numbers lo to hi, counted from that one, of the lines over the area.
type hatchSet struct{ s, c, o, lo, hi float64 }

// over returns the sets of h over r.
func (h Hatch) over(r typeset.Rect) hatchSets {
	angles := []float64{h.Angle}
	switch h.Style {
	case HatchDouble:
		angles = append(angles, h.Angle+90)
	case HatchTriple:
		angles = append(angles, h.Angle+90, h.Angle+45)
	case HatchTripleBack:
		angles = append(angles, h.Angle+90, h.Angle-45)
	case HatchSingle:
	}
	out := hatchSets{
		cx: r.X + float64(r.Width/2), cy: r.Y + float64(r.Height/2),
		reach: float64(detmath.Hypot(r.Width, r.Height) / 2),
		lines: make([]hatchSet, len(angles)),
	}
	for i, a := range angles {
		s, c := detmath.Sincos(a * math.Pi / 180)
		o := float64((r.X-out.cx)*s) + float64((r.Y-out.cy)*c)
		out.lines[i] = hatchSet{s: s, c: c, o: o, lo: math.Ceil((-out.reach - o) / h.Distance), hi: math.Floor((out.reach - o) / h.Distance)}
	}
	return out
}

// takeLines charges the budget of ctx n lines of a hatch
// ([limits.TakeDrawn]).
func takeLines(ctx context.Context, n int64) bool {
	return limits.TakeDrawn(ctx, n, typeset.PathOpsCost(2), "the lines of hatches")
}

// count returns how many lines h has.
func (h *hatchSets) count() float64 {
	n := 0.0
	for _, l := range h.lines {
		n += l.hi - l.lo + 1
	}
	return n
}

// tiling returns the lines l of h, distance apart, stroked with stroke and
// mapped by m, as a pattern whose cells lie along their normal.
func (h *hatchSets) tiling(l hatchSet, distance float64, stroke *typeset.Stroke, m typeset.Matrix) *typeset.Tiling {
	width := float64(2 * h.reach)
	ops := make([]typeset.PathOp, 0, 2*hatchCellLines)
	for i := range hatchCellLines {
		y := float64((float64(i) + 0.5) * distance)
		ops = append(ops,
			typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{Y: y}}},
			typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: width, Y: y}}})
	}
	// The first line of the cell at the origin passes through the corner.
	x, y := -h.reach, l.o-float64(distance/2)
	return &typeset.Tiling{
		Content: []typeset.Fragment{&typeset.Path{Ops: ops, Stroke: stroke}},
		Width:   width, Height: hatchCellLines * distance, XStep: width, YStep: hatchCellLines * distance,
		Transform: typeset.Matrix{
			A: l.c, B: -l.s, C: l.s, D: l.c,
			E: h.cx + float64(x*l.c) + float64(y*l.s), F: h.cy - float64(x*l.s) + float64(y*l.c),
		}.Then(m),
	}
}

// ops returns the lines of h, distance apart; nil when the budget of ctx
// refuses them.
func (h *hatchSets) ops(ctx context.Context, distance float64) []typeset.PathOp {
	count := int64(h.count()) // at most maxHatchLines
	if !takeLines(ctx, count) {
		return nil
	}
	ops := make([]typeset.PathOp, 0, 2*count)
	for _, l := range h.lines {
		// With y down, a counterclockwise angle runs up the page.
		dx, dy := l.c, -l.s
		for k := l.lo; k <= l.hi; k++ {
			off := l.o + float64(k*distance)
			px, py := h.cx+float64(off*l.s), h.cy+float64(off*l.c)
			ops = append(ops,
				typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: px - float64(h.reach*dx), Y: py - float64(h.reach*dy)}}},
				typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: px + float64(h.reach*dx), Y: py + float64(h.reach*dy)}}})
		}
	}
	return ops
}
