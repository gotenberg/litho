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
	"github.com/gotenberg/litho/pkg/internal/warn"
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
		{"20 kilometers", `fo:page-width="2000000cm" fo:page-height="12cm"`, office.Options{}, cm(2000000), cm(12)},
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

// TestReadDrawing_FarShapes checks that a shape too far from its page to be
// drawn stays there, where the conversion warns of it, rather than coming to
// the corner of the page.
func TestReadDrawing_FarShapes(t *testing.T) {
	t.Parallel()
	doc, _ := readDrawing(t, flat{body: page(`<draw:rect svg:x="2000000cm" svg:y="1cm" svg:width="1cm" svg:height="1cm"/>` +
		`<draw:line svg:x1="1cm" svg:y1="-2000000cm" svg:x2="2cm" svg:y2="-1999999cm"/>`)}, office.Options{})
	for i, want := range []typeset.Rect{rect(2000000, 1, 1, 1), rect(1, -2000000, 1, 1)} {
		if got := doc.Slides[0].Shapes[i].Box; !nearRect(got, want) {
			t.Errorf("shape %d lies at %+v, want %+v", i+1, got, want)
		}
	}
}

// TestReadDrawing_FarShapeInAGroup checks that a shape too far from its page
// leaves the others of its groups drawn.
func TestReadDrawing_FarShapeInAGroup(t *testing.T) {
	t.Parallel()
	const near = `<draw:rect svg:x="1cm" svg:y="2cm" svg:width="3cm" svg:height="1cm"/>`
	const far = `<draw:rect svg:x="2000000cm" svg:y="1cm" svg:width="1cm" svg:height="1cm"/>`
	doc, _ := readDrawing(t, flat{body: page(`<draw:g><draw:g>` + far + near + `</draw:g><draw:g>` + far + `</draw:g></draw:g>`)}, office.Options{})
	g := doc.Slides[0].Shapes[0]
	if want := rect(1, 2, 3, 1); !nearRect(g.Box, want) || !nearRect(g.Child, want) || len(g.Kids) != 2 || len(g.Kids[0].Kids) != 2 {
		t.Errorf("a group of the box %+v, child %+v and %d shapes, want %+v around both of its groups", g.Box, g.Child, len(g.Kids), want)
	}
	if slides.InReach(g.Kids[1].Box) {
		t.Errorf("the group of the far shape alone lies at %+v, want it out of reach", g.Kids[1].Box)
	}
}

// TestRead_MeasureOutOfReach checks that a dimension line too far to be read is
// warned of, and one LibreOffice draws nothing of, of no length, is not.
func TestRead_MeasureOutOfReach(t *testing.T) {
	t.Parallel()
	for x2, want := range map[string]int{"2000000cm": 1, "1cm": 0} {
		doc, w := readDrawing(t, flat{body: page(`<draw:measure svg:x1="1cm" svg:y1="2cm" svg:x2="` + x2 + `" svg:y2="2cm"/>`)}, office.Options{})
		if len(doc.Slides[0].Shapes) != 0 || len(w) != want || want > 0 && !hasWarningAbout(w, warn.ContentUnsupported, "too far from its page") {
			t.Errorf("to %s: %d shapes, warnings %+v, want %d", x2, len(doc.Slides[0].Shapes), w, want)
		}
	}
}

// TestRead_MeasureWithoutText checks that a dimension line whose value is not
// drawn is warned of, and one that writes its own is not.
func TestRead_MeasureWithoutText(t *testing.T) {
	t.Parallel()
	const ends = ` svg:x1="1cm" svg:y1="2cm" svg:x2="5cm" svg:y2="2cm"`
	for body, want := range map[string]int{
		`<draw:measure` + ends + `/>`: 1,
		`<draw:measure` + ends + `><text:p><text:measure text:kind="value">4</text:measure></text:p></draw:measure>`: 0,
	} {
		_, inDrawing := readDrawing(t, flat{body: page(body)}, office.Options{})
		_, inPresentation := read(t, flat{body: page(body)}.bytes())
		for _, w := range [][]typeset.Warning{inDrawing, inPresentation} {
			if len(w) != want || want > 0 && !hasWarningAbout(w, warn.ContentUnsupported, "the value of a dimension line") {
				t.Errorf("%s: warnings %+v, want %d", body, w, want)
			}
		}
	}
}

