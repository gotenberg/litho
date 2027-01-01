package xlsx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// The formats of the cells of [shownStyles] by their index.
const (
	asDate = iota + 1
	asCentredMoney
	wrapped
	hiddenFormula
	shrunk
	turned
	indented
	justified
	inKilos
)

// shownStyles is a stylesheet of the formats above and of a conditional format
// that fills its cells.
const shownStyles = `<numFmts count="1"><numFmt numFmtId="164" formatCode="@&quot; kg&quot;"/></numFmts><fonts><font><sz val="10"/><name val="Test Sans"/></font></fonts>` +
	`<fills><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
	`<borders><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
	`<cellStyleXfs><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
	`<xf numFmtId="14" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
	`<xf numFmtId="4" fontId="0" fillId="0" borderId="0" xfId="0"><alignment horizontal="center"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment vertical="top" wrapText="1"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><protection hidden="1"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment shrinkToFit="1"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment textRotation="90"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment horizontal="right" indent="2"/></xf>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"><alignment horizontal="justify"/></xf>` +
	`<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs>` +
	`<cellStyles><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
	`<dxfs><dxf><fill><patternFill><bgColor rgb="FF123456"/></patternFill></fill></dxf></dxfs>`

// showsFormulas is the view of a sheet that shows its formulas, and showsValues
// that of another.
const (
	showsFormulas = `<sheetViews><sheetView showFormulas="1" workbookViewId="0"/></sheetViews>`
	showsValues   = `<sheetViews><sheetView workbookViewId="0"/></sheetViews>`
)

// shownText is a text run of a page with where it starts, its size and the
// edges left and right of the clip around it.
type shownText struct {
	text              string
	page              int
	x, y, size        float64
	clipFrom, clipEnd float64
	turned            bool
}

// shownTexts converts a workbook and returns its text runs, in painting order,
// and the document.
func shownTexts(t testing.TB, data []byte) ([]shownText, *typeset.Document) {
	t.Helper()
	return shownTextsIn(t, data, office.Options{})
}

// shownTextsIn is [shownTexts] under opts.
func shownTextsIn(t testing.TB, data []byte, opts office.Options) ([]shownText, *typeset.Document) {
	t.Helper()
	out, err := Convert(t.Context(), bytes.NewReader(data), testFonts(t), opts)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	var texts []shownText
	var walk func(frags []typeset.Fragment, m typeset.Matrix, page int, from, end float64)
	walk = func(frags []typeset.Fragment, m typeset.Matrix, page int, from, end float64) {
		for _, f := range frags {
			switch f := f.(type) {
			case *typeset.Text:
				var b strings.Builder
				for i := range f.Glyphs {
					b.WriteString(f.GlyphText(i))
				}
				x, y := m.ApplyXY(f.Origin.X, f.Origin.Y)
				texts = append(texts, shownText{b.String(), page, x, y, f.Size, from, end, m.B != 0})
			case *typeset.Group:
				to := f.Transform.OrIdentity().Then(m)
				if f.Clip != nil {
					box := to.Bounds(pathBounds(f.Clip))
					from, end = box.X, box.X+box.Width
				}
				walk(f.Content, to, page, from, end)
			}
		}
	}
	for i, pg := range out.Pages {
		walk(pg.Content, typeset.Identity, i, 0, 0)
	}
	return texts, out
}

// words returns the texts alone.
func words(texts []shownText) []string {
	var out []string
	for _, s := range texts {
		out = append(out, s.text)
	}
	return out
}

// shownBook returns a workbook of one sheet "S" of content xml and the formats
// above, with the extra parts.
func shownBook(t testing.TB, xml, after string, extra map[string]string) []byte {
	t.Helper()
	return zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: xml}}, shownStyles, "", after, extra))
}

// listedTwice is the warning of a cell with two records.
const listedTwice = `a cell that sheet "S" lists twice shows its first record`

// TestConvert_ShowFormulas checks what the cells of a sheet set to show its
// formulas print.
func TestConvert_ShowFormulas(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, view, rows, after string
		want                    []string
		warning, also           string
	}{
		{name: "a formula and its result", view: showsFormulas, rows: `<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f>A1*2</f><v>4</v></c><c r="C1" t="str"><f>"a"&amp;A1</f><v>a2</v></c></row>`, want: []string{"2", "=A1*2", `="a"&A1`}},
		{name: "a formula without a result", view: showsFormulas, rows: `<row r="1"><c r="A1"><v>2</v></c></row><row r="2"><c r="C2"><f>A1+9</f></c><c r="D2"><f>UNHEARD()</f></c></row>`, want: []string{"2", "=A1+9", "=@UNHEARD()"}},
		{name: "the first view decides", view: `<sheetViews><sheetView workbookViewId="0"/><sheetView showFormulas="1" workbookViewId="1"/></sheetViews>`, rows: `<row r="1"><c r="A1"><f>1+1</f><v>2</v></c></row>`, want: []string{"2"}},
		{name: "the first view shows them", view: `<sheetViews><sheetView showFormulas="1" workbookViewId="0"/><sheetView workbookViewId="1"/></sheetViews>`, rows: `<row r="1"><c r="A1"><f>1+1</f><v>2</v></c></row>`, want: []string{"=1+1"}},
		{
			name: "constants as they were typed", view: `<sheetViews><sheetView showFormulas="1" showZeros="0" workbookViewId="0"/></sheetViews>`,
			rows: `<row r="1"><c r="A1" s="1"><v>45000</v></c><c r="B1" s="2"><v>12345678.9</v></c><c r="C1"><v>1E+21</v></c><c r="D1"><v>0</v></c></row>` +
				`<row r="2"><c r="A2" t="b"><v>1</v></c><c r="B2" t="e"><v>#N/A</v></c><c r="C2" t="inlineStr"><is><t>=1+1</t></is></c><c r="D2"><v>0.1234567890123</v></c></row>`,
			want: []string{"45000", "12345678.9", "1E+21", "0", "TRUE", "#N/A", "=1+1", "0.1234567890123"},
		},
		{
			name: "the format of a text", view: showsFormulas,
			rows: `<row r="1"><c r="A1" s="9" t="inlineStr"><is><t>5</t></is></c><c r="B1" s="9" t="str"><f>"a"</f><v>a</v></c></row>`, want: []string{"5", `="a"`},
		},
		{
			name: "the errors the page hides", view: showsFormulas, after: `<pageSetup errors="blank"/>`,
			rows: `<row r="1"><c r="A1" t="e"><v>#N/A</v></c><c r="B1" t="e"><f>1/0</f><v>#DIV/0!</v></c></row>`, want: []string{"#N/A", "=1/0"},
		},
		{
			name: "a shared formula", view: showsFormulas,
			rows: `<row r="1"><c r="B1"><f t="shared" ref="B1:C2" si="3">A1*$A$1</f><v>1</v></c><c r="C1"><f t="shared" si="3"/><v>1</v></c></row><row r="2"><c r="B2"><f t="shared" si="3"/><v>1</v></c></row>`,
			want: []string{"=A1*$A$1", "=B1*$A$1", "=A2*$A$1"},
		},
		{
			name: "rows out of order", view: showsFormulas,
			rows: `<row r="2"><c r="A2"><f>1+2</f><v>3</v></c></row><row r="1"><c r="B1"><f>1+1</f><v>2</v></c><c r="A1"><f>1+0</f><v>1</v></c></row>`, want: []string{"=1+0", "=1+1", "=1+2"},
		},
		{
			name: "an array formula", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><f t="array" ref="A1:B2">D1:E2*2</f><v>1</v></c><c r="B1"><v>2</v></c><c r="C1"><v>7</v></c></row><row r="2"><c r="A2"><v>3</v></c><c r="B2"/></row><row r="3"><c r="A3"><v>8</v></c></row>`,
			want: []string{"=D1:E2*2", "=D1:E2*2", "7", "=D1:E2*2", "=D1:E2*2", "8"},
		},
		{
			name: "an array formula some cells of which the file lacks", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><f t="array" ref="A1:B2">D1:E2*2</f><v>1</v></c></row><row r="2"><c r="A2"><v>3</v></c></row>`,
			want: []string{"=D1:E2*2", "=D1:E2*2"}, warning: "2 cells that a formula fills print empty",
		},
		{
			name: "data tables", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><f t="dataTable" ref="A1:B1" dtr="1" r1="D1"/><v>1</v></c><c r="B1"><v>2</v></c><c r="C1"><f t="dataTable" ref="C1" r1="D2"/><v>1</v></c></row>` +
				`<row r="2"><c r="A2"><f t="dataTable" ref="A2" dt2D="1" dtr="1" r1="D1" r2="D2"/><v>1</v></c><c r="B2"><f t="dataTable" ref="B2" dt2D="1" r1="D1" del2="1" r2="D2"/><v>1</v></c><c r="C2"><f t="dataTable" ref="C2" del1="1"/><v>1</v></c></row>`,
			want: []string{"=TABLE(D1,)", "=TABLE(D1,)", "=TABLE(,D2)", "=TABLE(D1,D2)", "=TABLE(D1,#REF!)", "=TABLE(,#REF!)"},
		},
		{
			name: "formulas without a text", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><f/><v>5</v></c><c r="B1"><f t="shared" si="9"/><v>6</v></c><c r="C1"><f t="dataTable" ref="C1"/><v>7</v></c><c r="D1"><f>1+1</f><v>2</v></c></row>`,
			want: []string{"5", "6", "7", "=1+1"}, warning: "3 formulas print their stored results, as the file holds no text to show for them",
		},
		{
			name: "a formula with neither a text nor a result", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><f/></c><c r="B1" t="str"><f/><v></v></c><c r="C1"><f>[7]Data!A1</f></c><c r="D1" s="1"><f>[7]Data!A1</f></c><c r="E1"><v>3</v></c></row>`,
			want: []string{"3"}, warning: "3 formulas print empty, as the file holds no result for them", also: "1 formulas print their stored results, as the file holds no text to show for them",
		},
		{
			name: "a line end in a text", view: showsFormulas,
			rows: `<row r="1"><c r="A1" t="str"><f>"a` + "\n" + `b"&amp;"c"</f><v>q</v></c><c r="B1" s="3" t="str"><f>"a` + "\n" + `b"</f><v>q</v></c></row>`, want: []string{`="ab"&"c"`, `="ab"`},
		},
		{
			name: "a cell listed twice, its first record hidden", view: showsFormulas, after: `<sheetProtection sheet="1"/>`,
			rows: `<row r="1"><c r="A1" s="4"><f>1+77</f><v>78</v></c><c r="A1"><f>1+88</f><v>89</v></c></row>`, want: nil, warning: listedTwice,
		},
		{
			name: "a cell listed twice, a value and a formula", view: showsFormulas,
			rows: `<row r="2"><c r="B2"><v>5</v></c><c r="A2"><f>1+1</f><v>2</v></c><c r="B2"><f>1+88</f><v>89</v></c><c r="A2"><v>6</v></c></row>`, want: []string{"=1+1", "5"}, warning: listedTwice,
		},
		{
			name: "two cells listed twice", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><v>5</v></c><c r="A1"><f>1+1</f><v>2</v></c><c r="B1"><v>6</v></c><c r="B1"><f>1+2</f><v>3</v></c></row>`, want: []string{"5", "6"}, warning: listedTwice,
		},
		{
			name: "a row listed twice", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><v>5</v></c></row><row r="2"><c r="A2"><v>7</v></c></row><row r="1"><c r="A1"><f t="array" ref="A1:B2">D1:E2</f><v>89</v></c><c r="B1"><f>1+1</f><v>2</v></c></row>`, want: []string{"5", "=1+1", "7"}, warning: listedTwice,
		},
		{
			name: "a cell of an array listed twice", view: showsFormulas,
			rows: `<row r="1"><c r="A1"><f t="array" ref="A1:A3">D1:D3</f><v>1</v></c></row><row r="2"><c r="A2"><v>2</v></c><c r="A2"><v>3</v></c></row>`, want: []string{"=D1:D3", "=D1:D3"},
			warning: listedTwice, also: "1 cells that a formula fills print empty",
		},
		{
			name: "wrapped constants that are no text", view: showsFormulas + `<cols><col min="1" max="1" width="2" customWidth="1"/></cols>`,
			rows: `<row r="1"><c r="A1" s="3"><v>123456789.123</v></c></row><row r="2"><c r="A2" s="8"><v>123456789.123</v></c></row>` +
				`<row r="3"><c r="A3" s="3" t="b"><v>0</v></c></row><row r="4"><c r="A4" s="3" t="e"><v>#DIV/0!</v></c></row>`, want: []string{"123456789.123", "123456789.123", "FALSE", "#DIV/0!"},
		},
		{
			name: "cells a protected sheet hides", view: showsFormulas, after: `<sheetProtection sheet="1" objects="1"/><mergeCells><mergeCell ref="A4:B4"/></mergeCells>`,
			rows: `<row r="1"><c r="A1"><f>1+1</f><v>2</v></c><c r="B1" s="4"><f>1/8</f><v>0.125</v></c><c r="C1" s="4"><v>9</v></c><c r="D1" s="4" t="inlineStr"><is><t>text</t></is></c><c r="E1" s="4" t="b"><v>1</v></c></row>` +
				`<row r="2"><c r="A2" s="4"><f t="shared" ref="A2:B2" si="0">A1</f><v>2</v></c><c r="B2"><f t="shared" si="0"/><v>0</v></c></row>` +
				`<row r="3"><c r="A3" s="4"><f t="array" ref="A3:B3">A1:B1</f><v>2</v></c><c r="B3"><v>0</v></c></row>` +
				`<row r="4"><c r="A4" s="4" t="inlineStr"><is><t>merged</t></is></c><c r="B4" s="4"/></row>`,
			want: []string{"=1+1", "=B1", "=A1:B1"},
		},
		{
			name: "hidden cells whose formula would not show", view: showsFormulas, after: `<sheetProtection sheet="1"/>`,
			rows: `<row r="1"><c r="A1"><v>1</v></c><c r="B1" s="4"><f>UNHEARD()</f></c><c r="C1" s="4"><f/><v>3</v></c><c r="D1" s="4"><f>[7]Data!A1</f><v>3</v></c><c r="E1" s="4"><f>[7]Data!A1</f></c></row>`, want: []string{"1"},
		},
		{
			name: "cells of a hidden format", view: showsFormulas, after: `<sheetProtection objects="1"/>`,
			rows: `<row r="1"><c r="A1" s="4"><f>1+1</f><v>2</v></c><c r="B1" s="4"><v>9</v></c></row>`, want: []string{"=1+1", "9"},
		},
		{
			name: "cells of a hidden format on a protected sheet of values", view: showsValues, after: `<sheetProtection sheet="1"/>`,
			rows: `<row r="1"><c r="A1" s="4"><f>1+1</f><v>2</v></c><c r="B1" s="4"><v>9</v></c></row>`, want: []string{"2", "9"},
		},
		{
			name: "merged cells", view: showsFormulas, after: `<mergeCells><mergeCell ref="A1:B2"/></mergeCells>`,
			rows: `<row r="1"><c r="A1" s="2"><f>1+1</f><v>2</v></c><c r="B1"/></row><row r="2"><c r="A2"/><c r="B2"/></row>`, want: []string{"=1+1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			texts, out := shownTexts(t, shownBook(t, tc.view+`<sheetData>`+tc.rows+`</sheetData>`+tc.after, "", nil))
			if got := words(texts); !slices.Equal(got, tc.want) {
				t.Errorf("prints %q, want %q", got, tc.want)
			}
			said := 0
			for _, w := range []string{tc.warning, tc.also} {
				if w != "" {
					said++
				}
				if !hasWarning(out.Warnings, w) && w != "" {
					t.Errorf("warnings %v, want %q", out.Warnings, w)
				}
			}
			if len(out.Warnings) != said {
				t.Errorf("warnings %v, want %d", out.Warnings, said)
			}
			for _, w := range out.Warnings {
				if empty := strings.Contains(w.Message, "print empty") || w.Code == warn.PartMalformed; empty != (w.Effect == warn.Omitted) {
					t.Errorf("the effect of %q is %v", w.Message, w.Effect)
				}
			}
		})
	}
}

