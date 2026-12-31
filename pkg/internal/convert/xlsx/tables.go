package xlsx

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// tableColumnCost is what the name of a table's column costs the conversion's
// budget beside its text: its string and its entry in the map it is found by.
const tableColumnCost = 64

// tables reads the sheet's table parts (ECMA-376 Part 1, 18.5.1.2 table):
// a header cell the sheet leaves empty shows its column's name, as
// LibreOffice writes the names of a database range's columns into its
// header row, and the table's style (18.5.1.5 tableStyleInfo) formats its
// cells, as LibreOffice draws a database range's table style.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/TableEmptyHeaders.xlsx prints Column1 and Column2 over
//     header cells its sheet data leaves empty; sc/TableStyleTest.xlsx
//     prints TableStyleMedium2's dark blue header row of white bold text
//     and its light blue banded rows.
func (w *sheetReader) tables(parts *ooxml.Element) error {
	r := w.r
	read := map[string]bool{}
	for _, tp := range parts.Kids() {
		if !tp.Is(nsMain, "tablePart") {
			continue
		}
		id, _ := tp.AttrNS(ooxml.NSR, "id")
		part := r.partOf(w.part, id, ooxml.RelTable, fmt.Sprintf("a table of sheet %q whose part is missing is left out: its cells print without its style", warn.Shown(w.sh.Name)))
		if part == "" || read[part] {
			continue
		}
		read[part] = true
		root, err := r.pkg.ParseXML(r.ctx, part, understood)
		if err != nil {
			if isMalformed(err) {
				r.warn(warn.PartMalformed, warn.Approximated, fmt.Sprintf("table %s does not parse: %v", warn.Shown(part), err))
				continue
			}
			return err
		}
		rg, ok := rangeRef(attr(root, "ref"))
		if !ok {
			r.warn(warn.PartMalformed, warn.Approximated, fmt.Sprintf("table %s names no range of cells", warn.Shown(part)))
			continue
		}
		w.filter(root.Child(nsMain, "autoFilter"))
		name := decodeXString(attr(root, "displayName"))
		if name == "" {
			name = decodeXString(attr(root, "name"))
		}
		r.tableAreas = append(r.tableAreas, tableArea{name: name, sh: w.sh, area: rg, totals: max(intAttr(root, "totalsRowCount", 0), 0)})
		r.doc.Tables = append(r.doc.Tables, w.formulaTable(root, name, rg))
		info := tableInfo{area: rg, header: intAttr(root, "headerRowCount", 1) != 0, total: intAttr(root, "totalsRowCount", 0) > 0}
		if si := root.Child(nsMain, "tableStyleInfo"); si != nil {
			info.firstCol, info.lastCol = boolAttr(si, "showFirstColumn"), boolAttr(si, "showLastColumn")
			info.rowStripes, info.colStripes = boolAttr(si, "showRowStripes"), boolAttr(si, "showColumnStripes")
			if ts := r.tableStyleNamed(attr(si, "name")); ts != nil {
				w.styleTable(ts, info)
			}
		}
		w.tableHeaders(info)
		if !info.header {
			continue
		}
		col := rg.FirstColumn
		for _, c := range root.Child(nsMain, "tableColumns").Kids() {
			if !c.Is(nsMain, "tableColumn") {
				continue
			}
			if col > rg.LastColumn {
				break
			}
			if name := decodeXString(attr(c, "name")); name != "" {
				w.setEmptyText(rg.FirstRow, col, name)
			}
			col++
		}
	}
	return nil
}

// formulaTable returns the table of root for the structured references of the
// formulas (ECMA-376 Part 1, 18.17.2.4), with the names of its columns.
func (w *sheetReader) formulaTable(root *ooxml.Element, name string, rg sheet.Range) sheet.Table {
	t := sheet.Table{
		Name: name, Sheet: w.index, Area: rg,
		Header: intAttr(root, "headerRowCount", 1) != 0, Totals: max(intAttr(root, "totalsRowCount", 0), 0),
	}
	for _, c := range root.Child(nsMain, "tableColumns").Kids() {
		if !c.Is(nsMain, "tableColumn") {
			continue
		}
		column := decodeXString(attr(c, "name"))
		if len(t.Columns) > rg.LastColumn-rg.FirstColumn || !limits.BudgetFrom(w.r.ctx).Take(1, tableColumnCost+int64(len(column)), "table columns") {
			break
		}
		t.Columns = append(t.Columns, column)
	}
	return t
}

// tableHeaders records the cells that head the table of info: its header
// row, heading the columns below it, and, when its style shows the first
// column apart (18.5.1.5 tableStyleInfo showFirstColumn), that column
// below the header row, heading the rows. A table without a header row
// and without a first column heads nothing: its cells stay data cells.
func (w *sheetReader) tableHeaders(info tableInfo) {
	rg := info.area
	first := rg.FirstRow
	if info.header {
		w.sh.Headers = append(w.sh.Headers, sheet.Header{Cells: sheet.Range{FirstRow: first, FirstColumn: rg.FirstColumn, LastRow: first, LastColumn: rg.LastColumn}})
		first++
	}
	if info.firstCol && first <= rg.LastRow {
		w.sh.Headers = append(w.sh.Headers, sheet.Header{Cells: sheet.Range{FirstRow: first, FirstColumn: rg.FirstColumn, LastRow: rg.LastRow, LastColumn: rg.FirstColumn}, Row: true})
	}
}

// row returns the row at index row, added when the sheet lacks it.
func (w *sheetReader) row(row int) *sheet.Row {
	sh := w.sh
	if at, ok := w.rowAt[row]; ok {
		return &sh.Rows[at]
	}
	w.addRows([]sheet.Row{{Index: row}})
	return &sh.Rows[w.rowAt[row]]
}

// setEmptyText gives the cell at row and col the text s when it holds no
// value, adding the cell and the row when the sheet lacks them.
func (w *sheetReader) setEmptyText(row, col int, s string) {
	c := w.cellRef(row, col)
	if c.Value.Kind == sheet.Empty {
		c.Value = sheet.Value{Kind: sheet.Text, Text: s}
	}
}
