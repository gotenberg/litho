package xlsx

import (
	"maps"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// relsPart returns a relationships part of the given relationships.
func relsPart(rels string) string {
	return `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels + `</Relationships>`
}

// partFiles returns the parts of a workbook that holds one of each part a
// sheet relates to: a table, a drawing of a picture and a chart, a header
// drawing, a legacy drawing, comments, a pivot table over its cache and the
// workbook's shared strings, styles and theme.
func partFiles(t *testing.T) map[string]string {
	t.Helper()
	const base = `<Relationship Id="`
	rel := func(id, typ, target string) string {
		return base + id + `" Type="` + typ + `" Target="` + target + `"/>`
	}
	anchor := func(obj string) string {
		return `<xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="127000" cy="127000"/>` + obj + `<xdr:clientData/></xdr:absoluteAnchor>`
	}
	files := workbookFiles([]testSheet{{
		name: "S",
		xml: `<sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1"><v>1</v></c></row></sheetData>` +
			`<pageSetup cellComments="atEnd"/><headerFooter><oddHeader>&amp;L&amp;G</oddHeader></headerFooter>` +
			`<drawing r:id="rIdD"/><legacyDrawing r:id="rIdV"/><legacyDrawingHF r:id="rIdH"/><tableParts count="1"><tablePart r:id="rIdT"/></tableParts>`,
		rels: rel("rIdD", relDrawing, "../drawings/drawing1.xml") + rel("rIdV", relVMLDrawing, "../drawings/vml1.vml") +
			rel("rIdH", relVMLDrawing, "../drawings/vml2.vml") + rel("rIdT", ooxml.RelTable, "../tables/table1.xml") +
			rel("rIdC", "http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments", "../comments1.xml") +
			rel("rIdP", relPivotTable, "../pivotTables/pivotTable1.xml"),
	}}, minimalStyles, "", `<pivotCaches><pivotCache cacheId="7" r:id="rIdPC"/></pivotCaches>`, map[string]string{
		"xl/sharedStrings.xml": `<sst ` + nsDecl + `><si><t>Total</t></si></sst>`,
		"xl/theme/theme1.xml":  `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:clrScheme name="t"><a:accent1><a:srgbClr val="112233"/></a:accent1></a:clrScheme></a:themeElements></a:theme>`,
		"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `>` +
			anchor(`<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="P"/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rIdImg"/></xdr:blipFill><xdr:spPr/></xdr:pic>`) +
			anchor(`<xdr:graphicFrame><xdr:nvGraphicFramePr><xdr:cNvPr id="4" name="C"/></xdr:nvGraphicFramePr><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart r:id="rIdChart"/></a:graphicData></a:graphic></xdr:graphicFrame>`) + `</xdr:wsDr>`,
		"xl/drawings/_rels/drawing1.xml.rels": relsPart(rel("rIdImg", "http://schemas.openxmlformats.org/officeDocument/2006/relationships/image", "../media/image1.png") + rel("rIdChart", relChart, "../charts/chart1.xml")),
		"xl/drawings/vml1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:x="urn:schemas-microsoft-com:office:excel"><v:shape style="visibility:visible"><v:textbox><div><font>Agree</font></div></v:textbox>` +
			`<x:ClientData ObjectType="Checkbox"><x:Anchor>1, 0, 2, 0, 3, 0, 4, 0</x:Anchor></x:ClientData></v:shape></xml>`,
		"xl/drawings/vml2.vml":            `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"><v:shape id="LH" style="width:90pt;height:30pt"><v:imagedata o:relid="rIdImg"/></v:shape></xml>`,
		"xl/drawings/_rels/vml2.vml.rels": relsPart(rel("rIdImg", "http://schemas.openxmlformats.org/officeDocument/2006/relationships/image", "../media/image1.png")),
		"xl/media/image1.png":             pngBytes(t),
		"xl/charts/chart1.xml":            `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"/>`,
		"xl/tables/table1.xml":            `<table ` + nsDecl + ` displayName="T" ref="A1:B2"><tableColumns count="2"><tableColumn name="Total"/><tableColumn name="1"/></tableColumns></table>`,
		"xl/comments1.xml":                `<comments ` + nsDecl + `><authors/><commentList><comment ref="A1"><text><t>Check</t></text></comment></commentList></comments>`,
		"xl/pivotTables/pivotTable1.xml": `<pivotTableDefinition ` + nsDecl + ` name="P1" cacheId="7"><location ref="D1:E2" firstHeaderRow="1" firstDataRow="1" firstDataCol="1"/>` +
			`<pivotFields count="1"><pivotField axis="axisRow"><items count="1"><item x="0"/></items></pivotField></pivotFields></pivotTableDefinition>`,
		"xl/pivotCache/pivotCacheDefinition1.xml": `<pivotCacheDefinition ` + nsDecl + `><cacheSource type="worksheet"><worksheetSource ref="A1:B2" sheet="S"/></cacheSource>` +
			`<cacheFields count="1"><cacheField name="Total"><sharedItems><s v="x"/></sharedItems></cacheField></cacheFields></pivotCacheDefinition>`,
	})
	wb := files["xl/_rels/workbook.xml.rels"]
	files["xl/_rels/workbook.xml.rels"] = strings.Replace(wb, "</Relationships>", rel("rIdPC", relPivotCache, "pivotCache/pivotCacheDefinition1.xml")+"</Relationships>", 1)
	return files
}

// TestRead_LostPartsAreWarnedOf checks that a part a sheet or the workbook
// relates to and that is missing, or whose relationships do not parse, is
// warned of, and that the whole workbook gives none of these warnings.
func TestRead_LostPartsAreWarnedOf(t *testing.T) {
	t.Parallel()
	whole := partFiles(t)
	tests := map[string]struct {
		drop    string
		replace map[string]string
		code    warn.Code
		want    string
	}{
		"theme missing":               {drop: "xl/theme/theme1.xml", code: warn.PartMalformed, want: "the theme part is missing; the colors, fonts and effects of the Office theme stand in"},
		"theme malformed":             {replace: map[string]string{"xl/theme/theme1.xml": "<a"}, code: warn.PartMalformed, want: "the theme part does not parse; the colors, fonts and effects of the Office theme stand in"},
		"styles missing":              {drop: "xl/styles.xml", code: warn.PartMalformed, want: "the styles part is missing"},
		"shared strings missing":      {drop: "xl/sharedStrings.xml", code: warn.PartMalformed, want: "the shared strings part is missing"},
		"sheet relationships":         {replace: map[string]string{"xl/worksheets/_rels/sheet1.xml.rels": "<Rel"}, code: warn.PartMalformed, want: "the relationships of xl/worksheets/sheet1.xml do not parse"},
		"drawing relationships":       {replace: map[string]string{"xl/drawings/_rels/drawing1.xml.rels": "<Rel"}, code: warn.PartMalformed, want: "the relationships of xl/drawings/drawing1.xml do not parse"},
		"drawing missing":             {drop: "xl/drawings/drawing1.xml", code: warn.PartMalformed, want: `the drawings of sheet "S" are left out: their part is missing`},
		"drawing of another root":     {replace: map[string]string{"xl/drawings/drawing1.xml": "<a/>"}, code: warn.PartMalformed, want: `the drawings of sheet "S" are left out: their part holds none`},
		"chart missing":               {drop: "xl/charts/chart1.xml", code: warn.PartMalformed, want: "a chart whose part is missing is left out"},
		"picture missing":             {drop: "xl/drawings/_rels/drawing1.xml.rels", code: warn.PictureMissing, want: "a picture whose part is missing is left out"},
		"controls missing":            {drop: "xl/drawings/vml1.vml", code: warn.PartMalformed, want: `the form controls, embedded objects and note boxes of sheet "S" are left out: their part is missing`},
		"control of no anchor":        {replace: map[string]string{"xl/drawings/vml1.vml": strings.Replace(whole["xl/drawings/vml1.vml"], "3, 0, 4, 0", "", 1)}, code: warn.PartMalformed, want: `a form control or an embedded object of sheet "S" is left out: its anchor does not parse`},
		"header drawing missing":      {drop: "xl/drawings/vml2.vml", code: warn.PartMalformed, want: `the header drawing of sheet "S" is left out: its part is missing`},
		"table missing":               {drop: "xl/tables/table1.xml", code: warn.PartMalformed, want: `a table of sheet "S" whose part is missing is left out`},
		"table of no range":           {replace: map[string]string{"xl/tables/table1.xml": `<table ` + nsDecl + ` ref="?"/>`}, code: warn.PartMalformed, want: "table xl/tables/table1.xml names no range of cells"},
		"comments missing":            {drop: "xl/comments1.xml", code: warn.PartMalformed, want: `the comments part of sheet "S" is missing; its notes are left out`},
		"pivot table missing":         {drop: "xl/pivotTables/pivotTable1.xml", code: warn.PartMalformed, want: "pivot table xl/pivotTables/pivotTable1.xml is missing"},
		"pivot table of another root": {replace: map[string]string{"xl/pivotTables/pivotTable1.xml": "<a/>"}, code: warn.PartMalformed, want: "pivot table xl/pivotTables/pivotTable1.xml holds no pivot table definition"},
		"pivot table's cache missing": {drop: "xl/pivotCache/pivotCacheDefinition1.xml", code: warn.PartMalformed, want: "a pivot table whose cache is missing prints its output as the file saved it"},
	}
	_, warnings := readBytes(t, zipFiles(t, whole))
	for name, tc := range tests {
		if hasWarning(warnings, tc.want) {
			t.Errorf("the whole workbook warns of %s: %v", name, warnings)
		}
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := maps.Clone(whole)
			delete(files, tc.drop)
			maps.Copy(files, tc.replace)
			_, warnings := readBytes(t, zipFiles(t, files))
			for _, w := range warnings {
				if w.Code == tc.code && strings.Contains(w.Message, tc.want) {
					return
				}
			}
			t.Errorf("warnings %v, want %q", warnings, tc.want)
		})
	}
}

