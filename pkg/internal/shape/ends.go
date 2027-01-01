package shape

import (
	"context"
	"math"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// LineEnd is a line end drawn from an outline of its document's, as an ODF
// draw:marker is (ODF 1.3, Part 3, 16.42.8), where [ArrowKind] names the
// arrowheads the engine draws.
type LineEnd struct {
	// Ops is the outline, filled by the even-odd rule. Lines share it:
	// don't change it.
	Ops []typeset.PathOp
	// Extremes are the points of Ops its box is taken from, whichever way
	// the end points ([Extremes]).
	Extremes []typeset.Point
	// Fit maps the outline to points: X across the line, to the right of
	// someone who looks out of the line's end, Y back along the line from
	// its end.
	Fit typeset.Matrix
	// Width is the outline's size across the line.
	Width float64
	// Length is how far back along the line lies the point the outline
	// points away from.
	Length float64
	// Cut is how far back along the line the stroke stops.
	Cut float64
}

// at returns the matrix that puts e at the point tip of a line, pointing away
// from the point back; false when the two are one point.
func (e *LineEnd) at(tip, back typeset.Point) (typeset.Matrix, bool) {
	d, ok := unit(back.X-tip.X, back.Y-tip.Y)
	return e.Fit.Then(typeset.Matrix{A: d.Y, B: -d.X, C: d.X, D: d.Y, E: tip.X, F: tip.Y}), ok
}

// Place returns the outline of e at the point tip of a line, pointing away
// from the point back, filled with c; nil when the two are one point or the
// budget of ctx refuses the outline, which it is charged for as long as what is
// drawn lasts ([limits.TakeDrawn]).
func (e *LineEnd) Place(ctx context.Context, tip, back typeset.Point, c typeset.Color) *typeset.Path {
	m, ok := e.at(tip, back)
	if !ok || !limits.TakeDrawn(ctx, int64(len(e.Ops)), typeset.PathOpsCost(1), "the ends of lines") {
		return nil
	}
	return &typeset.Path{Ops: typeset.MapOps(e.Ops, m), Fill: &typeset.Fill{Color: c, Rule: typeset.EvenOdd}}
}

// extremeTurns is how many times an outline is turned within a quarter turn to
// find its [Extremes]: an outline reaches past the box of its extremes by a
// fortieth of its size at most, and not at all in the directions themselves.
const extremeTurns = 16

// Extremes returns the points of the outline ops that lie farthest in each of
// 4 * [extremeTurns] directions, a curve's own among them, for the box of ops
// under any [typeset.Matrix] at a cost that does not follow its length. It
// returns fewer once ctx ends.
func Extremes(ctx context.Context, ops []typeset.PathOp) []typeset.Point {
	if len(ops) == 0 {
		return nil
	}
	var out []typeset.Point
	for i := range 2 * extremeTurns {
		if ctx.Err() != nil {
			break
		}
		s, c := detmath.SincosDegrees(float64(i) * 90 / extremeTurns)
		along := func(p typeset.Point) float64 { return float64(p.X*c) + float64(p.Y*s) }
		low, high := math.Inf(1), math.Inf(-1)
		var first, last, cur typeset.Point
		meet := func(p typeset.Point) {
			v := along(p)
			if v < low {
				low, first = v, p
			}
			if v > high {
				high, last = v, p
			}
		}
		for _, op := range ops {
			switch op.Kind {
			case typeset.MoveTo, typeset.LineTo:
				cur = op.P[0]
				meet(cur)
			case typeset.CurveTo:
				at, n := typeset.CubicExtremes(along(cur), along(op.P[0]), along(op.P[1]), along(op.P[2]))
				for _, u := range at[:n] {
					meet(typeset.CubicAt(cur, op.P[0], op.P[1], op.P[2], u))
				}
				cur = op.P[2]
				meet(cur)
			case typeset.ClosePath:
			}
		}
		out = append(out, first, last)
	}
	return out
}

// eachEnd calls put for start and end, either nil for none, at the two ends of
// every open subpath of ops, with the points [LineEnd.Place] takes; put reports
// whether it put the end there. It returns what is left of ops to stroke, as
// [PlaceEnds] says, and stops early once ctx ends.
func eachEnd(ctx context.Context, ops []typeset.PathOp, start, end *LineEnd, put func(e *LineEnd, tip, back typeset.Point) bool) []typeset.PathOp {
	line := make([]typeset.PathOp, 0, len(ops))
	for len(ops) > 0 && ctx.Err() == nil {
		n := 1
		for n < len(ops) && ops[n].Kind != typeset.MoveTo {
			n++
		}
		sub := ops[:n]
		ops = ops[n:]
		t, ok := newTrail(sub)
		if !ok {
			line = append(line, sub...)
			continue
		}
		from, to := 0.0, t.length()
		if start != nil && put(start, t.point(0), t.point(start.Length)) {
			from = start.Cut
		}
		if end != nil && put(end, t.point(t.length()), t.point(t.length()-end.Length)) {
			to -= end.Cut
		}
		line = t.appendPart(line, from, to)
	}
	return line
}

// PlaceEnds puts start and end, either nil for none, on the ends of every
// open subpath of ops, filled with c. It returns what is left of ops to
// stroke, each subpath cut back along its length to where its ends say, and
// nothing of one its ends cover whole, then the ends. A subpath that closes
// or has no length keeps its outline and gets no ends. An end the budget of ctx
// cannot hold refuses it ([LineEnd.Place]).
func PlaceEnds(ctx context.Context, ops []typeset.PathOp, start, end *LineEnd, c typeset.Color) ([]typeset.PathOp, []typeset.Fragment) {
	var ends []typeset.Fragment
	line := eachEnd(ctx, ops, start, end, func(e *LineEnd, tip, back typeset.Point) bool {
		p := e.Place(ctx, tip, back, c)
		if p != nil {
			ends = append(ends, p)
		}
		return p != nil
	})
	return line, ends
}

// EndsBounds returns what [PlaceEnds] leaves of ops to stroke, and the box on
// the page, through m, of the ends it puts on them; false for none. It reads
// [LineEnd.Extremes], not the outlines.
func EndsBounds(ctx context.Context, ops []typeset.PathOp, start, end *LineEnd, m typeset.Matrix) ([]typeset.PathOp, typeset.Rect, bool) {
	if start == nil && end == nil {
		return ops, typeset.Rect{}, false
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	line := eachEnd(ctx, ops, start, end, func(e *LineEnd, tip, back typeset.Point) bool {
		at, ok := e.at(tip, back)
		if !ok {
			return false
		}
		at = at.Then(m)
		for _, p := range e.Extremes {
			x, y := at.ApplyXY(p.X, p.Y)
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
		return true
	})
	return line, typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, x0 <= x1
}

// trail is an open subpath measured along its length.
type trail struct {
	ops []typeset.PathOp
	// cum[i] is the length from the start to the end of ops[i].
	cum []float64
}

// newTrail measures the subpath ops, which starts with its MoveTo; false for
// one that closes, or whose length is not positive and finite.
func newTrail(ops []typeset.PathOp) (trail, bool) {
	if ops[0].Kind != typeset.MoveTo {
		return trail{}, false
	}
	t := trail{ops: ops, cum: make([]float64, len(ops))}
	for i, op := range ops[1:] {
		if op.Kind == typeset.ClosePath {
			return trail{}, false
		}
		n := 0.0
		p := pathEnd(ops[i])
		for k := 1; k <= chords(op); k++ {
			q := pointOn(pathEnd(ops[i]), op, float64(k)/float64(chords(op)))
			n += detmath.Hypot(q.X-p.X, q.Y-p.Y)
			p = q
		}
		t.cum[i+1] = t.cum[i] + n
	}
	return t, numeric.PositiveFinite(t.length())
}

// chords is how many chords stand for the segment op where its length is
// measured.
func chords(op typeset.PathOp) int {
	if op.Kind == typeset.CurveTo {
		return curveSteps
	}
	return 1
}

// pointOn returns the point at the parameter u of the segment op from p.
func pointOn(p typeset.Point, op typeset.PathOp, u float64) typeset.Point {
	if op.Kind == typeset.CurveTo {
		return typeset.CubicAt(p, op.P[0], op.P[1], op.P[2], u)
	}
	return typeset.Lerp(p, op.P[0], u)
}

// length returns the length of t.
func (t trail) length() float64 { return t.cum[len(t.cum)-1] }

// at returns the index of the operator that draws the point s along t, and
// the point's parameter on it; s is clamped to the length of t.
func (t trail) at(s float64) (int, float64) {
	s = min(max(s, 0), t.length())
	i := max(sort.SearchFloat64s(t.cum, s), 1)
	s -= t.cum[i-1]
	op, start := t.ops[i], pathEnd(t.ops[i-1])
	n := chords(op)
	p := start
	for k := 1; k <= n; k++ {
		q := pointOn(start, op, float64(k)/float64(n))
		if d := detmath.Hypot(q.X-p.X, q.Y-p.Y); s < d {
			return i, (float64(k-1) + s/d) / float64(n)
		} else {
			s -= d
		}
		p = q
	}
	return i, 1
}

// point returns the point s along t, s clamped to its length.
func (t trail) point(s float64) typeset.Point {
	i, u := t.at(s)
	return pointOn(pathEnd(t.ops[i-1]), t.ops[i], u)
}

// appendPart appends to out the part of t from the length from to the length
// to, nothing when to is not past from.
func (t trail) appendPart(out []typeset.PathOp, from, to float64) []typeset.PathOp {
	if !(from < to) {
		return out
	}
	i0, u0 := t.at(from)
	i1, u1 := t.at(to)
	out = append(out, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{t.point(from)}})
	for i := i0; i <= i1; i++ {
		a, b := 0.0, 1.0
		if i == i0 {
			a = u0
		}
		if i == i1 {
			b = u1
		}
		op := t.ops[i]
		if b <= a {
			continue
		}
		if a > 0 || b < 1 {
			start := pathEnd(t.ops[i-1])
			if op.Kind == typeset.CurveTo {
				_, op.P[0], op.P[1], op.P[2] = typeset.CubicPiece(start, op.P[0], op.P[1], op.P[2], a, b)
			} else {
				op.P[0] = typeset.Lerp(start, op.P[0], b)
			}
		}
		out = append(out, op)
	}
	return out
}
