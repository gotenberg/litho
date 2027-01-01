package odp

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// styledRect returns a document of one rectangle in the automatic
// graphic style of the graphic properties props, over office:styles
// holding drawing styles; its parent, a common style setting nothing,
// keeps the built-in "standard" style out.
func styledRect(drawStyles, props string) flat {
	return flat{
		styles: drawStyles + `<style:style style:name="base" style:family="graphic"/>`,
		auto:   `<style:style style:name="s" style:family="graphic" style:parent-style-name="base"><style:graphic-properties ` + props + `/></style:style>`,
		body:   page(`<draw:rect draw:style-name="s" svg:width="5cm" svg:height="5cm"/>`),
	}
}

func TestRead_Fill(t *testing.T) {
	red, blue := css.Color{R: 1, A: 1}, css.Color{B: 1, A: 1}
	grads := `<draw:opacity draw:name="fade" draw:style="linear" draw:start="100%" draw:end="50%"/><draw:gradient draw:name="lin" draw:style="linear" draw:start-color="#ff0000" draw:end-color="#0000ff" draw:angle="90deg" draw:border="40%"/>` +
		`<draw:gradient draw:name="ax" draw:style="axial" draw:start-color="#ff0000" draw:end-color="#0000ff" draw:angle="0deg" draw:border="50%"/>` +
		`<draw:gradient draw:name="rad" draw:style="radial" draw:cx="25%" draw:cy="75%" draw:start-color="#ff0000" draw:end-color="#0000ff" draw:border="50%"/>` +
		`<draw:gradient draw:name="int" draw:style="linear" draw:start-color="#ff0000" draw:end-color="#0000ff" draw:start-intensity="50%"/>` +
		`<draw:hatch draw:name="h" draw:style="double" draw:color="#000000" draw:distance="0.1cm" draw:rotation="45deg"/>` +
		`<draw:fill-image draw:name="img"><office:binary-data>iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==</office:binary-data></draw:fill-image>`
	tests := []struct {
		name, props string
		want        slides.Fill
	}{
		{"pool default", ``, slides.Fill{Kind: slides.FillSolid, Color: odf.ShapeFill.CSS()}},
		{"none", `draw:fill="none"`, slides.Fill{}},
		{"solid with opacity", `draw:fill="solid" draw:fill-color="#ff0000" draw:opacity="25%"`, slides.Fill{Kind: slides.FillSolid, Color: css.Color{R: 1, A: 0.25}}},
		{"opacity gradient beside 50%", `draw:fill="solid" draw:fill-color="#ff0000" draw:opacity="50%" draw:opacity-name="fade"`, slides.Fill{Kind: slides.FillSolid, Color: css.Color{R: 1, A: 0.5}}},
		// Measured on the pinned LibreOffice: a linear gradient at 90
		// degrees runs left to right, its border in the start colour.
		{"linear", `draw:fill="gradient" draw:fill-gradient-name="lin"`, slides.Fill{Kind: slides.FillGradient, Gradient: &slides.Gradient{
			CenterX: 0.5, CenterY: 0.5, Stops: []typeset.ColorStop{{Offset: 0, Color: typeset.Color(red)}, {Offset: 0.4, Color: typeset.Color(red)}, {Offset: 1, Color: typeset.Color(blue)}},
		}}},
		// An axial gradient puts the start colour in the middle and its
		// border in the end colour at both edges.
		{"axial", `draw:fill="gradient" draw:fill-gradient-name="ax"`, slides.Fill{Kind: slides.FillGradient, Gradient: &slides.Gradient{
			Angle: 90, CenterX: 0.5, CenterY: 0.5,
			Stops: []typeset.ColorStop{{Offset: 0, Color: typeset.Color(blue)}, {Offset: 0.25, Color: typeset.Color(blue)}, {Offset: 0.5, Color: typeset.Color(red)}, {Offset: 0.75, Color: typeset.Color(blue)}, {Offset: 1, Color: typeset.Color(blue)}},
		}}},
		// A radial gradient has the end colour at the centre, its border
		// in the start colour outside.
		{"radial", `draw:fill="gradient" draw:fill-gradient-name="rad"`, slides.Fill{Kind: slides.FillGradient, Gradient: &slides.Gradient{
			Radial: true, Circle: true, Tile: [4]float64{-0.25, 0.25, 0.25, -0.25}, CenterX: 0.5, CenterY: 0.5,
			Stops: []typeset.ColorStop{{Offset: 0, Color: typeset.Color(blue)}, {Offset: 0.5, Color: typeset.Color(red)}, {Offset: 1, Color: typeset.Color(red)}},
		}}},
		{"intensity", `draw:fill="gradient" draw:fill-gradient-name="int"`, slides.Fill{Kind: slides.FillGradient, Gradient: &slides.Gradient{
			Angle: 90, CenterX: 0.5, CenterY: 0.5,
			Stops: []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 128.0 / 255, A: 1}}, {Offset: 1, Color: typeset.Color(blue)}},
		}}},
		{
			"hatch", `draw:fill="hatch" draw:fill-hatch-name="h" draw:fill-hatch-solid="true" draw:fill-color="#ffffff"`,
			slides.Fill{Kind: slides.FillPattern, Hatch: &office.Hatch{Style: office.HatchDouble, Distance: cm(0.1), Angle: 45, Color: typeset.Black}, Color: css.Color{A: 1}, Background: css.Color{R: 1, G: 1, B: 1, A: 1}},
		},
	}
	t.Run("standard", func(t *testing.T) {
		s := firstShape(t, flat{body: page(`<draw:rect svg:width="1cm" svg:height="1cm"/>`)})
		green := css.Color{R: 0x18 / 255.0, G: 0xa3 / 255.0, B: 0x03 / 255.0, A: 1}
		if s.Fill.Kind != slides.FillSolid || s.Fill.Color != green || !near(s.Line.Width, cm(0.106)) {
			t.Errorf("a shape of no style = %+v, want the built-in standard style's", s)
		}
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := firstShape(t, styledRect(grads, tt.props)).Fill
			if got.Kind != tt.want.Kind || got.Color != tt.want.Color || got.Background != tt.want.Background || got.Pattern != tt.want.Pattern {
				t.Fatalf("fill = %+v, want %+v", got, tt.want)
			}
			if g, w := got.Hatch, tt.want.Hatch; (g == nil) != (w == nil) || g != nil && (g.Style != w.Style || !near(g.Distance, w.Distance) || g.Angle != w.Angle || g.Color != w.Color) {
				t.Errorf("hatch = %+v, want %+v", g, w)
			}
			if tt.want.Gradient != nil {
				g, w := got.Gradient, tt.want.Gradient
				if g.Angle != w.Angle || g.Radial != w.Radial || g.Circle != w.Circle || g.Tile != w.Tile || !near(g.CenterX, w.CenterX) || !near(g.CenterY, w.CenterY) || !slices.EqualFunc(g.Stops, w.Stops, func(a, b typeset.ColorStop) bool {
					return near(a.Offset, b.Offset) && a.Color == b.Color
				}) {
					t.Errorf("gradient = %+v, want %+v", *g, *w)
				}
			}
		})
	}
	t.Run("opacity gradient", func(t *testing.T) {
		for kind, props := range map[slides.FillKind]string{
			slides.FillSolid:    `draw:fill="solid" draw:fill-color="#ff0000"`,
			slides.FillGradient: `draw:fill="gradient" draw:fill-gradient-name="lin"`,
			slides.FillPattern:  `draw:fill="hatch" draw:fill-hatch-name="h"`,
			slides.FillPicture:  `draw:fill="bitmap" draw:fill-image-name="img"`,
		} {
			f := firstShape(t, styledRect(grads, props+` draw:opacity-name="fade"`)).Fill
			if f.Kind != kind || f.Fade == nil || f.Fade.Angle != 90 || !slices.Equal(f.Fade.Stops, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{A: 1}}, {Offset: 1, Color: typeset.Color{A: 0.5}}}) {
				t.Errorf("%s: fill = %+v, want it under the opacity gradient", props, f)
			}
		}
		if f := firstShape(t, styledRect(grads, `draw:fill="none" draw:opacity-name="fade"`)).Fill; f.Kind != slides.FillNone || f.Fade != nil {
			t.Errorf("no fill = %+v", f)
		}
	})
	t.Run("bitmap once", func(t *testing.T) {
		got := firstShape(t, styledRect(grads, `draw:fill="bitmap" draw:fill-image-name="img" style:repeat="no-repeat" draw:fill-image-width="2cm" draw:fill-image-height="1cm" draw:fill-image-ref-point="top-left"`)).Fill
		if got.Kind != slides.FillPicture || got.Tile || got.Picture == nil || got.Picture.Vector == nil {
			t.Fatalf("fill = %+v", got)
		}
		frags := got.Picture.Vector(context.Background(), typeset.Rect{X: 10, Y: 20, Width: 300, Height: 200})
		g, ok := frags[0].(*typeset.Group)
		if !ok || len(g.Content) != 1 {
			t.Fatalf("fragments = %+v", frags)
		}
		if img, ok := g.Content[0].(*typeset.Image); !ok || !nearRect(img.Rect, typeset.Rect{X: 10, Y: 20, Width: cm(2), Height: cm(1)}) {
			t.Errorf("picture placed at %+v", g.Content[0])
		}
	})
	t.Run("bitmap", func(t *testing.T) {
		got := firstShape(t, styledRect(grads, `draw:fill="bitmap" draw:fill-image-name="img" style:repeat="stretch"`)).Fill
		if got.Kind != slides.FillPicture || got.Picture == nil || got.Tile {
			t.Errorf("fill = %+v", got)
		}
	})
}

