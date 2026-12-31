package odp

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_RubyAndNotesAreWarned checks that the text over a ruby base and a
// footnote say that they are not drawn.
func TestRead_RubyAndNotesAreWarned(t *testing.T) {
	t.Parallel()
	frame := func(content string) string {
		return page(`<draw:frame svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="2cm">` + content + `</draw:frame>`)
	}
	text := func(content string) string {
		return frame(`<draw:text-box><text:p>` + content + `</text:p></draw:text-box>`)
	}
	for name, tc := range map[string]struct {
		body, about string
		want        bool
	}{
		"ruby":            {text(`<text:ruby><text:ruby-base>base</text:ruby-base><text:ruby-text>over</text:ruby-text></text:ruby>`), "ruby text", true},
		"empty ruby text": {text(`<text:ruby><text:ruby-base>base</text:ruby-base><text:ruby-text/></text:ruby>`), "ruby text", false},
		"note":            {text(`a<text:note text:note-class="footnote"><text:note-body><text:p>n</text:p></text:note-body></text:note>`), "footnotes and endnotes in a presentation's text", true},
	} {
		_, warnings := read(t, flat{body: tc.body}.bytes())
		if got := hasWarningAbout(warnings, warn.ContentUnsupported, tc.about); got != tc.want {
			t.Errorf("%s: warnings %+v, want one about %q: %v", name, warnings, tc.about, tc.want)
		}
		about := strings.Replace(tc.about, "presentation", "drawing", 1)
		if _, warnings := readDrawing(t, flat{body: tc.body}, office.Options{}); hasWarningAbout(warnings, warn.ContentUnsupported, about) != tc.want {
			t.Errorf("%s: warnings of a drawing %+v, want one about %q: %v", name, warnings, about, tc.want)
		}
	}
}
