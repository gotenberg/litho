package cssfilter

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/typeset"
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
		"no lower than legible":     {used: 60, n: 5, zoom: 5, want: 4, lowered: true},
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

// TestRender_CoversWhatFiltersRead checks the area an image covers in a window:
// the window, and what each filter element of the list, the last first, reads
// for it.
func TestRender_CoversWhatFiltersRead(t *testing.T) {
	fill := func(ctx context.Context, s *effect.Surface) (*effect.Surface, error) {
		out, err := s.Clone(ctx)
		if err == nil {
			for i := range out.Pix {
				out.Pix[i] = 255
			}
		}
		return out, err
	}
	left := func(by float64) *Ref {
		return &Ref{
			Region: typeset.Rect{Width: 750, Height: 750},
			Passes: func(float64) int64 { return 1 },
			Reads: func(r typeset.Rect, pixel float64) typeset.Rect {
				if pixel != css.Pt {
					t.Errorf("pixels of %v points, want %v", pixel, css.Pt)
				}
				// Farther left, twice as far as the area is wide more.
				return typeset.Rect{X: r.X - by - 2*r.Width, Y: r.Y, Width: r.Width + by + 2*r.Width, Height: r.Height}
			},
			Apply: fill,
		}
	}
	url := css.Filter{Kind: css.FilterURL}
	for name, tc := range map[string]struct {
		refs   []*Ref
		window *typeset.Rect
		// want is the left edge and the right one, in points.
		x0, x1 float64
	}{
		"no window":     {refs: []*Ref{left(30)}, x0: -1.5, x1: 751.5},
		"a window":      {refs: []*Ref{{Region: typeset.Rect{Width: 750, Height: 750}, Passes: left(0).Passes, Apply: fill}}, window: &typeset.Rect{X: 600, Y: 60, Width: 30, Height: 30}, x0: 598.5, x1: 631.5},
		"one filter":    {refs: []*Ref{left(30)}, window: &typeset.Rect{X: 600, Y: 60, Width: 30, Height: 30}, x0: 504.75, x1: 631.5},
		"two":           {refs: []*Ref{left(90), left(30)}, window: &typeset.Rect{X: 600, Y: 60, Width: 30, Height: 30}, x0: 162.75, x1: 631.5},
		"two, reversed": {refs: []*Ref{left(30), left(90)}, window: &typeset.Rect{X: 600, Y: 60, Width: 30, Height: 30}, x0: 42.75, x1: 631.5},
		"of no width":   {refs: []*Ref{left(30)}, window: &typeset.Rect{Y: 60, Height: 30}, x0: -1.5, x1: 751.5},
	} {
		img, _, err := Render(t.Context(), Content{Filters: []css.Filter{url, url}[:len(tc.refs)], Refs: tc.refs, Transform: typeset.Identity, Window: tc.window, Zoom: 1}, &effect.Page{})
		if err != nil || img == nil {
			t.Fatalf("%s: %v, image %v", name, err, img)
		}
		if math.Abs(img.Rect.X-tc.x0) > 0.01 || math.Abs(img.Rect.X+img.Rect.Width-tc.x1) > 0.01 {
			t.Errorf("%s: from %v to %v, want %v to %v", name, img.Rect.X, img.Rect.X+img.Rect.Width, tc.x0, tc.x1)
		}
	}
}

// TestRender_ReadsNoMoreThanItNeeds checks that the area a filter reads is not
// worked out for one the page cannot hold, which its passes alone refuse, nor in
// a window that shows all of it.
func TestRender_ReadsNoMoreThanItNeeds(t *testing.T) {
	for name, tc := range map[string]struct {
		passes int64
		window typeset.Rect
		want   error
	}{
		"past the page":  {1 << 30, typeset.Rect{Width: 3, Height: 3}, ErrPixels},
		"shown in whole": {1, typeset.Rect{X: -9, Y: -9, Width: 30, Height: 30}, nil},
	} {
		ref := &Ref{
			Region: typeset.Rect{Width: 9, Height: 9},
			Passes: func(float64) int64 { return tc.passes },
			Reads: func(r typeset.Rect, _ float64) typeset.Rect {
				t.Errorf("%s: the area is worked out", name)
				return r
			},
			Apply: func(ctx context.Context, s *effect.Surface) (*effect.Surface, error) { return s.Clone(ctx) },
		}
		_, _, err := Render(t.Context(), Content{Filters: []css.Filter{{Kind: css.FilterURL}}, Refs: []*Ref{ref}, Transform: typeset.Identity, Window: &tc.window, Zoom: 1}, &effect.Page{})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: error %v, want %v", name, err, tc.want)
		}
	}
}
