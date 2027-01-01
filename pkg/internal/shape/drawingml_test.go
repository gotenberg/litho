package shape

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestDrawingML_LargeGeometryIsWhole checks that a geometry of more than
// 65,536 commands, 1,024 paths and 4,096 guides is read and drawn to its end,
// each name resolved to the latest guide of it before its use.
func TestDrawingML_LargeGeometryIsWhole(t *testing.T) {
	var d DrawingML
	for i := range 5000 {
		d.Guide("g", fmt.Sprintf("val %d", i), false)
		d.Guide("h", "+- g 1 0", false)
	}
	const paths = 1100
	for range paths {
		d.Path(0, 0, FillNorm, true)
		d.Command(CmdMove, "0", "0")
		for range 70 {
			d.Command(CmdLine, "g", "h")
		}
	}
	got := Paths(t.Context(), &Geometry{Custom: d.Custom()}, typeset.Rect{Width: 100, Height: 100})
	if len(got) != paths || len(got[paths-1].Ops) != 71 {
		t.Fatalf("%d paths, want %d of 71 operations", len(got), paths)
	}
	if end := got[paths-1].Ops[70].P[0]; !nearPoint(end, typeset.Point{X: 4999.0 / emuPerPoint, Y: 5000.0 / emuPerPoint}) {
		t.Errorf("the last point is %v, want the last guides'", end)
	}
}
