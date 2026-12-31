package sheet

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestTurnText checks where the corner of the area the lines lay out in lands
// in a box, inside the insets of the sides it touches.
func TestTurnText(t *testing.T) {
	t.Parallel()
	box, ins := typeset.Rect{X: 10, Y: 20, Width: 30, Height: 50}, [4]float64{1, 2, 3, 4}
	for _, tt := range []struct {
		mode   css.WritingMode
		turned bool
		want   typeset.Point
	}{
		{css.HorizontalTB, false, typeset.Point{X: 14, Y: 21}},
		{css.VerticalRL, true, typeset.Point{X: 38, Y: 21}},
		{css.SidewaysRL, true, typeset.Point{X: 38, Y: 21}},
		{css.SidewaysLR, true, typeset.Point{X: 14, Y: 67}},
	} {
		lay, in, m, turned := TurnText(tt.mode, box, ins)
		if !turned {
			m = typeset.Identity
		}
		if got := m.Apply(typeset.Point{X: lay.X + in[css.Left], Y: lay.Y + in[css.Top]}); turned != tt.turned || got != tt.want {
			t.Errorf("%v: turned %v, first line at %v, want %v at %v", tt.mode, turned, got, tt.turned, tt.want)
		}
		if turned && (lay.Width != box.Height || lay.Height != box.Width) {
			t.Errorf("%v: lines lay out in %v", tt.mode, lay)
		}
	}
}
