package odt

import (
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestFrameFill locks the fills of a text frame: a colour made
// transparent by draw:opacity or style:background-transparency, a linear
// gradient from its start color at the top, a radial one in circles from its
// end color at its center whatever the height of the box, and a bitmap.
func TestFrameFill(t *testing.T) {
	d := doc{
		styles: `<draw:gradient draw:name="lin" draw:style="linear" draw:start-color="#ff0000" draw:end-color="#0000ff" draw:angle="0" draw:border="0%"/>` +
			`<draw:gradient draw:name="rad" draw:style="radial" draw:cx="30%" draw:cy="40%" draw:start-color="#800000" draw:end-color="#ffff00" draw:border="20%"/>` +
			`<draw:fill-image draw:name="pic" xlink:href="Pictures/p.png"/>`,
		contentAuto: `<style:style style:name="op" style:family="graphic"><style:graphic-properties draw:fill="solid" draw:fill-color="#008000" draw:opacity="55%"/></style:style>` +
			`<style:style style:name="tr" style:family="graphic"><style:graphic-properties draw:fill="solid" style:background-transparency="100%"/></style:style>` +
			`<style:style style:name="lin" style:family="graphic"><style:graphic-properties draw:fill="gradient" draw:fill-gradient-name="lin"/></style:style>` +
			`<style:style style:name="rad" style:family="graphic"><style:graphic-properties draw:fill="gradient" draw:fill-gradient-name="rad"/></style:style>` +
			`<style:style style:name="bmp" style:family="graphic"><style:graphic-properties draw:fill="bitmap" draw:fill-image-name="pic"/></style:style>`,
		body: `<text:p>a</text:p>`,
	}
	b := newTestBuilder(t, d)
	fill := func(name string) *css.Style {
		st := baseStyle()
		b.frameFill(st, b.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, name, odf.GraphicProps))
		return st
	}
	if c := fill("op").BackgroundColor; !near(c.A, 0.55, 1e-9) || !near(c.G, 128.0/255, 1e-9) {
		t.Errorf("colour at 55%% opacity: %+v", c)
	}
	if c := fill("tr").BackgroundColor; c.A != 0 {
		t.Errorf("colour of transparency 100%%: %+v, want transparent", c)
	}
	box := typeset.Rect{Width: 30, Height: 40}
	drawn := func(name string) *typeset.Shading {
		pic, err := b.loadPicture(b.ctx, fill(name).BackgroundImage)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return pic.Vector(b.ctx, box)[0].(*typeset.Path).Fill.Shading
	}
	if g := drawn("lin"); g == nil || g.Kind != typeset.Axial || g.From.Y != 0 || g.To.Y != 40 || g.Stops[0].Color != (typeset.Color{R: 1, A: 1}) {
		t.Errorf("linear gradient: %+v, want red at the top", g)
	}
	if g := drawn("rad"); g == nil || g.Kind != typeset.Radial || g.Stops[0].Color != (typeset.Color{R: 1, G: 1, A: 1}) || !near(g.Stops[1].Offset, 0.8, 1e-9) ||
		!near(g.Transform.A, 25, 1e-9) || !near(g.Transform.D, 25, 1e-9) || !near(g.Transform.E, 9, 1e-9) || !near(g.Transform.F, 16, 1e-9) {
		t.Errorf("radial gradient: %+v, want yellow at (9, 16), maroon from 0.8 of a 25-point radius", g)
	}
	if st := fill("bmp"); st.BackgroundImage != pictureURL("Pictures/p.png") {
		t.Errorf("bitmap: %q", st.BackgroundImage)
	}
}

