package odt

import (
	"bytes"
	"image"
	"image/png"
	"maps"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestAutoColor locks that text of the automatic colour prints white on a
// dark background, its own, its paragraph's or its cell's, and black on a
// light one, and that a stated colour stays (see [builder.runStyle]).
func TestAutoColor(t *testing.T) {
	auto := `<style:style style:name="Dark" style:family="paragraph"><style:paragraph-properties fo:background-color="#bf819e"/></style:style>` +
		`<style:style style:name="Light" style:family="paragraph"><style:paragraph-properties fo:background-color="#ffff99"/></style:style>` +
		`<style:style style:name="Red" style:family="text"><style:text-properties fo:color="#ff0000"/></style:style>` +
		`<style:style style:name="Hi" style:family="text"><style:text-properties fo:background-color="#000080"/></style:style>` +
		`<style:style style:name="C" style:family="table-cell"><style:table-cell-properties fo:background-color="#333333"/></style:style>`
	body := `<text:p text:style-name="Dark">DARK <text:span text:style-name="Red">RED</text:span></text:p>` +
		`<text:p text:style-name="Light">LIGHT <text:span text:style-name="Hi">HIGH</text:span></text:p>` +
		`<text:p>PLAIN</text:p>` +
		`<table:table><table:table-column/><table:table-row><table:table-cell table:style-name="C"><text:p>CELL</text:p></table:table-cell></table:table-row></table:table>`
	pg := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
	white, black, red := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{A: 1}, typeset.Color{R: 1, A: 1}
	want := map[string]typeset.Color{"DARK": white, "RED": red, "LIGHT": black, "HIGH": white, "PLAIN": black, "CELL": white}
	got := wordColors(pg.Content)
	for word, c := range want {
		if g, ok := got[word]; !ok || g != c {
			t.Errorf("%s: color %+v (found %v), want %+v", word, g, ok, c)
		}
	}
}

// wordColors returns the color of each run of text of frags, by its text.
func wordColors(frags []typeset.Fragment) map[string]typeset.Color {
	got := map[string]typeset.Color{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				var sb strings.Builder
				for gi := range v.Glyphs {
					sb.WriteString(v.GlyphText(gi))
				}
				got[strings.TrimSpace(sb.String())] = v.Color
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(frags)
	return got
}

// TestAutoColor_Filled checks that text of the automatic color prints white in
// a text frame and in a drawing shape of a dark fill, black in one of a light
// fill inside a dark cell, and in the color of the text around it in one
// without a fill, or of one that is not drawn.
func TestAutoColor_Filled(t *testing.T) {
	t.Parallel()
	const (
		frame  = `<draw:frame draw:style-name="s" text:anchor-type="as-char" svg:width="4cm" svg:height="1cm"><draw:text-box><text:p>WORD</text:p></draw:text-box></draw:frame>`
		rect   = `<draw:rect draw:style-name="s" text:anchor-type="as-char" svg:width="4cm" svg:height="1cm"><text:p>WORD</text:p></draw:rect>`
		bare   = `<draw:frame draw:style-name="b" text:anchor-type="as-char" svg:width="4cm" svg:height="1cm"><draw:text-box><text:p>WORD</text:p></draw:text-box></draw:frame>`
		black1 = `iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR42mNgAAAAAgAB5Sfe/AAAAABJRU5ErkJggg==`
	)
	white, black := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{A: 1}
	for _, tt := range []struct {
		name, box, fill string
		cell            bool
		want            typeset.Color
	}{
		{"dark frame", frame, `draw:fill="solid" draw:fill-color="#202020"`, false, white},
		{"frame of a dark background", frame, `fo:background-color="#202020"`, false, white},
		{"dark gradient", frame, `draw:fill="gradient" draw:fill-gradient-name="g"`, false, white},
		{"faint frame", frame, `draw:fill="solid" draw:fill-color="#202020" draw:opacity="10%"`, false, black},
		{"light frame in a dark cell", frame, `draw:fill="solid" draw:fill-color="#ffff00"`, true, black},
		{"frame of a gradient the document lacks", frame, `draw:fill="gradient" draw:fill-gradient-name="none" draw:fill-color="#202020"`, false, black},
		{"frame of a dark picture that is not drawn", bare, `draw:fill="bitmap" draw:fill-image-name="i"`, false, black},
		{"dark shape", rect, `draw:fill="solid" draw:fill-color="#202020"`, false, white},
		{"shape of the default color", rect, "", true, black},
		{"shape without a fill in a dark cell", rect, `draw:fill="none"`, true, white},
	} {
		body := `<text:p>` + tt.box + `</text:p>`
		if tt.cell {
			body = `<table:table><table:table-column/><table:table-row><table:table-cell table:style-name="C">` + body + `</table:table-cell></table:table-row></table:table>`
		}
		pg := convertDoc(t, doc{
			styles: `<draw:gradient draw:name="g" draw:style="linear" draw:start-color="#000000" draw:end-color="#808080"/><draw:fill-image draw:name="i"><office:binary-data>` + black1 + `</office:binary-data></draw:fill-image><style:style style:name="Frame" style:family="graphic"/>`,
			contentAuto: `<style:style style:name="s" style:family="graphic" style:parent-style-name="Frame"><style:graphic-properties ` + tt.fill + `/></style:style>` +
				`<style:style style:name="b" style:family="graphic"><style:graphic-properties ` + tt.fill + `/></style:style>` +
				`<style:style style:name="C" style:family="table-cell"><style:table-cell-properties fo:background-color="#333333"/></style:style>`,
			body: body,
		}.pack(t), office.Options{}).Pages[0]
		if got, ok := wordColors(pg.Content)["WORD"]; !ok || got != tt.want {
			t.Errorf("%s: color %v (found %v), want %v", tt.name, got, ok, tt.want)
		}
	}
}

// autoColorPage is the page layout name of the attributes fill and the element
// picture, 12 cm wide and tall, with a header, and its drawing-page style, its
// name after a d.
func autoColorPage(name, fill, picture string) string {
	return `<style:page-layout style:name="` + name + `"><style:page-layout-properties fo:page-width="12cm" fo:page-height="12cm" fo:margin="0.5cm" ` + fill + `>` + picture + `</style:page-layout-properties>` +
		`<style:header-style><style:header-footer-properties fo:min-height="0.5cm"/></style:header-style></style:page-layout>` +
		`<style:style style:name="d` + name + `" style:family="drawing-page"><style:drawing-page-properties draw:background-size="full" ` + fill + `/></style:style>`
}

// TestAutoColor_Page checks that text of the automatic color, and what is
// drawn with it, prints white on a page whose background is dark and black on
// another, and that on both, text of a color of its own and text on a nearer
// background keep theirs.
func TestAutoColor_Page(t *testing.T) {
	t.Parallel()
	const (
		styles = `<draw:gradient draw:name="g" draw:style="linear" draw:start-color="#101030" draw:end-color="#303060"/>` +
			`<draw:hatch draw:name="h" draw:style="single" draw:color="#8080c0" draw:distance="0.3cm" draw:rotation="450"/>` +
			`<draw:opacity draw:name="o" draw:style="linear" draw:start="100%" draw:end="60%"/>` +
			`<draw:fill-image draw:name="i" xlink:href="Pictures/black.png"/>` +
			`<style:style style:name="Frame" style:family="graphic"/>`
		auto = `<style:style style:name="Black" style:family="text"><style:text-properties fo:color="#000000"/></style:style>` +
			`<style:style style:name="Both" style:family="text"><style:text-properties fo:color="#000000" style:use-window-font-color="true"/></style:style>` +
			`<style:style style:name="High" style:family="text"><style:text-properties fo:background-color="#ffff00"/></style:style>` +
			`<style:style style:name="Clear" style:family="paragraph"><style:paragraph-properties fo:background-color="transparent"/></style:style>` +
			`<style:style style:name="Drop" style:family="paragraph"><style:paragraph-properties><style:drop-cap style:lines="2" style:length="4"/></style:paragraph-properties></style:style>` +
			`<style:style style:name="Cell" style:family="table-cell"><style:table-cell-properties fo:background-color="#ffffff"/></style:style>` +
			`<style:style style:name="Row" style:family="table-row"><style:table-row-properties fo:background-color="#ffffcc"/></style:style>` +
			`<style:style style:name="Table" style:family="table"><style:table-properties fo:background-color="#ffffcc"/></style:style>` +
			`<style:style style:name="Sect" style:family="section"><style:section-properties fo:background-color="#ffffcc"/></style:style>` +
			`<style:style style:name="Night" style:family="section"><style:section-properties fo:background-color="#101030"/></style:style>` +
			`<style:style style:name="Box" style:family="graphic" style:parent-style-name="Frame"><style:graphic-properties draw:fill="none"/></style:style>` +
			`<style:style style:name="Tabs" style:family="paragraph"><style:paragraph-properties><style:tab-stops><style:tab-stop style:position="2cm" style:leader-style="dotted" style:leader-text="."/></style:tab-stops></style:paragraph-properties></style:style>` +
			`<text:list-style style:name="L"><text:list-level-style-number text:level="1" style:num-format="1" style:num-suffix="."><style:list-level-properties text:min-label-width="0.5cm"/></text:list-level-style-number></text:list-style>`
		cell = `<table:table-cell><text:p>`
		end  = `</text:p></table:table-cell></table:table-row></table:table>`
		body = `<text:p text:style-name="Drop">DROP cap</text:p><text:p>AUTO<text:span text:style-name="Black">BLACK</text:span><text:span text:style-name="Both">BOTH</text:span><text:span text:style-name="High">HIGH</text:span></text:p>` +
			`<text:p text:style-name="Clear">CLEAR<text:note text:note-class="footnote"><text:note-citation>7</text:note-citation><text:note-body><text:p>NOTE</text:p></text:note-body></text:note></text:p>` +
			`<table:table><table:table-column/><table:table-row><table:table-cell table:style-name="Cell"><text:p>CELL` + end +
			`<table:table><table:table-column/><table:table-row table:style-name="Row">` + cell + `ROW` + end +
			`<table:table table:style-name="Table"><table:table-column/><table:table-row>` + cell + `TABLE` + end +
			`<table:table><table:table-column/><table:table-row>` + cell + `OPEN` + end +
			`<text:section text:style-name="Sect"><text:p>SECT</text:p></text:section><text:section text:style-name="Night"><text:p>NIGHT</text:p></text:section>` +
			`<text:p text:style-name="Tabs">X<text:tab/></text:p>` +
			`<text:list text:style-name="L"><text:list-item><text:p>ITEM</text:p></text:list-item></text:list>` +
			`<text:p><draw:frame draw:style-name="Box" text:anchor-type="as-char" svg:width="4cm" svg:height="1cm"><draw:text-box><text:p>BOX</text:p></draw:text-box></draw:frame></text:p>` +
			`<text:p><draw:frame draw:name="one" draw:style-name="Box" text:anchor-type="paragraph" svg:width="4cm" svg:height="1cm"><draw:text-box draw:chain-next-name="two"><text:p>LINKED</text:p></draw:text-box></draw:frame>` +
			`<draw:frame draw:name="two" draw:style-name="Box" text:anchor-type="paragraph" svg:x="8cm" svg:width="4cm" svg:height="1cm"><draw:text-box/></draw:frame></text:p>`
	)
	white, black := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{A: 1}
	keep := map[string]typeset.Color{"BLACK": black, "HIGH": black, "CELL": black, "ROW": black, "TABLE": black, "SECT": black, "NIGHT": white}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, fill string
		want       typeset.Color
	}{
		{"none", "", black},
		{"color", `draw:fill="solid" draw:fill-color="#202040"`, white},
		{"background color alone", `fo:background-color="#202040"`, white},
		{"gradient", `draw:fill="gradient" draw:fill-gradient-name="g"`, white},
		{"gradient the document lacks", `draw:fill="gradient" draw:fill-gradient-name="none" draw:fill-color="#202040"`, black},
		{"gradient the document lacks over a dark color", `draw:fill="gradient" draw:fill-gradient-name="none" fo:background-color="#202040"`, white},
		{"hatch", `draw:fill="hatch" draw:fill-color="#202040" draw:fill-hatch-name="h" draw:fill-hatch-solid="true"`, white},
		{"fading gradient", `draw:fill="gradient" draw:fill-gradient-name="g" draw:opacity-name="o"`, white},
		{"faint color", `draw:fill="solid" draw:fill-color="#202040" draw:opacity="10%"`, black},
		{"dark picture", `draw:fill="bitmap" draw:fill-image-name="i"`, black},
		{"picture over a dark color", `fo:background-color="#202040"`, black},
	} {
		under := ""
		if strings.HasPrefix(tt.name, "picture") {
			under = `<style:background-image xlink:href="Pictures/black.png"/>`
		}
		d := doc{
			styles: styles, autoStyles: autoColorPage("p", tt.fill, under), contentAuto: auto, body: body,
			masters:  `<style:master-page style:name="Standard" style:page-layout-name="p" draw:style-name="dp"><style:header><text:p>HEAD</text:p></style:header></style:master-page>`,
			pictures: map[string][]byte{"Pictures/black.png": picture.Bytes()},
		}
		got := map[string]typeset.Color{}
		for _, pg := range convertDoc(t, d.pack(t), office.Options{}).Pages {
			maps.Copy(got, wordColors(pg.Content))
		}
		leader := ""
		for word := range got {
			if strings.HasPrefix(word, "...") {
				leader = word
			}
		}
		for _, word := range []string{"DROP", "AUTO", "BLACK", "BOTH", "HIGH", "CLEAR", "7", "NOTE", "CELL", "ROW", "TABLE", "OPEN", "SECT", "NIGHT", leader, "1.", "ITEM", "BOX", "LINKED", "HEAD"} {
			want, ok := keep[word]
			if !ok {
				want = tt.want
			}
			if c, ok := got[word]; !ok || c != want {
				t.Errorf("%s: %q is %v (found %v), want %v", tt.name, word, c, ok, want)
			}
		}
	}
}

// TestAutoColor_PageTurns checks that a paragraph that runs on from a dark
// page to a light one prints white on the first and black on the second, in
// columns as across the page, with the underline drawn in its color and the
// footnote of the last page, and that an underline of #000000 stays black on
// every page.
func TestAutoColor_PageTurns(t *testing.T) {
	t.Parallel()
	white, black := typeset.Color{R: 1, G: 1, B: 1, A: 1}, typeset.Color{A: 1}
	for _, tt := range []struct {
		name, line, open, end string
		first                 typeset.Color
	}{
		{"across the page", "font-color", "", "", white},
		{"in columns", "font-color", `<text:section text:style-name="Cols">`, `</text:section>`, white},
		{"under a black line", "#000000", "", "", black},
	} {
		words := strings.Repeat("word ", 400)
		const note = `<text:note text:note-class="footnote"><text:note-citation>7</text:note-citation><text:note-body><text:p>note</text:p></text:note-body></text:note>`
		res := convertDoc(t, doc{
			autoStyles: autoColorPage("p", `draw:fill="solid" draw:fill-color="#202040"`, "") + autoColorPage("q", "", ""),
			masters: `<style:master-page style:name="Standard" style:page-layout-name="p" draw:style-name="dp" style:next-style-name="Light"/>` +
				`<style:master-page style:name="Light" style:page-layout-name="q"/>`,
			contentAuto: `<style:style style:name="U" style:family="text"><style:text-properties style:text-underline-style="solid" style:text-underline-width="auto" style:text-underline-color="` + tt.line + `"/></style:style>` +
				`<style:style style:name="Cols" style:family="section"><style:section-properties><style:columns fo:column-count="2"><style:column style:rel-width="1*"/><style:column style:rel-width="1*"/></style:columns></style:section-properties></style:style>`,
			body: tt.open + `<text:p><text:span text:style-name="U">` + words + `</text:span>` + note + `</text:p>` + tt.end,
		}.pack(t), office.Options{})
		if len(res.Pages) < 2 {
			t.Fatalf("%s: %d pages, want 2", tt.name, len(res.Pages))
		}
		for i, pg := range res.Pages {
			text, line := black, black
			if i == 0 {
				text, line = white, tt.first
			}
			texts, lines := inkColors(pg.Content)
			if len(texts) != 1 || !texts[text] || len(lines) != 1 || !lines[line] {
				t.Errorf("%s: page %d has text of %v and lines of %v, want %v and %v", tt.name, i+1, texts, lines, text, line)
			}
		}
	}
}

// inkColors returns the colors of the text of frags and those of its lines,
// the filled paths at most 2 points tall.
func inkColors(frags []typeset.Fragment) (texts, lines map[typeset.Color]bool) {
	texts, lines = map[typeset.Color]bool{}, map[typeset.Color]bool{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				texts[v.Color] = true
			case *typeset.Path:
				if v.Fill != nil && len(v.Ops) > 2 && v.Ops[2].P[0].Y-v.Ops[0].P[0].Y < 2 {
					lines[v.Fill.Color] = true
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(frags)
	return texts, lines
}
