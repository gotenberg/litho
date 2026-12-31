package geom

import "github.com/gotenberg/litho/pkg/internal/numeric"

// Point is a position in some coordinate space; the caller knows which.
type Point struct {
	X, Y float64
}

// Matrix is an affine transform [a b c d e f] (ISO 32000-1, 8.3.3).
type Matrix [6]float64

// Identity is the transform that maps every point to itself.
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Apply maps p through m.
func (m Matrix) Apply(p Point) Point {
	return Point{X: float64(m[0]*p.X) + float64(m[2]*p.Y) + m[4], Y: float64(m[1]*p.X) + float64(m[3]*p.Y) + m[5]}
}

// ApplyVector maps the direction v through m, ignoring the translation.
func (m Matrix) ApplyVector(v Point) Point {
	return Point{X: float64(m[0]*v.X) + float64(m[2]*v.Y), Y: float64(m[1]*v.X) + float64(m[3]*v.Y)}
}

// Mul returns the transform that applies m, then n. In the content stream,
// "m cm" with current matrix n leaves m.Mul(n) in force (ISO 32000-1, 8.4.4).
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		float64(m[0]*n[0]) + float64(m[1]*n[2]),
		float64(m[0]*n[1]) + float64(m[1]*n[3]),
		float64(m[2]*n[0]) + float64(m[3]*n[2]),
		float64(m[2]*n[1]) + float64(m[3]*n[3]),
		float64(m[4]*n[0]) + float64(m[5]*n[2]) + n[4],
		float64(m[4]*n[1]) + float64(m[5]*n[3]) + n[5],
	}
}

// Det returns the determinant of the linear part of m.
func (m Matrix) Det() float64 {
	return float64(m[0]*m[3]) - float64(m[1]*m[2])
}

// Invert returns the inverse of m, and false when the determinant of m is zero
// in float64, or when it or an entry of the inverse is not finite, as for a
// matrix holding NaN or an infinity.
func (m Matrix) Invert() (Matrix, bool) {
	det := m.Det()
	if det == 0 || !numeric.Finite(det) {
		return Matrix{}, false
	}
	inv := Matrix{
		m[3] / det,
		-m[1] / det,
		-m[2] / det,
		m[0] / det,
		(float64(m[2]*m[5]) - float64(m[3]*m[4])) / det,
		(float64(m[1]*m[4]) - float64(m[0]*m[5])) / det,
	}
	for _, v := range inv {
		if !numeric.Finite(v) {
			return Matrix{}, false
		}
	}
	return inv, true
}

// Op is one path construction step.
type Op uint8

// The path operations. MoveTo and LineTo take one point, CubicTo three (two
// control points, then the end point), and Close none. They mirror m, l, c
// and h of ISO 32000-1, 8.5.2; v, y and re are written as these.
const (
	MoveTo Op = iota
	LineTo
	CubicTo
	Close
)

// Path is a sequence of subpaths. Ops lists the steps and Pts the points
// they consume, in order.
//
// A copy of a Path shares Ops and Pts with it, so an append to one may
// overwrite what an append to the other put there.
type Path struct {
	Ops []Op
	Pts []Point
}

// MoveTo starts a new subpath at pt.
func (p *Path) MoveTo(pt Point) {
	if p.Pts == nil {
		// Room for a rectangle: append alone allocates for one point, then
		// for two, then for four.
		p.Pts = make([]Point, 0, 4)
	}
	p.Ops = append(p.Ops, MoveTo)
	p.Pts = append(p.Pts, pt)
}

// LineTo adds a straight segment to pt.
func (p *Path) LineTo(pt Point) {
	p.Ops = append(p.Ops, LineTo)
	p.Pts = append(p.Pts, pt)
}

// CubicTo adds a cubic Bézier segment with control points c1 and c2 ending
// at end.
func (p *Path) CubicTo(c1, c2, end Point) {
	p.Ops = append(p.Ops, CubicTo)
	p.Pts = append(p.Pts, c1, c2, end)
}

// Close closes the current subpath with a straight segment to its start.
func (p *Path) Close() {
	p.Ops = append(p.Ops, Close)
}

// Empty reports whether the path holds no step.
func (p *Path) Empty() bool {
	return len(p.Ops) == 0
}

// Transform returns a copy of p with every point mapped through m. An affine
// map sends a Bézier's control points to the control points of its image, so
// mapping the points maps the curve.
func (p Path) Transform(m Matrix) Path {
	return p.TransformInto(m, Path{Pts: make([]Point, 0, len(p.Pts))})
}

