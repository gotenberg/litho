package svg

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The boxes of a character of 10 px of a text at (100, 0), at y along it: on
// its side on the central baseline, 3 px left of it, on its side on the
// alphabetic one, and upright, its advance the ascent and the descent.
func mixedAt(y float64) string    { return fmt.Sprintf("97-105 %g-%g", y, y+10) }
func sidewaysAt(y float64) string { return fmt.Sprintf("100-108 %g-%g", y, y+10) }
func uprightAt(y float64) string  { return fmt.Sprintf("95-105 %g-%g", y, y+8) }

// TestDraw_WritingMode holds the values of writing-mode and text-orientation
// (CSS Writing Modes 4, 3.1 and 5.1), and the elements that set them.
func TestDraw_WritingMode(t *testing.T) {
	t.Parallel()
	horizontal := []string{"100-110", "110-120"}
	mixed := []string{mixedAt(0), mixedAt(10)}
	sideways := []string{sidewaysAt(0), sidewaysAt(10)}
	upright := []string{uprightAt(0), uprightAt(10)}
	up := []string{"92-100 -10-0", "92-100 -20--10"}
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"none", `<text x="100">ÉÉ</text>`, horizontal},
		{"horizontal-tb", `<text x="100" writing-mode="horizontal-tb">ÉÉ</text>`, horizontal},
		{"lr", `<text x="100" writing-mode="lr">ÉÉ</text>`, horizontal},
		{"lr-tb", `<text x="100" writing-mode="lr-tb">ÉÉ</text>`, horizontal},
		{"rl", `<text x="100" writing-mode="rl">ÉÉ</text>`, horizontal},
		{"rl-tb", `<text x="100" writing-mode="rl-tb">ÉÉ</text>`, horizontal},
		{"not valid", `<text x="100" writing-mode="down">ÉÉ</text>`, horizontal},
		{"tb", `<text x="100" writing-mode="tb">ÉÉ</text>`, mixed},
		{"tb-rl", `<text x="100" writing-mode="TB-RL">ÉÉ</text>`, mixed},
		{"vertical-rl", `<text x="100" writing-mode="vertical-rl">ÉÉ</text>`, mixed},
		{"vertical-lr", `<text x="100" writing-mode="vertical-lr">ÉÉ</text>`, mixed},
		{"sideways-rl", `<text x="100" writing-mode="sideways-rl">ÉÉ</text>`, sideways},
		{"sideways-lr", `<text x="100" writing-mode="sideways-lr">ÉÉ</text>`, up},
		{"style", `<text x="100" style="writing-mode:vertical-rl">ÉÉ</text>`, mixed},
		{"a prefix", `<text x="100" style="-webkit-writing-mode:vertical-rl">ÉÉ</text>`, mixed},
		{"a group", `<g writing-mode="tb"><text x="100">ÉÉ</text></g>`, mixed},
		{"set back", `<g writing-mode="tb"><text x="100" writing-mode="lr">ÉÉ</text></g>`, horizontal},
		{"a tspan has that of its text", `<text x="100" writing-mode="tb">É<tspan writing-mode="lr">É</tspan></text>`, mixed},
		{"nor turns part of a horizontal one", `<text x="100">É<tspan writing-mode="tb">É</tspan></text>`, horizontal},

		{"upright", `<text x="100" style="writing-mode:tb;text-orientation:upright">ÉÉ</text>`, upright},
		{"upright on a tspan", `<text x="100" writing-mode="tb">É<tspan style="text-orientation:upright">É</tspan>É</text>`, []string{mixedAt(0), uprightAt(10), mixedAt(20)}},
		{"sideways", `<text x="100" style="writing-mode:tb;text-orientation:sideways">ÉÉ</text>`, sideways},
		{"text-orientation is no attribute", `<text x="100" writing-mode="tb" text-orientation="upright">ÉÉ</text>`, mixed},
		{"nor of a sideways text", `<text x="100" style="writing-mode:sideways-rl;text-orientation:upright">ÉÉ</text>`, sideways},
		{"nor of a horizontal one", `<text x="100" style="text-orientation:upright">ÉÉ</text>`, horizontal},
		{"glyph-orientation-vertical", `<text x="100" writing-mode="tb" glyph-orientation-vertical="0">ÉÉ</text>`, mixed},
		{"mixed", `<text x="100" writing-mode="tb">É一É</text>`, []string{mixedAt(0), uprightAt(10), mixedAt(20)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shownBoxes(t, ahemText(tt.text)); !slices.Equal(got, tt.want) {
				t.Errorf("glyphs at %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDraw_WritingModeOfThePage checks that an inline drawing takes the writing
// mode and the text orientation of the element it lies in.
func TestDraw_WritingModeOfThePage(t *testing.T) {
	t.Parallel()
	st := initialStyle(Context{WritingMode: css.VerticalRL, TextOrientation: css.OrientUpright})
	if st.writing != css.VerticalRL || st.stands != css.OrientUpright {
		t.Errorf("writing mode %v and orientation %v, want those of the context", st.writing, st.stands)
	}
}

// TestDraw_VerticalText holds what places and draws the characters of a
// vertical text (SVG 2, 11.4 and 11.5).
func TestDraw_VerticalText(t *testing.T) {
	t.Parallel()
	const (
		tb   = `<text x="100" writing-mode="tb"`
		up   = `<text x="100" style="writing-mode:tb;text-orientation:upright"`
		slr  = `<text x="100" writing-mode="sideways-lr"`
		srl  = `<text x="100" writing-mode="sideways-rl"`
		path = `<path id="p" d="M50 -20V40" fill="none"/>`
	)
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"y list", tb + ` y="0 30">ÉÉÉ</text>`, []string{mixedAt(0), mixedAt(30), mixedAt(40)}},
		{"x list", `<text x="100 50" writing-mode="tb">ÉÉ</text>`, []string{mixedAt(0), "47-55 10-20"}},
		{"dx", tb + ` dx="0 5">ÉÉ</text>`, []string{mixedAt(0), "102-110 10-20"}},
		{"dy", tb + ` dy="5 5">ÉÉ</text>`, []string{mixedAt(5), mixedAt(20)}},
		{"dx and dy, reading up", slr + ` dx="5" dy="-5">É</text>`, []string{"97-105 -15--5"}},
		{"y list, reading up", slr + ` y="0 -30">ÉÉ</text>`, []string{"92-100 -10-0", "92-100 -40--30"}},
		{"percentages", `<text x="50%" y="-10%" writing-mode="tb">É</text>`, []string{mixedAt(-10)}},
		{"middle", tb + ` text-anchor="middle">ÉÉ</text>`, []string{mixedAt(-10), mixedAt(0)}},
		{"end", tb + ` text-anchor="end">ÉÉ</text>`, []string{mixedAt(-20), mixedAt(-10)}},
		{"end, reading up", slr + ` text-anchor="end">ÉÉ</text>`, []string{"92-100 10-20", "92-100 0-10"}},
		{"from right to left", tb + ` direction="rtl">ÉÉ</text>`, []string{mixedAt(-20), mixedAt(-10)}},
		{"letter-spacing", up + ` letter-spacing="5">ÉÉ</text>`, []string{uprightAt(0), uprightAt(15)}},
		{"word-spacing", up + ` word-spacing="5">É É</text>`, []string{uprightAt(0), uprightAt(10), uprightAt(25)}},

		{"alphabetic", tb + ` dominant-baseline="alphabetic">É</text>`, []string{sidewaysAt(0)}},
		{"use-script", tb + ` dominant-baseline="use-script">É</text>`, []string{sidewaysAt(0)}},
		{"text-before-edge", tb + ` dominant-baseline="text-before-edge">É</text>`, []string{"92-100 0-10"}},
		{"central, sideways", srl + ` dominant-baseline="central">É</text>`, []string{mixedAt(0)}},
		{"a shift in fractions of a pixel", tb + `>É<tspan baseline-shift="1.3">É</tspan></text>`, []string{mixedAt(0), "98.3-106.3 10-20"}},
		{"larger text on the central baseline", tb + `>É<tspan font-size="20">É</tspan></text>`, []string{mixedAt(0), "94-110 10-30"}},

		{"textLength", tb + ` textLength="50">ÉÉÉ</text>`, []string{mixedAt(0), mixedAt(20), mixedAt(40)}},
		{"textLength, reading up", slr + ` textLength="50">ÉÉ</text>`, []string{"92-100 -10-0", "92-100 -50--40"}},
		{"textLength of a percentage of the width", tb + ` textLength="25%">ÉÉ</text>`, []string{mixedAt(0), mixedAt(40)}},
		{"textLength, scaled", tb + ` textLength="40" lengthAdjust="spacingAndGlyphs">ÉÉ</text>`, []string{"97-105 0-20", "97-105 20-40"}},

		// About (95, 8), the left of the text's box and its ascent down.
		{"rotate", tb + ` rotate="90">É</text>`, []string{"93-103 10-18"}},
		{"rotate, upright", up + ` rotate="90">É</text>`, []string{"95-103 8-18"}},
		// About (92, -2).
		{"rotate, reading up", slr + ` rotate="90">É</text>`, []string{"90-100 -2-6"}},

		{"a path", path + `<text writing-mode="tb"><textPath href="#p">É一</textPath></text>`, []string{"47-55 -20--10", "45-55 -10--2"}},
		{"what follows a path", path + `<text writing-mode="tb" text-anchor="middle"><textPath href="#p">É</textPath>É</text>`, []string{"47-55 -25--15", "47-55 40-50"}},
		{"turned with the drawing", `<g transform="rotate(-90)"><text y="100" writing-mode="tb">É</text></g>`, []string{"100-110 -5-3"}},
		{"in the pixels shown", `<g transform="scale(.5)"><text x="200" font-size="22" style="writing-mode:tb;text-orientation:upright">ÉÉ</text></g>`, []string{"94.5-105.5 0.2-9", "94.5-105.5 11.2-20"}},
		{"past the largest font size", `<g transform="scale(.005)"><text x="20000" font-size="2000" writing-mode="tb">É一</text></g>`, []string{mixedAt(0), uprightAt(10)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shownBoxes(t, ahemText(tt.text)); !slices.Equal(got, tt.want) {
				t.Errorf("glyphs at %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDraw_VerticalDecoration holds the side and the place of the lines of a
// vertical text, and of a text on its central baseline (CSS Text Decoration 3,
// 2.1 and 2.6).
func TestDraw_VerticalDecoration(t *testing.T) {
	t.Parallel()
	const black = " #000000ff"
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"sideways", `<text x="100" writing-mode="sideways-rl" text-decoration="underline">É</text>`, []string{"98-99 0-10" + black, "text"}},
		{"reading up", `<text x="100" writing-mode="sideways-lr" text-decoration="underline">É</text>`, []string{"101-102 -10-0" + black, "text"}},
		{"underline", `<text x="100" writing-mode="tb" text-decoration="underline">É</text>`, []string{"93-94 0-10" + black, "text"}},
		{"overline", `<text x="100" writing-mode="tb" text-decoration="overline">É</text>`, []string{"105-106 0-10" + black, "text"}},
		{"line-through", `<text x="100" writing-mode="tb" text-decoration="line-through">É</text>`, []string{"text", "99.17-100.17 0-10" + black}},
		{"on the alphabetic baseline", `<text x="100" writing-mode="tb" dominant-baseline="alphabetic" text-decoration="underline">É</text>`, []string{"98-99 0-10" + black, "text"}},
		{"horizontal on the central baseline", `<text dominant-baseline="central" text-decoration="underline">É</text>`, []string{"0-10 6-7" + black, "text"}},
		{"Japanese", `<text lang="ja-JP" x="100" writing-mode="tb" text-decoration="underline">É</text>`, []string{"105-106 0-10" + black, "text"}},
		{"Korean", `<text lang="KO" x="100" writing-mode="tb" text-decoration="overline">É</text>`, []string{"93-94 0-10" + black, "text"}},
		{"Japanese, sideways", `<text lang="ja" x="100" writing-mode="sideways-rl" text-decoration="underline">É</text>`, []string{"98-99 0-10" + black, "text"}},
		{"on the hanging baseline", `<text x="100" font-size="11" dominant-baseline="hanging" writing-mode="tb" text-decoration="overline">É</text>`, []string{"101.7-102.8 0-11" + black, "text"}},
		{"an odd height on the central baseline", `<text x="100" font-size="9" writing-mode="tb" text-decoration="overline">É</text>`, []string{"104.6-105.5 0-9" + black, "text"}},
		{"on the middle baseline", `<text font-size="9" dominant-baseline="middle" text-decoration="overline">É</text>`, []string{"0-9 -4.4--3.5" + black, "text"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := shownPaint(t, ahemText(tt.text)); !slices.Equal(got, tt.want) {
				t.Errorf("painted\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// TestDraw_VerticalTextParts checks the outline a vertical text clips with, the
// box its paint and its links take, and its lines where a glyph crosses them.
func TestDraw_VerticalTextParts(t *testing.T) {
	t.Parallel()
	for attrs, want := range map[string]bbox{
		`writing-mode="tb"`: {x0: 97, y0: 0, x1: 105, y1: 20},
		`style="writing-mode:tb;text-orientation:upright"`: {x0: 95, y0: 0, x1: 105, y1: 18},
		`writing-mode="sideways-lr"`:                       {x0: 92, y0: -20, x1: 100, y1: 0},
	} {
		if b := opsBBox(clipOutline(t, ahemText(`<text id="t" x="100" `+attrs+`>ÉÉ</text>`))); fmt.Sprintf("%.6g", []float64{b.x0, b.y0, b.x1, b.y1}) != fmt.Sprintf("%.6g", []float64{want.x0, want.y0, want.x1, want.y1}) {
			t.Errorf("%s: outline %+v, want %+v", attrs, b, want)
		}
	}
	links := linksOf(t, `<svg width="200" height="100" font-family="Ahem" font-size="10"><a href="all"><text x="100" y="50" writing-mode="tb">ÉÉ</text></a>
		<text x="50" y="50" writing-mode="sideways-lr">É<a href="part">É</a></text></svg>`, nil, 200, 100)
	want := []typeset.Rect{{X: 95, Y: 50, Width: 10, Height: 20}, {X: 42, Y: 30, Width: 10, Height: 10}}
	if len(links) != 2 || !sameRect(links[0].Rect, want[0]) || !sameRect(links[1].Rect, want[1]) {
		t.Errorf("links %+v, want %+v", links, want)
	}
	// p has a box below the baseline, which the underline leaves room for.
	got := shownPaint(t, ahemText(`<text x="100" writing-mode="sideways-rl" text-decoration="underline">ÉpÉ</text>`))
	if want := []string{"98-99 0-30 x2 #000000ff", "text"}; !slices.Equal(got, want) {
		t.Errorf("painted %q, want %q", got, want)
	}
}

// TestDraw_VerticalTextShapesAsUprightText checks that upright characters are
// written as text of the font's vertical writing mode, which a reader copies in
// their order.
func TestDraw_VerticalTextShapesAsUprightText(t *testing.T) {
	t.Parallel()
	var got []string
	eachShownIn(parse(t, ahemText(`<text x="100" writing-mode="tb">一二É</text>`)), func(f typeset.Fragment, _ typeset.Matrix, _ bool) {
		run, ok := f.(*typeset.Text)
		if !ok {
			return
		}
		s := fmt.Sprintf("upright %v ", run.Upright)
		for i := range run.Glyphs {
			s += run.GlyphText(i)
		}
		got = append(got, s)
	})
	if want := []string{"upright true 一二", "upright false É"}; !slices.Equal(got, want) {
		t.Errorf("runs %q, want %q", got, want)
	}
}

// TestDraw_WritingModeOfAPart checks that a part of a text that turns another
// way than the text, which is not drawn so, has a warning.
func TestDraw_WritingModeOfAPart(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		`<text writing-mode="tb">É<tspan>É</tspan></text>`:                                                  false,
		`<text writing-mode="tb">É<tspan writing-mode="tb-rl">É</tspan></text>`:                             false,
		`<text>É<tspan writing-mode="tb">É</tspan></text>`:                                                  true,
		`<text writing-mode="tb">É<a style="writing-mode:horizontal-tb">É</a></text>`:                       true,
		`<path id="p" d="M0 0H90"/><text><textPath href="#p" writing-mode="tb">É</textPath></text>`:         true,
		`<text>É<tspan writing-mode="tb" display="none">É</tspan><tspan writing-mode="lr">É</tspan></text>`: false,
	} {
		d := parse(t, ahemText(text))
		drawDoc(t, d, 100, 100)
		got := slices.ContainsFunc(d.Warnings(), func(w typeset.Warning) bool { return strings.Contains(w.Message, "writing-mode") })
		if got != want {
			t.Errorf("%s: warned %v, want %v", text, got, want)
		}
	}
}
