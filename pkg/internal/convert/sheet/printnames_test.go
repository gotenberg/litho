package sheet

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// namedDoc returns the document of [formulaDoc] under Excel's rules, with
// two texts and the names the tests of the print names read.
func namedDoc() *Document {
	doc := formulaDoc()
	doc.ExcelRules = true
	s := doc.Sheets[0]
	s.Rows = append(s.Rows[:3], Row{Index: 7, Cells: []Cell{textCell(3, "pear", nil), textCell(4, "S!$A$2:$B$3", nil), {Column: 5, EmptyText: true}}}, Row{Index: 8, Cells: []Cell{{Column: 0, Formula: "BESSELJ(1,2)", NoResult: true}}})
	doc.Names = []DefinedName{
		{Name: "Whole", Sheet: -1, Formula: "S!$A$1:$F$20"},
		{Name: "Last", Sheet: -1, Formula: "MATCH(4,S!$A:$A,0)+Extra"},
		{Name: "Extra", Sheet: -1, Formula: "5"},
		{Name: "Extra", Sheet: 0, Formula: "1"},
		{Name: "Union", Sheet: -1, Formula: "S!$A$1:$B$2,(S!$D$4,Whole)"},
		{Name: "Loop", Sheet: -1, Formula: "Back"},
		{Name: "Back", Sheet: -1, Formula: "Loop"},
		{Name: "Here", Sheet: -1, Formula: "S!C3"},
		{Name: "Left", Sheet: -1, Formula: "S!XFD1"},
	}
	return doc
}

