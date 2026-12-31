package svg

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// shownBoxes returns the box of each glyph of src, in pixels from (0, 50), as
// that of an É of Ahem, a box of the em's width from the baseline up to 0.8 em:
// "x0-x1", and its y0-y1 where it is not that of 10 px text on the baseline.
func shownBoxes(t *testing.T, src string) []string {
	t.Helper()
	num := func(v float64) string { return fmt.Sprintf("%g", math.Round(v*100)/100+0) }
	var out []string
	eachShown(t, src, func(f typeset.Fragment, m typeset.Matrix, _ bool) {
		run, ok := f.(*typeset.Text)
		if !ok {
			return
		}
		for i, g := range run.Glyphs {
			var b bbox
			if x, y := run.Origin.X+g.X, run.Origin.Y+run.GlyphY(i); run.Upright {
				b.addRect(m, x-0.8*run.Size, y-run.Size, 0.8*run.Size, run.Size)
			} else {
				b.addRect(m, x, y-0.8*run.Size, run.Size, 0.8*run.Size)
			}
			s := num(b.x0) + "-" + num(b.x1)
			if y := num(b.y0-50) + "-" + num(b.y1-50); y != "-8-" && y != "-8-0" {
				s += " " + y
			}
			out = append(out, s)
		}
	})
	return out
}