// TestConvert_ShowFormulasOfADynamicArray checks that the formula of a dynamic
// array shows in its first cell, and that the cells it fills show nothing.
func TestConvert_ShowFormulasOfADynamicArray(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{name: "S", xml: showsFormulas + `<sheetData><row r="1"><c r="A1" cm="1"><f t="array" ref="A1:A3">_xlfn.SEQUENCE(3)</f><v>1</v></c></row>` +
		`<row r="2"><c r="A2"><v>2</v></c><c r="B2"><v>7</v></c></row><row r="3"><c r="A3"><v>3</v></c></row><row r="4"><c r="A4"><v>4</v></c></row></sheetData>`}}, shownStyles, "", "", map[string]string{
		"xl/metadata.xml": `<metadata ` + nsDecl + ` xmlns:xda="http://schemas.microsoft.com/office/spreadsheetml/2017/dynamicarray"><metadataTypes count="1"><metadataType name="XLDAPR" cellMeta="1"/></metadataTypes>` +
			`<futureMetadata name="XLDAPR" count="1"><bk><extLst><ext uri="{bdbb8cdc-fa1e-496e-a857-3c3f30c029c3}"><xda:dynamicArrayProperties fDynamic="1"/></ext></extLst></bk></futureMetadata>` +
			`<cellMetadata count="1"><bk><rc t="1" v="0"/></bk></cellMetadata></metadata>`,
	})
	files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdM" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sheetMetadata" Target="metadata.xml"/></Relationships>`, 1)
	texts, _ := shownTexts(t, zipFiles(t, files))
	if got, want := words(texts), []string{"=SEQUENCE(3)", "7", "4"}; !slices.Equal(got, want) {
		t.Errorf("prints %q, want %q", got, want)
	}
}

// linkedFiles are the parts of two links to other workbooks, the second without
// the name of one.
var linkedFiles = map[string]string{
	"xl/externalLinks/externalLink1.xml": `<externalLink ` + nsDecl + `><externalBook r:id="rId1"><sheetNames><sheetName val="Data"/></sheetNames></externalBook></externalLink>`,
	"xl/externalLinks/externalLink2.xml": `<externalLink ` + nsDecl + `><externalBook r:id="rId1"><sheetNames><sheetName val="Data"/></sheetNames></externalBook></externalLink>`,
	"xl/externalLinks/_rels/externalLink1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/externalLinkPath" Target="file:///C:\Users\x/other%20book.xlsx" TargetMode="External"/></Relationships>`,
	"xl/externalLinks/_rels/externalLink2.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/externalLinkPath" Target="C:\folder\" TargetMode="External"/></Relationships>`,
}

