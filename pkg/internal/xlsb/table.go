package xlsb

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// table is a table of the workbook as the formulas name it: its name and those
// of its columns.
type table struct {
	name    string
	columns []tableColumn
}

// tableColumn is the name of a column of a table, and whether white space
// begins or ends it.
type tableColumn struct {
	name   string
	spaced bool
}

// table reads the record that begins a table part ([MS-XLSB] 2.4.100
// BrtBeginList).
func (p *part) table(f *fields) {
	const (
		listType = 4
		// The flags, the formats of the rows and the connection.
		beforeNames = 4 + 6*4 + 4
	)
	corner := fields{b: f.b}
	top, bottom, left, right := corner.u32(), corner.u32(), corner.u32(), corner.u32()
	area := f.area()
	f.skip(listType)
	id, header, totals := f.u32(), f.u32(), f.u32()
	f.skip(beforeNames)
	name, named := f.text()
	shown, visible := f.text()
	if !p.holds(f, "a table") || !p.agrees(id > 0 && visible && header <= 1 && totals <= 1, "a table") ||
		!p.agrees(left <= right && top <= bottom && uint64(bottom-top) >= uint64(header+totals), "the range of a table") {
		return
	}
	p.tableColumns = right - left + 1
	p.num("id", id)
	if named {
		p.set("name", name)
	}
	p.set("displayName", shown)
	p.set("ref", area)
	if header == 0 {
		p.set("headerRowCount", "0")
	}
	if totals != 0 {
		p.num("totalsRowCount", totals)
	}
}

// tableRecord reads a record of a table part ([MS-XLSB] 2.1.7.51). The
// formulas of a column are not read, as the reader of a workbook takes each
// from the cells that hold it.
func (p *part) tableRecord(typ recordType, f *fields) {
	switch typ {
	case brtBeginAFilter, brtBeginFilterColumn:
		p.filter(typ, f)
	case brtTableStyleClient:
		p.tableStyleInfo(f)
	case brtBeginListCols:
		p.list("tableColumns", brtEndListCols, f)
		p.agrees(p.open[len(p.open)-1].says == int64(p.tableColumns), "the columns of a table")
	case brtBeginListCol: // [MS-XLSB] 2.4.101
		// The function and the formats of the column, and its query field.
		const beforeNames = 5 * 4
		id := f.u32()
		f.skip(beforeNames)
		f.wide()
		caption, _ := f.text()
		if !p.in("tableColumns") || !p.holds(f, "a column of a table") {
			return
		}
		p.begin("tableColumn", noEnd)
		p.num("id", id)
		p.set("name", caption)
		p.end()
	}
}

// tableStyleInfo reads the style of a table and the parts of it that show
// ([MS-XLSB] 2.4.849 BrtTableStyleClient; ECMA-376 Part 1, 18.5.1.5
// tableStyleInfo). A table without a style has the record too, without the
// name.
func (p *part) tableStyleInfo(f *fields) {
	const (
		firstColumn = 1 << iota
		lastColumn
		rowStripes
		columnStripes
	)
	flags := f.u16()
	name, named := f.text()
	if !p.holds(f, "the style of a table") || !p.leafOfRoot() {
		return
	}
	p.begin("tableStyleInfo", noEnd)
	if named {
		p.set("name", name)
	}
	p.flag("showFirstColumn", flags&firstColumn != 0)
	p.flag("showLastColumn", flags&lastColumn != 0)
	p.flag("showRowStripes", flags&rowStripes != 0)
	p.flag("showColumnStripes", flags&columnStripes != 0)
	p.end()
}

// filter reads a record of the filter of a sheet or of a table. Of a column
// whose cells it chooses by, only the place is read: the rows say which of them
// the filter hides, as they do in an .xlsx.
func (p *part) filter(typ recordType, f *fields) {
	switch typ {
	case brtBeginAFilter: // [MS-XLSB] 2.4.8
		if area := f.area(); !f.short {
			p.section("autoFilter", brtEndAFilter)
			p.set("ref", area)
		}
	case brtBeginFilterColumn: // [MS-XLSB] 2.4.84
		if column := f.u32(); !f.short && p.in("autoFilter") {
			p.begin("filterColumn", brtEndFilterColumn)
			p.num("colId", column)
		}
	}
}

