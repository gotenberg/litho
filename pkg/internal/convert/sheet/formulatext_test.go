package sheet

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// shownBook is a document of a name for a range, one for a cell, one for a call
// of OFFSET, one for a function the file does not hold, one for a formula and a
// table, whose sheet shows its formulas and whose user wrote every function
// that begins with My.
func shownBook() *Document {
	doc := newDoc(&Sheet{Name: "S", ShowFormulas: true})
	doc.ExcelRules = true
	doc.Sheets = append(doc.Sheets, &Sheet{Name: "Two words"})
	doc.Names = []DefinedName{
		{Name: "Items", Sheet: -1, Formula: "S!$A$1:$A$3"}, {Name: "Rate", Sheet: -1, Formula: "S!$B$1"},
		{Name: "Last", Sheet: -1, Formula: "OFFSET(S!$A$1,0,0,3)"}, {Name: "Rate", Sheet: 1, Formula: "'Two words'!$A:$A"},
		{Name: "MyOther", Sheet: -1, Formula: "#NAME?"}, {Name: "MyLambda", Sheet: -1, Formula: "_xlfn.LAMBDA(_xlpm.x,_xlpm.x*2)"},
	}
	doc.Tables = []Table{{Name: "Sales", Area: Range{FirstRow: 9, LastRow: 12, LastColumn: 2}, Header: true, Columns: []string{"Item", "Qty", "Unit Price"}}}
	doc.BuiltInFunction = func(name string) (builtIn, toolPak bool) {
		return !strings.HasPrefix(name, "MY"), name == "EOMONTH"
	}
	doc.Books = []string{"other book.xlsx", "", "plain.xlsx", "it's.xlsx"}
	return doc
}

