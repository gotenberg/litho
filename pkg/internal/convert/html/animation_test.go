package html

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// TestConvert_AnimationsAtEnd checks that the end-state switch reaches the
// cascade: a fade from hidden with a forwards fill prints hidden at time
// zero, the default, and revealed at its end; one without a fill prints
// the element's own style at its end.
func TestConvert_AnimationsAtEnd(t *testing.T) {
	t.Parallel()
	const src = `<style>
@keyframes fade { from { opacity: 0 } to { opacity: 1 } }
#f { animation: fade 1s forwards }
#n { opacity: .5; animation: fade 1s }
</style><p id=f>a</p><p id=n>b</p>`
	start := prep(t, src, Options{})
	end := prep(t, src, Options{AnimationsAtEnd: true})
	for _, tc := range []struct {
		id         string
		start, end float64
	}{{"f", 0, 1}, {"n", 0, 0.5}} {
		if got := byID(t, start.root, tc.id).Style.Opacity; got != tc.start {
			t.Errorf("#%s at time zero: opacity %v, want %v", tc.id, got, tc.start)
		}
		if got := byID(t, end.root, tc.id).Style.Opacity; got != tc.end {
			t.Errorf("#%s at the end: opacity %v, want %v", tc.id, got, tc.end)
		}
	}
	for _, w := range start.warnings {
		t.Errorf("warning %v", w)
	}
}

// TestDraw_AnimatedSVG checks that an inline drawing, an image and a background
// show their animation elements and the animations of their style sheet at time
// zero, and finished where asked.
func TestDraw_AnimatedSVG(t *testing.T) {
	t.Parallel()
	const sheet = `<style>@keyframes k{from{fill:red}to{fill:lime}} .k{animation:k 1s forwards}</style>`
	const drawing = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20">` + sheet + `
		<rect width="20" height="20" fill="black"><animate attributeName="fill" from="red" to="lime" dur="1s" fill="freeze"/></rect><rect x="20" width="20" height="20" class="k"/></svg>`
	u := "data:image/svg+xml," + url.PathEscape(drawing)
	for name, src := range map[string]string{
		"inline":       drawing,
		"image":        `<img style="display:block" src="` + u + `">`,
		"background":   `<div style="height:20px;background:url('` + strings.ReplaceAll(u, "'", "%27") + `')"></div>`,
		"shadow tree":  `<div><template shadowrootmode="open">` + sheet + drawing + `</template></div>`,
		"foreign":      `<svg width="40" height="20"><foreignObject width="40" height="20">` + drawing + `</foreignObject></svg>`,
		"iframe":       `<iframe width="40" height="20" style="border:0;display:block" srcdoc="<style>body{margin:0}</style>` + strings.ReplaceAll(drawing, `"`, "&quot;") + `"></iframe>`,
		"another file": `<svg width="40" height="20"><use href="#g"/></svg><svg width="0" height="0"><g id="g">` + drawing + `</g></svg>`,
	} {
		for finished, want := range map[bool]string{false: "red", true: "lime"} {
			t.Run(fmt.Sprint(name, finished), func(t *testing.T) {
				t.Parallel()
				img := drawSVGPageWith(t, `<!DOCTYPE html><style>body{margin:0}</style><body>`+src, 40, 20, Options{AnimationsAtEnd: finished})
				for _, x := range []int{10, 30} {
					if got := paintedAt(img, x, 10); got != want {
						t.Errorf("%s at %d, want %s", got, x, want)
					}
				}
			})
		}
	}
}
