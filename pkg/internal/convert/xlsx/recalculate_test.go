package xlsx

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/models"
)

// recalculated reads a workbook into the model under a recalculation mode.
func recalculated(t *testing.T, data []byte, mode models.Recalculation) *sheet.Document {
	t.Helper()
	doc, _, err := load(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{Recalculation: mode})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestRead_RecalculatedFormulas checks the formulas a workbook computed again
// keeps: those of cells that share one, each with how far its references move,
// and none for an array of several cells and a data table, which are counted.
func TestRead_RecalculatedFormulas(t *testing.T) {
	t.Parallel()
	ws := `<sheetData>` +
		`<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f t="shared" ref="B1:C2" si="0">A1*2</f><v>9</v></c><c r="C1"><f t="shared" si="0"/><v>9</v></c></row>` +
		`<row r="2"><c r="A2"><v>3</v></c><c r="B2"><f t="shared" si="0"/></c><c r="C2"><f t="shared" si="7"/><v>9</v></c></row>` +
		`<row r="3"><c r="A3"><f t="array" ref="A3">SUM(A1:A2*2)</f><v>9</v></c><c r="C3"><f t="array" ref="C3:C4">A1:A2*2</f><v>9</v></c><c r="B3"><f t="dataTable" ref="B3" r1="A1"/><v>9</v></c></row>` +
		`</sheetData>`
	doc := recalculated(t, oneSheet(t, ws), models.RecalculateAlways)
	if !doc.Recalculated || doc.KeptFormulas != 2 {
		t.Errorf("recalculated %v, %d formulas kept, want the array and the data table", doc.Recalculated, doc.KeptFormulas)
	}
	for _, tc := range []struct {
		row, col int
		formula  string
		move     [2]int
	}{
		{0, 1, "A1*2", [2]int{}},
		{0, 2, "A1*2", [2]int{0, 1}},
		{1, 1, "A1*2", [2]int{1, 0}},
		{1, 2, sharedPending, [2]int{}},
		{2, 0, "SUM(A1:A2*2)", [2]int{}},
		{2, 2, "", [2]int{}},
		{2, 1, "", [2]int{}},
	} {
		c, ok := cellAt(doc.Sheets[0], tc.row, tc.col)
		if !ok || c.Formula != tc.formula || doc.FormulaOffsets[[3]int{0, tc.row, tc.col}] != tc.move {
			t.Errorf("cell %d, %d: %q moved %v, want %q moved %v", tc.row, tc.col, c.Formula, doc.FormulaOffsets[[3]int{0, tc.row, tc.col}], tc.formula, tc.move)
		}
	}
}

// TestRead_FormulasWithoutText checks that the formulas that have no text to
// compute are counted where a result of them is wanted: every one when the
// workbook is computed again, by the option or because the program that wrote it
// stored none, and those without a result otherwise. A cell of a shared formula
// is not one: its text is in another cell.
func TestRead_FormulasWithoutText(t *testing.T) {
	t.Parallel()
	const excel = `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>Microsoft Excel</Application></Properties>`
	ws := `<sheetData>` +
		`<row r="1"><c r="A1"><f/></c><c r="B1"><f/><v>0</v></c><c r="C1" t="str"><f> </f><v></v></c></row>` +
		`<row r="2"><c r="A2"><f t="dataTable" ref="A2" r1="A1"/><v>0</v></c><c r="B2"><f t="dataTable" ref="B2" r1="A1"/></c></row>` +
		`<row r="3"><c r="A3"><f t="shared" ref="A3:B3" si="0">1+1</f></c><c r="B3"><f t="shared" si="0"/></c></row>` +
		`</sheetData>`
	for name, tc := range map[string]struct {
		app           string
		mode          models.Recalculation
		kept, missing int
	}{
		"always":              {excel, models.RecalculateAlways, 5, 2},
		"as needed":           {excel, models.RecalculateAsNeeded, 2, 2},
		"a book of no result": {"", models.RecalculateAsNeeded, 5, 2},
		"never":               {excel, models.RecalculateNever, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			extra := map[string]string{}
			if tc.app != "" {
				extra["docProps/app.xml"] = tc.app
			}
			doc := recalculated(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: ws}}, minimalStyles, "", "", extra)), tc.mode)
			if doc.KeptFormulas != tc.kept || doc.KeptMissing != tc.missing {
				t.Errorf("%d formulas kept, %d without a result, want %d and %d", doc.KeptFormulas, doc.KeptMissing, tc.kept, tc.missing)
			}
		})
	}
}