// TestApplyPrintNames checks the print areas formulas compute, and that one
// that is not computed leaves the sheet whole with a warning naming the
// name, the sheet and the reason.
func TestApplyPrintNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ formula, want, why string }{
		{"OFFSET(Whole,0,0,Last)", "A1:F4", ""},
		{"=OFFSET(Whole,0,0,Last)", "A1:F4", ""},
		{"OFFSET(S!$A$1,1,2,,3)", "C2:E2", ""},
		{"OFFSET(S!$D$9,-1,0,-3,-2)", "C6:D8", ""},
		{"OFFSET(S!$A$1,0,0,COUNTA(S!$A:$A),COUNTA(S!$1:$1))", "", "reads a formula that is not computed"},
		{"OFFSET(S!$A$1,0,0,COUNTA(S!$A$1:$A$5),COUNTA(S!$1:$1))", "A1:C3", ""},
		{"OFFSET(S!$A$1,0,0,COUNTA(S!$8:$8))", "A1:A3", ""},
		{"OFFSET(S!$A$1,-1,0)", "", ""},
		{"S!$A$1:INDEX(S!$A:$F,MATCH(9.9E+307,S!$A$1:$A$5),3)", "A1:C3", ""},
		{"S!$A$1:INDEX(S!$C$1:$F$1,2)", "A1:D1", ""},
		{"INDEX(S!$A$1:$F$9,0,2)", "B1:B9", ""},
		{"INDEX(S!$A$1:$F$9,10,2)", "", ""},
		{"S!$A$1:S!$B$2", "A1:B2", ""},
		{`INDIRECT("S!A1:B"&COUNT(S!$A:$A))`, "", "reads a formula that is not computed"},
		{`INDIRECT("S!A1:B"&COUNT(S!$A$1:$A$5))`, "A1:B3", ""},
		{"INDIRECT(S!$E$8)", "A2:B3", ""},
		{`INDIRECT("Whole")`, "A1:F20", ""},
		{`INDIRECT("R1C1",FALSE)`, "", "INDIRECT"},
		{"IF(S!$A$1>1,Whole,S!$A$1)", "A1:F20", ""},
		{"CHOOSE(2,Whole,S!$B$2:$B$3)", "B2:B3", ""},
		{"Union", "A1:B2 D4 A1:F20", ""},
		{"S!$B$2,Whole", "B2 A1:F20", ""},
		{"S!Whole", "A1:F20", ""},
		{"Here", "C3", ""},
		{"S!$B$2:$B$3,#REF!", "B2:B3", ""},
		{"OFFSET(S!$A$1,0,0,ROWS(Whole),COLUMNS(S!$B:$C))", "A1:B20", ""},
		{`OFFSET(S!$D$1,MATCH("PEAR",S!$D$1:$D$9,0)-1,0)`, "D8", ""},
		{"OFFSET(S!$A$1,0,0,MATCH(2.5,S!$A$1:$A$3,1))", "A1", ""},
		{"OFFSET(S!$A$1,0,0,MATCH(2.5,S!$A$1:$A$3,-1))", "", ""},
		{"T!$A$1:OFFSET(T!$A$1,2,2)", "", ""},
		{"Loop", "", "refers to itself"},
		{"Nobody", "", `the name "Nobody"`},
		{"OFFSET(Whole,0,0,BESSELJ(1,2))", "", "it calls BESSELJ"},
		{"OFFSET(Whole,0,0,S!$A$9)", "", "reads a formula that is not computed"},
		{"1+1", "", "gives a value"},
		{"S!$A$1:$A$2000000", "", "past the edge of the sheet"},
		{"S!$A$1:T!$B$2", "", "litho does not read it"},
	} {
		doc := namedDoc()
		doc.PrintNames = []DefinedName{{Name: PrintAreaName, Sheet: 0, Formula: tc.formula}}
		b := newBuilder(context.Background(), doc, nil, office.Options{})
		computed, err := b.applyFormulas(doc)
		if err != nil {
			t.Fatal(err)
		}
		b.warnings = nil
		out, err := b.applyPrintNames(computed)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range out.Sheets[0].Page.PrintAreas {
			s := ColumnName(a.FirstColumn) + fmt.Sprint(a.FirstRow+1)
			if e := ColumnName(a.LastColumn) + fmt.Sprint(a.LastRow+1); e != s {
				s += ":" + e
			}
			got = append(got, s)
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s prints %q, want %q", tc.formula, g, tc.want)
		}
		switch {
		case tc.why == "" && len(b.warnings) > 0:
			t.Errorf("%s warns %+v", tc.formula, b.warnings)
		case tc.why != "" && (len(b.warnings) != 1 || !strings.Contains(b.warnings[0].Message, tc.why) || !strings.Contains(b.warnings[0].Message, `print area of sheet "S"`)):
			t.Errorf("%s warns %+v, want one that says %q", tc.formula, b.warnings, tc.why)
		}
		if len(doc.Sheets[0].Page.PrintAreas) > 0 {
			t.Errorf("%s: the document given is changed", tc.formula)
		}
	}
}

// TestApplyPrintNames_Titles checks the titles a formula computes, that
// those the conversion sets stay, that a name of the book finds its sheet,
// and that a sheet that does not print is not computed.
func TestApplyPrintNames_Titles(t *testing.T) {
	t.Parallel()
	doc := namedDoc()
	doc.Sheets[1].Hidden = true
	doc.PrintNames = []DefinedName{
		{Name: PrintTitlesName, Sheet: 0, Formula: "OFFSET(S!$1:$1,0,0,MATCH(4,S!$A$1:$A$3,0)),INDEX(S!$A:$C,0,2)"},
		{Name: PrintAreaName, Sheet: -1, Formula: "OFFSET(S!$A$1,1,1)"},
		{Name: PrintAreaName, Sheet: 1, Formula: "BESSELJ(1,2)"},
	}
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	out, err := b.applyPrintNames(doc)
	if err != nil {
		t.Fatal(err)
	}
	pg := out.Sheets[0].Page
	if pg.RepeatRows == nil || pg.RepeatRows.LastRow != 2 || pg.RepeatColumns == nil || pg.RepeatColumns.FirstColumn != 1 || pg.RepeatColumns.LastColumn != 1 {
		t.Errorf("repeats rows %v, columns %v, want 1:3 and B:B", pg.RepeatRows, pg.RepeatColumns)
	}
	if want := (Range{FirstRow: 1, FirstColumn: 1, LastRow: 1, LastColumn: 1}); len(pg.PrintAreas) != 1 || pg.PrintAreas[0] != want {
		t.Errorf("print areas %v, want B2", pg.PrintAreas)
	}
	if len(b.warnings) > 0 {
		t.Errorf("warnings %+v, want none for a sheet that does not print", b.warnings)
	}
	set := withPrintSetup(doc, office.Options{RepeatRows: 1})
	if out, err = b.applyPrintNames(set); err != nil || out.Sheets[0].Page.RepeatRows.LastRow != 0 {
		t.Errorf("the rows the conversion repeats become %v (%v)", out.Sheets[0].Page.RepeatRows, err)
	}
}