func TestRead_Line(t *testing.T) {
	dashes := `<draw:stroke-dash draw:name="d1" draw:style="rect" draw:dots1="1" draw:dots1-length="0.5cm" draw:dots2="1" draw:dots2-length="0.1cm" draw:distance="0.2cm"/>` +
		`<draw:stroke-dash draw:name="d2" draw:style="rect" draw:dots1="2" draw:dots1-length="200%" draw:distance="100%"/>` +
		`<draw:stroke-dash draw:name="dot" draw:style="round" draw:dots1="1" draw:distance="0.05cm"/>`
	tests := []struct {
		name, props string
		want        slides.Line
	}{
		{"none", `draw:stroke="none"`, slides.Line{}},
		{"pool default hairline", ``, slides.Line{Width: hairline, Hairline: true, Color: odf.ShapeStroke.CSS()}},
		{
			"solid", `draw:stroke="solid" svg:stroke-width="0.1cm" svg:stroke-color="#ff0000" svg:stroke-linecap="square" draw:stroke-linejoin="miter"`,
			slides.Line{Width: cm(0.1), Color: css.Color{R: 1, A: 1}, Cap: slides.CapSquare, Join: slides.JoinMiter},
		},
		// Measured on the pinned LibreOffice: d1 at 0.1 cm prints the dash
		// array [14.173 5.669 2.835 5.669], d2 at 0.2 cm [11.338 5.669
		// 11.338 5.669].
		{
			"absolute dash", `draw:stroke="dash" draw:stroke-dash="d1" svg:stroke-width="0.1cm" svg:stroke-color="#000000"`,
			slides.Line{Width: cm(0.1), Color: css.Color{A: 1}, Dash: []float64{cm(0.5), cm(0.2), cm(0.1), cm(0.2)}},
		},
		{
			"relative dash", `draw:stroke="dash" draw:stroke-dash="d2" svg:stroke-width="0.2cm" svg:stroke-color="#000000"`,
			slides.Line{Width: cm(0.2), Color: css.Color{A: 1}, Dash: []float64{cm(0.4), cm(0.2), cm(0.4), cm(0.2)}},
		},
		{
			"dots", `draw:stroke="dash" draw:stroke-dash="dot" svg:stroke-width="0.1cm" svg:stroke-color="#000000"`,
			slides.Line{Width: cm(0.1), Color: css.Color{A: 1}, Dash: []float64{cm(0.1), cm(0.05)}, Cap: slides.CapRound},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := firstShape(t, styledRect(dashes, tt.props)).Line
			w := tt.want
			if !near(got.Width, w.Width) || got.Hairline != w.Hairline || got.Color != w.Color || !nearAll(got.Dash, w.Dash) || got.Cap != w.Cap || got.Join != w.Join || got.Head != w.Head || got.Tail != w.Tail {
				t.Errorf("line = %+v, want %+v", got, w)
			}
		})
	}
}

