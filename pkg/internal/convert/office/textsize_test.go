package office

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestSizeBox checks the side a box keeps, the share its text area has of it,
// and what a side that does not divide leaves alone.
func TestSizeBox(t *testing.T) {
	box := typeset.Rect{X: 100, Y: 200, Width: 80, Height: 40}
	half := typeset.Rect{X: 120, Y: 210, Width: 40, Height: 20}
	for _, tt := range []struct {
		name          string
		box, area     typeset.Rect
		width, height TextSide
		want          typeset.Rect
	}{
		{"neither", box, box, TextSide{}, TextSide{}, box},
		{"larger", box, box, TextSide{Need: 100}, TextSide{Need: 50, Before: 1}, typeset.Rect{X: 100, Y: 190, Width: 100, Height: 50}},
		{"smaller, about the middle", box, box, TextSide{Need: 20, Before: 0.5}, TextSide{Need: 10, Before: 0.5}, typeset.Rect{X: 130, Y: 215, Width: 20, Height: 10}},
		{"an area of half the box", box, half, TextSide{Need: 60, Before: 1}, TextSide{Need: 15}, typeset.Rect{X: 60, Y: 200, Width: 120, Height: 30}},
		{"no area", box, typeset.Rect{}, TextSide{Need: 100}, TextSide{}, typeset.Rect{X: 100, Y: 200, Width: 100, Height: 40}},
		{"no box", typeset.Rect{X: 5, Y: 6}, typeset.Rect{X: 5, Y: 6}, TextSide{Need: 30, Before: 0.5}, TextSide{Need: 12}, typeset.Rect{X: -10, Y: 6, Width: 30, Height: 12}},
		{"past the longest page", box, typeset.Rect{Width: 1e-9, Height: 40}, TextSide{Need: 100}, TextSide{}, typeset.Rect{X: 100, Y: 200, Width: MaxPageSide, Height: 40}},
		{"longer than the longest page", typeset.Rect{Width: 80, Height: 15000}, typeset.Rect{Width: 80, Height: 15000}, TextSide{}, TextSide{Need: 16000}, typeset.Rect{Width: 80, Height: 15000}},
		{"not a number", box, box, TextSide{Need: math.NaN()}, TextSide{Need: -1}, box},
	} {
		if got := SizeBox(tt.box, tt.area, tt.width, tt.height); got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}