// TestFormulaWriter_Shown checks the words Excel shows a formula in, from those
// of the file.
func TestFormulaWriter_Shown(t *testing.T) {
	t.Parallel()
	doc := shownBook()
	w := &formulaWriter{e: newFormulaEval(t.Context(), doc), builtIn: doc.BuiltInFunction, books: doc.Books}
	for _, tc := range []struct{ name, file, want string }{
		{"as written", `SUM(A1,$B$2:C3)&"it's ""_xlfn.x"" [1]!" & 'Two words'!A2`, `SUM(A1,$B$2:C3)&"it's ""_xlfn.x"" [1]!" & 'Two words'!A2`},
		{"numbers, errors and arrays", `1.5E+3+.5+#REF!+SUM({1,"}";#N/A,2})%`, `1.5E+3+.5+#REF!+SUM({1,"}";#N/A,2})%`},
		{"a call named as a cell", `LOG10(ABC1)+DAYS360(A1,A2)`, `LOG10(ABC1)+DAYS360(A1,A2)`},
		{"line ends", "SUM(A1,\r\n  A2)", "SUM(A1,  A2)"},
		{"line ends within a text", "\"a\nb\"&\"\r\n\"&A1", `"ab"&""&A1`},
		{"nothing closed", `SUM((A1,"a`, `SUM((A1,"a`},
		{"too much closed", `A1))+'a`, `A1))+'a`},
		{"brackets nothing closes", `Sales[[#This Row],[`, `@Sales[@[]`},
		{"brackets a name leaves open", `Sales[[#This Row],[Q'`, `@Sales[@[Q']`},

		{"later functions", `_xlfn.XLOOKUP(2,A1:A3,_xlfn._xlws.SORT(B1:B3))`, `XLOOKUP(2,A1:A3,SORT(B1:B3))`},
		{"variables", `_xlfn.LET(_xlpm.x,5,_xlpm.x+1)+_xlfn.LAMBDA(_xlpm.Items,_xlpm.Items*2)(3)`, `LET(x,5,x+1)+LAMBDA(Items,Items*2)(3)`},
		{"a function as an argument", `_xlfn.BYROW(A1:B3,_xleta.SUM)`, `BYROW(A1:B3,SUM)`},
		{"a built-in name", `ROWS(_xlnm.Print_Area)`, `ROWS(Print_Area)`},
		{"one value of a range", `_xlfn.SINGLE(A1:A3)*2`, `@A1:A3*2`},
		{"a spilled range", `SUM(_xlfn.ANCHORARRAY(A1))+1`, `SUM(A1#)+1`},

		{"a range alone", `A1:A3`, `@A1:A3`},
		{"whole rows and columns alone", `-(3:4)+$A:$B%`, `-(@3:4)+@$A:$B%`},
		{"a range of another sheet", `S!A1:A3+'Two words'!A1:A3`, `@S!A1:A3+@'Two words'!A1:A3`},
		{"a name of a range", `Items+Rate+Last`, `@Items+Rate+@Last`},
		{"a name of another sheet", `'Two words'!Rate+S!Rate`, `@'Two words'!Rate+S!Rate`},
		{"a range an aggregate reads", `SUM(A1:A3,Items)+COUNTIF(A1:A3,Items)`, `SUM(A1:A3,Items)+COUNTIF(A1:A3,@Items)`},
		{"a range an aggregate reads computed", `SUM(A1:A3*2)+SUMPRODUCT(A1:A3*B1:B3)`, `SUM(@A1:A3*2)+SUMPRODUCT(A1:A3*B1:B3)`},
		{"a range for one value", `LEN(A1:A3)+VLOOKUP(A:A,B:C,2,0)`, `LEN(@A1:A3)+VLOOKUP(@A:A,B:C,2,0)`},
		{"a range IF gives", `IF(A1:A3>1,B1:B3,0)+SUM(IF(A1>1,B1:B3))`, `@IF(@A1:A3>1,B1:B3,0)+SUM(IF(A1>1,B1:B3))`},
		{"a range of a function not known", `UNHEARD(A1:A3,B1:B3*2)+_xlfn.LAMBDA(A1:A3)`, `UNHEARD(@A1:A3,@B1:B3*2)+LAMBDA(A1:A3)`},
		{"a reference a function gives", `INDEX(A1:A3,2)+SUM(INDEX(A1:A3,0))+ROUND(OFFSET(A1,1,0),2)`, `INDEX(A1:A3,2)+SUM(INDEX(A1:A3,0))+ROUND(OFFSET(A1,1,0),2)`},
		{"a reference a function gives, computed with", `SUM(INDEX(A1:A3,0) * 2)`, `SUM(@INDEX(A1:A3,0) * 2)`},
		{"a range two references make", `SUM(A1:INDEX(A1:A3,2))+INDEX(A1:A3,1):A3`, `SUM(A1:INDEX(A1:A3,2))+@INDEX(A1:A3,1):A3`},
		{"a row of a range a function gives", `OFFSET(A1:B3,1,0,1)`, `@OFFSET(A1:B3,1,0,1)`},
		{"the cells two ranges share", `A1:A3 A2:B2`, `@A1:A3 A2:B2`},

		{"functions of the user", `MyUDF(A1:A3)+1+SUM(MyUDF(A1),MyUDF(A1)*2)`, `@MyUDF(A1:A3)+1+SUM(MyUDF(A1),@MyUDF(A1)*2)`},
		{"a function of the user in one of Excel", `LEN(myudf(A1))+[3]!MyUDF(A1)+MyUDF(A1):A3`, `LEN(@myudf(A1))+@plain.xlsx!MyUDF(A1)+@MyUDF(A1):A3`},
		{"what is no function of the user", `_xlfn.MYNEW(A1)+_xlpm.MyVariable(A1)+MyLambda(A1)+MyOther(A1)`, `MYNEW(A1)+MyVariable(A1)+MyLambda(A1)+@MyOther(A1)`},

		{"a whole table", `VLOOKUP(A1,Sales[],3,FALSE)+Sales[]`, `VLOOKUP(A1,Sales,3,FALSE)+@Sales`},
		{"a running total", `SUM(Sales[[#Headers],[Qty]]:Sales[[#This Row],[Qty]])`, `SUM(Sales[[#Headers],[Qty]]:Sales[@Qty])`},
		{"a column of a table", `Sales[Qty]*2+SUM(Sales[Qty])+Sales`, `@Sales[Qty]*2+SUM(Sales[Qty])+@Sales`},
		{"the row of a table", `Sales[[#This Row],[Qty]]*2+[[#This Row],[Qty]]`, `Sales[@Qty]*2+[@Qty]`},
		{"a name that needs brackets", `Sales[[#This Row],[Unit Price]]`, `Sales[@[Unit Price]]`},
		{"columns of the row", `SUM(Sales[[#This Row],[Item]:[Qty]],Sales[#This Row])`, `SUM(Sales[@[Item]:[Qty]],Sales[@])`},
		{"a cell of the totals", `Sales[[#Totals],[Qty]]+ROWS(Sales[#All])+Sales[[#Data],[Qty]]`, `Sales[[#Totals],[Qty]]+ROWS(Sales[#All])+@Sales[[#Data],[Qty]]`},
		{"a bracket in a name", `Sales[[#This Row],[a'] b]]&"x"`, `Sales[@[a'] b]]&"x"`},

		{"a sheet of another workbook", `[1]Data!$A$1+'[1]Two words'!A1`, `'[other book.xlsx]Data'!$A$1+'[other book.xlsx]Two words'!A1`},
		{"a workbook that needs no quotes", `[3]Data!A1+[3]!Rate+SUM([3]A:B!A1:A2)`, `[plain.xlsx]Data!A1+@plain.xlsx!Rate+SUM([plain.xlsx]A:B!A1:A2)`},
		{"a workbook with a quote", `SUM([4]!Rate)`, `SUM('it''s.xlsx'!Rate)`},
		{"a workbook by its path", `['file:///home/me/source%20dummy.xlsx']Tabelle1!A1+'[C:\a''b\x.xlsx]Data'!A1:A3`, `'[source dummy.xlsx]Tabelle1'!A1+@[x.xlsx]Data!A1:A3`},
		{"a workbook by its name", `['it''s.xlsx']Data!A1+SUM([y.xlsx]!Rate)`, `'[it''s.xlsx]Data'!A1+SUM(y.xlsx!Rate)`},
		{"this workbook", `[0]!Rate+[0]S!A1+'[0]Two words'!A1`, `Rate+S!A1+'Two words'!A1`},
		{"quotes nothing needs", `'S'!A1+'[1]Data'!A1+'[3]Data'!A1+SUM('S:Two'!B1)+'R1'!A1+'A1'!A1+'1st'!A1`, `S!A1+'[other book.xlsx]Data'!A1+[plain.xlsx]Data!A1+SUM(S:Two!B1)+'R1'!A1+'A1'!A1+'1st'!A1`},
		{"sheets", `SUM(S:Two!A1:A2,'S:Two words'!B1)`, `SUM(S:Two!A1:A2,'S:Two words'!B1)`},
	} {
		if got, ok := w.shown(tc.file, 0, false); got != tc.want || !ok {
			t.Errorf("%s: %s shows as %s, %v, want %s", tc.name, tc.file, got, ok, tc.want)
		}
	}
	for _, f := range []string{`[2]Data!A1`, `SUM('[2]Two words'!A1)`, `[2]!Rate+1`, `[9]Data!A1`, `[]Data!A1`, `['file:///home/me/']Data!A1`} {
		if got, ok := w.shown(f, 0, false); ok {
			t.Errorf("%s, of a workbook without a name, shows as %s", f, got)
		}
	}
	if got, _ := w.shown(`A1:A3*INDEX(B1:B3,0)+LEN(Items)`, 0, true); got != `A1:A3*INDEX(B1:B3,0)+LEN(Items)` {
		t.Errorf("a formula entered as an array shows as %s", got)
	}
	if got, _ := w.shown(`Rate*2`, 1, false); got != `@Rate*2` {
		t.Errorf("a name of the sheet of the formula shows as %s", got)
	}
}