// TransformInto is [Path.Transform] writing over the slices of buf, which
// grow when p does not fit in them. buf shares no memory with p.
func (p Path) TransformInto(m Matrix, buf Path) Path {
	out := Path{Ops: append(buf.Ops[:0], p.Ops...), Pts: buf.Pts[:0]}
	for _, pt := range p.Pts {
		out.Pts = append(out.Pts, m.Apply(pt))
	}
	return out
}

// Rect is an axis-aligned rectangle with Min ≤ Max on both axes.
type Rect struct {
	Min, Max Point
}

// Bounds returns the rectangle holding every point of p, control points
// included, and false for a path with no point. A Bézier lies inside the hull
// of its control points, so the box contains the curve. A NaN X or Y among the
// points makes Min and Max NaN on that axis.
func (p Path) Bounds() (Rect, bool) {
	if len(p.Pts) == 0 {
		return Rect{}, false
	}
	r := Rect{Min: p.Pts[0], Max: p.Pts[0]}
	for _, pt := range p.Pts[1:] {
		r.Min.X = min(r.Min.X, pt.X)
		r.Min.Y = min(r.Min.Y, pt.Y)
		r.Max.X = max(r.Max.X, pt.X)
		r.Max.Y = max(r.Max.Y, pt.Y)
	}
	return r, true
}

// HalveCurve gives flatten the cubic Bézier curve c, or its parts in order:
// where flatten returns false, the part is cut at the middle of its parameter
// range and flatten gets each half instead. last says the part was halved so
// often, times in all, that flatten must return true for it: HalveCurve halves
// on where it does not.
func HalveCurve(c [4]Point, times int, flatten func(c [4]Point, last bool) bool) {
	if flatten(c, times <= 0) {
		return
	}
	// The parts still to give, the next one last: on the stack for a curve
	// halved up to seven times.
	var buf [8]curvePart
	for parts := halve(buf[:0], curvePart{c: c}); len(parts) > 0; {
		p := parts[len(parts)-1]
		parts = parts[:len(parts)-1]
		if !flatten(p.c, p.halved >= times) {
			parts = halve(parts, p)
		}
	}
}

// curvePart is a part of a curve, and how often the curve was halved to get it.
type curvePart struct {
	c      [4]Point
	halved int
}

// halve appends the two halves of p to parts, the first one last.
func halve(parts []curvePart, p curvePart) []curvePart {
	a, m, b := middle(p.c[0], p.c[1]), middle(p.c[1], p.c[2]), middle(p.c[2], p.c[3])
	am, mb := middle(a, m), middle(m, b)
	mid := middle(am, mb)
	return append(parts, curvePart{[4]Point{mid, mb, b, p.c[3]}, p.halved + 1}, curvePart{[4]Point{p.c[0], a, am, mid}, p.halved + 1})
}

// middle returns the middle of a and b, finite when they are.
func middle(a, b Point) Point {
	return Point{X: float64(a.X/2) + float64(b.X/2), Y: float64(a.Y/2) + float64(b.Y/2)}
}

// MaxCurveHalvings is a bound for [HalveCurve] that no curve reaches before its
// parts are straight: each halving divides the bend of a curve by four, so 600
// bring any float64 below a pixel.
const MaxCurveHalvings = 600

// Outside reports whether pts lie wholly above, below, left or right of r. A
// curve whose control points do then covers no part of r, and its chord crosses
// every horizontal line the same signed number of times (the signed count
// depends on the endpoints only), so the chord leaves the winding numbers
// inside r unchanged.
//
// A comparison with NaN fails: a point with a NaN X is neither left nor right
// of r, one with a NaN Y neither above nor below it. With no point, Outside
// reports true.
func (r Rect) Outside(pts ...Point) bool {
	above, below, left, right := true, true, true, true
	for _, p := range pts {
		above = above && p.Y <= r.Min.Y
		below = below && p.Y >= r.Max.Y
		left = left && p.X <= r.Min.X
		right = right && p.X >= r.Max.X
	}
	return above || below || left || right
}

// Grow returns r with each side moved outward by d.
func (r Rect) Grow(d float64) Rect {
	return Rect{Min: Point{X: r.Min.X - d, Y: r.Min.Y - d}, Max: Point{X: r.Max.X + d, Y: r.Max.Y + d}}
}
