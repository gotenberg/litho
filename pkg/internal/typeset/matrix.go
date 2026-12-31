package typeset

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// Translate returns the transform that moves by (x, y).
func Translate(x, y float64) Matrix { return Matrix{A: 1, D: 1, E: x, F: y} }

// Then returns the transform that applies m, then n. Each product is rounded
// before it is summed, so every architecture computes the same matrix.
func (m Matrix) Then(n Matrix) Matrix {
	return Matrix{
		A: float64(m.A*n.A) + float64(m.B*n.C),
		B: float64(m.A*n.B) + float64(m.B*n.D),
		C: float64(m.C*n.A) + float64(m.D*n.C),
		D: float64(m.C*n.B) + float64(m.D*n.D),
		E: float64(m.E*n.A) + float64(m.F*n.C) + n.E,
		F: float64(m.E*n.B) + float64(m.F*n.D) + n.F,
	}
}

// Apply returns p mapped by m.
func (m Matrix) Apply(p Point) Point {
	x, y := m.ApplyXY(p.X, p.Y)
	return Point{X: x, Y: y}
}

// ApplyXY returns the point (x, y) mapped by m.
func (m Matrix) ApplyXY(x, y float64) (float64, float64) {
	return float64(m.A*x) + float64(m.C*y) + m.E, float64(m.B*x) + float64(m.D*y) + m.F
}

// Invert returns the inverse of m, false when it has none.
func (m Matrix) Invert() (Matrix, bool) {
	det := float64(m.A*m.D) - float64(m.B*m.C)
	if !numeric.Finite(det) || math.Abs(det) < 1e-12 {
		return Matrix{}, false
	}
	inv := Matrix{A: m.D / det, B: -m.B / det, C: -m.C / det, D: m.A / det}
	inv.E = -float64(inv.A*m.E) - float64(inv.C*m.F)
	inv.F = -float64(inv.B*m.E) - float64(inv.D*m.F)
	return inv, true
}

// Bounds returns the bounding box of r mapped by m.
func (m Matrix) Bounds(r Rect) Rect {
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	for _, p := range [4]Point{{X: r.X, Y: r.Y}, {X: r.X + r.Width, Y: r.Y}, {X: r.X, Y: r.Y + r.Height}, {X: r.X + r.Width, Y: r.Y + r.Height}} {
		x, y := m.ApplyXY(p.X, p.Y)
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	return Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// OrIdentity returns m, or [Identity] for the zero value: what the Transform
// of a [Group], a [Shading] or a [Tiling] left out stands for.
func (m Matrix) OrIdentity() Matrix {
	if m == (Matrix{}) {
		return Identity
	}
	return m
}