// TestRead_LineEnds checks that a line takes its ends from the document's
// markers: their widths, stated or not, and none for an undefined one.
func TestRead_LineEnds(t *testing.T) {
	const markers = `<draw:marker draw:name="Arrow" svg:viewBox="0 0 20 30" svg:d="M10 0l-10 30h20z"/>`
	got := firstShape(t, styledRect(markers, `draw:stroke="solid" draw:marker-start="Arrow" draw:marker-start-width="0.6cm" draw:marker-end="Arrow"`)).Line
	if h, e := got.Head.Outline, got.Tail.Outline; h == nil || e == nil || !near(h.Width, cm(0.6)) || !near(h.Length, cm(0.9)) || !near(e.Width, cm(0.2)) {
		t.Errorf("line ends %+v and %+v", h, e)
	}
	if got := firstShape(t, styledRect(markers, `draw:stroke="solid" draw:marker-start="Gone"`)).Line; got.Head != (slides.Arrow{}) {
		t.Errorf("an undefined marker draws %+v", got.Head)
	}
}

// TestRead_BoxAnchored checks that the text of a rectangle, an ellipse and a
// polygon runs on in the shape's box, as that of a connector, and that of a
// line along it.
func TestRead_BoxAnchored(t *testing.T) {
	const own = `svg:width="3cm" svg:height="4cm"`
	const ends = `svg:x1="4cm" svg:y1="5cm" svg:x2="1cm" svg:y2="1cm"`
	for _, tt := range []struct {
		shape, props   string
		wrap, anchored bool
		rotation       float64
	}{
		{"rect " + own, "", false, true, 0},
		{"ellipse " + own, "", false, true, 0},
		{"ellipse " + own, `draw:fit-to-contour="true" fo:wrap-option="no-wrap"`, true, false, 0},
		{`polygon svg:viewBox="0 0 1 1" draw:points="0,0 1,0 1,1" ` + own, "", false, true, 0},
		{"rect " + own, `draw:fit-to-size="shrink-to-fit" fo:wrap-option="no-wrap" draw:auto-grow-height="true"`, true, true, 0},
		{"custom-shape " + own, "", true, false, 0},
		{"caption " + own, "", true, false, 0},
		{"line " + ends, `fo:padding-top="0.1cm" fo:padding-bottom="0.2cm"`, false, true, -126.87},
		{"connector draw:type=\"line\" " + ends, "", false, true, 0},
	} {
		name, _, _ := strings.Cut(tt.shape, " ")
		s := firstShape(t, flat{
			auto: `<style:style style:name="s" style:family="graphic"><style:graphic-properties ` + tt.props + `/></style:style>`,
			body: page(`<draw:` + tt.shape + ` draw:style-name="s"><text:p>x</text:p></draw:` + name + `>`),
		})
		if tb := s.Text; tb.Wrap != tt.wrap || tb.BoxAnchored != tt.anchored || tb.Rotation != 0 || s.FlipH || s.FlipV || math.Abs(s.Rotation-tt.rotation) > 0.01 {
			t.Errorf("%s: wraps %v, box anchored %v, text turned %g, turned %g, mirrored %v and %v", tt.shape, tb.Wrap, tb.BoxAnchored, tb.Rotation, s.Rotation, s.FlipH, s.FlipV)
		}
		if name == "line" && (!near(s.Text.Insets[0], -cm(0.2)) || !near(s.Text.Insets[2], -cm(0.1))) {
			t.Errorf("the insets of a line's text are %v", s.Text.Insets)
		}
		if name == "line" && (!near(s.Box.Width, cm(5)) || s.Box.Height != 0 || !near(s.Box.X, 0) || !near(s.Box.Y, cm(3))) {
			t.Errorf("a line of text stands in %+v", s.Box)
		}
	}
}