// TestRead_WorkbookWithoutThemeTakesOffices checks that a workbook without
// a theme draws its theme colors in Office's, without a warning, and that a
// font keeps the name it states there.
func TestRead_WorkbookWithoutThemeTakesOffices(t *testing.T) {
	t.Parallel()
	styles := strings.NewReplacer(`<name val="Test Sans"/>`, `<name val="Test Sans"/><scheme val="minor"/>`,
		`<fill><patternFill patternType="gray125"/></fill>`, `<fill><patternFill patternType="solid"><fgColor theme="4"/></patternFill></fill>`,
		`<cellXfs><xf numFmtId="0" fontId="0" fillId="0"`, `<cellXfs><xf numFmtId="0" fontId="0" fillId="1"`).Replace(minimalStyles)
	doc, warnings := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: `<sheetData><row r="1"><c r="A1" s="0"><v>1</v></c></row></sheetData>`}}, styles, "", "", nil)))
	if len(warnings) != 0 {
		t.Errorf("warnings %v, want none", warnings)
	}
	c, _ := cellAt(doc.Sheets[0], 0, 0)
	if c.Style == nil || !near(c.Style.Fill.Color, ooxml.RGB(0x4472C4)) || c.Style.Font.Families[0] != "Test Sans" {
		t.Errorf("style %+v, want the fill of accent 1 of Office's theme and the font the record names", c.Style)
	}
}

