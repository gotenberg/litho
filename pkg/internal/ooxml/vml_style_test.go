package ooxml

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// vmlNamespaces declares the namespaces the VML of these tests uses.
const vmlNamespaces = `xmlns:w="` + NSW + `" xmlns:v="` + NSV + `" xmlns:o="` + NSO + `" xmlns:r="` + NSR + `"`

// TestVMLShapeStyle locks the fill and stroke of a VML shape, which takes
// what it leaves unsaid from its shape type (ECMA-376 Part 4, 14.1.2.20).
func TestVMLShapeStyle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		xml, typ     string
		fill, stroke bool
		width        float64
	}{
		{"defaults", `<v:rect/>`, "", true, true, 0.75},
		{"none", `<v:rect filled="f" stroked="false"/>`, "", false, false, 0},
		{"colour none", `<v:rect fillcolor="none"><v:fill type="frame"/></v:rect>`, "", false, true, 0.75},
		{"children off", `<v:rect><v:fill on="f"/><v:stroke on="f"/></v:rect>`, "", false, false, 0.75},
		{"weight", `<v:rect strokeweight="2pt" strokecolor="red"/>`, "", true, true, 2},
		{"type off", `<v:shape/>`, `<v:shapetype filled="f" stroked="f"/>`, false, false, 0},
		{"shape over type", `<v:shape filled="t"/>`, `<v:shapetype filled="f" strokeweight="3pt"/>`, true, true, 3},
		{"picture without a type", `<v:shape><v:imagedata/></v:shape>`, "", false, false, 0},
		{"filled picture without a type", `<v:shape filled="t"><v:imagedata/></v:shape>`, "", true, false, 0},
		{"type child", `<v:shape/>`, `<v:shapetype><v:stroke on="f"/></v:shapetype>`, true, false, 0},
	} {
		root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`>`+tc.xml+tc.typ+`</w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		var typ *Element
		if tc.typ != "" {
			typ = root.Kids()[1]
		}
		ss := VMLShapeStyle(shape.NewDashes(nil), root.Kids()[0], typ)
		if (ss.Fill != nil) != tc.fill || (ss.Line != nil) != tc.stroke || (tc.stroke && ss.LineWidth != tc.width) {
			t.Errorf("%s: fill %v stroke %v width %v", tc.name, ss.Fill, ss.Line, ss.LineWidth)
		}
	}
}

// TestVMLStroke reads a v:stroke's dash style, named or custom, its
// arrowheads and their sizes, its cap and join (ECMA-376 Part 4,
// 19.1.2.21) as the DrawingML line properties they stand for.
func TestVMLStroke(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, xml  string
		dash       string
		cust       []float64
		head, tail shape.Arrowhead
		cap        typeset.LineCap
		join       typeset.LineJoin
	}{
		{name: "plain", xml: `<v:stroke/>`},
		{name: "solid", xml: `<v:stroke dashstyle="solid"/>`},
		{name: "named", xml: `<v:stroke dashstyle="longDashDot"/>`, dash: "lgDashDot"},
		{name: "short", xml: `<v:stroke dashstyle="shortdot"/>`, dash: "sysDot"},
		{name: "custom", xml: `<v:stroke dashstyle="3 1"/>`, cust: []float64{3 * vmlPixel, vmlPixel}},
		{name: "odd custom", xml: `<v:stroke dashstyle="2"/>`, cust: []float64{2 * vmlPixel, 2 * vmlPixel}},
		{name: "custom with no length", xml: `<v:stroke dashstyle="3 wide"/>`},
		{name: "arrows", xml: `<v:stroke startarrow="oval" endarrow="block" endarrowwidth="narrow" endarrowlength="long"/>`,
			head: shape.Arrowhead{Kind: shape.ArrowOval}, tail: shape.Arrowhead{Kind: shape.ArrowTriangle, Width: shape.ArrowSmall, Length: shape.ArrowLarge}},
		{name: "classic open", xml: `<v:stroke startarrow="classic" startarrowwidth="wide" endarrow="open"/>`,
			head: shape.Arrowhead{Kind: shape.ArrowStealth, Width: shape.ArrowLarge}, tail: shape.Arrowhead{Kind: shape.ArrowOpen}},
		{name: "cap join", xml: `<v:stroke endcap="round" joinstyle="bevel"/>`, cap: typeset.RoundCap, join: typeset.BevelJoin},
	} {
		root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`><v:line>`+tc.xml+`</v:line></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		ss := VMLShapeStyle(shape.NewDashes(nil), root.Kids()[0], nil)
		if ss.Dash != tc.dash || fmt.Sprint(ss.CustDash) != fmt.Sprint(tc.cust) || ss.Head != tc.head || ss.Tail != tc.tail || ss.Cap != tc.cap || ss.Join != tc.join {
			t.Errorf("%s: dash %q %v head %+v tail %+v cap %v join %v", tc.name, ss.Dash, ss.CustDash, ss.Head, ss.Tail, ss.Cap, ss.Join)
		}
	}
}

