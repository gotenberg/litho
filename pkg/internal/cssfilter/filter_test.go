package cssfilter

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
)

// TestPasses_CountsBlursAndFilterElements counts a blur for more than a color
// function, and the passes of a filter element at the resolution asked.
func TestPasses_CountsBlursAndFilterElements(t *testing.T) {
	fs := []css.Filter{{Kind: css.FilterInvert}, {Kind: css.FilterBlur}, {Kind: css.FilterDropShadow}, {Kind: css.FilterURL}, {Kind: css.FilterURL}}
	refs := []*Ref{nil, nil, nil, {Passes: func(k float64) int64 { return int64(10 * k) }}, nil}
	if got := Passes(fs, refs, 2); got != 1+4+3+20 {
		t.Errorf("%d passes, want 28", got)
	}
}

// TestTake_LowersTheScale draws an image that the page has not enough pixels
// left for at fewer pixels a CSS pixel, down to one, or to 72 an inch where the
// page enlarges it, and then from the reserve, which a pixelated filter does not
// take from.
func TestTake_LowersTheScale(t *testing.T) {
	const side = 1000 * css.Pt
	for name, tc := range map[string]struct {
		// used is taken before, and passes at one pixel a point.
		used, passes int64
		n, zoom      float64
		pixelated    bool
		// want is the pixels a CSS pixel, 0 for an image refused.
		want    float64
		lowered bool
	}{
		"as asked":                  {n: 3, zoom: 1, want: 3},
		"two":                       {used: 60, n: 3, zoom: 1, want: 2, lowered: true},
		"one":                       {used: 65, n: 3, zoom: 1, want: 1, lowered: true},
		"pixelated":                 {used: 60, n: 3, zoom: 1, pixelated: true, want: 2, lowered: true},
		"the reserve":               {used: 67, n: 3, zoom: 1, want: 1, lowered: true},
		"the reserve at the lowest": {used: 67, n: 1, zoom: 1, want: 1},
		"pixelated past the page":   {used: 67, n: 3, zoom: 1, pixelated: true, lowered: true},
		"past the reserve":          {used: 67, passes: 34 * 8, n: 3, zoom: 1, lowered: true},
		"enlarged":                  {used: 60, n: 12, zoom: 4, want: 0, pixelated: true, lowered: true},
		"enlarged, one step":        {used: 40, n: 6, zoom: 4, want: 4, lowered: true},
		"passes of the scale":       {passes: 8 * 8, n: 3, zoom: 1, want: 2, lowered: true},
	} {
		t.Run(name, func(t *testing.T) {
			var page effect.Page
			for range tc.used {
				page.Take(effect.Resolution{W: 1000, H: 1000})
			}
			res := Grid(effect.Resolution{Scale: tc.n / css.Pt}, side, side)
			got, lowered, ok := Take(&page, res, side, side, tc.zoom, tc.pixelated, func(float64) int64 { return tc.passes })
			if lowered != tc.lowered || ok != (tc.want > 0) {
				t.Fatalf("grid %+v, lowered %v, ok %v", got, lowered, ok)
			}
			if side := int(1000 * tc.want); ok && (got.W != side || got.H != side) {
				t.Errorf("%d by %d pixels, want %d", got.W, got.H, side)
			}
		})
	}
}
