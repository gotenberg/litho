package svg

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestClipPath_UnitesOverlappingChildren checks that a clip path is the union
// of its children, whichever way each is drawn, and that the hole of one child
// stays a hole.
func TestClipPath_UnitesOverlappingChildren(t *testing.T) {
	t.Parallel()
	const (
		square = `<path d="M10 10H60V60H10Z"/>`
		// Over the lower right quarter of the square, from 40 to 90.
		opposite = `<path d="M40 40V90H90V40Z"/>`
	)
	overlap, first, second := [2]int{50, 50}, [2]int{20, 20}, [2]int{80, 80}
	for name, tt := range map[string]struct {
		children string
		in, out  [][2]int
	}{
		"opposite":       {square + opposite, [][2]int{overlap, first, second}, [][2]int{{80, 20}}},
		"opposite first": {opposite + square, [][2]int{overlap, first, second}, nil},
		"left open":      {square + `<path d="M40 40V90H90V40"/>`, [][2]int{overlap, first, second}, nil},
		"curves":         {square + `<path d="M40 65C40 98 90 98 90 65C90 32 40 32 40 65"/>`, [][2]int{{50, 55}, first, {80, 70}}, [][2]int{{42, 88}}},
		"mirrored":       {square + `<rect x="10" y="40" width="50" height="50" transform="translate(100 0) scale(-1 1)"/>`, [][2]int{overlap, first, second}, nil},
		"mirrored use":   {`<path id="s" d="M10 10H60V60H10Z"/><use href="#s" transform="translate(100 30) scale(-1 1)"/>`, [][2]int{overlap, first, second}, nil},
		"text": {
			`<text y="60" font-size="50" font-family="Ahem">x</text><path d="M30 30V90H90V30Z"/><path d="M20 5H95V50H20Z"/>`,
			[][2]int{{40, 40}, {10, 40}, {80, 80}, {80, 40}}, nil,
		},
		"decorated text": {
			`<text y="60" font-size="50" font-family="Ahem" text-decoration="line-through">x</text><path d="M30 30V90H90V30Z"/>`,
			[][2]int{{10, 40}, {25, 40}, {40, 40}, {80, 80}}, nil,
		},
		"turned text": {
			`<text x="60" y="10" font-size="50" font-family="Ahem" rotate="90">x</text><path d="M30 30V90H90V30Z"/>`,
			[][2]int{{70, 20}, {80, 45}, {40, 80}, {95, 20}}, [][2]int{{45, 20}},
		},
		"fitted text": {
			`<text y="60" font-size="20" font-family="Ahem" textLength="80" lengthAdjust="spacingAndGlyphs">xx</text><text y="90" font-size="20" font-family="Ahem" textLength="80">xx</text><path d="M30 50V80H90V50Z"/>`,
			[][2]int{{5, 50}, {40, 52}, {70, 52}, {10, 80}, {70, 80}, {70, 90}}, [][2]int{{30, 90}, {85, 47}},
		},
		"hole": {
			`<path d="M10 10H70V70H10ZM20 20V60H60V20Z"/><path d="M50 30V40H95V30Z"/>`,
			[][2]int{{15, 40}, {55, 35}, {65, 35}, {90, 35}}, [][2]int{{30, 35}, {55, 50}},
		},
		// Two squares in opposite directions, one of each meeting another.
		"both ways": {
			`<path d="M5 5H45V45H5ZM55 5V45H95V5Z"/><path d="M5 30H95V60H5Z"/><path d="M5 95V65H95V95Z"/>`,
			[][2]int{{20, 40}, {75, 40}, {20, 15}, {75, 15}, {50, 50}, {50, 80}}, [][2]int{{50, 15}},
		},
		"both ways alone": {`<path d="M10 10H60V60H10ZM40 40V90H90V40Z"/>`, [][2]int{first, second}, [][2]int{overlap}},
	} {
		img := draw(t, `<svg width="100" height="100"><clipPath id="c">`+tt.children+`</clipPath><rect width="100" height="100" fill="red" clip-path="url(#c)"/></svg>`, 100, 100)
		for _, p := range tt.in {
			if c := at(img, p[0], p[1]); c != red {
				t.Errorf("%s: %v is %v, want it inside", name, p, c)
			}
		}
		for _, p := range tt.out {
			if c := at(img, p[0], p[1]); c != white {
				t.Errorf("%s: %v is %v, want it outside", name, p, c)
			}
		}
	}
}

// TestUniter_KeepsOutlinesOfOneTurn checks that outlines which turn the same
// way, or both ways, are merged as they are drawn.
func TestUniter_KeepsOutlinesOfOneTurn(t *testing.T) {
	t.Parallel()
	ops := []typeset.PathOp{{Kind: typeset.MoveTo}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 1}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 1, Y: 1}}}}
	for _, turns := range [][]int{{1, 1}, {-1, -1}, {0, 0}, {0, 1}, {-1, 0}} {
		var u uniter
		for _, turn := range turns {
			u.add(ops, turn)
		}
		if !slices.Equal(u.ops, slices.Concat(ops, ops)) {
			t.Errorf("turns %v: %v, want the outlines as they are", turns, u.ops)
		}
	}
}

// TestClipPath_ManyChildrenOfBothTurns checks that a clip path of many children
// apart whose outlines turn both ways, each compared with the others, is drawn,
// and that what they cost is counted: far more end in a refusal.
func TestClipPath_ManyChildrenOfBothTurns(t *testing.T) {
	t.Parallel()
	for n, refused := range map[int]bool{4_000: false, 12_000: true} {
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		var b strings.Builder
		for i := range n {
			b.WriteString(`<use href="#p" x="` + strconv.Itoa(4*i) + `"/>`)
		}
		_, err := Parse(ctx, []byte(`<svg width="10" height="10"><path id="p" d="M0 0h1v1h-1zM2 0v1h1v-1z"/><clipPath id="c">`+b.String()+`</clipPath><rect width="9" height="9" clip-path="url(#c)"/></svg>`), Options{})
		if got := errors.Is(err, limits.ErrMemoryBudget); got != refused {
			t.Errorf("%d children: %v, want a refusal %v", n, err, refused)
		}
		done()
	}
}
