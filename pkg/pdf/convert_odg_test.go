package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_RefusesTheOtherPageDocument checks that FromODP refuses a
// drawing and FromODG a presentation, flat or packed, with
// ErrConvertMalformed and an error that names what the document is, and that
// each reads a template of its own.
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
		{"drawing template", formatODG, packFlatODF(t, asTemplate(odg)), ""},
		{"flat drawing template", formatODG, asTemplate(odg), ""},
		{"presentation template", formatODP, packFlatODF(t, asTemplate(odp)), ""},
		{"flat presentation template", formatODP, asTemplate(odp), ""},
		{"drawing template as ODP", formatODP, packFlatODF(t, asTemplate(odg)), `"application/vnd.oasis.opendocument.graphics-template", not a presentation`},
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

// TestFromODG_BesideItsShapes converts a drawing that holds a comment, a form
// and a handout master beside its shapes: the comment is an annotation when
// asked for and warned of when not, the control a form field when asked for and
// its value printed when not, and the handout master, which only a presentation
// prints, shows nowhere.
func TestFromODG_BesideItsShapes(t *testing.T) {
	t.Parallel()
	src := strings.Replace(flatODF("graphics", pageLayout("p", "10cm", "10cm", ""),
		`<style:handout-master style:page-layout-name="p"><draw:rect svg:x="1cm" svg:y="1cm" svg:width="3cm" svg:height="2cm"><text:p>handout</text:p></draw:rect></style:handout-master>`+
			`<style:master-page style:name="M" style:page-layout-name="p"/>`,
		`<office:drawing><draw:page draw:master-page-name="M"><office:forms><form:form form:name="F"><form:text form:name="T" form:id="c1" form:current-value="filled"/></form:form></office:forms>`+
			`<draw:rect svg:x="1cm" svg:y="1cm" svg:width="3cm" svg:height="2cm"><text:p>shape</text:p></draw:rect>`+
			`<draw:control draw:control="c1" svg:x="1cm" svg:y="4cm" svg:width="4cm" svg:height="1cm"/>`+
			`<office:annotation svg:x="6cm" svg:y="1cm" svg:width="0.5cm" svg:height="0.5cm"><dc:creator>Ann</dc:creator><text:p>noted</text:p></office:annotation></draw:page></office:drawing>`),
		"<office:document ", `<office:document xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0" `, 1)
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, asked := range []bool{false, true} {
		opts := []DrawingOption{fonts}
		if asked {
			opts = append(opts, WithComments(models.CommentsAnnotations), WithFormFields(true))
		}
		var out bytes.Buffer
		rep, err := FromODG(strings.NewReader(src), opts...).WriteTo(t.Context(), &out)
		if err != nil {
			t.Fatal(err)
		}
		if warned := len(rep.Warnings) == 1 && strings.Contains(rep.Warnings[0].Message, "comments are not printed"); rep.Pages != 1 || warned == asked || asked && len(rep.Warnings) > 0 {
			t.Errorf("asked %v: %d pages, warnings %+v", asked, rep.Pages, rep.Warnings)
		}
		r := openBytes(t, out.Bytes())
		text, err := r.ExtractText(t.Context(), 1)
		if err != nil || !strings.Contains(text, "shape") || strings.Contains(text, "handout") || !asked && !strings.Contains(text, "filled") {
			t.Errorf("asked %v: the page reads %q, %v", asked, text, err)
		}
		fields, err := r.FormFields(t.Context())
		if err != nil || (len(fields) == 1) != asked || asked && (fields[0].Name != "T" || fields[0].Value != "filled") {
			t.Errorf("asked %v: fields %+v, %v", asked, fields, err)
		}
		annots, err := r.ExtractAnnotations(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if noted := slices.ContainsFunc(annots, func(a models.Annotation) bool { return a.Subtype == "Text" && a.Contents == "noted" }); noted != asked {
			t.Errorf("asked %v: annotations %+v", asked, annots)
		}
	}
}

// TestFromODG_Hostile converts drawings that ask for more than any drawing
// does under low limits: each prints, with a warning for what is scaled down
// or left out, or fails with an error that names the limit to raise, flat and
// packed alike.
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
		// says is what one of the warnings, or the error, says, "" for no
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
		{name: "pages that link to one another", src: crowdedODG(a4, "", "", "", many(100, func(i int) string {
			return fmt.Sprintf(`<draw:page draw:name="p%d" draw:master-page-name="M">`, i) + many(20, func(k int) string {
				return fmt.Sprintf(`<draw:a xlink:href="#p%d"><draw:rect svg:x="1cm" svg:y="1cm" svg:width="3cm" svg:height="2cm"/></draw:a>`, (i+k)%100)
			}) + `</draw:page>`
		})), pages: 100},
		{name: "master pages", src: strings.Replace(crowdedODG(a4, "", "", "", many(100, func(i int) string { return fmt.Sprintf(`<draw:page draw:master-page-name="m%d"/>`, i*50) })),
			`</office:master-styles>`, many(5_000, func(i int) string {
				return fmt.Sprintf(`<style:master-page style:name="m%d" style:page-layout-name="L">%s</style:master-page>`, i, rect)
			})+`</office:master-styles>`, 1), pages: 100},
		{name: "groups beside one another", src: crowdedODG(a4, "", "", "", page(strings.Repeat(`<draw:g><draw:g/>`+rect+`</draw:g>`, 20_000))), says: "Limits.MaxConvertMemoryBytes", err: ErrConvertInputTooLarge},
		{name: "a page of one point by kilometers", src: crowdedODG(`fo:page-width="1pt" fo:page-height="9000000cm"`, "", "", "", page(rect)), pages: 1, says: "scaled down to fit it"},
		{name: "dimension lines", src: crowdedODG(a4, "", "", "", page(strings.Repeat(`<draw:measure svg:x1="4cm" svg:y1="8cm" svg:x2="9cm" svg:y2="8cm"/>`, 20_000))), says: "Limits.MaxConvertMemoryBytes", err: ErrConvertInputTooLarge},
		{name: "captions", src: crowdedODG(a4, "", "", "", page(strings.Repeat(`<draw:caption svg:x="5cm" svg:y="5cm" svg:width="4cm" svg:height="2cm" draw:caption-point-x="-3cm" draw:caption-point-y="1cm"/>`, 20_000))), says: "Limits.MaxConvertMemoryBytes", err: ErrConvertInputTooLarge},
		{name: "comments nobody asked for", src: crowdedODG(a4, "", "", "", page(rect+strings.Repeat(`<office:annotation svg:x="1e300cm"><text:p>noted</text:p></office:annotation>`, 5_000))), pages: 1, says: "comments are not printed"},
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
		forms := map[string][]byte{"flat": []byte(tc.src), "packed": packFlatODF(t, []byte(tc.src))}
		// Both forms read the same drawing, which takes long under the race
		// detector: it sees the flat one of a page and of many.
		if raceEnabled && tc.name != "a far shape in a group" && tc.name != "pages that link to one another" {
			delete(forms, "flat")
		}
		for form, src := range forms {
			var out bytes.Buffer
			rep, err := FromODG(bytes.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(limits)).WriteTo(t.Context(), &out)
			if tc.err != nil {
				if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.says) {
					t.Errorf("%s, %s: %v, want %v naming %s", tc.name, form, err, tc.err, tc.says)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s, %s: %v", tc.name, form, err)
				continue
			}
			if rep.Pages != tc.pages || (tc.says == "") != (len(rep.Warnings) == 0) || tc.says != "" && !slices.ContainsFunc(rep.Warnings, func(w models.ConvertWarning) bool { return strings.Contains(w.Message, tc.says) }) {
				t.Errorf("%s, %s: %d pages, warnings %+v; want %d and %q", tc.name, form, rep.Pages, rep.Warnings, tc.pages, tc.says)
			}
			r := openBytes(t, out.Bytes())
			if _, err := r.ExtractText(t.Context(), tc.pages); err != nil {
				t.Errorf("%s, %s: the page written does not read: %v", tc.name, form, err)
			}
		}
	}
}