// addTable keeps the table whose part has the root root, for the formulas to
// name it. The budget holds the charge of the part's tree until the conversion
// ends ([ooxml.Package.ParseXML]), which is more than what is kept of it.
func (p *part) addTable(root *ooxml.Element) {
	if !root.Is(ooxml.NSSpreadsheet, "table") {
		return
	}
	number, _ := root.Attr("id")
	id, err := intconv.Atoi(number)
	name, _ := root.Attr("displayName")
	if err != nil || id < 0 || int64(id) > int64(^uint32(0)) || name == "" {
		return
	}
	t := table{name: name}
	for _, c := range root.Child(ooxml.NSSpreadsheet, "tableColumns").Kids() {
		column, _ := c.Attr("name")
		t.columns = append(t.columns, tableColumn{column, strings.TrimSpace(column) != column})
	}
	p.w.tables[uint32(id)] = t //nolint:gosec // fits: checked above
}

// The rows of a table a formula names, by their bits ([MS-XLSB] 2.5.98.73
// PtgRowType), in the order Excel writes them (ECMA-376 Part 1, 18.17.2.4).
var tableRows = [...]struct {
	bit  uint16
	name string
}{
	{0x01, "#All"},
	{0x02, "#Headers"},
	{0x04, "#Data"},
	{0x08, "#Totals"},
	{0x10, "#This Row"},
}

// sayTable writes the part of a table whose fields f begins with ([MS-XLSB]
// 2.5.98.52 PtgList), false for a table of another workbook, which no .xlsx is
// known to name, and for one this workbook does not hold.
//
// # Corpus evidence
//
//   - poi/xlsx, libreoffice/xlsx, openxmlsdk/xlsx: workbooks saved by Excel hold
//     Gender_lookup[], TableName[#All], Table1[Age],
//     Table1[[#This Row],['# Athletes]] and Table1[[#This Row],[Hotel]:[Misc]].
//   - libreoffice/xlsx: tdf162093.xlsx holds myData[#Data], which names the rows
//     of data that myData[] implies, as DATA2 does beside DATA.
//   - openxmlsdk/xlsx: PayrollCalculator_TP10193213.xltx, saved by Excel, gives
//     brackets of its own to a column whose name ends with a space:
//     [[Taxes and Deductions ]].
func (x *formula) sayTable(f *fields) bool {
	const (
		columnsMask = 0x03
		rowsShift   = 2
		rowsMask    = 0x1F
		innerSpace  = 1 << 7
		commaSpace  = 1 << 8
		invalid     = 1 << 12
		otherBook   = 1 << 13
	)
	f.skip(2)
	flags, id := f.u16(), f.u32()
	first, last := int(f.u16()), int(f.u16())
	switch {
	case flags&invalid != 0:
		x.say(deletedCells)
		return true
	case flags&otherBook != 0:
		return false
	}
	t, ok := x.p.sheetTables()[id]
	if !ok {
		return false
	}
	var parts []string
	rows := flags >> rowsShift & rowsMask
	switch rows {
	case 0:
	case 0x01, 0x02, 0x04, 0x06, 0x08, 0x0C, 0x10:
		for _, r := range tableRows {
			if rows&r.bit != 0 {
				parts = append(parts, r.name)
			}
		}
	default:
		return false
	}
	columns := flags & columnsMask
	if columns == 1 {
		last = first
	}
	if columns == columnsMask || columns != 0 && (first > last || last >= len(t.columns)) {
		return false
	}
	x.say(t.name)
	x.say("[")
	defer x.say("]")
	if len(parts)+int(columns) < 2 && (columns == 0 || !t.columns[first].spaced) {
		// One part stands without brackets of its own, and none is the rows
		// of data.
		for _, name := range parts {
			x.say(name)
		}
		if columns == 1 {
			x.sayColumnName(t.columns[first].name)
		}
		return true
	}
	if flags&innerSpace != 0 {
		x.say(" ")
		defer x.say(" ")
	}
	comma := ","
	if flags&commaSpace != 0 {
		comma = ", "
	}
	for i, name := range parts {
		if i > 0 {
			x.say(comma)
		}
		x.say("[" + name + "]")
	}
	if columns == 0 {
		return true
	}
	if len(parts) > 0 {
		x.say(comma)
	}
	x.say("[")
	x.sayColumnName(t.columns[first].name)
	if columns == 2 {
		x.say("]:[")
		x.sayColumnName(t.columns[last].name)
	}
	x.say("]")
	return true
}

// sayColumnName writes the name of a column of a table, an apostrophe before
// what would end or change it (ECMA-376 Part 1, 18.17.2.4).
func (x *formula) sayColumnName(name string) {
	name, _ = x.room(name)
	x.say(columnEscaper.Replace(name))
}

var columnEscaper = strings.NewReplacer("[", "'[", "]", "']", "#", "'#", "'", "''")