// TestConvert_ShowFormulasOfAnotherWorkbook checks that a formula names the
// workbook it reads, without its folder, and prints its result when the file
// gives no name.
func TestConvert_ShowFormulasOfAnotherWorkbook(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{name: "S", xml: showsFormulas + `<sheetData><row r="1"><c r="A1"><f>[1]Data!$A$1</f><v>7</v></c></row><row r="2"><c r="A2"><f t="shared" ref="A2:A3" si="0">[2]Data!A1+1</f><v>8</v></c></row>` +
		`<row r="3"><c r="A3"><f t="shared" si="0"/><v>9</v></c></row><row r="4"><c r="A4"><f>[3]Data!A1</f><v>10</v></c></row></sheetData>`}}, shownStyles, "",
		`<externalReferences><externalReference r:id="rIdL1"/><externalReference r:id="rIdL2"/></externalReferences>`, linkedFiles)
	files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdL1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/externalLink" Target="externalLinks/externalLink1.xml"/>`+
			`<Relationship Id="rIdL2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/externalLink" Target="externalLinks/externalLink2.xml"/></Relationships>`, 1)
	texts, out := shownTexts(t, zipFiles(t, files))
	if got, want := words(texts), []string{"='[other book.xlsx]Data'!$A$1", "8", "9", "10"}; !slices.Equal(got, want) {
		t.Errorf("prints %q, want %q", got, want)
	}
	if !hasWarning(out.Warnings, "3 formulas print their stored results, as they read a workbook the file does not name") {
		t.Errorf("warnings %v", out.Warnings)
	}
}

