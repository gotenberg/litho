package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestOnPaper checks that the text of css.Office.OnPaper and its lines of
// css.Office.LinesOnPaper are white on a page of [PageBox.Dark] and in their
// own color on another, whatever the lines are drawn as, and that other text
// and lines, and the shadows of these, keep their color on both.
func TestOnPaper(t *testing.T) {
	t.Parallel()
	white := typeset.Color{R: 1, G: 1, B: 1, A: 1}
	for _, line := range []css.DecorationStyle{css.DecorationSolid, css.DecorationDouble, css.DecorationDashed, css.DecorationWavy} {
		for _, tt := range []struct {
			name        string
			text, lines bool
		}{
			{"neither", false, false},
			{"text", true, false},
			{"text and lines", true, true},
		} {
			st := inlineSty(func(s *css.Style) {
				s.Color = css.Color{A: 1}
				s.TextDecoration, s.TextDecorationStyle, s.TextDecorationSkipInk = css.Underline, line, css.SkipInkAll
				s.OnPaper, s.LinesOnPaper = tt.text, tt.lines
				s.TextShadow = []css.Shadow{{X: 1, Y: 1, Color: css.Color{R: 1, A: 1}}}
			})
			root := el(sty(), el(sty(), el(st, txt(st, "X\u00a0X X\u00a0X X\u00a0X"))))
			res := runWith(t, root, Options{Page: page(30, 10), PageAt: func(i int) PageBox { return PageBox{Width: px(30), Height: px(10), Dark: i == 0} }})
			if len(res.Pages) != 3 {
				t.Fatalf("%d pages, want 3", len(res.Pages))
			}
			for i, pg := range res.Pages {
				drawn := paints(pg.Content)
				shadows := 0
				for frag, c := range drawn {
					if c == (typeset.Color{R: 1, A: 1}) {
						shadows++
						continue
					}
					want := typeset.Color{A: 1}
					if _, text := frag.(*typeset.Text); i == 0 && (text && tt.text || !text && tt.lines) {
						want = white
					}
					if c != want {
						t.Errorf("line %d, %s: page %d draws a %T in %v, want %v", line, tt.name, i+1, frag, c, want)
					}
				}
				if shadows < 2 || len(drawn) != 2*shadows {
					t.Errorf("line %d, %s: page %d draws %d fragments and %d shadows, want its text, its line and a shadow of each", line, tt.name, i+1, len(drawn), shadows)
				}
			}
		}
	}
}

// TestOnPaper_ChargesItsCopies checks that the copies a dark page makes of its
// text and its lines are charged to the memory budget, as they are held beside
// those of the display list.
func TestOnPaper_ChargesItsCopies(t *testing.T) {
	t.Parallel()
	fonts := ahem(t)
	const lines = 2000
	peak := func(dark bool) int64 {
		st := inlineSty(func(s *css.Style) { s.TextDecoration, s.OnPaper, s.LinesOnPaper = css.Underline, true, true })
		var words []*Node
		for range lines {
			words = append(words, el(sty(), el(st, txt(st, "X"))))
		}
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		res, err := Layout(ctx, el(sty(), words...), fonts, Options{Page: PageBox{Width: px(30), Height: 14000, Dark: dark}})
		if err != nil {
			t.Fatal(err)
		}
		res.Release()
		return mem.Peak()
	}
	if light, dark := peak(false), peak(true); dark-light < 2*lines*leafCopyCost {
		t.Errorf("a dark page holds %d bytes and a light one %d, want %d more for its copies", dark, light, 2*lines*leafCopyCost)
	}
}

// paints returns the color each text and path of frags, at any depth, is
// painted in.
func paints(frags []typeset.Fragment) map[typeset.Fragment]typeset.Color {
	out := map[typeset.Fragment]typeset.Color{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				out[f] = v.Color
			case *typeset.Path:
				if v.Fill != nil {
					out[f] = v.Fill.Color
				}
				if v.Stroke != nil {
					out[f] = v.Stroke.Color
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(frags)
	return out
}