// TestFrameFill_Faded checks that a draw:opacity-name fades the color, the
// gradient and the hatch of a frame, and the shapes' fills with them.
func TestFrameFill_Faded(t *testing.T) {
	style := func(name, props string) string {
		return `<style:style style:name="` + name + `" style:family="graphic"><style:graphic-properties draw:opacity-name="a:b" ` + props + `/></style:style>`
	}
	b := newTestBuilder(t, doc{
		styles: `<draw:gradient draw:name="g" draw:style="linear" draw:start-color="#ff0000" draw:end-color="#0000ff"/>` +
			`<draw:hatch draw:name="h" draw:style="single" draw:color="#000000" draw:distance="0.1cm"/>` +
			`<draw:opacity draw:name="a:b" draw:style="linear" draw:start="0%" draw:end="100%"/>`,
		contentAuto: style("solid", `draw:fill="solid" draw:fill-color="#ff0000"`) + style("grad", `draw:fill="gradient" draw:fill-gradient-name="g"`) +
			style("hatch", `draw:fill="hatch" draw:fill-hatch-name="h" draw:fill-hatch-solid="true" draw:fill-color="#ff0000"`),
	})
	frame := func(name string) *css.Style {
		st := baseStyle()
		b.frameFill(st, b.graphicProps(name))
		return st
	}
	masked := func(u string) *typeset.Group {
		pic, err := b.loadPicture(b.ctx, u)
		if err != nil {
			t.Fatalf("%q: %v", u, err)
		}
		f := pic.Vector(b.ctx, typeset.Rect{Width: 30, Height: 40})
		if g, ok := f[0].(*typeset.Group); ok && len(f) == 1 && g.Transparency != nil && g.Transparency.Mask != nil {
			return g
		}
		t.Fatalf("%q draws %+v, want a masked group", u, f)
		return nil
	}
	if g := masked(frame("grad").BackgroundImage); g.Content[0].(*typeset.Path).Fill.Shading == nil {
		t.Error("the gradient is not drawn under its mask")
	}
	st := frame("hatch")
	if g := masked(st.BackgroundImage); g.Content[0].(*typeset.Group).Content[0].(*typeset.Path).Stroke == nil {
		t.Error("the hatch is not drawn under its mask")
	}
	if st.BackgroundRest == nil || st.BackgroundRest.Images[0].URL != frame("solid").BackgroundImage {
		t.Errorf("under the hatch: %+v, want the color", st.BackgroundRest)
	}
	if g := masked(frame("solid").BackgroundImage); g.Content[0].(*typeset.Path).Fill.Color != (typeset.Color{R: 1, A: 1}) {
		t.Error("the color is not drawn under its mask")
	}
	if p := b.geometryFill(b.graphicProps("solid")).paint; p.Kind != shape.PaintGradient || p.Fade != nil || p.Stops[0].Color.A != 0 {
		t.Errorf("solid shape: %+v", p)
	}
	if p := b.geometryFill(b.graphicProps("grad")).paint; p.Kind != shape.PaintGradient || p.Fade == nil || p.Stops[0].Color.A != 1 {
		t.Errorf("gradient shape: %+v", p)
	}
	for _, u := range []string{"fade:x:gradient:1:g", "fade:%:gradient:1:g", "fade:a%3Ab:gradient:1:x", "fade:a%3Ab:odf:x", "gradient:x:g", "color:1:x", "odf:1:x", "odf:x"} {
		if b.fillPicture(u) != nil {
			t.Errorf("%s draws", u)
		}
	}
}

