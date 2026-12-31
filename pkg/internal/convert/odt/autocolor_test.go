package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestAutoColor locks that text of the automatic colour prints white on a
// dark background, its own, its paragraph's or its cell's, and black on a
// light one, and that a stated colour stays (see [builder.autoColor]).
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
