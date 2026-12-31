package office

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestHatchLines draws the sets of a hatch through the area's top-left
// corner, distance apart, a double hatch's second set at a right angle and
// a triple hatch's third 45 degrees from the first, to its side.
func TestHatchLines(t *testing.T) {
	r := typeset.Rect{X: 10, Y: 20, Width: 100, Height: 50}
	// lines returns the direction of each line, in degrees counter-
	// clockwise with y down, and its offset from the top-left corner along
	// its normal.
	type line struct{ angle, offset float64 }
	lines := func(ops []typeset.PathOp) []line {
		var out []line
		for i := 0; i+1 < len(ops); i += 2 {
			p, q := ops[i].P[0], ops[i+1].P[0]
			a := math.Mod(math.Atan2(-(q.Y-p.Y), q.X-p.X)*180/math.Pi+360, 180)
			l := math.Hypot(q.X-p.X, q.Y-p.Y)
			nx, ny := -(q.Y-p.Y)/l, (q.X-p.X)/l
			out = append(out, line{math.Round(a*1000) / 1000, (p.X-r.X)*nx + (p.Y-r.Y)*ny})
		}
		return out
	}
	cases := []struct {
		style  HatchStyle
		angle  float64
		angles []float64
	}{
		{HatchSingle, 0, []float64{0}},
		{HatchDouble, 45, []float64{45, 135}},
		{HatchTriple, 30, []float64{30, 75, 120}},
		{HatchTripleBack, 30, []float64{30, 120, 165}},
	}
	for _, tc := range cases {
		ls := lines((Hatch{Style: tc.style, Distance: 7, Angle: tc.angle}).lines(nil, r))
		seen := map[float64]int{}
		for _, l := range ls {
			seen[l.angle]++
			// Every line lies a whole number of distances from the corner.
			if k := l.offset / 7; math.Abs(k-math.Round(k)) > 1e-6 {
				t.Errorf("style %d: a line at %g lies %g from the corner, not a multiple of 7", tc.style, l.angle, l.offset)
			}
		}
		if len(seen) != len(tc.angles) {
			t.Errorf("style %d at %g: sets %v, want %v", tc.style, tc.angle, seen, tc.angles)
		}
		for _, a := range tc.angles {
			if seen[a] == 0 {
				t.Errorf("style %d at %g: no line at %g (sets %v)", tc.style, tc.angle, a, seen)
			}
		}
	}
}

// TestHatch_Transparent checks that a hatch of no opacity paints nothing: the
// writer refuses a transparent paint.
func TestHatch_Transparent(t *testing.T) {
	r := typeset.Rect{Width: 30, Height: 40}
	for _, distance := range []float64{5, HatchLineWidth} {
		if got := (Hatch{Style: HatchSingle, Distance: distance, Color: typeset.Color{R: 1}}).Draw(nil, typeset.RectOps(r), r, typeset.Identity); got != nil {
			t.Errorf("%g points apart: %v, want nothing", distance, got)
		}
	}
}

// TestHatch_DenseLines draws every line of a hatch too dense for a print to
// tell them apart, paints the whole area once they touch, and refuses the
// lines the memory budget cannot hold.
func TestHatch_DenseLines(t *testing.T) {
	r := typeset.Rect{Width: 3000, Height: 4000}
	area := []typeset.PathOp{{Kind: typeset.MoveTo}, {Kind: typeset.ClosePath}}
	got := (Hatch{Style: HatchTriple, Distance: 0.11, Color: typeset.Black}).Draw(nil, area, r, typeset.Identity)
	if len(got) != 1 {
		t.Fatalf("%d fragments, want the clipped lines", len(got))
	}
	// The diagonal is 5000 points.
	if n := len(got[0].(*typeset.Group).Content[0].(*typeset.Path).Ops) / 2; n < 3*45000 || n > 3*45500 {
		t.Errorf("%d lines, want three sets of 5000 points over 0.11", n)
	}
	for _, distance := range []float64{HatchLineWidth, 1e-300} {
		got := (Hatch{Style: HatchDouble, Distance: distance, Color: typeset.Black}).Draw(nil, area, r, typeset.Identity)
		if len(got) != 1 {
			t.Fatalf("%g points apart: %d fragments, want the area", distance, len(got))
		}
		if p, ok := got[0].(*typeset.Path); !ok || p.Fill == nil || p.Fill.Color != typeset.Black || len(p.Ops) != len(area) {
			t.Errorf("%g points apart: %+v, want the area painted", distance, got[0])
		}
	}
	if got := (Hatch{Style: HatchSingle, Distance: 0, Color: typeset.Black}).Draw(nil, area, r, typeset.Identity); got != nil {
		t.Errorf("a hatch without spacing drew %d fragments", len(got))
	}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	if got := (Hatch{Style: HatchSingle, Distance: 0.11, Color: typeset.Black}).Draw(mem, area, r, typeset.Identity); got != nil || ctx.Err() == nil || limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("past the budget: %d fragments, %v, want MaxConvertMemoryBytes named", len(got), mem.Err())
	}
}

// TestHatch_OnPage checks that lines keep their angle and their distance on the
// page, and pass through the top-left corner of the box there, under a turn, a
// mirror and a skew.
func TestHatch_OnPage(t *testing.T) {
	r := typeset.Rect{X: 5, Y: -3, Width: 60, Height: 40}
	s, c := math.Sincos(25 * math.Pi / 180)
	for name, m := range map[string]typeset.Matrix{
		"moved":    {A: 1, D: 1, E: 7, F: 9},
		"turned":   {A: c, B: s, C: -s, D: c, E: 100},
		"mirrored": {A: -c, B: s, C: s, D: c},
		"skewed":   {A: 1, C: 0.5, D: 1},
	} {
		got := (Hatch{Distance: 6, Angle: 30, Color: typeset.Black}).Draw(nil, typeset.RectOps(r), r, m)
		if len(got) != 1 {
			t.Fatalf("%s: %d fragments", name, len(got))
		}
		drawn, back := got[0].(*typeset.Group).Content[0], typeset.Identity
		if in, ok := drawn.(*typeset.Group); ok {
			drawn, back = in.Content[0], in.Transform
		}
		ops := typeset.MapOps(drawn.(*typeset.Path).Ops, back.Then(m))
		box := m.Bounds(r)
		// The normal of a line at 30 degrees, with y down.
		nx, ny := 0.5, math.Sqrt(3)/2
		for i := 0; i < len(ops); i += 2 {
			p, q := ops[i].P[0], ops[i+1].P[0]
			if off := (q.X-p.X)*nx + (q.Y-p.Y)*ny; math.Abs(off) > 1e-6 {
				t.Fatalf("%s: a line from %v to %v, want 30 degrees", name, p, q)
			}
			if k := ((p.X-box.X)*nx + (p.Y-box.Y)*ny) / 6; math.Abs(k-math.Round(k)) > 1e-6 {
				t.Fatalf("%s: a line %g distances from the corner", name, k)
			}
		}
	}
	if got := (Hatch{Distance: 6, Color: typeset.Black}).Draw(nil, typeset.RectOps(r), r, typeset.Matrix{A: 1}); got != nil {
		t.Errorf("an area flat on the page drew %d fragments", len(got))
	}
}
