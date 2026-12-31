package office

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// decodeAll decodes every token of in, marking each, and returns the
// decoder's last error, nil at the end of the input.
func decodeAll(in *TokenReader) error {
	d := xml.NewDecoder(in)
	for {
		if _, err := d.RawToken(); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		in.Mark()
	}
}

// TestTokenReader_ChargesALongToken checks that a document of many short
// tokens reads to its end charging nothing, that a long token reads whole
// where the memory budget has room for it and gives its charge back, and
// that one past the budget fails before the decoder holds it.
func TestTokenReader_ChargesALongToken(t *testing.T) {
	t.Parallel()
	const long = 3 << 20
	for name, tc := range map[string]struct {
		doc  string
		peak int64
	}{
		"many tokens":    {"<a>" + strings.Repeat("<b>12345678</b>", long/8) + "</a>", 0},
		"character data": {"<a>" + strings.Repeat("x", long) + "</a>", long},
		"white space":    {"<?xml version=\"1.0\"?>" + strings.Repeat(" ", long) + "<a/>", long},
		"attribute":      {`<a v="` + strings.Repeat("x", long) + `"/>`, long},
		"comment":        {"<a><!--" + strings.Repeat("x", long) + "--></a>", long},
	} {
		_, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		if err := decodeAll(NewTokenReader(strings.NewReader(tc.doc), mem)); err != nil || mem.Held() != 0 || mem.Peak() < tc.peak || tc.peak == 0 && mem.Peak() != 0 {
			t.Errorf("%s: %v, %d bytes held, peak %d, want at least %d", name, err, mem.Held(), mem.Peak(), tc.peak)
		}
		done()
		if tc.peak == 0 {
			continue
		}
		_, mem, done = limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 6 << 20})
		if err := decodeAll(NewTokenReader(strings.NewReader(tc.doc), mem)); limits.Field(err) != "MaxConvertMemoryBytes" {
			t.Errorf("%s under 6 MiB: %v, want the budget's refusal", name, err)
		}
		done()
	}
}

// TestTokenReader_CharsetInput checks a charset reader reading the
// TokenReader through Read: a long token is charged as well.
func TestTokenReader_CharsetInput(t *testing.T) {
	t.Parallel()
	_, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 6 << 20})
	defer done()
	in := NewTokenReader(strings.NewReader(strings.Repeat("y", 4<<20)), mem)
	if n, err := io.CopyN(io.Discard, in, 3<<19); err != nil || mem.Held() == 0 {
		t.Fatalf("read %d bytes, %v, %d held", n, err, mem.Held())
	}
	in.Mark()
	if mem.Held() != 0 {
		t.Errorf("%d bytes held after Mark", mem.Held())
	}
	if _, err := io.Copy(io.Discard, in); limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("read past the budget = %v", err)
	}
}

// utf16 encodes s as UTF-16 in the byte order big says, its byte order
// mark first.
func utf16(s string, big bool) []byte {
	out := []byte{0xFF, 0xFE}
	if big {
		out = []byte{0xFE, 0xFF}
	}
	for _, r := range s {
		hi, lo := byte(r>>8), byte(r) //nolint:gosec // the two bytes of a code unit of the BMP
		if big {
			out = append(out, hi, lo)
		} else {
			out = append(out, lo, hi)
		}
	}
	return out
}

// TestTokenReader_DecodesUTF16 checks that a stream opening with a UTF-16
// byte order mark reads as UTF-8 without the mark (XML 1.0, 4.3.3), in
// both byte orders, and that a stream without one is read as it is.
func TestTokenReader_DecodesUTF16(t *testing.T) {
	t.Parallel()
	const doc = `<?xml version="1.0"?><a>été</a>`
	for _, big := range []bool{false, true} {
		got, err := io.ReadAll(NewTokenReader(strings.NewReader(string(utf16(doc, big))), nil))
		if err != nil || string(got) != doc {
			t.Errorf("big endian %t: %q, %v; want %q", big, got, err, doc)
		}
	}
	for _, plain := range []string{doc, "", "<"} {
		got, err := io.ReadAll(NewTokenReader(strings.NewReader(plain), nil))
		if err != nil || string(got) != plain {
			t.Errorf("%q read as %q, %v", plain, got, err)
		}
	}
}

// TestTokenReader_Peek checks that the bytes looked at stay to be read, and
// that a source that fails says so to the read after.
func TestTokenReader_Peek(t *testing.T) {
	t.Parallel()
	failure := errors.New("no more")
	in := NewTokenReader(io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(failure)), nil)
	for _, want := range []string{"ab", "abc"} {
		if got := string(in.Peek(len(want))); got != want {
			t.Errorf("the first %d bytes are %q, want %q", len(want), got, want)
		}
	}
	if got := string(in.Peek(9)); got != "abc" {
		t.Errorf("the first bytes of three are %q", got)
	}
	if got, err := io.ReadAll(in); string(got) != "abc" || !errors.Is(err, failure) {
		t.Errorf("read %q, %v after the look, want abc and the failure of the source", got, err)
	}
}
