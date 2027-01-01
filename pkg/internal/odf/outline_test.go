package odf

import (
	"encoding/xml"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// drawn returns the draw: element local with the attributes name, value and so
// on, viewBox and d those of svg:.
func drawn(local string, attrs ...string) *Element {
	el := &Element{Name: xml.Name{Space: NSDraw, Local: local}}
	for i := 0; i < len(attrs); i += 2 {
		space := NSDraw
		if attrs[i] == "viewBox" || attrs[i] == "d" {
			space = NSSVG
		}
		el.Attr = append(el.Attr, xml.Attr{Name: xml.Name{Space: space, Local: attrs[i]}, Value: attrs[i+1]})
	}
	return el
}

// TestOutline checks which shapes have an outline of their own and the
// coordinate space it is read in.
func TestOutline(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		el   *Element
		cmds int
		view typeset.Rect
	}{
		{"path", drawn("path", "d", "M0 0L10 0L10 5Z", "viewBox", "1 2 10 5"), 4, typeset.Rect{X: 1, Y: 2, Width: 10, Height: 5}},
		{"path without a space", drawn("path", "d", "M0 0L10 0"), 2, typeset.Rect{}},
		{"flat space", drawn("path", "d", "M0 0L10 0", "viewBox", "1 2 10 0"), 2, typeset.Rect{X: 1, Y: 2}},
		{"space of no numbers", drawn("path", "d", "M0 0L10 0", "viewBox", "0 0 NaN 1"), 2, typeset.Rect{}},
		{"huge space", drawn("path", "d", "M0 0L10 0", "viewBox", "0 0 1e13 1"), 2, typeset.Rect{}},
		{"polygon", drawn("polygon", "points", "0,0 10,0 10,5", "viewBox", "0 0 10 5"), 4, typeset.Rect{Width: 10, Height: 5}},
		{"polyline", drawn("polyline", "points", "0,0 10,0 10,5", "viewBox", "0 0 10 5"), 3, typeset.Rect{Width: 10, Height: 5}},
		{"path without data", drawn("path"), 0, typeset.Rect{}},
		{"polygon of two corners", drawn("regular-polygon", "corners", "2"), 0, typeset.Rect{}},
		{"rectangle", drawn("rect"), 0, typeset.Rect{}},
	} {
		g := Outline(nil, tt.el)
		if (g != nil) != (tt.cmds > 0) {
			t.Errorf("%s: outline %v", tt.name, g)
			continue
		}
		if g != nil && (len(g.Custom.Paths[0].Cmds) != tt.cmds || *g.Custom.View != tt.view) {
			t.Errorf("%s: %d commands in %v, want %d in %v", tt.name, len(g.Custom.Paths[0].Cmds), *g.Custom.View, tt.cmds, tt.view)
		}
	}
	if g := Outline(nil, drawn("regular-polygon", "corners", "5")); g == nil {
		t.Error("a regular polygon of five corners has no outline")
	}
}

// TestRoundRect checks the corners of a rectangle, no rounder than half its
// shorter side.
func TestRoundRect(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		radius string
		w, h   float64
		want   float64
	}{
		{"", 40, 20, 0},
		{"0cm", 40, 20, 0},
		{"5pt", 40, 20, 25_000},
		{"50pt", 40, 20, 50_000},
		{"5pt", 40, 0, 0},
	} {
		got := 0.0
		if g := RoundRect(drawn("rect", "corner-radius", tt.radius), tt.w, tt.h); g != nil {
			got = g.Adjust[0].Value
		}
		if got != tt.want {
			t.Errorf("radius %q of %g by %g: %g, want %g", tt.radius, tt.w, tt.h, got, tt.want)
		}
	}
}

