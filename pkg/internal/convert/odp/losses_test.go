package odp

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRead_Losses checks that what a slide loses or draws simpler is reported
// where it is, and only there.
func TestRead_Losses(t *testing.T) {
	fonts := pinnedFonts(t)
	pdfOf := func(links ...typeset.Link) string {
		var b bytes.Buffer
		if err := typeset.Write(context.Background(), &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 50, Links: links}}}, &b, typeset.Options{}); err != nil {
			t.Fatal(err)
		}
		return `<draw:frame svg:width="2cm" svg:height="1cm"><draw:image><office:binary-data>` + base64.StdEncoding.EncodeToString(b.Bytes()) + `</office:binary-data></draw:image></draw:frame>`
	}
	const (
		size     = ` draw:style-name="s" svg:width="5cm" svg:height="5cm"`
		words    = `<text:p>Two words</text:p>`
		ellipse  = `<draw:ellipse` + size + `>` + words + `</draw:ellipse>`
		textbox  = `<draw:frame` + size + `><draw:text-box>` + words + `</draw:text-box></draw:frame>`
		vertical = `vertical text of writing mode tb-rl`
		columns  = `in several columns`
		contour  = `fitted to the outline`
		mirrored = `mirrored top to bottom`
		level    = `a line is set level`
		faint    = `transparent text is drawn opaque`
		mean     = `a transparency gradient is drawn as its mean`
		callout  = `the line of a caption`
		flatly   = `the 3-D extrusion`
		over     = `the text over an embedded object`
		pdfLinks = `the links of an embedded PDF page`
		thumb    = `a page thumbnail`
		foreign  = `OpenDocument does not define`
	)
	custom := func(attrs, text string) string {
		return `<draw:custom-shape` + size + `>` + text + `<draw:enhanced-geometry svg:viewBox="0 0 10 10" draw:type="non-primitive" draw:enhanced-path="M 0 0 L 10 0 10 10 Z N" ` + attrs + `/></draw:custom-shape>`
	}
	line := func(kind string, x1, y1, x2, y2 string) string {
		return `<draw:` + kind + ` draw:style-name="s" draw:type="line" svg:x1="` + x1 + `cm" svg:y1="` + y1 + `cm" svg:x2="` + x2 + `cm" svg:y2="` + y2 + `cm">` + words + `</draw:` + kind + `>`
	}
	caption := func(x, y string) string {
		return `<draw:caption` + size + ` draw:caption-point-x="` + x + `cm" draw:caption-point-y="` + y + `cm"/>`
	}
	span := func(style string) string {
		return `<draw:rect` + size + `><text:p><text:span text:style-name="` + style + `">words</text:span></text:p></draw:rect>`
	}
	object := func(text string) string {
		return `<draw:frame` + size + `><draw:object>` + text + `<math xmlns="http://www.w3.org/1998/Math/MathML"><mi>x</mi></math></draw:object></draw:frame>`
	}
	for _, tc := range []struct {
		name string
		// graphic and para are attributes of the shape's style, kids elements
		// within its graphic properties.
		graphic, para, kids string
		body                string
		want                string
	}{
		{"vertical text", "", `style:writing-mode="tb-rl"`, "", textbox, vertical},
		{"vertical shape without text", "", `style:writing-mode="tb-rl"`, "", `<draw:rect` + size + `/>`, ""},
		{"vertical text of a common style", "", "", "", strings.Replace(textbox, `"s"`, `"down"`, 1), ""},
		{"text from the left", "", `style:writing-mode="tb-lr"`, "", textbox, ""},
		{"columns", "", "", `<style:columns fo:column-count="2"/>`, textbox, columns},
		{"columns of a custom shape", "", "", `<style:columns fo:column-count="2"/>`, custom("", words), columns},
		{"one column", "", "", `<style:columns fo:column-count="1"/>`, textbox, ""},
		{"columns of an ellipse", "", "", `<style:columns fo:column-count="2"/>`, ellipse, ""},
		{"contour", `draw:fit-to-contour="true"`, "", "", ellipse, contour},
		{"contour of a frame", `draw:fit-to-contour="true"`, "", "", textbox, ""},
		{"no contour", `draw:fit-to-contour="false"`, "", "", ellipse, ""},
		{"mirrored down", "", "", "", custom(`draw:mirror-vertical="true"`, words), mirrored},
		{"mirrored down without text", "", "", "", custom(`draw:mirror-vertical="true"`, `<text:p><text:s/></text:p>`), ""},
		{"mirrored across", "", "", "", custom(`draw:mirror-horizontal="true"`, words), ""},
		{"level line", "", "", "", line("line", "1", "1", "9", "1"), ""},
		{"line to the left", "", "", "", line("line", "9", "1", "1", "1"), level},
		{"leaning line", "", "", "", line("line", "1", "1", "9", "2"), level},
		{"wide connector", "", "", "", line("connector", "1", "1", "9", "2"), ""},
		{"rising connector", "", "", "", line("connector", "1", "2", "9", "1"), ""},
		{"upright connector", `fo:wrap-option="wrap"`, "", "", line("connector", "1", "1", "1", "9"), ""},
		{"connector of a vertical shape", `style:writing-mode="tb-rl"`, "", "", line("connector", "1", "1", "1", "9"), ""},
		{"vertical text of a connector", `style:writing-mode="tb-rl"`, `style:writing-mode="tb-rl"`, "", line("connector", "1", "1", "1", "9"), vertical},
		{"transparent text", "", "", "", span("faint"), faint},
		{"transparent text of a field", "", "", "", strings.Replace(span("faint"), "words", "<text:page-number>1</text:page-number>", 1), faint},
		{"transparent text in an opaque color", "", "", "", span("opaque"), ""},
		{"transparent text in the automatic color", "", "", "", span("automatic"), ""},
		{"automatic color as written", "", "", "", span("plain"), ""},
		{"transparent blank", "", "", "", strings.Replace(span("faint"), "words", " ", 1), ""},
		{"transparent text without a color", "", "", "", span("thin"), faint},
		{"link in transparent text", "", "", "", strings.Replace(span("thin"), "words", `<text:a xlink:href="https://example.com/">words</text:a>`, 1), ""},
		{"transparent Fontwork", "", "", "", strings.Replace(strings.Replace(custom(`draw:text-path="true"`, `<text:p><text:span text:style-name="faint">words</text:span></text:p>`), "non-primitive", "fontwork-wave", 1), "L 10 0 10 10 Z N", "L 10 0 N M 0 10 L 10 10 N", 1), ""},
		{"gradient beside an opacity", `draw:fill="solid" draw:opacity="100%" draw:opacity-name="fade"`, "", "", ellipse, mean},
		{"gradient beside a lower opacity", `draw:fill="solid" draw:opacity="50%" draw:opacity-name="fade"`, "", "", ellipse, ""},
		{"opaque gradient", `draw:fill="solid" draw:opacity="100%" draw:opacity-name="full"`, "", "", ellipse, ""},
		{"gradient alone", `draw:fill="solid" draw:opacity-name="fade"`, "", "", ellipse, mean},
		{"gradient of no fill", `draw:fill="none" draw:opacity-name="fade"`, "", "", ellipse, ""},
		{"straight callout", `draw:caption-type="angled-line"`, "", "", caption("-2", "1"), ""},
		{"callout below", `draw:caption-type="angled-line"`, "", "", caption("2", "9"), callout},
		{"callout below, to the bottom", `draw:caption-type="angled-line" draw:caption-escape-direction="vertical"`, "", "", caption("2", "9"), ""},
		{"callout below, to the nearest", `draw:caption-type="angled-line" draw:caption-escape-direction="auto"`, "", "", caption("2", "9"), ""},
		{"callout along a side", `draw:caption-type="straight-line"`, "", "", caption("-2", "2.5"), callout},
		{"bent callout", "", "", "", caption("-2", "1"), callout},
		{"bent callout to a far point", "", "", "", caption("40000", "9"), callout},
		{"level callout", "", "", "", caption("-2", "2.5"), ""},
		{"extrusion", "", "", "", custom(`draw:extrusion="true"`, ""), flatly},
		{"no extrusion", "", "", "", custom(`draw:extrusion="false"`, ""), ""},
		{"object under text", "", "", "", object(`<loext:p>over</loext:p>`), over},
		{"object", "", "", "", object(`<loext:p> </loext:p>`), ""},
		{"PDF page with a link", "", "", "", pdfOf(typeset.Link{Rect: typeset.Rect{Width: 10, Height: 10}, URI: "https://example.com/"}), pdfLinks},
		{"PDF page", "", "", "", pdfOf(), ""},
		{"thumbnail", "", "", "", `<draw:page-thumbnail svg:width="5cm" svg:height="5cm"/>`, thumb},
		{"thumbnail of the notes", "", "", "", `<presentation:notes><draw:page-thumbnail svg:width="5cm" svg:height="5cm"/></presentation:notes>`, ""},
		{"shape of another vocabulary", "", "", "", `<x:a xmlns:x="urn:x"><x:b>` + ellipse + `</x:b></x:a>`, foreign},
		{"no shape of another vocabulary", "", "", "", `<x:a xmlns:x="urn:x"><text:p>a</text:p></x:a>`, ""},
		{"table on the page", "", "", "", `<table:table><table:table-row><table:table-cell>` + words + `</table:table-cell></table:table-row></table:table>`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			style := func(name, parent, attrs string) string {
				return `<style:style style:name="` + name + `" style:family="text"` + parent + `><style:text-properties ` + attrs + `/></style:style>`
			}
			_, warnings, err := Read(context.Background(), flat{
				styles: `<style:style style:name="base" style:family="graphic"/>` +
					`<style:style style:name="down" style:family="graphic"><style:paragraph-properties style:writing-mode="tb-rl"/></style:style>` +
					`<draw:opacity draw:name="fade" draw:style="linear" draw:start="100%" draw:end="0%"/>` +
					`<draw:opacity draw:name="full" draw:style="linear" draw:start="100%" draw:end="100%"/>` +
					style("faint", "", `fo:color="#ff0000" loext:opacity="25%"`) + style("thin", "", `loext:opacity="25%"`),
				auto: `<style:style style:name="s" style:family="graphic" style:parent-style-name="base"><style:graphic-properties ` + tc.graphic + `>` + tc.kids +
					`</style:graphic-properties><style:paragraph-properties ` + tc.para + `/></style:style>` +
					style("opaque", ` style:parent-style-name="faint"`, `fo:color="#0000ff"`) +
					style("automatic", ` style:parent-style-name="faint"`, `style:use-window-font-color="true"`) +
					style("plain", "", `style:use-window-font-color="true" loext:opacity="0%"`),
				body: page(tc.body),
			}.bytes(), fonts, "")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, w := range warnings {
				got = append(got, w.Message)
			}
			if tc.want == "" && len(got) > 0 {
				t.Errorf("warnings %q, want none", got)
			}
			if tc.want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.want)) {
				t.Errorf("warnings %q, want one that says %q", got, tc.want)
			}
		})
	}
}