// TestRead_SharedFormulasWithoutResults checks that the cells of a shared
// formula the file stores no result for are computed, whichever cells do have
// one.
func TestRead_SharedFormulasWithoutResults(t *testing.T) {
	t.Parallel()
	ws := `<sheetData>` +
		`<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f t="shared" ref="B1:B4" si="0">A1*2</f><v>9</v></c></row>` +
		`<row r="2"><c r="A2"><v>3</v></c><c r="B2"><f t="shared" si="0"/></c></row>` +
		`<row r="3"><c r="A3"><v>4</v></c><c r="B3"><f t="shared" si="0"/><v>7</v></c></row>` +
		`</sheetData>`
	doc := recalculated(t, oneSheet(t, ws), models.RecalculateAsNeeded)
	for row, want := range []string{"", "A1*2", ""} {
		c, ok := cellAt(doc.Sheets[0], row, 1)
		if !ok || c.Formula != want || c.NoResult != (want != "") {
			t.Errorf("row %d: %q, no result %v, want %q", row+1, c.Formula, c.NoResult, want)
		}
	}
	if doc.Recalculated || doc.FormulaOffsets[[3]int{0, 1, 1}] != [2]int{1, 0} {
		t.Errorf("recalculated %v, moved %v", doc.Recalculated, doc.FormulaOffsets)
	}
}

// TestRead_FullCalcOnLoad checks that a workbook that asks to be computed as
// it opens is, unless the caller asks for its cached results.
func TestRead_FullCalcOnLoad(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{name: "S", xml: `<sheetData><row r="1"><c r="A1"><f>1+1</f><v>7</v></c></row></sheetData>`}}, minimalStyles, "", `<calcPr calcId="1" fullCalcOnLoad="1"/>`, nil)
	data := zipFiles(t, files)
	for mode, want := range map[models.Recalculation]bool{models.RecalculateAsNeeded: true, models.RecalculateAlways: true, models.RecalculateNever: false} {
		doc := recalculated(t, data, mode)
		if doc.Recalculated != want || (doc.Sheets[0].Rows[0].Cells[0].Formula != "") != want {
			t.Errorf("mode %d: recalculated %v, want %v", mode, doc.Recalculated, want)
		}
	}
}

