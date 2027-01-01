package odf

import (
	"fmt"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// markedLine returns the path data of what stroking a line from (0, 0) to
// (100, 0), 0.1 wide, draws with the marker d of properties p at its end,
// and the warnings.
func markedLine(t *testing.T, d, props string) (line, end string, warned []warn.Effect) {
	t.Helper()
	_, p := measureOf(t, `<draw:measure svg:x1="0in" svg:y1="0in" svg:x2="1in" svg:y2="0in"/>`, `draw:marker-end="m" draw:marker-end-width="15pt" `+props)
	ds := &DrawStyles{Markers: map[string]*Marker{}}
	if d != "" {
		ds.Markers["m"] = &Marker{D: d}
	}
	e := ds.LineEnd(t.Context(), p, "end", MarkerWidth, func(_ string, _ warn.Code, effect warn.Effect, _ string) { warned = append(warned, effect) })
	for i, f := range shape.Stroke(t.Context(), typeset.LineOps(0, 0, 100, 0), shape.Line{Width: 0.1, Color: typeset.Color{A: 1}, Tail: shape.Arrowhead{Outline: e}}) {
		s := ""
		for _, op := range f.(*typeset.Path).Ops {
			for _, q := range op.P[:op.Kind.Points()] {
				s += fmt.Sprintf("%g,%g ", math.Round(q.X*100)/100, math.Round(q.Y*100)/100+0)
			}
		}
		if i == 0 {
			line = s
		} else {
			end = s
		}
	}
	return line, end, warned
}

// TestLineEnd checks where a marker's outline lies at a line's end and how far
// under it the line goes.
func TestLineEnd(t *testing.T) {
	const triangle = "85,-7.5 100,0 85,7.5 "
	for _, tc := range []struct {
		name, d, props, line, end string
		warned                    int
	}{
		{"triangle", "M0 20L10 0L20 20z", "", "0,0 86,0 ", triangle, 0},
		// The outline's own box is its size, whatever the space around it.
		{"off origin", "M500 520L510 500L520 520z", "", "0,0 86,0 ", triangle, 0},
		{"centered", "M0 20L10 0L20 20z", `draw:marker-end-center="true"`, "0,0 93.5,0 ", "92.5,-7.5 107.5,0 92.5,7.5 ", 0},
		// The left of the outline is the left of who looks out of the end.
		{"lopsided", "M0 20L5 0L20 20z", "", "0,0 86,0 ", "85,-7.5 100,-3.75 85,7.5 ", 0},
		{"notched", "M0 20L10 0L20 20L10 12z", "", "0,0 92,0 ", "85,-7.5 100,0 85,7.5 91,0 ", 0},
		{"two parts", "M10 0L0 10H20z M10 10L0 20H20z", "", "0,0 93.5,0 ", "100,0 92.5,-7.5 92.5,7.5 92.5,0 85,-7.5 85,7.5 ", 0},
		{"ring", "M0 0H20V20H0z M5 5H15V15H5z", "", "0,0 97.25,0 ", "100,-7.5 100,7.5 85,7.5 85,-7.5 96.25,-3.75 96.25,3.75 88.75,3.75 88.75,-3.75 ", 0},
		{"off the axis", "M0 0H5V20H0z M15 0H20V20H15z", "", "0,0 86,0 ", "100,-7.5 100,-3.75 85,-3.75 85,-7.5 100,3.75 100,7.5 85,7.5 85,3.75 ", 0},
		// The curve reaches 22.5 across, its control points 30.
		{"curved", "M10 0C-20 0 -20 20 10 20z", "", "0,0 87.67,0 ", "100,7.5 100,-12.5 86.67,-12.5 86.67,7.5 ", 0},
		{"cut short", "M0 20L10 0L20 20 x", "", "0,0 86,0 ", triangle, 1},
		{"flat", "M0 0H20", "", "0,0 100,0 ", "", 1},
		{"fractional corners", "M-0.4 3.4L1.6 0.4L4.4 3.4z", "", "0,0 89.75,0 ", "88.75,-7.5 100,0 88.75,7.5 ", 0},
		{"half a unit wide", "M0 1L0 0L0.5 1z", "", "0,0 86,0 ", "85,-7.5 100,-7.5 85,7.5 ", 0},
		{"under half a unit wide", "M0 1L0.2 0L0.4 1z", "", "0,0 100,0 ", "", 1},
		{"far narrower than high", "M0 0L1e-300 1L0 2z", "", "0,0 100,0 ", "", 1},
		{"too narrow to scale", "M0 0L1e-310 1L0 2z", "", "0,0 100,0 ", "", 1},
		{"undefined", "", "", "0,0 100,0 ", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line, end, warned := markedLine(t, tc.d, tc.props)
			if line != tc.line || end != tc.end || len(warned) != tc.warned {
				t.Errorf("line %q, end %q, %d warnings, want %q, %q and %d", line, end, len(warned), tc.line, tc.end, tc.warned)
			}
		})
	}
}

// TestLineEnd_Width checks the width of a marker whose style states none.
func TestLineEnd_Width(t *testing.T) {
	ds := &DrawStyles{Markers: map[string]*Marker{"m": {D: "M0 20L10 0L20 20z"}}}
	_, p := measureOf(t, `<draw:measure/>`, `draw:marker-start="m"`)
	if e := ds.LineEnd(t.Context(), p, "start", WriterMarkerWidth, nil); e.Width != WriterMarkerWidth || e.Length != 10 {
		t.Errorf("width %g, length %g, want 10 and 10", e.Width, e.Length)
	}
	if e := ds.LineEnd(t.Context(), p, "end", WriterMarkerWidth, nil); e != nil {
		t.Errorf("an end no property names draws %+v", e)
	}
}

// TestMarker_OutlineReadOnce checks that the lines a marker ends share its
// outline.
func TestMarker_OutlineReadOnce(t *testing.T) {
	m := &Marker{D: "M0 20L10 0L20 20z"}
	if a, b := m.outline(t.Context()).lineEnd(10, false), m.outline(t.Context()).lineEnd(20, true); &a.Ops[0] != &b.Ops[0] {
		t.Error("the outline was read again")
	}
}

// TestMarker_OutlineOfAnySize checks that a line end keeps a finite length
// whatever numbers its marker writes.
func TestMarker_OutlineOfAnySize(t *testing.T) {
	for d, want := range map[string]float64{"M0 1e8L10 0L20 1e8z": 1e8, "M0 3e9L10 0L20 3e9z": 1e9, "M0 9e99L10 -9e99L20 9e99z": 2e9} {
		if e := (&Marker{D: d}).outline(t.Context()).lineEnd(20, false); e == nil || e.Width != 20 || e.Length != want {
			t.Errorf("%s ends a line with %+v, want it %g long", d, e, want)
		}
	}
}