// TestApplyPrintNames_Bounded checks that names that each read another
// twice, and depend on the cell that reads them or are unions, stop at [maxNamedChars], with a warning.
func TestApplyPrintNames_Bounded(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"+", ","} {
		doc := namedDoc()
		for i := range 40 {
			doc.Names = append(doc.Names, DefinedName{Name: fmt.Sprintf("N%d_", i), Sheet: -1, Formula: fmt.Sprintf("N%d_%sN%d_", i+1, op, i+1)})
		}
		doc.Names = append(doc.Names, DefinedName{Name: "N40_", Sheet: -1, Formula: "A1"})
		if op == "," {
			doc.Names[len(doc.Names)-1].Formula = "#REF!"
		}
		doc.PrintNames = []DefinedName{{Name: PrintAreaName, Sheet: 0, Formula: "N0_"}}
		b := newBuilder(context.Background(), doc, nil, office.Options{})
		start := time.Now()
		if _, err := b.applyPrintNames(doc); err != nil {
			t.Fatal(err)
		}
		if len(b.warnings) != 1 || !strings.Contains(b.warnings[0].Message, "the names it uses are read for more than") {
			t.Errorf("%q: warnings %+v, want one for the names", op, b.warnings)
		}
		t.Logf("%q: %v", op, time.Since(start))
	}
}

// TestFormula_Names checks that a cell's formula reads the names of its
// sheet before those of the book, and a name's relative reference from its
// own place, around the edge of the sheet.
func TestFormula_Names(t *testing.T) {
	t.Parallel()
	doc := namedDoc()
	doc.Sheets[0].Rows[1].Cells = append(doc.Sheets[0].Rows[1].Cells,
		Cell{Column: 1, Formula: "Left*10"}, Cell{Column: 2, Formula: "extra+1"}, Cell{Column: 3, Formula: "T!Extra+1"})
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	got := b.formulasOf(t, doc).Sheets[0].Rows[1].Cells
	for i, want := range []float64{30, 2, 6} {
		if v := got[i+1].Value; v.Number != want {
			t.Errorf("%s gives %+v, want %v", doc.Sheets[0].Rows[1].Cells[i+1].Formula, v, want)
		}
	}
}

// TestFormula_NameOfACell checks that a name spelled as a cell is the name on
// its own, and the cell where a range starts with it.
func TestFormula_NameOfACell(t *testing.T) {
	t.Parallel()
	number := func(col int, n float64) Cell { return Cell{Column: col, Value: Value{Kind: Number, Number: n}} }
	doc := &Document{
		Names: []DefinedName{{Name: "b1", Sheet: -1, Formula: "S!$D$1"}, {Name: "rate", Sheet: -1, Formula: "S!$B$1"}},
		Sheets: []*Sheet{{Name: "S", Rows: []Row{{Cells: []Cell{
			number(1, 1), number(2, 2), number(3, 40),
			{Column: 4, Formula: "b1"}, {Column: 5, Formula: "SUM(b1:C1)"}, {Column: 6, Formula: "SUM(rate:C1)"},
		}}}}},
	}
	b := newBuilder(context.Background(), doc, nil, office.Options{})
	got := b.formulasOf(t, doc).Sheets[0].Rows[0].Cells
	for i, want := range []float64{40, 3, 3} {
		if c := got[i+3]; c.Value.Number != want {
			t.Errorf("%s gives %+v, want %v", doc.Sheets[0].Rows[0].Cells[i+3].Formula, c.Value, want)
		}
	}
}
