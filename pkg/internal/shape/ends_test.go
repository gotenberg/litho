package shape

import (
	"context"
	"math"
	"testing"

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
	line, ends := PlaceEnds(nil, ops, tick(), tick(), typeset.Color{A: 1})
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

// TestEndsBounds checks the box of the ends of a line under a turn, and that
// their memory is given back.
func TestEndsBounds(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	wedge := tick()
	wedge.Ops = typeset.RectOps(typeset.Rect{X: -2, Width: 4, Height: 10})
	line := typeset.LineOps(0, 0, 50, 0)
	turn := typeset.Matrix{B: 1, C: -1}
	for name, tc := range map[string]struct {
		start, end *LineEnd
		want       typeset.Rect
	}{
		"start": {wedge, nil, typeset.Rect{X: -2, Width: 4, Height: 10}},
		"end":   {nil, wedge, typeset.Rect{X: -2, Y: 40, Width: 4, Height: 10}},
		"both":  {wedge, wedge, typeset.Rect{X: -2, Width: 4, Height: 50}},
	} {
		if got, ok := EndsBounds(mem, line, tc.start, tc.end, turn); !ok || got != tc.want {
			t.Errorf("%s: %+v, %t, want %+v", name, got, ok, tc.want)
		}
	}
	if got, ok := EndsBounds(mem, line, nil, nil, turn); ok {
		t.Errorf("a line of no ends has the box %+v", got)
	}
	if held := mem.Held(); held != 0 || ctx.Err() != nil {
		t.Errorf("%d bytes held after the box was read, %v", held, ctx.Err())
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
	line, _ := PlaceEnds(nil, arc, e, e, typeset.Color{A: 1})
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
// long outline past the memory budget.
func TestPlaceEnds_Charged(t *testing.T) {
	ctx, _, stop := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer stop()
	mem := limits.BudgetFrom(ctx)
	e := tick()
	e.Ops = make([]typeset.PathOp, 1000)
	var ops []typeset.PathOp
	for i := range 1000 {
		ops = append(ops, typeset.LineOps(0, float64(i), 100, float64(i))...)
	}
	if PlaceEnds(mem, ops, e, e, typeset.Color{A: 1}); mem.Err() == nil {
		t.Error("the ends were not refused")
	}
}

// TestStroke_TransparentEnds checks that a transparent line and its ends,
// which overlap, show through as one.
func TestStroke_TransparentEnds(t *testing.T) {
	out := Stroke(nil, typeset.LineOps(0, 0, 100, 0), Line{Width: 1, Color: typeset.Color{A: 0.5}, Tail: Arrowhead{Outline: tick()}})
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
		out := Stroke(nil, typeset.LineOps(0, 0, 100, 0), Line{Width: 0.5, Hairline: true, Color: typeset.Color{A: 1}, Tail: tc.tail})
		if w := out[0].(*typeset.Path).Stroke.Width; w != tc.want {
			t.Errorf("a hairline of the end %+v strokes at %g, want %g", tc.tail, w, tc.want)
		}
	}
}