// TestEllipse checks the outline of a part of an ellipse and the bounds it
// fills in the box of the whole, 40 by 20 points at (10, 20).
func TestEllipse(t *testing.T) {
	t.Parallel()
	whole := typeset.Rect{X: 10, Y: 20, Width: 40, Height: 20}
	for _, tt := range []struct {
		kind, start, end string
		box              typeset.Rect
		first, last      typeset.Point
		fill             bool
	}{
		{"section", "0", "90", typeset.Rect{X: 30, Y: 20, Width: 20, Height: 10}, typeset.Point{X: 30, Y: 30}, typeset.Point{X: 50, Y: 30}, true},
		{"cut", "0", "90", typeset.Rect{X: 30, Y: 20, Width: 20, Height: 10}, typeset.Point{X: 30, Y: 20}, typeset.Point{X: 50, Y: 30}, true},
		{"arc", "90", "180", typeset.Rect{X: 10, Y: 20, Width: 20, Height: 10}, typeset.Point{X: 10, Y: 30}, typeset.Point{X: 30, Y: 20}, false},
		// Angles are those of the circle the ellipse is a scaled copy of.
		{"cut", "300", "60", typeset.Rect{X: 40, Y: 30 - 5*math.Sqrt(3), Width: 10, Height: 10 * math.Sqrt(3)}, typeset.Point{X: 40, Y: 30 - 5*math.Sqrt(3)}, typeset.Point{X: 40, Y: 30 + 5*math.Sqrt(3)}, true},
		{"section", "", "180", typeset.Rect{X: 10, Y: 20, Width: 40, Height: 10}, typeset.Point{X: 30, Y: 30}, typeset.Point{X: 50, Y: 30}, true},
		// No angle between the ends leaves a radius.
		{"section", "90", "90", typeset.Rect{X: 30, Y: 20, Height: 10}, typeset.Point{X: 30, Y: 30}, typeset.Point{X: 30, Y: 20}, true},
		{"section", "0", "360", typeset.Rect{X: 30, Y: 30, Width: 20}, typeset.Point{X: 30, Y: 30}, typeset.Point{X: 50, Y: 30}, true},
	} {
		el := drawn("ellipse", "kind", tt.kind, "start-angle", tt.start, "end-angle", tt.end)
		box := ShapeBox(el, whole)
		if !sameRect(box, tt.box) {
			t.Errorf("%s from %s to %s: box %+v, want %+v", tt.kind, tt.start, tt.end, box, tt.box)
		}
		ps := shape.Paths(t.Context(), Ellipse(el), box)
		if len(ps) != 1 || ps[0].Fill != tt.fill {
			t.Errorf("%s from %s to %s: paths %+v, want one, filled %v", tt.kind, tt.start, tt.end, ps, tt.fill)
			continue
		}
		var last typeset.Point
		for _, op := range ps[0].Ops {
			if n := op.Kind.Points(); n > 0 {
				last = op.P[n-1]
			}
		}
		first := ps[0].Ops[0].P[0]
		if math.Hypot(first.X-tt.first.X, first.Y-tt.first.Y) > 1e-9 || math.Hypot(last.X-tt.last.X, last.Y-tt.last.Y) > 1e-9 {
			t.Errorf("%s from %s to %s: %+v to %+v, want %+v to %+v", tt.kind, tt.start, tt.end, first, last, tt.first, tt.last)
		}
	}
	for _, kind := range []string{"cut", "arc"} {
		el := drawn("circle", "kind", kind, "start-angle", "90", "end-angle", "90")
		if box := ShapeBox(el, whole); len(shape.Paths(t.Context(), Ellipse(el), box)) != 0 || box != (typeset.Rect{X: 30, Y: 30}) {
			t.Errorf("%s of no angle: box %+v, want nothing at the center", kind, box)
		}
	}
	for _, el := range []*Element{drawn("ellipse"), drawn("ellipse", "kind", "full", "end-angle", "90"), drawn("rect", "kind", "cut")} {
		if box := ShapeBox(el, whole); box != whole || Ellipse(el).Preset != "ellipse" && el.Name.Local != "rect" {
			t.Errorf("%s: box %+v, want the whole", el.Name.Local, box)
		}
	}
}

// sameRect reports two rectangles alike within a rounding.
func sameRect(a, b typeset.Rect) bool {
	return math.Abs(a.X-b.X)+math.Abs(a.Y-b.Y)+math.Abs(a.Width-b.Width)+math.Abs(a.Height-b.Height) < 1e-9
}
