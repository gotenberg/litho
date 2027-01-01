package sheet

import (
	"context"
	"fmt"
	"iter"
	"math"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// The sheet limits, Excel's and Calc's: 1,048,576 rows by 16,384 columns
// (ECMA-376 Part 1, 18.3.1.73 and 18.3.1.13). An index past them is
// ignored. Anti-DoS guard as much as a format limit: every loop over rows
// or columns is bounded by them.
//
// endlessSize takes the place of both for a [Document.Endless] book:
// 16,777,216. A conversion fails long before it: that many rows of a line
// make over 200,000 pages, more than Limits.MaxConvertPages may ask for, and
// each cell is charged to the memory budget.
const (
	maxRows     = 1 << 20
	maxColumns  = 1 << 14
	endlessSize = 1 << 24
)

// maxSide is the largest column width or row height honoured, in points.
// Anti-DoS guard, not spec-mandated: Excel stops at 409 points a row and
// 255 characters a column, about 1,800 points.
const maxSide = 14400

// defaultColumnWidth and defaultRowHeight stand in for a sheet whose
// defaults are not positive: Calc's 2.258 cm column (64 points) and 0.452 cm
// row (12.8 points) with its default Liberation Sans 10 point font.
const (
	defaultColumnWidth = 64
	defaultRowHeight   = 12.8
)

// grid is a sheet's geometry and cell lookup: column widths, row heights
// and hidden flags, the cells by position, the merges.
type grid struct {
	sh   *Sheet
	doc  *Document
	defW float64
	defH float64
	// rows maps a row index to its Row.
	rows map[int]*Row
	// black holds the black and white copies of the styles the cells
	// print in ([grid.inBlack]).
	black map[*Style]*Style
	// heights holds the height of every row the builder grew to fit its
	// text, by index.
	heights map[int]float64
	// drops holds how much higher Excel sets the bottom-aligned text of a
	// row it measures ([builder.excelDrops]).
	drops map[int]float64
	// headW and headH are the width of the row headings and the height of
	// the column headings a sheet that prints them gives them, in sheet
	// points ([builder.excelHeadings]).
	headW, headH float64
	// merges maps the top-left cell of each merge to it, and mergeRanges
	// lists them in the order of the file; covers finds the merge that
	// covers any other cell, and merged those of a row, as their places in
	// mergeRanges.
	merges      map[[2]int]Range
	mergeRanges []Range
	covers      mergeIndex
	merged      rowIndex
	// hidden and hiddenRows are the runs of hidden columns and rows, each its
	// first and last, rising.
	hidden, hiddenRows [][2]int
	// largeMerges counts the merges past maxMergeCells, each cut to the
	// cells the sheet shows ([grid.indexMerges]).
	largeMerges int
	// rowEnd and colEnd bound the rows and columns: maxRows and maxColumns,
	// or endlessSize.
	rowEnd, colEnd int
	// rowOrder lists the indexes of rows with cells, rising.
	rowOrder []int
	// colPrefix and rowPrefix are the running sums of the printed column
	// widths and row heights, filled on first use; layoutColPrefix and
	// layoutRowPrefix those of the layout ones, under Calc's rules.
	colPrefix, rowPrefix []float64
	// frozen is set once several goroutines read the grid ([grid.freeze]):
	// a sum past the running sums is taken aside.
	frozen                           bool
	layoutColPrefix, layoutRowPrefix []float64
	// zoom is, under Excel's rules, the print scale the rows and columns
	// are printed at, 0 for 100% ([excelZoomed]).
	zoom float64
	// formulas is set once the sheet shows its formulas ([grid.showFormulas]).
	formulas bool
	// colCap is the widest a column prints, 0 for no bound
	// ([sheetPlan.columnCap]).
	colCap float64
	// cond is the sheet's conditional formatting, nil for none.
	cond *conditions
	// need measures the room a text cell needs on one line, nil for no
	// measuring.
	need func(r, c int, cell *Cell) float64
	// ctx is the conversion's, which the grid does not outlive.
	ctx context.Context
	// overflows caches the last column each text cell reaches.
	overflows map[[2]int]int
	// drawnParts is the cells of each drawing ([grid.drawn]).
	drawnParts [][]Range
	// reached caches the box each drawing's Reach returned
	// ([grid.paintedBox]), nil until the first.
	reached map[*Drawing]reachedBox
}

// newGrid indexes the sheet sh of doc, with its conditional formats,
// whose formulas evaluate under ctx.
func newGrid(ctx context.Context, doc *Document, sh *Sheet) *grid {
	g := newPlainGrid(ctx, doc, sh)
	g.cond = newConditions(ctx, doc, sh)
	return g
}

// newPlainGrid indexes the sheet sh of doc without its conditional
// formats, as the formula evaluator reads it. Its merges are charged to the
// budget ctx carries.
func newPlainGrid(ctx context.Context, doc *Document, sh *Sheet) *grid {
	g := &grid{
		ctx: ctx, sh: sh, doc: doc, defW: sh.DefaultColumnWidth, defH: sh.DefaultRowHeight,
		rows: map[int]*Row{}, heights: map[int]float64{}, drops: map[int]float64{}, overflows: map[[2]int]int{}, merges: map[[2]int]Range{},
		headW: headingWidth, headH: headingHeight, rowEnd: maxRows, colEnd: maxColumns,
	}
	if doc.Endless {
		g.rowEnd, g.colEnd = endlessSize, endlessSize
	}
	if !numeric.Positive(g.defW) || g.defW > maxSide {
		g.defW = defaultColumnWidth
	}
	if !numeric.Positive(g.defH) || g.defH > maxSide {
		g.defH = defaultRowHeight
	}
	for _, c := range sh.Columns {
		if c.Hidden {
			g.hidden = joinRun(g.hidden, c.First, c.Last)
		}
	}
	// next is the row after the last one listed.
	next := 0
	for i := range sh.Rows {
		r := &sh.Rows[i]
		if r.Index < 0 || r.Index >= g.rowEnd {
			continue
		}
		if _, ok := g.rows[r.Index]; ok {
			continue
		}
		g.rows[r.Index] = r
		if len(r.Cells) > 0 {
			g.rowOrder = append(g.rowOrder, r.Index)
		}
		if sh.UnlistedRowsHidden && next < r.Index {
			g.hiddenRows = joinRun(g.hiddenRows, next, r.Index-1)
		}
		if next = r.Index + 1; r.Hidden {
			g.hiddenRows = joinRun(g.hiddenRows, r.Index, r.Index)
		}
	}
	if sh.UnlistedRowsHidden && next < g.rowEnd {
		g.hiddenRows = joinRun(g.hiddenRows, next, g.rowEnd-1)
	}
	sort.Ints(g.rowOrder)
	g.indexMerges(ctx)
	return g
}

// joinRun adds the rows or columns from first to last to runs, which they
// follow, as part of the last run when they touch it.
func joinRun(runs [][2]int, first, last int) [][2]int {
	if n := len(runs); n > 0 && runs[n-1][1]+1 == first {
		runs[n-1][1] = last
		return runs
	}
	return append(runs, [2]int{first, last})
}

// nextShown returns the first row or column after i that none of runs hides, i
// + 1 when they hide all those before end.
func nextShown(runs [][2]int, i, end int) int {
	at := sort.Search(len(runs), func(k int) bool { return runs[k][1] > i })
	if at < len(runs) && runs[at][0] <= i+1 && runs[at][1]+1 < end {
		return runs[at][1] + 1
	}
	return i + 1
}

// nextRow returns the first row after r that prints.
func (g *grid) nextRow(r int) int { return nextShown(g.hiddenRows, r, g.rowEnd) }

// nextCol returns the first column after c that prints.
func (g *grid) nextCol(c int) int { return nextShown(g.hidden, c, g.colEnd) }

// indexMerges finds the merges of the sheet, those of one cell left out. One
// of more than maxMergeCells cells is cut to the last row and the last column
// that show something, so that it does not make the sheet print rows and
// columns that hold nothing: the sheet's plan reports it.
func (g *grid) indexMerges(ctx context.Context) {
	var ms []Range
	shown := [2]int{-1, -1}
	for _, m := range g.sh.Merges {
		m = clampRange(m)
		if m.LastRow < m.FirstRow || m.LastColumn < m.FirstColumn {
			continue
		}
		if mergeTooLarge(m) {
			if g.largeMerges++; g.largeMerges == 1 {
				shown = g.lastShown()
			}
			m.LastRow = min(m.LastRow, max(shown[0], m.FirstRow))
			m.LastColumn = min(m.LastColumn, max(shown[1], m.FirstColumn))
		}
		if m.LastRow > m.FirstRow || m.LastColumn > m.FirstColumn {
			ms = append(ms, m)
		}
	}
	g.covers = newMergeIndex(ctx, ms)
	for _, m := range g.covers.all {
		g.merges[[2]int{m.FirstRow, m.FirstColumn}] = m
	}
	for _, m := range g.covers.all {
		// A merge gives way to a later one of the same first cell.
		if first := [2]int{m.FirstRow, m.FirstColumn}; g.merges[first] == m {
			g.mergeRanges = append(g.mergeRanges, m)
		}
	}
	g.merged = newRowIndex(len(g.mergeRanges), func(i int) Range { return g.mergeRanges[i] })
}

// lastShown returns the last row and the last column of the cells that hold a
// value or a visible style, -1 for none.
func (g *grid) lastShown() [2]int {
	last := [2]int{-1, -1}
	for _, ri := range g.rowOrder {
		cells := g.rows[ri].Cells
		for i := len(cells) - 1; i >= 0; i-- {
			if c := &cells[i]; c.Column < g.colEnd && (hasContent(c) || c.EmptyText || visible(c.Style)) {
				last = [2]int{ri, max(last[1], c.Column)}
				break
			}
		}
	}
	return last
}

// maxMergeCells is the most cells of a merge that a sheet prints whether they
// show something or not. Anti-DoS guard, not spec-mandated: a merge over a
// whole column would otherwise print the million rows of the sheet.
const maxMergeCells = 1 << 16

// mergeTooLarge reports a merge of more than maxMergeCells cells, m
// holding at least one column. It compares the merge's rows with the rows
// a merge of its columns may have and forms no product of the two counts:
// the whole grid is 2^34 cells, which a 32-bit int does not hold.
func mergeTooLarge(m Range) bool {
	rows, cols := m.LastRow-m.FirstRow+1, m.LastColumn-m.FirstColumn+1
	return rows > maxMergeCells/cols
}

// clampRange returns r with its indexes inside the sheet limits.
func clampRange(r Range) Range {
	c := func(v, hi int) int { return min(max(v, 0), hi-1) }
	return Range{FirstRow: c(r.FirstRow, maxRows), LastRow: c(r.LastRow, maxRows), FirstColumn: c(r.FirstColumn, maxColumns), LastColumn: c(r.LastColumn, maxColumns)}
}

// column returns the Column covering c, nil for none.
func (g *grid) column(c int) *Column {
	cols := g.sh.Columns
	i := sort.Search(len(cols), func(i int) bool { return cols[i].Last >= c })
	if i < len(cols) && cols[i].First <= c && c <= cols[i].Last {
		return &cols[i]
	}
	return nil
}

// colHidden reports a column that does not print.
func (g *grid) colHidden(c int) bool {
	col := g.column(c)
	return col != nil && col.Hidden
}

// emptyRun returns the last of the columns that follow c in the row r, going
// by step, 1 or -1, which hide with it and hold neither content nor a part of
// a merge; c when it prints. Text runs over them all at once, as they have no
// width: a sheet may hide 16,000 columns beside each of its rows.
func (g *grid) emptyRun(r, c, step int) int {
	i := sort.Search(len(g.hidden), func(i int) bool { return g.hidden[i][1] >= c })
	if i == len(g.hidden) || g.hidden[i][0] > c {
		return c
	}
	first, last := c+1, min(g.hidden[i][1], g.colEnd-1)
	if step < 0 {
		first, last = max(g.hidden[i][0], 0), c-1
	}
	// stop ends the run before the columns from one to another.
	stop := func(from, to int) {
		if from > last || to < first {
			return
		}
		if step < 0 {
			first = to + 1
		} else {
			last = from - 1
		}
	}
	g.merged.holding(r, func(at int) bool {
		stop(g.mergeRanges[at].FirstColumn, g.mergeRanges[at].LastColumn)
		return true
	})
	if row := g.rows[r]; row != nil {
		cells := row.Cells
		j := sort.Search(len(cells), func(j int) bool { return cells[j].Column > c })
		if step < 0 {
			j = sort.Search(len(cells), func(j int) bool { return cells[j].Column >= c }) - 1
		}
		for ; j >= 0 && j < len(cells) && cells[j].Column >= first && cells[j].Column <= last; j += step {
			if hasContent(&cells[j]) {
				stop(cells[j].Column, cells[j].Column)
				break
			}
		}
	}
	if step < 0 {
		return min(first, c)
	}
	return max(last, c)
}

// colWidth returns the width column c prints at, 0 when hidden: its
// layout width ([grid.layoutColWidth]), under Calc's rules as Calc draws
// it ([calcPrinted]), under Excel's at a print scale rounded to a printer
// pixel ([sheetPlan.pagedColWidth]).
func (g *grid) colWidth(c int) float64 {
	if g.zoom > 0 {
		return excelZoomed(g.layoutColWidth(c), g.zoom)
	}
	return g.printed(g.layoutColWidth(c))
}

// rowHeight returns the height row r prints at, 0 when hidden: its
// layout height ([grid.layoutRowHeight]), under Calc's rules as Calc
// draws it ([calcPrinted]).
func (g *grid) rowHeight(r int) float64 {
	if g.zoom > 0 {
		return excelZoomed(g.layoutRowHeight(r), g.zoom)
	}
	return g.printed(g.layoutRowHeight(r))
}

// printZoom returns the scale the sheet prints at: its print zoom, 1 at
// 100%.
func (g *grid) printZoom() float64 {
	if g.zoom > 0 {
		return g.zoom
	}
	return 1
}

// setZoom prints the rows and columns at the scale z under Excel's rules,
// which round each to a printer pixel at it ([excelZoomed]), and forgets
// the running sums taken at another.
func (g *grid) setZoom(z float64) {
	if !g.doc.ExcelRules || z == g.zoom || (z == 1 && g.zoom == 0) {
		return
	}
	g.zoom = 0
	if z != 1 {
		g.zoom = z
	}
	g.rowPrefix, g.layoutRowPrefix = nil, nil
	g.colPrefix = nil
}

// printed returns a column width or row height of v points as the sheet
// prints it: v under Excel's rules, [calcPrinted] under Calc's.
func (g *grid) printed(v float64) float64 {
	if g.doc.ExcelRules {
		return v
	}
	return calcPrinted(v)
}

// calcPrinted returns the length Calc prints a row height or column width
// of v points at. Calc holds both in whole twips (sc/inc/document.hxx,
// GetRowHeight and GetColWidth) and cuts its pages on their sums
// (ScTable::UpdatePageBreaks), but its print output works in 1/100 mm
// (ScPrintFunc sets nScaleX and nScaleY to HMM_PER_TWIPS,
// sc/source/ui/view/printfun.cxx) and truncates each row and column to
// whole 1/100 mm on its own (initRowInfo and initColWidths in
// sc/source/core/data/fillinfo.cxx, ScTable::GetScaledRowHeight), at
// least one. A zoom scales the truncated lengths: it is the scale of the
// output's map mode. A zero length stays zero.
//
// # Corpus evidence
//
//   - probe, ods: rows of 288, 283, 299, 300, 306, 307, 340 and 480 twips,
//     converted by Gotenberg 9.4.1, print 14.4, 14.145, 14.939, 14.995,
//     15.279, 15.335, 16.98 and 23.981 points apart: 508, 499, 527, 529,
//     539, 541, 599 and 846 hundredths of a millimetre. Columns of 960,
//     1,280, 1,344, 1,406, 1,417 and 1,600 twips print 47.99, 63.978,
//     67.181, 70.3, 70.838 and 79.994 points wide. Twenty rows of 299
//     twips span 298.772 points, twenty times 527. At 50% and 73% the same
//     rows print 0.5 and 0.73 times as far apart.
//   - probe, ods: 40 sheets of rows of 288 to 361 twips on an A4 body of
//     14,570 twips print floor(14,570 / height) rows a page, the cut on
//     whole twips: rows of 324 twips print 44 a page, where their printed
//     571 hundredths would fit 45 in the body's 25,700.
//   - probe, csv: rows of the default 256 twips print 12.784 points
//     apart, 451 hundredths, and its columns 33.392 and 71.235 points
//     wide, 1,178 and 2,513 hundredths: 668 and 1,425 twips truncated.
func calcPrinted(v float64) float64 {
	if !numeric.Positive(v) {
		return 0
	}
	twips := math.Round(v * 20)
	hmm := max(math.Floor(twips*127/72+1e-9), 1)
	return hmm * 72 / 2540
}

// layoutColWidth returns the width of column c Calc and Excel cut pages
// on, 0 when hidden.
func (g *grid) layoutColWidth(c int) float64 {
	col := g.column(c)
	if col != nil && col.Hidden {
		return 0
	}
	w := g.defW
	if col != nil && col.Width > 0 {
		w = min(col.Width, maxSide)
	}
	if g.formulas {
		w = min(2*w, maxSide)
	}
	if g.colCap > 0 {
		w = min(w, g.colCap)
	}
	return w
}

// rowHidden reports a row that does not print.
func (g *grid) rowHidden(r int) bool {
	row := g.rows[r]
	return (row != nil && row.Hidden) || (row == nil && g.sh.UnlistedRowsHidden)
}

// layoutRowHeight returns the height of row r Calc and Excel cut pages
// on, 0 when hidden: the row's own, grown to fit its text when it has no
// custom height.
func (g *grid) layoutRowHeight(r int) float64 {
	row := g.rows[r]
	if g.rowHidden(r) {
		return 0
	}
	if h, ok := g.heights[r]; ok {
		return h
	}
	if row != nil && row.Height > 0 {
		return min(row.Height, maxSide)
	}
	return g.defH
}

// cell returns the cell at (r, c), nil for none.
func (g *grid) cell(r, c int) *Cell {
	row := g.rows[r]
	if row == nil {
		return nil
	}
	cells := row.Cells
	i := sort.Search(len(cells), func(i int) bool { return cells[i].Column >= c })
	if i < len(cells) && cells[i].Column == c {
		return &cells[i]
	}
	return nil
}

// stored returns the cells of rg the file holds, each at its row and column,
// row by row.
func (g *grid) stored(rg Range) iter.Seq2[[2]int, *Cell] {
	return func(yield func([2]int, *Cell) bool) {
		for i := sort.SearchInts(g.rowOrder, rg.FirstRow); i < len(g.rowOrder) && g.rowOrder[i] <= rg.LastRow; i++ {
			r := g.rowOrder[i]
			cells := g.rows[r].Cells
			for j := sort.Search(len(cells), func(j int) bool { return cells[j].Column >= rg.FirstColumn }); j < len(cells) && cells[j].Column <= rg.LastColumn; j++ {
				if !yield([2]int{r, cells[j].Column}, &cells[j]) {
					return
				}
			}
		}
	}
}

// hasContent reports a cell that shows something: a value, or its text.
func hasContent(c *Cell) bool {
	return c != nil && (c.Value.Kind != Empty || len(c.Runs) > 0)
}

// style returns the style of the cell at (r, c), cell being it or nil: the
// cell's own, else its row's, else its column's, else the document
// default, with the sheet's conditional formats applied over it.
func (g *grid) style(r, c int, cell *Cell) *Style {
	st := g.condStyle(r, c, cell, g.baseStyle(r, c, cell))
	if g.sh.Page.BlackAndWhite {
		return g.inBlack(st)
	}
	return st
}

// inBlack returns st as a sheet printed in black and white draws it
// ([PageSetup.BlackAndWhite]): its text and borders black, no fill. The
// copies are kept by st, at most [maxBlackStyles] of them.
//
// # Corpus evidence
//
//   - litho/xlsx: print_quality_options prints its sheet of blackAndWhite
//     1 with the blue fill and the red text of its first cell in black
//     on white, its borders and grid lines black: not one coloured pixel.
//   - probe, xlsx: x23-bw-and-justify, under blackAndWhite 1, prints red
//     text on a yellow fill in black on white, a green run black, a red
//     data bar and a 3-arrow icon set not at all.
func (g *grid) inBlack(st *Style) *Style {
	if b, ok := g.black[st]; ok {
		return b
	}
	b := *st
	b.Fill = Fill{}
	b.Font.Color = css.Color{A: 1}
	for i := range b.Border {
		b.Border[i].Color = css.Color{A: 1}
	}
	b.Diagonal.Color = css.Color{A: 1}
	if g.black == nil {
		g.black = map[*Style]*Style{}
	}
	if len(g.black) < maxBlackStyles {
		g.black[st] = &b
	}
	return &b
}

// maxBlackStyles caps the black and white copies of styles a grid keeps.
// Anti-DoS guard, not spec-mandated: a workbook holds at most 64,000
// cell formats, and a copy past the cap is made again when asked.
const maxBlackStyles = 65536

// baseStyle returns the style of the cell at (r, c) before conditional
// formatting.
func (g *grid) baseStyle(r, c int, cell *Cell) *Style {
	if cell != nil && cell.Style != nil {
		return cell.Style
	}
	if row := g.rows[r]; row != nil && row.Style != nil {
		return row.Style
	}
	if col := g.column(c); col != nil && col.Style != nil && (g.sh.ColumnStylesEnd == 0 || r < g.sh.ColumnStylesEnd) {
		return col.Style
	}
	return &g.doc.Default
}

// visible reports a style that paints on an empty cell: a fill, a border
// or a diagonal, which makes the cell part of the used range as Calc
// counts it.
func visible(st *Style) bool {
	if st == nil {
		return false
	}
	if st.Fill.Color.A > 0 || lined(st) {
		return true
	}
	return (st.DiagonalUp || st.DiagonalDown) && st.Diagonal.Line != LineNone
}

// lined reports a style that draws a border on a side of its cell.
func lined(st *Style) bool {
	if st == nil {
		return false
	}
	for _, b := range st.Border {
		if b.Line != LineNone {
			return true
		}
	}
	return false
}

// usedRange returns the cells a sheet without print areas prints: from A1
// to the last row and column of the cells with a value or a visible style,
// the merges and the cells under its drawings, and on to the last column
// a text overflows into unless the sheet prints on one page of its
// content; false when there are none.
//
// Calc counts a visible style only below the last value of its column, a
// column without one counting its first row as that value
// (ScTable::GetPrintArea, ScAttrArray::GetLastVisibleAttr), and stops at
// a run of columns formatted alike ([grid.attrColumns]), and a merge
// when its first cell holds a value or lies in the range of the cells and
// drawings, empty or not. Excel counts every cell with a visible style
// and every merge. Both count a cell whose file stores an empty string,
// or a formula Calc computes to nothing, as a cell with a value
// ([Cell.EmptyText]).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/cell-value.xlsx, whose D3 text overflows far
//     past its last column, prints 8 pages.
//   - gotenberg/xlsx: budget-single, whose Notes sheet's A2 text
//     overflows, prints a page of column A alone as one page of content.
//   - probe, ods: A1 holding a value and J1 a border, on A4 at seven
//     columns a page, prints one page; with the border in J2, or J3 below
//     a value in A5, two; A1 and J1 with a border and A3 a value, one.
//   - poi/xlsx: 61652.xlsx prints its Model sheet to the filled cells of
//     column AW, past 30 columns formatted alike, on 15 pages;
//     55406_Conditional_formatting_sample.xlsx prints its filled cells to
//     column AL on a second page; 56278.xlsx prints a page for the column
//     of empty strings right of each table; 61034.xlsx prints a blank page
//     for its Sheet1, which holds two merges of empty cells and nothing
//     else.
//   - probe, ods: an empty merge A1:I1 over 30 mm columns, five a page,
//     and A2 holding a value print two pages.
//   - libreoffice/ods: sc/tdf127982.ods prints a second page, blank but
//     for its header and footer, for its column J, whose cells hold an
//     empty paragraph and a formula computing "". Calc prints it as long
//     as those cells hold the formula or the empty paragraph (probe, ods:
//     either alone), and one page when they hold neither, styled or not.
func (g *grid) usedRange(ctx context.Context, single bool) (Range, bool) {
	u := Range{FirstRow: math.MaxInt32, FirstColumn: math.MaxInt32, LastRow: -1, LastColumn: -1}
	add := func(r, c int) {
		u.FirstRow, u.LastRow = min(u.FirstRow, r), max(u.LastRow, r)
		u.FirstColumn, u.LastColumn = min(u.FirstColumn, c), max(u.LastColumn, c)
	}
	excel := g.doc.ExcelRules
	// lastValue holds, under Calc's rules, the last row of each column
	// with a value.
	var lastValue map[int]int
	if !excel {
		lastValue = map[int]int{}
		for _, ri := range g.rowOrder {
			for i := range g.rows[ri].Cells {
				if c := &g.rows[ri].Cells[i]; hasContent(c) || c.EmptyText {
					lastValue[c.Column] = ri
				}
			}
		}
	}
	dataLast, attrLast, recordLast := -1, -1, -1
	for _, ri := range g.rowOrder {
		row := g.rows[ri]
		for i := range row.Cells {
			c := &row.Cells[i]
			if c.Column < 0 || c.Column >= g.colEnd {
				continue
			}
			recordLast = max(recordLast, c.Column)
			switch {
			case hasContent(c) || c.EmptyText:
				dataLast = max(dataLast, c.Column)
				add(ri, c.Column)
			case !visible(c.Style):
			case excel:
				add(ri, c.Column)
			case ri > lastValue[c.Column]:
				attrLast = max(attrLast, c.Column)
				add(ri, 0)
			}
		}
	}
	if attrLast > dataLast {
		u.LastColumn = max(u.LastColumn, g.attrColumns(dataLast, attrLast))
	}
	if excel && recordLast > u.LastColumn && g.paintedRowAbove(u.LastRow) {
		u.LastColumn = recordLast
	}
	for i := range g.sh.Drawings {
		if r, ok := g.drawingCells(ctx, &g.sh.Drawings[i]); ok {
			add(r.FirstRow, r.FirstColumn)
			row, column := r.LastRow, r.LastColumn
			if !excel {
				row, column = g.withinSheet(ctx, &g.sh.Drawings[i], r)
			}
			add(row, column)
		}
	}
	// Calc extends the range over the merges whose first cell lies in it
	// (ScPrintFunc::AdjustPrintArea, ScDocument::ExtendMerge), its first
	// row and column being 0.
	lastRow, lastColumn := u.LastRow, u.LastColumn
	for _, m := range g.mergeRanges {
		if excel || hasContent(g.cell(m.FirstRow, m.FirstColumn)) || m.FirstRow <= lastRow && m.FirstColumn <= lastColumn {
			add(m.LastRow, m.LastColumn)
		}
	}
	if u.LastRow < 0 {
		return Range{}, false
	}
	// Calc prints from A1 to the last used cell (ScTable::GetPrintArea,
	// ScPrintFunc::AdjustPrintArea), then on to the last column the text
	// of a cell reaches into the empty cells right of it
	// (ScDocument::ExtendPrintArea).
	u.FirstRow, u.FirstColumn = 0, 0
	if !single {
		u.LastColumn = g.extendPrint(u.LastColumn, 0, u.LastRow)
	}
	return u, true
}

// paintedRowAbove reports a row at or above last whose format paints its
// cells, a fill or a border, as Excel prints them across the columns of
// the used range: Excel then takes the range to the last cell the sheet
// stores, empty ones with a format included ([grid.usedRange]), the row's
// paint making the pages of those columns hold something.
//
// # Corpus evidence
//
//   - probe, xlsx: x72 and x75, A1 and A7 holding values, print columns J
//     to N on a second page, blank but for row 1's fill, when row 1 has a
//     filled row format and N7 or N9 is an empty cell of a top-aligned
//     format; the empty N7 without the fill, the fill without a cell past
//     A, and the empty A60 under the fill print column A, rows 1 to 7.
//   - poi/xlsx: spreadsheet/FormatConditionTests.xlsx prints its Tests
//     sheet, row 1 filled, values to D and an empty top-aligned H7, on a
//     fourth page of columns E to H, blank but for row 1's fill.
func (g *grid) paintedRowAbove(last int) bool {
	for _, ri := range g.rowOrder {
		if ri <= last && visible(g.rows[ri].Style) {
			return true
		}
	}
	return false
}

// columnsStop is the run of columns formatted alike right of the last
// column with a value at which Calc stops extending the print range over
// formatted cells: 30 columns (SC_COLUMNS_STOP, sc/source/core/data
// table1.cxx).
const columnsStop = 30

// attrColumns returns the last column a sheet prints for its formatted
// cells right of dataLast, the last column with a value, attrLast being
// the last formatted one: attrLast, unless a run of at least columnsStop
// columns formatted alike starts before it, where the range stops, the
// unformatted columns before the run left out too, as Calc's
// ScTable::GetPrintArea compares the columns' visible attributes (fill,
// borders, diagonals).
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf133327.ods, rows filled across 261 columns without a
//     value, prints column A alone.
func (g *grid) attrColumns(dataLast, attrLast int) int {
	// A visible format is known by the number of its key.
	numbers, formats := map[string]int{}, map[*Style]int{}
	format := func(st *Style) int {
		n, ok := formats[st]
		if !ok {
			k := fmt.Sprint(st.Fill.Color, st.Border, st.Diagonal, st.DiagonalUp, st.DiagonalDown)
			if n, ok = numbers[k]; !ok {
				n = len(numbers)
				numbers[k] = n
			}
			formats[st] = n
		}
		return n
	}
	// A column is known by the number of the list of its formatted rows, 0
	// for none: a list is the one before its last row, that row and its
	// format, so that columns formatted alike share theirs.
	type list struct{ before, row, format int }
	lists := map[list]int{}
	columns := make([]int, attrLast-dataLast)
	for _, ri := range g.rowOrder {
		row := g.rows[ri]
		for i := range row.Cells {
			c := &row.Cells[i]
			if c.Column <= dataLast || c.Column > attrLast || hasContent(c) || !visible(c.Style) {
				continue
			}
			at := &columns[c.Column-dataLast-1]
			k := list{*at, ri, format(c.Style)}
			n, ok := lists[k]
			if !ok {
				n = len(lists) + 1
				lists[k] = n
			}
			*at = n
		}
	}
	at := func(c int) int { return columns[c-dataLast-1] }
	for start := dataLast + 1; start < attrLast; {
		end := start
		for end < attrLast && at(start) == at(end+1) {
			end++
		}
		if end+1-start >= columnsStop {
			last := start - 1
			for last > dataLast && at(last) == 0 {
				last--
			}
			return max(last, 0)
		}
		start = end + 1
	}
	return attrLast
}