// TestFormulaWriter_OneValue checks where an "@" stands, each rule by formulas
// whose print by Excel for the web is known ([formulaWriter.shown]).
func TestFormulaWriter_OneValue(t *testing.T) {
	t.Parallel()
	doc := shownBook()
	doc.Names = append(doc.Names, DefinedName{Name: "Fixed", Sheet: -1, Formula: "5"}, DefinedName{Name: "Calc", Sheet: -1, Formula: "S!$D$1*2"}, DefinedName{Name: "Nested", Sheet: -1, Formula: "Items"})
	w := &formulaWriter{e: newFormulaEval(t.Context(), doc), builtIn: doc.BuiltInFunction, books: doc.Books}
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"a range of one cell", []string{`@D1:D1*2`, `D1*2`}},
		{"a range a call starts or ends", []string{`@INDEX(D1:D3,1):D3`, `@D1:OFFSET(D1,1,0)`, `SUM(D1:INDEX(D1:D3,2))`}},
		{"an intersection", []string{`@D1:D3 D2:E2`, `SUM(D1:D3 D2:E2)`}},
		{"a union", []string{`(D1,E1)`, `(D1:D3,E1:E3)`, `SUM((D1:D3,E1:E3))`}},
		{"parentheses", []string{`(@D1:D3)*2`, `1+(@D1:D3)`, `SUM((@D1:D3)*2)`, `(@D1:D3+1)*2`, `SUM((@D1:D3+1)*2)`}},
		{"an array constant", []string{`ABS(@{1,2,3})`, `COUNTIF(D1:D3,@{1,2})`, `SUM(COUNTIF(D1:D3,{1,2}))`, `SUM(COUNTIF(D1:D3,@D1:D3))`}},
		{"a name", []string{`@Calc+1`, `@Nested`, `@Missing+1`, `Fixed+1`, `Rate+1`, `IF(TRUE,1,2)`}},
		{"a call that gives an array", []string{`@INDIRECT("D1")+1`, `ABS(@INDIRECT("D1"))`, `SUM(INDIRECT("D1"))`, `@MMULT(D1:D3*2,D1)`, `@CELL("row",D1:D3)`}},
		{"a function that gives an argument back", []string{`@IF(D1>1,IF(D1>2,D1:D3,1),1)`, `ABS(@IF(D1>1,(D1:D3),1))`, `IF(D1>1,@D1:D3*2,1)`, `@CHOOSE(@D1:D3,D1:D3,1)`, `IFERROR(@D1:D3,0)`, `@IFERROR(1,D1:D3)`, `SUM(IF(@D1:D3>1,D1:D3,1))`}},
		{"the place of a range", []string{`@ROW(D1:D3)+1`, `SUM(@ROW(D1:D3))`, `SUMPRODUCT(ROW(D1:D3))`, `ROW(INDEX(D1:D3,1))`, `ROW(D1)`}},
		{"a call of INDEX", []string{`INDEX(D1:E3,1,1)+1`, `@INDEX(D1:E3,0,1)`, `@INDEX(D1:E3,,1)`, `@INDEX(D1:E3,1,)`, `@INDEX(D1:D3,D1)`, `INDEX(D1:E3,MATCH(2,D1:D3,0),2)`, `@INDEX({1,2,3},2)`, `@INDEX(D1:D3*2,1)`, `INDEX(OFFSET(D1,0,0,3,1),1)`}},
		{"a call of OFFSET", []string{`OFFSET(D1,D1,0)+1`, `@OFFSET(D1:D3,1,0)`, `OFFSET(D1:D3,1,0,1,1)`, `@OFFSET(D1,1,0,2,1)`, `@OFFSET(D1,1,0,,2)`, `@OFFSET(D1,1,0,D1)`}},
		{"an argument of one value", []string{`VLOOKUP(1,D1:E3,@D1:D3,FALSE)`, `NPV(@D1:D3,D1:D3)`, `HYPERLINK(@D1:D3)`, `@TRANSPOSE(@D1:D3)`}},
		{"a function of the Analysis ToolPak", []string{`EOMONTH(D1:D3,1)`}},
		{"an argument computed of a range", []string{`NPV(0.1,@D1:D3*2)`, `MATCH(1,@D1:D3*1,0)`, `LOOKUP(2,1/(D1:D3>1),E1:E3)`, `IRR(D1:D3*2)`, `SUMPRODUCT(SUM(D1:D3*2))`, `SUMPRODUCT(IF(@D1:D3>1,1,2))`}},
	} {
		for _, want := range tc.want {
			if got, _ := w.shown(strings.ReplaceAll(want, "@", ""), 0, false); got != want {
				t.Errorf("%s: %s, want %s", tc.name, got, want)
			}
		}
	}
	for file, want := range map[string]string{
		`_xlfn.XLOOKUP(1,D1:D3,E1:E3)`: `XLOOKUP(1,D1:D3,E1:E3)`, `_xlfn.XLOOKUP(1,1,D1:D3)`: `@XLOOKUP(1,1,D1:D3)`, `_xlfn.IFS(D1:D3>1,1)`: `@IFS(@D1:D3>1,1)`,
	} {
		if got, _ := w.shown(file, 0, false); got != want {
			t.Errorf("%s: %s, want %s", file, got, want)
		}
	}
	if got, _ := w.shown(`SUM(IF(D1:D3>1,ROW(D1:D3)))`, 0, true); got != `SUM(IF(D1:D3>1,ROW(D1:D3)))` {
		t.Errorf("a formula entered as an array shows as %s", got)
	}
}

