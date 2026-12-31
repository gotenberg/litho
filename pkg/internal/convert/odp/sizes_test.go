package odp

import (
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
)

// TestRead_PagesOfTheirOwnSize checks that each page of a drawing and each
// slide of a presentation has the size of the layout of the master page it
// shows ([reader.masterOf]), the default for a layout of no size.
//
// # Corpus evidence
//
//   - probe, odg: see [reader.slide].
func TestRead_PagesOfTheirOwnSize(t *testing.T) {
	t.Parallel()
	master := func(name, layout string) string {
		return `<style:master-page style:name="` + name + `" style:page-layout-name="` + layout + `"><draw:rect svg:width="1cm" svg:height="1cm"><text:p>` + name + `</text:p></draw:rect></style:master-page>`
	}
	layout := func(name, size string) string {
		return `<style:page-layout style:name="` + name + `"><style:page-layout-properties ` + size + `/></style:page-layout>`
	}
	f := flat{
		auto: layout("la", `fo:page-width="21cm" fo:page-height="14.8cm"`) + layout("lb", `fo:page-width="10cm" fo:page-height="30cm"`) + layout("lc", ""),
		// The master pages in the file's order, C the first.
		master: master("C", "lc") + master("A", "la") + master("B", "lb"),
	}
	names := []string{"", "B", "unknown", "A", "", "C"}
	for _, n := range names {
		if n != "" {
			n = ` draw:master-page-name="` + n + `"`
		}
		f.body += `<draw:page` + n + `/>`
	}
	drawing, _ := readDrawing(t, f, office.Options{DefaultPageWidth: 300, DefaultPageHeight: 400})
	presentation, _, err := Read(context.Background(), f.bytes(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	type size struct {
		master string
		w, h   float64
	}
	for name, tc := range map[string]struct {
		doc  *slides.Document
		want []size
	}{
		"drawing": {drawing, []size{{"C", 300, 400}, {"B", cm(10), cm(30)}, {"B", cm(10), cm(30)}, {"A", cm(21), cm(14.8)}, {"A", cm(21), cm(14.8)}, {"C", 300, 400}}},
		"presentation": {presentation, []size{
			{"C", defaultSlideWidth, defaultSlideHeight}, {"B", cm(10), cm(30)}, {"C", defaultSlideWidth, defaultSlideHeight},
			{"A", cm(21), cm(14.8)}, {"C", defaultSlideWidth, defaultSlideHeight}, {"C", defaultSlideWidth, defaultSlideHeight},
		}},
	} {
		for i, want := range tc.want {
			s := tc.doc.Slides[i]
			if got := shapeTexts(s.Shapes); !slices.Equal(got, []string{want.master}) || !near(s.Width, want.w) || !near(s.Height, want.h) {
				t.Errorf("%s: page %d shows %q on %v by %v, want %q on %v by %v", name, i+1, got, s.Width, s.Height, want.master, want.w, want.h)
			}
		}
	}
}
