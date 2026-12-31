package compliance

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// FuzzFontShowsMatchesUsage pins that [FontShows] gathers from operations
// taken one at a time the codes, strings and visible flags [collectFontUsage]
// reads from them all, whatever the content.
func FuzzFontShowsMatchesUsage(f *testing.F) {
	for _, seed := range append(slices.Clone(shownFontsSeeds), "BT /F1 12 Tf () Tj 3 Tr /F2 1 Tf () Tj [-1112] TJ (a) Tj (b) Tj ET", "/F1 1 Tf 3 Tr 0 (a) Tj") {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		ops, _ := content.ParseStreamData(context.Background(), data) // A stream that fails to parse still yields the operators read before the failure, which both read.
		var shows FontShows
		for _, op := range ops {
			shows.Add(op)
		}
		usage := collectFontUsage(ops)
		// A text operator whose operand is no string leaves an empty entry.
		maps.DeleteFunc(usage, func(_ string, u *fontUsageInfo) bool { return !u.visible && len(u.rawStrings) == 0 })
		if len(shows.ByName) != len(usage) {
			t.Fatalf("%d fonts show text, want %d", len(shows.ByName), len(usage))
		}
		for name, u := range usage {
			got := shows.ByName[name]
			if got == nil {
				t.Fatalf("font %q shows text and is missing", name)
			}
			if got.Visible != u.visible || got.ShowsCodes != (len(u.charCodes) > 0) || !slices.Equal(got.Strings, u.rawStrings) {
				t.Fatalf("font %q: %t %t %q, want %t %v %q", name, got.Visible, got.ShowsCodes, got.Strings, u.visible, u.charCodes, u.rawStrings)
			}
			for code, shown := range got.Codes {
				if shown != u.charCodes[byte(code)] {
					t.Fatalf("font %q: code %d shown %t, want %t", name, code, shown, !shown)
				}
			}
		}
	})
}