// TestDraw_TextLength holds the fit of a text to its textLength (SVG 2, 11.5):
// the characters are 10 px wide.
func TestDraw_TextLength(t *testing.T) {
	t.Parallel()
	const glyphs = ` lengthAdjust="spacingAndGlyphs"`
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"wider", `<text textLength="50">ÉÉÉ</text>`, []string{"0-10", "20-30", "40-50"}},
		{"narrower", `<text textLength="20">ÉÉÉ</text>`, []string{"0-10", "5-15", "10-20"}},
		{"one character", `<text textLength="50">É</text>`, []string{"0-10"}},
		{"em", `<text textLength="5em">ÉÉÉ</text>`, []string{"0-10", "20-30", "40-50"}},
		{"percentage", `<text textLength="25%">ÉÉÉ</text>`, []string{"0-10", "20-30", "40-50"}},
		{"calc()", `<text textLength="calc(5% + 40px)">ÉÉÉ</text>`, []string{"0-10", "20-30", "40-50"}},
		{"zero", `<text textLength="0">ÉÉ</text>`, []string{"0-10", "10-20"}},
		{"negative", `<text textLength="-50">ÉÉ</text>`, []string{"0-10", "10-20"}},
		{"not valid", `<text textLength="wide">ÉÉ</text>`, []string{"0-10", "10-20"}},
		{"a lengthAdjust in another case", `<text textLength="30" lengthAdjust="SPACINGANDGLYPHS">ÉÉ</text>`, []string{"0-10", "20-30"}},
		{"on spaced letters", `<text textLength="50" letter-spacing="5">ÉÉÉ</text>`, []string{"0-10", "17.5-27.5", "35-45"}},
		{"middle", `<text x="100" text-anchor="middle" textLength="50">ÉÉÉ</text>`, []string{"75-85", "95-105", "115-125"}},
		{"end", `<text x="100" text-anchor="end" textLength="50">ÉÉÉ</text>`, []string{"50-60", "70-80", "90-100"}},
		{"across tspans", `<text textLength="70">É<tspan font-size="20">É</tspan>É</text>`, []string{"0-10", "25-45 -16-0", "60-70"}},
		{"dx counts", `<text textLength="70">É<tspan dx="20">É</tspan>É</text>`, []string{"0-10", "40-50", "60-70"}},
		{"x does not", `<text textLength="50">É<tspan x="80">É</tspan>É</text>`, []string{"0-10", "80-90", "100-110"}},
		{"a tspan leaves its room after it", `<text>É<tspan textLength="40">ÉÉ</tspan>É</text>`, []string{"0-10", "10-20", "40-50", "70-80"}},
		{"an inner one is a character", `<text textLength="90">É<tspan textLength="20">ÉÉ</tspan>É</text>`, []string{"0-10", "35-45", "70-80", "80-90"}},
		{"past the largest font size", `<g transform="scale(.005)"><text font-size="2000" textLength="10000">ÉÉÉ</text></g>`, []string{"0-10", "20-30", "40-50"}},
		{"on a path", `<path id="p" d="M0 0H100" fill="none"/><text textLength="50"><textPath href="#p" text-anchor="end" startOffset="100%">ÉÉÉ</textPath></text>`, []string{"50-60", "70-80", "90-100"}},

		{"glyphs wider", `<text textLength="60"` + glyphs + `>ÉÉÉ</text>`, []string{"0-20", "20-40", "40-60"}},
		{"glyphs narrower", `<text textLength="15"` + glyphs + `>ÉÉÉ</text>`, []string{"0-5", "5-10", "10-15"}},
		{"glyphs, one character", `<text x="5" textLength="60"` + glyphs + `>É</text>`, []string{"5-65"}},
		{"glyphs, middle", `<text x="100" text-anchor="middle" textLength="60"` + glyphs + `>ÉÉÉ</text>`, []string{"70-90", "90-110", "110-130"}},
		{"glyphs, across tspans", `<text textLength="80"` + glyphs + `>É<tspan font-size="20">É</tspan>É</text>`, []string{"0-20", "20-60 -16-0", "60-80"}},
		{"glyphs, x", `<text textLength="60"` + glyphs + `>É<tspan x="80">É</tspan>É</text>`, []string{"0-20", "80-100", "100-120"}},
		{"glyphs around spacing", `<text textLength="100"` + glyphs + `>É<tspan textLength="40">ÉÉ</tspan></text>`, []string{"0-20", "20-30", "80-90"}},
		{"spacing around glyphs", `<text textLength="70">É<tspan textLength="40"` + glyphs + `>ÉÉ</tspan></text>`, []string{"0-10", "30-50", "70-90"}},
		{"glyphs past the largest font size", `<g transform="scale(.005)"><text x="1000" font-size="2000" textLength="12000"` + glyphs + `>ÉÉÉ</text></g>`, []string{"5-25", "25-45", "45-65"}},
		{"glyphs on a path", `<path id="p" d="M50 0V40" fill="none"/><text textLength="40"` + glyphs + `><textPath href="#p">ÉÉ</textPath></text>`, []string{"50-58 0-20", "50-58 20-40"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shownBoxes(t, ahemText(tt.text)); !slices.Equal(got, tt.want) {
				t.Errorf("glyphs at %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDraw_TextRotate holds the turn a rotate gives each character (SVG 2,
// 11.4.2), clockwise about its origin.
func TestDraw_TextRotate(t *testing.T) {
	t.Parallel()
	// up is a character at x upright, and down one turned by a right angle.
	up := func(x float64) string { return fmt.Sprintf("%g-%g", x, x+10) }
	down := func(x float64) string { return fmt.Sprintf("%g-%g 0-10", x, x+8) }
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"all by the last angle", `<text rotate="90">ÉÉÉ</text>`, []string{down(0), down(10), down(20)}},
		{"a list", `<text rotate="0, 90 0">ÉÉÉÉ</text>`, []string{up(0), down(10), up(20), up(30)}},
		{"half a turn", `<text rotate="180">É</text>`, []string{"-10-0 0-8"}},
		{"back", `<text rotate="-90">É</text>`, []string{"-8-0 -10-0"}},
		{"none", `<text rotate="0">ÉÉ</text>`, []string{up(0), up(10)}},
		{"not valid", `<text rotate="90 right">ÉÉ</text>`, []string{up(0), up(10)}},
		{"no unit", `<text rotate="90deg">ÉÉ</text>`, []string{up(0), up(10)}},
		{"a tspan takes that of its text", `<text rotate="0 90">É<tspan>É</tspan>É</text>`, []string{up(0), down(10), down(20)}},
		{"or its own", `<text rotate="0 0 0 90">É<tspan rotate="90 0">ÉÉ</tspan>É</text>`, []string{up(0), down(10), up(20), down(30)}},
		{"spaces that collapse do not count", `<text rotate="0 0 90 0">É   ÉÉ</text>`, []string{up(0), up(10), down(20), up(30)}},
		{"middle", `<text x="100" text-anchor="middle" rotate="90">ÉÉ</text>`, []string{down(90), down(100)}},
		{"another size", `<text rotate="90"><tspan font-size="20">É</tspan>É</text>`, []string{"0-16 0-20", down(20)}},
		{"a shifted baseline", `<text rotate="90" baseline-shift="5">É</text>`, []string{"0-8 -5-5"}},
		{"on spaced letters", `<text rotate="90" letter-spacing="5">ÉÉ</text>`, []string{down(0), down(15)}},
		{"fitted", `<text rotate="90" textLength="50">ÉÉÉ</text>`, []string{down(0), down(20), down(40)}},
		{"scaled along the line", `<text rotate="90" textLength="40" lengthAdjust="spacingAndGlyphs">ÉÉ</text>`, []string{"0-16 0-10", "20-36 0-10"}},
		{"past the largest font size", `<g transform="scale(.005)"><text font-size="2000" rotate="0 90">ÉÉ</text></g>`, []string{up(0), down(10)}},
		{"about the middle on a path", `<path id="p" d="M0 0H100" fill="none"/><text rotate="90"><textPath href="#p">É</textPath></text>`, []string{"5-13 -5-5"}},
		{"none of a textPath", `<path id="p" d="M0 0H100" fill="none"/><text><textPath href="#p" rotate="90">É</textPath></text>`, []string{up(0)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shownBoxes(t, ahemText(tt.text)); !slices.Equal(got, tt.want) {
				t.Errorf("glyphs at %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDraw_FittedTextParts checks the decorations, the strokes, the paint and
// the clip of a text that is fitted or turned.
func TestDraw_FittedTextParts(t *testing.T) {
	t.Parallel()
	const (
		glyphs   = ` lengthAdjust="spacingAndGlyphs"`
		gradient = `<linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>`
	)
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"a line for each character moved", `<text textLength="30" text-decoration="underline">ÉÉ</text>`, []string{"0-10 1-2 #000000ff", "20-30 1-2 #000000ff", "text"}},
		{"one line scaled", `<text textLength="40"` + glyphs + ` text-decoration="underline">ÉÉ</text>`, []string{"0-40 1-2 #000000ff", "text"}},
		{"a line turned", `<text rotate="90" text-decoration="underline">É</text>`, []string{"-2--1 0-10 #000000ff", "text"}},
		{"a stroke", `<text textLength="20"` + glyphs + ` fill="none" stroke="red">É</text>`, []string{"hollow text pen 2 #ff0000ff"}},
		{"a gradient over the text", gradient + `<text textLength="50" fill="none" stroke="url(#g)">ÉÉ</text>`, []string{"unseen text", "-0.5-50.5 -8.5-0.5 x4 shaded"}},
	} {
		src := ahemText(tt.text)
		if got := shownPaint(t, src); !slices.Equal(got, tt.want) {
			t.Errorf("%s: painted\n%q, want\n%q", tt.name, got, tt.want)
		}
		if w := parse(t, src).Warnings(); len(w) > 0 {
			t.Errorf("%s: warnings %v, want none", tt.name, w)
		}
	}
	// The gradient of a stroke is that of the element, not of each character.
	var ends [][4]float64
	eachShown(t, ahemText(gradient+`<text x="20" rotate="90" fill="none" stroke="url(#g)">ÉÉ</text>`), func(f typeset.Fragment, m typeset.Matrix, _ bool) {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil && p.Fill.Shading != nil {
			sh := p.Fill.Shading
			at := sh.Transform.OrIdentity().Then(m)
			a, b := at.Apply(sh.From), at.Apply(sh.To)
			ends = append(ends, [4]float64{math.Round(a.X), math.Round(a.Y), math.Round(b.X), math.Round(b.Y)})
		}
	})
	if len(ends) != 2 || ends[0] != ends[1] || ends[0][0] != 18 || ends[0][2] != 38 {
		t.Errorf("gradients from %v, want one from 18 to 38 for both characters", ends)
	}
	for _, tt := range []struct {
		text string
		want bbox
	}{
		{`<text id="t" textLength="50">ÉÉ</text>`, bbox{x1: 50, y0: -8}},
		{`<text id="t" textLength="50"` + glyphs + ` text-decoration="underline">ÉÉ</text>`, bbox{x1: 50, y0: -8, y1: 2}},
		{`<text id="t" textLength="50" text-decoration="underline">ÉÉ</text>`, bbox{x1: 50, y0: -8, y1: 2}},
		{`<text id="t" rotate="90">ÉÉ</text>`, bbox{x1: 18, y1: 10}},
	} {
		if got := opsBBox(clipOutline(t, ahemText(tt.text))); math.Abs(got.x0-tt.want.x0)+math.Abs(got.x1-tt.want.x1)+math.Abs(got.y0-tt.want.y0)+math.Abs(got.y1-tt.want.y1) > 1e-6 {
			t.Errorf("%s clips to %v, want %v", tt.text, got, tt.want)
		}
	}
}

// TestDraw_NestedTextLengthsEnd draws a text that many elements inside each
// other fit.
func TestDraw_NestedTextLengthsEnd(t *testing.T) {
	t.Parallel()
	const depth = 200
	src := ahemText(`<text>` + strings.Repeat(`<tspan textLength="100">`, depth) + strings.Repeat("É<tspan>É</tspan>", 2000) + strings.Repeat(`</tspan>`, depth) + `</text>`)
	n := 0
	eachShown(t, src, func(f typeset.Fragment, _ typeset.Matrix, _ bool) {
		if run, ok := f.(*typeset.Text); ok {
			n += len(run.Glyphs)
		}
	})
	if n != 4000 {
		t.Errorf("%d glyphs drawn, want 4000", n)
	}
}
