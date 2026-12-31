package odf

import (
	"context"
	"math"
	"slices"
	"testing"
)

// drawNS declares the namespaces of the drawing styles beside ns's.
const drawNS = ns + ` xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"` +
	` xmlns:xlink="http://www.w3.org/1999/xlink"` +
	` xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0"` +
	` xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"`

func TestDrawStyles_Read(t *testing.T) {
	doc := `<office:document ` + drawNS + ` office:version="1.3"><office:styles>` +
		`<draw:gradient draw:name="g" draw:style="axial" draw:cx="20%" draw:start-color="#ff0000" draw:end-color="#0000ff" draw:start-intensity="50%" draw:angle="30deg" draw:border="10%">` +
		`<loext:gradient-stop svg:offset="0" loext:color-value="#000000"/><loext:gradient-stop svg:offset="0.5" loext:color-value="#808080"/><loext:gradient-stop svg:offset="1" loext:color-value="#ffffff"/></draw:gradient>` +
		`<draw:opacity draw:name="o" draw:start="80%" draw:end="20%"/>` +
		`<draw:hatch draw:name="h" draw:style="triple" draw:color="#00ff00" draw:distance="1mm" draw:rotation="45deg"/>` +
		`<draw:hatch draw:name="tenths" draw:style="single" draw:color="#00ff00" draw:distance="1mm" draw:rotation="3150"/>` +
		`<draw:marker draw:name="m" svg:viewBox="0 0 20 30" svg:d="M0 0"/>` +
		`<draw:stroke-dash draw:name="d" draw:style="round" draw:dots1="2" draw:dots1-length="150%" draw:dots2="1" draw:distance="50%"/>` +
		`<draw:fill-image draw:name="f" xlink:href="Pictures/a.png"/>` +
		`</office:styles></office:document>`
	p, err := Open(context.Background(), []byte(doc), Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := NewDrawStyles(nil, p)
	g := d.Gradients["g"]
	if g == nil || g.Style != "axial" || g.CX != 0.2 || g.CY != 0.5 || g.Start != (Color{R: 128}) || g.End != (Color{B: 255}) || g.Angle != 30 || g.Border != 0.1 || len(g.Stops) != 3 {
		t.Errorf("gradient = %+v", g)
	}
	if o := d.Opacities["o"]; o == nil || !slices.Equal(o.Fades, []FadeStop{{0, 0.8}, {1, 0.2}}) {
		t.Errorf("opacity = %+v", o)
	}
	if h := d.hatches["h"]; h == nil || h.Style != "triple" || h.Color != (Color{G: 255}) || math.Abs(h.Distance-72/25.4) > 1e-9 || h.Rotation != 45 {
		t.Errorf("hatch = %+v", h)
	}
	// A unitless rotation counts tenths of a degree, whatever the
	// document's version.
	if h := d.hatches["tenths"]; h == nil || h.Rotation != 315 {
		t.Errorf("hatch of a unitless rotation = %+v, want 315 degrees", h)
	}
	// A hatch the document lacks is LibreOffice's.
	if h := d.Hatch("H"); h.Color != ShapeStroke || h.Rotation != 0 || !(h.Distance > 0) || d.Hatch("h") != d.hatches["h"] {
		t.Errorf("hatch of no element = %+v", h)
	}
	if m := d.Markers["m"]; m == nil || m.D == "" {
		t.Errorf("marker = %+v", m)
	}
	if s := d.Dashes["d"]; s == nil || !s.Relative || s.Dots1 != 2 || s.Dots2 != 1 || s.Dots1Length != 1.5 || s.Distance != 0.5 {
		t.Errorf("dash = %+v", s)
	}
	if d.FillImages["f"] == nil {
		t.Error("no fill image")
	}
}

func TestDrawStyles_DashArray(t *testing.T) {
	const cm = 72 / 2.54
	tests := []struct {
		name  string
		dash  StrokeDash
		width float64
		want  []float64
	}{
		{
			"absolute",
			StrokeDash{Dots1: 1, Dots1Length: 0.5 * cm, Dots2: 1, Dots2Length: 0.1 * cm, Distance: 0.2 * cm},
			0.1 * cm,
			[]float64{0.5 * cm, 0.2 * cm, 0.1 * cm, 0.2 * cm},
		},
		{
			"relative",
			StrokeDash{Dots1: 2, Dots1Length: 2, Distance: 1, Relative: true},
			0.2 * cm,
			[]float64{0.4 * cm, 0.2 * cm, 0.4 * cm, 0.2 * cm},
		},
		{"zero lengths take the width", StrokeDash{Dots1: 1, Distance: 0.05 * cm}, 0.1 * cm, []float64{0.1 * cm, 0.05 * cm}},
		{"short absolute dashes widen", StrokeDash{Dots1: 1, Dots1Length: 0.1, Distance: 0.1}, 0, []float64{smallestDash, smallestDash}},
		{"hairline", StrokeDash{Dots1: 1, Distance: 1, Relative: true}, 0, []float64{smallestDash, smallestDash}},
		{"no dots", StrokeDash{Distance: 1}, 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := NewDrawStyles(nil, &Package{Flat: true})
			d.Dashes["d"] = &tt.dash
			got := d.DashArray("d", tt.width)
			if !slices.EqualFunc(got, tt.want, func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }) {
				t.Errorf("DashArray = %v, want %v", got, tt.want)
			}
			if d.DashArray("other", tt.width) != nil {
				t.Error("a dash the document lacks draws dots")
			}
		})
	}
}