// TestFormulaWriter_LongFormula checks that the work of a formula grows with its
// length alone: none of its words reads what comes after it. The formulas are
// longer than any a workbook holds, for the time to tell.
func TestFormulaWriter_LongFormula(t *testing.T) {
	t.Parallel()
	doc := shownBook()
	w := &formulaWriter{e: newFormulaEval(t.Context(), doc), builtIn: doc.BuiltInFunction, books: doc.Books}
	for _, piece := range []string{"A,", "A1:B2,", "S!A1+", "'Two words'!A1+", "1+", `"a"&`, "LEN(A1)+", "[1]!a+", "Sales[Qty]+", "{1}+", "#N/A+"} {
		f := strings.Repeat(piece, (2<<20)/len(piece)) + "1"
		start := time.Now()
		w.shown(f, 0, false)
		if d := time.Since(start); d > testlimit.Duration(5*time.Second) {
			t.Errorf("a formula of %d times %s takes %v", len(f)/len(piece), piece, d)
		}
	}
}

// TestPlacedFormula checks the formula of a cell that shares another's: only
// the relative parts of its references move.
func TestPlacedFormula(t *testing.T) {
	t.Parallel()
	tables := map[string]*Table{"sales": {Name: "Sales", Sheet: 1, Area: Range{FirstRow: 1, LastRow: 4, LastColumn: 2}}}
	for _, tc := range []struct {
		name, text, want string
		sheet            int
		at, move         [2]int
	}{
		{"none", `A1+$B$2`, `=A1+$B$2`, 0, [2]int{}, [2]int{}},
		{"down and right", `A1+$B2+C$3+$D$4`, `=C2+$B3+E$3+$D$4`, 0, [2]int{}, [2]int{1, 2}},
		{"ranges", `SUM(A1:B2,$A:B,$1:2)`, `=SUM(B3:C4,$A:C,$1:4)`, 0, [2]int{}, [2]int{2, 1}},
		{"of a sheet", `'A1 B1'!A1+S1!A1`, `='A1 B1'!A2+S1!A2`, 0, [2]int{}, [2]int{1, 0}},
		{"no reference", `"A1"&A1B&LOG10(1)&{1,2}&Sales[A1]&A1.b`, `="A1"&A1B&LOG10(1)&{1,2}&Sales[A1]&A1.b`, 0, [2]int{}, [2]int{1, 1}},
		{"past an edge", `XFD1048576+A1`, `=A1+B2`, 0, [2]int{}, [2]int{1, 1}},
		{"before an edge", `A1`, `=XFD1048576`, 0, [2]int{}, [2]int{-1, -1}},
		{"in the table", `Sales[@Qty]*SUM(Other[Qty],SALES[Qty])`, `=[@Qty]*SUM(Other[Qty],[Qty])`, 1, [2]int{4, 2}, [2]int{}},
		{"columns in the table", `SUM(Sales[[Item]:[Qty]],Sales[@[Item]:[Qty]],Sales[@])`, `=SUM([[Item]:[Qty]],[@[Item]:[Qty]],[@])`, 1, [2]int{4, 2}, [2]int{}},
		{"a named part in the table", `SUM(Sales[[#Headers],[Qty]]:Sales[@Qty],Sales[#All],Sales[ [#Data],[Qty]])`, `=SUM(Sales[[#Headers],[Qty]]:[@Qty],Sales[#All],Sales[ [#Data],[Qty]])`, 1, [2]int{4, 2}, [2]int{}},
		{"the whole of it in the table", `ROWS(Sales)`, `=ROWS(Sales)`, 1, [2]int{4, 2}, [2]int{}},
		{"a table of another workbook", `[3.xlsx]!Sales[Qty]`, `=[3.xlsx]!Sales[Qty]`, 1, [2]int{4, 2}, [2]int{}},
		{"below the table", `Sales[Qty]`, `=Sales[Qty]`, 1, [2]int{5, 2}, [2]int{}},
		{"of another sheet", `Sales[Qty]`, `=Sales[Qty]`, 0, [2]int{4, 2}, [2]int{}},
	} {
		if got := placedFormula(tc.text, tc.sheet, tc.at, tc.move[0], tc.move[1], tables); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	long := placedFormula(strings.Repeat("é+", MaxFormulaLen/2), 0, [2]int{}, 0, 0, nil)
	if n := utf8.RuneCountInString(long); n <= excelShownText || n > excelShownText+2 {
		t.Errorf("a long formula is written to %d characters, want what a cell shows", n)
	}
}

// TestBookName checks the name of a workbook against the longest that shows.
func TestBookName(t *testing.T) {
	t.Parallel()
	longest := strings.Repeat("é", maxBookName-len(".xlsx")) + ".xlsx"
	for target, want := range map[string]string{
		`C:\me\a b.xlsx`: "a b.xlsx", "file:///home/me/a%20b.xlsx": "a b.xlsx", "a%.xlsx": "a%.xlsx", "/home/me/": "", "": "", "a\xff.xlsx": "",
		"/home/" + longest: longest, "/home/é" + longest: "",
	} {
		if got := BookName(target); got != want {
			t.Errorf("the workbook %q is named %q, want %q", target, got, want)
		}
	}
}
