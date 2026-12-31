package odf

import (
	"math"
	"strings"
	"testing"
)

func TestParseTransform(t *testing.T) {
	tests := []struct {
		in   string
		x, y float64
		ok   bool
	}{
		// The point (1, 0) turned 90 degrees counterclockwise, then moved
		// by 1 cm right.
		{"rotate (1.5707963268) translate (1cm 0cm)", 72 / 2.54, -1, true},
		// In listed order: the translation is scaled too.
		{"translate (2pt) scale (3 2)", 9, 0, true},
		{"skewX (0.5)", 1, 0, true},
		{"skewY (0.5)", 1, -math.Tan(0.5), true},
		{"matrix (1 0 0 1 1pt 2pt)", 2, 2, true},
		{"spin (1)", 0, 0, false},
		{"rotate (x)", 0, 0, false},
		{strings.Repeat("scale (1e9) ", 40), 0, 0, false},
	}
	for _, tt := range tests {
		m, ok := ParseTransform(tt.in, Length)
		if ok != tt.ok {
			t.Errorf("ParseTransform(%q): ok %v, want %v", tt.in, ok, tt.ok)
			continue
		}
		if !ok {
			continue
		}
		if x, y := m.ApplyXY(1, 0); math.Abs(x-tt.x) > 1e-6 || math.Abs(y-tt.y) > 1e-6 {
			t.Errorf("ParseTransform(%q) maps (1, 0) to (%v, %v), want (%v, %v)", tt.in, x, y, tt.x, tt.y)
		}
	}
}
