package html

import (
	"cmp"
	"context"
	"encoding/base64"
	"io/fs"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// svgPage converts src on a 400 by 400 point page without margins.
func svgPage(t *testing.T, src string, fsys fs.FS) *typeset.Document {
	t.Helper()
	doc, err := Convert(context.Background(), strings.NewReader(src), testFonts(t), Options{
		PageWidth: 400, PageHeight: 400, Resources: fsys,
	})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return doc
}

// filled returns the page bounding boxes of the paths of page 1 filled
// with c, in paint order, group transforms applied.
func filled(doc *typeset.Document, c typeset.Color) []typeset.Rect {
	var out []typeset.Rect
	var walk func([]typeset.Fragment, typeset.Matrix)
	walk = func(frags []typeset.Fragment, m typeset.Matrix) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				t := v.Transform
				if t == (typeset.Matrix{}) {
					t = typeset.Identity
				}
				walk(v.Content, typeset.Matrix{
					A: m.A*t.A + m.C*t.B, B: m.B*t.A + m.D*t.B,
					C: m.A*t.C + m.C*t.D, D: m.B*t.C + m.D*t.D,
					E: m.A*t.E + m.C*t.F + m.E, F: m.B*t.E + m.D*t.F + m.F,
				})
			case *typeset.Path:
				if v.Fill == nil || v.Fill.Color != c {
					continue
				}
				x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
				for _, op := range v.Ops {
					if op.Kind == typeset.ClosePath {
						continue
					}
					p := op.P[0]
					if op.Kind == typeset.CurveTo {
						p = op.P[2]
					}
					x, y := m.A*p.X+m.C*p.Y+m.E, m.B*p.X+m.D*p.Y+m.F
					x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
				}
				out = append(out, typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0})
			}
		}
	}
	walk(doc.Pages[0].Content, typeset.Identity)
	return out
}

var svgRed = typeset.Color{R: 1, A: 1}

func rectNear(a, b typeset.Rect) bool {
	const eps = 0.01
	return math.Abs(a.X-b.X) < eps && math.Abs(a.Y-b.Y) < eps && math.Abs(a.Width-b.Width) < eps && math.Abs(a.Height-b.Height) < eps
}

