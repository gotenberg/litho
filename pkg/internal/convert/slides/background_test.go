package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestConvert_BackgroundMargins checks the area a background paints: the
// slide's less its margins, what lies between them when they cross, and
// nothing when they meet.
func TestConvert_BackgroundMargins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		// margins are the top, right, bottom and left ones.
		margins [4]float64
		want    typeset.Rect
	}{
		{want: typeset.Rect{Width: 720, Height: 540}},
		{margins: [4]float64{10, 20, 30, 40}, want: typeset.Rect{X: 40, Y: 10, Width: 660, Height: 500}},
		{margins: [4]float64{300, 400, 300, 400}, want: typeset.Rect{X: 320, Y: 240, Width: 80, Height: 60}},
		{margins: [4]float64{0, 360, 0, 360}},
	} {
		s := &Slide{Background: Fill{Kind: FillSolid, Color: css.Color{R: 1, A: 1}}, BackgroundMargins: tc.margins}
		out := convert(t, deck(s), office.Options{})
		var got typeset.Rect
		var drawn []placedPath
		if paths(out.Pages[0].Content, typeset.Identity, &drawn); len(drawn) > 0 {
			got = drawn[0].bounds()
		}
		if got != tc.want {
			t.Errorf("margins %v paint %+v, want %+v", tc.margins, got, tc.want)
		}
	}
}
