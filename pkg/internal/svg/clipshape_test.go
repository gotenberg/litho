package svg

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestClipShape_DrawsEachPlace(t *testing.T) {
	// A blue square of 20 at (10, 10) under a red stroke of 4: its bounding
	// box starts at 10, its stroke bounding box at 8.
	square := func(style string) string {
		return `<rect x="10" y="10" width="20" height="20" fill="blue" stroke="red" stroke-width="4" style="` + style + `"/>`
	}
	const plain = `<rect x="10" y="10" width="20" height="20" fill="blue"/>`
	at := func(x, y int, c [3]uint8) probe { return probe{x, y, c} }
	tests := []struct {
		name, svg string
		probes    []probe
	}{
		{"none", square("clip-path: none"), []probe{at(9, 9, red), at(20, 20, blue)}},
		{"invalid", `<g clip-path="star(5)">` + square("") + `</g>`, []probe{at(9, 9, red), at(20, 20, blue)}},
		{"circle()", square("clip-path: circle()"), []probe{at(20, 9, red), at(20, 20, blue), at(10, 10, white)}},
		{"ellipse()", square("clip-path: ellipse(4px 12px)"), []probe{at(20, 9, red), at(20, 20, blue), at(13, 20, white)}},
		{"inset()", square("clip-path: inset(1px 1px 1px 50%)"), []probe{at(26, 10, red), at(26, 20, blue), at(16, 20, white)}},
		{"polygon()", square("clip-path: polygon(0 0, 100% 0, 0 100%)"), []probe{at(9, 9, red), at(14, 14, blue), at(27, 27, white)}},
		{"even-odd polygon()", square("clip-path: polygon(evenodd, 0 0, 24px 0, 24px 24px, 0 24px, 0 0, 8px 8px, 16px 8px, 16px 16px, 8px 16px, 8px 8px)"), []probe{at(13, 13, blue), at(20, 20, white)}},
		{"path()", square("clip-path: path('M0 0H12V12H0Z')"), []probe{at(9, 9, red), at(18, 18, blue), at(22, 18, white)}},
		{"rect()", square("clip-path: rect(0 12px 12px 0)"), []probe{at(9, 9, red), at(18, 18, blue), at(22, 18, white)}},
		{"xywh()", square("clip-path: xywh(12px 12px 12px 12px)"), []probe{at(18, 18, white), at(22, 22, blue), at(31, 31, red)}},
		{"em", square("font-size: 6px; clip-path: inset(0 0 0 2em)"), []probe{at(18, 20, white), at(22, 20, blue)}},
		{"attribute", `<g clip-path="inset(0 0 0 10)">` + plain + `</g>`, []probe{at(18, 20, white), at(22, 20, blue)}},
		{"var()", `<g style="--c: inset(0 0 0 50%)">` + square("clip-path: var(--c)") + `</g>`, []probe{at(18, 20, white), at(22, 20, blue)}},
		{"inherit", `<g style="clip-path: inset(6px)">` + square("clip-path: inherit") + `</g>`, []probe{at(13, 20, white), at(20, 20, blue)}},
		{"no area", square("clip-path: inset(50%)"), []probe{at(20, 20, white)}},

		{"fill-box", square("clip-path: inset(0) fill-box"), []probe{at(9, 9, white), at(12, 13, blue)}},
		{"content-box alone", square("clip-path: content-box"), []probe{at(9, 9, white), at(12, 13, blue)}},
		{"padding-box alone", square("clip-path: padding-box"), []probe{at(9, 9, white), at(12, 13, blue)}},
		{"stroke-box", square("clip-path: stroke-box inset(1px)"), []probe{at(8, 20, white), at(10, 20, red)}},
		{"margin-box alone", square("clip-path: margin-box"), []probe{at(8, 8, red)}},
		{"view-box", square("clip-path: view-box inset(0 0 0 50%)"), []probe{at(18, 20, white), at(22, 20, blue)}},
		{"box of a miter", `<path d="M10 30L20 12L30 30" fill="none" stroke="red" stroke-width="4" style="clip-path: stroke-box"/>`, []probe{at(20, 10, red)}},
		{"box of a butt cap", `<path d="M10 20h20" stroke="red" stroke-width="8" style="clip-path: inset(0 0 0 4px)"/>`, []probe{at(12, 20, white), at(16, 20, red)}},

		{"group", `<g style="clip-path: inset(0 0 0 50%)">` + square("") + `</g>`, []probe{at(18, 20, white), at(22, 20, blue), at(31, 20, red)}},
		{"turned", `<g transform="rotate(90 20 20)">` + square("clip-path: inset(0 0 0 50%)") + `</g>`, []probe{at(20, 18, white), at(20, 22, blue)}},
		{"use", `<defs><rect id="r" width="20" height="20" fill="blue"/></defs><use href="#r" x="10" y="10" style="clip-path: inset(0 0 0 50%)"/>`, []probe{at(18, 20, white), at(22, 20, blue)}},
		{"nested svg", `<svg x="10" y="10" width="20" height="20" viewBox="0 0 40 40" style="clip-path: inset(0 0 0 16px)"><rect width="40" height="40" fill="blue"/></svg>`, []probe{at(16, 20, white), at(20, 20, blue)}},
		{"symbol", `<symbol id="s" viewBox="0 0 40 40" style="clip-path: inset(0 0 0 16px)"><rect width="40" height="40" fill="blue"/></symbol><use href="#s" x="10" y="10" width="20" height="20"/>`, []probe{at(16, 20, white), at(20, 20, blue)}},
		{"text", `<text x="10" y="26" font-family="Ahem" font-size="20" fill="blue" style="clip-path: inset(0 0 0 50%)">x</text>`, []probe{at(18, 20, white), at(22, 20, blue)}},
		{"stroked text", `<text x="10" y="26" font-family="Ahem" font-size="20" fill="blue" stroke="red" stroke-width="4" style="clip-path: inset(3px)">x</text>`, []probe{at(9, 20, red), at(20, 20, blue)}},

		{"child of a clipPath", `<clipPath id="c"><rect x="10" y="10" width="20" height="20" style="clip-path: inset(0 0 0 50%)"/></clipPath><rect width="40" height="40" fill="blue" clip-path="url(#c)"/>`, []probe{at(18, 20, white), at(22, 20, blue)}},
		{"clipPath", `<clipPath id="c" clipPathUnits="objectBoundingBox" style="clip-path: inset(0 0 0 50%)"><rect width="1" height="1"/></clipPath><g clip-path="url(#c)">` + plain + `</g>`, []probe{at(18, 20, white), at(22, 20, blue)}},
		{"after the filter", square("filter: drop-shadow(8px 8px lime); clip-path: inset(0)"), []probe{at(20, 20, blue), at(36, 36, white)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := `<svg width="40" height="40">` + tt.svg + `</svg>`
			checkProbes(t, draw(t, src, 40, 40), 4, tt.probes)
			if ws := parse(t, src).Warnings(); len(ws) != 0 {
				t.Errorf("warnings %+v, want none", ws)
			}
		})
	}
}

