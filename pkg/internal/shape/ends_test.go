package shape

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// tick is a line end 10 long that stops the line 9 back.
func tick() *LineEnd {
	return &LineEnd{Ops: typeset.LineOps(0, 0, 0, 10), Fit: typeset.Identity, Width: 1, Length: 10, Cut: 9}
}

// TestPlaceEnds checks the ends of open subpaths, of one its ends cover and of
// one that closes.
func TestPlaceEnds(t *testing.T) {
	op := func(k typeset.OpKind, xy ...float64) typeset.PathOp {
		o := typeset.PathOp{Kind: k}
		for i := 0; i < len(xy); i += 2 {
			o.P[i/2] = typeset.Point{X: xy[i], Y: xy[i+1]}
		}
		return o
	}
	ops := []typeset.PathOp{
		op(typeset.MoveTo, 0, 0), op(typeset.LineTo, 50, 0), op(typeset.LineTo, 50, 4),
		op(typeset.MoveTo, 0, 20), op(typeset.LineTo, 12, 20),
		op(typeset.MoveTo, 0, 40), op(typeset.LineTo, 50, 40), op(typeset.LineTo, 50, 60), op(typeset.ClosePath),
		op(typeset.MoveTo, 5, 5), op(typeset.LineTo, 5, 5),
	}
	line, ends := PlaceEnds(t.Context(), ops, tick(), tick(), typeset.Color{A: 1})
	want := append([]typeset.PathOp{op(typeset.MoveTo, 9, 0), op(typeset.LineTo, 45, 0)}, ops[5:]...)
	if len(line) != len(want) {
		t.Fatalf("line %+v, want %+v", line, want)
	}
	for i := range line {
		if line[i].Kind != want[i].Kind || math.Abs(line[i].P[0].X-want[i].P[0].X) > 1e-9 || math.Abs(line[i].P[0].Y-want[i].P[0].Y) > 1e-9 {
			t.Errorf("operator %d is %+v, want %+v", i, line[i], want[i])
		}
	}
	if len(ends) != 4 {
		t.Fatalf("%d ends, want 4", len(ends))
	}
	// The end of the first subpath points away from the line's point 10 back
	// along it, (44, 0), not along its last segment.
	d := math.Hypot(6, 4)
	if q := ends[1].(*typeset.Path).Ops[1].P[0]; math.Abs(q.X-(50-60/d)) > 1e-9 || math.Abs(q.Y-(4-40/d)) > 1e-9 {
		t.Errorf("the end reaches back to %v", q)
	}
}

// TestEndsBounds checks the box of the ends of a line under a turn and what
// they leave of it, and that no copy of their outlines is made for it.
func TestEndsBounds(t *testing.T) {
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	wedge := tick()
	wedge.Ops = typeset.RectOps(typeset.Rect{X: -2, Width: 4, Height: 10})
	wedge.Extremes = Extremes(ctx, wedge.Ops)
	line := typeset.LineOps(0, 0, 50, 0)
	turn := typeset.Matrix{B: 1, C: -1}
	for name, tc := range map[string]struct {
		start, end *LineEnd
		want       typeset.Rect
		from, to   float64
	}{
		"start": {wedge, nil, typeset.Rect{X: -2, Width: 4, Height: 10}, 9, 50},
		"end":   {nil, wedge, typeset.Rect{X: -2, Y: 40, Width: 4, Height: 10}, 0, 41},
		"both":  {wedge, wedge, typeset.Rect{X: -2, Width: 4, Height: 50}, 9, 41},
	} {
		left, got, ok := EndsBounds(ctx, line, tc.start, tc.end, turn)
		if !ok || got != tc.want {
			t.Errorf("%s: %+v, %t, want %+v", name, got, ok, tc.want)
		}
		if len(left) != 2 || left[0].P[0].X != tc.from || left[1].P[0].X != tc.to {
			t.Errorf("%s: the line left is %+v, want it from %g to %g", name, left, tc.from, tc.to)
		}
	}
	if left, got, ok := EndsBounds(ctx, line, nil, nil, turn); ok || len(left) != 2 {
		t.Errorf("a line of no ends has the box %+v and leaves %+v", got, left)
	}
	if mem.Peak() != 0 {
		t.Errorf("%d bytes were charged for the box", mem.Peak())
	}
}