// TestRead_LinkThroughItsRelationship checks a cell's link whose place in
// the workbook its relationship names, and the warning for one whose
// relationship is missing.
func TestRead_LinkThroughItsRelationship(t *testing.T) {
	t.Parallel()
	doc, warnings := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{
		name: "S",
		xml: `<sheetData><row r="1"><c r="A1"><v>1</v></c><c r="B1"><v>2</v></c></row></sheetData>` +
			`<hyperlinks><hyperlink ref="A1" r:id="rIdL"/><hyperlink ref="B1" r:id="rIdGone"/></hyperlinks>`,
		rels: `<Relationship Id="rIdL" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="#S!B1"/>`,
	}}, minimalStyles, "", "", nil)))
	if c, _ := cellAt(doc.Sheets[0], 0, 0); c.Href != "#S!B1" {
		t.Errorf("link %q, want #S!B1", c.Href)
	}
	if !hasWarning(warnings, "the link of a cell is left out") {
		t.Errorf("warnings %v, want one for the link whose target is missing", warnings)
	}
}

// TestChartsheet_HeaderPicture checks that a chartsheet's header picture
// prints as a worksheet's does.
func TestChartsheet_HeaderPicture(t *testing.T) {
	t.Parallel()
	files := partFiles(t)
	files["xl/worksheets/sheet1.xml"] = `<chartsheet ` + nsDecl + `><headerFooter><oddHeader>&amp;L&amp;G</oddHeader></headerFooter><legacyDrawingHF r:id="rIdH"/></chartsheet>`
	files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], relWorksheet, relChartsheet, 1)
	doc, warnings := readBytes(t, zipFiles(t, files))
	spans := doc.Sheets[0].HeaderFooter.Odd.Header[0]
	if len(spans) != 1 || spans[0].Picture == nil {
		t.Errorf("header %+v, warnings %v, want the picture", spans, warnings)
	}
}
