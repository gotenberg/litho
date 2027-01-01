package sheet

import (
	"context"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// colX returns the x of column c's left edge from the sheet's origin, in
// printed points ([grid.colWidth]), hidden columns taking no room.
func (g *grid) colX(c int) float64 {
	return g.runningSum(&g.colPrefix, g.colWidth, c, g.colEnd)
}

// rowY returns the y of row r's top edge from the sheet's origin, in
// printed points ([grid.rowHeight]), hidden rows taking no room.
func (g *grid) rowY(r int) float64 {
	return g.runningSum(&g.rowPrefix, g.rowHeight, r, g.rowEnd)
}

// mirrored reports a sheet whose columns run from the right edge of its
// pages, Calc's and Excel's print of a right-to-left sheet (ODF 1.3 Part
// 3, 20.404 style:writing-mode rl-tb on the table; ECMA-376 Part 1,
// 18.3.1.87 sheetView rightToLeft): column A at the right edge of the
// page's area, each cell's text, borders and fill moved with its column,
// the drawings moved with the columns and not turned, the row headings on
// the right; under Calc's rules each cell's text is set right to left
// (the trailing period of a Hebrew cell at its left end, a percentage
// sign at its number's left), under Excel's as the cell's reading order
// says ([pageBuilder.cellRTL]). A drawing whose painted box differs from
// its anchors' box, a turned shape, is placed by its painted box
// mirrored ([mirroredBox]).
//
// # Corpus evidence
//
//   - litho/xlsx: rtl_sheet prints column A of both its sheets at the
//     right margin, columns B and C to its left, within a point of where
//     litho puts them; the header's centre stays centred.
//   - probe, xlsx: x22-rtl-sheet-print, printed by Excel: the bands of
//     columns from the right, the row headings right of every page, a
//     rectangle anchored in B3 to C6 and one 10 pixels into E10 mirrored
//     with their columns, the left and right sections of the header and
//     footer where a left-to-right sheet prints them.
//   - litho/ods: rtl-sheet prints its four columns from the right margin,
//     column A rightmost, numbers right-aligned in their cells, and
//     "סעיף א." with its period at the left.
//   - libreoffice/ods: sc/tdf137081_RTL_page_anchored.ods prints the label
//     of its dimension line at the area's width less the line's offset,
//     1.3 points from where litho puts it; its rotated polyline lies 17
//     points further left, and its third shape, in column G, is not
//     printed ([grid.holdsValue]).
//   - libreoffice/ods: sc/tdf137082_RTL_cell_anchored.ods stores its two
//     cell-anchored shapes 12.22 and 2.2 mm from the sheet's origin
//     though they are anchored in columns C and G, and prints the one of
//     column C with the box it paints mirrored, within 4 points of where
//     litho puts it.
func (g *grid) mirrored() bool {
	return g.sh.RightToLeft
}

// layoutColX returns the x of column c's left edge from the sheet's
// origin on the sum of the layout widths ([grid.layoutColWidth]), the
// coordinates drawings take: Calc keeps a drawing in 1/100 mm on the
// sheet, and places the drawing layer of a page at the twips of the
// columns and rows before the page's first, converted whole
// (ScPrintFunc::LocateArea, sc/source/ui/view/printfun.cxx), where the
// cells add up truncated widths and heights ([calcPrinted]).
func (g *grid) layoutColX(c int) float64 {
	if g.doc.ExcelRules {
		return g.colX(c)
	}
	return g.runningSum(&g.layoutColPrefix, g.layoutColWidth, c, g.colEnd)
}

// layoutRowY is [grid.layoutColX] for row r's top edge.
func (g *grid) layoutRowY(r int) float64 {
	if g.doc.ExcelRules {
		return g.rowY(r)
	}
	return g.runningSum(&g.layoutRowPrefix, g.layoutRowHeight, r, g.rowEnd)
}

// freeze fills the running sums the pages of the sheet read, to the end of
// row and col and of every merge, and stops their growth, for goroutines that
// read the grid at once. It goes no further: a workbook may hold a sheet of
// one cell many thousand times.
func (g *grid) freeze(row, col int) {
	for _, m := range g.mergeRanges {
		row, col = max(row, m.LastRow), max(col, m.LastColumn)
	}
	g.colX(col + 1)
	g.layoutColX(col + 1)
	g.rowY(row + 1)
	g.layoutRowY(row + 1)
	g.frozen = true
}

// freezeGrids freezes the grid of every sheet pages print, to the last row
// and column they show, once the cells of its drawings are found.
func freezeGrids(ctx context.Context, pages []*pagePlan) {
	last := map[*grid][2]int{}
	for _, p := range pages {
		if p.notes == nil {
			l := last[p.sp.g]
			last[p.sp.g] = [2]int{max(l[0], p.rows.last), max(l[1], p.cols.last)}
		}
	}
	for g, l := range last {
		g.drawn(ctx)
		g.freeze(l[0], l[1])
	}
}

// sumCost is what one row or column costs the conversion's budget in the
// running sums. A drawing at the end of a sheet takes those of every row before
// it, though the file stores none, and a workbook may hold any number of such
// sheets. Those of as many rows as the file stores and freeSums more cost less
// than the sheet itself.
const (
	sumCost  = 8
	freeSums = 256
)

// runningSum returns the running sum of size over the rows or the columns
// before r, end at most, extending *prefix up to it: a sheet holds the sums of
// the columns it reaches, not of all a sheet may have, so a workbook of many
// small sheets holds a few sums each. Once the grid is frozen the sums past the
// running ones are taken aside.
func (g *grid) runningSum(prefix *[]float64, size func(int) float64, r, end int) float64 {
	r = min(max(r, 0), end)
	p := *prefix
	if r < len(p) {
		return p[r]
	}
	if g.frozen {
		n := len(p)
		if n == 0 {
			n, p = 1, []float64{0}
		}
		sum := p[n-1]
		for ; n <= r; n++ {
			sum += size(n - 1)
		}
		return sum
	}
	if !limits.BudgetFrom(g.ctx).Take(int64(max(r+1-max(len(p), len(g.rows)+freeSums), 0)), sumCost, "row positions") {
		return 0 // the refusal stops the conversion
	}
	// One allocation reaches a far row: append's growth would copy the
	// sums once per doubling on the way.
	p = slices.Grow(p, r+1-len(p))
	for len(p) <= r {
		n := len(p)
		if n == 0 {
			p = append(p, 0)
			continue
		}
		p = append(p, p[n-1]+size(n-1))
	}
	*prefix = p
	return p[r]
}

// spanAt returns the row or the column whose span holds v, a distance from the
// sheet's origin in layout coordinates, by the running sums p.
func spanAt(p []float64, v float64) int {
	i := sort.SearchFloat64s(p, v)
	if i > 0 && (i >= len(p) || p[i] > v) {
		i--
	}
	return i
}

// colAt returns the column whose span holds x, from the sheet's origin in
// layout coordinates ([grid.layoutColX]).
func (g *grid) colAt(x float64) int {
	g.layoutColX(maxColumns)
	p := g.layoutColPrefix
	if g.doc.ExcelRules {
		p = g.colPrefix
	}
	return min(spanAt(p, x), maxColumns-1)
}

// rowAt returns the row whose span holds y, from the sheet's origin in
// layout coordinates ([grid.layoutRowY]), or the last of the sheet.
func (g *grid) rowAt(y float64) int {
	// The sums double until they pass y, for a cost that follows the row.
	for n := 64; g.layoutRowY(n) <= y && n < maxRows; {
		n = min(2*n, maxRows)
	}
	p := g.layoutRowPrefix
	if g.doc.ExcelRules {
		p = g.rowPrefix
	}
	return min(spanAt(p, y), maxRows-1)
}

// anchorPoint returns the sheet position of an anchor: its cell's corner
// plus the offset, the offset bounded by the cell unless unbounded, as
// Calc places a drawing anchored in a cell.
func (g *grid) anchorPoint(a Anchor, unbounded bool) (float64, float64) {
	r := min(max(a.Row, 0), maxRows-1)
	c := min(max(a.Column, 0), maxColumns-1)
	dx, dy := min(max(a.DX, -maxSide), maxSide), min(max(a.DY, -maxSide), maxSide)
	if !unbounded {
		dx, dy = min(max(dx, 0), g.layoutColWidth(c)), min(max(dy, 0), g.layoutRowHeight(r))
	}
	return max(g.layoutColX(c)+dx, 0), max(g.layoutRowY(r)+dy, 0)
}

// drawingRect returns a drawing's box on the sheet, in points from the
// sheet's origin in layout coordinates ([grid.layoutColX]).
func (g *grid) drawingRect(d *Drawing) typeset.Rect {
	if d.Absolute {
		return typeset.Rect{X: max(d.X, 0), Y: max(d.Y, 0), Width: clampSide(d.Width), Height: clampSide(d.Height)}
	}
	x, y := g.anchorPoint(d.From, d.Unbounded)
	if d.To != nil {
		x2, y2 := g.anchorPoint(*d.To, d.Unbounded)
		return typeset.Rect{X: x, Y: y, Width: max(x2-x, 0), Height: max(y2-y, 0)}
	}
	return typeset.Rect{X: x, Y: y, Width: clampSide(d.Width), Height: clampSide(d.Height)}
}

// clampSide returns v within [0, maxSide], 0 for a value that is not a
// number.
func clampSide(v float64) float64 {
	if !numeric.Positive(v) {
		return 0
	}
	return min(v, maxSide)
}

// drawingCells returns the cells a drawing's box covers, its painted box
// when it has one (Drawing.Painted, Drawing.Reach, [grid.paintedBox]), as
// Calc extends the print range to a drawing's bounding box
// (ScDrawLayer::GetPrintArea) and Excel to what a drawing paints past its
// anchors; false for an empty box. Under Excel's rules the box covers the
// cell its bottom-right corner touches too, at that cell's top or left
// edge: Excel extends a sheet's print range to a drawing's end cell even
// when the drawing stops at its edge. A drawing that fills its cell (Drawing.InCell) covers
// that cell alone.
//
// # Corpus evidence
//
//   - litho/xlsx: charts_bar_column, fitted to one landscape page, with
//     charts ending at the left edge of column T and the top of row 45,
//     prints at 66%, the zoom that fits columns A to T: A to S fit at 70%.
//   - litho/xlsx: sparklines, fitted to one landscape Letter page with
//     sparklines in its last column P, prints at 95%, the zoom that fits
//     columns A to P (690.24 of 721.92 points): A to Q fit at 89%.
//   - libreoffice/ods: sc/tdf119191_FitToCellSize.ods, a chevron anchored
//     from D5 to F14 and turned so it paints within columns B to D,
//     prints columns A to E on one A4 page: column F, which its anchors
//     reach, would take a second.
//   - probe, xlsx: x61a-painted-extent, seven sheets of one rectangle
//     anchored about 5 points above a page break, prints a second page
//     holding what the rectangle paints past the break when it is turned
//     30 or 60 degrees, under an isometric camera, over a 40-point hard
//     shadow or inside a 24-point outline, and when turned 30 degrees
//     beside a column break (14 pages): the second page shows 3.5 to
//     35.2 points of it, as far as the geometry reaches.
//   - probe, xlsx: x62a-painted-extent-rest's fitwidth, values A2:L40
//     fitted to one A4 page across and a rectangle turned 30 degrees
//     whose corners reach 16.6 points into M, prints columns 37.68 points
//     apart: the zoom that fits A to M, the cell holding the corner, not
//     A to L (about 40.8) nor A to the corner (about 39.8).
func (g *grid) drawingCells(ctx context.Context, d *Drawing) (Range, bool) {
	rc := g.drawingRect(d)
	if rc.Width <= 0 && rc.Height <= 0 {
		return Range{}, false
	}
	if d.InCell && !d.Absolute {
		r, c := min(max(d.From.Row, 0), maxRows-1), min(max(d.From.Column, 0), maxColumns-1)
		return Range{FirstRow: r, LastRow: r, FirstColumn: c, LastColumn: c}, true
	}
	p, painted := g.paintedBox(ctx, d, rc)
	if painted {
		rc = p
	}
	return g.boxCells(rc), true
}

// drawn returns the cells of each drawing of the sheet ([grid.drawingParts]),
// found once the rows have their heights and before the grid is frozen, and
// kept: every page asks which drawings reach it.
func (g *grid) drawn(ctx context.Context) [][]Range {
	if g.drawnParts == nil && len(g.sh.Drawings) > 0 {
		g.drawnParts = make([][]Range, len(g.sh.Drawings))
		for i := range g.sh.Drawings {
			g.drawnParts[i] = g.drawingParts(ctx, &g.sh.Drawings[i])
		}
	}
	return g.drawnParts
}

// reaches reports a drawing of cells parts that may show in one of regs: it
// covers a cell of it or one beside it, its edge a rounding away.
func reaches(parts []Range, regs []*region) bool {
	for _, r := range parts {
		for _, rg := range regs {
			if r.FirstRow <= rg.rows.last+1 && r.LastRow >= rg.rows.first-1 && r.FirstColumn <= rg.cols.last+1 && r.LastColumn >= rg.cols.first-1 {
				return true
			}
		}
	}
	return false
}

// drawingParts returns, for each box a drawing reaches, the cells it covers
// ([Drawing.Reach]), as [grid.drawingCells] returns those of their union:
// a page prints the drawing where one of them reaches it. Calc counts the union
// alone.
//
// # Corpus evidence
//
//   - probe, ods: a rectangle over a row break, 2 cm wide, its label on one
//     line over two column breaks, prints six pages, three of them below the
//     break, two of these blank; an arc whose line end alone passes a row
//     break and whose curve alone passes a column break prints four, the last
//     one blank. On a right-to-left sheet Calc leaves out the last of the
//     four though the line end lies on it; it is printed here.
//   - probe, xlsx: x63a-painted-extent-bounds's textwide, an unfilled
//     borderless text box B12:H16 whose 14 one-word lines run in column B
//     past a row break after row 19, with a column break after E, prints
//     three pages: the page below the break and right of the column break
//     holds neither the box nor its lines, and does not print.
func (g *grid) drawingParts(ctx context.Context, d *Drawing) []Range {
	all, ok := g.drawingCells(ctx, d)
	if !ok {
		return nil
	}
	parts := g.reachedParts(d)
	if len(parts) < 2 || !g.doc.ExcelRules {
		return []Range{all}
	}
	out := make([]Range, 0, len(parts))
	for _, p := range parts {
		out = append(out, g.boxCells(p))
	}
	return out
}

// boxCells returns the cells a drawing's box rc covers ([grid.drawingCells]).
func (g *grid) boxCells(rc typeset.Rect) Range {
	r := Range{FirstRow: g.rowAt(rc.Y), FirstColumn: g.colAt(rc.X)}
	end := -1e-6
	if g.doc.ExcelRules {
		end = 1e-6
	}
	r.LastRow = g.rowAt(rc.Y + rc.Height + end)
	r.LastColumn = g.colAt(rc.X + rc.Width + end)
	r.LastRow = max(r.LastRow, r.FirstRow)
	r.LastColumn = max(r.LastColumn, r.FirstColumn)
	return r
}

// withinSheet returns the last row and column Calc extends the print range to
// for a drawing d of cells r ([grid.drawingCells]): those of r, but the first
// one along an axis the drawing runs past the end of the sheet on.
//
// # Corpus evidence
//
//   - probe, ods: on pages of 20 by 20 cm without margins, a line whose end is
//     360 m long prints 2,278 pages across, and one page when the end is 400 m
//     long, past the last column; one 600 m long down the rows prints 2,508.
//     A line whose end runs 447 m across and 224 m down prints the 935 pages
//     down and none across; one past the last row and the last column prints
//     one page.
func (g *grid) withinSheet(ctx context.Context, d *Drawing, r Range) (row, column int) {
	rc := g.drawingRect(d)
	if p, ok := g.paintedBox(ctx, d, rc); ok {
		rc = p
	}
	row, column = r.LastRow, r.LastColumn
	if row == maxRows-1 && rc.Y+rc.Height > g.layoutRowY(maxRows) {
		row = r.FirstRow
	}
	if column == maxColumns-1 && rc.X+rc.Width > g.layoutColX(maxColumns) {
		column = r.FirstColumn
	}
	return row, column
}

// paintedBox returns the box a drawing whose anchors' box is rc paints
// on the sheet, in layout coordinates, where it differs from rc: the
// union of the boxes its Reach returns for rc under ctx, kept from the
// last call for the same rc with the boxes ([grid.reachedParts]), or its
// Painted box from the point From places. False for a drawing that
// paints within rc.
func (g *grid) paintedBox(ctx context.Context, d *Drawing, rc typeset.Rect) (typeset.Rect, bool) {
	switch {
	case d.Reach != nil:
	case d.Painted != nil && !d.Absolute && numeric.Finite(d.Painted.X) && numeric.Finite(d.Painted.Y):
		p := d.Painted
		dx, dy := min(max(p.X, -maxSide), maxSide), min(max(p.Y, -maxSide), maxSide)
		return typeset.Rect{X: max(rc.X+dx, 0), Y: max(rc.Y+dy, 0), Width: clampSide(p.Width), Height: clampSide(p.Height)}, true
	default:
		return typeset.Rect{}, false
	}
	if m, ok := g.reached[d]; ok && m.box == rc {
		return m.out, len(m.parts) > 0
	}
	var parts []typeset.Rect
	var out typeset.Rect
	if ctx.Err() != nil {
		return typeset.Rect{}, false // no further drawing is measured, and the pages report why
	}
	// The boxes are all that stays of what Reach lays out.
	var drawn limits.Drawn
	defer drawn.Release(limits.BudgetFrom(ctx))
	for _, p := range d.Reach(limits.WithDrawn(ctx, &drawn), rc) {
		if g.mirrored() {
			p = mirror(d, rc, p)
		}
		if !numeric.Finite(p.X+p.Width) || !numeric.Finite(p.Y+p.Height) {
			parts = nil
			break
		}
		x, y := max(p.X, 0), max(p.Y, 0)
		p = typeset.Rect{X: x, Y: y, Width: max(p.X+p.Width-x, 0), Height: max(p.Y+p.Height-y, 0)}
		if len(parts) == 0 {
			out = p
		} else {
			out = out.Union(p)
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		out = typeset.Rect{}
	}
	if g.reached == nil {
		g.reached = map[*Drawing]reachedBox{}
	}
	g.reached[d] = reachedBox{box: rc, out: out, parts: parts}
	return out, len(parts) > 0
}

// mirroredBox returns the left edge and the width of the box a right-to-left
// sheet mirrors for a drawing whose anchors' box is rc: its Painted box, else
// rc ([grid.mirrored]).
func mirroredBox(d *Drawing, rc typeset.Rect) (left, width float64) {
	if p := d.Painted; p != nil && !d.Absolute && numeric.Finite(p.X) {
		return rc.X + p.X, clampSide(p.Width)
	}
	return rc.X, rc.Width
}

// mirror returns where the box p, painted beside a drawing whose anchors' box
// is rc, lies on a right-to-left sheet: the drawing is moved and not turned,
// so what it paints past its left side lies over the columns past its right
// side.
func mirror(d *Drawing, rc, p typeset.Rect) typeset.Rect {
	left, width := mirroredBox(d, rc)
	p.X = float64(2*left) + width - p.X - p.Width
	return p
}

// reachedParts returns the boxes the last [grid.paintedBox] of a drawing
// kept from its Reach, nil when it kept none.
func (g *grid) reachedParts(d *Drawing) []typeset.Rect {
	return g.reached[d].parts
}

// reachedBox is what a drawing's Reach returned for its anchors' box:
// its boxes and their union.
type reachedBox struct {
	box, out typeset.Rect
	parts    []typeset.Rect
}
