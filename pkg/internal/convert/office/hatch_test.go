package office

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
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
		sets := (Hatch{Style: tc.style, Distance: 7, Angle: tc.angle}).over(r)
		ls := lines(sets.ops(t.Context(), 7))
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
	for _, distance := range []float64{5, 0} {
		if got := (Hatch{Style: HatchSingle, Distance: distance, Color: typeset.Color{R: 1}}).Draw(t.Context(), typeset.RectOps(r), r, typeset.Identity); got != nil {
			t.Errorf("%g points apart: %v, want nothing", distance, got)
		}
	}
}

// TestHatch_DenseLines draws the lines of a hatch at the least distance where
// it states less or none, and refuses those the memory budget cannot hold.
func TestHatch_DenseLines(t *testing.T) {
	r := typeset.Rect{Width: 60, Height: 80}
	// The diagonal is 100 points, three sets of 333 lines.
	for _, distance := range []float64{0.11, HatchLineWidth, 1e-300, 0, -7} {
		got := (Hatch{Style: HatchTriple, Distance: distance, Color: typeset.Black}).Draw(t.Context(), typeset.RectOps(r), r, typeset.Identity)
		if len(got) != 1 {
			t.Fatalf("%g points apart: %d fragments, want the clipped lines", distance, len(got))
		}
		if n := len(got[0].(*typeset.Group).Content[0].(*typeset.Path).Ops) / 2; n < 3*332 || n > 3*334 {
			t.Errorf("%g points apart: %d lines, want three sets of 100 points over 0.3", distance, n)
		}
	}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 10})
	defer done()
	if got := (Hatch{Style: HatchSingle, Distance: 0.11, Color: typeset.Black}).Draw(ctx, typeset.RectOps(r), r, typeset.Identity); got != nil || ctx.Err() == nil || limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("past the budget: %d fragments, %v, want MaxConvertMemoryBytes named", len(got), mem.Err())
	}
}

// TestHatch_Tiled checks that a hatch of many lines draws each set as one
// pattern, whose lines pass through the top-left corner of the area on the page
// at the set's angle and distance.
func TestHatch_Tiled(t *testing.T) {
	r := typeset.Rect{X: 5, Y: -3, Width: 600, Height: 800}
	sin, cos := math.Sincos(0.3)
	for name, m := range map[string]typeset.Matrix{"upright": typeset.Identity, "turned": {A: cos, B: sin, C: -sin, D: cos}} {
		got := (Hatch{Style: HatchDouble, Distance: 1, Angle: 30, Color: typeset.Black}).Draw(t.Context(), typeset.RectOps(r), r, m)
		if len(got) != 2 {
			t.Fatalf("%s: %d fragments, want a pattern a set", name, len(got))
		}
		on := m.Bounds(r)
		for i, angle := range []float64{30, 120} {
			tile := got[i].(*typeset.Path).Fill.Tiling
			at := tile.Transform.Then(m)
			s, c := math.Sincos(angle * math.Pi / 180)
			for _, op := range tile.Content[0].(*typeset.Path).Ops {
				p := at.Apply(op.P[0])
				off := float64((p.X-on.X)*s) + float64((p.Y-on.Y)*c)
				if math.Abs(off-math.Round(off)) > 1e-6 {
					t.Fatalf("%s: a line at %g degrees lies %g from the corner, not a multiple of 1", name, angle, off)
				}
			}
			if tile.YStep != hatchCellLines || tile.Height != tile.YStep || tile.Width < 1000 {
				t.Errorf("%s: a cell of %g by %g every %g, want the diagonal by the cell's lines", name, tile.Width, tile.Height, tile.YStep)
			}
		}
	}
}

// TestHatch_Blend checks that a hatch of more lines than patterns draw paints
// its area in its color, as opaque as its lines cover it, with one warning.
func TestHatch_Blend(t *testing.T) {
	ctx, drawings := svg.WithCollector(t.Context())
	r := typeset.Rect{Width: 1e6, Height: 1e6}
	for style, want := range map[HatchStyle]float64{HatchSingle: 0.5 / 3, HatchTriple: 0.5 * 19 / 27} {
		got := (Hatch{Style: style, Color: typeset.Color{R: 1, A: 0.5}}).Draw(ctx, typeset.RectOps(r), r, typeset.Identity)
		if len(got) != 1 {
			t.Fatalf("style %d: %d fragments, want the area", style, len(got))
		}
		if p := got[0].(*typeset.Path); p.Fill == nil || p.Fill.Color.R != 1 || math.Abs(p.Fill.Color.A-want) > 1e-9 {
			t.Errorf("style %d: %+v, want red %g opaque", style, p.Fill, want)
		}
	}
	if w := drawings.Take(); len(w) != 1 || w[0].Code != warn.LimitReached || w[0].Effect != warn.Approximated {
		t.Errorf("warnings %v, want one of the limit", w)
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
		got := (Hatch{Distance: 6, Angle: 30, Color: typeset.Black}).Draw(t.Context(), typeset.RectOps(r), r, m)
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
	if got := (Hatch{Distance: 6, Color: typeset.Black}).Draw(t.Context(), typeset.RectOps(r), r, typeset.Matrix{A: 1}); got != nil {
		t.Errorf("an area flat on the page drew %d fragments", len(got))
	}
}

// TestHatch_Hole checks that the lines, the patterns and the blend of a hatch
// leave a hole of the area bare, as its other fills do ([shape.FillRule]).
func TestHatch_Hole(t *testing.T) {
	for name, tc := range map[string]struct{ side, distance float64 }{"lines": {60, 6}, "patterns": {3000, 1}, "blend": {1e6, 1}} {
		r := typeset.Rect{Width: tc.side, Height: tc.side}
		for _, f := range (Hatch{Style: HatchDouble, Distance: tc.distance, Color: typeset.Black}).Draw(t.Context(), typeset.RectOps(r), r, typeset.Identity) {
			var area *typeset.Path
			switch f := f.(type) {
			case *typeset.Path:
				area = f
			case *typeset.Group:
				area = f.Clip
			}
			if area.Fill.Rule != shape.FillRule {
				t.Errorf("%s: the area fills by rule %v, want %v", name, area.Fill.Rule, shape.FillRule)
			}
		}
	}
}