// TestRead_ResultsInRulesAndCharts checks that the rules of the conditional
// formats and the charts take the results of formulas the file stores no
// result for: a chain of a hundred cells, whose first holds 100, the range of
// a colour scale, a data bar, icons and a share of its values, and operands
// that name a cell of each sheet.
func TestRead_ResultsInRulesAndCharts(t *testing.T) {
	t.Parallel()
	const n = 100
	var rows strings.Builder
	for r := 1; r <= n; r++ {
		f := "1"
		if r < n {
			f = "A" + strconv.Itoa(r+1) + "+1"
		}
		fmt.Fprintf(&rows, `<row r="%d"><c r="A%d"><f>%s</f></c></row>`, r, r, f)
	}
	format := func(typ, rest string) string {
		return `<conditionalFormatting sqref="A1:A100"><cfRule type="` + typ + `" priority="1" ` + rest + `</cfRule></conditionalFormatting>`
	}
	ends := `<cfvo type="min"/><cfvo type="max"/>`
	first := testSheet{
		name: "S",
		xml: `<sheetData>` + rows.String() + `</sheetData>` +
			format("colorScale", `><colorScale>`+ends+`<color rgb="FFFF0000"/><color rgb="FF00FF00"/></colorScale>`) +
			format("dataBar", `><dataBar><cfvo type="num" val="$A$100"/><cfvo type="max"/><color rgb="FF638EC6"/></dataBar>`) +
			format("iconSet", `><iconSet iconSet="3Arrows"><cfvo type="percent" val="0"/><cfvo type="percent" val="50"/><cfvo type="percentile" val="100"/></iconSet>`) +
			format("top10", `percent="1" rank="10">`) +
			format("cellIs", `operator="between"><formula>$A$90</formula><formula>T!$A$1</formula>`) +
			`<drawing r:id="rIdD"/>`,
		rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
	}
	second := testSheet{name: "T", xml: `<sheetData><row r="1"><c r="A1"><f>S!A1*2</f></c></row></sheetData>`}
	data := zipFiles(t, workbookFiles([]testSheet{first, second}, minimalStyles, "", "", map[string]string{
		"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="2540000" cy="2540000"/>` +
			`<xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="2" name="Chart"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr><xdr:xfrm/>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart r:id="rIdC"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`,
		"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rIdC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart" Target="../charts/chart1.xml"/></Relationships>`,
		"xl/charts/chart1.xml": `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart><c:plotArea><c:barChart><c:barDir val="col"/><c:grouping val="clustered"/>` +
			`<c:ser><c:idx val="0"/><c:order val="0"/><c:val><c:numRef><c:f>S!$A$1:$A$3</c:f></c:numRef></c:val></c:ser><c:axId val="1"/><c:axId val="2"/></c:barChart>` +
			`<c:catAx><c:axId val="1"/><c:crossAx val="2"/></c:catAx><c:valAx><c:axId val="2"/><c:crossAx val="1"/></c:valAx></c:plotArea></c:chart></c:chartSpace>`,
	}))
	for _, mode := range []models.Recalculation{models.RecalculateAsNeeded, models.RecalculateAlways} {
		doc := recalculated(t, data, mode)
		if _, err := sheet.Convert(t.Context(), doc, testFonts(t), office.Options{}); err != nil {
			t.Fatal(err)
		}
		sh := doc.Sheets[0]
		want := [][]float64{{1, n}, {1, n}, {1, 50.5, n}, {n / 10}, {11, 2 * n}}
		if len(sh.Conditional) != len(want) {
			t.Fatalf("mode %d: %d formats", mode, len(sh.Conditional))
		}
		for i, c := range sh.Conditional {
			var got []float64
			for _, v := range c.Rules[0].Values {
				got = append(got, v.Number)
			}
			if !slices.Equal(got, want[i]) || c.Rules[0].Formula != "" {
				t.Errorf("mode %d, format %d: %v, formula %q, want %v", mode, i, got, c.Rules[0].Formula, want[i])
			}
		}
		if got := sh.Drawings[0].Chart.Cells("S!$A$1:$A$3"); !slices.Equal(got, []chart.Value{chart.Num(100), chart.Num(99), chart.Num(98)}) {
			t.Errorf("mode %d: the chart draws %+v", mode, got)
		}
	}
}

// TestRead_Subtotals marks what a subtotal leaves out: the hidden rows of a
// range that is filtered, of the sheet or of a table, and the cells of another
// subtotal, which may share its formula. It marks the array formulas too.
func TestRead_Subtotals(t *testing.T) {
	t.Parallel()
	row := func(n int, attrs, cells string) string {
		return fmt.Sprintf(`<row r="%d"%s><c r="A%d"><v>1</v></c>%s</row>`, n, attrs, n, cells)
	}
	hidden := ` hidden="1"`
	ws := testSheet{
		name: "S",
		xml: `<sheetData>` + row(1, hidden, `<c r="B1"><f t="shared" ref="B1:B2" si="0">SUBTOTAL(9,A1)</f><v>1</v></c>`) +
			row(2, hidden, `<c r="B2"><f t="shared" si="0"/><v>1</v></c>`) +
			row(3, "", `<c r="B3"><f t="array" ref="B3">SUM(A1:A2*2)</f><v>4</v></c>`) +
			row(4, hidden, "") + row(6, hidden, "") + row(8, hidden, "") +
			`</sheetData><autoFilter ref="A1:B3"><filterColumn colId="0"><filters><filter val="1"/></filters></filterColumn></autoFilter>` +
			`<tableParts count="1"><tablePart r:id="rIdT"/></tableParts>`,
		rels: `<Relationship Id="rIdT" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/table" Target="../tables/table1.xml"/>`,
	}
	table := `<table xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" id="1" name="T" displayName="T" ref="A5:B7"><autoFilter ref="A5:B7">%s</autoFilter><tableColumns count="2"><tableColumn id="1" name="a"/><tableColumn id="2" name="b"/></tableColumns></table>`
	for _, filtered := range []bool{true, false} {
		column := map[bool]string{true: `<filterColumn colId="0"><filters><filter val="1"/></filters></filterColumn>`}[filtered]
		doc, _, err := load(t.Context(), bytes.NewReader(zipFiles(t, workbookFiles([]testSheet{ws}, minimalStyles, "", "", map[string]string{"xl/tables/table1.xml": fmt.Sprintf(table, column)}))), testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		want := map[int]bool{2: true, 6: filtered}
		for _, r := range doc.Sheets[0].Rows {
			if r.Filtered != want[r.Index+1] {
				t.Errorf("table filtered %v: row %d filtered %v", filtered, r.Index+1, r.Filtered)
			}
		}
		for i, want := range []struct{ subtotal, array bool }{{true, false}, {true, false}, {false, true}} {
			if c, ok := cellAt(doc.Sheets[0], i, 1); !ok || c.Subtotal != want.subtotal || c.Array != want.array {
				t.Errorf("B%d = %+v, want %+v", i+1, c, want)
			}
		}
	}
}

// TestRead_ArrayFormulas marks the array formulas whose results fill several
// cells, and those with cell metadata, dynamic arrays, that fill the cells they
// need.
func TestRead_ArrayFormulas(t *testing.T) {
	t.Parallel()
	doc := recalculated(t, oneSheet(t, `<sheetData><row r="1">`+
		`<c r="A1"><f t="array" ref="A1">SUM(B1:B2*2)</f></c><c r="B1"><f t="array" ref="B1:B2">C1:C2*2</f></c>`+
		`<c r="C1" cm="1"><f t="array" ref="C1">D1:D2</f></c><c r="D1"><f>1+1</f></c></row></sheetData>`), models.RecalculateAsNeeded)
	for col, want := range [][3]bool{{true}, {true, true}, {true, false, true}, {}} {
		c, ok := cellAt(doc.Sheets[0], 0, col)
		if got := [3]bool{c.Array, c.Spread, c.Spills}; !ok || got != want {
			t.Errorf("column %d: array, several cells and the cells it needs %v, want %v", col, got, want)
		}
	}
}
