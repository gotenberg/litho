package pdf

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// TestConvert_RefusesTheOtherPageDocument checks that FromODP refuses a
// drawing and FromODG a presentation, flat or packed, with
// ErrConvertMalformed and an error that names what the document is, and that
// FromODG reads a drawing template.
func TestConvert_RefusesTheOtherPageDocument(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	odp := []byte(testODP("28cm", "21cm"))
	odg := []byte(asDrawing(string(odp)))
	for _, tc := range []struct {
		name   string
		format testFormat
		src    []byte
		// names is what the error says of the document, "" for a conversion.
		names string
	}{
		{"flat drawing as ODP", formatODP, odg, `"application/vnd.oasis.opendocument.graphics", not a presentation`},
		{"drawing as ODP", formatODP, packFlatODF(t, odg), `"application/vnd.oasis.opendocument.graphics", not a presentation`},
		{"flat presentation as ODG", formatODG, odp, `"application/vnd.oasis.opendocument.presentation", not a drawing`},
		{"presentation as ODG", formatODG, packFlatODF(t, odp), `"application/vnd.oasis.opendocument.presentation", not a drawing`},
		{"presentation body in an ODG", formatODG, bytes.ReplaceAll(odp, []byte("opendocument.presentation"), []byte("opendocument.graphics")), "no office:drawing body"},
		{"drawing template", formatODG, packFlatODF(t, bytes.ReplaceAll(odg, []byte("opendocument.graphics"), []byte("opendocument.graphics-template"))), ""},
	} {
		_, err := fromFormat(tc.format, bytes.NewReader(tc.src), fonts).WriteTo(context.Background(), &bytes.Buffer{})
		if tc.names == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if !errors.Is(err, ErrConvertMalformed) || !strings.Contains(err.Error(), tc.names) {
			t.Errorf("%s: %v, want ErrConvertMalformed naming %s", tc.name, err, tc.names)
		}
	}
}
