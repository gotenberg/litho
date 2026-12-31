package shape

import (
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

// Place returns the outline of e at the point tip of a line, pointing away
// from the point back, filled with c; nil when the two are one point or mem
// refuses the outline.
func (e *LineEnd) Place(mem *limits.Budget, tip, back typeset.Point, c typeset.Color) *typeset.Path {
	d, ok := unit(back.X-tip.X, back.Y-tip.Y)
	if !ok || !mem.Take(int64(len(e.Ops)), typeset.PathOpsCost(1), "the ends of lines") {
		return nil
	}
	m := e.Fit.Then(typeset.Matrix{A: d.Y, B: -d.X, C: d.X, D: d.Y, E: tip.X, F: tip.Y})
	return &typeset.Path{Ops: typeset.MapOps(e.Ops, m), Fill: &typeset.Fill{Color: c, Rule: typeset.EvenOdd}}
}

// PlaceEnds puts start and end, either nil for none, on the ends of every
// open subpath of ops, filled with c. It returns what is left of ops to
// stroke, each subpath cut back along its length to where its ends say, and
// nothing of one its ends cover whole, then the ends. A subpath that closes
// or has no length keeps its outline and gets no ends. An end mem cannot
// hold refuses it.
//
// PlaceEnds takes no context: it reads ops in passes linear in their length,
// and mem charges the ends it makes.
func PlaceEnds(mem *limits.Budget, ops []typeset.PathOp, start, end *LineEnd, c typeset.Color) ([]typeset.PathOp, []typeset.Fragment) {
	line := make([]typeset.PathOp, 0, len(ops))
	var ends []typeset.Fragment
	for len(ops) > 0 {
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
		if start != nil {
			if p := start.Place(mem, t.point(0), t.point(start.Length), c); p != nil {
				ends = append(ends, p)
				from = start.Cut
			}
		}
		if end != nil {
			if p := end.Place(mem, t.point(t.length()), t.point(t.length()-end.Length), c); p != nil {
				ends = append(ends, p)
				to -= end.Cut
			}
		}
		line = t.appendPart(line, from, to)
	}
	return line, ends
}

// EndsBounds returns the box on the page, through m, of the ends [PlaceEnds]
// puts on the lines ops; false for none. mem charges them while it reads them.
func EndsBounds(mem *limits.Budget, ops []typeset.PathOp, start, end *LineEnd, m typeset.Matrix) (typeset.Rect, bool) {
	if start == nil && end == nil {
		return typeset.Rect{}, false
	}
	_, ends := PlaceEnds(mem, ops, start, end, typeset.Color{})
	var box typeset.Rect
	found, held := false, 0
	for _, e := range ends {
		o := e.(*typeset.Path).Ops
		held += len(o)
		r, ok := typeset.OpsBounds(typeset.MapOps(o, m))
		switch {
		case !ok:
		case found:
			box = box.Union(r)
		default:
			box, found = r, true
		}
	}
	mem.Release(typeset.PathOpsCost(held))
	return box, found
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