func TestParseAngle(t *testing.T) {
	tests := []struct {
		in     string
		legacy bool
		want   float64
		ok     bool
	}{
		{"30deg", false, 30, true},
		{"30deg", true, 30, true},
		{"450", false, 90, true},
		{"450", true, 45, true},
		{"100grad", false, 90, true},
		{"-90deg", false, 270, true},
		{"1rad", false, 180 / math.Pi, true},
		{"x", false, 0, false},
	}
	for _, tt := range tests {
		got, ok := ParseAngle(tt.in, tt.legacy)
		if ok != tt.ok || math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("ParseAngle(%q, %v) = %v, %v, want %v, %v", tt.in, tt.legacy, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLegacyAngles(t *testing.T) {
	tests := []struct {
		version, generator string
		want               bool
	}{
		{"1.3", "LibreOffice/26.8", false},
		{"1.2", "LibreOffice/7.1.0.3$Linux", false},
		{"1.2", "LibreOffice/6.4.7.2$Windows", true},
		{"1.2", "OpenOffice/4.1.2$Win32", true},
		{"1.2", "LibreOfficeDev/6.4.0.0.alpha0$Linux_X86_64", true},
		{"1.2", "LibreOfficeDev/7.6.0.0.alpha0$Linux_X86_64", false},
		{"1.2", "", false},
		{"1.1", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		ver := ""
		if tt.version != "" {
			ver = ` office:version="` + tt.version + `"`
		}
		doc := `<office:document ` + drawNS + ver + `><office:meta><meta:generator>` + tt.generator + `</meta:generator></office:meta></office:document>`
		p, err := Open(context.Background(), []byte(doc), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := LegacyAngles(p); got != tt.want {
			t.Errorf("LegacyAngles(%q, %q) = %v, want %v", tt.version, tt.generator, got, tt.want)
		}
	}
}

// TestShapePadding checks that each stated side replaces the one given, none
// below zero, and that fo:padding replaces none.
func TestShapePadding(t *testing.T) {
	p := Props{attrs: map[string]string{"fo:padding": "9pt", "fo:padding-left": "4pt", "fo:padding-top": "-3pt"}}
	if got := ShapePadding(p, [4]float64{1, 2, 3, 5}); got != [4]float64{0, 2, 3, 4} {
		t.Errorf("padding = %v, want 0, 2, 3 and 4", got)
	}
}

// TestOverflowBefore checks the side a line longer than its shape runs past, by
// the alignment of the shape's own text.
func TestOverflowBefore(t *testing.T) {
	for _, tt := range []struct {
		align    string
		absolute bool
		want     float64
	}{{"", true, 0}, {"start", true, 0}, {"justify", false, 0}, {"center", false, 0.5}, {"right", false, 1}, {"end", true, 1}, {"end", false, 0}} {
		if got := OverflowBefore(tt.align, tt.absolute); got != tt.want {
			t.Errorf("%q, absolute %v: %v, want %v", tt.align, tt.absolute, got, tt.want)
		}
	}
}
