package svg

import (
	"strings"
	"testing"
)

// TestBackground_OfTheRoot checks the color the background of the root paints the
// viewport in, and that an image of it, which is not drawn, is reported.
func TestBackground_OfTheRoot(t *testing.T) {
	for _, tc := range []struct {
		style, more string
		want        [3]uint8
		image       bool
	}{
		{"background: lime", "", lime, false},
		{"background: no-repeat LIME center / 5px", "", lime, false},
		{"background: red; background-color: lime", "", lime, false},
		{"background-color: red; background: none", "", white, false},
		{"background-color: lime; background: nonsense", "", lime, false},
		{"--c: lime; background: var(--c)", "", lime, false},
		{"color: lime; background: currentColor", "", lime, false},
		{"background: lime; opacity: .1; visibility: hidden", "", lime, false},
		{"background: red", "<style>svg{background:lime !important}</style>", lime, false},
		{"background: red; background: initial", "", white, false},
		{"background: url(a.png) lime", "", lime, true},
		{"background: linear-gradient(red, blue), lime", "", lime, true},
		{"background-image: linear-gradient(red, blue)", "", white, true},
		{"background: url(a.png); background-image: none", "", white, false},
		{"background-image: url(a.png); background: lime", "", lime, false},
		{"", `<svg width="40" height="40" style="background: red"/><g style="background: url(a.png) red"><rect width="1" height="1"/></g>`, white, false},
	} {
		src := `<svg width="40" height="40" style="` + tc.style + `">` + tc.more + `</svg>`
		checkProbes(t, draw(t, src, 40, 40), 4, []probe{{20, 20, tc.want}})
		ws := parse(t, src).Warnings()
		if got := len(ws) == 1 && strings.Contains(ws[0].Message, "background image"); got != tc.image || len(ws) > 1 {
			t.Errorf("%s: warnings %v, want one of an image: %v", tc.style, ws, tc.image)
		}
	}
}
