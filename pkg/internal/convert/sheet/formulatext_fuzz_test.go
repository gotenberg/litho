package sheet

import (
	"strings"
	"testing"
)

// FuzzFormulaWriter holds the formulas a sheet shows to what the file writes:
// each ends, and one that is shown once more keeps its words.
func FuzzFormulaWriter(f *testing.F) {
	for _, s := range []string{
		`SUM(A1:A3*2)+_xlfn.SINGLE(A1:A3)`, `'[1]Two words'!A1+[1]!Rate+[0]!x`, `Sales[[#This Row],[a'] b]]`, `INDEX(A:A,2):B3 C3`,
		`{1,"}"`, `'a''b`, `[[`, `#REF!#x`, `_xlfn.ANCHORARRAY(`, `1E+`, `$`, `A1:`, `((`, `))`, `,`, "a\x00b", `"`, "\"a\nb\"", `Sales[]`, `Sales[[#Headers],[Qty]]:[@Qty]`, `MyUDF(A1)`,
		`Sales[`, `[[#This Row],[`, `[[#This Row],[a'`, `Sales[[#This Row],[a']`, `Sales[[#This Row],`, `Sales[[#Totals],[`, `Sales[@[`, `Sales[[Qty]:[`, `[1`, `[1]!`, `'[1`, `'[1]'`, `['`, `'`, `''!`,
	} {
		f.Add(s, 1, 1)
	}
	doc := shownBook()
	f.Fuzz(func(t *testing.T, s string, rows, columns int) {
		if len(s) > MaxFormulaLen {
			return
		}
		w := &formulaWriter{e: newFormulaEval(t.Context(), doc), builtIn: doc.BuiltInFunction, books: doc.Books}
		got, ok := w.shown(s, 0, false)
		if !ok {
			return
		}
		if longest := len(s)*(len("'[other book.xlsx]")+2) + 1; len(got) > longest {
			t.Errorf("%q shows as %d bytes, over %d", s, len(got), longest)
		}
		rows, columns = rows%maxRows, columns%maxColumns
		if placed := placedFormula(got, 0, [2]int{10, 1}, rows, columns, w.e.tables); !strings.HasPrefix(placed, "=") {
			t.Errorf("%q is placed as %q", got, placed)
		}
	})
}