func TestClipShape_LengthsOfTheRootAreOfTheViewport(t *testing.T) {
	// The viewBox draws a unit as half a pixel.
	src := `<svg width="40" height="40" viewBox="0 0 80 80" style="clip-path: circle(10px)"><rect width="80" height="80" fill="blue"/></svg>`
	checkProbes(t, draw(t, src, 40, 40), 4, []probe{{20, 20, blue}, {28, 20, blue}, {32, 20, white}})
}

func TestClipShape_StaysVector(t *testing.T) {
	d := parse(t, `<svg width="40" height="40"><g style="clip-path: circle()"><text y="20" font-family="Ahem">ab</text></g></svg>`)
	if got := images(t, d, 40, 40); len(got) != 0 {
		t.Errorf("images %v, want none", got)
	}
}

func TestClipShape_PastTheMemory(t *testing.T) {
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	shape := `<style>rect { clip-path: polygon(` + strings.Repeat("1px 2px, 30px 4px, ", 1000) + `0 0) }</style>`
	d, err := Parse(ctx, []byte(`<svg width="40" height="40">`+shape+strings.Repeat(`<rect width="40" height="40"/>`, 100)+`</svg>`), Options{})
	if err == nil {
		d.Draw(ctx, typeset.Rect{Width: 30, Height: 30})
		err = limits.BudgetFrom(ctx).Err()
	}
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("error %v, want the limit", err)
	}
}
