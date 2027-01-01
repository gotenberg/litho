package email

import "testing"

// TestFileName_Unnamed checks that a file without a name takes the extension
// of its media type, a template its own.
func TestFileName_Unnamed(t *testing.T) {
	t.Parallel()
	for mimeType, want := range map[string]string{
		"application/vnd.oasis.opendocument.graphics":          "attachment-3.odg",
		"application/vnd.oasis.opendocument.graphics-template": "attachment-3.otg",
		"application/x-unknown":                                "attachment-3",
	} {
		if got := fileName(" .", mimeType, 3); got != want {
			t.Errorf("a file of %s is named %q, want %q", mimeType, got, want)
		}
	}
}
