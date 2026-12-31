package svg

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestDraw_TextStrokeCorners holds the corners of a text stroked in the color
// of its fill (SVG 2, 13.5.4): those its stroke-linejoin asks for, a miter by
// default, whatever scale draws it, on the text itself, which stays one object.
//
// The glyph is a square from 30 to 60 on both axes, and its stroke 10 px wide
// around it.
func TestDraw_TextStrokeCorners(t *testing.T) {
	t.Parallel()
	const pen = ` font-family="Ahem" fill="red" stroke="red" `
	for name, tt := range map[string]struct {
		src     string
		corners [3]uint8
	}{
		"miter":       {`<text x="30" y="54" font-size="30" stroke-width="20"` + pen + `>X</text>`, red},
		"round":       {`<text x="30" y="54" font-size="30" stroke-width="20" stroke-linejoin="round"` + pen + `>X</text>`, white},
		"miter limit": {`<text x="30" y="54" font-size="30" stroke-width="20" stroke-miterlimit="1"` + pen + `>X</text>`, white},
		"wide":        {`<text x="44" y="46.6" font-size="2" stroke-width="48"` + pen + `>X</text>`, red},
		"scaled":      {`<g transform="scale(.05)"><text x="600" y="1080" font-size="600" stroke-width="400"` + pen + `>X</text></g>`, red},
		"huge":        {`<g transform="scale(.0002)"><text x="150000" y="270000" font-size="150000" stroke-width="100000"` + pen + `>X</text></g>`, red},
		"enlarged":    {`<g transform="scale(2000)"><text x=".015" y=".027" font-size=".015" stroke-width=".01"` + pen + `>X</text></g>`, red},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := `<svg width="90" height="90">` + tt.src + `</svg>`
			checkProbes(t, draw(t, src, 90, 90), 40, []probe{
				{21, 21, tt.corners}, {68, 68, tt.corners}, {45, 21, red}, {21, 45, red}, {45, 45, red}, {45, 17, white}, {17, 45, white},
			})
			eachShown(t, src, func(f typeset.Fragment, _ typeset.Matrix, _ bool) {
				if _, ok := f.(*typeset.Text); !ok {
					t.Errorf("a %T is drawn, want the text alone", f)
				}
			})
		})
	}
	// A pen wider than one a text run takes strokes the outlines instead.
	img := draw(t, `<svg width="90" height="90" viewBox="0 0 90000 90000"><text x="44000" y="46600" font-size="2000" stroke-width="48000"`+pen+`>X</text></svg>`, 90, 90)
	checkProbes(t, img, 40, []probe{{22, 23, red}, {68, 23, red}, {22, 68, red}, {68, 68, red}, {45, 45, red}, {17, 45, white}})
}

// TestDraw_HollowTextKeepsItsWords checks that a text without a fill is drawn
// as a text: stroked itself by an opaque and solid pen, and else invisible
// under the path of its outlines, which shows overlapping glyphs as one shape.
func TestDraw_HollowTextKeepsItsWords(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, attrs string
		want        []string
	}{
		{"solid", `fill="none" stroke="red"`, []string{"hollow text pen 1 #ff0000ff"}},
		{"stroked first", `fill="none" stroke="red" paint-order="stroke"`, []string{"hollow text pen 1 #ff0000ff"}},
		{"a fill no one sees", `fill="blue" fill-opacity="0" stroke="red"`, []string{"hollow text pen 1 #ff0000ff"}},
		{"translucent", `fill="none" stroke="red" stroke-opacity=".5"`, []string{"unseen text", "0-10 -8-0 pen 1 #ff00007f"}},
		{"dashed", `fill="none" stroke="red" stroke-dasharray="3 2"`, []string{"unseen text", "0-10 -8-0 pen 1,3,2 #ff0000ff"}},
		{"a fill of another color", `fill="blue" stroke="red"`, []string{"text", "0-10 -8-0 pen 1 #ff0000ff"}},
		{"nothing", `fill="none"`, nil},
	} {
		if got := shownPaint(t, ahemText(`<text `+tt.attrs+`>É</text>`)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: painted\n%q, want\n%q", tt.name, got, tt.want)
		}
	}
}
