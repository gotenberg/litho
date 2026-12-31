package svg

import (
	"cmp"
	"iter"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// uniter merges outlines into one path whose inside, by the nonzero rule, is
// their union. Two outlines that turn opposite ways would leave a hole where
// they overlap, their winding numbers adding to zero there: all the outlines
// are given the turn of the first, whose bytes stay.
type uniter struct {
	ops  []typeset.PathOp
	turn int
}

// add merges the outline ops, whose turn is turn ([renderer.turnOf]). One of
// both turns, 0, is merged as it is.
func (u *uniter) add(ops []typeset.PathOp, turn int) {
	if u.turn == 0 {
		u.turn = turn
	}
	if turn != 0 && turn == -u.turn {
		ops = reversed(ops)
	}
	u.ops = append(u.ops, ops...)
}

const (
	// scanLines is how many lines across an outline [renderer.turnOf] reads.
	scanLines = 8
	// turnTolerance is the part of an outline's inside that turns the other
	// way and does not count: a loop where a stroke of a glyph crosses itself.
	turnTolerance = 1.0 / 64
	// crossingCost is one crossing of a scan line, with the room a growing
	// slice leaves.
	crossingCost = 40
	// boxesPerVisit is how many boxes compared take as long as an element
	// visited ([opsPerVisit]).
	boxesPerVisit = 256
)

// crossing is where an outline crosses a scan line, and its winding there.
type crossing struct {
	x    float64
	turn int
}

// turnOf returns the sign of the winding numbers of the points inside the
// outline ops by the nonzero rule, 1 or -1, and 0 for an outline that has
// both, as two squares drawn in opposite directions have. It reads them along
// [scanLines] lines.
func (r *renderer) turnOf(ops []typeset.PathOp) int {
	b := opsBBox(ops)
	if !b.hasArea() || !r.read(ops) {
		return 1
	}
	var lines [scanLines][]crossing
	n := 0
	edge := func(p, q typeset.Point) {
		turn := 1
		if p.Y > q.Y {
			p, q, turn = q, p, -1
		}
		for i := range lines {
			y := b.y0 + float64((b.y1-b.y0)*(float64(i)+0.5)/scanLines)
			if !(p.Y <= y && y < q.Y) {
				continue
			}
			if n++; n%chargeStep == 0 && !r.pass(chargeStep, crossingCost) {
				return
			}
			lines[i] = append(lines[i], crossing{x: p.X + float64((q.X-p.X)*((y-p.Y)/(q.Y-p.Y))), turn: turn})
		}
	}
	for sub := range subpaths(ops) {
		start, end := endOf(sub, 0), endOf(sub, len(sub)-1)
		straighten(sub, func(p, q typeset.Point, _ float64) {
			if !r.full {
				edge(p, q)
			}
		})
		// A fill closes the subpaths left open (ISO 32000-1, 8.5.3.1).
		edge(end, start)
	}
	var positive, negative float64
	for _, line := range lines {
		slices.SortFunc(line, func(a, b crossing) int { return cmp.Compare(a.x, b.x) })
		winding := 0
		for i := range len(line) - 1 {
			winding += line[i].turn
			switch width := line[i+1].x - line[i].x; {
			case winding > 0:
				positive += width
			case winding < 0:
				negative += width
			}
		}
	}
	switch small := (positive + negative) * turnTolerance; {
	case negative <= small:
		return 1
	case positive <= small:
		return -1
	}
	return 0
}

// unite returns the union of the outlines of the members that merge, as one
// path to be filled with the nonzero rule. One that turns both ways and meets
// another is left out, and merges no more: no path of theirs is their union.
func (r *renderer) unite(members []clipMember) []typeset.PathOp {
	var merging []*clipMember
	for i := range members {
		if members[i].merges {
			merging = append(merging, &members[i])
		}
	}
	if len(merging) == 1 {
		return merging[0].ops
	}
	turns := make([]int, len(merging))
	boxes := make([]bbox, len(merging))
	for i, mb := range merging {
		turns[i] = r.turnOf(mb.ops)
		boxes[i].addRect(mb.m, mb.box.x0, mb.box.y0, mb.box.x1-mb.box.x0, mb.box.y1-mb.box.y0)
	}
	var u uniter
	for i, mb := range merging {
		if turns[i] == 0 && r.meetsAnother(boxes, i) {
			mb.merges = false
			continue
		}
		u.add(mb.ops, turns[i])
	}
	return u.ops
}

// meetsAnother reports whether boxes[i] meets another one of boxes.
func (r *renderer) meetsAnother(boxes []bbox, i int) bool {
	b := boxes[i]
	for j, o := range boxes {
		if j%boxesPerVisit == boxesPerVisit-1 && r.stop() {
			return false
		}
		if j != i && max(b.x0, o.x0) < min(b.x1, o.x1) && max(b.y0, o.y0) < min(b.y1, o.y1) {
			return true
		}
	}
	return false
}

// subpaths yields the subpaths of ops, each from its MoveTo to the next.
func subpaths(ops []typeset.PathOp) iter.Seq[[]typeset.PathOp] {
	return func(yield func([]typeset.PathOp) bool) {
		for start := 0; start < len(ops); {
			end := start + 1
			for end < len(ops) && ops[end].Kind != typeset.MoveTo {
				end++
			}
			if !yield(ops[start:end]) {
				return
			}
			start = end
		}
	}
}

// endOf returns the point the operator i of the subpath sub ends at.
func endOf(sub []typeset.PathOp, i int) typeset.Point {
	switch op := &sub[i]; op.Kind {
	case typeset.CurveTo:
		return op.P[2]
	case typeset.ClosePath:
		return sub[0].P[0]
	case typeset.MoveTo, typeset.LineTo:
	}
	return sub[i].P[0]
}

// reversed returns the outline ops drawn in the opposite direction, its
// subpaths closed: it has the same inside.
func reversed(ops []typeset.PathOp) []typeset.PathOp {
	out := make([]typeset.PathOp, 0, len(ops)+1)
	for sub := range subpaths(ops) {
		out = append(out, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{endOf(sub, len(sub)-1)}})
		for i := len(sub) - 1; i > 0; i-- {
			to := endOf(sub, i-1)
			if op := &sub[i]; op.Kind == typeset.CurveTo {
				out = append(out, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{op.P[1], op.P[0], to}})
			} else {
				out = append(out, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{to}})
			}
		}
		out = append(out, typeset.PathOp{Kind: typeset.ClosePath})
	}
	return out
}
