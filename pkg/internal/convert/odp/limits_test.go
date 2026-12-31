package odp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRead_IsWhole reads slides that hold more than any slide shows: nothing
// of them is left out, and nothing is warned of.
func TestRead_IsWhole(t *testing.T) {
	t.Parallel()
	box := func(body string) string {
		return `<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box>` + body + `</draw:text-box></draw:frame>`
	}
	first := func(s *slides.Slide) *slides.Paragraph { return &s.Shapes[0].Text.Paragraphs[0] }
	for _, tc := range []struct {
		name, body, auto string
		count            func(s *slides.Slide) int
		want             int
	}{
		{"groups", strings.Repeat(`<draw:g>`, 100) + `<draw:rect svg:width="1cm" svg:height="1cm"/>` + strings.Repeat(`</draw:g>`, 100), "", func(s *slides.Slide) int {
			n := 0
			for sh := s.Shapes[0]; len(sh.Kids) > 0; sh = sh.Kids[0] {
				n++
			}
			return n
		}, 100},
		{"runs", box(`<text:p>` + strings.Repeat(`<text:page-number>1</text:page-number>`, 10_001) + `</text:p>`), "", func(s *slides.Slide) int { return len(first(s).Runs) }, 10_001},
		{"spaces", box(`<text:p>a<text:s text:c="5000"/>b</text:p>`), "", func(s *slides.Slide) int { return len(first(s).Runs[0].Text) }, 5002},
		{
			"tab stops", box(`<text:p text:style-name="P1">a</text:p>`),
			`<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties><style:tab-stops>` + strings.Repeat(`<style:tab-stop style:position="1cm"/>`, 100) + `</style:tab-stops></style:paragraph-properties></style:style>`,
			func(s *slides.Slide) int { return len(first(s).TabStops) },
			100,
		},
		{"transform", `<draw:rect svg:width="1cm" svg:height="1cm" draw:transform="` + strings.Repeat("translate (1pt 0pt) ", 40) + `"/>`, "", func(s *slides.Slide) int { return int(s.Shapes[0].Box.X + 0.5) }, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, warnings := read(t, flat{auto: tc.auto, body: page(tc.body)}.bytes())
			if got := tc.count(doc.Slides[0]); got != tc.want {
				t.Errorf("%d, want %d", got, tc.want)
			}
			if len(warnings) != 0 {
				t.Errorf("warnings %v, want none", warnings)
			}
		})
	}
}

// TestRead_CommentsAreWhole keeps the whole text of a comment.
func TestRead_CommentsAreWhole(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 100_000)
	data := flat{body: page(`<office:annotation><dc:creator>A</dc:creator><text:p>` + long + `</text:p></office:annotation>`)}.bytes()
	doc, warnings, err := readDocument(t.Context(), office.NewSource(data), nil, office.Options{Comments: models.CommentsAnnotations}, &impress)
	if err != nil {
		t.Fatal(err)
	}
	if c := doc.Slides[0].Comments; len(c) != 1 || c[0].Comment.Text != long || len(warnings) != 0 {
		t.Errorf("%d comments, warnings %v", len(c), warnings)
	}
}

// TestRead_PastTheMemory stops at a small file whose counts or repeated text
// the memory budget cannot hold.
func TestRead_PastTheMemory(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]flat{
		"table rows":  {body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table><table:table-column/><table:table-row table:number-rows-repeated="1000000000"/></table:table></draw:frame>`)},
		"table cells": {body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table><table:table-column table:number-columns-repeated="1000000"/><table:table-row table:number-rows-repeated="1000000"/></table:table></draw:frame>`)},
		"spaces":      {body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><draw:text-box><text:p><text:s text:c="2000000000"/></text:p></draw:text-box></draw:frame>`)},
		"footers": {body: `<presentation:footer-decl presentation:name="f">` + strings.Repeat("x", 100_000) + `</presentation:footer-decl><draw:page presentation:use-footer-name="f"><draw:frame svg:width="8cm" svg:height="3cm"><draw:text-box><text:p>` +
			strings.Repeat(`<presentation:footer/>`, 2000) + `</text:p></draw:text-box></draw:frame></draw:page>`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, _, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
			defer end()
			if _, _, err := Read(ctx, f.bytes(), nil, ""); err == nil || !errors.Is(context.Cause(ctx), limits.ErrMemoryBudget) {
				t.Errorf("error %v, want the memory budget's", err)
			}
		})
	}
}
