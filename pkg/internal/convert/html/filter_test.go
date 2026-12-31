package html

import (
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
