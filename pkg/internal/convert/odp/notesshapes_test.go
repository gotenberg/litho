package odp

import (
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/models"
)

// TestNotes_OtherShapes checks that the shapes and the text frames put on a
// notes page beside its notes are read for that page, that a frame whose text
// stands in for missing notes is not read twice, and that none is read when no
// notes page prints.
func TestNotes_OtherShapes(t *testing.T) {
	t.Parallel()
	frame := func(name, attrs, text string) string {
		return `<draw:frame draw:name="` + name + `" ` + attrs + ` svg:width="5cm" svg:height="1cm"><draw:text-box><text:p>` + text + `</text:p></draw:text-box></draw:frame>`
	}
	const rect = `<draw:rect draw:name="rect" svg:width="1cm" svg:height="1cm"/>`
	notes := frame("notes", `presentation:class="notes"`, "note")
	loose := frame("loose", "", "loose")
	header := frame("header", `presentation:class="header"`, "head")
	only := office.Options{Notes: models.NotesOnly}
	for name, tc := range map[string]struct {
		content, text string
		opts          office.Options
		want          []string
	}{
		"beside the notes":  {notes + loose + rect + header, "note", only, []string{"loose", "rect"}},
		"in their place":    {loose + rect, "loose", only, []string{"rect"}},
		"notes not printed": {notes + loose + rect, "note", office.Options{}, nil},
	} {
		data := flat{body: page(`<presentation:notes>` + tc.content + `</presentation:notes>`)}.bytes()
		doc, _, err := readDocument(context.Background(), office.NewSource(data), nil, tc.opts, &impress)
		if err != nil {
			t.Fatal(err)
		}
		s := doc.Slides[0]
		if got := texts(s.Notes); !slices.Equal(got, []string{tc.text}) {
			t.Errorf("%s: notes %q, want %q", name, got, tc.text)
		}
		var got []string
		for _, sh := range s.NotesShapes {
			got = append(got, sh.Name)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: shapes %q, want %q", name, got, tc.want)
		}
	}
}
