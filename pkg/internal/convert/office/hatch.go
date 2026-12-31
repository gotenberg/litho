package office

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// HatchStyle is how many sets of lines a hatch draws (ODF 1.3, Part 3,
// 19.218 draw:style of draw:hatch).
type HatchStyle uint8

// The hatch styles: one set of lines; two crossing at a right angle;
// three, the third 45 degrees clockwise of the first.
const (
	HatchSingle HatchStyle = iota
	HatchDouble
	HatchTriple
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

// Hatch returns the art of a hatch in the color col over the area ops
// encloses within r (ODF 1.3, Part 3, 16.42.5 draw:hatch): sets of parallel
// lines distance points apart, clipped to the area, the first set at angle
// degrees counter-clockwise from the horizontal, every set through r's
// top-left corner, as LibreOffice lays a hatch on the area it fills. A double
// hatch adds a set at a right angle, a triple one also a set 45 degrees
// clockwise of the first. Lines no further apart than they are wide leave
// nothing of the area bare, which is painted whole. It returns nil for a
// transparent hatch or one without spacing, an area that is not finite and
// lines mem cannot hold, which refuses them.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, Writer draws the
//     hatch of a page and of a frame in 0.1-point lines through the
//     area's top-left corner; draw:rotation 30 degrees of a triple hatch
//     prints sets at 30, 120 and 165 degrees.
func Hatch(mem *limits.Budget, style HatchStyle, distance, angle float64, col typeset.Color, ops []typeset.PathOp, r typeset.Rect) []typeset.Fragment {
	if !(col.A > 0) || !numeric.PositiveFinite(distance) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) || !numeric.Finite(r.Width) || !numeric.Finite(r.Height) {
		return nil
	}
	if distance <= HatchLineWidth {
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: col}}}
	}
	lines := hatchLines(mem, style, distance, angle, r)
	if lines == nil {
		return nil
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: typeset.Identity, Opacity: 1,
		Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{}},
		Content: []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: &typeset.Stroke{Color: col, Width: HatchLineWidth}}},
	}}
}

// hatchLines returns the lines of a [Hatch] over r, each spanning r's
// diagonal both ways, for a clip to cut. mem is charged for them while they
// are built: the page they go to is charged for them then.
func hatchLines(mem *limits.Budget, style HatchStyle, distance, angle float64, r typeset.Rect) []typeset.PathOp {
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	reach := float64(detmath.Hypot(r.Width, r.Height) / 2)
	// A set has the angle whose sine and cosine are s and c, and lines lo to
	// hi, at o plus so many distances along its normal.
	type set struct{ s, c, o, lo, hi float64 }
	sets := [3]set{{s: angle}}
	n := 1
	switch style {
	case HatchDouble:
		sets[1].s, n = angle+90, 2
	case HatchTriple:
		sets[1].s, sets[2].s, n = angle+90, angle-45, 3
	case HatchSingle:
	}
	count := 0.0
	for i := range sets[:n] {
		s, c := detmath.Sincos(sets[i].s * math.Pi / 180)
		// The lines pass through the top-left corner: the offsets along
		// the normal of the lines that cross the area.
		o := float64((r.X-cx)*s) + float64((r.Y-cy)*c)
		sets[i] = set{s: s, c: c, o: o, lo: math.Ceil((-reach - o) / distance), hi: math.Floor((reach - o) / distance)}
		count += sets[i].hi - sets[i].lo + 1
	}
	if !numeric.PositiveFinite(count) {
		return nil
	}
	cost := typeset.PathOpsCost(2)
	held := int64(min(count, 1<<53)) // fits int64
	if !mem.Take(held, cost, "the lines of a hatch") {
		return nil
	}
	defer mem.Release(held * cost)
	ops := make([]typeset.PathOp, 0, 2*held)
	for _, t := range sets[:n] {
		// With y down, a counter-clockwise angle runs up the page.
		dx, dy := t.c, -t.s
		for k := t.lo; k <= t.hi; k++ {
			off := t.o + float64(k*distance)
			px, py := cx+float64(off*t.s), cy+float64(off*t.c)
			ops = append(ops,
				typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: px - float64(reach*dx), Y: py - float64(reach*dy)}}},
				typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: px + float64(reach*dx), Y: py + float64(reach*dy)}}})
		}
	}
	return ops
}
