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

// TestDraw_AnimatedSVGBox checks that animation elements reach the box of an
// inline drawing, over the style its page gives it, and leave another drawing
// of the same style alone.
func TestDraw_AnimatedSVGBox(t *testing.T) {
	t.Parallel()
	const page = `<!DOCTYPE html><style>body{margin:0} svg{display:block;height:20px;color:red}</style>`
	const rect = `<rect width="100%" height="20" fill="currentColor"/>`
	for name, tt := range map[string]struct {
		attr, child string
		want        [3]string // at 10 and at 30 of the first drawing, at 10 of the second
	}{
		"plain":            {`width="20"`, ``, [3]string{"red", "white", "red"}},
		"color":            {`width="20"`, `<set attributeName="color" to="lime"/>`, [3]string{"lime", "white", "red"}},
		"width":            {`width="20"`, `<set attributeName="width" to="40"/>`, [3]string{"red", "red", "red"}},
		"width not valid":  {`width="20"`, `<set attributeName="width" to="bad"/>`, [3]string{"red", "white", "red"}},
		"opacity":          {`width="20"`, `<set attributeName="opacity" to="0"/>`, [3]string{"white", "white", "red"}},
		"color, by a rule": {`width="20" style="color:lime!important"`, `<set attributeName="color" to="blue"/>`, [3]string{"lime", "white", "red"}},
		"width, by a rule": {`style="width:20px!important"`, `<set attributeName="width" to="40"/>`, [3]string{"red", "white", "red"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img := drawSVGPageWith(t, page+`<svg `+tt.attr+`>`+tt.child+rect+`</svg><svg width="20">`+rect+`</svg>`, 60, 40, Options{})
			if got := [3]string{paintedAt(img, 10, 10), paintedAt(img, 30, 10), paintedAt(img, 10, 30)}; got != tt.want {
				t.Errorf("%v, want %v", got, tt.want)
			}
		})
	}
}

// TestDraw_AnimatedForeignObject checks that the HTML in a foreignObject
// inherits what animation elements give the elements of the drawing around it,
// and that alone.
func TestDraw_AnimatedForeignObject(t *testing.T) {
	t.Parallel()
	const half = ` begin="-5s" dur="10s"/>`
	const square = `<foreignObject width="60" height="40"><div style="width:1em;height:1em;background:currentColor"></div></foreignObject>`
	for name, tt := range map[string]struct {
		attrs, child string
		want         [3]string // at 5, 25 and 45 of the first, 20 wide and red without an animation
	}{
		"nothing":          {``, ``, [3]string{"red", "white", "white"}},
		"color":            {``, `<set attributeName="color" to="lime"/>`, [3]string{"lime", "white", "white"}},
		"color, by a rule": {`style="color:lime!important"`, `<set attributeName="color" to="blue"/>`, [3]string{"lime", "white", "white"}},
		"font-size":        {``, `<set attributeName="font-size" to="40"/>`, [3]string{"red", "red", "white"}},
		"font-size, by":    {``, `<animate attributeName="font-size" by="20"` + half, [3]string{"red", "red", "white"}},
		"the width":        {``, `<set attributeName="width" to="5"/><set attributeName="opacity" to="1"/>`, [3]string{"red", "white", "white"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img := drawSVGPageWith(t, `<!DOCTYPE html><style>body{margin:0} svg{display:block;color:red;font-size:20px}</style>`+
				`<svg width="60" height="40"><g><g `+tt.attrs+`>`+tt.child+square+`</g></g></svg><svg width="60" height="40"><g><g `+tt.attrs+`>`+square+`</g></g></svg>`, 60, 80, Options{})
			if got := [3]string{paintedAt(img, 5, 10), paintedAt(img, 25, 10), paintedAt(img, 45, 10)}; got != tt.want {
				t.Errorf("%v, want %v", got, tt.want)
			}
			if got := paintedAt(img, 25, 50); got != "white" {
				t.Errorf("the other drawing is %s", got)
			}
		})
	}
	// The spacing of its words and its letters moves its text.
	const words = `<foreignObject width="200" height="40"><div style="width:max-content;background:lime;height:20px;font-size:10px">a a</div></foreignObject>`
	for name, tt := range map[string]struct {
		child string
		more  int
	}{
		"letter-spacing":     {`<set attributeName="letter-spacing" to="20"/>`, 60},
		"letter-spacing, by": {`<animate attributeName="letter-spacing" by="40"` + half, 60},
		"word-spacing":       {`<set attributeName="word-spacing" to="50"/>`, 50},
		"word-spacing, by":   {`<animate attributeName="word-spacing" by="100"` + half, 50},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wide := func(child string) int {
				img := drawSVGPageWith(t, `<!DOCTYPE html><style>body{margin:0} svg{display:block}</style><svg width="200" height="40"><g>`+child+words+`</g></svg>`, 200, 40, Options{})
				x := 0
				for x < 200 && paintedAt(img, x, 18) != "white" {
					x++
				}
				return x
			}
			if got := wide(tt.child) - wide(""); got < tt.more-1 || got > tt.more+1 {
				t.Errorf("%d pixels wider, want %d", got, tt.more)
			}
		})
	}
}
