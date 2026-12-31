package odp

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestComments_InGroupsAreWarned checks that, when comments are written, one in
// a group says that it is not.
func TestComments_InGroupsAreWarned(t *testing.T) {
	t.Parallel()
	const comment = `<office:annotation svg:x="1cm" svg:y="1cm"><text:p>c</text:p></office:annotation>`
	for name, tc := range map[string]struct {
		body string
		want bool
	}{
		"page":  {page(comment), false},
		"group": {page(`<draw:g>` + comment + `</draw:g>`), true},
	} {
		_, warnings, err := readDocument(context.Background(), office.NewSource(flat{body: tc.body}.bytes()), nil, office.Options{Comments: models.CommentsAnnotations}, &impress)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasWarningAbout(warnings, warn.ContentUnsupported, "comments"); got != tc.want {
			t.Errorf("%s: warnings %+v, want one: %v", name, warnings, tc.want)
		}
	}
}
