package xlsx

import (
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// shownFormulas is what the cells of a sheet that shows its formulas are read
// with (ECMA-376 Part 1, 18.3.1.87 sheetView showFormulas).
type shownFormulas struct {
	// shared holds the formulas that cells share, by their si.
	shared map[string]sharedText
	// fills holds, for each column, the last formula whose results fill cells
	// of it.
	fills []filledColumn
	// places holds the cells read so far, by their row and column, nil until
	// the file lists one out of order ([sheetReader.listed]).
	places map[[2]int]bool
	// protected reports a sheet whose protection is on, on which a cell of a
	// hidden format shows nothing ([xf.hidden]).
	protected bool
}

// sharedText is a shared formula: the index of its text in the sheet's
// Formulas, and the cell it is written for.
type sharedText struct {
	formula  int32
	row, col int
}

// filledColumn is the part of a column a formula fills, the rows from first to
// the one before end, whose cells show the text of index formula.
type filledColumn struct {
	first, end int
	formula    int32
}

// shownAt returns the cell at row and col as one that shows the text of index
// formula, written for the cell at fromRow and fromCol.
func shownAt(formula int32, row, col, fromRow, fromCol int) sheet.ShownCell {
	return sheet.ShownCell{
		Formula: formula,
		Row:     int32(row), Column: int32(col), //nolint:gosec // a place in a sheet
		Rows: int32(row - fromRow), Columns: int32(col - fromCol), //nolint:gosec // one place in a sheet less another
	}
}

// placeCost is what a cell of [shownFormulas.places] costs the conversion's
// budget.
const placeCost = 48

// listed reports whether the file gave the cell at row and col before the
// record it comes to, in a sheet that shows its formulas: the first record of a
// cell is the one that prints ([sheetReader.dedupCells]), and no other says
// what its formula is, what it fills or whether it hides. cells are those of
// the row read so far.
func (w *sheetReader) listed(row, col int, cells []sheet.Cell) bool {
	s := w.shows
	if s == nil {
		return false
	}
	if s.places == nil {
		if _, again := w.rowAt[row]; !again && (len(cells) == 0 || cells[len(cells)-1].Column < col) {
			return false
		}
		s.places = map[[2]int]bool{}
		for i := range w.sh.Rows {
			for j := range w.sh.Rows[i].Cells {
				w.place(w.sh.Rows[i].Index, w.sh.Rows[i].Cells[j].Column)
			}
		}
		for i := range cells {
			w.place(row, cells[i].Column)
		}
	}
	return s.places[[2]int{row, col}]
}

// place adds the cell at row and col to those read, once they are kept.
func (w *sheetReader) place(row, col int) {
	if s := w.shows; s != nil && s.places != nil && limits.BudgetFrom(w.r.ctx).Take(1, placeCost, "cells") {
		s.places[[2]int{row, col}] = true
	}
}

// showFormula lists what the cell at row, of the element c and the formula f or
// nil, shows in place of its value (sheet.Sheet.Shown), and reports whether
// there is such a thing: its own formula, the one whose results fill it, or
// nothing for a cell of a hidden format on a protected sheet (ECMA-376 Part 1,
// 18.8.33 protection hidden), be it a formula or a constant. A formula without
// a text shows its result. days is what the number of the cell holds past the
// one the file stores ([sheetReader.dateShift]).
func (w *sheetReader) showFormula(c, f *ooxml.Element, row int, cell *sheet.Cell, days float64) bool {
	s, mem, col := w.shows, limits.BudgetFrom(w.r.ctx), cell.Column
	var shown sheet.ShownCell
	ok := false
	if col < len(s.fills) && row >= s.fills[col].first && row < s.fills[col].end {
		if s.fills[col].formula >= 0 {
			w.sh.MissingCells--
		}
		shown, ok = shownAt(s.fills[col].formula, row, col, row, col), true
	}
	if f != nil {
		shown, ok = w.formulaOf(f, row, col, cell.Spills)
	}
	holds := cell.Value.Kind != sheet.Empty || cell.EmptyText
	switch {
	case s.protected && (ok || f != nil || holds) && w.r.hidesCell(c):
		shown, ok = shownAt(sheet.ShowsNothing, row, col, row, col), true
	case !ok && f != nil:
		if w.sh.TextlessFormulas++; !holds {
			w.sh.EmptyFormulas++
		}
	}
	if !ok {
		shown = shownAt(sheet.ShowsValue, row, col, row, col)
	}
	if shown.Days = int32(days); ok || days != 0 {
		w.sh.AddShownCell(mem, shown)
	}
	return ok
}

// formulaOf returns what the cell at row and col shows for its formula f, false
// for one without text. The cells that f fills take it from there: each shows
// the text of an array formula or of a data table, and none that of a dynamic
// array, which spills.
func (w *sheetReader) formulaOf(f *ooxml.Element, row, col int, spills bool) (sheet.ShownCell, bool) {
	s := w.shows
	text, kind := strings.TrimPrefix(strings.TrimSpace(f.Text), "="), attr(f, "t")
	switch {
	case kind == "dataTable":
		text = tableFormula(f)
	case kind == "shared" && text == "":
		first, ok := s.shared[attr(f, "si")]
		return shownAt(first.formula, row, col, first.row, first.col), ok
	}
	if text == "" {
		return sheet.ShownCell{}, false
	}
	at := w.sh.AddShownFormula(limits.BudgetFrom(w.r.ctx), sheet.ShownFormula{Text: text, Array: kind == "array" || kind == "dataTable"})
	if at < 0 {
		return sheet.ShownCell{}, false // the refusal stops the conversion
	}
	switch kind {
	case "shared":
		s.shared[attr(f, "si")] = sharedText{formula: at, row: row, col: col}
	case "array", "dataTable":
		w.fill(f, at, row, col, spills)
	}
	return shownAt(at, row, col, row, col), true
}

// fill makes the other cells of the range of f, whose first cell is at row and
// col, show its text, of index at, or nothing when it is a dynamic array.
func (w *sheetReader) fill(f *ooxml.Element, at int32, row, col int, spills bool) {
	rg, ok := rangeRef(attr(f, "ref"))
	if !ok || rg.FirstRow != row || rg.FirstColumn != col {
		return
	}
	if spills {
		at = sheet.ShowsNothing
	} else {
		w.sh.MissingCells += int64(rg.LastRow-row+1)*int64(rg.LastColumn-col+1) - 1
	}
	s := w.shows
	s.fills = append(s.fills, make([]filledColumn, max(rg.LastColumn+1-len(s.fills), 0))...)
	for i := col; i <= rg.LastColumn; i++ {
		s.fills[i] = filledColumn{first: row, end: rg.LastRow + 1, formula: at}
	}
}

// tableFormula returns what the cells of the data table f show (ECMA-376 Part
// 1, 18.3.1.40 f, r1, r2, dt2D and dtr): its row input cell, then its column
// input cell, "" when the file does not say which.
//
// # Corpus evidence
//
//   - probe, xlsx: showf-formulas prints =TABLE(,A1) in both cells of a table
//     of one column input cell.
func tableFormula(f *ooxml.Element) string {
	input := func(ref, deleted string) string {
		if boolAttr(f, deleted) {
			return "#REF!"
		}
		return attr(f, ref)
	}
	first := input("r1", "del1")
	if first == "" {
		return ""
	}
	switch {
	case boolAttr(f, "dt2D"):
		return "TABLE(" + first + "," + input("r2", "del2") + ")"
	case boolAttr(f, "dtr"):
		return "TABLE(" + first + ",)"
	}
	return "TABLE(," + first + ")"
}

// hidesCell reports whether the format of the cell c hides what it was typed
// as.
func (r *reader) hidesCell(c *ooxml.Element) bool {
	formats := r.styles.cellXfs
	i := intAttr(c, "s", 0)
	if i < 0 || i >= len(formats) {
		i = 0 // as [reader.style] takes it
	}
	return i < len(formats) && formats[i].hidden
}

// linkedBooks gives the document the names of the workbooks the formulas read,
// by their number (ECMA-376 Part 1, 18.2.15 externalReferences, 18.14.1
// externalBook), when a formula that a sheet shows reads one.
func (r *reader) linkedBooks(main string, root *ooxml.Element) {
	if !slices.ContainsFunc(r.doc.Sheets, func(sh *sheet.Sheet) bool {
		return slices.ContainsFunc(sh.Formulas, func(f sheet.ShownFormula) bool { return numbersBook(f.Text) })
	}) {
		return
	}
	names := map[string]string{}
	for _, e := range root.Child(nsMain, "externalReferences").Kids() {
		if !e.Is(nsMain, "externalReference") {
			continue
		}
		id, _ := e.AttrNS(ooxml.NSR, "id")
		rel, ok := r.pkg.RelationshipByID(r.ctx, main, id)
		if !ok || rel.External || !r.pkg.Has(rel.Target) {
			r.doc.Books = append(r.doc.Books, "")
			continue
		}
		name, read := names[rel.Target]
		if !read {
			name = r.linkedBook(rel.Target)
			names[rel.Target] = name
		}
		r.doc.Books = append(r.doc.Books, name)
	}
}

// numbersBook reports whether the formula f may read a workbook by its number,
// which it writes in brackets.
func numbersBook(f string) bool {
	for {
		_, rest, ok := strings.Cut(f, "[")
		if !ok {
			return false
		}
		if f = strings.TrimLeft(rest, "0123456789"); len(f) < len(rest) && f != "" && f[0] == ']' {
			return true
		}
	}
}

// linkedBook returns the name of the workbook the part links to, "" for none:
// the file its relationship leads to, without the folder. The part says which
// relationship before all it keeps of the other workbook, which may be as much
// as that workbook holds and is not read.
func (r *reader) linkedBook(part string) string {
	link, err := r.pkg.FirstChild(r.ctx, part)
	if err != nil {
		if !isMalformed(err) {
			r.stop(err)
		}
		return ""
	}
	if !link.Is(nsMain, "externalBook") {
		return ""
	}
	id, _ := link.AttrNS(ooxml.NSR, "id")
	rel, ok := r.pkg.RelationshipByID(r.ctx, part, id)
	if !ok || !rel.External {
		return ""
	}
	return sheet.BookName(rel.Target)
}
