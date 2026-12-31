package svg

import (
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// BasicShape returns the clipping path of the basic shape s in the
// reference box r (CSS Shapes 1, 3.1), false when it encloses nothing.
func BasicShape(s *css.Shape, r typeset.Rect) (*typeset.Path, bool) {
	w, h := r.Width, r.Height
	fill := &typeset.Fill{}
	if s.EvenOdd {
		fill.Rule = typeset.EvenOdd
	}
	var ops []typeset.PathOp
	switch s.Kind {
	case css.ShapeInset:
		in := typeset.Rect{X: r.X + s.Inset[css.Left].Resolve(w), Y: r.Y + s.Inset[css.Top].Resolve(h)}
		in.Width = r.X + w - s.Inset[css.Right].Resolve(w) - in.X
		in.Height = r.Y + h - s.Inset[css.Bottom].Resolve(h) - in.Y
		if in.Width <= 0 || in.Height <= 0 {
			return nil, false
		}
		var radii [4][2]float64
		for c, rd := range s.Radii {
			// The radii's percentages are of the reference box, not of
			// the inset rectangle (CSS Shapes 1, 3.1, inset()).
			radii[c] = [2]float64{max(rd.H.Resolve(w), 0), max(rd.V.Resolve(h), 0)}
			if radii[c][0] == 0 || radii[c][1] == 0 {
				radii[c] = [2]float64{}
			}
		}
		ops = typeset.RoundedRectOps(in, typeset.FitRadii(in, radii))
	case css.ShapeCircle, css.ShapeEllipse:
		cx, cy := s.Center[0].Resolve(w), s.Center[1].Resolve(h)
		dx0, dx1, dy0, dy1 := math.Abs(cx), math.Abs(w-cx), math.Abs(cy), math.Abs(h-cy)
		side := func(sr css.ShapeRadius, near, far, ref float64) float64 {
			switch sr.Side {
			case css.RadiusFarthest:
				return far
			case css.RadiusLength:
				return max(sr.Length.Resolve(ref), 0)
			case css.RadiusClosestCorner:
				return detmath.Hypot(min(dx0, dx1), min(dy0, dy1))
			case css.RadiusFarthestCorner:
				return detmath.Hypot(max(dx0, dx1), max(dy0, dy1))
			case css.RadiusClosest:
			}
			return near
		}
		var rx, ry float64
		if s.Kind == css.ShapeCircle {
			// A circle's percentage is of the reference box's diagonal
			// over the square root of 2 (CSS Shapes 1, 3.1).
			rx = side(s.Radius[0], min(dx0, dx1, dy0, dy1), max(dx0, dx1, dy0, dy1), detmath.Hypot(w, h)/math.Sqrt2)
			ry = rx
		} else {
			rx = side(s.Radius[0], min(dx0, dx1), max(dx0, dx1), w)
			ry = side(s.Radius[1], min(dy0, dy1), max(dy0, dy1), h)
		}
		if rx <= 0 || ry <= 0 {
			return nil, false
		}
		e := typeset.Rect{X: r.X + cx - rx, Y: r.Y + cy - ry, Width: 2 * rx, Height: 2 * ry}
		ops = typeset.RoundedRectOps(e, [4][2]float64{{rx, ry}, {rx, ry}, {rx, ry}, {rx, ry}})
	case css.ShapePolygon:
		pts := make([]typeset.Point, len(s.Points))
		for i, pt := range s.Points {
			pts[i] = typeset.Point{X: r.X + pt[0].Resolve(w), Y: r.Y + pt[1].Resolve(h)}
		}
		ops = RoundedPolygon(pts, s.Round)
	case css.ShapePath, css.ShapeShape:
		// Path data is in CSS pixels from the reference box's top left.
		data, _ := PathData(BasicShapeData(s, w, h)) // a path cut short by an error clips with what it drew, as SVG 1.1, F.2 asks
		k := s.PathPixel()
		for _, op := range data {
			for i := range op.P {
				op.P[i] = typeset.Point{X: r.X + float64(op.P[i].X*k), Y: r.Y + float64(op.P[i].Y*k)}
			}
			ops = append(ops, op)
		}
	}
	if len(ops) < 3 {
		return nil, false
	}
	return &typeset.Path{Ops: ops, Fill: fill}, true
}

// RoundedPolygon returns the closed path through pts, each vertex
// rounded by a circle of radius round tangent to both its sides, centred
// on the bisector of its angle (CSS Shapes 1, 3.1, polygon()). The radius
// of each vertex is clamped so that its rounding takes at most half of
// either side: tan(angle / 2) times half the side. The arc is drawn as
// one cubic Bézier curve.
func RoundedPolygon(pts []typeset.Point, round float64) []typeset.PathOp {
	ops := make([]typeset.PathOp, 0, 2*len(pts)+1)
	n := len(pts)
	for i, p := range pts {
		k := typeset.LineTo
		if i == 0 {
			k = typeset.MoveTo
		}
		if !(round > 0) || n < 3 {
			ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{p}})
			continue
		}
		a, b := pts[(i+n-1)%n], pts[(i+1)%n]
		la, lb := detmath.Hypot(a.X-p.X, a.Y-p.Y), detmath.Hypot(b.X-p.X, b.Y-p.Y)
		if la <= 0 || lb <= 0 {
			ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{p}})
			continue
		}
		ua := typeset.Point{X: (a.X - p.X) / la, Y: (a.Y - p.Y) / la}
		ub := typeset.Point{X: (b.X - p.X) / lb, Y: (b.Y - p.Y) / lb}
		angle := detmath.Acos(min(max(float64(ua.X*ub.X)+float64(ua.Y*ub.Y), -1), 1))
		half := detmath.Tan(angle / 2)
		if !(half > 0) || angle >= math.Pi {
			ops = append(ops, typeset.PathOp{Kind: k, P: [3]typeset.Point{p}})
			continue
		}
		r := min(round, half*la/2, half*lb/2)
		d := r / half
		t1 := typeset.Point{X: p.X + float64(ua.X*d), Y: p.Y + float64(ua.Y*d)}
		t2 := typeset.Point{X: p.X + float64(ub.X*d), Y: p.Y + float64(ub.Y*d)}
		// The arc turns by pi less the angle; its control points lie on
		// the tangents, toward the vertex, 4/3 tan(turn / 4) r away.
		c := 4.0 / 3 * detmath.Tan((math.Pi-angle)/4) * r
		ops = append(ops,
			typeset.PathOp{Kind: k, P: [3]typeset.Point{t1}},
			typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{
				{X: t1.X - float64(ua.X*c), Y: t1.Y - float64(ua.Y*c)}, {X: t2.X - float64(ub.X*c), Y: t2.Y - float64(ub.Y*c)}, t2,
			}})
	}
	return append(ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// BasicShapeData returns the SVG path data of a path() or a shape() in a
// reference box w by h points, in CSS pixels: a shape()'s commands are
// the path commands of the same name, its lengths resolved against the
// box (CSS Shapes 1, 3.2.1).
func BasicShapeData(s *css.Shape, w, h float64) string {
	if s.Kind == css.ShapePath {
		return s.Path
	}
	var b []byte
	for _, c := range s.Commands {
		b = append(b, c.Op)
		for i, a := range c.Args {
			ref := w
			switch {
			case c.OneRadius && i < 2:
				ref = detmath.Hypot(w, h) / math.Sqrt2
			case i < len(c.Vertical) && c.Vertical[i]:
				ref = h
			}
			if c.Op|0x20 == 'a' && i == 2 {
				b = append(b, ' ')
				b = strconv.AppendFloat(b, c.Rotate, 'g', -1, 64)
				b = append(b, ' ', boolDigit(c.Large), ' ', boolDigit(c.Sweep))
			}
			b = append(b, ' ')
			b = strconv.AppendFloat(b, a.Resolve(ref)/css.Pt, 'g', -1, 64)
		}
		b = append(b, ' ')
	}
	return string(b)
}

// boolDigit returns the flag digit of an arc, '1' for set.
func boolDigit(v bool) byte {
	if v {
		return '1'
	}
	return '0'
}