// TestFromODG_StopsWhenAsked converts the slowest of the hostile drawings, 500
// pages each of a blurred shadow of its own, flat and packed: a context already
// done writes nothing, and a deadline ends it soon after.
func TestFromODG_StopsWhenAsked(t *testing.T) {
	t.Parallel()
	const deadline = 200 * time.Millisecond
	var pages strings.Builder
	for i := range 500 {
		fmt.Fprintf(&pages, `<draw:page draw:master-page-name="M"><draw:rect draw:style-name="s" svg:x="1cm" svg:y="1cm" svg:width="%.3fcm" svg:height="15cm"/></draw:page>`, 10+float64(i)/500)
	}
	flat := []byte(strings.Replace(crowdedODG(`fo:page-width="21cm" fo:page-height="29.7cm"`, "", "", "", pages.String()), `<office:automatic-styles>`,
		`<office:automatic-styles><style:style style:name="s" style:family="graphic"><style:graphic-properties xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" draw:fill="solid" draw:fill-color="#336699" draw:shadow="visible" draw:shadow-offset-x="1cm" draw:shadow-offset-y="1cm" loext:shadow-blur="0.5cm"/></style:style>`, 1))
	for form, src := range map[string][]byte{"flat": flat, "packed": packFlatODF(t, flat)} {
		convert := func(ctx context.Context, w io.Writer) error {
			_, err := FromODG(bytes.NewReader(src), WithConvertFontDirs(convertFontDir(t))).WriteTo(ctx, w)
			return err
		}
		var out bytes.Buffer
		done, cancel := context.WithCancel(t.Context())
		cancel()
		if err := convert(done, &out); !errors.Is(err, context.Canceled) || out.Len() > 0 {
			t.Errorf("%s, done: %v, %d bytes written", form, err, out.Len())
		}
		late, cancel := context.WithTimeout(t.Context(), deadline)
		start := time.Now()
		err := convert(late, &out)
		cancel()
		if past := time.Since(start) - deadline; !errors.Is(err, context.DeadlineExceeded) || past > testlimit.Duration(500*time.Millisecond) {
			t.Errorf("%s: %v, %v past the deadline", form, err, past)
		}
	}
}
