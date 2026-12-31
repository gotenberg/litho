package svg

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestStyled_FontFamily holds the names of a font-family (CSS Fonts 4, 2.1),
// read as those of HTML text: a comma, white space and an escape belong to a
// quoted name, and a list with an item that is none is not valid.
func TestStyled_FontFamily(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ family, want string }{
		{`'A, B, C', "D"`, "A, B, C|D"},
		{`'A  B', C   D`, "A  B|C D"},
		{`A\ B, 'C\2c D'`, "A B|C,D"},
		{`"Serif", SERIF`, `"Serif"|serif`},
		{`'A`, "A"},
		{`A,,B`, "Z"},
		{`A, 3B`, "Z"},
		{`A;`, "Z"},
		{``, "Z"},
	} {
		for _, src := range []string{
			`font-family="` + strings.ReplaceAll(tt.family, `"`, "&quot;") + `"`,
			`style="font-family:` + strings.ReplaceAll(tt.family, `"`, "&quot;") + `"`,
		} {
			if strings.HasPrefix(src, "style") && strings.HasSuffix(tt.family, ";") {
				continue
			}
			d := parse(t, `<svg><g font-family="Z"><text id="t" `+src+`>x</text></g></svg>`)
			if got := strings.Join(d.styleOf(context.Background(), elementByID(d.root, "t")).families, "|"); got != tt.want {
				t.Errorf("%s: %q, want %q", src, got, tt.want)
			}
		}
	}
}

// TestStyled_MonospaceSize holds the size of a text of the generic monospace
// family alone, in a drawing of its own and in one a document of that family
// holds: 13px where it is medium, as that of HTML text.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws the text of an inline svg, and that of
//     the svg an img shows, at these sizes.
func TestStyled_MonospaceSize(t *testing.T) {
	t.Parallel()
	plain := Context{}
	mono := Context{Families: []string{"monospace"}, FontSize: 13, FontSizing: css.FontSizing{Keyword: 4}}
	for _, tt := range []struct {
		ctx  Context
		src  string
		want float64
	}{
		{plain, `<text id="t" font-family="monospace"/>`, 13},
		{plain, `<text id="t" style="font-family:MONOSPACE"/>`, 13},
		{plain, `<text id="t" font-family="monospace, monospace"/>`, 16},
		{plain, `<text id="t" font-family="'monospace'"/>`, 16},
		{plain, `<text id="t" font-family="monospace" font-size="16"/>`, 16},
		{plain, `<text id="t" font-size="1rem" font-family="monospace"/>`, 16},
		{plain, `<text id="t" font-family="monospace" font-size="large"/>`, 16},
		{plain, `<text id="t" font-family="monospace" font-size="1em"/>`, 13},
		{plain, `<text id="t" font-family="monospace" font-size="200%"/>`, 26},
		{plain, `<text id="t" font-family="monospace" font-size="larger"/>`, 15.6},
		{plain, `<text id="t" style="font:medium monospace"/>`, 13},
		{plain, `<g font-size="20"><text id="t" font-family="monospace"/></g>`, 20},
		{plain, `<g font-size="2em"><text id="t" font-family="monospace"/></g>`, 26},
		{plain, `<g font-family="monospace"><g><text id="t" font-family="serif"/></g></g>`, 16},
		{plain, `<g font-family="monospace"><text id="t"/></g>`, 13},
		{mono, `<text id="t"/>`, 13},
		{mono, `<text id="t" font-size="medium"/>`, 13},
		{mono, `<text id="t" font-family="serif"/>`, 16},
		{mono, `<text id="t" font-size="medium" font-family="serif"/>`, 16},
		{mono, `<text id="t" font-size="2em" font-family="serif"/>`, 32},
		{mono, `<text style="font:initial"><tspan id="t" font-family="monospace"/></text>`, 13},
		{mono, `<text id="t" style="all:initial"/>`, 16},
	} {
		d, err := Parse(context.Background(), []byte(`<svg>`+tt.src+`</svg>`), Options{Context: tt.ctx})
		if err != nil {
			t.Fatal(err)
		}
		if got := d.styleOf(context.Background(), elementByID(d.root, "t")).fontSize; math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("%s in %v: %v, want %v", tt.src, tt.ctx.Families, got, tt.want)
		}
	}
}