// TestSVG_UntypedPictureByItsContent locks that a picture whose URL and
// type do not say SVG is told SVG by its content as [imagefile.Sniff]
// tells it, whatever its opening: an XML declaration, comments and a
// DOCTYPE whose internal subset declares an entity it uses, before an svg
// root; and that an XML file of another root holding an svg element is
// no SVG picture.
//
// # Corpus evidence
//
//   - probe, svg: Chromium in gotenberg/gotenberg:9.10.3 shows each such
//     SVG named .svg and as a data:image/svg+xml URL, and never an XHTML
//     file holding an svg element. Chromium tells no SVG by its content:
//     litho draws an untyped one as LibreOffice tells it, for every
//     route to tell an SVG alike.
func TestSVG_UntypedPictureByItsContent(t *testing.T) {
	green := typeset.Color{G: 128.0 / 255, A: 1}
	const root = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="30" height="10" fill="&c;"/></svg>`
	const subset = `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [<!ENTITY c "#008000">]>` + "\n"
	const decl, comment = `<?xml version="1.0" encoding="UTF-8"?>` + "\n", "<!-- Generator: Adobe Illustrator 24.0.0, SVG Export Plug-In -->\n"
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{"declaration, comment, DOCTYPE with an entity", decl + comment + subset + root, true},
		{"comment first", comment + subset + root, true},
		{"DOCTYPE first", subset + root, true},
		{"a long licence comment", decl + "<!-- " + strings.Repeat("licence text ", 400) + "-->\n" + subset + root, true},
		{"an XHTML root holding an svg", decl + `<html xmlns="http://www.w3.org/1999/xhtml"><body>` + strings.ReplaceAll(root, "&c;", "#008000") + `</body></html>`, false},
	} {
		doc := svgPage(t, `<!doctype html><img src="a.pic" width="40" height="20" alt="">`, fstest.MapFS{"a.pic": {Data: []byte(tc.data)}})
		if got := len(filled(doc, green)) > 0; got != tc.want {
			t.Errorf("%s: drawn %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSVG_Placement(t *testing.T) {
	full := `<rect width="100%" height="100%" fill="red"/>`
	fsys := fstest.MapFS{
		"fixed.svg":   {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50">` + full + `</svg>`)},
		"ratio.svg":   {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 10">` + full + `</svg>`)},
		"nosize.svg":  {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg">` + full + `</svg>`)},
		"scaled.svg":  {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="5" height="10" fill="red"/></svg>`)},
		"sub/img.svg": {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><image href="../px.svg" width="10" height="10"/></svg>`)},
	}
	style := `<style>body{margin:0} img,svg{display:block}</style>`
	tests := []struct {
		name string
		body string
		want typeset.Rect
	}{
		{"img natural size", `<img src="fixed.svg">`, typeset.Rect{Width: 75, Height: 37.5}},
		{"img ratio fills the width", `<img src="ratio.svg">`, typeset.Rect{Width: 400, Height: 100}},
		{"img ratio with a width", `<img src="ratio.svg" style="width:80px">`, typeset.Rect{Width: 60, Height: 15}},
		{"img default size", `<img src="nosize.svg">`, typeset.Rect{Width: 225, Height: 112.5}},
		{"img scaled content", `<img src="scaled.svg" style="width:20px;height:20px">`, typeset.Rect{Width: 7.5, Height: 15}},
		{"img stretched without a viewBox", `<img src="scaled.svg" style="width:60px;height:40px">`, typeset.Rect{Width: 22.5, Height: 30}},
		{"img data URL", `<img src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='8' height='8'%3E%3Crect width='8' height='8' fill='red'/%3E%3C/svg%3E">`, typeset.Rect{Width: 6, Height: 6}},
		{"inline natural size", `<svg width="40" height="20">` + full + `</svg>`, typeset.Rect{Width: 30, Height: 15}},
		{"inline percent width", `<svg width="50%" height="20">` + full + `</svg>`, typeset.Rect{Width: 200, Height: 15}},
		{"inline viewBox fills the width", `<svg viewBox="0 0 4 1">` + full + `</svg>`, typeset.Rect{Width: 400, Height: 100}},
		{"inline css size", `<svg width="40" height="20" style="width:20px;height:20px">` + full + `</svg>`, typeset.Rect{Width: 15, Height: 15}},
		{"background", `<div style="width:40px;height:40px;background:url(fixed.svg) no-repeat"></div>`, typeset.Rect{Width: 75, Height: 37.5}},
		{"background size", `<div style="width:40px;height:40px;background:url(ratio.svg) no-repeat;background-size:contain"></div>`, typeset.Rect{Width: 30, Height: 7.5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := svgPage(t, style+tt.body, fsys)
			got := filled(doc, svgRed)
			if len(got) != 1 || !rectNear(got[0], tt.want) {
				t.Errorf("red paths %v, want one at %v", got, tt.want)
			}
		})
	}
}

func TestSVG_InlineInheritsTheDocument(t *testing.T) {
	src := `<style>body{margin:0;color:red} .icon .a{fill:currentColor} svg{display:block}</style>` +
		`<div class="icon"><svg width="10" height="10"><rect class="a" width="10" height="10" fill="blue"/></svg></div>`
	got := filled(svgPage(t, src, nil), svgRed)
	if len(got) != 1 || !rectNear(got[0], typeset.Rect{Width: 7.5, Height: 7.5}) {
		t.Errorf("red paths %v, want the rect in the document's colour", got)
	}
}

// dataSVG returns the data: URL of the SVG source src.
func dataSVG(src string) string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(src))
}

