package svg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

func TestFilterList_DrawsEachPlace(t *testing.T) {
	// A blue square of 20 with a red shadow 8 to the right and below, unless
	// the case says otherwise: (16, 16) is in the square, (34, 34) in the
	// shadow alone.
	const shadow = `filter: drop-shadow(8px 8px red)`
	square := func(style string) string {
		return `<rect x="10" y="10" width="20" height="20" fill="blue" style="` + style + `"/>`
	}
	at34 := func(c [3]uint8) []probe { return []probe{{16, 16, blue}, {34, 34, c}} }
	tests := []struct {
		name, svg string
		probes    []probe
	}{
		{"shape", square(shadow), at34(red)},
		{"attribute", `<rect x="10" y="10" width="20" height="20" fill="blue" filter="drop-shadow(8 8 red)"/>`, at34(red)},
		{"group", `<g style="` + shadow + `">` + square("") + `</g>`, at34(red)},
		{"use", `<defs><rect id="r" width="20" height="20" fill="blue"/></defs><use href="#r" x="10" y="10" style="` + shadow + `"/>`, at34(red)},
		{"currentColor of the element", `<g color="lime">` + square("filter: drop-shadow(8px 8px)") + `</g>`, at34(lime)},
		{"inherited currentColor", `<g color="lime" style="filter: drop-shadow(8px 8px)">` + square("color: red; filter: inherit") + `</g>`, at34(red)},
		{"em", square("font-size: 4px; filter: drop-shadow(2em 2em red)"), at34(red)},
		{"var()", `<g style="--f: drop-shadow(8px 8px red)">` + square("filter: var(--f)") + `</g>`, at34(red)},
		{"none", square("filter: none"), at34(white)},
		{"invalid", square("filter: star(5)"), at34(white)},
		{"url() first", `<filter id="f"><feFlood flood-color="lime"/></filter>` + square("filter: url(#f) drop-shadow(8px 8px red)"), []probe{{16, 16, lime}, {36, 36, red}}},
		{"url() last", `<filter id="f"><feOffset dx="-8"/></filter>` + square("filter: grayscale(0) url(#f)"), []probe{{26, 20, white}, {14, 20, blue}}},
		{"missing url()", square("filter: url(#none) drop-shadow(8px 8px red)"), at34(red)},
		{"url() of no area", `<filter id="f" width="0"><feOffset/></filter>` + square("filter: url(#f) blur(0)"), []probe{{16, 16, white}}},
		{"only missing url()s", square("filter: url(#none) url(#neither)"), at34(white)},
		{"scale", `<g transform="scale(2)"><rect x="5" y="5" width="10" height="10" fill="blue" style="filter: drop-shadow(4px 4px red)"/></g>`, at34(red)},
		{"rotation", `<g transform="rotate(90 20 20)">` + square(shadow) + `</g>`, []probe{{16, 16, blue}, {6, 34, red}, {34, 34, white}}},
		{"mirror", `<g transform="translate(40) scale(-1 1)">` + square(shadow) + `</g>`, []probe{{16, 16, blue}, {6, 34, red}, {34, 34, white}}},
		{"nested svg", `<svg x="10" y="10" width="30" height="30" viewBox="0 0 15 15" style="filter: drop-shadow(4px 4px red)"><rect width="10" height="10" fill="blue"/></svg>`, at34(red)},
		{"under groups past the nesting", `<g opacity=".999"><g opacity=".999"><g opacity=".999"><g transform="translate(5 5)"><rect x="5" y="5" width="20" height="20" fill="blue" style="` + shadow + `"/></g></g></g></g>`, at34(red)},
		{"over opacity", square("opacity: .5; filter: invert(1)"), []probe{{16, 16, [3]uint8{255, 255, 128}}}},
		{"partly out of the drawing", `<rect x="-1000" y="10" width="1030" height="20" fill="blue" style="` + shadow + `"/>`, at34(red)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkProbes(t, draw(t, `<svg width="40" height="40">`+tt.svg+`</svg>`, 40, 40), 4, tt.probes)
		})
	}
}

