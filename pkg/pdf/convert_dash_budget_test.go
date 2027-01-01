package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// dashLines is the count of lines of a document of
// [TestConvert_LinesShareTheirDashes]: an array each would hold 480 MB.
const dashLines = 1500

// TestConvert_LinesShareTheirDashes checks that the lines of every reader take
// their dash arrays from one [shape.Dashes]. A small document draws many lines
// of one dash of 40,000 numbers. The lines hold one array, so that the page
// that draws them passes the memory budget and not their dashes, and the heap
// stays within the bound of [TestConvert_RefusedPeakWithinTwiceTheBudget]. A
// text outline of so many dashes draws solid, which fits the budget.
func TestConvert_LinesShareTheirDashes(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	dir := convertFontDir(t)
	const budget = 64 << 20
	rect := `<draw:rect draw:style-name="s" text:anchor-type="paragraph" svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="5cm"/>`
	measure := `<draw:measure draw:style-name="s" text:anchor-type="paragraph" svg:x1="2cm" svg:y1="5cm" svg:x2="8cm" svg:y2="5cm"/>`
	const style = `<a:lnRef idx="1"><a:srgbClr val="FF0000"/></a:lnRef><a:fillRef idx="0"><a:srgbClr val="FF0000"/></a:fillRef><a:effectRef idx="0"><a:srgbClr val="FF0000"/></a:effectRef><a:fontRef idx="minor"/>`
	const box = `<a:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`
	word := `<w:r><w:drawing><wp:inline><wp:extent cx="914400" cy="914400"/><wp:docPr id="1" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
		`<wps:wsp><wps:cNvSpPr/><wps:spPr>` + box + `</wps:spPr><wps:style>` + style + `</wps:style><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`
	excel := `<xdr:oneCellAnchor><xdr:from><xdr:col>1</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>1</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from><xdr:ext cx="914400" cy="914400"/>` +
		`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="s"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr>` + box + `</xdr:spPr><xdr:style>` + style + `</xdr:style></xdr:sp><xdr:clientData/></xdr:oneCellAnchor>`
	slide := func(props, text string) string {
		return `<p:sp><p:nvSpPr><p:cNvPr id="2" name="s"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr>` + box + `</p:spPr>` + props + `<p:txBody><a:bodyPr/>` + text + `</p:txBody></p:sp>`
	}
	shapeType := `<w:r><w:pict><v:shapetype id="t" coordsize="100,100" path="m0,0l100,0,100,100xe"><v:stroke dashstyle="` + strings.Repeat("1 1 ", 20_000) + `"/></v:shapetype></w:pict></w:r>`
	outlined := `<a:lstStyle><a:lvl1pPr><a:defRPr><a:ln w="12700"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>` + manyDashes + `</a:ln></a:defRPr></a:lvl1pPr></a:lstStyle>`
	for _, tt := range []struct {
		name   string
		format testFormat
		src    string
		// fits marks a document whose lines are drawn within the budget.
		fits bool
	}{
		{"odp shapes", formatODP, dashedODF(formatODP, rect), false},
		{"odp dimension lines", formatODP, dashedODF(formatODP, measure), false},
		{"odg shapes", formatODG, asDrawing(dashedODF(formatODP, rect)), false},
		{"odg dimension lines", formatODG, asDrawing(dashedODF(formatODP, measure)), false},
		{"ods shapes", formatODS, dashedODF(formatODS, rect), false},
		{"ods dimension lines", formatODS, dashedODF(formatODS, measure), false},
		{"odt dimension lines", formatODT, dashedODF(formatODT, measure), false},
		{"docx theme line", formatDOCX, dashedOOXML(t, formatDOCX, strings.Repeat(word, dashLines)), false},
		{"docx shape type", formatDOCX, dashedOOXML(t, formatDOCX, shapeType+strings.Repeat(`<w:r><w:pict><v:shape type="#t" style="width:72pt;height:72pt"/></w:pict></w:r>`, dashLines)), false},
		{"xlsx theme line", formatXLSX, dashedOOXML(t, formatXLSX, strings.Repeat(excel, dashLines)), false},
		{"pptx theme line", formatPPTX, dashedOOXML(t, formatPPTX, strings.Repeat(slide(`<p:style>`+style+`</p:style>`, `<a:p/>`), dashLines)), false},
		{"pptx text outlines", formatPPTX, dashedOOXML(t, formatPPTX, slide("", outlined+`<a:p>`+strings.Repeat(`<a:r><a:rPr/><a:t>a</a:t></a:r><a:r><a:rPr b="1"/><a:t>a</a:t></a:r>`, dashLines/2)+`</a:p>`)), true},
	} {
		var err error
		grown := heapGrowth(func() {
			_, err = fromFormat(tt.format, strings.NewReader(tt.src), WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: budget})).WriteTo(context.Background(), io.Discard)
		})
		t.Logf("%s: the heap grew %d MiB", tt.name, grown>>20)
		switch {
		case tt.fits && err != nil, strings.Contains(fmt.Sprint(err), "line dashes"):
			t.Errorf("%s: %v: the lines have an array each", tt.name, err)
		case !tt.fits && (!errors.Is(err, ErrConvertInputTooLarge) || !strings.Contains(err.Error(), "MaxConvertMemoryBytes")):
			t.Errorf("%s: %v, want ErrConvertInputTooLarge and the limit's name", tt.name, err)
		}
		if bound := uint64(2*budget + 3*len(tt.src) + 16<<20); grown > bound {
			t.Errorf("%s: the heap grew %d MiB under a budget of %d MiB, past %d MiB", tt.name, grown>>20, budget>>20, bound>>20)
		}
	}
}

// dashedODF returns a flat document of format f that repeats the drawing
// object [dashLines] times on one page, its style s a line of a dash of 10,000
// dots of each length.
func dashedODF(f testFormat, object string) string {
	const (
		dash   = `<draw:stroke-dash draw:name="d" draw:style="rect" draw:dots1="10000" draw:dots1-length="0.1cm" draw:dots2="10000" draw:dots2-length="0.2cm" draw:distance="0.1cm"/>`
		master = `<style:master-page style:name="Standard" style:page-layout-name="P"/>`
	)
	auto := pageLayout("P", "20cm", "20cm", "") +
		`<style:style style:name="s" style:family="graphic"><style:graphic-properties draw:fill="none" draw:stroke="dash" draw:stroke-dash="d" svg:stroke-width="0.05cm"/></style:style>`
	objects := strings.Repeat(object, dashLines)
	kind, body := "presentation", `<draw:page draw:master-page-name="Standard">`+objects+`</draw:page>`
	switch f {
	case formatODT:
		kind, body = "text", `<text:p>`+objects+`</text:p>`
	case formatODS:
		kind, body = "spreadsheet", `<table:table><table:shapes>`+objects+`</table:shapes></table:table>`
	}
	return flatODFWithFonts(kind, "", dash, auto, master, fmt.Sprintf(`<office:%s>%s</office:%[1]s>`, kind, body))
}

// manyDashes is a custom dash of 40,000 lengths.
var manyDashes = `<a:custDash>` + strings.Repeat(`<a:ds d="100000" sp="100000"/>`, 20_000) + `</a:custDash>`

// dashedOOXML returns a document of format f whose page holds content: the
// runs of a paragraph, the anchors of a drawing or the shapes of a slide. The
// first line of its theme has the dash [manyDashes].
func dashedOOXML(t *testing.T, f testFormat, content string) string {
	t.Helper()
	const (
		a     = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
		theme = `<Relationship Id="rIdT" Type="` + relR + `theme" Target="theme/theme1.xml"/>`
	)
	drawn := `<a:theme ` + a + `><a:themeElements><a:fmtScheme><a:lnStyleLst><a:ln w="12700"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill>` + manyDashes + `</a:ln></a:lnStyleLst></a:fmtScheme></a:themeElements></a:theme>`
	switch f {
	case formatDOCX:
		return string(withPictureParts(t, testDOCX(t), map[string]string{
			"word/theme/theme1.xml":        drawn,
			"word/_rels/document.xml.rels": `<Relationships ` + relsNS + `>` + theme + `</Relationships>`,
			"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
				`xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:v="urn:schemas-microsoft-com:vml" ` + a + `><w:body><w:p>` + content + `</w:p></w:body></w:document>`,
		}))
	case formatXLSX:
		return string(withPictureParts(t, pictureXLSX(t, nil), map[string]string{
			"xl/theme/theme1.xml":        drawn,
			"xl/_rels/workbook.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relR + `worksheet" Target="worksheets/sheet1.xml"/>` + theme + `</Relationships>`,
			"xl/drawings/drawing1.xml":   `<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" ` + a + `>` + content + `</xdr:wsDr>`,
		}))
	default:
		return string(withPictureParts(t, testPPTX(t), map[string]string{
			"ppt/theme/theme1.xml": drawn,
			"ppt/slides/slide1.xml": `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" ` + a + `><p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>` +
				content + `</p:spTree></p:cSld></p:sld>`,
		}))
	}
}