// TestConvert_ShowFormulasOfAHeavyLink checks that the name of a linked
// workbook is read without the cells the link keeps of it, and that no link is
// read for formulas that name none.
func TestConvert_ShowFormulasOfAHeavyLink(t *testing.T) {
	t.Parallel()
	// The part is cut where its cells begin: who reads it that far fails.
	heavy := `<externalLink ` + nsDecl + ` xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">%s<externalBook r:id="rId1"><sheetNames><sheetName val="Data"/></sheetNames><sheetDataSet><sheetData sheetId="0"><row r="1">`
	for _, tc := range []struct{ name, before, formula, want, book string }{
		{"a formula of it", "", "[1]Data!A1", "='[other book.xlsx]Data'!A1", "other book.xlsx"},
		{"markup compatibility", `<mc:AlternateContent><mc:Choice Requires="r">`, "[1]Data!A1", "='[other book.xlsx]Data'!A1", "other book.xlsx"},
		{"a link to no workbook", `<ddeLink ddeService="a" ddeTopic="b"/>`, "[1]Data!A1", "7", ""},
		{"a column of a table", "", `SUM(T[1a],T[a],"[1")`, `=SUM(T[1a],T[a],"[1")`, "none"},
	} {
		files := workbookFiles([]testSheet{{name: "S", xml: showsFormulas + `<sheetData><row r="1"><c r="A1"><f>` + strings.ReplaceAll(tc.formula, `"`, "&quot;") + `</f><v>7</v></c></row></sheetData>`}}, shownStyles, "",
			`<externalReferences><externalReference r:id="rIdL1"/></externalReferences>`, map[string]string{
				"xl/externalLinks/externalLink1.xml":            fmt.Sprintf(heavy, tc.before),
				"xl/externalLinks/_rels/externalLink1.xml.rels": linkedFiles["xl/externalLinks/_rels/externalLink1.xml.rels"],
			})
		files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], `</Relationships>`,
			`<Relationship Id="rIdL1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/externalLink" Target="externalLinks/externalLink1.xml"/></Relationships>`, 1)
		data := zipFiles(t, files)
		if texts, _ := shownTexts(t, data); !slices.Equal(words(texts), []string{tc.want}) {
			t.Errorf("%s: prints %q, want %q", tc.name, words(texts), tc.want)
		}
		want := []string{tc.book}
		if tc.book == "none" {
			want = nil
		}
		if doc, _ := readBytes(t, data); !slices.Equal(doc.Books, want) {
			t.Errorf("%s: names the workbooks %q, want %q", tc.name, doc.Books, want)
		}
	}
}