func TestFilterList_LengthsOfTheRootAreOfTheViewport(t *testing.T) {
	// The viewBox draws a unit as half a pixel: a shadow of 8px on the root
	// lies 8 pixels away, one of 8px on a shape 4.
	const rect = `<rect x="20" y="20" width="40" height="40" fill="blue"`
	root := `<svg width="40" height="40" viewBox="0 0 80 80" style="filter: drop-shadow(8px 8px red)">` + rect + `/></svg>`
	checkProbes(t, draw(t, root, 40, 40), 4, []probe{{16, 16, blue}, {36, 36, red}})
	shape := `<svg width="40" height="40" viewBox="0 0 80 80">` + rect + ` style="filter: drop-shadow(8px 8px red)"/></svg>`
	checkProbes(t, draw(t, shape, 40, 40), 4, []probe{{16, 16, blue}, {32, 32, red}, {36, 36, white}})
}

// TestFilterList_ResolutionOfThePage draws one drawing at two sizes: the
// image holds as many pixels an inch of the page at both.
func TestFilterList_ResolutionOfThePage(t *testing.T) {
	d := parse(t, `<svg width="40" height="40" viewBox="0 0 4 4"><rect x="1" y="1" width="2" height="2" fill="blue" style="filter: invert(1)"/></svg>`)
	small, large := images(t, d, 40, 40), images(t, d, 80, 80)
	// 20 and 40 pixels wide at 3 pixels each, and the image's margin.
	if len(small) != 1 || !strings.HasPrefix(small[0], "72x72 ") || len(large) != 1 || !strings.HasPrefix(large[0], "132x132 ") {
		t.Errorf("images %v and %v, want 72 and 132 pixels wide", small, large)
	}
}

func TestFiltered_KeepsTheTextInvisible(t *testing.T) {
	const image, text = "*typeset.Image", "text invisible=true"
	for filter, want := range map[string]string{
		"blur(1px)":       image + ", " + text,
		"url(#f)":         image + ", " + text,
		"url(#no-area)":   text,
		"url(#no-filter)": "*typeset.Path, text invisible=false",
	} {
		d := parse(t, `<svg width="40" height="40"><filter id="f"><feOffset/></filter><filter id="no-area" width="0"><feOffset/></filter>
			<g style="filter: `+filter+`"><rect width="9" height="9"/><text y="20" font-family="Ahem">ab</text></g></svg>`)
		var got []string
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Text:
					got = append(got, fmt.Sprintf("text invisible=%v", v.Invisible))
				default:
					got = append(got, fmt.Sprintf("%T", f))
				}
			}
		}
		walk(d.Draw(context.Background(), typeset.Rect{Width: 30, Height: 30}))
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: drawn %s, want %s", filter, strings.Join(got, ", "), want)
		}
	}
}

// TestFiltered_SharesEqualImages checks that equal elements under a filter are
// images of one source, which the file holds once.
func TestFiltered_SharesEqualImages(t *testing.T) {
	for _, filter := range []string{"drop-shadow(2px 2px red)", "url(#f)"} {
		ctx, store := typeset.WithPictureStore(context.Background(), t.TempDir(), 0)
		rect := `<rect width="9" height="9" style="filter: ` + filter + `"/>`
		d, err := Parse(ctx, []byte(`<svg width="40" height="40"><filter id="f"><feOffset dx="1"/></filter>`+rect+`<g transform="translate(20 20)">`+rect+`</g></svg>`), Options{})
		if err != nil {
			t.Fatal(err)
		}
		sources, images := map[*typeset.ImageSource]bool{}, 0
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Group:
					walk(v.Content)
				case *typeset.Image:
					sources[v.Source] = true
					images++
				}
			}
		}
		walk(d.Draw(ctx, typeset.Rect{Width: 30, Height: 30}))
		if images != 2 || len(sources) != 1 {
			t.Errorf("%s: %d images of %d sources, want 2 of 1", filter, images, len(sources))
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestFilterList_Warnings(t *testing.T) {
	for style, want := range map[string]string{
		"filter: blur(1px)":                           "",
		"filter: url(#t) blur(1px)":                   "",
		"filter: url(#t)":                             "",
		"filter: url(other.svg#f) blur(1px)":          "outside the SVG drawing",
		"filter: url(other.svg#f)":                    "outside the SVG drawing",
		"filter: " + strings.Repeat("blur(0) ", 9999): "drawn unfiltered",
	} {
		d := parse(t, `<svg width="400" height="400"><filter id="t"><feTurbulence baseFrequency=".1"/></filter><rect width="400" height="400" style="`+style+`"/></svg>`)
		d.Draw(context.Background(), typeset.Rect{Width: 300, Height: 300})
		got := ""
		for _, w := range d.Warnings() {
			got += w.Message
		}
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%.40s: warnings %q, want %q", style, got, want)
		}
	}
}

