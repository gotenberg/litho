package svg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// usesOfUses returns groups of four uses each, of the group before, over the
// element leaf: the last, n<depth>, draws it 4^depth times.
func usesOfUses(leaf string, depth int) string {
	var b strings.Builder
	b.WriteString(leaf)
	for i := range depth {
		b.WriteString(fmt.Sprintf(`<g id="n%d">`, i+1) + strings.Repeat(fmt.Sprintf(`<use href="#n%d"/>`, i), 4) + `</g>`)
	}
	return b.String()
}

// TestParse_RefusesRepeatedElements checks that a drawing whose uses of uses,
// or markers of markers, repeat a few elements a number of times its length
// does not account for is refused, naming the limit, where they paint nothing
// too or are few but of many vertices, and that fewer are drawn.
func TestParse_RefusesRepeatedElements(t *testing.T) {
	t.Parallel()
	use := func(leaf string, depth int) string {
		return `<svg width="10" height="10"><defs>` + usesOfUses(leaf, depth) + fmt.Sprintf(`</defs><use href="#n%d"/></svg>`, depth)
	}
	markers := func(n int) string {
		var b strings.Builder
		b.WriteString(`<svg width="10" height="10"><defs>`)
		for i := range n {
			b.WriteString(fmt.Sprintf(`<marker id="m%d"><path d="M0 0%s" marker-mid="url(#m%d)"/></marker>`, i+1, strings.Repeat("h1", 20), i))
		}
		return b.String() + fmt.Sprintf(`</defs><path d="M0 0%s" marker-mid="url(#m%d)"/></svg>`, strings.Repeat("h1", 20), n)
	}
	// long is a path of n vertices, which carries marker id at each.
	long := func(n int, attrs, id string) string {
		return `<path ` + attrs + ` marker-mid="url(#` + id + `)" d="M0 0` + strings.Repeat("h1", n) + `"/>`
	}
	nested := func(n int, paint string) string {
		return `<svg width="10" height="10"><marker id="a" overflow="visible">` + long(n, paint, "b") + `</marker><marker id="b" overflow="visible">` +
			long(n, paint, "none") + `</marker>` + long(n, paint, "a") + `</svg>`
	}
	text := func(attrs string, n int) string {
		return `<text id="n0" ` + attrs + `>` + strings.Repeat("a", n) + `</text>`
	}
	for name, tt := range map[string]struct {
		src     string
		refused bool
	}{
		"long path not painted":       {use(`<path id="n0" fill="none" d="M0 0`+strings.Repeat("h1", 2000)+`"/>`, 6), true},
		"few long paths not painted":  {use(`<path id="n0" fill="none" d="M0 0`+strings.Repeat("h1", 2000)+`"/>`, 3), false},
		"markers on paths":            {nested(200, `fill="none"`), true},
		"few markers on paths":        {nested(40, `fill="none"`), false},
		"few markers on painted ones": {nested(40, `stroke="red"`), false},
		"nothing painted":             {use(`<g id="n0"/>`, 9), true},
		"painted":                     {use(`<path id="n0" d="M0 0h1v1z"/>`, 8), true},
		"text not painted":            {use(text(`fill="none"`, 400), 5), true},
		"text hidden":                 {use(text(`visibility="hidden"`, 400), 5), true},
		"text of white space":         {use(`<text id="n0">`+strings.Repeat(" ", 400)+`</text>`, 5), true},
		"text measured":               {`<svg width="10" height="10"><defs>` + usesOfUses(text(``, 200), 5) + `</defs><g style="clip-path:circle()"><use href="#n5"/></g></svg>`, true},
		"few texts not painted":       {use(text(`fill="none"`, 400), 3), false},
		"text painted":                {use(text(``, 400), 5), false},
		"text written out":            {`<svg width="10" height="10">` + text(`fill="none" opacity=".5"`, 200_000) + `</svg>`, false},
		"few":                         {use(`<path id="n0" d="M0 0h1v1z"/>`, 6), false},
		"markers":                     {markers(5), true},
		"few markers":                 {markers(3), false},
		"as many written out":         {`<svg width="10" height="10">` + strings.Repeat("<g/>", 100_000) + `</svg>`, false},
	} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		_, err := Parse(ctx, []byte(tt.src), Options{Fonts: ahem(t)})
		if tt.refused && (!errors.Is(err, limits.ErrMemoryBudget) || limits.Field(err) != "MaxConvertMemoryBytes") || !tt.refused && err != nil {
			t.Errorf("%s: %v, want a refusal %v", name, err, tt.refused)
		}
		if !tt.refused && mem.Held() > 60<<20 {
			t.Errorf("%s: %d bytes held", name, mem.Held())
		}
		done()
	}
}

// TestFromNode_RefusesElementsRepeatedByDrawings checks that what the drawings
// of a document repeat adds up: each draws less than one alone may.
func TestFromNode_RefusesElementsRepeatedByDrawings(t *testing.T) {
	t.Parallel()
	const drawings = 200
	src := `<svg>` + usesOfUses(`<g id="n0"/>`, 6) + `</svg>` + strings.Repeat(`<svg width="10" height="10"><use href="#n6"/></svg>`, drawings)
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	var p *Page
	drawn := 0
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "svg" {
			continue
		}
		if p == nil {
			d, err := FromNode(ctx, n, Options{})
			if err != nil {
				t.Fatal(err)
			}
			ids := d.ids
			p = d.page
			p.Element = func(_ *html.Node, id string) (*html.Node, bool) { return ids[id], true }
		}
		if _, err = FromNode(ctx, n, Options{Page: p}); err != nil {
			break
		}
		drawn++
	}
	if limits.Field(err) != "MaxConvertMemoryBytes" || drawn < 10 {
		t.Errorf("%d drawings are drawn, then %v, want at least 10, then a refusal", drawn, err)
	}
}

// TestDraw_RepeatedAtOtherSizes checks that a drawing drawn at many sizes
// counts once.
func TestDraw_RepeatedAtOtherSizes(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	d, err := Parse(ctx, []byte(`<svg width="10" height="10">`+strings.Repeat("<g/>", 1000)+`</svg>`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	before := mem.Held()
	for i := range 300 {
		d.Draw(ctx, typeset.Rect{Width: float64(10 + i), Height: 10})
	}
	if err := mem.Err(); err != nil || mem.Held() != before {
		t.Errorf("300 sizes: %v, %d bytes more", err, mem.Held()-before)
	}
}
