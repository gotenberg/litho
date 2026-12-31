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
// a triple hatch's third 45 degrees clockwise of the first.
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
		{HatchTriple, 30, []float64{30, 120, 165}},
	}
	for _, tc := range cases {
		ls := lines(hatchLines(nil, tc.style, 7, tc.angle, r))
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
		if got := Hatch(nil, HatchSingle, distance, 0, typeset.Color{R: 1}, typeset.RectOps(r), r); got != nil {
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
	got := Hatch(nil, HatchTriple, 0.11, 0, typeset.Black, area, r)
	if len(got) != 1 {
		t.Fatalf("%d fragments, want the clipped lines", len(got))
	}
	// The diagonal is 5000 points.
	if n := len(got[0].(*typeset.Group).Content[0].(*typeset.Path).Ops) / 2; n < 3*45000 || n > 3*45500 {
		t.Errorf("%d lines, want three sets of 5000 points over 0.11", n)
	}
	for _, distance := range []float64{HatchLineWidth, 1e-300} {
		got := Hatch(nil, HatchDouble, distance, 0, typeset.Black, area, r)
		if len(got) != 1 {
			t.Fatalf("%g points apart: %d fragments, want the area", distance, len(got))
		}
		if p, ok := got[0].(*typeset.Path); !ok || p.Fill == nil || p.Fill.Color != typeset.Black || len(p.Ops) != len(area) {
			t.Errorf("%g points apart: %+v, want the area painted", distance, got[0])
		}
	}
	if got := Hatch(nil, HatchSingle, 0, 0, typeset.Black, area, r); got != nil {
		t.Errorf("a hatch without spacing drew %d fragments", len(got))
	}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	if got := Hatch(mem, HatchSingle, 0.11, 0, typeset.Black, area, r); got != nil || ctx.Err() == nil || limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("past the budget: %d fragments, %v, want MaxConvertMemoryBytes named", len(got), mem.Err())
	}
}
