package svg

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// passesOf returns the passes the filter of the primitives prims takes over a box
// of 100 by 100 user units, at k pixels each.
func passesOf(t *testing.T, prims string, k float64) int64 {
	t.Helper()
	g, found := parse(t, `<svg><filter id="f">`+prims+`</filter></svg>`).graph(context.Background(), "f", 100, 100)
	if !found {
		t.Fatal("no filter")
	}
	return g.passes(k)
}

func TestFilterWork_CountsWhatIsSlow(t *testing.T) {
	const spot = `<feSpotLight/>`
	box := `<feConvolveMatrix order="16" kernelMatrix="` + strings.Repeat("1 ", 256) + `"/>`
	mixed := `<feConvolveMatrix order="16" kernelMatrix="` + strings.Repeat("1 ", 255) + `2"/>`
	for prims, want := range map[string]int64{
		``:                                    0,
		`<desc/><feFlood/><feOffset/>`:        2,
		`<feFlood/><feTurbulence/><feFlood/>`: 1,
		`<feMerge><feMergeNode/><desc/><feMergeNode/></feMerge>`: 3,
		`<feBlend mode="screen"/><feBlend mode="hue"/>`:          5,
		`<feMorphology/>`:                  3,
		`<feTurbulence/>`:                  3,
		`<feTurbulence numOctaves="1e9"/>`: 19,
		`<feConvolveMatrix order="16"/>`:   1,
		box:                                1,
		mixed:                              1 + 36,
		`<feConvolveMatrix order="1000"/>`: 1,
		`<feDiffuseLighting/><feDiffuseLighting>` + spot + `</feDiffuseLighting>`:    1 + 4,
		`<feSpecularLighting/><feSpecularLighting>` + spot + `</feSpecularLighting>`: 3 + 6,
		`<feImage/><feDisplacementMap/>`:                                             3,
		`<feGaussianBlur/><feGaussianBlur stdDeviation="3"/>`:                        1 + 1 + 1 + 1 + 14,
		`<feDropShadow stdDeviation="3"/>`:                                           2 + 3,
		// Past 16 pixels a blur takes cells, and a wrapped one its kernel.
		`<feGaussianBlur stdDeviation="5"/>`:                     1 + 2 + 3,
		`<feGaussianBlur stdDeviation="1e9 0"/>`:                 1 + 2,
		`<feGaussianBlur stdDeviation="1e9 0" edgeMode="wrap"/>`: 1 + 1 + 204,
		`<feDropShadow stdDeviation="5"/>`:                       2 + 1,
	} {
		// Four pixels a user unit: a deviation of 3 is one of 12 pixels.
		if got := passesOf(t, prims, 4); got != want {
			t.Errorf("%s: %d passes, want %d", prims, got, want)
		}
	}
}

// TestFilterWork_RealFiltersFit checks that a page holds the filters a document
// lays over a whole sheet of Letter paper, at their full resolution.
func TestFilterWork_RealFiltersFit(t *testing.T) {
	var shadow strings.Builder
	for _, s := range []string{"2", "4", "8"} {
		shadow.WriteString(`<feGaussianBlur in="SourceAlpha" stdDeviation="` + s + `"/><feOffset dy="4" result="o"/><feFlood/><feComposite in2="o" operator="in" result="s` + s + `"/>`)
	}
	shadow.WriteString(`<feMerge><feMergeNode in="s2"/><feMergeNode in="s4"/><feMergeNode in="s8"/><feMergeNode in="SourceGraphic"/></feMerge>`)
	for name, tc := range map[string]struct {
		prims string
		sheet effect.Resolution
		k     float64
		times int
	}{
		"paper":  {`<feTurbulence type="fractalNoise" numOctaves="5"/><feDiffuseLighting><feDistantLight/></feDiffuseLighting><feComposite in2="SourceGraphic"/>`, effect.Resolution{W: 2550, H: 3300}, 3.125, 3},
		"shadow": {shadow.String(), effect.Resolution{W: 1632, H: 2112}, 2, 2},
	} {
		var page effect.Page
		n := 0
		for page.TakePasses(tc.sheet, passesOf(t, tc.prims, tc.k)) {
			n++
		}
		if n < tc.times {
			t.Errorf("%s: a page holds %d sheets, want %d", name, n, tc.times)
		}
	}
}

// TestFilterDef_ReadOnce checks that a filter is read once however many elements
// name it, one the pixels of the page refuse among them.
func TestFilterDef_ReadOnce(t *testing.T) {
	const kernels, elements = 3000, 3000
	d := parse(t, `<svg width="400" height="400"><filter id="f">`+strings.Repeat(`<feConvolveMatrix order="3" kernelMatrix="1 2 3 4 5 6 7 8 9"/>`, kernels)+`</filter>`+
		strings.Repeat(`<rect width="400" height="400" filter="url(#f)"/>`, elements)+`</svg>`)
	if len(d.filters) != 1 {
		t.Fatalf("%d filters read, want 1", len(d.filters))
	}
	// Read for each element, they take a minute.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	d.Draw(ctx, typeset.Rect{Width: 300, Height: 300})
	if ctx.Err() != nil {
		t.Error("the drawing does not end in time")
	}
	fe := d.byID("f")
	if d.filterDef(fe) != d.filterDef(fe) {
		t.Error("the filter is read again")
	}
}
