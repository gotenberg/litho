package svg

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// shapesOf returns the style of each rect of the drawing src.
func shapesOf(t *testing.T, src string) (*Document, []*style) {
	t.Helper()
	d := parse(t, src)
	var out []*style
	for n := range d.root.Descendants() {
		if n.Type == html.ElementNode && n.Data == "rect" {
			out = append(out, d.styleOf(context.Background(), n))
		}
	}
	return d, out
}

// TestStyle_SharesValues checks that elements of the same declarations under
// one parent share their values, whatever their geometry and transforms, and
// that no others do.
func TestStyle_SharesValues(t *testing.T) {
	t.Parallel()
	const first = `<rect fill="teal" width="5" height="5"/>`
	for name, tt := range map[string]struct {
		css, second string
		shared      bool
	}{
		"same":                       {"", first, true},
		"geometry":                   {"", `<rect x="9" fill="teal" width="7" height="5"/>`, true},
		"geometry of a rule":         {".a{width:9px}", `<rect class="a" fill="teal"/>`, true},
		"transform":                  {"", `<rect transform="scale(2)" fill="teal"/>`, true},
		"rule of the same value":     {".a{fill:teal}", `<rect class="a"/>`, false},
		"another value":              {"", `<rect fill="red"/>`, false},
		"another property":           {"", `<rect fill="teal" stroke="red"/>`, false},
		"language":                   {"", `<rect lang="fr" fill="teal"/>`, false},
		"all":                        {".a{all:unset}", `<rect class="a"/>`, false},
		"another parent":             {"", `<g fill="red">` + first + `</g>`, false},
		"through a transformed one":  {"", `<g transform="scale(2)">` + first + `</g>`, false},
		"value that is not valid":    {"", `<rect fill="teal" stroke="nothing"/>`, false},
		"value left after a removal": {".a{fill:revert}", `<rect class="a" fill="teal"/>`, false},
	} {
		_, st := shapesOf(t, `<svg width="40" height="40"><style>`+tt.css+`</style>`+first+tt.second+`</svg>`)
		if got := st[0].values == st[1].values; got != tt.shared {
			t.Errorf("%s: shared is %v, want %v", name, got, tt.shared)
		}
	}
	_, st := shapesOf(t, `<svg width="40" height="40"><g>`+first+`</g><g transform="scale(2)">`+first+`</g></svg>`)
	if st[0].values != st[1].values {
		t.Error("the shapes of two groups of the same values do not share theirs")
	}
	_, st = shapesOf(t, `<svg width="40" height="40"><rect transform="scale(2)" fill="teal"/><rect transform="scale(3)" fill="teal"/><rect fill="teal"/></svg>`)
	if st[0].transforms.attr.A != 2 || st[1].transforms.attr.A != 3 || st[2].transforms != nil {
		t.Error("shapes that share their values share their transforms")
	}
}

// TestStyle_SharesAlternatingValues checks that two styles that alternate both
// share their values, whatever their declarations hash to: the seed of the
// hash changes from run to run, and one pair in 32 falls on the same slots.
func TestStyle_SharesAlternatingValues(t *testing.T) {
	t.Parallel()
	for i := range 256 {
		one := `<rect fill="#0000` + hex(i) + `" width="5" height="5"/>`
		two := `<rect fill="#ff00` + hex(i) + `" width="5" height="5"/>`
		_, st := shapesOf(t, `<svg width="40" height="40">`+one+two+one+two+`</svg>`)
		if st[0].values != st[2].values || st[1].values != st[3].values {
			t.Fatalf("pair %d: styles that alternate do not share their values", i)
		}
	}
}

// hex returns i, below 256, as two hexadecimal digits.
func hex(i int) string { return strconv.FormatInt(int64(i)+256, 16)[1:] }

// TestDraw_ChartAllocations bounds what a drawing of many shapes of a few
// styles allocates for each: its path and little more, a style of its own
// taking most of a kilobyte.
func TestDraw_ChartAllocations(t *testing.T) {
	const shapes = 4000
	var b strings.Builder
	b.WriteString(`<svg width="700" height="700"><style>.a{fill:teal}.b{fill:none;stroke:red}</style>`)
	for i := range shapes / 2 {
		b.WriteString(`<rect class="a" x="` + strconv.Itoa(i%700) + `" width="5" height="5"/><rect fill="blue" y="` + strconv.Itoa(i%700) + `" width="5" height="5"/>`)
	}
	b.WriteString(`</svg>`)
	d := parse(t, b.String())
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	content := newRenderer(context.Background(), d, 700, 700, identity).root()
	runtime.ReadMemStats(&after)
	if len(content) == 0 {
		t.Fatal("nothing is drawn")
	}
	if got := (after.TotalAlloc - before.TotalAlloc) / shapes; got > 1200 {
		t.Errorf("a shape allocates %d bytes, want 1200 or fewer", got)
	}
}
