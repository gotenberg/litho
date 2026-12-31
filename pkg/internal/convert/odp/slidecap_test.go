package odp

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReadDocument_FailsAPresentationItsPagesCannotPrint checks that a
// presentation whose printed slides need more pages than the conversion
// allows fails with limits.ErrTooManyPages before a slide is read, that
// hidden slides it does not print do not count, and that notes pages and
// handouts count as the pages they take.
func TestReadDocument_FailsAPresentationItsPagesCannotPrint(t *testing.T) {
	t.Parallel()
	hide := `<style:style style:name="dp1" style:family="drawing-page"><style:drawing-page-properties presentation:visibility="hidden"/></style:style>`
	hidden := `<draw:page draw:style-name="dp1" draw:master-page-name="Default"/>`
	data := flat{auto: hide, master: `<style:master-page style:name="Default"/>`, body: page("") + hidden + strings.Repeat(page(""), 2)}.bytes()
	for _, tc := range []struct {
		name string
		opts office.Options
		fail bool
	}{
		{"three printed on three pages", office.Options{MaxPages: 3}, false},
		{"three printed on two pages", office.Options{MaxPages: 2}, true},
		{"hidden slides printed", office.Options{MaxPages: 3, HiddenSlides: true}, true},
		{"notes pages", office.Options{MaxPages: 5, Notes: models.NotesAfterSlides}, true},
		{"notes pages that fit", office.Options{MaxPages: 6, Notes: models.NotesAfterSlides}, false},
		{"handouts of two", office.Options{MaxPages: 2, Handouts: 2}, false},
	} {
		doc, _, err := readDocument(t.Context(), office.NewSource(data), nil, tc.opts, &impress)
		if got := errors.Is(err, limits.ErrTooManyPages); got != tc.fail || !tc.fail && (err != nil || len(doc.Slides) != 4) {
			t.Errorf("%s: %v, want failure %t", tc.name, err, tc.fail)
		}
	}
}