// TestFilterList_HoldsWhatItKeeps checks that the drawing made for its
// warnings, which no filter is run for, leaves nothing on the budget.
func TestFilterList_HoldsWhatItKeeps(t *testing.T) {
	held := func(style string) int64 {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		shape := `<path style="` + style + `" d="M0 0` + strings.Repeat("L9 9", 1000) + `"/>`
		if _, err := Parse(ctx, []byte(`<svg width="40" height="40">`+shape+`</svg>`), Options{}); err != nil {
			t.Fatal(err)
		}
		return mem.Held()
	}
	if with, without := held("filter: blur(1px)"), held(""); with > without {
		t.Errorf("a drawing not kept holds %d bytes, one kept %d", with, without)
	}
}

// TestFiltered_PastTheMemory checks that a filter the memory budget refuses ends
// the drawing: it names no other reason, and draws nothing unfiltered.
func TestFiltered_PastTheMemory(t *testing.T) {
	for _, filter := range []string{"blur(1px)", "url(#f)"} {
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
		defer done()
		d := &Document{record: &record{warned: map[string]bool{}}}
		var frags []typeset.Fragment
		if got, err := Parse(ctx, []byte(`<svg width="900" height="900"><filter id="f"><feGaussianBlur stdDeviation="1"/></filter><rect width="900" height="900" style="filter: `+filter+`"/></svg>`), Options{}); err == nil {
			d, frags = got, got.Draw(ctx, typeset.Rect{Width: 675, Height: 675})
		}
		if err := limits.BudgetFrom(ctx).Err(); !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s: error %v, want the limit", filter, err)
		}
		if w := d.Warnings(); len(w) > 0 || len(frags) > 0 {
			t.Errorf("%s: warnings %+v, %d fragments, want none", filter, w, len(frags))
		}
	}
}

// TestFiltered_PastThePixels checks that a filter the pixels of a drawing do not
// hold says so by the same code whatever names it.
func TestFiltered_PastThePixels(t *testing.T) {
	offsets := strings.Repeat(`<feOffset dx="0"/>`, 2000)
	for name, filter := range map[string]string{
		"a filter element":   `style="filter: url(#f)"`,
		"a list":             `style="filter: url(#f) invert(1)"`,
		"one of the pixels":  `style="filter: url(#g)"`,
		"a filter attribute": `filter="url(#f)"`,
	} {
		d := parse(t, `<svg width="900" height="900"><filter id="f">`+offsets+`</filter><filter id="g">`+offsets+`<feConvolveMatrix/></filter><rect width="900" height="900" `+filter+`/></svg>`)
		if len(images(t, d, 900, 900)) > 0 {
			t.Errorf("%s: an image drawn", name)
		}
		if w := d.Warnings(); len(w) != 1 || w[0].Code != warn.LimitReached || !strings.Contains(w[0].Message, "drawn unfiltered") {
			t.Errorf("%s: warnings %+v, want the limit", name, w)
		}
	}
}

// TestFiltered_PastTheArea checks that a filter region too large to draw leaves
// its element unfiltered, and the elements around it as they are.
func TestFiltered_PastTheArea(t *testing.T) {
	for name, content := range map[string]string{
		"a filter element": `<rect width="40" height="90" fill="red" filter="url(#f)"/>`,
		// A mask is drawn apart from the page, which bounds what a list draws.
		"a list": `<mask id="m"><rect width="40" height="90" fill="#fff" style="filter: url(#f) invert(1)"/></mask><rect width="90" height="90" fill="red" mask="url(#m)"/>`,
	} {
		d := parse(t, `<svg width="90" height="90"><filter id="f" filterUnits="userSpaceOnUse" x="-10000" y="-10000" width="100000" height="100000"><feGaussianBlur stdDeviation="2"/></filter>`+
			content+`<rect x="50" width="40" height="90" fill="blue"/></svg>`)
		checkProbes(t, drawDoc(t, d, 90, 90), 2, []probe{{20, 45, red}, {70, 45, blue}})
		if w := d.Warnings(); len(w) != 1 || w[0].Code != warn.LimitReached {
			t.Errorf("%s: warnings %+v, want the limit", name, w)
		}
	}
}