// TestRead_ShownFormulasCharged checks that the texts of the formulas a sheet
// shows count against the memory a conversion may hold, each once.
func TestRead_ShownFormulasCharged(t *testing.T) {
	t.Parallel()
	const formulas = 200
	rows := `<sheetData>` + strings.Repeat(`<row><c><f>`+strings.Repeat("A1+", 2700)+`1</f><v>1</v></c></row>`, formulas) + `</sheetData>`
	held := func(view string) int64 {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		if _, _, err := load(ctx, bytes.NewReader(oneSheet(t, view+rows)), testFonts(t), office.Options{}); err != nil {
			t.Fatal(err)
		}
		return mem.Held()
	}
	if more, least := held(showsFormulas)-held(showsValues), int64(formulas*2700*3); more < least || more > 2*least {
		t.Errorf("the texts of %d bytes hold %d of the budget", least, more)
	}
}

// TestConvert_ShowFormulasOfLongNames checks that the names of workbooks that
// make the formulas longer than the file writes them count against the memory a
// conversion may hold.
func TestConvert_ShowFormulasOfLongNames(t *testing.T) {
	t.Parallel()
	doc, _ := readBytes(t, oneSheet(t, showsFormulas+`<sheetData><row r="1"><c r="A1"><f>1+1</f><v>1</v></c></row></sheetData>`))
	doc.Books = []string{strings.Repeat("b", 255)}
	sh := doc.Sheets[0]
	f := sh.Formulas[0]
	f.Text = strings.Repeat("[1]!a+", 1300) + "1"
	sh.Formulas = slices.Repeat([]sheet.ShownFormula{f}, 400) // 2 MB as the file writes them, 130 as they show
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	if _, err := sheet.Convert(ctx, doc, testFonts(t), office.Options{}); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("%v, want the refusal of the budget", err)
	}
}

// TestConvert_ShowFormulasOfDates1904 checks that a date shows the number the
// file stores, in a workbook whose dates count from 1904 too.
func TestConvert_ShowFormulasOfDates1904(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{name: "S", xml: showsFormulas + `<sheetData><row r="1"><c r="A1" s="1"><v>43538</v></c><c r="B1" s="1"><f/><v>5</v></c><c r="C1"><v>6</v></c></row></sheetData>`}},
		shownStyles, `<workbookPr date1904="1"/>`, "", nil)
	texts, _ := shownTexts(t, zipFiles(t, files))
	if got, want := words(texts), []string{"43538", "5", "6"}; !slices.Equal(got, want) {
		t.Errorf("prints %q, want %q", got, want)
	}
}

