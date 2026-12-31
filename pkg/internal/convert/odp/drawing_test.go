package odp

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// drawingBytes returns f as a flat drawing of the same pages.
func (f flat) drawingBytes() []byte {
	b := bytes.ReplaceAll(f.bytes(), []byte("opendocument.presentation"), []byte("opendocument.graphics"))
	return bytes.ReplaceAll(b, []byte("office:presentation>"), []byte("office:drawing>"))
}

// readDrawing reads f as a drawing with opts, failing the test on an error.
func readDrawing(t testing.TB, f flat, opts office.Options) (*slides.Document, []typeset.Warning) {
	t.Helper()
	doc, w, err := readDocument(context.Background(), office.NewSource(f.drawingBytes()), nil, opts, &draw)
	if err != nil {
		t.Fatal(err)
	}
	return doc, w
}

// shapeTexts returns the text of each shape, its paragraphs joined.
func shapeTexts(shapes []*slides.Shape) []string {
	var out []string
	for _, s := range shapes {
		text := ""
		if s.Text != nil {
			text = strings.Join(texts(s.Text.Paragraphs), "")
		}
		out = append(out, text)
	}
	return out
}

// TestReadDrawing_NamesItsPages checks the name a page of a drawing shows, and
// that a link finds the page by it.
//
// # Corpus evidence
//
//   - probe, odg: the bookmarks of the pinned LibreOffice for a drawing of
//     nine pages named as below.
func TestReadDrawing_NamesItsPages(t *testing.T) {
	t.Parallel()
	stored := []string{"", "page2", "Page 9", "Plan", "Plan", "page9", "Slide 7", "page", "Slide 8 end"}
	want := []string{"Page 1", "Page 2", "Page 9", "Plan", "Plan", "page9", "Page 7", "page", "Page 9"}
	var body strings.Builder
	for i, name := range stored {
		link := ""
		if i == 0 {
			link = `<draw:rect svg:x="1cm" svg:y="1cm" svg:width="2cm" svg:height="2cm"><office:event-listeners><presentation:event-listener presentation:action="show" xlink:href="#Page 7"/></office:event-listeners></draw:rect>`
		}
		body.WriteString(`<draw:page draw:name="` + name + `" draw:master-page-name="Default">` + link + `</draw:page>`)
	}
	doc, _ := readDrawing(t, flat{body: body.String()}, office.Options{})
	var got []string
	for _, s := range doc.Slides {
		got = append(got, s.Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("names %q, want %q", got, want)
	}
	if len(doc.Slides[0].Shapes) != 1 || doc.Slides[0].Shapes[0].Jump != 7 {
		t.Errorf("a link to \"Page 7\" leads to %+v, want page 7", doc.Slides[0].Shapes)
	}
}

// TestReadDrawing_PrintsEveryPageWithItsMaster checks that what a slide show
// hides prints in a drawing: a hidden page, the shapes and the background of
// its master, the placeholders of the master, and a custom show brings no
// warning. The same document as a presentation hides them.
func TestReadDrawing_PrintsEveryPageWithItsMaster(t *testing.T) {
	t.Parallel()
	style := func(name, props string) string {
		return `<style:style style:name="` + name + `" style:family="drawing-page"><style:drawing-page-properties ` + props + `/></style:style>`
	}
	frame := func(class, text string) string {
		return `<draw:frame presentation:class="` + class + `" svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="1cm"><draw:text-box><text:p>` + text + `</text:p></draw:text-box></draw:frame>`
	}
	f := flat{
		auto: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="14.8cm"/></style:page-layout>` +
			style("m", `draw:fill="solid" draw:fill-color="#ffee99"`) + style("hidden", `presentation:visibility="hidden"`) +
			style("bare", `presentation:background-objects-visible="false" presentation:background-visible="false"`),
		master: `<style:master-page style:name="Default" style:page-layout-name="pm1" draw:style-name="m">` +
			frame("title", "title") + frame("header", "header") + frame("footer", "footer<presentation:footer/>") + frame("page-number", "number") + `</style:master-page>`,
		body: `<presentation:footer-decl presentation:name="f">declared</presentation:footer-decl>` +
			`<draw:page draw:style-name="hidden" draw:master-page-name="Default" presentation:use-footer-name="f"/>` +
			`<draw:page draw:style-name="bare" draw:master-page-name="Default" presentation:use-footer-name="f"/>` +
			`<presentation:settings/><presentation:show presentation:name="s" presentation:pages="page1"/>`,
	}
	doc, warnings := readDrawing(t, f, office.Options{})
	if len(doc.Slides) != 2 || len(warnings) != 0 {
		t.Fatalf("%d pages, warnings %+v, want 2 and none", len(doc.Slides), warnings)
	}
	for i, s := range doc.Slides {
		if got, want := shapeTexts(s.Shapes), []string{"title", "header", "footer", "number"}; !slices.Equal(got, want) {
			t.Errorf("page %d shows %q of its master, want %q", i+1, got, want)
		}
		if s.Hidden || s.Background.Kind != slides.FillSolid {
			t.Errorf("page %d: hidden %v, background %v, want the master's on a printed page", i+1, s.Hidden, s.Background.Kind)
		}
	}
	if doc, warnings := read(t, f.bytes()); !doc.Slides[0].Hidden || len(doc.Slides[1].Shapes) != 0 || doc.Slides[1].Background.Kind != slides.FillNone || len(warnings) != 1 {
		t.Errorf("the presentation shows what its flags hide: %+v, warnings %+v", doc.Slides[1], warnings)
	}
}

// TestReadDrawing_Size checks the page size of a drawing that names all or
// part of none: the default paper of the options, else A4, a side at a time.
func TestReadDrawing_Size(t *testing.T) {
	t.Parallel()
	letter := office.Options{DefaultPageWidth: 612, DefaultPageHeight: 792}
	master := `<style:master-page style:name="Default" style:page-layout-name="pm1"/>`
	for _, tc := range []struct {
		name, size string
		opts       office.Options
		w, h       float64
	}{
		{"no layout", "", office.Options{}, cm(21), cm(29.7)},
		{"no layout, default paper", "", letter, 612, 792},
		{"a width alone", `fo:page-width="10cm"`, office.Options{}, cm(10), cm(29.7)},
		{"no width", `fo:page-width="0cm" fo:page-height="12cm"`, office.Options{}, cm(21), cm(12)},
		{"no size, landscape", `fo:page-width="0cm" fo:page-height="0cm" style:print-orientation="landscape"`, letter, 612, 792},
		{"named", `fo:page-width="10cm" fo:page-height="12cm"`, letter, cm(10), cm(12)},
	} {
		f := flat{master: master, body: page("")}
		if tc.size != "" {
			f.auto = `<style:page-layout style:name="pm1"><style:page-layout-properties ` + tc.size + `/></style:page-layout>`
		}
		doc, _ := readDrawing(t, f, tc.opts)
		if !near(doc.Width, tc.w) || !near(doc.Height, tc.h) {
			t.Errorf("%s: %v by %v, want %v by %v", tc.name, doc.Width, doc.Height, tc.w, tc.h)
		}
	}
	if doc, _ := readDrawing(t, flat{}, letter); doc.Width != 612 || doc.Height != 792 {
		t.Errorf("a drawing of no page is %v by %v, want the default paper whatever its master page names", doc.Width, doc.Height)
	}
}
