package odp

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/odf"
)

func TestMatrix_PlaceSkew(t *testing.T) {
	t.Parallel()
	deg := 0.5 * 180 / math.Pi
	tests := []struct {
		name           string
		transform      string
		rotation, skew float64
		centre         [2]float64
	}{
		{"none", "translate (0pt 0pt)", 0, 0, [2]float64{20, 10}},
		// The 40 by 20 box sheared about its corner: its centre moves left
		// by tan 0.5 times half its height.
		{"skew", "skewX (0.5)", 0, deg, [2]float64{20 - 10*math.Tan(0.5), 10}},
		{"skew then rotate", "skewX (0.5) rotate (1.5707963268)", 270, deg, [2]float64{10, -20 + 10*math.Tan(0.5)}},
		{"negative skew", "skewX (-0.5)", 0, -deg, [2]float64{20 + 10*math.Tan(0.5), 10}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, ok := odf.ParseTransform(tt.transform, odf.FarLength)
			if !ok {
				t.Fatal("does not parse")
			}
			p := place(m, 40, 20)
			cx, cy := p.box.X+p.box.Width/2, p.box.Y+p.box.Height/2
			if math.Abs(p.rotation-tt.rotation) > 1e-6 || math.Abs(p.skew-tt.skew) > 1e-6 || math.Abs(cx-tt.centre[0]) > 1e-6 || math.Abs(cy-tt.centre[1]) > 1e-6 ||
				math.Abs(p.box.Width-40) > 1e-6 || math.Abs(p.box.Height-20) > 1e-6 || p.flipV {
				t.Errorf("placement %+v rotation %v skew %v centre (%v, %v), want %v %v %v", p.box, p.rotation, p.skew, cx, cy, tt.rotation, tt.skew, tt.centre)
			}
		})
	}
}