// TestConvert_ShowFormulasLayout compares a sheet that shows its formulas with
// the same sheet that does not: its columns are twice as wide, its rows as
// high, and each text starts at the left of its own cell, but for a constant one
// aligned right or centred, and ends there.
func TestConvert_ShowFormulasLayout(t *testing.T) {
	t.Parallel()
	const sheetXML = `<cols><col min="2" max="2" width="5" customWidth="1"/></cols><sheetData>` +
		`<row r="1"><c r="A1" t="inlineStr"><is><t>a</t></is></c><c r="B1" t="inlineStr"><is><t>b</t></is></c><c r="C1" t="inlineStr"><is><t>c</t></is></c></row>` +
		`<row r="2"><c r="A2" s="2"><v>3</v></c><c r="B2" s="7"><v>4</v></c><c r="C2" s="2"><f>1+1</f><v>2</v></c></row>` +
		`<row r="3"><c r="A3" t="inlineStr"><is><t>a long text that runs over the cells beside it</t></is></c></row>` +
		`<row r="4"><c r="A4" s="5"><f>SUM(A1:A3)+SUM(A1:A3)+SUM(A1:A3)</f><v>3</v></c></row>` +
		`<row r="5"><c r="B5" s="3"><f>SUM(A1:A3)+SUM(A1:A3)</f><v>3</v></c><c r="C5" s="3" t="inlineStr"><is><t>one two three four five six</t></is></c></row>` +
		`<row r="6"><c r="A6" s="6" t="inlineStr"><is><t>up</t></is></c><c r="B6" s="6"><f>1+2</f><v>3</v></c></row>` +
		`<row r="7"><c r="A7" s="8" t="inlineStr"><is><t>justified justified justified</t></is></c></row>` +
		`<row r="8"><c r="A8" s="2" t="inlineStr"><is><t>mid</t></is></c><c r="B8" s="2" t="b"><v>1</v></c><c r="C8" s="7" t="e"><v>#N/A</v></c></row>` +
		`<row r="9"><c r="A9" s="7" t="inlineStr"><is><t>end</t></is></c></row>` +
		`</sheetData>`
	plain, _ := shownTexts(t, shownBook(t, showsValues+sheetXML, "", nil))
	shown, _ := shownTexts(t, shownBook(t, showsFormulas+sheetXML, "", nil))
	at := func(texts []shownText, s string) shownText {
		t.Helper()
		i := slices.IndexFunc(texts, func(x shownText) bool { return strings.HasPrefix(x.text, s) })
		if i < 0 {
			t.Fatalf("no text %q in %q", s, words(texts))
		}
		return texts[i]
	}
	near := func(what string, got, want float64) {
		t.Helper()
		if d := got - want; d > 0.01 || d < -0.01 {
			t.Errorf("%s: %.2f, want %.2f", what, got, want)
		}
	}
	a, b, c := at(shown, "a"), at(shown, "b"), at(shown, "c")
	near("the width of a column of the default", b.x-a.x, 2*(at(plain, "b").x-at(plain, "a").x))
	near("the width of a column of its own", c.x-b.x, 2*(at(plain, "c").x-at(plain, "b").x))
	near("a centred number", at(shown, "3").x, a.x)
	near("a number indented from the right", at(shown, "4").x, b.x)
	near("a centred formula", at(shown, "=1+1").x, c.x)
	near("a centred logical value", at(shown, "TRUE").x, b.x)
	near("an error indented from the right", at(shown, "#N/A").x, c.x)
	width := at(plain, "b").x - at(plain, "a").x
	near("a centred text", at(shown, "mid").x, at(plain, "mid").x+width/2)
	near("a text indented from the right", at(shown, "end").x, at(plain, "end").x+width)
	near("the height of a row", at(shown, "one").y, at(plain, "one").y)
	for _, s := range []string{"a long text", "=SUM(A1:A3)+SUM(A1:A3)+SUM(A1:A3)", "=SUM(A1:A3)+SUM(A1:A3)"} {
		got := at(shown, s)
		column, next := a, b
		if got.text == s && s == "=SUM(A1:A3)+SUM(A1:A3)" {
			column, next = b, c
		}
		near(s+" starts", got.x, column.x)
		if got.clipEnd == 0 || got.clipEnd > next.x {
			t.Errorf("%s runs to %.2f, past its cell, whose end is before %.2f", s, got.clipEnd, next.x)
		}
		near("the size of "+s, got.size, a.size)
	}
	if got := at(shown, "=SUM(A1:A3)+SUM(A1:A3)"); got.y >= at(shown, "one").y {
		t.Errorf("the formula of a wrapped cell starts at %.2f, above the foot of its row", got.y)
	}
	if n := slices.IndexFunc(shown, func(s shownText) bool { return s.text == "one two three four five six" }); n >= 0 {
		t.Error("a wrapped constant prints on one line")
	}
	if n := slices.IndexFunc(shown, func(s shownText) bool { return s.text == "justified justified justified" }); n >= 0 {
		t.Error("a justified constant prints on one line")
	}
	if !at(shown, "up").turned || at(shown, "=1+2").turned {
		t.Error("want a turned constant turned, and a turned formula level")
	}
}