// TestReadDrawing_BackgroundMargins checks how far from the edges of its page
// the background of a drawing stays, and that a slide's covers it.
//
// # Corpus evidence
//
//   - probe, odg: see [reader.backgroundMargins] and [pageMargins].
func TestReadDrawing_BackgroundMargins(t *testing.T) {
	t.Parallel()
	const sides = `fo:margin-top="1cm" fo:margin-right="2cm" fo:margin-bottom="3cm" fo:margin-left="4cm"`
	named := [4]float64{cm(1), cm(2), cm(3), cm(4)}
	for _, tc := range []struct {
		name, layout, master, page string
		want                       [4]float64
	}{
		{name: "the four margins", layout: sides, want: named},
		{name: "the page's own fill", layout: sides, page: `draw:fill="solid" draw:fill-color="#00ff00"`, want: named},
		{name: "border", layout: sides, master: `draw:background-size="border"`, want: named},
		{name: "full", layout: sides, master: `draw:background-size="full"`},
		{name: "full on the page", layout: sides, page: `draw:background-size="full"`, want: named},
		{name: "none"},
		{name: "the shorthand", layout: `fo:margin="2cm"`},
		{name: "a percentage and a negative one", layout: `fo:margin-top="10%" fo:margin-right="2cm" fo:margin-bottom="-3cm"`, want: [4]float64{0, cm(2), 0, 0}},
	} {
		f := flat{
			auto: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="21cm" ` + tc.layout + `/></style:page-layout>` +
				`<style:style style:name="m" style:family="drawing-page"><style:drawing-page-properties draw:fill="solid" draw:fill-color="#ffee00" ` + tc.master + `/></style:style>` +
				`<style:style style:name="p" style:family="drawing-page"><style:drawing-page-properties ` + tc.page + `/></style:style>`,
			master: `<style:master-page style:name="Default" style:page-layout-name="pm1" draw:style-name="m"/>`,
			body:   `<draw:page draw:style-name="p" draw:master-page-name="Default"/>`,
		}
		doc, _ := readDrawing(t, f, office.Options{})
		s := doc.Slides[0]
		if s.Background.Kind != slides.FillSolid {
			t.Errorf("%s: no background", tc.name)
		}
		if !nearAll(s.BackgroundMargins[:], tc.want[:]) {
			t.Errorf("%s: margins %v, want %v", tc.name, s.BackgroundMargins, tc.want)
		}
		pres, _, err := Read(context.Background(), f.bytes(), nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if m := pres.Slides[0].BackgroundMargins; m != [4]float64{} {
			t.Errorf("%s: a slide's background has the margins %v", tc.name, m)
		}
	}
}

// TestReadDrawing_MasterOfAPageThatNamesNone checks that a page whose master
// page the document lacks takes the one of the page before it, the first page
// the document's first, and that a slide takes the document's first.
//
// # Corpus evidence
//
//   - probe, odg: see [reader.masterOf].
func TestReadDrawing_MasterOfAPageThatNamesNone(t *testing.T) {
	t.Parallel()
	var f flat
	for _, name := range []string{"C", "A", "B"} {
		f.master += `<style:master-page style:name="` + name + `"><draw:rect svg:width="1cm" svg:height="1cm"><text:p>` + name + `</text:p></draw:rect></style:master-page>`
	}
	for _, name := range []string{"", "B", "unknown", "A", "", "C"} {
		if name != "" {
			name = ` draw:master-page-name="` + name + `"`
		}
		f.body += `<draw:page` + name + `/>`
	}
	shown := func(doc *slides.Document) string {
		var out strings.Builder
		for _, s := range doc.Slides {
			out.WriteString(strings.Join(shapeTexts(s.Shapes), ""))
		}
		return out.String()
	}
	doc, _ := readDrawing(t, f, office.Options{})
	if got := shown(doc); got != "CBBAAC" {
		t.Errorf("the pages show the masters %s, want CBBAAC", got)
	}
	pres, _, err := Read(context.Background(), f.bytes(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := shown(pres); got != "CBCACC" {
		t.Errorf("the slides show the masters %s, want CBCACC", got)
	}
}

// TestReadDrawing_PagesOfTheirOwnSize checks that each page of a drawing has
// the size of the layout of the master page it shows ([reader.masterOf]), the
// default for a layout of no size, and that every slide has the first one's.
func TestReadDrawing_PagesOfTheirOwnSize(t *testing.T) {
	t.Parallel()
	master := func(name, layout string) string {
		return `<style:master-page style:name="` + name + `" style:page-layout-name="` + layout + `"><draw:rect svg:width="1cm" svg:height="1cm"><text:p>` + name + `</text:p></draw:rect></style:master-page>`
	}
	layout := func(name, size string) string {
		return `<style:page-layout style:name="` + name + `"><style:page-layout-properties ` + size + `/></style:page-layout>`
	}
	f := flat{
		auto: layout("la", `fo:page-width="21cm" fo:page-height="14.8cm"`) + layout("lb", `fo:page-width="10cm" fo:page-height="30cm"`) + layout("lc", ""),
		// The master pages in the file's order, C the first.
		master: master("C", "lc") + master("A", "la") + master("B", "lb"),
	}
	names := []string{"", "B", "unknown", "A", "", "C"}
	for _, n := range names {
		if n != "" {
			n = ` draw:master-page-name="` + n + `"`
		}
		f.body += `<draw:page` + n + `/>`
	}
	doc, _ := readDrawing(t, f, office.Options{DefaultPageWidth: 300, DefaultPageHeight: 400})
	for i, want := range []struct {
		master string
		w, h   float64
	}{{"C", 300, 400}, {"B", cm(10), cm(30)}, {"B", cm(10), cm(30)}, {"A", cm(21), cm(14.8)}, {"A", cm(21), cm(14.8)}, {"C", 300, 400}} {
		s := doc.Slides[i]
		if got := shapeTexts(s.Shapes); !slices.Equal(got, []string{want.master}) || !near(s.Width, want.w) || !near(s.Height, want.h) {
			t.Errorf("page %d shows %q on %v by %v, want %q on %v by %v", i+1, got, s.Width, s.Height, want.master, want.w, want.h)
		}
	}
	pres, _, err := Read(context.Background(), f.bytes(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range pres.Slides {
		if s.Width != 0 || s.Height != 0 {
			t.Errorf("slide %d is of %v by %v, want the presentation's size", i+1, s.Width, s.Height)
		}
	}
}
