package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestStroke_PaintedLineOfSeveralParts checks that a gradient paints a line's
// arrowhead and each of its bands, without a warning.
func TestStroke_PaintedLineOfSeveralParts(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 1}
	gradient := &Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []typeset.ColorStop{{Color: typeset.Color(red)}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}}}
	for name, tc := range map[string]struct {
		line  Line
		ops   []typeset.PathOp
		parts int
	}{
		"plain":     {Line{}, typeset.RectOps(typeset.Rect{Width: 100, Height: 50}), 1},
		"arrowhead": {Line{Tail: Arrow{Kind: ArrowTriangle}}, typeset.LineOps(0, 0, 100, 50), 2},
		"bands":     {Line{Compound: shape.CompoundDouble}, typeset.RectOps(typeset.Rect{Width: 100, Height: 50}), 2},
	} {
		b := &builder{ctx: t.Context(), warned: map[string]bool{}}
		l := tc.line
		l.Width, l.Color, l.Paint = 4, red, gradient
		out := b.stroke(&l, tc.ops)
		if len(out) != tc.parts || len(b.warnings) != 0 {
			t.Errorf("%s: %d fragments, warnings %+v; want %d and none", name, len(out), b.warnings, tc.parts)
		}
		for _, f := range out {
			if p, ok := f.(*typeset.Path); !ok || p.Fill == nil || p.Fill.Shading == nil {
				t.Errorf("%s: %+v is not filled with the gradient", name, f)
			}
		}
	}
}

// TestStroke_PaintedLineOfALongSlide checks that a gradient paints a line as
// long as the slide on one longer than coordinates go on others, and there
// alone.
func TestStroke_PaintedLineOfALongSlide(t *testing.T) {
	t.Parallel()
	gradient := &Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []typeset.ColorStop{{Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}}}
	const long = 2 * maxCoordinate
	for width, painted := range map[float64]bool{long: true, 720: false} {
		sh := &Shape{Kind: KindGroup, Box: typeset.Rect{Y: 10, Width: long, Height: 10}, Kids: []*Shape{{Box: typeset.Rect{Y: 10, Width: long, Height: 10}, Line: Line{Width: 4, Color: css.Color{R: 1, A: 1}, Paint: gradient}}}}
		sh.Child = sh.Box
		out := convert(t, deck(&Slide{Width: width, Height: 540, Shapes: []*Shape{sh}}), office.Options{})
		var all []placed
		flatten(out.Pages[0].Content, typeset.Identity, 1, &all)
		if got := len(all) == 1 && all[0].path != nil && all[0].path.Fill != nil && all[0].path.Fill.Shading != nil; got != painted || !painted && len(all) != 0 {
			t.Errorf("a slide %v points wide paints %+v, want the gradient: %v", width, all, painted)
		}
	}
}