// TestConvert_ShowFormulasTagged checks that the text a cell shows is that of
// its element, and that the link its formula makes stays on it.
func TestConvert_ShowFormulasTagged(t *testing.T) {
	t.Parallel()
	_, out := shownTexts(t, shownBook(t, showsFormulas+`<sheetData><row r="1"><c r="A1"><v>1</v></c><c r="B1" t="str"><f>HYPERLINK("https://example.com/","x")</f><v>x</v></c></row></sheetData>`, "", nil))
	if l := out.Pages[0].Links; len(l) != 1 || l[0].URI != "https://example.com/" {
		t.Errorf("links %+v, want that of the formula", l)
	}
	shows := map[*typeset.StructElem]string{}
	walkFragments(out.Pages[0].Content, func(f typeset.Fragment) {
		if x, ok := f.(*typeset.Text); ok {
			for i := range x.Glyphs {
				shows[x.Parent] += x.GlyphText(i)
			}
		}
	})
	var read func(e *typeset.StructElem) string
	read = func(e *typeset.StructElem) string {
		s := shows[e]
		for _, kid := range e.Kids {
			s += read(kid)
		}
		return s
	}
	var cells []string
	var walk func(e *typeset.StructElem)
	walk = func(e *typeset.StructElem) {
		if e.Role == "TD" {
			cells = append(cells, read(e))
		}
		for _, kid := range e.Kids {
			walk(kid)
		}
	}
	walk(out.Structure)
	if want := []string{"1", `=HYPERLINK("https://example.com/","x")`}; !slices.Equal(cells, want) {
		t.Errorf("the cells of the structure tree read %q, want %q", cells, want)
	}
}

// TestConvert_ShowFormulasRecalculated checks that a formula that shows is not
// reported as left without a new result, however many are asked for.
func TestConvert_ShowFormulasRecalculated(t *testing.T) {
	t.Parallel()
	rows := `<sheetData><row r="1"><c r="A1"><f>UNHEARD()</f><v>1</v></c><c r="B1"><f t="array" ref="B1:B2">D1:D2*2</f><v>2</v></c><c r="C1"><f/><v>3</v></c></row><row r="2"><c r="B2"><v>4</v></c></row></sheetData>`
	for mode, left := range map[models.Recalculation]int{models.RecalculateAsNeeded: 0, models.RecalculateAlways: 1, models.RecalculateNever: 0} {
		texts, out := shownTextsIn(t, shownBook(t, showsFormulas+rows, "", nil), office.Options{Recalculation: mode})
		if got, want := words(texts), []string{"=@UNHEARD()", "=D1:D2*2", "3", "=D1:D2*2"}; !slices.Equal(got, want) {
			t.Errorf("%v: prints %q, want %q", mode, got, want)
		}
		if len(out.Warnings) != 1 || !hasWarning(out.Warnings, "1 formulas print their stored results, as the file holds no text") {
			t.Errorf("%v: warnings %v", mode, out.Warnings)
		}
		_, plain := shownTextsIn(t, shownBook(t, showsValues+rows, "", nil), office.Options{Recalculation: mode})
		if len(plain.Warnings) != left {
			t.Errorf("%v: warnings %v without the setting, want %d", mode, plain.Warnings, left)
		}
	}
}

// TestConvert_ShowFormulasLocale checks that a number shows with the decimal
// separator of the conversion, and a formula as the file writes it.
func TestConvert_ShowFormulasLocale(t *testing.T) {
	t.Parallel()
	texts, _ := shownTextsIn(t, shownBook(t, showsFormulas+`<sheetData><row r="1"><c r="A1"><v>1234.5</v></c><c r="B1"><f>SUM(1.5,2)</f><v>3.5</v></c></row></sheetData>`, "", nil), office.Options{Locale: "de-DE"})
	if got, want := words(texts), []string{"1234,5", "=SUM(1.5,2)"}; !slices.Equal(got, want) {
		t.Errorf("prints %q, want %q", got, want)
	}
}

// TestConvert_ShowFormulasPages checks that the pages break on the columns as
// wide as they print, and that a sheet fits to a page on them.
func TestConvert_ShowFormulasPages(t *testing.T) {
	t.Parallel()
	const row = `<sheetData><row r="1"><c r="A1"><v>1</v></c><c r="H1"><v>8</v></c><c r="P1"><v>16</v></c></row></sheetData>`
	pages := func(xml string) int {
		_, out := shownTexts(t, shownBook(t, xml, "", nil))
		return len(out.Pages)
	}
	if plain, shown := pages(showsValues+row), pages(showsFormulas+row); plain != 2 || shown != 4 {
		t.Errorf("%d pages without the formulas and %d with them, want 2 and 4", plain, shown)
	}
	// A text longer than the page runs over the next one without the setting,
	// and is cut in its cell with it, where no other page repeats it.
	long := `<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>` + strings.Repeat("long ", 30) + `</t></is></c>%s</row></sheetData>`
	if plain, shown := pages(showsValues+fmt.Sprintf(long, "")), pages(showsFormulas+fmt.Sprintf(long, "")); plain != 2 || shown != 1 {
		t.Errorf("a text longer than a page prints on %d pages without the formulas and %d with them, want 2 and 1", plain, shown)
	}
	texts, _ := shownTexts(t, shownBook(t, showsFormulas+fmt.Sprintf(long, `<c r="H1"><v>8</v></c>`), "", nil))
	if len(texts) != 2 || texts[1].text != "8" || texts[1].page != 1 {
		t.Errorf("prints %+v, want the long text on the first page and 8 on the second", texts)
	}
	fit := `<sheetPr><pageSetUpPr fitToPage="1"/></sheetPr>` + showsFormulas + row
	if n := pages(fit); n != 1 {
		t.Errorf("%d pages fitted to one", n)
	}
}

