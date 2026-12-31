package pdf

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// FuzzFromODG converts a flat drawing whose page, layer, transform, outline and
// text are any strings, under low limits: it writes pages a reader opens, or
// fails with an error of the caller's input, and neither panics nor loops.
func FuzzFromODG(f *testing.F) {
	f.Add("21cm", "29.7cm", "1cm", "always", "Bw==", "rotate (0.5) translate (2cm 3cm)", "0 0 100 100", "M0 0L100 0 50 100Z", "M 0 0 L 21600 0 21600 21600 Z N", "near", "#p")
	f.Add("9000000cm", "1pt", "-5cm", "none", "/w==", "matrix (1 2 3 4 5cm 6cm)", "0 0 1e300 1e-300", "M0 0C1e308 0 1 1 9 9A5 5 0 1 1 3 3z", "U 10800 10800 5400 5400 0 23592960 N", "", "#nowhere")
	f.Add("", "0cm", "100%", "screen", "", "scale (1e9 0) skewX (1.57)", "NaN 0 -1 0", "", "M ?f0 0 X 1 1 Y 2 2 S F", "a\nb", "https://example.com")
	dir := f.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "convert_serif.ttf"), convertTestFont(), 0o600); err != nil {
		f.Fatal(err)
	}
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	f.Fuzz(func(t *testing.T, width, height, at, display, layers, transform, view, path, enhanced, text, link string) {
		for _, s := range []*string{&width, &height, &at, &display, &layers, &transform, &view, &path, &enhanced, &text, &link} {
			*s = escape.Replace(*s)
		}
		size := ` draw:layer="l" svg:width="3cm" svg:height="2cm" `
		words := `<text:p>` + text + `</text:p>`
		src := crowdedODG(`fo:page-width="`+width+`" fo:page-height="`+height+`" fo:margin-left="`+at+`"`,
			`<draw:layer draw:name="l" draw:display="`+display+`"/>`,
			`<draw:line draw:layer="l" svg:x1="`+at+`" svg:y1="0cm" svg:x2="3cm" svg:y2="`+height+`"/>`,
			`<config:config-item-set config:name="ooo:view-settings"><config:config-item-map-indexed config:name="Views"><config:config-item-map-entry><config:config-item config:name="PrintableLayers">`+layers+
				`</config:config-item></config:config-item-map-entry></config:config-item-map-indexed></config:config-item-set>`,
			`<draw:page draw:name="p" draw:master-page-name="M"><draw:a xlink:href="`+link+`"><draw:rect`+size+`svg:x="`+at+`" svg:y="1cm">`+words+`</draw:rect></draw:a>`+
				`<draw:g><draw:path`+size+`draw:transform="`+transform+`" svg:viewBox="`+view+`" svg:d="`+path+`"/>`+
				`<draw:custom-shape`+size+`svg:x="5cm" svg:y="`+at+`">`+words+`<draw:enhanced-geometry svg:viewBox="`+view+`" draw:enhanced-path="`+enhanced+`"/></draw:custom-shape></draw:g>`+
				`<draw:measure draw:layer="l" svg:x1="`+at+`" svg:y1="8cm" svg:x2="9cm" svg:y2="8cm">`+words+`</draw:measure></draw:page>`)
		var out bytes.Buffer
		rep, err := FromODG(strings.NewReader(src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: 64 << 20, MaxConvertOutputBytes: 16 << 20})).WriteTo(t.Context(), &out)
		if err != nil {
			if !IsInvalidInput(err) || errors.Is(err, ErrInvalidConvertOptions) {
				t.Fatal(err)
			}
			return
		}
		if pages, err := openBytes(t, out.Bytes()).PageCount(t.Context()); err != nil || pages != 1 || rep.Pages != 1 {
			t.Fatalf("%d pages, reported %d: %v", pages, rep.Pages, err)
		}
	})
}
