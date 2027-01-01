package xlsb

import (
	"math"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// sheetState is what the records of a sheet leave to those after them.
type sheetState struct {
	// defaultHeight is the height of a row of the sheet in twips, -1 before
	// the sheet says it.
	defaultHeight int
	// row and col are the last row and the column after its last cell, from 0.
	row, col uint32
	// rowsEl and rowEl are the element of the rows and that of the last one,
	// nil before the first.
	rowsEl, rowEl *ooxml.Element
	// cellMeta and valueMeta are the metadata of the next cell, 0 for none.
	cellMeta, valueMeta uint32
	// formulaEl is the formula of the last cell, formulaAt, nil for none, and
	// shared what the other cells that name one have in its place, nil for
	// nothing, by the cell that holds it.
	formulaEl *ooxml.Element
	formulaAt cellPlace
	shared    map[cellPlace]*ooxml.Element
	// groups counts the shared formulas.
	groups uint32
	// style is the last style a cell or a row named, and styleText its
	// number in decimal: a run of cells of one style shares it.
	style     uint32
	styleText string
	ruleState
	// damagedGroup says that the record of the group of sparklines open does
	// not hold together.
	damagedGroup bool
	// customViews is the record that ends the custom views being read, 0
	// outside them: their records are those of the sheet.
	customViews recordType
}

// sheet reads a record of a worksheet, a chart sheet, a dialog sheet or a
// macro sheet part ([MS-XLSB] 2.1.7.62, 2.1.7.7, 2.1.7.20 and 2.1.7.32), which
// begin and end alike.
func (p *part) sheet(typ recordType, f *fields) {
	switch {
	case p.customViews != 0:
		if typ == p.customViews {
			p.customViews = 0
		}
		return
	case typ == brtRowHdr:
		p.rowHeader(f)
		return
	case typ <= brtFmlaError, typ == brtCellRString:
		if p.inRow() {
			p.cell(typ, f, f.u32())
		}
		return
	case typ >= shortCells && typ <= shortCellsEnd:
		if p.inRow() {
			p.cell(typ-shortCells+brtCellBlank, f, p.col)
		}
		return
	case typ == brtCellMeta:
		p.cellMeta = f.u32() // [MS-XLSB] 2.4.325 BrtCellMeta
		return
	case typ == brtValueMeta:
		p.valueMeta = f.u32() // [MS-XLSB] 2.4.860 BrtValueMeta
		return
	}
	switch typ {
	case brtArrFmla:
		p.arrayFormula(f)
	case brtShrFmla:
		p.sharedFormula(f)
	case brtTable:
		p.dataTable(f)
	case brtBeginUserShViews:
		p.customViews = brtEndUserShViews
	case brtBeginUserCsViews:
		p.customViews = brtEndUserCsViews
	case brtBeginSheetData:
		p.endTo(1)
		p.inRows()
	case brtBeginMergeCells:
		p.section("mergeCells", brtEndMergeCells)
	case brtMergeCell:
		p.mergeCell(f)
	case brtHLink:
		p.hyperlink(f)
	case brtBeginAFilter, brtBeginFilterColumn:
		p.filter(typ, f)
	case brtBeginConditionalFormatting, brtBeginCFRule, brtBeginColorScale, brtBeginDatabar, brtBeginIconSet, brtCFVO, brtColor:
		p.conditionalFormats(typ, f)
	default:
		p.sheetSetup(typ, f)
	}
}

// sheetSetup reads a record of a sheet that holds none of its content.
func (p *part) sheetSetup(typ recordType, f *fields) {
	switch typ {
	case brtWsProp:
		p.sheetProperties(f)
	case brtBeginCsViews, brtCsProp, brtCsPageSetup:
		// The records that begin a chart sheet are those of a worksheet.
		p.open[0].el.Local = "chartsheet"
		switch typ {
		case brtBeginCsViews:
			p.section("sheetViews", brtEndCsViews)
		case brtCsPageSetup:
			p.chartsheetPageSetup(f)
		}
	case brtBeginCsView: // [MS-XLSB] 2.4.38
		if p.in("sheetViews") {
			p.begin("sheetView", noEnd)
			p.set("workbookViewId", "0")
			p.end()
		}
	case brtBeginWsViews:
		p.section("sheetViews", brtEndWsViews)
	case brtBeginWsView:
		p.sheetView(f)
	case brtWsFmtInfo:
		p.sheetFormat(f)
	case brtBeginColInfos:
		// A sheet may list its columns in several groups, which an .xlsx
		// writes as one.
		if !p.in("cols") {
			p.section("cols", noEnd)
		}
	case brtColInfo:
		p.columns(f)
	case brtPrintOptions:
		p.printOptions(f)
	case brtMargins:
		p.margins(f)
	case brtPageSetup:
		p.pageSetup(f)
	case brtBeginHeaderFooter:
		p.headerFooter(f)
	case brtBeginRwBrk:
		p.section("rowBreaks", brtEndRwBrk)
	case brtBeginColBrk:
		p.section("colBreaks", brtEndColBrk)
	case brtBrk:
		p.pageBreak(f)
	case brtDrawing:
		p.related("drawing", f)
	case brtLegacyDrawing:
		p.related("legacyDrawing", f)
	case brtLegacyDrawingHF:
		p.related("legacyDrawingHF", f)
	case brtBkHim:
		p.related("picture", f)
	case brtBeginListParts:
		p.section("tableParts", brtEndListParts)
	case brtListPart: // [MS-XLSB] 2.4.707
		if id, ok := f.text(); p.holds(f, "a table of a sheet") && ok && p.in("tableParts") {
			p.begin("tablePart", noEnd)
			p.relation(id, true)
			p.end()
		}
	}
}

// inRows makes the element of the rows the last one open, and reports whether
// it is. A sheet has one, wherever its rows stand: a row after a record that
// began another element is one of them all the same, and so is one no record
// says the rows begin before. Amid an element that is still to end, a row fails
// the part, as what comes after it would be lost to that element.
func (p *part) inRows() bool {
	switch {
	case p.in("sheetData"):
	case !p.agrees(p.leafOfRoot(), "where the rows of a sheet are"):
		return false
	case p.rowsEl != nil:
		p.reopen(p.rowsEl, brtEndSheetData)
	default:
		p.begin("sheetData", brtEndSheetData)
		p.rowsEl = p.open[1].el
	}
	return true
}

// inRow makes the last row the last element open, as [part.inRows] does those
// it is one of, and reports whether it is. A cell before the first row, which
// nothing gives a row, fails the part.
func (p *part) inRow() bool {
	if p.in("row") {
		return true
	}
	if !p.agrees(p.rowEl != nil, "the row of a cell") || !p.inRows() {
		return false
	}
	p.reopen(p.rowEl, noEnd)
	return true
}

// rowHeader opens a row ([MS-XLSB] 2.4.772 BrtRowHdr), which the next one or
// the end of the cells closes.
//
// The height of a record is set whether or not fUnsynced says the user chose
// it, and the specification says to ignore it when not. Excel does not: it
// writes in an .xlsx the height of each row that is not the default one of
// the sheet, and says of those the user chose that they are. An .xlsx has no
// height for the others, whose rows Excel prints by other rules than those
// that name theirs.
//
// # Corpus evidence
//
//   - poi/xlsb, calamine/xlsb: of the rows of 9 workbooks that Excel saved as
//     .xlsx too, the 474 at the default height without fUnsynced have no ht
//     there. The 3 away from it without fUnsynced have one, and no
//     customHeight: row 1 of the second sheet of sample.xlsb, 18.3 points for
//     a ht of 18.75, and rows 6 and 7 of the sixth of issues.xlsb, 18 for 18.
//     No row of these files sets fUnsynced: that a row that does has a
//     customHeight rests on the specification.
func (p *part) rowHeader(f *fields) {
	const (
		thickTop    = 1 << 0
		thickBottom = 1 << 1
		hidden      = 1 << 12
		unsynced    = 1 << 13
		formatted   = 1 << 14
	)
	row, style := f.u32(), f.u32()
	height, flags := f.u16(), f.u16()
	if !p.holds(f, "a row") {
		return
	}
	if p.in("row") {
		p.end()
	}
	if !p.inRows() {
		return
	}
	p.row, p.col = row, 0
	p.begin("row", noEnd)
	p.rowEl = p.open[len(p.open)-1].el
	p.set("r", rowNumber(row))
	if flags&formatted != 0 {
		p.set("s", p.styleNumber(style))
		p.set("customFormat", "1")
	}
	if flags&unsynced != 0 || int(height) != p.defaultHeight {
		p.real("ht", float64(height)/twips)
	}
	p.flag("hidden", flags&hidden != 0)
	p.flag("customHeight", flags&unsynced != 0)
	p.flag("thickTop", flags&thickTop != 0)
	p.flag("thickBot", flags&thickBottom != 0)
}

// rowNumber returns the number an .xlsx gives the row that is row from 0.
func rowNumber(row uint32) string { return strconv.FormatUint(uint64(row)+1, 10) }

// styleNumber returns the number of a cell format.
func (p *part) styleNumber(style uint32) string {
	if p.styleText == "" || style != p.style {
		p.style, p.styleText = style, integer(style)
	}
	return p.styleText
}

// outOfRange is the error of a number past the largest double, which Excel
// gives a formula that makes one: no cell holds an infinity or a NaN.
const outOfRange = "#NUM!"

// errorValue returns the text of an error, "" for a number of none ([MS-XLSB]
// 2.5.98.2 BErr).
func errorValue(v uint8) string {
	switch v {
	case 0x00:
		return "#NULL!"
	case 0x07:
		return "#DIV/0!"
	case 0x0F:
		return "#VALUE!"
	case 0x17:
		return "#REF!"
	case 0x1D:
		return "#NAME?"
	case 0x24:
		return outOfRange
	case 0x2A:
		return "#N/A"
	case 0x2B:
		return "#GETTING_DATA"
	}
	return ""
}

// errorOf returns the text of the error a value is, and fails the part for a
// number of none, whose value would print as nothing.
func (p *part) errorOf(v uint8) string {
	s := errorValue(v)
	p.agrees(s != "", "the error of a value")
	return s
}

// cell reads a cell at the column col of the row open ([MS-XLSB] 2.5.10
// Cell), of the type of a record that states its column. The records of a
// formula hold its result as those of a constant hold theirs, then the formula.
//
// An .xlsx may leave out the reference of a cell that follows the one before
// it (ECMA-376 Part 1, 18.3.1.4 r), and most do: naming each would take half
// as much memory again as the cells. Excel leaves out the style 0, which is
// not the same as naming it: a cell that says nothing else does not exist.
func (p *part) cell(typ recordType, f *fields, col uint32) {
	const styleMask = 1<<24 - 1
	style := f.u32() & styleMask
	typeName, value := "", ""
	var v fields
	switch typ {
	case brtCellBlank: // [MS-XLSB] 2.4.319
	case brtCellRk: // [MS-XLSB] 2.4.327
		typeName, value = number(rkNumber(f.u32()))
	case brtCellReal, brtFmlaNum: // [MS-XLSB] 2.4.326 and 2.4.686
		typeName, value = number(f.xnum())
	case brtCellBool, brtFmlaBool: // [MS-XLSB] 2.4.320 and 2.4.684
		typeName, value = "b", "0"
		if f.u8() != 0 {
			value = "1"
		}
	case brtCellError, brtFmlaError: // [MS-XLSB] 2.4.321 and 2.4.685
		typeName = "e"
		value = p.errorOf(f.u8())
	case brtCellIsst: // [MS-XLSB] 2.4.324
		typeName, value = "s", integer(f.u32())
	case brtFmlaString: // [MS-XLSB] 2.4.687
		typeName = "str"
		value, _ = f.text()
	case brtCellSt: // [MS-XLSB] 2.4.330
		typeName, v = "inlineStr", *f
		value, _ = f.text()
	case brtCellRString: // [MS-XLSB] 2.4.328
		typeName, v = "inlineStr", *f
	}
	if !p.holds(f, "a cell") {
		return
	}
	p.begin("c", noEnd)
	if col != p.col {
		p.set("r", sheet.CellName(intconv.Clamp(p.row), intconv.Clamp(col)))
	}
	if style != 0 {
		p.set("s", p.styleNumber(style))
	}
	if typeName != "" {
		p.set("t", typeName)
	}
	if p.cellMeta != 0 {
		p.num("cm", p.cellMeta)
	}
	if p.valueMeta != 0 {
		p.num("vm", p.valueMeta)
	}
	p.col, p.cellMeta, p.valueMeta = col+1, 0, 0
	p.formulaEl = nil
	if typ >= brtFmlaString && typ <= brtFmlaError {
		p.cellFormula(f, cellPlace{p.row, col})
	}
	switch typ {
	case brtCellBlank:
	case brtCellSt:
		p.begin("is", noEnd)
		p.begin("t", noEnd)
		p.text(value)
		p.end()
		p.end()
	case brtCellRString:
		p.richString("is", &v)
	default:
		p.begin("v", noEnd)
		p.text(value)
		p.end()
	}
	p.end()
}

// number returns the type and the text of a number in a cell: a whole one in
// its digits, as Excel writes it up to the fifteen it keeps.
func number(v float64) (typeName, text string) {
	const digits = 1e15
	switch {
	case !finite(v):
		return "e", outOfRange
	case v == math.Trunc(v) && math.Abs(v) < digits:
		return "", strconv.FormatInt(int64(v), 10)
	}
	return "", double(v)
}

// rkNumber returns the number of an RkNumber ([MS-XLSB] 2.5.123): a whole one
// of 30 bits or the high ones of a double, and a hundredth of it when the
// first bit says so.
func rkNumber(rk uint32) float64 {
	const (
		hundredth = 1 << 0
		whole     = 1 << 1
	)
	v := math.Float64frombits(uint64(rk&^(hundredth|whole)) << 32)
	if rk&whole != 0 {
		v = float64(int32(rk) >> 2) //nolint:gosec // the bits of a signed field
	}
	if rk&hundredth != 0 {
		v /= 100
	}
	return v
}

// area reads an UncheckedRfX ([MS-XLSB] 2.5.154) as the reference of an
// .xlsx, a cell or a range of them.
func (f *fields) area() string {
	r1, r2, c1, c2 := f.u32(), f.u32(), f.u32(), f.u32()
	first := sheet.CellName(intconv.Clamp(r1), intconv.Clamp(c1))
	if r1 == r2 && c1 == c2 {
		return first
	}
	return first + ":" + sheet.CellName(intconv.Clamp(r2), intconv.Clamp(c2))
}

// mergeCell reads merged cells ([MS-XLSB] 2.4.713 BrtMergeCell).
func (p *part) mergeCell(f *fields) {
	area := f.area()
	if !p.in("mergeCells") || !p.holds(f, "merged cells") {
		return
	}
	p.begin("mergeCell", noEnd)
	p.set("ref", area)
	p.end()
}

// hyperlink reads a hyperlink ([MS-XLSB] 2.4.693 BrtHLink): no record begins
// or ends their group. A link to a place of the workbook has an empty
// relationship.
func (p *part) hyperlink(f *fields) {
	area := f.area()
	rel, _ := f.text()
	place, _ := f.text()
	if !p.holds(f, "a hyperlink") {
		return
	}
	if !p.in("hyperlinks") {
		p.section("hyperlinks", noEnd)
	}
	p.begin("hyperlink", noEnd)
	p.set("ref", area)
	p.relation(rel, rel != "")
	if place != "" {
		p.set("location", place)
	}
	p.end()
}

// sheetProperties reads the properties of a sheet ([MS-XLSB] 2.4.877
// BrtWsProp).
func (p *part) sheetProperties(f *fields) {
	const fitToPage = 1 << 8
	if f.u16()&fitToPage == 0 || !p.leafOfRoot() {
		return
	}
	p.begin("sheetPr", noEnd)
	p.begin("pageSetUpPr", noEnd)
	p.set("fitToPage", "1")
	p.end()
	p.end()
}

// sheetView reads a view of the sheet ([MS-XLSB] 2.4.307 BrtBeginWsView).
func (p *part) sheetView(f *fields) {
	const (
		formulas    = 1 << 1
		zeros       = 1 << 4
		rightToLeft = 1 << 5
	)
	flags := f.u16()
	if !p.in("sheetViews") {
		return
	}
	p.begin("sheetView", noEnd)
	if !f.short {
		p.flag("showFormulas", flags&formulas != 0)
		if flags&zeros == 0 {
			p.set("showZeros", "0")
		}
		p.flag("rightToLeft", flags&rightToLeft != 0)
	}
	p.set("workbookViewId", "0")
	p.end()
}

// protection reads whether the sheet is protected ([MS-XLSB] 2.4.794
// BrtSheetProtection). A longer hash of the password has a record of its own
// before this one, which says the same (2.4.795 BrtSheetProtectionIso). No
// reader of a workbook asks what stays allowed and what lifts it.
//
// A sheet hides what its cells were typed as by it, and a damaged part must not
// show them: the record counts amid a section too, whose end its element then
// waits for, and one too short to say protects the sheet.
func (p *part) protection(f *fields) {
	f.skip(2) // the hash of the password
	if on := f.u32(); on == 0 && !f.short {
		return
	}
	inPlace := p.leafOfRoot()
	p.begin("sheetProtection", noEnd)
	p.set("sheet", "1")
	p.end()
	if !inPlace {
		p.open[0].last = p.takeLast()
	}
}

// widthUnits are the units of a column's width in a character.
const widthUnits = 256

// sheetFormat reads the default column and row of the sheet ([MS-XLSB]
// 2.4.875 BrtWsFmtInfo). The height is the default one whether or not
// fUnsynced says the user chose it, as in [part.rowHeader], and an .xlsx
// states it either way.
func (p *part) sheetFormat(f *fields) {
	const (
		noWidth  = math.MaxUint32
		unsynced = 1 << 0
		hidden   = 1 << 1
	)
	width, base := f.u32(), f.u16()
	height, flags := f.u16(), f.u16()
	if !p.leafOfRoot() {
		return
	}
	p.begin("sheetFormatPr", noEnd)
	defer p.end()
	if f.short {
		return
	}
	p.num("baseColWidth", uint32(base))
	if width != noWidth {
		p.real("defaultColWidth", float64(width)/widthUnits)
	}
	p.defaultHeight = int(height)
	p.real("defaultRowHeight", float64(height)/twips)
	p.flag("customHeight", flags&unsynced != 0)
	p.flag("zeroHeight", flags&hidden != 0)
}

// columns reads a run of columns ([MS-XLSB] 2.4.336 BrtColInfo). Excel leaves
// out the style 0, as of a cell.
func (p *part) columns(f *fields) {
	const hidden = 1 << 0
	first, last, width, style, flags := f.u32(), f.u32(), f.u32(), f.u32(), f.u16()
	if f.short || !p.in("cols") {
		return
	}
	p.begin("col", noEnd)
	p.set("min", rowNumber(first))
	p.set("max", rowNumber(last))
	p.real("width", float64(width)/widthUnits)
	if style != 0 {
		p.num("style", style)
	}
	p.flag("hidden", flags&hidden != 0)
	p.end()
}

// printOptions reads what a sheet prints besides its cells ([MS-XLSB] 2.4.762
// BrtPrintOptions).
func (p *part) printOptions(f *fields) {
	const (
		centerH  = 1 << 0
		centerV  = 1 << 1
		headings = 1 << 2
		grid     = 1 << 3
	)
	flags := f.u16()
	if flags&(centerH|centerV|headings|grid) == 0 || !p.leafOfRoot() {
		return // as Excel leaves it out of an .xlsx
	}
	p.begin("printOptions", noEnd)
	p.flag("horizontalCentered", flags&centerH != 0)
	p.flag("verticalCentered", flags&centerV != 0)
	p.flag("headings", flags&headings != 0)
	p.flag("gridLines", flags&grid != 0)
	p.end()
}

// margins reads the margins of the page in inches ([MS-XLSB] 2.4.709
// BrtMargins).
func (p *part) margins(f *fields) {
	names := [...]string{"left", "right", "top", "bottom", "header", "footer"}
	var values [len(names)]float64
	for i := range values {
		values[i] = f.xnum()
	}
	if !p.leafOfRoot() {
		return
	}
	p.begin("pageMargins", noEnd)
	if !f.short {
		for i, v := range values {
			p.real(names[i], v)
		}
	}
	p.end()
}

// printErrors are the ways an error prints by their numbers, "" for the
// default ([MS-XLSB] 2.5.110 PrintErrorsAs; ECMA-376 Part 1, 18.18.60).
var printErrors = [...]string{"", "blank", "dash", "NA"}

// pageSetup reads the page setup of a sheet ([MS-XLSB] 2.4.722 BrtPageSetup).
// A paper size of 0 is that of the printer, which an .xlsx says the same way,
// and a scale of 0 that no scale is set, which it leaves out.
func (p *part) pageSetup(f *fields) {
	const (
		overThenDown = 1 << 0
		landscape    = 1 << 1
		noColor      = 1 << 3
		draft        = 1 << 4
		notes        = 1 << 5
		noOrient     = 1 << 6
		usePage      = 1 << 7
		notesAtEnd   = 1 << 8
		errorsFrom   = 9
		errorsMask   = 1<<2 - 1
	)
	paper, scale := f.u32(), f.u32()
	f.skip(4 + 4 + 4) // the resolutions and the copies
	first := f.u32()
	wide, tall := f.u32(), f.u32()
	flags := f.u16()
	if !p.leafOfRoot() {
		return
	}
	p.begin("pageSetup", noEnd)
	defer p.end()
	if f.short {
		return
	}
	p.num("paperSize", paper)
	if scale != 0 {
		p.num("scale", scale)
	}
	p.num("fitToWidth", wide)
	p.num("fitToHeight", tall)
	if flags&overThenDown != 0 {
		p.set("pageOrder", "overThenDown")
	}
	p.orientation(flags&noOrient == 0, flags&landscape != 0)
	p.flag("blackAndWhite", flags&noColor != 0)
	p.flag("draft", flags&draft != 0)
	switch {
	case flags&notes == 0:
	case flags&notesAtEnd != 0:
		p.set("cellComments", "atEnd")
	default:
		p.set("cellComments", "asDisplayed")
	}
	p.firstPage(flags&usePage != 0, first)
	if e := named(printErrors[:], flags>>errorsFrom&errorsMask); e != "" {
		p.set("errors", e)
	}
}

// orientation sets that of the page setup open, if it has one.
func (p *part) orientation(has, landscape bool) {
	switch {
	case !has:
	case landscape:
		p.set("orientation", "landscape")
	default:
		p.set("orientation", "portrait")
	}
}

// firstPage sets the number of the first page of the page setup open, if it
// has one. An .xlsx holds the two's complement of a negative one, as the type
// of the attribute has no sign (ECMA-376 Part 1, 18.3.1.63 firstPageNumber).
func (p *part) firstPage(has bool, number uint32) {
	if has {
		p.num("firstPageNumber", number)
		p.set("useFirstPageNumber", "1")
	}
}

// chartsheetPageSetup reads the page setup of a chart sheet ([MS-XLSB]
// 2.4.343 BrtCsPageSetup).
func (p *part) chartsheetPageSetup(f *fields) {
	const (
		landscape = 1 << 0
		noColor   = 1 << 2
		noOrient  = 1 << 3
		usePage   = 1 << 4
		draft     = 1 << 5
	)
	paper := f.u32()
	f.skip(4 + 4 + 4)       // the resolutions and the copies
	first := int16(f.u16()) //nolint:gosec // the bits of a signed field
	flags := f.u16()
	if !p.leafOfRoot() {
		return
	}
	p.begin("pageSetup", noEnd)
	defer p.end()
	if f.short {
		return
	}
	p.num("paperSize", paper)
	p.orientation(flags&noOrient == 0, flags&landscape != 0)
	p.flag("blackAndWhite", flags&noColor != 0)
	p.flag("draft", flags&draft != 0)
	p.firstPage(flags&usePage != 0, uint32(first)) //nolint:gosec // its two's complement
}

// headerFooter reads the headers and footers of a sheet ([MS-XLSB] 2.4.90
// BrtBeginHeaderFooter), each absent where its string is NULL.
func (p *part) headerFooter(f *fields) {
	const (
		oddEven = 1 << 0
		first   = 1 << 1
		scale   = 1 << 2
		align   = 1 << 3
	)
	flags := f.u16()
	names := [...]string{"oddHeader", "oddFooter", "evenHeader", "evenFooter", "firstHeader", "firstFooter"}
	var texts [len(names)]string
	var has [len(names)]bool
	for i := range names {
		texts[i], has[i] = f.text()
	}
	if !p.holds(f, "a header and footer") || !p.leafOfRoot() {
		return
	}
	p.begin("headerFooter", noEnd)
	p.flag("differentOddEven", flags&oddEven != 0)
	p.flag("differentFirst", flags&first != 0)
	// Both are true when an .xlsx leaves them out.
	if flags&scale == 0 {
		p.set("scaleWithDoc", "0")
	}
	if flags&align == 0 {
		p.set("alignWithMargins", "0")
	}
	for i, name := range names {
		if has[i] {
			p.begin(name, noEnd)
			p.text(texts[i])
			p.end()
		}
	}
	p.end()
}

// pageBreak reads a page break ([MS-XLSB] 2.4.315 BrtBrk): the row or the
// column it comes before, those it spans and whether the user set it.
func (p *part) pageBreak(f *fields) {
	at := f.u32()
	f.skip(4 + 4) // the columns or the rows it spans
	manual := f.u32()
	if f.short || !p.in("rowBreaks") && !p.in("colBreaks") {
		return
	}
	p.begin("brk", noEnd)
	p.num("id", at)
	p.flag("man", manual != 0)
	p.end()
}

// related adds the element name, whose relationship the record holds: a
// drawing, those of the comments and of the header, or the picture behind the
// cells ([MS-XLSB] 2.4.354 BrtDrawing, 2.4.703 BrtLegacyDrawing, 2.4.704
// BrtLegacyDrawingHF, 2.4.310 BrtBkHim).
func (p *part) related(name string, f *fields) {
	id, ok := f.text()
	if !p.holds(f, "a drawing") || !ok || !p.leafOfRoot() {
		return
	}
	p.begin(name, noEnd)
	p.relation(id, true)
	p.end()
}
