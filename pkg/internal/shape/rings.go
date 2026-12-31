package shape

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Rings is a gradient that runs along rectangles or ellipses about a point,
// each as far from the next on every side, so that the innermost is a line as
// long as the outermost is longer than wide (ODF 1.3, Part 3, 19.218 draw:style
// of draw:gradient: square, rectangular and ellipsoid). Stop 0 is that line and
// stop 1 the outermost ring, past which its color goes on.
type Rings struct {
	// Kind is what the rings are.
	Kind RingKind
	// CenterX and CenterY are the center of the rings, as fractions of the
	// box's width and height.
	CenterX, CenterY float64
	// Angle turns the rings, in degrees counterclockwise.
	Angle float64
	// Border is the share of the outermost ring's sides, from 0 to 1, that
	// the color of stop 1 fills, half at each end.
	Border float64
}

// RingKind is the outline of the rings of [Rings].
type RingKind uint8

// The ring kinds. The outermost ring is the box turned by the rings' angle and
// boxed again, of the box's longer side for RingSquare, and for RingEllipse the
// ellipse through the corners of the box itself.
const (
	RingRectangle RingKind = iota
	RingSquare
	RingEllipse
)

// maxRingBands caps the ellipses a gradient of [RingEllipse] is drawn in: no
// two of more would differ in a color of eight bits. Anti-DoS guard as well.
const maxRingBands = 256

// ringBand is the least width of such an ellipse's band, in points, give or
// take a half: their number doubles from size to size, for shapes near in size
// to share them.
const ringBand = 0.25

// The rings of one proportion are one drawing at every size, a cell in which
// the outermost ring is as wide as high, 2*ringUnit, with as much about it as
// the area the rings fill takes: a power of two times its size, maxRingSpread
// at most, past which the rings are too small to see. The cell reaches
// ringMargin times as far, for a viewer that smooths its edge not to fade that
// of the shape. ringCell is the largest distance from the middle it then has,
// which keeps its numbers within those of a PDF 1.4 reader.
const (
	ringUnit      = 100
	maxRingSpread = 1 << 16
	ringMargin    = 2
	ringCell      = 1 << 13
)

// ringOverlap is how far the ramps to the long sides of rectangular rings go on
// under those to the short ones, as a share of the way from the innermost ring
// to the outermost: enough for a viewer that smooths edges to leave no line
// between them, and too little for one to show at the edge of the shape.
//
// # Corpus evidence
//
//   - probe, odg: at 72, 96, 150 and 300 dpi, poppler and macOS show the
//     diagonals of rings 0.9 to 9 cm wide as evenly as with the ramps to the
//     long sides under the whole cell, and their edges up to nine levels of 255
//     off where the two meet. An overlap of 0.005 leaves lines up to 60 levels
//     off along the diagonals, and the whole cell 245 at the edges.
const ringOverlap = 0.05

// A document draws the rings of its first fullRingCells distinct proportions
// and stops in full, those of the next, up to maxRingCells, in lowRingBands
// ellipses, and any more as a radial gradient, which takes no cell. Anti-DoS
// guard as well: a few words of the source make a gradient of every stop and a
// proportion of every shape, each pair a cell of up to 18 KB in the file.
//
// A page names each cell it paints in the XObject dictionary of its resources,
// and a dictionary holds at most 4,095 entries (ISO 19005-1, 6.1.12).
// maxRingCells is the power of two that leaves as much room again for the
// other forms and the images of the page.
//
// # Corpus evidence
//
//   - libreoffice/odg, odp, ods, odt: no document draws more than one such
//     cell.
const (
	fullRingCells = 1 << 9
	maxRingCells  = 1 << 11
	lowRingBands  = 16
)

// ratioSteps is how many proportions [RingEllipse] gradients are drawn in from
// one to twice it: the nearest puts no color further off than a level of eight
// bits does.
const ratioSteps = 96

