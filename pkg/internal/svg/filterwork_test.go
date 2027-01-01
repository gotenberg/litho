package svg

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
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
		strings.Replace(mixed, "order", `targetX="16" order`, 1):                     1, // draws nothing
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
	for name, tc := range map[string]struct {
		kernels int
		refused bool
	}{"drawn": {2, false}, "refused": {100_000, true}} {
		t.Run(name, func(t *testing.T) {
			d := parse(t, `<svg width="40" height="40"><filter id="f">`+strings.Repeat(`<feConvolveMatrix order="3" kernelMatrix="1 2 3 4 5 6 7 8 9"/>`, tc.kernels)+`</filter>`+
				strings.Repeat(`<rect width="40" height="40" filter="url(#f)"/>`, 3)+`</svg>`)
			fe := d.byID("f")
			read := d.filters[fe]
			if read == nil || len(d.filters) != 1 {
				t.Fatalf("%d filters read, want that of the elements", len(d.filters))
			}
			d.Draw(t.Context(), typeset.Rect{Width: 30, Height: 30})
			refused := func(w typeset.Warning) bool { return strings.Contains(w.Message, "pixels") }
			if got := slices.ContainsFunc(d.Warnings(), refused); got != tc.refused {
				t.Errorf("warnings %+v, want a refusal %t", d.Warnings(), tc.refused)
			}
			if d.filters[fe] != read {
				t.Error("the drawing reads the filter again")
			}
			if g, _ := d.graph(t.Context(), "f", 40, 40); g.filterDef != read {
				t.Error("an element reads the filter again")
			}
		})
	}
}

// TestFilterDef_Charged checks that what a filter read is kept in counts in the
// memory budget: its primitives and the weights of its kernels.
func TestFilterDef_Charged(t *testing.T) {
	held := func(prims string) int64 {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		d, err := Parse(ctx, []byte(`<svg width="9" height="9"><filter id="f">`+prims+`</filter></svg>`), Options{})
		if err != nil {
			t.Fatal(err)
		}
		before := mem.Held()
		d.filterDef(d.byID("f"))
		return mem.Held() - before
	}
	if got := held(strings.Repeat(`<feOffset/>`, 100)); got < 100*filterStepCost || filterStepCost < int64(unsafe.Sizeof(filterStep{})) {
		t.Errorf("%d bytes for 100 primitives of %d", got, unsafe.Sizeof(filterStep{}))
	}
	weights := strings.Repeat("1 ", maxKernelWeights)
	if got := held(`<feConvolveMatrix order="16" kernelMatrix="`+weights+`"/>`) - held(`<feOffset/>`); got != 8*maxKernelWeights {
		t.Errorf("%d bytes for %d weights", got, maxKernelWeights)
	}
}

// TestKernelOf_CountsWeights checks what a kernel does by the number of weights
// its order states and its matrix holds.
func TestKernelOf_CountsWeights(t *testing.T) {
	for _, tc := range []struct {
		order, weights int
		want           kernelKind
	}{
		{3, 9, kernelDraws}, {3, 8, kernelNone}, {3, 10, kernelNone}, {3, 0, kernelNone},
		{16, 256, kernelDraws}, {17, 289, kernelTooLarge}, {17, 1, kernelNone}, {1000, 1, kernelNone},
	} {
		g := graphOf(t, `<feConvolveMatrix order="`+strconv.Itoa(tc.order)+`" kernelMatrix="`+strings.TrimSpace(strings.Repeat("1 ", tc.weights))+`"/>`)
		if got := g.steps[0].kind; got != tc.want {
			t.Errorf("order %d of %d weights: %d, want %d", tc.order, tc.weights, got, tc.want)
		}
	}
}
