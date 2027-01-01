package xlsx

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// sharedFormula names a shared formula: the index of its sheet, and its own
// (ECMA-376 Part 1, 18.3.1.40 f, si).
type sharedFormula struct {
	sheet int
	index string
}

// sharedCells are the cells of a shared formula: the one that holds its text,
// from which the relative references of the others count, and the others, by
// row and column.
type sharedCells struct {
	text     string
	row, col int
	others   [][2]int
}

// sharedPending is the formula of a cell that shares the text of another,
// until the workbook is read ([reader.shareFormulas]).
const sharedPending = "shared"

// recalculatesOnLoad reports whether the workbook root asks for every formula
// to be computed as it opens (ECMA-376 Part 1, 18.2.2 calcPr, fullCalcOnLoad):
// a program that writes formulas without computing them sets it, and Excel
// follows it, whatever results the cells hold.
func recalculatesOnLoad(root *ooxml.Element) bool {
	return boolAttr(root.Child(nsMain, "calcPr"), "fullCalcOnLoad")
}

// recalculated returns the formula of the cell at row and col, under
// models.RecalculateAlways, for the builder to compute, "" for one whose cell
// keeps its cached result: an array formula of several cells and a data table,
// whose cells hold parts of one result (18.3.1.40 f, t array and dataTable), a
// formula past [formulaFits] and one without text.
func (w *sheetReader) recalculated(f *ooxml.Element, row, col int) string {
	text := strings.TrimSpace(f.Text)
	kind := attr(f, "t")
	if kind == "array" && spreads(f) || kind == "dataTable" || !formulaFits(text) {
		return ""
	}
	if kind != "shared" {
		return text
	}
	return w.shared(f, text, row, col)
}

// keepFormula counts the formula f of a cell when the builder is not given it
// to compute though the mode asks for it: any [sheetReader.recalculated] leaves
// out, and one without text where a result is wanted of it. Such a one is a
// data table, or a formula of a binary workbook that has no text. A cell that
// shares the formula of another comes without one only when no result is wanted
// of the workbook. shown says that the cell has a result. A cell that shows its
// formula or nothing in place of it is not counted ([sheetReader.showFormula]).
func (r *reader) keepFormula(f *ooxml.Element, shown bool) {
	if !shown && r.recalculation == models.RecalculateAsNeeded && !formulaFits(f.Text) {
		r.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a formula of more than %d characters is not computed: its cell prints empty", sheet.MaxFormulaLen))
	}
	switch {
	case r.recalculation == models.RecalculateAlways:
	case r.recalculation != models.RecalculateAsNeeded || strings.TrimSpace(f.Text) != "":
		return
	case shown:
		r.textlessResults++
		return
	}
	r.keptFormulas++
	if !shown {
		r.keptMissing++
	}
}

// spreads reports whether the results of the array formula f fill more than one
// cell (ECMA-376 Part 1, 18.3.1.40 f, ref).
func spreads(f *ooxml.Element) bool {
	rg, ok := rangeRef(attr(f, "ref"))
	return ok && (rg.FirstRow != rg.LastRow || rg.FirstColumn != rg.LastColumn)
}

// shared returns the formula of the cell at row and col that shares the
// formula f, text when the cell is the one that holds it, [sharedPending]
// for another.
func (w *sheetReader) shared(f *ooxml.Element, text string, row, col int) string {
	r := w.r
	k := sharedFormula{sheet: w.index, index: attr(f, "si")}
	cells := r.shared[k]
	if cells == nil {
		cells = &sharedCells{}
		if r.shared == nil {
			r.shared = map[sharedFormula]*sharedCells{}
		}
		r.shared[k] = cells
	}
	if text != "" {
		cells.text, cells.row, cells.col = text, row, col
		return text
	}
	cells.others = append(cells.others, [2]int{row, col})
	return sharedPending
}

// callsSubtotal reports whether the cell of the formula f holds a subtotal,
// by its own text or by the one it shares.
func (w *sheetReader) callsSubtotal(f *ooxml.Element) bool {
	calls := sheet.CallsSubtotal(f.Text)
	if attr(f, "t") != "shared" {
		return calls
	}
	k := sharedFormula{sheet: w.index, index: attr(f, "si")}
	if calls {
		if w.r.sharedSubtotals == nil {
			w.r.sharedSubtotals = map[sharedFormula]bool{}
		}
		w.r.sharedSubtotals[k] = true
	}
	return calls || strings.TrimSpace(f.Text) == "" && w.r.sharedSubtotals[k]
}

// filter marks the hidden rows of the range af filters, when a column of it
// has a criterion: Excel does not tell them from those hidden by hand
// (ECMA-376 Part 1, 18.3.1.2 autoFilter, 18.3.2.7 filterColumn).
func (w *sheetReader) filter(af *ooxml.Element) {
	rg, ok := rangeRef(attr(af, "ref"))
	if !ok || af.Child(nsMain, "filterColumn") == nil {
		return
	}
	rows := w.sh.Rows
	for i := sort.Search(len(rows), func(i int) bool { return rows[i].Index > rg.FirstRow }); i < len(rows) && rows[i].Index <= rg.LastRow; i++ {
		rows[i].Filtered = rows[i].Filtered || rows[i].Hidden
	}
}

// shareFormulas gives the cells of doc that share a formula its text, and how
// far its relative references move for each (sheet.Document.FormulaOffsets).
func (r *reader) shareFormulas(doc *sheet.Document) {
	doc.Recalculated, doc.KeptFormulas, doc.KeptMissing = r.recalculation == models.RecalculateAlways, r.keptFormulas, r.keptMissing
	if r.textlessResults > 0 && r.recalculates() {
		doc.KeptFormulas += r.textlessResults
	}
	texts := map[[3]int]string{}
	for k, cells := range r.shared {
		for _, at := range cells.others {
			if cells.text == "" {
				// No cell holds the formula: it is not computed.
				continue
			}
			texts[[3]int{k.sheet, at[0], at[1]}] = cells.text
			if doc.FormulaOffsets == nil {
				doc.FormulaOffsets = map[[3]int][2]int{}
			}
			doc.FormulaOffsets[[3]int{k.sheet, at[0], at[1]}] = [2]int{at[0] - cells.row, at[1] - cells.col}
		}
	}
	if len(texts) == 0 {
		return
	}
	for si, sh := range doc.Sheets {
		if sh == nil {
			continue
		}
		for ri := range sh.Rows {
			row := &sh.Rows[ri]
			for ci := range row.Cells {
				c := &row.Cells[ci]
				if c.Formula != sharedPending {
					continue
				}
				if text, ok := texts[[3]int{si, row.Index, c.Column}]; ok {
					c.Formula = text
				}
			}
		}
	}
}