// TestConvert_ShowFormulasConditions checks that the conditional formats read
// the values of the cells, and that a text stands right of the icon of its
// cell.
func TestConvert_ShowFormulasConditions(t *testing.T) {
	t.Parallel()
	xml := showsFormulas + `<sheetData><row r="1"><c r="A1"><f>2+4</f><v>6</v></c><c r="B1"><f>1+1</f><v>2</v></c></row><row r="2"><c r="A2"><v>7</v></c></row></sheetData>` +
		`<conditionalFormatting sqref="A1:B1"><cfRule type="cellIs" dxfId="0" priority="1" operator="greaterThan"><formula>5</formula></cfRule></conditionalFormatting>` +
		`<conditionalFormatting sqref="A1"><cfRule type="iconSet" priority="2"><iconSet iconSet="3TrafficLights1"><cfvo type="percent" val="0"/><cfvo type="percent" val="33"/><cfvo type="percent" val="67"/></iconSet></cfRule></conditionalFormatting>`
	texts, out := shownTexts(t, shownBook(t, xml, "", nil))
	if got, want := words(texts), []string{"=2+4", "=1+1", "7"}; !slices.Equal(got, want) {
		t.Fatalf("prints %q, want %q", got, want)
	}
	if room := texts[0].x - texts[2].x; room < 10 || room > 14 {
		t.Errorf("the text beside an icon starts %.2f points right of the others", room)
	}
	small, _ := shownTexts(t, shownBook(t, xml+`<pageSetup scale="50"/>`, "", nil))
	const margin = 50.4
	if from, want := small[0].x-margin, (texts[0].x-margin)/2; from < want-0.05 || from > want+0.05 {
		t.Errorf("the text beside an icon starts %.2f points from the edge of its cell at half the size, want %.2f", from, want)
	}
	filled := 0
	walkFragments(out.Pages[0].Content, func(f typeset.Fragment) {
		if p, ok := f.(*typeset.Path); ok && p.Fill != nil && p.Fill.Color == typeset.RGB(0x123456) {
			filled++
		}
	})
	if filled != 1 {
		t.Errorf("%d cells filled, want the one whose value is above 5", filled)
	}
}

// TestConvert_ShowFormulasOfOtherSheets checks that a sheet that does not print
// says nothing of its formulas.
func TestConvert_ShowFormulasOfOtherSheets(t *testing.T) {
	t.Parallel()
	hidden := showsFormulas + `<sheetData><row r="1"><c r="A1"><f/><v>5</v></c><c r="B1"><f>1+1</f><v>2</v></c></row></sheetData>`
	data := zipFiles(t, workbookFiles([]testSheet{
		{name: "S", xml: showsValues + `<sheetData><row r="1"><c r="A1"><f>1+1</f><v>2</v></c></row></sheetData>`}, {name: "H", state: "hidden", xml: hidden},
	}, shownStyles, "", "", nil))
	if doc, _ := readBytes(t, data); len(doc.Sheets[1].Formulas)+len(doc.Sheets[1].Shown) != 0 {
		t.Errorf("a sheet that does not print holds the formulas %v", doc.Sheets[1].Formulas)
	}
	texts, out := shownTexts(t, data)
	if got := words(texts); !slices.Equal(got, []string{"2"}) || len(out.Warnings) != 0 {
		t.Errorf("prints %q with the warnings %v", got, out.Warnings)
	}
}

// TestConvert_ShowFormulasHostile converts a sheet of a formula as long as
// Excel holds that thirty thousand cells share: it ends at the memory a
// conversion may hold, which the same sheet without the setting fits in, and at
// once when its context does.
func TestConvert_ShowFormulasHostile(t *testing.T) {
	t.Parallel()
	const columns, rows = 100, 300
	var b strings.Builder
	fmt.Fprintf(&b, `<sheetData><row r="1"><c r="A1"><f t="shared" ref="A1:CV%d" si="0">%s</f><v>1</v></c></row>`, rows, strings.Repeat("A1+", 2700)+"A1")
	for r := 2; r <= rows; r++ {
		fmt.Fprintf(&b, `<row r="%d">`, r)
		b.WriteString(strings.Repeat(`<c><f t="shared" si="0"/><v>1</v></c>`, columns))
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)
	data := shownBook(t, showsFormulas+b.String(), "", nil)
	for view, want := range map[string]error{showsValues: nil, showsFormulas: limits.ErrMemoryBudget} {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		if _, err := Convert(ctx, bytes.NewReader(shownBook(t, view+b.String(), "", nil)), testFonts(t), office.Options{}); !errors.Is(err, want) {
			t.Errorf("%v with %d bytes held under %s, want %v", err, mem.Held(), view, want)
		}
		done()
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Convert(stopped, bytes.NewReader(data), testFonts(t), office.Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("%v under a cancelled context", err)
	}
}
