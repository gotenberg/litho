package typeset

import (
	"math"
	"slices"
)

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

// CubicPiece returns the part of the cubic Bézier p0..p3 from parameter
// t0 to t1, by de Casteljau's construction.
func CubicPiece(p0, p1, p2, p3 Point, t0, t1 float64) (Point, Point, Point, Point) {
	// Cut at t1, keep the head; cut the head at t0/t1, keep the tail.
	split := func(a, b, c, d Point, t float64) (Point, Point, Point, Point, Point, Point, Point) {
		ab, bc, cd := Lerp(a, b, t), Lerp(b, c, t), Lerp(c, d, t)
		abc, bcd := Lerp(ab, bc, t), Lerp(bc, cd, t)
		abcd := Lerp(abc, bcd, t)
		return a, ab, abc, abcd, bcd, cd, d
	}
	a, b, c, d := p0, p1, p2, p3
	if t1 < 1 {
		a, b, c, d, _, _, _ = split(p0, p1, p2, p3, t1)
	}
	if t0 > 0 && t1 > 0 {
		_, _, _, a, b, c, d = split(a, b, c, d, t0/t1)
	}
	return a, b, c, d
}

// Lerp returns the point t of the way from a to b.
func Lerp(a, b Point, t float64) Point {
	return Point{X: a.X + float64((b.X-a.X)*t), Y: a.Y + float64((b.Y-a.Y)*t)}
}

// CubicExtremes returns the parameters in (0, 1) where the cubic Bézier
// of the values v0 to v3 turns: the first n of at, a quadratic's two
// roots at most.
func CubicExtremes(v0, v1, v2, v3 float64) (at [2]float64, n int) {
	// The derivative over 3 is a t² + b t + c.
	a := float64(-v0+float64(3*v1)) - float64(3*v2) + v3
	bb := float64(2 * (v0 - float64(2*v1) + v2))
	c := v1 - v0
	add := func(s float64) {
		if s > 0 && s < 1 {
			at[n] = s
			n++
		}
	}
	const eps = 1e-12
	if math.Abs(a) < eps {
		if math.Abs(bb) >= eps {
			add(-c / bb)
		}
		return at, n
	}
	disc := float64(bb*bb) - float64(4*float64(a*c))
	if disc < 0 {
		return at, n
	}
	r := math.Sqrt(disc)
	add((-bb + r) / float64(2*a))
	add((-bb - r) / float64(2*a))
	return at, n
}

// OpsBounds returns the box of the outline ops, a curve's own extent
// rather than its control points', and false for one of no finite point.
func OpsBounds(ops []PathOp) (Rect, bool) {
	b := newBounds()
	var cur Point
	for _, op := range ops {
		switch op.Kind {
		case MoveTo, LineTo:
			cur = op.P[0]
			b.point(Identity, cur.X, cur.Y)
		case CurveTo:
			p0, p1, p2, p3 := cur, op.P[0], op.P[1], op.P[2]
			cur = p3
			b.point(Identity, p3.X, p3.Y)
			for _, v := range [2][4]float64{{p0.X, p1.X, p2.X, p3.X}, {p0.Y, p1.Y, p2.Y, p3.Y}} {
				at, n := CubicExtremes(v[0], v[1], v[2], v[3])
				for _, t := range at[:n] {
					q := CubicAt(p0, p1, p2, p3, t)
					b.point(Identity, q.X, q.Y)
				}
			}
		case ClosePath:
		}
	}
	return Rect{X: b.x0, Y: b.y0, Width: b.x1 - b.x0, Height: b.y1 - b.y0}, b.x1 >= b.x0 && b.y1 >= b.y0
}
