package html

import (
	"image/color"
	"strings"
	"testing"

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
