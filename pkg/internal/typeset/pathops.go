package typeset

import "slices"

// Kappa is where a cubic Bézier curve that draws a quarter of a circle has
// its control points: at this share of the radius from its ends, along the
// tangents.
const Kappa = 0.5522847498

// RectOps returns the closed path of the rectangle r, from its top-left
// corner, clockwise on the page.
func RectOps(r Rect) []PathOp {
	return []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: r.X, Y: r.Y}}},
		{Kind: LineTo, P: [3]Point{{X: r.X + r.Width, Y: r.Y}}},
		{Kind: LineTo, P: [3]Point{{X: r.X + r.Width, Y: r.Y + r.Height}}},
		{Kind: LineTo, P: [3]Point{{X: r.X, Y: r.Y + r.Height}}},
		{Kind: ClosePath},
	}
}

// RoundedRectOps returns the closed path of the rectangle r with elliptical
// corners, each a cubic Bézier curve. radii holds the horizontal and the
// vertical radius of the top left, top right, bottom right and bottom left
// corners.
func RoundedRectOps(r Rect, radii [4][2]float64) []PathOp {
	if radii == [4][2]float64{} {
		return RectOps(r)
	}
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.Width, r.Y+r.Height
	tl, tr, br, bl := radii[0], radii[1], radii[2], radii[3]
	pt := func(x, y float64) Point { return Point{X: x, Y: y} }
	ops := []PathOp{{Kind: MoveTo, P: [3]Point{pt(x0+tl[0], y0)}}}
	line := func(x, y float64) {
		ops = append(ops, PathOp{Kind: LineTo, P: [3]Point{pt(x, y)}})
	}
	curve := func(c1, c2, to Point) {
		ops = append(ops, PathOp{Kind: CurveTo, P: [3]Point{c1, c2, to}})
	}
	line(x1-tr[0], y0)
	if tr[0] > 0 {
		curve(pt(x1-tr[0]+float64(Kappa*tr[0]), y0), pt(x1, y0+tr[1]-float64(Kappa*tr[1])), pt(x1, y0+tr[1]))
	}
	line(x1, y1-br[1])
	if br[0] > 0 {
		curve(pt(x1, y1-br[1]+float64(Kappa*br[1])), pt(x1-br[0]+float64(Kappa*br[0]), y1), pt(x1-br[0], y1))
	}
	line(x0+bl[0], y1)
	if bl[0] > 0 {
		curve(pt(x0+bl[0]-float64(Kappa*bl[0]), y1), pt(x0, y1-bl[1]+float64(Kappa*bl[1])), pt(x0, y1-bl[1]))
	}
	line(x0, y0+tl[1])
	if tl[0] > 0 {
		curve(pt(x0, y0+tl[1]-float64(Kappa*tl[1])), pt(x0+tl[0]-float64(Kappa*tl[0]), y0), pt(x0+tl[0], y0))
	}
	return append(ops, PathOp{Kind: ClosePath})
}

// FitRadii returns the corner radii of r, as [RoundedRectOps] takes them,
// scaled down together so that adjacent ones fit their side (CSS Backgrounds
// 3, 5.5).
func FitRadii(r Rect, radii [4][2]float64) [4][2]float64 {
	f := 1.0
	ratio := func(side, sum float64) {
		if sum > 0 {
			f = min(f, side/sum)
		}
	}
	ratio(r.Width, radii[0][0]+radii[1][0])
	ratio(r.Width, radii[3][0]+radii[2][0])
	ratio(r.Height, radii[0][1]+radii[3][1])
	ratio(r.Height, radii[1][1]+radii[2][1])
	if f < 1 {
		for c := range radii {
			radii[c][0] *= f
			radii[c][1] *= f
		}
	}
	return radii
}

// LineOps returns the open path of the segment from (x1, y1) to (x2, y2).
func LineOps(x1, y1, x2, y2 float64) []PathOp {
	return []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: x1, Y: y1}}},
		{Kind: LineTo, P: [3]Point{{X: x2, Y: y2}}},
	}
}

// EllipseOps returns the closed path of the ellipse of center (cx, cy) and
// radii rx and ry, in four cubic Bézier curves, from its rightmost point,
// clockwise on the page.
func EllipseOps(cx, cy, rx, ry float64) []PathOp {
	kx, ky := float64(rx*Kappa), float64(ry*Kappa)
	return []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: cx + rx, Y: cy}}},
		{Kind: CurveTo, P: [3]Point{{X: cx + rx, Y: cy + ky}, {X: cx + kx, Y: cy + ry}, {X: cx, Y: cy + ry}}},
		{Kind: CurveTo, P: [3]Point{{X: cx - kx, Y: cy + ry}, {X: cx - rx, Y: cy + ky}, {X: cx - rx, Y: cy}}},
		{Kind: CurveTo, P: [3]Point{{X: cx - rx, Y: cy - ky}, {X: cx - kx, Y: cy - ry}, {X: cx, Y: cy - ry}}},
		{Kind: CurveTo, P: [3]Point{{X: cx + kx, Y: cy - ry}, {X: cx + rx, Y: cy - ky}, {X: cx + rx, Y: cy}}},
		{Kind: ClosePath},
	}
}

// MapOps returns ops mapped by m: a new slice, or ops itself under the
// identity.
func MapOps(ops []PathOp, m Matrix) []PathOp {
	if m == Identity {
		return slices.Clip(ops)
	}
	out := make([]PathOp, len(ops))
	for i, op := range ops {
		out[i].Kind = op.Kind
		for j, p := range op.P {
			out[i].P[j] = m.Apply(p)
		}
	}
	return out
}

// CubicAt returns the point at the parameter t of the cubic Bézier curve p0
// to p3.
func CubicAt(p0, p1, p2, p3 Point, t float64) Point {
	s := 1 - t
	a, b, c, d := float64(s*s)*s, float64(3*s*s)*t, float64(3*s*t)*t, float64(t*t)*t
	return Point{
		X: float64(a*p0.X) + float64(b*p1.X) + float64(c*p2.X) + float64(d*p3.X),
		Y: float64(a*p0.Y) + float64(b*p1.Y) + float64(c*p2.Y) + float64(d*p3.Y),
	}
}