// TestRead_WritingMode checks which of its styles turns a shape's text: a
// tb-rl in the paragraph properties of its own automatic style, over what its
// graphic ones say, but not in those of a common or a paragraph style.
func TestRead_WritingMode(t *testing.T) {
	style := func(name, parent, graphic, para string) string {
		return `<style:style style:name="` + name + `" style:family="graphic" style:parent-style-name="` + parent + `"><style:graphic-properties ` + graphic + `/><style:paragraph-properties ` + para + `/></style:style>`
	}
	const down, across = `style:writing-mode="tb-rl"`, `style:writing-mode="lr-tb"`
	for _, tt := range []struct {
		name, common, graphic, para string
		want                        css.WritingMode
	}{
		{"own", "", "", down, css.VerticalRL},
		{"own over a graphic lr-tb", "", across, down, css.VerticalRL},
		{"own over a turned one", "", `loext:writing-mode="bt-lr"`, down, css.VerticalRL},
		{"own lr-tb over a graphic one", "", down, across, css.HorizontalTB},
		{"a turned one over lr-tb", "", `loext:writing-mode="bt-lr"`, across, css.SidewaysLR},
		{"graphic alone", "", down, "", css.VerticalRL},
		{"common", down, "", "", css.HorizontalTB},
	} {
		s := firstShape(t, flat{
			styles: style("base", "", "", tt.common),
			auto:   style("s", "base", tt.graphic, tt.para) + `<style:style style:name="P" style:family="paragraph"><style:paragraph-properties style:writing-mode="tb-rl"/></style:style>`,
			body:   page(`<draw:rect draw:style-name="s" svg:width="5cm" svg:height="5cm"><text:p text:style-name="P">x</text:p></draw:rect>`),
		})
		if s.Text.Vertical != tt.want {
			t.Errorf("%s: writing mode %v, want %v", tt.name, s.Text.Vertical, tt.want)
		}
	}
}

