package slides

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_MessagesNameWhatTheDocumentIs checks that the warnings and the
// errors of a drawing speak of its pages, and those of a presentation of its
// slides.
func TestConvert_MessagesNameWhatTheDocumentIs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		drawing             bool
		document, page, not string
	}{
		{false, "a presentation prints", "its slide ", "page"},
		{true, "a drawing prints", "its page ", "slide"},
	} {
		doc := deck(&Slide{
			Shapes:   []*Shape{{Kind: KindGeometry, Box: typeset.Rect{X: math.Inf(1), Width: 1, Height: 1}}},
			Comments: []Comment{{Comment: &typeset.Comment{Text: "a"}}},
		})
		doc.Drawing = tc.drawing
		warnings := convert(t, doc, office.Options{}).Warnings
		if len(warnings) != 2 {
			t.Errorf("warnings %+v, want one for the shape and one for the comment", warnings)
		}
		for _, w := range warnings {
			if !strings.Contains(w.Message, tc.page) || strings.Contains(w.Message, tc.not) {
				t.Errorf("drawing %v: %q does not speak of %q", tc.drawing, w.Message, tc.page)
			}
		}
		_, err := Convert(context.Background(), doc, pinnedFonts(t), office.Options{Comments: models.CommentsMargin})
		if err == nil || !strings.Contains(err.Error(), tc.document) {
			t.Errorf("drawing %v: %v, want an error that says %q", tc.drawing, err, tc.document)
		}
	}
}
