package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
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

// crowdedODG returns a flat drawing of the pages body, its page layout of the
// properties given, and its layers, master page shapes and settings, each ""
// for none.
func crowdedODG(layout, layers, master, settings, body string) string {
	doc := flatODF("graphics", `<style:page-layout style:name="L"><style:page-layout-properties `+layout+`/></style:page-layout>`,
		`<draw:layer-set>`+layers+`</draw:layer-set><style:master-page style:name="M" style:page-layout-name="L">`+master+`</style:master-page>`,
		`<office:drawing>`+body+`</office:drawing>`)
	return strings.Replace(doc, `<office:automatic-styles>`, `<office:settings xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0" xmlns:ooo="http://openoffice.org/2004/office">`+
		settings+`</office:settings><office:automatic-styles>`, 1)
}

// TestFromODG_Hostile converts drawings that ask for more than any drawing
// does under low limits: each prints, with a warning for what is scaled down
// or left out, or fails with an error that names the limit to raise.
func TestFromODG_Hostile(t *testing.T) {
	t.Parallel()
	const a4 = `fo:page-width="21cm" fo:page-height="29.7cm"`
	const rect = `<draw:rect svg:x="1cm" svg:y="1cm" svg:width="3cm" svg:height="2cm"><text:p>near</text:p></draw:rect>`
	const far = `<draw:rect svg:x="90000000cm" svg:y="1cm" svg:width="3cm" svg:height="2cm"/>`
	page := func(shapes string) string { return `<draw:page draw:master-page-name="M">` + shapes + `</draw:page>` }
	many := func(n int, each func(i int) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(each(i))
		}
		return b.String()
	}
	views := func(item string) string {
		return `<config:config-item-set config:name="ooo:view-settings"><config:config-item-map-indexed config:name="Views"><config:config-item-map-entry>` + item +
			`</config:config-item-map-entry></config:config-item-map-indexed></config:config-item-set>`
	}
	limits := models.Limits{MaxConvertMemoryBytes: 24 << 20, MaxConvertPages: 100, MaxConvertDepth: 200, MaxConvertOutputBytes: 8 << 20}
	for _, tc := range []struct {
		name, src string
		// pages is how many print, 0 for a drawing refused with err.
		pages int
		// says is what the first warning, or the error, says, "" for no
		// warning.
		says string
		err  error
	}{
		{name: "a page of 400 digits", src: crowdedODG(`fo:page-width="1`+strings.Repeat("0", 400)+`cm" fo:page-height="20cm"`, "", "", "", page(rect)), pages: 1, says: "scaled down to fit it"},
		{name: "margins that cross", src: crowdedODG(a4+` fo:margin-left="90000000cm" fo:margin-top="5000cm"`, "", "", "", page(rect)), pages: 1},
		{name: "a far shape in a group", src: crowdedODG(a4, "", "", "", page(`<draw:g>`+rect+far+`</draw:g>`)), pages: 1, says: "an unnamed shape has no size or lies too far from its page"},
		{name: "a crowded master page", src: crowdedODG(a4, "", strings.Repeat(rect, 500), "", strings.Repeat(page(""), 100)), says: "Limits.MaxConvertMemoryBytes", err: ErrConvertInputTooLarge},
		{name: "layers", src: crowdedODG(a4, many(20_000, func(i int) string { return fmt.Sprintf(`<draw:layer draw:name="l%d"/>`, i) }), "", "", page(rect)), pages: 1},
		{name: "a set of a million layers", src: crowdedODG(a4, "", "", views(`<config:config-item config:name="PrintableLayers">`+strings.Repeat("/w", 1<<20)+`</config:config-item>`), page(rect)), pages: 1},
		{name: "views", src: crowdedODG(a4, "", "", views(strings.Repeat(`<config:config-item config:name="PrintableLayers">/w==</config:config-item>`, 5_000)), page(rect)), pages: 1},
		{name: "connectors in a ring", src: crowdedODG(a4, "", "", "", page(many(2_000, func(i int) string {
			return fmt.Sprintf(`<draw:connector draw:id="c%d" svg:x1="1cm" svg:y1="1cm" svg:x2="9cm" svg:y2="9cm" draw:start-shape="c%d" draw:start-glue-point="9" draw:end-shape="c%[1]d"/>`, i, (i+1)%2_000)
		}))), pages: 1},
		{name: "view boxes past any number", src: crowdedODG(a4, "", "", "", page(many(4, func(i int) string {
			return `<draw:path svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="5cm" svg:viewBox="` +
				[]string{"0 0 1e300 1e300", "0 0 1e-300 1e-300", "-1e308 -1e308 1e308 1e308", "NaN 0 1 1"}[i] + `" svg:d="M0 0L1e308 0 1000 -1e308Z"/>`
		}))), pages: 1},
		{name: "deep groups", src: crowdedODG(a4, "", "", "", page(strings.Repeat(`<draw:g>`, 300)+rect+strings.Repeat(`</draw:g>`, 300))), says: "Limits.MaxConvertDepth", err: ErrConvertInputTooLarge},
		{name: "pages", src: crowdedODG(a4, "", "", "", strings.Repeat(page(rect), 101)), says: "Limits.MaxConvertPages", err: ErrConvertTooManyPages},
		{name: "shapes of one page", src: crowdedODG(a4, "", "", "", page(strings.Repeat(rect, 20_000))), says: "Limits.MaxConvertMemoryBytes", err: ErrConvertInputTooLarge},
	} {
		var out bytes.Buffer
		rep, err := FromODG(strings.NewReader(tc.src), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(limits)).WriteTo(t.Context(), &out)
		if tc.err != nil {
			if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("%s: %v, want %v naming %s", tc.name, err, tc.err, tc.says)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if rep.Pages != tc.pages || (tc.says == "") != (len(rep.Warnings) == 0) || tc.says != "" && !strings.Contains(rep.Warnings[0].Message, tc.says) {
			t.Errorf("%s: %d pages, warnings %+v; want %d and %q", tc.name, rep.Pages, rep.Warnings, tc.pages, tc.says)
		}
		r := openBytes(t, out.Bytes())
		if _, err := r.ExtractText(t.Context(), tc.pages); err != nil {
			t.Errorf("%s: the page written does not read: %v", tc.name, err)
		}
	}
}
