package odf

import (
	"encoding/xml"
	"testing"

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
