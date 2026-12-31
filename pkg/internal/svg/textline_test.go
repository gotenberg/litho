package svg

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// lineFonts returns an index holding a font of glyphs an em wide, that kerns
// the pairs AV and VA by a fifth of an em, half of it before the second letter's
// own place, joins f and i, and has Hebrew and
// Arabic letters, unjoined.
func lineFonts(t *testing.T) *text.Fonts {
	t.Helper()
	words := func(v ...uint16) []byte {
		var b []byte
		for _, w := range v {
			b = binary.BigEndian.AppendUint16(b, w)
		}
		return b
	}
	var glyphs []fontbuild.Glyph
	for _, r := range " AVfi!()אבגדبت" {
		glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("u%04X", r), Unicode: r, Advance: 1000, Empty: r == ' '})
	}
	glyphs = append(glyphs, fontbuild.Glyph{Name: "f_i", Advance: 1000})
	const (
		gidA, gidV, gidF, gidI = 2, 3, 4, 5
		pull                   = 0x10000 - 200
	)
	gidLigature := uint16(len(glyphs)) //nolint:gosec // a dozen glyphs, after .notdef
	font := fontbuild.TrueType{
		PostScriptName: "Line", Family: "Line", Subfamily: "Regular", NotdefAdvance: 500, Glyphs: glyphs,
		Extra: map[string][]byte{
			// One table of two pairs (OpenType, kern).
			"kern": words(0, 1, 0, 26, 1, 2, 12, 1, 0, gidA, gidV, pull, gidV, gidA, pull),
			// The liga feature of every script, one lookup of one ligature
			// (OpenType, GSUB).
			"GSUB": words(1, 0, 10, 30, 44,
				1, 'D'<<8|'F', 'L'<<8|'T', 8, 4, 0, 0, 0xffff, 1, 0,
				1, 'l'<<8|'i', 'g'<<8|'a', 8, 0, 1, 0,
				1, 4, 4, 0, 1, 8,
				1, 18, 1, 8, 1, 4, gidLigature, 2, gidI, 1, 1, gidF),
		},
	}.Build()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "line.ttf"), font, 0o600); err != nil {
		t.Fatal(err)
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// lineOf returns the characters of a drawing of body, in a font of 10px of
// fonts, in the order they are drawn, each with its left edge and, where it is
// not on the baseline of the drawing, its own.
func lineOf(t *testing.T, fonts *text.Fonts, body string, ctx Context) string {
	t.Helper()
	d, err := Parse(context.Background(), []byte(`<svg width="200" height="100" font-family="Line" font-size="10">`+body+`</svg>`), Options{Fonts: fonts, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	eachShownIn(d, func(f typeset.Fragment, m typeset.Matrix, _ bool) {
		run, ok := f.(*typeset.Text)
		if !ok {
			return
		}
		for i, g := range run.Glyphs {
			at := m.Apply(typeset.Point{X: run.Origin.X + g.X, Y: run.Origin.Y + run.GlyphY(i)})
			s := fmt.Sprintf("%s %g", string(run.GlyphText(i)), math.Round(at.X*100)/100+0)
			if y := math.Round(at.Y*100) / 100; y != 0 {
				s += fmt.Sprintf(",%g", y)
			}
			out = append(out, s)
		}
	})
	if w := d.Warnings(); len(w) > 0 {
		t.Errorf("%s: warnings %v, want none", body, w)
	}
	return strings.Join(out, " ")
}

// TestDraw_TextShapesAsOneLine checks that what moves, paints or links some
// letters of a text parts neither a kerned pair nor a ligature of its font, and
// that a place of their own does.
func TestDraw_TextShapesAsOneLine(t *testing.T) {
	t.Parallel()
	fonts := lineFonts(t)
	for _, tt := range []struct{ text, want string }{
		{`<text>AVA</text>`, "A 0 V 8 A 16"},
		{`<text dx="0 0 5">AVA</text>`, "A 0 V 8 A 21"},
		{`<text dx="0 0 0">AVA</text>`, "A 0 V 8 A 16"},
		{`<text dx="3 5 5">AVA</text>`, "A 3 V 16 A 29"},
		{`<text dy="0 5 -5">AVA</text>`, "A 0 V 8,5 A 16"},
		{`<text>A<tspan dx="5">V<tspan dx="5">A</tspan></tspan></text>`, "A 0 V 13 A 26"},
		{`<text>A<tspan fill="red">VA</tspan></text>`, "A 0 V 8 A 16"},
		{`<text>A<a href="#x">V</a>A</text>`, "A 0 V 8 A 16"},
		{`<text>A<tspan font-size="20">V</tspan>A</text>`, "A 0 V 10 A 30"},
		{`<text>A<tspan font-size="0">V</tspan>A</text>`, "A 0 A 10"},
		{`<text x="0 30">AVA</text>`, "A 0 V 30 A 38"},
		{`<text y="0 5">AVA</text>`, "A 0 V 10,5 A 18,5"},
		{`<text x="50" dx="0 5" text-anchor="end">AVA</text>`, "A 19 V 32 A 40"},
		{`<text x="50" dx="0 5" text-anchor="middle">AVA</text>`, "A 34.5 V 47.5 A 55.5"},
		{`<text x="50" dx="0 -30">AV</text>`, "A 71 V 49"},
		{`<text x="50" dx="0 -30" text-anchor="end">AV</text>`, "A 41 V 19"},
		{`<text dx="0 5" letter-spacing="2">AVA</text>`, "A 0 V 15 A 25"},
		{`<text dx="0 6" textLength="38">AVA</text>`, "A 0 V 17 A 28"},
		{`<text>fi!</text>`, "fi 0 ! 10"},
		{`<text dx="0 5">fi!</text>`, "fi 0 ! 15"},
		{`<text dx="0 0 5">fi!</text>`, "fi 0 ! 15"},
		{`<text>f<tspan fill="red">i</tspan>!</text>`, "fi 0 ! 10"},
		{`<text x="0 20">fi!</text>`, "f 0 i 20 ! 30"},
		{`<path id="p" d="M0 0H100" fill="none"/><text dx="0 5"><textPath href="#p">AVA</textPath></text>`, "A 0 V 13 A 21"},
		{`<path id="q" d="M0 0H200" fill="none"/><text><textPath href="#q" text-anchor="middle" startOffset="50">AV<tspan x="60">AV</tspan></textPath></text>`, "A 41 V 49 A 101 V 109"},
	} {
		if got := lineOf(t, fonts, tt.text, Context{}); got != tt.want {
			t.Errorf("%s\ndraws %s\nwant  %s", tt.text, got, tt.want)
		}
	}
}

// TestDraw_MixedTextCountsOnce checks that a text whose line parts its
// characters counts as many elements visited as one it keeps together.
func TestDraw_MixedTextCountsOnce(t *testing.T) {
	t.Parallel()
	fonts := lineFonts(t)
	counts := map[int]bool{}
	for _, text := range []string{`<tspan>AV</tspan><tspan fill="red">AV</tspan>`, `<tspan>Aא</tspan><tspan fill="red">בA</tspan>`} {
		d, err := Parse(context.Background(), []byte(`<svg width="200" height="100" font-family="Line" font-size="10"><text>`+text+`</text></svg>`), Options{Fonts: fonts})
		if err != nil {
			t.Fatal(err)
		}
		r := newRenderer(context.Background(), d, 200, 100, identity)
		r.root()
		counts[r.count] = true
	}
	if len(counts) != 1 {
		t.Errorf("elements visited %v, want as many for both", counts)
	}
}

// TestDraw_TextDirection checks the order and the anchor of a text of each
// direction, whose letters are 10 px wide.
func TestDraw_TextDirection(t *testing.T) {
	t.Parallel()
	const (
		path = `<path id="p" d="M10 0H150" fill="none"/>`
		rtl  = ` direction="rtl"`
	)
	fonts := lineFonts(t)
	for _, tt := range []struct{ text, want string }{
		// The text after the Hebrew stays on its right, whatever comes first.
		{`<text x="50">אב!</text>`, "ב 50 א 60 ! 70"},
		{`<text x="50" direction="ltr">بت! fA</text>`, "ت 50 ب 60 ! 70   80 f 90 A 100"},
		{`<text x="50"` + rtl + `>אב!</text>`, "! 20 ב 30 א 40"},
		{`<text x="50"` + rtl + `>بت!</text>`, "! 20 ت 30 ب 40"},
		{`<text x="50"` + rtl + `>f!</text>`, "! 30 f 40"},
		{`<text x="50"` + rtl + `>(אf)</text>`, ") 10 f 20 א 30 ( 40"},
		{`<text x="50" text-anchor="middle"` + rtl + `>אב!</text>`, "! 35 ב 45 א 55"},
		{`<text x="50" text-anchor="end"` + rtl + `>אב!</text>`, "! 50 ב 60 א 70"},
		{`<text transform="translate(50)"` + rtl + `>אב!</text>`, "! 20 ב 30 א 40"},
		{`<text x="50" text-anchor="end">אב!</text>`, "ב 20 א 30 ! 40"},
		{`<text x="50" style="direction:RTL">f!</text>`, "! 30 f 40"},
		{`<text x="50" direction="up">f!</text>`, "f 50 ! 60"},
		{`<text x="50" dir="rtl">f!</text>`, "f 50 ! 60"},
		{`<g` + rtl + `><text x="50">f!</text></g>`, "! 30 f 40"},
		{`<g` + rtl + `><text x="50" direction="initial">f!</text></g>`, "f 50 ! 60"},
		{`<g` + rtl + `><text x="50" style="all:initial;font:10px Line">f!</text></g>`, "! 30 f 40"},
		// The order is that of the text element, the anchor that of the tspan.
		{`<text x="50">A<tspan` + rtl + `>f!</tspan></text>`, "A 50 f 60 ! 70"},
		{`<text>A<tspan x="50"` + rtl + `>f!</tspan></text>`, "A 0 f 30 ! 40"},
		{`<text x="50"` + rtl + `>A<tspan fill="red">!</tspan></text>`, "A 40 ! 30"},
		// What follows runs on to the left.
		{`<text x="90"` + rtl + `>אב<tspan y="5">גד</tspan></text>`, "ב 70 א 80 ד 50,5 ג 60,5"},
		{`<text x="90 40"` + rtl + `>אבג</text>`, "א 80 ג 20 ב 30"},
		{`<text x="90" dx="0 5"` + rtl + `>אב</text>`, "א 80 ב 75"},
		{`<text x="90" textLength="50"` + rtl + `>אבג</text>`, "ג 40 ב 60 א 80"},
		{path + `<text` + rtl + `><textPath href="#p" startOffset="40">אב</textPath>f!</text>`, "ב 30 א 40 ! 140 f 150"},
	} {
		if got := lineOf(t, fonts, tt.text, Context{}); got != tt.want {
			t.Errorf("%s\ndraws %s\nwant  %s", tt.text, got, tt.want)
		}
	}
	const text = `<text x="50">f!</text>`
	if got, want := lineOf(t, fonts, text, Context{RTL: true}), "! 30 f 40"; got != want {
		t.Errorf("inside an element of direction rtl, %s draws %s, want %s", text, got, want)
	}
}
