package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestMargins_Caller checks where the body and the border of a page of a
// border, a padding and a header go under the margins a caller gives: the
// body at the margin, the border inside it, and the header between them.
func TestMargins_Caller(t *testing.T) {
	const (
		cm = 72 / 2.54
		// 1 point of border and 10 of padding.
		edge = 11.0
	)
	d := doc{
		autoStyles: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm" fo:border="1pt solid #000000" fo:padding="10pt"/>` +
			`<style:header-style><style:header-footer-properties svg:height="26pt" fo:margin-bottom="6pt"/></style:header-style></style:page-layout>`,
		masters: `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>HEAD</text:p></style:header></style:master-page>`,
		body:    `<text:p>body</text:p>`,
	}
	for _, tc := range []struct {
		name string
		m    office.PageMargins
		// body are the distances of the body from the page's top and
		// left, frame those of the border.
		body, frame [2]float64
	}{
		{"own", office.PageMargins{}, [2]float64{2*cm + edge + 26, 2*cm + edge}, [2]float64{2 * cm, 2 * cm}},
		{"wide", office.PageMargins{Points: [4]float64{150, 0, 0, 100}, Set: [4]bool{css.Top: true, css.Left: true}}, [2]float64{150, 100}, [2]float64{2 * cm, 100 - edge}},
		{"none", office.PageMargins{Set: [4]bool{css.Top: true, css.Left: true}}, [2]float64{edge + 20, edge}, [2]float64{0, 0}},
	} {
		b := newTestBuilder(t, d)
		b.pages = newPageFlow(b, office.Options{Margins: tc.m})
		b.document(odfBody(b))
		if b.err != nil {
			t.Fatalf("%s: %v", tc.name, b.err)
		}
		box := b.pages.buildGeom(b.styles.Master("Standard"), false, true, true).box
		inset := box.Frame.Inset
		if !near(box.Margin[css.Top], tc.body[0], 0.1) || !near(box.Margin[css.Left], tc.body[1], 0.1) ||
			!near(inset[css.Top], tc.frame[0], 0.1) || !near(inset[css.Left], tc.frame[1], 0.1) {
			t.Errorf("%s: body at %v, border at %v, want %v and %v down and in", tc.name, box.Margin, inset, tc.body, tc.frame)
		}
	}
}

// headedDoc returns a document of n pages under header and footer.
func headedDoc(header, footer string, n int) doc {
	return doc{
		styles:      `<text:list-style style:name="L"><text:list-level-style-number text:level="1" style:num-format="1" style:num-suffix="."/></text:list-style>`,
		autoStyles:  `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm"/></style:page-layout>`,
		masters:     `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header>` + header + `</style:header><style:footer>` + footer + `</style:footer></style:master-page>`,
		contentAuto: `<style:style style:name="pb" style:family="paragraph" style:parent-style-name="Standard"><style:paragraph-properties fo:break-before="page"/></style:style>`,
		body:        `<text:p>a</text:p>` + strings.Repeat(`<text:p text:style-name="pb">a</text:p>`, n-1),
	}
}

// TestMargins_NumbersOfTheirOwn numbers the lists and headings of a header
// from the first on every page, and the body's as if the header had none.
func TestMargins_NumbersOfTheirOwn(t *testing.T) {
	t.Parallel()
	const list = `<text:list text:style-name="L" text:continue-numbering="true"><text:list-item><text:p>%</text:p></text:list-item></text:list>`
	d := headedDoc(strings.Replace(list, "%", "head <text:page-number/>", 1)+`<text:h text:outline-level="1">Head</text:h>`, "", 2)
	d.styles += `<text:outline-style style:name="Outline"><text:outline-level-style text:level="1" style:num-format="1" style:num-suffix="."/></text:outline-style>`
	d.body += strings.Replace(list, "%", "body", 1) + `<text:h text:outline-level="1">Body</text:h>`
	doc := convertDoc(t, d.pack(t), office.Options{})
	if len(doc.Pages) != 2 || len(doc.Outline) != 1 {
		t.Fatalf("%d pages and %d bookmarks, want 2 and 1", len(doc.Pages), len(doc.Outline))
	}
	for i, pg := range doc.Pages {
		for _, l := range strings.Split(pageText(pg), "\n") {
			if l != "a" && !strings.HasPrefix(l, "1.") {
				t.Errorf("page %d: line %q, want it numbered 1.", i, l)
			}
		}
	}
}