// fill returns the fragments that paint the outline ops, fitted to box, with a
// gradient of stops along the rings r: one path, filled with a cell that the
// file holds once for all the shapes of these proportions and stops
// ([typeset.Tiling.Key]).
func (r *Rings) fill(ctx context.Context, ops []typeset.PathOp, box typeset.Rect, stops []typeset.ColorStop) []typeset.Fragment {
	area, ok := typeset.OpsBounds(ops)
	if !ok || !numeric.Finite(r.Angle) || !numeric.Finite(box.Width) || !numeric.Finite(box.Height) {
		return nil
	}
	area = area.Union(box)
	// The rings are painted over one another, opaque, and faded as a whole.
	alpha := stops[0].Color.A
	if slices.ContainsFunc(stops, func(s typeset.ColorStop) bool { return s.Color.A != alpha }) {
		return Faded(ops, box, Paint{Kind: PaintGradient, Stops: stops, Rings: r, ctx: ctx}, r.paint(ops, box, area, stops, 1))
	}
	return r.paint(ops, box, area, stops, alpha)
}

// paint returns what [Rings.fill] does for stops of the one opacity alpha,
// whatever theirs, over area, which holds the outline and its box.
func (r *Rings) paint(ops []typeset.PathOp, box, area typeset.Rect, stops []typeset.ColorStop, alpha float64) []typeset.Fragment {
	sin, cos := detmath.SincosDegrees(r.Angle)
	turn := typeset.Matrix{A: cos, B: -sin, C: sin, D: cos, E: box.X + float64(box.Width*r.CenterX), F: box.Y + float64(box.Height*r.CenterY)}
	w, h := r.outermost(box, math.Abs(sin), math.Abs(cos))
	a, b := float64(w/2*(1-r.Border)), float64(h/2*(1-r.Border))
	if a < b {
		// Quarter turned, for the long side to lie level.
		a, b = b, a
		turn = typeset.Matrix{B: 1, C: -1}.Then(turn)
	}
	spread := ringSpread(typeset.Matrix{A: a, D: b}.Then(turn), area)
	if !(b > minGradientHalf) || spread > maxRingSpread {
		c := stops[len(stops)-1].Color
		c.A = alpha
		return []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: c, Rule: FillRule}}}
	}
	unit := min(ringUnit, ringCell/(ringMargin*spread))
	c := ringDrawing{kind: r.Kind, ratio: max(1e-4, math.Round(b/a*1e6)/1e6), unit: unit, middle: float64(ringMargin * unit * spread)}
	if r.Kind == RingEllipse {
		c.ratio = detmath.Exp(-math.Ln2 / ratioSteps * math.Round(ratioSteps/math.Ln2*detmath.Log(a/b)))
		c.bands = ringBands(b, stops)
	}
	side := 2 * c.middle
	out := []typeset.Fragment{&typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: FillRule, Tiling: &typeset.Tiling{
		Width: side, Height: side, XStep: side, YStep: side,
		Transform: typeset.Translate(-c.middle, -c.middle).Then(typeset.Matrix{A: a / unit, D: b / unit}).Then(turn),
		Draw:      func(held int) typeset.Cell { return c.draw(stops, held) },
		Key:       ringKey{ringDrawing: c, stops: stopsSum(stops)},
	}}}}
	if alpha == 1 {
		return out
	}
	return []typeset.Fragment{&typeset.Group{Opacity: alpha, Content: out}}
}

// ringSpread returns the least power of two from 1 on that, times the square
// from -1 to 1 under m, holds area, and more than [maxRingSpread] for none of
// them up to it.
func ringSpread(m typeset.Matrix, area typeset.Rect) float64 {
	back, ok := m.Invert()
	if !ok {
		return 2 * maxRingSpread
	}
	on := back.Bounds(area)
	far := max(-on.X, -on.Y, on.X+on.Width, on.Y+on.Height)
	spread := 1.0
	for spread <= maxRingSpread && !(far <= spread*(1+1e-6)) {
		spread *= 2
	}
	return spread
}