// TestSVG_ImageElementDrawsADrawing checks how an image element of an inline
// drawing shows an SVG file: as an img does, a document of its own, in the
// viewport its width, height and preserveAspectRatio give it.
func TestSVG_ImageElementDrawsADrawing(t *testing.T) {
	const ns = `<svg xmlns="http://www.w3.org/2000/svg" `
	fsys := fstest.MapFS{
		"box.svg":    {Data: []byte(ns + `width="60" height="30" viewBox="0 0 60 30"><style>@media (max-width:20px){rect{display:none}}</style><rect width="60" height="30"/></svg>`)},
		"none.svg":   {Data: []byte(ns + `width="60" height="30" viewBox="0 0 60 30" preserveAspectRatio="none"><rect width="60" height="30"/></svg>`)},
		"plain.svg":  {Data: []byte(ns + `width="60" height="30"><rect width="60" height="30"/></svg>`)},
		"nosize.svg": {Data: []byte(ns + `><rect width="100%" height="50%"/></svg>`)},
		"ratio.svg":  {Data: []byte(ns + `viewBox="0 0 60 30"><rect width="60" height="30"/></svg>`)},
		"color.svg":  {Data: []byte(ns + `width="60" height="30"><rect width="60" height="30" fill="currentColor"/></svg>`)},
	}
	px := func(x, y, w, h float64) typeset.Rect {
		return typeset.Rect{X: x * 0.75, Y: y * 0.75, Width: w * 0.75, Height: h * 0.75}
	}
	for _, tc := range []struct {
		image string
		want  typeset.Rect
	}{
		{`href="box.svg" width="60" height="60"`, px(10, 25, 60, 30)},
		{`href="box.svg" width="60" height="60" preserveAspectRatio="xMinYMin slice"`, px(10, 25, 60, 30)},
		{`href="box.svg" width="60" height="60" preserveAspectRatio="none"`, px(10, 10, 60, 60)},
		{`href="box.svg"`, px(10, 10, 60, 30)},
		{`href="box.svg" width="120"`, px(10, 10, 120, 60)},
		{`href="box.svg" width="20" height="10"`, typeset.Rect{}},
		{`href="box.svg" width="20" height="10" preserveAspectRatio="none"`, px(10, 10, 20, 10)},
		{`href="none.svg" width="60" height="60"`, px(10, 10, 60, 60)},
		{`href="plain.svg" width="100" height="60"`, px(10, 10, 100, 60)},
		{`href="nosize.svg" width="100" height="60"`, px(10, 10, 100, 30)},
		{`href="nosize.svg" width="100"`, px(10, 10, 100, 75)},
		{`href="ratio.svg" height="60"`, px(10, 10, 120, 60)},
		{`href="ratio.svg" width="60" height="60" preserveAspectRatio="none"`, px(10, 10, 60, 60)},
		{`href="color.svg"`, px(10, 10, 60, 30)},
		{`href="` + dataSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1"><image href="`+dataSVG(ns+`viewBox="0 0 2 1"><rect width="2" height="1"/></svg>`)+`" width="2" height="1"/></svg>`) + `" width="60"`, px(10, 10, 60, 30)},
	} {
		doc := svgPage(t, `<style>*{margin:0}rect{fill:red}svg{display:block;color:red;fill:red}</style><svg width="200" height="200"><image x="10" y="10" `+tc.image+`/></svg>`, fsys)
		got := filled(doc, typeset.Color{A: 1})
		if tc.want == (typeset.Rect{}) {
			if len(got) != 0 {
				t.Errorf("%s: drawn at %v, want nothing", tc.image, got)
			}
			continue
		}
		if len(got) != 1 || !rectNear(got[0], tc.want) {
			t.Errorf("%s: drawn at %v, want %v", tc.image, got, tc.want)
		}
		if len(doc.Warnings) > 0 {
			t.Errorf("%s: warnings %+v", tc.image, doc.Warnings)
		}
	}
}

// TestSVG_ImagesOfAnImage checks that an SVG image draws the SVG images its
// image elements name by a data: URL, and loads none of another file.
func TestSVG_ImagesOfAnImage(t *testing.T) {
	const ns = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10">`
	fsys := fstest.MapFS{
		"a.svg": {Data: []byte(ns + `<image href="` + dataSVG(ns+`<rect width="5" height="5" fill="red"/></svg>`) + `"/><image href="b.svg"/></svg>`)},
		"b.svg": {Data: []byte(ns + `<rect width="9" height="9" fill="red"/></svg>`)},
	}
	for _, src := range []string{`<img src="a.svg">`, `<svg width="10" height="10"><image href="a.svg"/></svg>`} {
		doc := svgPage(t, src, fsys)
		if got := filled(doc, svgRed); len(got) != 1 || math.Abs(got[0].Width-3.75) > 0.01 {
			t.Errorf("%s: red paths %v, want that of the data: URL", src, got)
		}
		if !hasWarning(doc.Warnings, warn.PictureUnreadable, "loads nothing from outside itself") {
			t.Errorf("%s: warnings %+v, want the file refused", src, doc.Warnings)
		}
	}
}

// TestSVG_ImagesOfImagesAreCounted checks that images nested in images end with
// the limit they pass: how often they repeat one another, and how deep they
// nest.
func TestSVG_ImagesOfImagesAreCounted(t *testing.T) {
	nest := func(levels, uses int) string {
		u := dataSVG(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><rect width="1" height="1"/></svg>`)
		for range levels {
			u = dataSVG(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><image id="a" href="` + u + `"/>` + strings.Repeat(`<use href="#a"/>`, uses) + `</svg>`)
		}
		return `<svg width="9" height="9"><image href="` + u + `"/></svg>`
	}
	for _, tc := range []struct {
		name, src string
		lim       models.Limits
		field     string
	}{
		{"repeated", nest(8, 20), models.Limits{MaxConvertMemoryBytes: 64 << 20}, "MaxConvertMemoryBytes"},
		{"deep", nest(12, 0), models.Limits{MaxConvertDepth: 10}, "MaxConvertDepth"},
		{"allowed", nest(4, 3), models.Limits{}, ""},
	} {
		ctx, mem, done := limits.WithBudget(t.Context(), tc.lim)
		_, err := Convert(ctx, strings.NewReader(tc.src), testFonts(t), Options{PageWidth: 400, PageHeight: 400})
		err = cmp.Or(mem.Err(), err)
		done()
		if limits.Field(err) != tc.field || tc.field == "" && err != nil {
			t.Errorf("%s: %v, want the limit %q", tc.name, err, tc.field)
		}
	}
}

func TestSVG_UnsupportedFeaturesWarn(t *testing.T) {
	src := `<svg width="10" height="10"><filter id="f"><feTurbulence/></filter><rect width="10" height="10" fill="red" filter="url(#f)"/></svg>`
	doc := svgPage(t, src, nil)
	if !hasWarning(doc.Warnings, warn.ContentUnsupported, "filter") {
		t.Errorf("warnings %+v", doc.Warnings)
	}
	if got := filled(doc, svgRed); len(got) != 1 {
		t.Errorf("red paths %v, want the unfiltered rect", got)
	}
}

func TestSVG_DepthFitsTheLayout(t *testing.T) {
	// The layout keeps room for the deepest drawing the svg package
	// returns.
	if svg.MaxGroupDepth > layout.MaxVectorDepth {
		t.Errorf("svg.MaxGroupDepth %d > layout.MaxVectorDepth %d", svg.MaxGroupDepth, layout.MaxVectorDepth)
	}
}

// TestSVG_MediaQueriesOfAnImageSeeItsDrawnSize checks that an img and a
// background show one SVG file by the size each draws it at.
func TestSVG_MediaQueriesOfAnImageSeeItsDrawnSize(t *testing.T) {
	fsys := fstest.MapFS{"a.svg": {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="200" viewBox="0 0 2 1"><style>rect{fill:#0f0}@media(max-width:150px){rect{fill:#f00}}</style><rect width="2" height="1"/></svg>`)}}
	doc := svgPage(t, `<style>*{margin:0}div{width:100px;height:50px;background:url(a.svg) 0 0/100% 100% no-repeat}img{display:block}</style>
		<img src="a.svg" width="200" height="100"><img src="a.svg" width="140" height="70"><div></div>`, fsys)
	if got := filled(doc, typeset.Color{G: 1, A: 1}); len(got) != 1 || math.Abs(got[0].Width-150) > 0.01 {
		t.Errorf("drawn green at %v, want 150 points wide alone", got)
	}
	if got := filled(doc, typeset.Color{R: 1, A: 1}); len(got) != 2 || math.Abs(got[0].Width-105) > 0.01 && math.Abs(got[0].Width-75) > 0.01 {
		t.Errorf("drawn red at %v, want 105 and 75 points wide", got)
	}
}