// TestExtremes checks the box taken from the extremes of outlines of lines and
// curves against their own, turned by any angle.
func TestExtremes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	at := func() typeset.Point { return typeset.Point{X: 100 * r.Float64(), Y: 100 * r.Float64()} }
	for range 50 {
		ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{at()}}}
		for range 1 + r.IntN(30) {
			ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{at()}}, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{at(), at(), at()}})
		}
		ext := Extremes(t.Context(), ops)
		if len(ext) != 4*extremeTurns {
			t.Fatalf("%d extremes, want %d", len(ext), 4*extremeTurns)
		}
		var points []typeset.PathOp
		for _, p := range ext {
			points = append(points, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{p}})
		}
		for deg := range 360 {
			s, c := detmath.SincosDegrees(float64(deg))
			m := typeset.Matrix{A: c, B: s, C: -s, D: c}
			want, _ := typeset.OpsBounds(typeset.MapOps(ops, m))
			got, _ := typeset.OpsBounds(typeset.MapOps(points, m))
			slack := max(want.Width, want.Height) / 40
			if deg%90 == 0 {
				slack = 1e-9
			}
			if got.X < want.X-1e-9 || got.Y < want.Y-1e-9 || got.X+got.Width > want.X+want.Width+1e-9 || got.Y+got.Height > want.Y+want.Height+1e-9 ||
				got.X > want.X+slack || got.Y > want.Y+slack || got.X+got.Width < want.X+want.Width-slack || got.Y+got.Height < want.Y+want.Height-slack {
				t.Fatalf("turned by %d degrees the box is %+v, want %+v", deg, got, want)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ext := Extremes(ctx, typeset.LineOps(0, 0, 1, 1)); len(ext) != 0 {
		t.Errorf("%d extremes under an ended context", len(ext))
	}
}

// TestPlaceEnds_Curve checks that a curve is cut along its length and keeps
// its shape.
func TestPlaceEnds_Curve(t *testing.T) {
	arc := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 100}}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: 100, Y: 100 * typeset.Kappa}, {X: 100 * typeset.Kappa, Y: 100}, {Y: 100}}},
	}
	e := tick()
	e.Cut = 100 * math.Pi / 6
	line, _ := PlaceEnds(t.Context(), arc, e, e, typeset.Color{A: 1})
	if len(line) != 2 {
		t.Fatalf("line %+v, want one curve", line)
	}
	for i, want := range []float64{math.Pi / 6, math.Pi / 3} {
		q := pathEnd(line[i])
		if a := math.Atan2(q.Y, q.X); math.Abs(a-want) > 1e-3 || math.Abs(math.Hypot(q.X, q.Y)-100) > 0.1 {
			t.Errorf("end %d at %v, want the angle %.4f, got %.4f", i, q, want, a)
		}
	}
	if m := typeset.CubicAt(line[0].P[0], line[1].P[0], line[1].P[1], line[1].P[2], 0.5); math.Abs(math.Hypot(m.X, m.Y)-100) > 0.1 {
		t.Errorf("the middle of the curve left is at %v, off the arc", m)
	}
}

// TestPlaceEnds_Charged checks that a path of many subpaths does not repeat a
// long outline past the memory budget, that what is drawn gives the charge
// back, and that no end is made once the context ends.
func TestPlaceEnds_Charged(t *testing.T) {
	const lines = 1000
	e := tick()
	e.Ops = make([]typeset.PathOp, 100)
	var ops []typeset.PathOp
	for i := range lines {
		ops = append(ops, typeset.LineOps(0, float64(i), 100, float64(i))...)
	}
	all := typeset.PathOpsCost(2 * lines * len(e.Ops))
	ctx, mem, stop := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: all})
	defer stop()
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, ends := PlaceEnds(ended, ops, e, e, typeset.Color{A: 1}); len(ends) != 0 {
		t.Errorf("%d ends under an ended context", len(ends))
	}
	var drawn limits.Drawn
	for range 2 {
		if _, ends := PlaceEnds(limits.WithDrawn(ctx, &drawn), ops, e, e, typeset.Color{A: 1}); len(ends) != 2*lines || mem.Err() != nil {
			t.Fatalf("%d ends, %v", len(ends), mem.Err())
		}
		drawn.Release(mem)
	}
	if PlaceEnds(ctx, append(ops, typeset.LineOps(0, 0, 1, 0)...), e, e, typeset.Color{A: 1}); mem.Err() == nil {
		t.Error("the ends were not refused")
	}
}

// TestStroke_Charged checks that a line is copied for an arrowhead alone, which
// shortens it, and that the budget holds the copy.
func TestStroke_Charged(t *testing.T) {
	ops := slices.Repeat(typeset.LineOps(0, 0, 100, 0), 100)
	ctx, mem, stop := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: typeset.PathOpsCost(len(ops)) - 1})
	defer stop()
	if Stroke(ctx, ops, Line{Width: 1}); mem.Peak() != 0 {
		t.Errorf("a plain line is charged %d bytes", mem.Peak())
	}
	if Stroke(ctx, ops, Line{Width: 1, Tail: Arrowhead{Kind: ArrowOval}}); mem.Err() == nil || ops[len(ops)-1].P[0].X != 100 {
		t.Errorf("the copy of a line was not refused, or the line itself was shortened: %v", mem.Err())
	}
}

// TestStroke_TransparentEnds checks that a transparent line and its ends,
// which overlap, show through as one.
func TestStroke_TransparentEnds(t *testing.T) {
	out := Stroke(t.Context(), typeset.LineOps(0, 0, 100, 0), Line{Width: 1, Color: typeset.Color{A: 0.5}, Tail: Arrowhead{Outline: tick()}})
	g, ok := out[0].(*typeset.Group)
	if len(out) != 1 || !ok || g.Opacity != 0.5 || g.Transparency == nil || len(g.Content) != 2 {
		t.Fatalf("a transparent line draws %+v, want a group", out)
	}
	if p := g.Content[0].(*typeset.Path); p.Stroke.Color.A != 1 {
		t.Errorf("the line in the group has the opacity %g", p.Stroke.Color.A)
	}
}

// TestStroke_Hairline checks the width a hairline strokes at.
func TestStroke_Hairline(t *testing.T) {
	for _, tc := range []struct {
		tail Arrowhead
		want float64
	}{{Arrowhead{}, 0}, {Arrowhead{Kind: ArrowOval}, 0.1}, {Arrowhead{Outline: tick()}, 0.1}} {
		out := Stroke(t.Context(), typeset.LineOps(0, 0, 100, 0), Line{Width: 0.5, Hairline: true, Color: typeset.Color{A: 1}, Tail: tc.tail})
		if w := out[0].(*typeset.Path).Stroke.Width; w != tc.want {
			t.Errorf("a hairline of the end %+v strokes at %g, want %g", tc.tail, w, tc.want)
		}
	}
}
