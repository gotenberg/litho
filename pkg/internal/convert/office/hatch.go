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

// Hatch is a fill of parallel lines (ODF 1.3, Part 3, 16.42.5 draw:hatch):
// its style, the points between the lines of a set, the angle of the first
// set in degrees counterclockwise from the horizontal, and the color.
type Hatch struct {
	Style           HatchStyle
	Distance, Angle float64
	Color           typeset.Color
}

// Draw returns the lines of h over the area ops encloses within r, clipped to
// it, every set through r's top-left corner, as LibreOffice lays a hatch on the
// area it fills. onPage is the transform the area is painted under, up to a
// move: the lines keep their angle and their distance on the page whatever it
// turns, mirrors or skews, and pass through the top-left corner of the bounds
// of r there. Lines no further apart than they are wide leave nothing of the
// area bare, which is painted whole. It returns nil for a transparent hatch or
// one without spacing, an area that is not finite and lines mem cannot hold,
// which refuses them.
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
func (h Hatch) Draw(mem *limits.Budget, ops []typeset.PathOp, r typeset.Rect, onPage typeset.Matrix) []typeset.Fragment {
	if !(h.Color.A > 0) || !numeric.PositiveFinite(h.Distance) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) || !numeric.Finite(r.Width) || !numeric.Finite(r.Height) {
		return nil
	}
	if h.Distance <= HatchLineWidth {
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: h.Color}}}
	}
	onPage.E, onPage.F = 0, 0
	back, ok := onPage.Invert()
	if !ok {
		// An area flat on the page shows no line.
		return nil
	}
	lines := h.lines(mem, onPage.Bounds(r))
	if lines == nil {
		return nil
	}
	drawn := []typeset.Fragment{&typeset.Path{Ops: lines, Stroke: &typeset.Stroke{Color: h.Color, Width: HatchLineWidth}}}
	if onPage != typeset.Identity {
		drawn = []typeset.Fragment{&typeset.Group{Transform: back, Opacity: 1, Content: drawn}}
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: typeset.Identity, Opacity: 1,
		Clip:    &typeset.Path{Ops: ops, Fill: &typeset.Fill{}},
		Content: drawn,
	}}
}

// lines returns the lines of h over r, each spanning r's diagonal both ways,
// for a clip to cut. mem is charged for them while they are built: the page
// they go to is charged for them then.
func (h Hatch) lines(mem *limits.Budget, r typeset.Rect) []typeset.PathOp {
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	reach := float64(detmath.Hypot(r.Width, r.Height) / 2)
	// A set has the angle whose sine and cosine are s and c, and lines lo to
	// hi, at o plus so many distances along its normal.
	type set struct{ s, c, o, lo, hi float64 }
	sets := [3]set{{s: h.Angle}}
	n := 1
	switch h.Style {
	case HatchDouble:
		sets[1].s, n = h.Angle+90, 2
	case HatchTriple:
		sets[1].s, sets[2].s, n = h.Angle+90, h.Angle+45, 3
	case HatchTripleBack:
		sets[1].s, sets[2].s, n = h.Angle+90, h.Angle-45, 3
	case HatchSingle:
	}
	count := 0.0
	for i := range sets[:n] {
		s, c := detmath.Sincos(sets[i].s * math.Pi / 180)
		// The lines pass through the top-left corner: the offsets along
		// the normal of the lines that cross the area.
		o := float64((r.X-cx)*s) + float64((r.Y-cy)*c)
		sets[i] = set{s: s, c: c, o: o, lo: math.Ceil((-reach - o) / h.Distance), hi: math.Floor((reach - o) / h.Distance)}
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
			off := t.o + float64(k*h.Distance)
			px, py := cx+float64(off*t.s), cy+float64(off*t.c)
			ops = append(ops,
				typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: px - float64(reach*dx), Y: py - float64(reach*dy)}}},
				typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: px + float64(reach*dx), Y: py + float64(reach*dy)}}})
		}
	}
	return ops
}