// ringBands returns how many ellipses a gradient of stops is drawn in whose
// outermost has the half axis b and a longer one.
func ringBands(b float64, stops []typeset.ColorStop) int {
	levels := 0.0
	for i, s := range stops[1:] {
		p, q := stops[i].Color, s.Color
		levels += float64(255 * max(math.Abs(p.R-q.R), math.Abs(p.G-q.G), math.Abs(p.B-q.B)))
	}
	bands := 1
	for bands < maxRingBands && float64(bands)*ringBand < b {
		bands *= 2
	}
	return int(math.Ceil(min(levels, float64(bands)))) // fits int
}

// ringDrawing is the cell rings are drawn in: the outermost about its middle,
// as far from its left and top sides, with both half axes of unit, where the
// rings are ratio times as high as wide, and for [RingEllipse] the number of
// them.
type ringDrawing struct {
	kind                RingKind
	ratio, unit, middle float64
	bands               int
}

// ringKey names a cell and the stops it is drawn in.
type ringKey struct {
	ringDrawing
	stops [sha256.Size]byte
}

// stopsSum returns a digest of the offsets and the colors of stops, without
// their opacity: equal stops have one wherever they are held, and two of
// different stops differ.
func stopsSum(stops []typeset.ColorStop) (sum [sha256.Size]byte) {
	h := sha256.New()
	var b [4 * 8]byte
	for _, s := range stops {
		for i, v := range [4]float64{s.Offset, s.Color.R, s.Color.G, s.Color.B} {
			binary.LittleEndian.PutUint64(b[8*i:], math.Float64bits(v))
		}
		h.Write(b[:])
	}
	h.Sum(sum[:0])
	return sum
}

// outermost returns the size of the outermost ring over box, turned by the
// angle whose sine and cosine are sin and cos without their signs.
//
// # Corpus evidence
//
//   - probe, odg, odp, odt, ods: square, rectangular and ellipsoid gradients of
//     a 3.6 by 1.8 cm shape, about its middle and about a point 25% across and
//     70% down, turned 30 and 90 degrees and of a border of 20%, print their
//     colors within 2% of these rings.
func (r *Rings) outermost(box typeset.Rect, sin, cos float64) (w, h float64) {
	w, h = box.Width, box.Height
	if r.Kind == RingEllipse {
		return w * math.Sqrt2, h * math.Sqrt2
	}
	if r.Kind == RingSquare {
		w = max(w, h)
		h = w
	}
	return float64(w*cos) + float64(h*sin), float64(h*cos) + float64(w*sin)
}

// draw returns the cell filled with rings of stops, opaque, for a document that
// holds held others ([maxRingCells]).
func (d ringDrawing) draw(stops []typeset.ColorStop, held int) typeset.Cell {
	stops = slices.Clone(stops)
	for i := range stops {
		stops[i].Color.A = 1
	}
	if held >= maxRingCells {
		return d.radial(stops)
	}
	if d.kind != RingEllipse {
		return typeset.Cell{Content: d.rectangles(stops)}
	}
	near := ""
	if held >= fullRingCells && d.bands > lowRingBands {
		d.bands, near = lowRingBands, fmt.Sprintf("ellipsoid gradients past the first %d of different proportions or colors are drawn in %d bands", fullRingCells, lowRingBands)
	}
	return typeset.Cell{Content: d.ellipses(stops), Near: near}
}

