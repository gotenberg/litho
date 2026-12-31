package svg

import (
	"context"
	"strings"
	"testing"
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
