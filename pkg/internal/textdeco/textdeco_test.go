package textdeco

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

func px(v float64) float64 { return v * css.Pt }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// Chromium's skip-ink auto crosses the glyphs of Han, kana and Hangul and
// skips any other, a Latin letter among them included.
func TestIdeographic(t *testing.T) {
	for s, want := range map[string]bool{"漢": true, "かカ": true, "한": true, "ㄅ": true, "a": false, "漢a": false, "ж": false, "": false} {
		if got := Ideographic(s); got != want {
			t.Errorf("Ideographic(%q) = %v, want %v", s, got, want)
		}
	}
}

// CSS Text Decoration 3, 2.3 leaves the dash pattern to the user agent:
// a dashed line takes Blink's, dashes of two
// thicknesses from 3px up with the gap fitted so the line ends on a dash,
// and a line too short for two dashes is solid.
func TestDashes(t *testing.T) {
	for _, tc := range []struct {
		w, thick  float64
		dash, gap float64
	}{
		{200, 1, 3, 80.0 / 39},
		{200, 4, 8, 4},
		{200, 6, 12, 6.8},
		{200, 8, 16, 7},
		{20, 4, 20.0 / 20 * 8, 20.0 / 20 * 4},
	} {
		got := Dashes(px(tc.w), px(tc.thick))
		if len(got) != 2 || !near(got[0], px(tc.dash)) || !near(got[1], px(tc.gap)) {
			t.Errorf("Dashes(%vpx, %vpx) = %v, want %vpx and %vpx", tc.w, tc.thick, got, tc.dash, tc.gap)
		}
	}
	if got := Dashes(px(10), px(4)); got != nil {
		t.Errorf("Dashes(10px, 4px) = %v, want a solid line", got)
	}
}

// The round dots of a dotted line stand a thickness apart, the gap fitted so
// that the first and the last lie at its ends.
func TestDots(t *testing.T) {
	for _, tc := range []struct{ w, thick, apart float64 }{{43, 5, 9.49}, {75, 4, 71.0/9 - 0.01}, {8, 5, 16}} {
		if got := Dots(px(tc.w), px(tc.thick)); !near(got, px(tc.apart)) {
			t.Errorf("Dots(%vpx, %vpx) = %vpx, want %vpx", tc.w, tc.thick, got/css.Pt, tc.apart)
		}
	}
}
