package svg

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/effect"
)

// layered returns the primitives of a shadow of a layer for each deviation of
// deviations, as deep as it, under the element.
func layered(deviations ...int) string {
	var layers, merge strings.Builder
	for _, d := range deviations {
		fmt.Fprintf(&layers, `<feGaussianBlur in="SourceAlpha" stdDeviation="%[1]d"/><feOffset dy="%[1]d" result="s%[1]d"/>`, d)
		fmt.Fprintf(&merge, `<feMergeNode in="s%d"/>`, d)
	}
	return layers.String() + `<feMerge>` + merge.String() + `<feMergeNode in="SourceGraphic"/></feMerge>`
}

// TestFilter_PagesOfShadowsDraw checks that a page draws the filters a document
// lays over it, at their resolution where the bounds of a page hold them and at
// a lower one, with a warning, where they do not.
func TestFilter_PagesOfShadowsDraw(t *testing.T) {
	if raceEnabled {
		t.Skip("the pixels of its pictures take too long under the race detector")
	}
	sheet := func(filter, content string) string {
		return `<svg width="816" height="1056"><filter id="f" x="-20%" y="-20%" width="140%" height="140%">` + filter + `</filter>` + content + `</svg>`
	}
	cards := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="230" height="160" fill="gold" filter="url(#f)"/>`, 20+i%3*260, 20+i/3%5*190)
		}
		return b.String()
	}
	const page = `<rect width="816" height="1056" fill="gold" filter="url(#f)"/>`
	for name, tc := range map[string]struct {
		src     string
		images  int
		lowered bool
	}{
		"cards":            {sheet(layered(1, 24), cards(12)), 12, false},
		"too much of one":  {sheet(layered(1, 24)+strings.Repeat(`<feOffset dx="0"/>`, 900), cards(1)), 1, true},
		"a sharp and wide": {sheet(layered(1, 40), `<rect x="60" y="60" width="660" height="460" filter="url(#f)"/>`), 1, false},
		"a page blurred":   {sheet(`<feGaussianBlur stdDeviation="40"/>`, page), 1, false},
		"blur and grain":   {sheet(`<feTurbulence type="fractalNoise" baseFrequency=".8" numOctaves="4" result="n"/><feGaussianBlur in="SourceGraphic" stdDeviation="40"/><feBlend in2="n" mode="multiply"/>`, page), 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := parse(t, tc.src)
			if got := images(t, d, 816, 1056); len(got) != tc.images {
				t.Errorf("%d images, want %d: %+v", len(got), tc.images, d.Warnings())
			}
			lowered := false
			for _, w := range d.Warnings() {
				if lowered = strings.Contains(w.Message, "at a lower resolution"); !lowered {
					t.Errorf("warning %q", w.Message)
				}
			}
			if lowered != tc.lowered {
				t.Errorf("warnings %+v, want a lower resolution %v", d.Warnings(), tc.lowered)
			}
		})
	}
}

// TestFilterGraph_ReducedKeepsItsPixels checks that an image over the most pixels
// of a bitmap holds as many as that allows: a whole number of them a user unit,
// which aligns the others, would draw this one at 1 where 1.18 fits.
func TestFilterGraph_ReducedKeepsItsPixels(t *testing.T) {
	if raceEnabled {
		t.Skip("the pixels of its pictures take too long under the race detector")
	}
	g, found := parse(t, `<svg><filter id="f" x="0" y="0" width="1" height="1"><feFlood flood-color="red"/></filter></svg>`).graph(t.Context(), "f", 3000, 4000)
	if !found {
		t.Fatal("no filter")
	}
	img, reduced, err := g.draw(t.Context(), nil, &effect.Page{})
	if err != nil || !reduced {
		t.Fatalf("reduced %t, error %v", reduced, err)
	}
	pic, err := img.Source.Decode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n := pic.Bounds().Dx() * pic.Bounds().Dy(); n > effect.MaxPixels || n < effect.MaxPixels*9/10 {
		t.Errorf("%v of pixels, want close to %d", pic.Bounds(), effect.MaxPixels)
	}
}
