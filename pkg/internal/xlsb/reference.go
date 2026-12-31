package xlsb

import (
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// The size of a sheet of Excel ([MS-XLSB] 2.2.1), each a power of two.
const (
	sheetRows    = 1 << 20
	sheetColumns = 1 << 14
)

// cell is a cell of a formula: its row, and its column with what is relative
// ([MS-XLSB] 2.5.98.91 RgceLoc and 2.5.98.92 RgceLocRel).
type cell struct {
	row    uint32
	column uint16
}

// The fields of a column ([MS-XLSB] 2.5.26 ColRelShort).
const (
	columnMask     = sheetColumns - 1
	relativeColumn = 1 << 14
	relativeRow    = 1 << 15
)

// cell reads the fields of a cell.
func (f *fields) cell() cell { return cell{f.u32(), f.u16()} }

// cells reads the fields of an area ([MS-XLSB] 2.5.98.89 RgceArea).
func (f *fields) cells() (first, last cell) {
	first.row, last.row = f.u32(), f.u32()
	first.column, last.column = f.u16(), f.u16()
	return first, last
}

// place returns the row and the column of c, and false when no sheet has
// them. With offsets, the relative ones count from the cell of the formula,
// and on from the other edge of the sheet past one ([MS-XLSB] 2.5.98.92).
func (x *formula) place(c cell, offsets bool) (row, column uint32, ok bool) {
	row, column = c.row, uint32(c.column&columnMask)
	if offsets && c.column&relativeRow != 0 {
		row = (x.at.row + row) % sheetRows
	}
	if offsets && c.column&relativeColumn != 0 {
		column = (x.at.col + column) % sheetColumns
	}
	return row, column, row < sheetRows
}

// sayRow and sayColumn write the row and the column of a cell, a $ before one
// that is not relative.
func (x *formula) sayRow(row uint32, c cell) {
	if c.column&relativeRow == 0 {
		x.say("$")
	}
	x.say(strconv.FormatUint(uint64(row)+1, 10))
}

func (x *formula) sayColumn(column uint32, c cell) {
	if c.column&relativeColumn == 0 {
		x.say("$")
	}
	x.say(sheet.ColumnName(intconv.Clamp(column)))
}

// sayCell writes the cell c, false for one no sheet has.
func (x *formula) sayCell(c cell, offsets bool) bool {
	row, column, ok := x.place(c, offsets)
	x.sayColumn(column, c)
	x.sayRow(row, c)
	return ok
}

// sayArea writes the area whose fields f begins with, false for one no sheet
// has. One of every row is written as its columns, and one of every column as
// its rows, as Excel does.
func (x *formula) sayArea(f *fields, offsets bool) bool {
	first, last := f.cells()
	row1, column1, ok1 := x.place(first, offsets)
	row2, column2, ok2 := x.place(last, offsets)
	switch {
	case column1 == 0 && column2 == sheetColumns-1:
		x.sayRow(row1, first)
		x.say(":")
		x.sayRow(row2, last)
	case row1 == 0 && row2 == sheetRows-1:
		x.sayColumn(column1, first)
		x.say(":")
		x.sayColumn(column2, last)
	default:
		x.sayColumn(column1, first)
		x.sayRow(row1, first)
		x.say(":")
		x.sayColumn(column2, last)
		x.sayRow(row2, last)
	}
	return ok1 && ok2
}

// writeNamed writes the operand of the token t that names a sheet, a defined
// name or a table, false for one the workbook does not hold.
func (x *formula) writeNamed(t uint8, f *fields) bool {
	switch t {
	case ptgName:
		return x.sayName(f.u32())
	case ptgNameX:
		return x.sayExternalName(f.u16(), f.u32())
	case ptgExtended:
		f.skip(1)
		return x.sayTable(f)
	}
	sheets, ok := x.p.sheetsOf(f.u16())
	if !ok {
		return false
	}
	if sheets.deleted {
		x.say(deletedCells)
		return true
	}
	x.saySheets(sheets)
	switch t {
	case ptgRef3d:
		return x.sayCell(f.cell(), x.at.name)
	case ptgArea3d:
		return x.sayArea(f, x.at.name)
	}
	x.say(deletedCells)
	return true
}
