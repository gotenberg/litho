package odf

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestPictureDecoder_ReportsWhatItCannotRead gives every way a draw:image
// names no picture the warning the three converters print.
func TestPictureDecoder_ReportsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	p, err := Open(t.Context(), zipOf(t, "mimetype", MimeText, "content.xml", `<office:document-content `+ns+`><office:body><office:text/></office:body></office:document-content>`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, href string
		bin        *Element
		code       warn.Code
		want       string
	}{
		{"linked", "https://example.com/a.png", nil, warn.PictureMissing, "a linked picture outside the package is not fetched"},
		{"data URI", "data:image/png;base64,AAAA", nil, warn.PictureMissing, "a linked picture outside the package is not fetched"},
		{"no entry", "Pictures/a.png", nil, warn.PictureMissing, "a picture is not read: "},
		{"nothing", "", nil, warn.PictureMissing, "a picture is not read: "},
		{"not base64", "", &Element{Name: xml.Name{Space: NSOffice, Local: "binary-data"}, Children: []*Element{{Text: "*"}}}, warn.PictureUnreadable, "an inline picture's base64 does not decode"},
	} {
		var code warn.Code
		var effect warn.Effect
		var got string
		d := PictureDecoder{
			Warn: func(_ string, c warn.Code, e warn.Effect, msg string) { code, effect, got = c, e, msg },
			Stop: func(error) bool { return false },
		}
		pic, err := d.Picture(t.Context(), p, tc.href, tc.bin)
		if pic != nil || err != nil {
			t.Errorf("%s: picture %v, error %v", tc.name, pic, err)
		}
		if code != tc.code || effect != warn.Omitted || !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: %v, %v, %q; want %v, %q", tc.name, code, effect, got, tc.code, tc.want)
		}
	}
}

// TestPictureDecoder_AnimatedSVG checks that a drawing in a document stands as
// it does without its animations, which office applications do not play.
func TestPictureDecoder_AnimatedSVG(t *testing.T) {
	t.Parallel()
	d := &PictureDecoder{}
	pic, err := d.Decode(t.Context(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><set attributeName="width" to="80"/></svg>`), "a.svg")
	if err != nil || pic == nil || pic.Width != 30 {
		t.Errorf("picture %+v, %v, want it 30 wide", pic, err)
	}
}
