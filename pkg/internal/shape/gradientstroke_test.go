package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestGradientStroke_ArrowheadsAndBands checks that a gradient paints a line's
// arrowheads and each band of a compound line beside the line itself, by the
// rule each fills by.
func TestGradientStroke_ArrowheadsAndBands(t *testing.T) {
	t.Parallel()
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 0, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 100, Y: 10}}}}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	for name, tc := range map[string]struct {
		line Line
		want int
		rule typeset.FillRule
	}{
		"plain":        {Line{Width: 4}, 1, typeset.NonZero},
		"arrowheads":   {Line{Width: 4, Head: Arrowhead{Kind: ArrowTriangle}, Tail: Arrowhead{Kind: ArrowOval}}, 3, typeset.NonZero},
		"bands":        {Line{Width: 4, Compound: CompoundTriple}, 3, typeset.EvenOdd},
		"dashed bands": {Line{Width: 4, Compound: CompoundDouble, Dash: []float64{4, 4}, DashBands: true}, 2, typeset.NonZero},
	} {
		frags := GradientStroke(t.Context(), ops, tc.line, Paint{Kind: PaintGradient, Stops: stops}, typeset.Rect{Width: 100, Height: 20})
		if len(frags) != tc.want {
			t.Errorf("%s: %d fragments, want %d", name, len(frags), tc.want)
		}
		for _, f := range frags {
			if p := f.(*typeset.Path); p.Fill == nil || p.Fill.Shading == nil || p.Stroke != nil {
				t.Errorf("%s: %+v is not filled with the gradient", name, p)
			}
		}
		if len(frags) > 0 && frags[0].(*typeset.Path).Fill.Rule != tc.rule {
			t.Errorf("%s: rule %v, want %v", name, frags[0].(*typeset.Path).Fill.Rule, tc.rule)
		}
	}
}

// TestGradientStroke_LevelLine checks that a level line, whose box has no
// height, and an upright one take a gradient that runs along them, and the
// first color of one that runs across them.
func TestGradientStroke_LevelLine(t *testing.T) {
	t.Parallel()
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	level, upright := typeset.Rect{X: 10, Y: 20, Width: 100}, typeset.Rect{X: 10, Y: 20, Height: 100}
	for name, tc := range map[string]struct {
		box    typeset.Rect
		angle  float64
		scaled bool
		shaded bool
	}{
		"level, along":           {level, 0, false, true},
		"level, aslant":          {level, 45, false, true},
		"level, across":          {level, 90, false, false},
		"level, along, scaled":   {level, 0, true, true},
		"level, across, scaled":  {level, 90, true, false},
		"upright, along":         {upright, 90, false, true},
		"upright, across":        {upright, 0, false, false},
		"upright, along, scaled": {upright, 90, true, true},
	} {
		ops := []typeset.PathOp{
			{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: tc.box.X, Y: tc.box.Y}}},
			{Kind: typeset.LineTo, P: [3]typeset.Point{{X: tc.box.X + tc.box.Width, Y: tc.box.Y + tc.box.Height}}},
		}
		frags := GradientStroke(t.Context(), ops, Line{Width: 4}, Paint{Kind: PaintGradient, Stops: stops, Angle: tc.angle, Scaled: tc.scaled}, tc.box)
		if len(frags) != 1 {
			t.Fatalf("%s: %d fragments", name, len(frags))
		}
		f := frags[0].(*typeset.Path).Fill
		if (f.Shading != nil) != tc.shaded || !tc.shaded && f.Color != stops[0].Color {
			t.Errorf("%s: fill %+v, shaded want %v", name, f, tc.shaded)
		}
		if sh := f.Shading; sh != nil && math.IsNaN(sh.From.X+sh.From.Y+sh.To.X+sh.To.Y) {
			t.Errorf("%s: shading from %v to %v", name, sh.From, sh.To)
		}
	}
}