// TestMargins_Shared lays out once the header and footer that show nothing
// of the page, gives each page links of its own, and lays out anew those
// that show its number.
func TestMargins_Shared(t *testing.T) {
	t.Parallel()
	const link = `<text:p><text:a xlink:href="https://example.com/">Site</text:a></text:p>`
	box := func(content string) string {
		return `<text:p><draw:frame text:anchor-type="paragraph" svg:width="3cm" svg:height="1cm"><draw:text-box><text:p>` + content + `</text:p></draw:text-box></draw:frame></text:p>`
	}
	for name, tc := range map[string]struct {
		footer string
		shared bool
	}{
		"text":         {`<text:p>Static</text:p>`, true},
		"drawing":      {box("Static"), true},
		"number":       {`<text:p><text:page-number/></text:p>`, false},
		"count":        {`<text:p><text:page-count/></text:p>`, false},
		"continuation": {`<text:p><text:page-continuation text:select-page="next" text:string-value="more"/></text:p>`, false},
		"text box":     {box("<text:page-number/>"), false},
	} {
		b := newTestBuilder(t, headedDoc(link, tc.footer, 1))
		b.pages.start("Standard", 0)
		var content, front [4]typeset.Fragment
		var links [4]typeset.Link
		for i := range content {
			b.pages.pageFor(layout.PageInfo{Index: i})
		}
		for i := range content {
			c := b.pages.marginContent(layout.PageInfo{Index: i}, 4)
			fr := b.pages.marginFront(layout.PageInfo{Index: i})
			l := b.pages.marginLinks(layout.PageInfo{Index: i})
			if len(c) == 0 || len(l) != 1 || (len(fr) > 0) != strings.Contains(tc.footer, "draw:frame") {
				t.Fatalf("%s: page %d: %d fragments, %d over the body, %d links", name, i, len(c), len(fr), len(l))
			}
			content[i], links[i] = c[0], l[0]
			if len(fr) > 0 {
				front[i] = fr[0]
			}
		}
		// The pages between are the first and a right one.
		if shared := content[1] == content[3]; shared != tc.shared {
			t.Errorf("%s: margins shared %v, want %v", name, shared, tc.shared)
		}
		if front[1] != nil && (front[1] == front[3]) != tc.shared {
			t.Errorf("%s: drawings shared %v, want %v", name, front[1] == front[3], tc.shared)
		}
		if p := links[1].Parent; p == nil || p == links[3].Parent {
			t.Errorf("%s: the links of two pages share the element %v", name, p)
		}
	}
}

// TestMargins_TextsOfShapes measures a header that holds a shape the body's
// text wraps around, the areas it leaves the body, and draws it: the builder
// keeps none of the texts of its shapes, which it holds for those of the body.
func TestMargins_TextsOfShapes(t *testing.T) {
	t.Parallel()
	shape := `<text:p>Head<draw:custom-shape draw:style-name="w" text:anchor-type="paragraph" svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="5cm"><text:p>text</text:p><draw:enhanced-geometry svg:viewBox="0 0 1 1" draw:enhanced-path="M 0 0 L 1 0 1 1 0 1 Z N"/></draw:custom-shape></text:p>`
	d := headedDoc(shape, `<text:p/>`, 1)
	d.autoStyles += `<style:style style:name="w" style:family="graphic"><style:graphic-properties style:wrap="parallel" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"/></style:style>`
	b := newTestBuilder(t, d)
	b.pages.start("Standard", 0)
	b.pages.pageFor(layout.PageInfo{})
	g := b.pages.entries[0].geom
	if b.pages.measure(g.header, 1); len(b.sized) != 0 {
		t.Errorf("%d texts kept of a header measured", len(b.sized))
	}
	if x := b.pages.hfExclusions(g); x == nil || len(*x) == 0 || len(b.sized) != 0 {
		t.Errorf("%d texts kept of a header whose areas are %v, want some areas", len(b.sized), x)
	}
	if b.pages.marginContent(layout.PageInfo{}, 1) == nil || len(b.sized) != 0 {
		t.Errorf("%d texts kept of a header drawn", len(b.sized))
	}
}

// TestMargins_NotLaidOut leaves out, with one warning, a header that no font
// of the index draws.
func TestMargins_NotLaidOut(t *testing.T) {
	t.Parallel()
	b := newTestBuilder(t, headedDoc(`<text:p>Head</text:p>`, `<text:p>Foot</text:p>`, 1))
	b.pages.start("Standard", 0)
	b.pages.pageFor(layout.PageInfo{})
	none, err := text.NewFonts(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.fonts = none; b.pages.marginContent(layout.PageInfo{}, 1) != nil {
		t.Error("a header drawn without a font")
	}
	b.pages.measure(b.pages.entries[0].geom.header, 1)
	if b.err != nil || len(b.warnings) != 1 || b.warnings[0].Code != warn.TextNotLaidOut || b.warnings[0].Effect != warn.Omitted {
		t.Errorf("error %v, warnings %+v, want one for the header", b.err, b.warnings)
	}
}
