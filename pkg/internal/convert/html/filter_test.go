package html

import (
	"bytes"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestFilter_RegionPastTheArea checks that a filter region too large to draw
// leaves its element unfiltered, with a warning, and does not end the
// conversion.
func TestFilter_RegionPastTheArea(t *testing.T) {
	doc := svgPage(t, `<svg width="0" height="0"><filter id="f" filterUnits="userSpaceOnUse" x="-10000" y="-10000" width="100000" height="100000"><feGaussianBlur stdDeviation="2"/></filter></svg>
		<div style="width:40px;height:40px;background:blue;filter:url(#f)">Word</div>`, nil)
	if !hasWarning(doc.Warnings, warn.LimitReached, "unfiltered") {
		t.Errorf("warnings %+v, want the limit", doc.Warnings)
	}
	if got := strings.TrimSpace(docText(doc)); got != "Word" {
		t.Errorf("text %q", got)
	}
}

// TestFilter_ReadsPastThePage checks that the part of a filtered box a page
// shows holds what its primitives read from the part of another page.
func TestFilter_ReadsPastThePage(t *testing.T) {
	for _, prims := range []string{
		`<feFlood flood-color="lime" x="0" y="0" width="40" height="40"/><feTile/>`,
		`<feFlood flood-color="lime" x="0" y="0" width="100" height="300"/><feOffset dy="300" x="0" y="0" width="100" height="700"/>`,
	} {
		doc := svgPage(t, `<style>@page{size:400px 400px;margin:0}body{margin:0}</style><svg width="0" height="0" style="position:absolute"><filter id="f" x="0" y="0" width="1" height="1" color-interpolation-filters="sRGB">`+prims+`</filter></svg>
			<div style="width:100px;height:700px;background:blue;filter:url(#f)"></div>`, nil)
		if len(doc.Pages) != 2 {
			t.Fatalf("%d pages, want 2", len(doc.Pages))
		}
		doc.Pages = doc.Pages[1:]
		if got := filterImage(t, doc); got != (color.NRGBA{G: 255, A: 255}) {
			t.Errorf("%s: the second page shows %v", prims, got)
		}
	}
}

// TestFilter_OfNothing checks that an element that paints nothing shows what its
// filter element generates, on every page it reaches, as Chromium prints it, and
// nothing where the filter generates nothing.
//
// # Corpus evidence
//
//   - probe, html: Chromium prints the flood or the noise of a filter on an empty
//     div, a hidden one, an empty inline-block and a box of no size whose filter
//     region is in user space, each as one image.
func TestFilter_OfNothing(t *testing.T) {
	const filters = `<style>@page{size:400px 400px;margin:0}body{margin:0}div{width:80px;height:60px}</style><svg width="0" height="0" style="position:absolute">
		<filter id="flood" x="0" y="0" width="1" height="1"><feFlood flood-color="lime"/></filter>
		<filter id="here" filterUnits="userSpaceOnUse" x="0" y="0" width="30" height="30"><feFlood flood-color="lime"/></filter>
		<filter id="grain" x="0" y="0" width="1" height="1"><feTurbulence type="fractalNoise"/></filter>
		<filter id="blur"><feGaussianBlur stdDeviation="2"/></filter></svg>`
	lime := color.NRGBA{G: 255, A: 255}
	for name, tc := range map[string]struct {
		box  string
		want []color.NRGBA // the image of each page
	}{
		"an empty box":        {`<div style="filter:url(#flood)"></div>`, []color.NRGBA{lime}},
		"noise":               {`<div style="filter:url(#grain)"></div>`, []color.NRGBA{{128, 128, 128, 128}}},
		"noise on an overlay": {`<p>Text</p><div style="position:absolute;inset:0;filter:url(#flood)"></div>`, []color.NRGBA{lime}},
		"a hidden box":        {`<div style="visibility:hidden;filter:url(#flood)">Word</div>`, []color.NRGBA{lime}},
		"a box of no size":    {`<div style="width:0;height:0;filter:url(#here)"></div>`, []color.NRGBA{lime}},
		"an inline block":     {`<div>a<span style="display:inline-block;width:9px;height:9px;filter:url(#flood)"></span></div>`, []color.NRGBA{lime}},
		"after a function":    {`<div style="filter:blur(1px) url(#flood)"></div>`, []color.NRGBA{lime}},
		"on two pages":        {`<div style="height:700px;filter:url(#flood)">Word</div>`, []color.NRGBA{lime, lime}},
		"nothing to blur":     {`<div style="filter:url(#blur)"></div>`, []color.NRGBA{{}}},
		// Images of nothing would take all the pixels of the page.
		"functions":          {strings.Repeat(`<div style="position:absolute;filter:blur(40px) invert(1)"></div>`, 3000), []color.NRGBA{{}}},
		"a span on no line":  {`<p style="height:500px"></p><span style="filter:url(#here)"><b style="display:block;width:30px;height:30px;background:red"></b></span>`, []color.NRGBA{{}, lime}},
		"no such filter":     {`<div style="filter:url(#none)"></div>`, []color.NRGBA{{}}},
		"one in a fixed box": {`<div style="position:fixed"><div style="filter:url(#none)"></div></div>`, []color.NRGBA{{}}},
	} {
		doc := svgPage(t, filters+tc.box, nil)
		if len(doc.Pages) != len(tc.want) {
			t.Errorf("%s: %d pages, want %d", name, len(doc.Pages), len(tc.want))
			continue
		}
		for i, want := range tc.want {
			page := *doc
			page.Pages = doc.Pages[i:]
			got := filterImage(t, &page)
			if got.A == 128 { // noise, about the middle of its range
				got = color.NRGBA{128, 128, 128, 128}
			}
			if got != want {
				t.Errorf("%s: page %d shows %v, want %v", name, i+1, got, want)
			}
		}
		if len(doc.Warnings) > 0 {
			t.Errorf("%s: warnings %+v", name, doc.Warnings)
		}
		if slices.ContainsFunc(tc.want, func(c color.NRGBA) bool { return c.A > 0 }) {
			continue
		}
		var got, want bytes.Buffer
		for b, d := range map[*bytes.Buffer]*typeset.Document{&got: doc, &want: svgPage(t, filters+strings.ReplaceAll(tc.box, "filter:", "no-filter:"), nil)} {
			if err := typeset.Write(t.Context(), d, b, typeset.Options{}); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Errorf("%s: %d bytes are written, want the %d of the box without its filter", name, got.Len(), want.Len())
		}
	}
}
