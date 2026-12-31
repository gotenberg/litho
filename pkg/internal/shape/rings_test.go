package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// nearly reports whether a and b are the same but for rounding.
func nearly(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// TestFill_Page checks that a gradient of a turned shape runs down the page
// over the bounds of its outlines there, all of them or the one it fills.
func TestFill_Page(t *testing.T) {
	t.Parallel()
	box := typeset.Rect{Width: 100, Height: 100}
	one := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 10, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 50, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 10, Y: 30}}}, {Kind: typeset.ClosePath}}
	paths := []Path{{Ops: one, Fill: true}, {Ops: typeset.RectOps(typeset.Rect{X: 60, Y: 60, Width: 20, Height: 30})}}
	quarter := typeset.Matrix{B: 1, C: -1, E: 500, F: 7}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{A: 1}}, {Offset: 1, Color: typeset.Color{R: 1, A: 1}}}
	for name, tt := range map[string]struct {
		page     PageFit
		place    typeset.Matrix
		from, to float64
	}{
		"shape":          {PageFitShape, typeset.Identity, 10, 90},
		"outline":        {PageFitOutline, typeset.Identity, 10, 30},
		"turned shape":   {PageFitShape, quarter, 10, 80},
		"turned outline": {PageFitOutline, quarter, 10, 50},
		"none":           {PageFitNone, quarter, 0, 100},
	} {
		p := Paint{Kind: PaintGradient, Angle: 90, Stops: stops, Page: tt.page}.Placed(tt.place, paths)
		f := Fill(one, box, p)
		m := typeset.Identity
		if g, ok := f[0].(*typeset.Group); ok {
			m, f = g.Transform, g.Content
		}
		s := f[0].(*typeset.Path).Fill.Shading
		if !nearly(s.From.Y, tt.from) || !nearly(s.To.Y, tt.to) || !nearly(s.From.X, s.To.X) {
			t.Errorf("%s: from %v to %v, want down the page from %g to %g", name, s.From, s.To, tt.from, tt.to)
		}
		if at := m.Apply(f[0].(*typeset.Path).Ops[1].P[0]); !nearPoint(at, one[1].P[0]) {
			t.Errorf("%s: the outline moves to %v", name, at)
		}
		// Placed again, it runs over the new outlines alone.
		if again := p.Placed(typeset.Identity, paths[:1]); tt.page == PageFitShape && again.span.Height != 20 {
			t.Errorf("%s: placed again over %+v", name, again.span)
		}
		// As a mask, it lies as it does as a fill.
		solid := Paint{Kind: PaintSolid, Color: typeset.Color{A: 1}, Fade: &p}
		mask := Fill(one, box, solid)[0].(*typeset.Group).Transparency.Mask.Content
		if g, ok := mask[0].(*typeset.Group); ok {
			mask = g.Content
		}
		if s := mask[0].(*typeset.Path).Fill.Shading; !nearly(s.From.Y, tt.from) || !nearly(s.To.Y, tt.to) {
			t.Errorf("%s: the mask runs from %v to %v, want %g to %g", name, s.From, s.To, tt.from, tt.to)
		}
	}
	// A mask covers the bounds of the outline, whose own bounds, turned, are
	// larger than the outline's: it runs over the latter.
	sin, cos := math.Sincos(math.Pi / 6)
	turned := typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}
	fade := Paint{Kind: PaintGradient, Angle: 90, Stops: stops, Page: PageFitOutline}
	mask := Fill(one, box, Paint{Kind: PaintSolid, Color: typeset.Color{A: 1}, Fade: &fade}.Placed(turned, paths))[0].(*typeset.Group).Transparency.Mask.Content
	on, _ := typeset.OpsBounds(typeset.MapOps(one, turned))
	if s := mask[0].(*typeset.Group).Content[0].(*typeset.Path).Fill.Shading; !nearly(s.From.Y, on.Y) || !nearly(s.To.Y, on.Y+on.Height) {
		t.Errorf("the turned mask runs from %v to %v, want over %+v", s.From, s.To, on)
	}
	if got := Fill(one, box, Paint{Kind: PaintGradient, Stops: stops, Page: PageFitOutline}.Placed(typeset.Matrix{A: 1}, nil)); got != nil {
		t.Errorf("flat on the page: %+v, want nothing", got)
	}
}