// TestVMLGradient_Colors checks that a VML gradient's colors list replaces
// its two ends, each stop at one less its position, stops that share a
// position kept in their order along the gradient, entries that do not
// read left out, that a list of fewer than two stops leaves the ends, and
// that a focus puts color2 at its place between the fill colour's ends.
func TestVMLGradient_Colors(t *testing.T) {
	t.Parallel()
	purple := typeset.Color{R: 0x94 / 255.0, B: 0xed / 255.0, A: 0.5}
	for _, tc := range []struct {
		name, attrs string
		want        []typeset.ColorStop
	}{
		{"ends", `color2="red"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"list", `colors="0 #0000ff;32768f yellow;1 red"`, []typeset.ColorStop{
			{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{R: 1, G: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{B: 1, A: 0.5}},
		}},
		{"hard edge", `colors="0 red;.5 red;.5 #0000ff;1 #0000ff"`, []typeset.ColorStop{
			{Offset: 0, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}},
		}},
		{"unreadable entries", `color2="red" colors="x red;0 nocolor;1"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"focus 100%", `color2="red" focus="100%"`, []typeset.ColorStop{{Offset: 0, Color: purple}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}}}},
		{"focus 50%", `color2="red" focus="50%"`, []typeset.ColorStop{{Offset: 0, Color: purple}, {Offset: 0.5, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"negative angle", `angle="-90" color2="red"`, []typeset.ColorStop{{Offset: 0, Color: purple}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}}}},
		{"negative angle, focus 50%", `angle="-90" color2="red" focus="50%"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 0.5, Color: purple}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}}}},
		{"negative angle, focus 100%", `angle="-90" color2="red" focus="100%"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"list, focus 100%", `colors="0 #0000ff;.25 yellow;1 red" focus="100%"`, []typeset.ColorStop{
			{Offset: 0, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 0.25, Color: typeset.Color{R: 1, G: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}},
		}},
		{"list, focus 50%", `colors="0 #0000ff;.5 yellow;1 red" focus="50%"`, []typeset.ColorStop{
			{Offset: 0, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 0.25, Color: typeset.Color{R: 1, G: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{R: 1, A: 0.5}},
			{Offset: 0.75, Color: typeset.Color{R: 1, G: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{B: 1, A: 0.5}},
		}},
		{"negative focus", `color2="red" focus="-50%"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
	} {
		root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`><v:fill type="gradient" o:opacity2=".5" `+tc.attrs+`/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		g := vmlGradient(root.Kids()[0], css.Color{R: 0x94 / 255.0, B: 0xed / 255.0, A: 0.5})
		if g == nil || !slices.Equal(g.Stops, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, g, tc.want)
		}
	}
}

// TestVMLGradient_Angle turns the gradient of a v:fill counter-clockwise from
// the top of its shape, as Word writes a DrawingML direction in VML.
func TestVMLGradient_Angle(t *testing.T) {
	t.Parallel()
	for angle, want := range map[string]float64{
		"": 90, "45": 45, "90": 0, "135": -45, "180": -90, "225": -135, "270": -180, "315": -225, "-45": 135, "-90": 180, "-135": 225,
	} {
		root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`><v:fill type="gradient" color2="red" angle="`+angle+`"/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		if g := vmlGradient(root.Kids()[0], css.Color{A: 1}); g == nil || g.Angle != want || !g.Scaled {
			t.Errorf("angle %q: %+v, want %v degrees, scaled", angle, g, want)
		}
	}
}

// TestVMLGradient_Radial checks a gradient along rectangles: the point its
// focusposition gives, the fill colour there under focus 100%, and an opacity
// that runs from the fill's to color2's, opaque unless o:opacity2 says.
func TestVMLGradient_Radial(t *testing.T) {
	t.Parallel()
	blue := func(a float64) typeset.Color { return typeset.Color{B: 1, A: a} }
	red := func(a float64) typeset.Color { return typeset.Color{R: 1, A: a} }
	for _, tc := range []struct {
		attrs string
		off   [2]float64
		want  []typeset.ColorStop
	}{
		{`color2="red" focus="100%" focusposition=",1" focussize=""`, [2]float64{-1, 1}, []typeset.ColorStop{{Offset: 0, Color: blue(0)}, {Offset: 1, Color: red(1)}}},
		{`color2="red" focusposition=".5,.5" o:opacity2="32768f"`, [2]float64{0, 0}, []typeset.ColorStop{{Offset: 0, Color: red(0.5)}, {Offset: 1, Color: blue(0)}}},
		{`colors="0 #0000ff;.5 red;1 red" focus="100%"`, [2]float64{-1, -1}, []typeset.ColorStop{{Offset: 0, Color: blue(0)}, {Offset: 0.5, Color: red(0.5)}, {Offset: 1, Color: red(1)}}},
	} {
		root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`><v:fill type="gradientRadial" `+tc.attrs+`/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		g := vmlGradient(root.Kids()[0], css.Color{B: 1})
		if g == nil || !g.Rect || g.Off != tc.off || !slices.Equal(g.Stops, tc.want) {
			t.Errorf("%s: %+v, want %v from %v", tc.attrs, g, tc.want, tc.off)
		}
	}
}

// TestVMLPictureFill reads a frame or tile fill naming a picture as a
// picture fill faded to the fill's opacity, and no other fill as one.
func TestVMLPictureFill(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 0.5}
	for _, tc := range []struct {
		attrs string
		want  *BlipFill
	}{
		{`type="frame" r:id="rIda"`, &BlipFill{Embed: "rIda", ScaleX: 1, ScaleY: 1, Fade: 0.5, Under: red}},
		{`type="tile" o:relid="rIdb"`, &BlipFill{Embed: "rIdb", Tile: true, ScaleX: 1, ScaleY: 1, Fade: 0.5, Under: red}},
		{`type="frame"`, nil},
		{`type="gradient" r:id="rIda"`, nil},
	} {
		root, err := Parse(t.Context(), []byte(`<w:pict `+vmlNamespaces+`><v:fill `+tc.attrs+`/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := vmlPictureFill(root.Kids()[0], red)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.attrs, got, tc.want)
		}
	}
}