func TestRead_TextBodyProps(t *testing.T) {
	// columns ends the graphic properties with a child of theirs.
	const columns = `><style:columns fo:column-count="2" fo:column-gap="0.5cm"><style:column style:rel-width="1*"/><style:column style:rel-width="3*"/></style:columns`
	tests := []struct {
		name, props string
		shape       string
		want        slides.TextBody
	}{
		{"frame defaults", ``, "frame", slides.TextBody{Wrap: true, SizeAcross: true}},
		{"padding of all sides", `fo:padding="0.4cm" fo:padding-top="0.1cm"`, "frame", slides.TextBody{Insets: [4]float64{0: cm(0.1)}, Wrap: true, SizeAcross: true}},
		{
			"frame", `fo:padding-top="0.1cm" fo:padding-right="0.1cm" fo:padding-bottom="0.1cm" fo:padding-left="0.2cm" draw:textarea-vertical-align="bottom" draw:auto-grow-height="false" style:shrink-to-fit="true" style:writing-mode="tb-rl"` + columns, "frame",
			slides.TextBody{Insets: [4]float64{cm(0.2), cm(0.1), cm(0.1), cm(0.1)}, HorizontalAnchor: slides.HorizontalEnd, Wrap: true, Autofit: slides.AutofitShrink, Columns: 2, ColumnGap: cm(0.5), Vertical: css.VerticalRL},
		},
		{
			"vertical text area", `fo:padding-top="0.1cm" fo:padding-right="0.2cm" fo:padding-bottom="0.3cm" fo:padding-left="0.4cm" draw:textarea-horizontal-align="left" draw:textarea-vertical-align="middle" style:writing-mode="tb-rl"`, "frame",
			slides.TextBody{Insets: [4]float64{cm(0.4), cm(0.1), cm(0.2), cm(0.3)}, Anchor: slides.AnchorBottom, HorizontalAnchor: slides.HorizontalCenter, SizeAlong: true, Vertical: css.VerticalRL},
		},
		{"shape in columns", `fo:wrap-option="wrap"` + columns, "shape", slides.TextBody{Wrap: true, SizeAcross: true, SizeDown: true, Columns: 2, ColumnGap: cm(0.5)}},
		{"more columns than Impress sets", `fo:wrap-option="wrap"` + strings.Replace(columns, `"2"`, `"2000000000"`, 1), "shape", slides.TextBody{Wrap: true, SizeAcross: true, SizeDown: true, Columns: 16, ColumnGap: cm(0.5)}},
		{"no columns of unwrapped lines", `fo:wrap-option="no-wrap" draw:auto-grow-height="false"` + columns, "shape", slides.TextBody{SizeDown: true}},
		{"no columns of a rectangle", `fo:wrap-option="wrap"` + columns, "rect", slides.TextBody{}},
		{"a rectangle's shrinking columns", `draw:fit-to-size="shrink-to-fit"` + columns, "rect", slides.TextBody{Wrap: true, Autofit: slides.AutofitShrink, Columns: 2, ColumnGap: cm(0.5)}},
		{"no columns of stretched text", `draw:fit-to-size="true"` + columns, "frame", slides.TextBody{Wrap: true, Autofit: slides.AutofitStretch}},
		{"left", `draw:textarea-horizontal-align="left"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true, HorizontalAnchor: slides.HorizontalLeft}},
		{"justify", `draw:textarea-horizontal-align="justify"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true}},
		{"vertical, top", `draw:textarea-vertical-align="top" style:writing-mode="tb-rl"`, "frame", slides.TextBody{SizeAlong: true, HorizontalAnchor: slides.HorizontalLeft, Vertical: css.VerticalRL}},
		{"vertical, justify", `draw:textarea-vertical-align="justify" style:writing-mode="tb-rl"`, "frame", slides.TextBody{SizeAlong: true, Vertical: css.VerticalRL}},
		{"bottom to top", `style:writing-mode="bt-lr"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true, Vertical: css.SidewaysLR}},
		{"LibreOffice's writing mode over the style's", `style:writing-mode="lr-tb" loext:writing-mode="tb-rl90"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true, Vertical: css.SidewaysRL}},
		{"shape no wrap", `fo:wrap-option="no-wrap" draw:textarea-vertical-align="middle"`, "shape", slides.TextBody{Anchor: slides.AnchorMiddle, SizeAlong: true, SizeAcross: true, SizeDown: true}},
		{"shape grows", `draw:auto-grow-height="true" fo:wrap-option="wrap"`, "shape", slides.TextBody{Wrap: true, SizeAcross: true, SizeDown: true}},
		{"clip", `loext:overflow-behavior="clip"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true, Clip: true}},
		{"stretched", `draw:fit-to-size="true" draw:textarea-horizontal-align="center"`, "frame", slides.TextBody{Wrap: true, Autofit: slides.AutofitStretch, HorizontalAnchor: slides.HorizontalCenter}},
		{"stretched in both directions", `draw:fit-to-size="all" draw:textarea-horizontal-align="right"`, "shape", slides.TextBody{Autofit: slides.AutofitStretch, HorizontalAnchor: slides.HorizontalEnd, SizeDown: true}},
		{"shrinking wins", `draw:auto-grow-height="false" draw:fit-to-size="true" style:shrink-to-fit="true" draw:textarea-horizontal-align="justify"`, "frame", slides.TextBody{Wrap: true, Autofit: slides.AutofitShrink}},
		{"growing frame never shrinks", `style:shrink-to-fit="true"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true}},
		{"growing shape never shrinks", `draw:auto-grow-height="true" draw:fit-to-size="shrink-to-fit"`, "shape", slides.TextBody{SizeAlong: true, SizeAcross: true, SizeDown: true}},
		{"shape of its size", `draw:auto-grow-height="false" draw:auto-grow-width="true" fo:wrap-option="no-wrap"`, "shape", slides.TextBody{SizeDown: true}},
		{"empty shape", `draw:auto-grow-height="true"`, "empty", slides.TextBody{}},
		{"frame grows along", `draw:auto-grow-width="true" fo:wrap-option="wrap"`, "frame", slides.TextBody{SizeAlong: true, SizeAcross: true}},
		{"frame of its size", `draw:auto-grow-height="false" fo:wrap-option="no-wrap"`, "frame", slides.TextBody{Wrap: true}},
		{"stretched frame grows nowhere", `draw:fit-to-size="true" draw:auto-grow-width="true" draw:auto-grow-height="true"`, "frame", slides.TextBody{Wrap: true, Autofit: slides.AutofitStretch}},
		{"vertical frame grows left", `draw:auto-grow-width="true" draw:auto-grow-height="false" style:writing-mode="tb-rl"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true, Vertical: css.VerticalRL}},
		{"caption", ``, "caption", slides.TextBody{Wrap: true, SizeAcross: true}},
		{"rectangle", `draw:auto-grow-height="true" draw:auto-grow-width="true"`, "rect", slides.TextBody{}},
		{"rectangle shrinks its text", `draw:auto-grow-height="true" draw:fit-to-size="shrink-to-fit"`, "rect", slides.TextBody{Wrap: true, Autofit: slides.AutofitShrink}},
		{"clip in the style namespace", `style:overflow-behavior="clip"`, "frame", slides.TextBody{Wrap: true, SizeAcross: true, Clip: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `<draw:frame draw:style-name="s" svg:width="5cm" svg:height="2cm"><draw:text-box><text:p>x</text:p></draw:text-box></draw:frame>`
			switch tt.shape {
			case "caption", "rect":
				body = `<draw:` + tt.shape + ` draw:style-name="s" svg:width="5cm" svg:height="2cm"><text:p>x</text:p></draw:` + tt.shape + `>`
			case "empty":
				body = `<draw:custom-shape draw:style-name="s" svg:width="5cm" svg:height="2cm"><text:p/><draw:enhanced-geometry draw:type="ellipse"/></draw:custom-shape>`
			case "shape":
				body = `<draw:custom-shape draw:style-name="s" svg:width="5cm" svg:height="2cm"><text:p>x</text:p><draw:enhanced-geometry draw:type="ellipse"/></draw:custom-shape>`
			}
			// An automatic style with a parent of its own takes no
			// built-in "standard", whose padding would show here.
			f := flat{
				styles: `<style:style style:name="base" style:family="graphic"/>`,
				auto:   `<style:style style:name="s" style:family="graphic" style:parent-style-name="base"><style:graphic-properties ` + tt.props + `></style:graphic-properties></style:style>`,
				body:   page(body),
			}
			tb := firstShape(t, f).Text
			w := tt.want
			if tb == nil || !tb.AnchoredOverflow || !nearAll(tb.Insets[:], w.Insets[:]) || tb.Anchor != w.Anchor || tb.Wrap != w.Wrap || tb.Autofit != w.Autofit ||
				tb.SizeAlong != w.SizeAlong || tb.SizeAcross != w.SizeAcross || tb.SizeDown != w.SizeDown ||
				tb.Columns != w.Columns || tb.ColumnsEven != (w.Columns > 0) || !near(tb.ColumnGap, w.ColumnGap) || tb.Vertical != w.Vertical || tb.Clip != w.Clip || tb.HorizontalAnchor != w.HorizontalAnchor {
				t.Errorf("text body = %+v, want %+v", tb, w)
			}
		})
	}
}

func TestTiling_Placement(t *testing.T) {
	area := typeset.Rect{X: 0, Y: 0, Width: 10, Height: 10}
	tests := []struct {
		name   string
		tiling tiling
		want   []typeset.Rect
	}{
		// A tile half the area wide, centred: the tiles straddle the
		// centre lines.
		{"centred", tiling{ref: "center", size: fillImageSize{relW: 0.5, relH: 1}}, []typeset.Rect{
			{X: -2.5, Y: 0, Width: 5, Height: 10}, {X: 2.5, Y: 0, Width: 5, Height: 10}, {X: 7.5, Y: 0, Width: 5, Height: 10},
		}},
		// Moved by a fifth of a tile, from the corner.
		{"moved", tiling{refX: 0.2, size: fillImageSize{w: 10, h: 10}}, []typeset.Rect{
			{X: -8, Y: 0, Width: 10, Height: 10}, {X: 2, Y: 0, Width: 10, Height: 10},
		}},
		// Every other row shifted by half a tile.
		{"brick", tiling{offset: 0.5, size: fillImageSize{w: 10, h: 5}}, []typeset.Rect{
			{X: 0, Y: 0, Width: 10, Height: 5}, {X: -5, Y: 5, Width: 10, Height: 5}, {X: 5, Y: 5, Width: 10, Height: 5},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pic := tt.tiling.picture(&layout.Picture{Width: 1, Height: 1, Source: &typeset.ImageSource{}})
			frags := pic.Vector(context.Background(), area)
			if len(frags) != 1 {
				t.Fatalf("fragments = %d, want a clipped group", len(frags))
			}
			var got []typeset.Rect
			for _, f := range frags[0].(*typeset.Group).Content {
				got = append(got, f.(*typeset.Image).Rect)
			}
			if !slices.EqualFunc(got, tt.want, nearRect) {
				t.Errorf("tiles = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestTiling_Pattern tiles an area with more tiles than are drawn one by one:
// they are one pattern, of a cell of two rows where every other one is
// shifted, and tiles too small to show are drawn larger.
func TestTiling_Pattern(t *testing.T) {
	area := typeset.Rect{Width: 1000, Height: 1000}
	src := &layout.Picture{Width: 1, Height: 1, Source: &typeset.ImageSource{}}
	for _, c := range []struct {
		tiling tiling
		w, h   float64
		tiles  int
	}{
		{tiling{ref: "center", size: fillImageSize{w: 5, h: 4}}, 5, 4, 1},
		{tiling{offset: 0.5, size: fillImageSize{w: 5, h: 4}}, 5, 8, 3},
		{tiling{offset: 0.5, vertical: true, size: fillImageSize{w: 5, h: 4}}, 10, 4, 3},
	} {
		frags := c.tiling.picture(src).Vector(t.Context(), area)
		p, ok := frags[0].(*typeset.Path)
		if len(frags) != 1 || !ok || p.Fill.Tiling == nil {
			t.Fatalf("%+v is drawn as %#v, want a tiling pattern", c.tiling, frags)
		}
		if g := p.Fill.Tiling; g.Width != c.w || g.Height != c.h || len(g.Content) != c.tiles {
			t.Errorf("%+v: a cell of %g by %g and %d tiles, want %g by %g and %d", c.tiling, g.Width, g.Height, len(g.Content), c.w, c.h, c.tiles)
		}
	}
	tiny := tiling{offset: 0.5, size: fillImageSize{w: 0.001, h: 0.001}}
	for _, tc := range []struct {
		size              fillImageSize
		stretched, larger bool
	}{{tiny.size, false, true}, {fillImageSize{w: 5, h: 4}, false, false}, {fillImageSize{}, true, false}} {
		if one, larger := (tiling{offset: 0.5, size: tc.size}).stretched(area); one != tc.stretched || larger != tc.larger {
			t.Errorf("tiles of %+v: stretched %v, larger %v, want %v and %v", tc.size, one, larger, tc.stretched, tc.larger)
		}
	}
	frags := tiny.picture(src).Vector(t.Context(), area)
	if p, ok := frags[0].(*typeset.Path); !ok || p.Fill.Tiling == nil || p.Fill.Tiling.Width != 1.024 || p.Fill.Tiling.Height != 2.048 {
		t.Errorf("tiles of a thousandth of a point are drawn as %#v, want two rows of 1.024 point ones repeated", frags)
	}
}

// TestRead_OverflowBefore checks that the text style a shape names, over that
// of its parent and not its own nor its paragraph's, says where a longer line
// runs.
func TestRead_OverflowBefore(t *testing.T) {
	para := func(name, family, parent, align string) string {
		return `<style:style style:name="` + name + `" style:family="` + family + `" style:parent-style-name="` + parent + `"><style:paragraph-properties fo:text-align="` + align + `"/></style:style>`
	}
	for _, tt := range []struct {
		text string
		want float64
	}{{"", 0.5}, {` draw:text-style-name="T"`, 1}} {
		s := firstShape(t, flat{
			styles: para("named", "graphic", "", "center"),
			auto:   para("s", "graphic", "named", "start") + para("T", "paragraph", "", "right") + para("P", "paragraph", "", "start"),
			body:   page(`<draw:rect draw:style-name="s"` + tt.text + ` svg:width="1cm" svg:height="1cm"><text:p text:style-name="P">x</text:p></draw:rect>`),
		})
		if got := s.Text.OverflowBefore; got != tt.want {
			t.Errorf("text style %q: %v, want %v", tt.text, got, tt.want)
		}
	}
}