// radial returns the radial gradient that comes nearest the rings: ellipses of
// their proportion, the outermost that of [RingEllipse] or through the corners
// of the others'.
func (d ringDrawing) radial(stops []typeset.ColorStop) typeset.Cell {
	near := [...]string{
		RingRectangle: "rectangular gradients past the first %d of different proportions or colors are drawn ellipsoid",
		RingSquare:    "square gradients past the first %d of different proportions or colors are drawn radial",
		RingEllipse:   "ellipsoid gradients past the first %d of different proportions or colors are drawn in ellipses of one shape",
	}[d.kind]
	r := d.unit
	if d.kind != RingEllipse {
		r = float64(r * math.Sqrt2)
	}
	stops, _ = typeset.FitStops(stops)
	middle := typeset.Point{X: d.middle, Y: d.middle}
	return typeset.Cell{
		Shading: &typeset.Shading{Kind: typeset.Radial, From: middle, To: middle, ToRadius: r, Stops: stops},
		Near:    fmt.Sprintf(near, maxRingCells),
	}
}

// rectangles returns rectangular rings: the ramps to the long sides first, then
// those to the short ones, each between the diagonals from the ends of the
// innermost ring. Nothing else lies under either: the edge of the shape would
// show it in a viewer that smooths edges.
func (d ringDrawing) rectangles(stops []typeset.ColorStop) []typeset.Fragment {
	both := make([]typeset.ColorStop, 0, 2*len(stops))
	for _, s := range slices.Backward(stops) {
		both = append(both, typeset.ColorStop{Offset: (1 - s.Offset) / 2, Color: s.Color})
	}
	for _, s := range stops[1:] {
		both = append(both, typeset.ColorStop{Offset: (1 + s.Offset) / 2, Color: s.Color})
	}
	both, _ = typeset.FitStops(both)
	m := d.middle
	at := func(x, y float64) typeset.Point { return typeset.Point{X: m + x, Y: m + y} }
	ramp := func(from, to typeset.Point, stops []typeset.ColorStop, outline ...typeset.Point) typeset.Fragment {
		ops := make([]typeset.PathOp, 0, len(outline)+1)
		for _, q := range outline {
			ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{q}})
		}
		ops[0].Kind = typeset.MoveTo
		return &typeset.Path{Ops: append(ops, typeset.PathOp{Kind: typeset.ClosePath}), Fill: &typeset.Fill{Shading: &typeset.Shading{Kind: typeset.Axial, From: from, To: to, Stops: stops}}}
	}
	// The diagonals run from end to corner at the sides of the cell.
	end := float64(d.unit * (1 - d.ratio))
	corner := end + float64(m*d.ratio)
	over := float64(ringOverlap * d.ratio * d.unit)
	in, out := end+over, corner+over
	return []typeset.Fragment{
		ramp(at(0, -d.unit), at(0, d.unit), both, at(-in, 0), at(-out, -m), at(out, -m), at(in, 0), at(out, m), at(-out, m)),
		ramp(at(-end, 0), at(-d.unit, 0), stops, at(-end, 0), at(-corner, -m), at(-m, -m), at(-m, m), at(-corner, m)),
		ramp(at(end, 0), at(d.unit, 0), stops, at(end, 0), at(corner, -m), at(m, -m), at(m, m), at(corner, m)),
	}
}

// ellipses returns elliptic rings: ellipses of flat color, each over the wider
// ones, over the color of the last stop.
func (d ringDrawing) ellipses(stops []typeset.ColorStop) []typeset.Fragment {
	flat := func(ops []typeset.PathOp, c typeset.Color) typeset.Fragment {
		return &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: c}}
	}
	out := make([]typeset.Fragment, 0, d.bands+1)
	out = append(out, flat(d.ground(), stops[len(stops)-1].Color))
	for i := d.bands; i > 0; i-- {
		at := float64(i) / float64(d.bands)
		out = append(out, flat(typeset.EllipseOps(d.middle, d.middle, float64(d.unit*(1-float64(d.ratio*(1-at)))), float64(d.unit*at)), typeset.StopColor(stops, (float64(i)-0.5)/float64(d.bands))))
	}
	return out
}

// ground returns the outline of the whole cell.
func (d ringDrawing) ground() []typeset.PathOp {
	return typeset.RectOps(typeset.Rect{Width: 2 * d.middle, Height: 2 * d.middle})
}