// TestConvert_HatchFill draws the hatch of a page and of a frame as
// 0.1-point lines in the hatch's colour through the area's top-left
// corner, Writer's spacing apart, the frame's over the colour under it.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, horizontal hatch
//     lines of draw:distance 0.5 cm fill the page from its top edge 25
//     points apart, and a frame from its top edge over its yellow
//     draw:fill-color.
func TestConvert_HatchFill(t *testing.T) {
	d := doc{
		styles: `<draw:hatch draw:name="H" draw:style="single" draw:color="#ff0000" draw:distance="0.5cm" draw:rotation="0"/>` +
			`<style:style style:name="fr" style:family="graphic"><style:graphic-properties draw:fill="hatch" draw:fill-hatch-name="H" draw:fill-color="#ffff00" draw:fill-hatch-solid="true" style:wrap="none" style:vertical-pos="from-top" style:horizontal-pos="from-left" style:vertical-rel="page" style:horizontal-rel="page" fo:border="none"/></style:style>`,
		autoStyles: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/></style:page-layout>` +
			`<style:style style:name="dp" style:family="drawing-page"><style:drawing-page-properties draw:fill="hatch" draw:fill-hatch-name="H" draw:fill-hatch-solid="false"/></style:style>`,
		masters: `<style:master-page style:name="Standard" style:page-layout-name="pm1" draw:style-name="dp"/>`,
		body: `<text:p><draw:frame draw:style-name="fr" text:anchor-type="page" text:anchor-page-number="1" svg:x="5cm" svg:y="15cm" svg:width="6cm" svg:height="4cm">` +
			`<draw:text-box><text:p>box</text:p></draw:text-box></draw:frame>Page text</text:p>`,
	}
	res := convertDoc(t, d.pack(t), office.Options{})
	cm := 72 / 2.54
	// ys collects the heights of the horizontal hatch lines, by the top
	// of the clip they are drawn in.
	ys := map[float64][]float64{}
	yellow := false
	var walk func(fs []typeset.Fragment, dy, clip float64)
	walk = func(fs []typeset.Fragment, dy, clip float64) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				c := clip
				if v.Clip != nil && len(v.Clip.Ops) > 0 {
					c = v.Clip.Ops[0].P[0].Y + dy + v.Transform.F
				}
				walk(v.Content, dy+v.Transform.F, c)
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color == (typeset.Color{R: 1, G: 1, A: 1}) {
					yellow = true
				}
				if v.Stroke == nil || v.Stroke.Width != office.HatchLineWidth || v.Stroke.Color != (typeset.Color{R: 1, A: 1}) {
					continue
				}
				for i := 0; i+1 < len(v.Ops); i += 2 {
					ys[math.Round(clip*100)/100] = append(ys[math.Round(clip*100)/100], v.Ops[i].P[0].Y+dy)
				}
			}
		}
	}
	walk(res.Pages[0].Content, 0, 0)
	page, frame := ys[0], ys[math.Round(15*cm*100)/100]
	if len(page) < 30 || len(frame) < 4 {
		t.Fatalf("hatch lines by clip top: %v", ys)
	}
	for _, set := range [][]float64{page, frame} {
		for i := 1; i < len(set); i++ {
			if !near(set[i]-set[i-1], 0.5*cm*writerHatchScale, 0.01) {
				t.Fatalf("lines %v, want them %.2f apart", set, 0.5*cm*writerHatchScale)
			}
		}
	}
	through := func(set []float64, y float64) bool {
		return slices.ContainsFunc(set, func(v float64) bool { return near(v, y, 0.01) })
	}
	if !through(page, 0) || !through(frame, 15*cm) {
		t.Errorf("lines %v and %v, want one on the page's and one on the frame's top", page, frame)
	}
	if !yellow {
		t.Error("the frame's hatch is not drawn over its fill colour")
	}
}

// TestHatchPicture_Triple checks the angles of the three sets of lines in a
// page or a frame.
//
// # Corpus evidence
//
//   - probe, odt: a triple hatch of draw:rotation 30 degrees prints sets at 30,
//     120 and 165 degrees in a frame, and at 30, 75 and 120 in a rectangle.
func TestHatchPicture_Triple(t *testing.T) {
	b := newTestBuilder(t, doc{styles: `<draw:hatch draw:name="h" draw:style="triple" draw:distance="0.5cm" draw:rotation="300"/>`})
	r := typeset.Rect{Width: 100, Height: 100}
	seen := map[float64]bool{}
	ops := b.hatchPicture("h", 1).Vector(t.Context(), r)[0].(*typeset.Group).Content[0].(*typeset.Path).Ops
	for i := 0; i < len(ops); i += 2 {
		p, q := ops[i].P[0], ops[i+1].P[0]
		seen[math.Mod(math.Round(math.Atan2(p.Y-q.Y, q.X-p.X)*180/math.Pi)+360, 180)] = true
	}
	if len(seen) != 3 || !seen[30] || !seen[120] || !seen[165] {
		t.Errorf("lines at %v degrees, want 30, 120 and 165", seen)
	}
}

// A transparency the fill cannot take, and a picture held in the fill's
// definition, are reported.
func TestFrameFill_Reported(t *testing.T) {
	d := doc{
		styles: `<draw:opacity draw:name="fade" draw:style="linear" draw:start="0%" draw:end="100%"/>` +
			`<draw:opacity draw:name="flat" draw:style="linear" draw:start="50%" draw:end="50%"/>` +
			`<draw:fill-image draw:name="pic" xlink:href="Pictures/p.png"/>` +
			`<draw:fill-image draw:name="bin"><office:binary-data>AAAA</office:binary-data></draw:fill-image>`,
		contentAuto: `<style:style style:name="fade" style:family="graphic"><style:graphic-properties draw:fill="solid" draw:fill-color="#008000" draw:opacity-name="fade"/></style:style>` +
			`<style:style style:name="flat" style:family="graphic"><style:graphic-properties draw:fill="solid" draw:fill-color="#008000" draw:opacity-name="flat"/></style:style>` +
			`<style:style style:name="pic" style:family="graphic"><style:graphic-properties draw:fill="bitmap" draw:fill-image-name="pic" draw:opacity="30%"/></style:style>` +
			`<style:style style:name="bin" style:family="graphic"><style:graphic-properties draw:fill="bitmap" draw:fill-image-name="bin"/></style:style>`,
	}
	for name, want := range map[string][]string{
		"fade": nil,
		"flat": nil,
		"pic":  {"a transparent background picture is drawn opaque"},
		"bin":  {"an inline background picture is not drawn"},
	} {
		b := newTestBuilder(t, d)
		b.frameFill(baseStyle(), b.graphicProps(name))
		if got := warnedMessages(b); !slices.Equal(got, want) {
			t.Errorf("%s: warnings %q, want %q", name, got, want)
		}
		if name != "pic" && name != "bin" {
			continue
		}
		// The bitmap of a page.
		b = newTestBuilder(t, d)
		b.fillImage(baseStyle(), b.graphicProps(name))
		if got := warnedMessages(b); !slices.Equal(got, want) {
			t.Errorf("%s of a page: warnings %q, want %q", name, got, want)
		}
	}
}
