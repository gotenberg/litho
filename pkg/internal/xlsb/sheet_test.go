package xlsb

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// rowOf returns a row of the default height of 15 points.
func rowOf(at uint32) []byte {
	return record(brtRowHdr, at, uint32(0), uint16(300), uint16(0), uint8(0), uint32(0))
}

// height is the BrtWsFmtInfo of rows of 15 points.
var height = record(brtWsFmtInfo, uint32(math.MaxUint32), uint16(8), uint16(300), uint16(0), uint16(0))

const heightXML = `<sheetFormatPr baseColWidth="8" defaultRowHeight="15"/>`

func TestSheet_Cells(t *testing.T) {
	t.Parallel()
	cell := func(typ recordType, col, style uint32, value ...any) []byte {
		return record(typ, append([]any{col, style}, value...)...)
	}
	formula := le(uint16(0), uint32(0), uint32(0))
	cells := func(name, want string, recs ...[]byte) partCase {
		all := append([][]byte{height, record(brtBeginSheetData), rowOf(4)}, recs...)
		return partCase{name, append(all, record(brtEndSheetData)), heightXML + `<sheetData><row r="5">` + want + `</row></sheetData>`}
	}
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", []partCase{
		cells("every kind", `<c/><c s="3"><v>7</v></c><c s="3" t="e"><v>#DIV/0!</v></c><c t="b"><v>1</v></c><c><v>0.1</v></c><c t="inlineStr"><is><t>a_x0001_</t></is></c><c t="s"><v>9</v></c>`,
			cell(brtCellBlank, 0, 0), cell(brtCellRk, 1, 3, uint32(7<<2|2)), cell(brtCellError, 2, 3, uint8(7)), cell(brtCellBool, 3, 0, uint8(1)), cell(brtCellReal, 4, 0, 0.1),
			cell(brtCellSt, 5, 0, "a\x01"), cell(brtCellIsst, 6, 0, uint32(9))),
		cells("results of formulas", `<c t="str"><f/><v>b</v></c><c><f/><v>1e+300</v></c><c t="b"><f/><v>0</v></c><c t="e"><f/><v>#N/A</v></c>`,
			cell(brtFmlaString, 0, 0, "b", formula), cell(brtFmlaNum, 1, 0, 1e300, formula), cell(brtFmlaBool, 2, 0, uint8(0), formula), cell(brtFmlaError, 3, 0, uint8(0x2A), formula)),
		cells("numbers", `<c><v>1</v></c><c><v>0.01</v></c><c><v>-5</v></c><c><v>-1.23</v></c><c><v>536870911</v></c><c><v>-536870912</v></c><c><v>1.5</v></c>`,
			cell(brtCellRk, 0, 0, uint32(0x3FF00000)), cell(brtCellRk, 1, 0, uint32(0x3FF00001)), cell(brtCellRk, 2, 0, uint32(0xFFFFFFEE)), cell(brtCellRk, 3, 0, uint32(0xFFFFFE17)),
			cell(brtCellRk, 4, 0, uint32(0x7FFFFFFE)), cell(brtCellRk, 5, 0, uint32(0x80000002)), cell(brtCellRk, 6, 0, uint32(0x3FF80000))),
		cells("no numbers", `<c t="e"><v>#NUM!</v></c><c t="e"><f/><v>#NUM!</v></c><c><v>1.7976931348623157e+308</v></c>`,
			cell(brtCellReal, 0, 0, math.Inf(1)), cell(brtFmlaNum, 1, 0, math.NaN(), formula), cell(brtCellReal, 2, 0, math.MaxFloat64)),
		cells("no RK number", `<c t="e"><v>#NUM!</v></c>`, cell(brtCellRk, 0, 0, uint32(0x7FF00000))),
		cells("whole reals", `<c><v>123456789</v></c><c><v>-999999999999999</v></c><c><v>1e+15</v></c><c><v>0</v></c>`,
			cell(brtCellReal, 0, 0, 123456789.0), cell(brtCellReal, 1, 0, -999999999999999.0), cell(brtCellReal, 2, 0, 1e15), cell(brtCellReal, 3, 0, math.Copysign(0, -1))),
		cells("places", `<c r="C5"/><c/><c r="A5"/><c r="XFD5"/><c/>`, cell(brtCellBlank, 2, 0), cell(brtCellBlank, 3, 0), cell(brtCellBlank, 0, 0), cell(brtCellBlank, 16383, 0), cell(brtCellBlank, 16384, 0)),
		cells("without a column", `<c r="B5" t="s"><v>1</v></c><c><v>2</v></c><c s="2" t="b"><v>1</v></c>`,
			cell(brtCellIsst, 1, 0, uint32(1)), record(shortCells+1, uint32(0), uint32(2<<2|2)), record(shortCells+3, uint32(2), uint8(1))),
		cells("flags of a style", `<c s="16777215"/><c/>`, cell(brtCellBlank, 0, 0xFFFFFFFF), cell(brtCellBlank, 1, 0xFF000000)),
		cells("metadata", `<c cm="1" vm="2"/><c/>`, record(brtCellMeta, int32(1)), record(brtValueMeta, int32(2)), cell(brtCellBlank, 0, 0), cell(brtCellBlank, 1, 0)),
		cells("runs", `<c t="inlineStr"><is><r><t>a</t></r><r><t>b</t></r></is></c>`, cell(brtCellRString, 0, 0, uint8(1), "ab", uint32(1), uint16(1), uint16(0))),
	})
}

// TestSheet_RowsAmidOthers checks that a sheet keeps each of its rows and cells
// wherever the records around them stand, or is refused, as it is for a value
// that would print as nothing.
func TestSheet_RowsAmidOthers(t *testing.T) {
	t.Parallel()
	cell := func(col uint32) []byte { return record(brtCellRk, col, uint32(0), uint32(7<<2|2)) }
	link := record(brtHLink, make([]byte, 16), "", "A1", "", "")
	merged := slicesConcat(record(brtBeginMergeCells, uint32(1)), record(brtMergeCell, uint32(0), uint32(0), uint32(0), uint32(1)), record(brtEndMergeCells))
	begin, end, protection := record(brtBeginSheetData), record(brtEndSheetData), record(brtSheetProtection, uint16(0), uint32(1), make([]byte, 60))
	const (
		protected = `<sheetProtection sheet="1"/>`

		links  = `<hyperlinks><hyperlink ref="A1" location="A1"/></hyperlinks>`
		merges = `<mergeCells><mergeCell ref="A1:B1"/></mergeCells>`
		c      = `<c><v>7</v></c>`
		row1   = `<row r="1" ht="15">` + c + `</row>`
		row2   = `<row r="2" ht="15">` + c + `</row>`
	)
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", []partCase{
		{"a link between rows", [][]byte{begin, rowOf(0), cell(0), link, rowOf(1), cell(0), end}, `<sheetData>` + row1 + row2 + `</sheetData>` + links},
		{"a link before the first", [][]byte{begin, link, rowOf(0), cell(0), rowOf(1), cell(0), end}, `<sheetData>` + row1 + row2 + `</sheetData>` + links},
		{"merges amid a row", [][]byte{begin, rowOf(0), cell(0), merged, cell(1), rowOf(1), cell(0), end}, `<sheetData><row r="1" ht="15">` + c + c + `</row>` + row2 + `</sheetData>` + merges},
		{"margins amid a row", [][]byte{begin, rowOf(0), cell(0), record(brtMargins, make([]byte, 48)), cell(1), end}, `<sheetData><row r="1" ht="15">` + c + c + `</row></sheetData>`},
		{"no beginning", [][]byte{link, rowOf(0), cell(0), rowOf(1), cell(0), end, merged}, links + `<sheetData>` + row1 + row2 + `</sheetData>` + merges},
		{"after the end", [][]byte{begin, rowOf(0), end, merged, cell(0), rowOf(1), cell(0)}, `<sheetData>` + row1 + row2 + `</sheetData>` + merges},
		{"a protection between rows", [][]byte{begin, rowOf(0), cell(0), protection, rowOf(1), cell(0), end}, `<sheetData>` + row1 + row2 + `</sheetData>` + protected},
		{"a protection amid a row", [][]byte{begin, rowOf(0), cell(0), protection, protection, cell(1), end, link}, `<sheetData><row r="1" ht="15">` + c + c + `</row></sheetData>` + links + protected},
		{"a protection amid merges", [][]byte{begin, rowOf(0), cell(0), end, merged[:len(merged)-len(record(brtEndMergeCells))], protection, record(brtEndMergeCells)}, `<sheetData>` + row1 + `</sheetData>` + merges + protected},
		{"a protection in views of users", [][]byte{begin, rowOf(0), cell(0), end, record(brtBeginUserShViews), protection, record(brtEndUserShViews)}, `<sheetData>` + row1 + `</sheetData>` + protected},
		{"a protection in a group of another version", [][]byte{begin, rowOf(0), cell(0), end, record(brtACBegin, uint16(0)), protection, record(brtACEnd)}, `<sheetData>` + row1 + `</sheetData>` + protected},
		{"begun twice", [][]byte{begin, rowOf(0), cell(0), end, begin, rowOf(1), cell(0), end}, `<sheetData>` + row1 + row2 + `</sheetData>`},
	})
	const ofError = "the error of a value"
	sheet := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginSheet), slicesConcat(records...), record(brtEndSheet))
	}
	malformed(t, map[string]malformedPart{
		"a cell before the first row": {sheet(begin, cell(0), rowOf(0), end), "the row of a cell"},
		"a cell of no row":            {sheet(cell(0)), "the row of a cell"},
		"a row amid merges":           {sheet(record(brtBeginMergeCells, uint32(1)), rowOf(0), record(brtEndMergeCells)), "where the rows of a sheet are"},
		"an error of no name":         {sheet(begin, rowOf(0), record(brtCellError, uint32(0), uint32(0), uint8(99)), end), ofError},
		"the error of a formula":      {sheet(begin, rowOf(0), record(brtFmlaError, uint32(0), uint32(0), uint8(99), uint16(0), uint64(0)), end), ofError},
		"a cell amid merges":          {sheet(begin, rowOf(0), end, record(brtBeginMergeCells, uint32(1)), cell(0)), "where the rows of a sheet are"},
	})
}

func TestSheet_Rows(t *testing.T) {
	t.Parallel()
	row := func(at, style uint32, h, flags uint16) []byte {
		return record(brtRowHdr, at, style, h, flags, uint8(0), uint32(0))
	}
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", []partCase{
		{
			"heights",
			[][]byte{height, record(brtBeginSheetData), row(0, 0, 300, 0), row(1, 0, 366, 0), row(2, 0, 300, 1<<13), row(3, 0, 600, 1<<13), record(brtEndSheetData)},
			heightXML + `<sheetData><row r="1"/><row r="2" ht="18.3"/><row r="3" ht="15" customHeight="1"/><row r="4" ht="30" customHeight="1"/></sheetData>`,
		},
		{"without a default", [][]byte{record(brtBeginSheetData), row(0, 0, 300, 0), row(1, 0, 0, 0), record(brtEndSheetData)}, `<sheetData><row r="1" ht="15"/><row r="2" ht="0"/></sheetData>`},
		{
			"flags",
			[][]byte{height, record(brtBeginSheetData), row(0, 5, 300, 1<<14), row(1, 5, 300, 0), row(2, 0, 300, 1<<12|3), record(brtEndSheetData)},
			heightXML + `<sheetData><row r="1" s="5" customFormat="1"/><row r="2"/><row r="3" hidden="1" thickTop="1" thickBot="1"/></sheetData>`,
		},
		{"past the last row", [][]byte{height, record(brtBeginSheetData), row(math.MaxUint32, 0, 300, 0), record(brtEndSheetData)}, heightXML + `<sheetData><row r="4294967296"/></sheetData>`},
	})
}

func TestSheet_Setup(t *testing.T) {
	t.Parallel()
	const null = uint32(nullString)
	setup := func(paper, scale, first, wide, tall uint32, flags uint16) []byte {
		return record(brtPageSetup, paper, scale, uint32(600), uint32(600), uint32(1), first, wide, tall, flags, null)
	}
	chartSetup := func(first int16, flags uint16) []byte {
		return record(brtCsPageSetup, uint32(9), uint32(600), uint32(600), uint32(1), first, flags, null)
	}
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", []partCase{
		{"properties", [][]byte{record(brtWsProp, []byte{0xC9, 0x05, 0x02}, make([]byte, 20))}, `<sheetPr><pageSetUpPr fitToPage="1"/></sheetPr>`},
		{"properties of no use", [][]byte{record(brtWsProp, []byte{0xC9, 0x04, 0x02}, make([]byte, 20)), record(brtPrintOptions, uint16(0x10))}, ``},
		{
			"views",
			[][]byte{record(brtBeginWsViews), record(brtBeginWsView, uint16(0x3DC), make([]byte, 28)), record(138), record(brtBeginWsView, uint16(0x3EC), make([]byte, 28)), record(138), record(brtEndWsViews)},
			`<sheetViews><sheetView workbookViewId="0"/><sheetView showZeros="0" rightToLeft="1" workbookViewId="0"/></sheetViews>`,
		},
		{
			"format",
			[][]byte{record(brtWsFmtInfo, uint32(2560), uint16(10), uint16(270), uint16(3), uint16(0))},
			`<sheetFormatPr baseColWidth="10" defaultColWidth="10" defaultRowHeight="13.5" customHeight="1" zeroHeight="1"/>`,
		},
		{"columns", [][]byte{
			record(brtBeginColInfos), record(brtColInfo, uint32(0), uint32(2), uint32(2340), uint32(4), uint16(3)), record(391),
			record(brtBeginColInfos), record(brtColInfo, uint32(5), uint32(16383), uint32(256), uint32(0), uint16(2)), record(391), record(brtBeginSheetData), record(brtEndSheetData),
		}, `<cols><col min="1" max="3" width="9.140625" style="4" hidden="1"/><col min="6" max="16384" width="1"/></cols><sheetData/>`},
		{
			"merged cells",
			[][]byte{record(brtBeginMergeCells, uint32(9)), record(brtMergeCell, uint32(0), uint32(1), uint32(0), uint32(26)), record(brtMergeCell, uint32(3), uint32(3), uint32(3), uint32(3)), record(brtEndMergeCells)},
			`<mergeCells><mergeCell ref="A1:AA2"/><mergeCell ref="D4"/></mergeCells>`,
		},
		{"hyperlinks", [][]byte{
			record(brtHLink, uint32(0), uint32(0), uint32(1), uint32(1), "rId1", "", "tip", "shown"), record(brtHLink, uint32(1), uint32(1), uint32(1), uint32(1), "", "Sheet2!A1", "", ""),
			record(brtMargins, 0.7, 0.7, 0.75, 0.75, 0.3, 0.3),
		}, `<hyperlinks><hyperlink ref="B1" id="rId1"/><hyperlink ref="B2" location="Sheet2!A1"/></hyperlinks><pageMargins left="0.7" right="0.7" top="0.75" bottom="0.75" header="0.3" footer="0.3"/>`},
		{"margins that are no numbers", [][]byte{record(brtMargins, math.NaN(), 0.7, math.Inf(-1), 0.75, 0.3, 0.3)}, `<pageMargins right="0.7" bottom="0.75" header="0.3" footer="0.3"/>`},
		{"a protected sheet", [][]byte{record(brtSheetProtection, uint16(0xFFFF), uint32(1), make([]byte, 60))}, `<sheetProtection sheet="1"/>`},
		{"a sheet not protected", [][]byte{record(brtSheetProtection, uint16(0xFFFF), uint32(0), bytes.Repeat([]byte{1}, 60))}, ``},
		{"a protection cut short", [][]byte{record(brtSheetProtection, uint16(0), uint16(0))}, `<sheetProtection sheet="1"/>`},
		{"print options", [][]byte{record(brtPrintOptions, uint16(0x1F))}, `<printOptions horizontalCentered="1" verticalCentered="1" headings="1" gridLines="1"/>`},
		{"page setup", [][]byte{setup(9, 85, 1, 1, 0, 0)}, `<pageSetup paperSize="9" scale="85" fitToWidth="1" fitToHeight="0" orientation="portrait"/>`},
		{
			"page setup of everything",
			[][]byte{setup(1, 0, 0xFFFFFFFB, 2, 3, 0b11_1_1_0_1_1_1_0_1_1)},
			`<pageSetup paperSize="1" fitToWidth="2" fitToHeight="3" pageOrder="overThenDown" orientation="landscape" blackAndWhite="1" draft="1" cellComments="atEnd" firstPageNumber="4294967291" useFirstPageNumber="1" errors="NA"/>`,
		},
		{"page setup of a printer", [][]byte{setup(0, 100, 1, 1, 1, 1<<5|1<<6|1<<9)}, `<pageSetup paperSize="0" scale="100" fitToWidth="1" fitToHeight="1" cellComments="asDisplayed" errors="blank"/>`},
		{"headers", [][]byte{record(brtBeginHeaderFooter, uint16(0x0C), "&Lh", null, null, null, null, ""), record(480)}, `<headerFooter><oddHeader>&Lh</oddHeader><firstFooter/></headerFooter>`},
		{
			"headers of each page",
			[][]byte{record(brtBeginHeaderFooter, uint16(3), "a", "b", "c", "d", "e", "f"), record(480)},
			`<headerFooter differentOddEven="1" differentFirst="1" scaleWithDoc="0" alignWithMargins="0"><oddHeader>a</oddHeader><oddFooter>b</oddFooter><evenHeader>c</evenHeader><evenFooter>d</evenFooter><firstHeader>e</firstHeader><firstFooter>f</firstFooter></headerFooter>`,
		},
		{"breaks", [][]byte{
			record(brtBeginRwBrk, uint32(1), uint32(1)), record(brtBrk, uint32(7), uint32(0), uint32(16383), uint32(1), uint32(0)), record(brtEndRwBrk),
			record(brtBeginColBrk, uint32(1), uint32(0)), record(brtBrk, uint32(3), uint32(0), uint32(1048575), uint32(0), uint32(0)), record(brtEndColBrk), record(brtBrk, make([]byte, 20)),
		}, `<rowBreaks><brk id="7" man="1"/></rowBreaks><colBreaks><brk id="3"/></colBreaks>`},
		{
			"parts",
			[][]byte{record(brtDrawing, "rId1"), record(brtLegacyDrawing, "rId2"), record(brtLegacyDrawingHF, "rId3"), record(brtBkHim, "rId4")},
			`<drawing id="rId1"/><legacyDrawing id="rId2"/><legacyDrawingHF id="rId3"/><picture id="rId4"/>`,
		},
		{
			"custom views, whose pages are not those of the sheet",
			[][]byte{
				record(brtBeginUserShViews), record(423, make([]byte, 48)), record(brtBeginRwBrk, uint32(1), uint32(1)), record(brtBrk, make([]byte, 20)), record(brtEndRwBrk), record(brtMargins, make([]byte, 48)),
				setup(9, 50, 1, 1, 1, 1<<1), record(424), record(brtEndUserShViews), record(brtMargins, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0),
			},
			`<pageMargins left="1" right="1" top="1" bottom="1" header="1" footer="1"/>`,
		},
		{"short properties", [][]byte{record(brtWsFmtInfo), record(brtMargins, 1.0), record(brtPageSetup), record(brtColInfo)}, `<sheetFormatPr/><pageMargins/><pageSetup/>`},
	})
	checkParts(t, brtBeginSheet, brtEndSheet, "chartsheet", []partCase{
		{
			"chart sheet",
			[][]byte{record(brtCsProp, uint16(0), make([]byte, 8), ""), record(brtBeginCsViews), record(141, make([]byte, 10)), record(142), record(140), chartSetup(-3, 1|1<<2|1<<4|1<<5), record(brtDrawing, "rId1"), record(brtLegacyDrawingHF, "rId2")},
			`<sheetViews><sheetView workbookViewId="0"/></sheetViews><pageSetup paperSize="9" orientation="landscape" blackAndWhite="1" draft="1" firstPageNumber="4294967293" useFirstPageNumber="1"/><drawing id="rId1"/><legacyDrawingHF id="rId2"/>`,
		},
		{
			"custom views of a chart sheet",
			[][]byte{record(brtBeginUserCsViews), record(655, make([]byte, 28)), chartSetup(1, 1), record(656), record(brtEndUserCsViews), chartSetup(1, 1<<3)},
			`<pageSetup paperSize="9"/>`,
		},
		{"chart sheet without orientation", [][]byte{chartSetup(1, 1<<3)}, `<pageSetup paperSize="9"/>`},
	})
}

// TestRead_ShortContent checks that a record too short for the content it
// carries makes its part malformed, as a default in its place would lose it.
func TestRead_ShortContent(t *testing.T) {
	t.Parallel()
	inRow := [][]byte{record(brtBeginSheet), record(brtBeginSheetData), rowOf(0)}
	for name, records := range map[string][][]byte{
		"a sheet":          {record(brtBeginBook), record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(1), "rId1"), record(brtEndBundleShs), record(brtEndBook)},
		"a sheet of 0":     {record(brtBeginBook), record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(0), "rId1"), record(brtEndBundleShs), record(brtEndBook)},
		"a defined name":   {record(brtBeginBook), record(brtName, uint32(1<<5), uint8(0), uint32(0), "Print_Area"), record(brtEndBook)},
		"a pivot cache":    {record(brtBeginBook), record(brtBeginPivotCacheIDs), record(brtBeginPivotCacheID, uint32(1)), record(brtEndPivotCacheIDs), record(brtEndBook)},
		"a string":         {record(brtBeginSst), record(brtSSTItem, uint8(0), uint32(2), uint16('a')), record(brtEndSst)},
		"a string of 2^31": {record(brtBeginSst), record(brtSSTItem, uint8(0), uint32(1<<31)), record(brtEndSst)},
		"runs":             {record(brtBeginSst), record(brtSSTItem, uint8(1), "a", uint32(1<<30)), record(brtEndSst)},
		"a number format":  {record(brtBeginStyleSheet), record(brtBeginFmts), record(brtFmt, uint16(1)), record(brtEndFmts), record(brtEndStyleSheet)},
		"a row":            {record(brtBeginSheet), record(brtBeginSheetData), record(brtRowHdr, uint32(0)), record(brtEndSheetData), record(brtEndSheet)},
		"a cell":           append(inRow, record(brtCellReal, uint32(0), uint32(0), uint32(0)), record(brtEndSheetData), record(brtEndSheet)),
		"merged cells":     {record(brtBeginSheet), record(brtBeginMergeCells), record(brtMergeCell, uint32(0)), record(brtEndMergeCells), record(brtEndSheet)},
		"a hyperlink":      {record(brtBeginSheet), record(brtHLink, make([]byte, 16)), record(brtEndSheet)},
		"a header":         {record(brtBeginSheet), record(brtBeginHeaderFooter, uint16(0)), record(brtEndSheet)},
		"a drawing":        {record(brtBeginSheet), record(brtDrawing), record(brtEndSheet)},
		"a table":          {record(brtBeginList, make([]byte, 16)), record(brtEndList)},
		"a table of it":    {record(brtBeginSheet), record(brtBeginListParts), record(brtListPart, uint32(4)), record(brtEndListParts), record(brtEndSheet)},
		"a column":         {tableOf(1), record(brtBeginListCols, uint32(1)), record(brtBeginListCol, uint32(1)), record(brtEndListCols), record(brtEndList)},
		"a link":           {record(brtBeginSupBook, uint16(0)), record(brtEndSupBook)},
		"linked sheets":    {record(brtBeginSupBook, uint16(0), "r", ""), record(brtSupTabs, uint32(1<<30), "a"), record(brtEndSupBook)},
		"an author":        {record(brtBeginComments), record(brtBeginCommentAuthors), record(brtCommentAuthor, uint32(3), uint16('a')), record(brtEndCommentAuthors), record(brtEndComments)},
		"a comment":        {record(brtBeginComments), record(brtBeginCommentList), record(brtBeginComment, make([]byte, 16)), record(brtEndComment), record(brtEndCommentList), record(brtEndComments)},
		"a comment's text": {record(brtBeginComments), record(brtBeginCommentList), commentOf(0, 0, 0), record(brtCommentText, uint8(0), uint32(9)), record(brtEndComment), record(brtEndCommentList), record(brtEndComments)},
		"metadata":         {record(brtBeginMetadata), record(brtBeginEsmdb, uint32(1)), record(brtEndMetadata)},
		"its type":         {record(brtBeginMetadata), record(brtBeginEsmdtinfo, uint32(1)), record(brtMdtinfo, uint64(0)), record(brtEndMetadata)},
		"its string":       {record(brtBeginMetadata), record(brtBeginEsstr, uint32(1)), record(brtStr), record(brtEndMetadata)},
		"future metadata":  {record(brtBeginMetadata), record(brtBeginEsfmd, uint32(1)), record(brtEndMetadata)},
		"a pivot table":    {record(brtBeginSXView, make([]byte, 28)), record(brtEndSXView)},
		"its place":        {viewOf(0, 0), record(brtBeginSXLocation, make([]byte, 16)), record(brtEndSXView)},
		"its field":        {viewOf(0, 0), record(brtBeginSXVDs, uint32(1)), record(brtBeginSXVD), record(brtEndSXView)},
		"its item":         {viewOf(0, 0), record(brtBeginSXVDs, uint32(1)), record(brtBeginSXVD, make([]byte, 12)), record(brtBeginSXVIs, uint32(1)), record(brtBeginSXVI), record(brtEndSXView)},
		"its axis":         {viewOf(0, 0), record(brtBeginISXVDRws, uint32(1<<31), int32(-2)), record(brtEndSXView)},
		"its line":         {viewOf(0, 0), record(brtBeginSXLIRws, uint32(1)), record(brtBeginSXLI), record(brtEndSXView)},
		"its page field":   {viewOf(0, 0), record(brtBeginSXPIs, uint32(1)), record(brtBeginSXPI), record(brtEndSXView)},
		"its data field":   {viewOf(0, 0), record(brtBeginSXDIs, uint32(1)), record(brtBeginSXDI, make([]byte, 12)), record(brtEndSXView)},
		"a cache's source": {record(brtBeginPivotCacheDef), record(brtBeginPCDSource), record(brtEndPivotCacheDef)},
		"its range":        {record(brtBeginPivotCacheDef), record(brtBeginPCDSource, uint32(0)), record(brtBeginPCDSRange, uint16(0), uint8(0), uint32(0)), record(brtEndPivotCacheDef)},
		"its field's name": {record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(1)), record(brtBeginPCDField, uint16(0)), record(brtEndPivotCacheDef)},
		"its items":        {record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(1)), record(brtBeginPCDField, uint16(0), make([]byte, 18), "a"), record(brtBeginPCDFAtbl), record(brtEndPivotCacheDef)},
		"its group":        {record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(1)), record(brtBeginPCDField, uint16(0), make([]byte, 18), "a"), record(brtBeginPCDFGroup), record(brtEndPivotCacheDef)},
		"its value":        {record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(1)), cacheFieldOf(0, "a", itemsOfField(1<<6, 1, record(brtPCDINumber))), record(brtEndPivotCacheDef)},
		"its values":       {record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(1)), cacheFieldOf(0, "a", itemsOfField(1<<6, 1, record(brtBeginPCDIRun, uint16(1), uint32(math.MaxUint32), 1.0))), record(brtEndPivotCacheDef)},
		"a linked name":    {record(brtBeginSupBook, uint16(0), "r", ""), record(brtSupNameStart), record(brtEndSupBook)},
	} {
		if _, err := readPart(context.Background(), testWorkbook(), records...); !errors.Is(err, office.ErrMalformed) || !strings.Contains(err.Error(), "too short") {
			t.Errorf("%s cut short: %v", name, err)
		}
	}
}

// fuzzCache returns the definition of a pivot cache that holds each of its
// records, and whose records hold a value of each type.
func fuzzCache() []byte {
	return slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDSource, uint32(0)), record(brtBeginPCDSRange, uint8(0), uint8(0), uint8(2), "S", make([]byte, 16)), record(brtEndPCDSource), record(brtBeginPCDFields, uint32(5)),
		cacheFieldOf(ofSource, "a", itemsOfField(1<<3|1<<4|1<<6, 3, record(brtPCDIString, "x"), record(brtPCDIAMissing, make([]byte, 6)), record(brtBeginPCDIRun, uint16(1), uint32(1), 1.0))), cacheFieldOf(ofSource, "b", itemsOfField(1<<6, 0)), cacheFieldOf(ofSource, "c", itemsOfField(1<<2, 0)),
		cacheFieldOf(ofSource, "d", record(brtBeginPCDFGroup, int32(0), int32(0)), record(brtBeginPCDFGRange), record(brtBeginPCDFGDiscrete, uint32(1)), record(brtPCDIIndex, uint32(0)), record(brtEndPCDFGDiscrete), record(brtEndPCDFGroup)), cacheFieldOf(1<<8, "e"),
		record(brtEndPCDFields), record(brtEndPivotCacheDef))
}

// fuzzParts returns a part of each kind that holds each of its records.
func fuzzParts() [][]byte {
	join := func(records ...[]byte) []byte {
		var out []byte
		for _, r := range records {
			out = append(out, r...)
		}
		return out
	}
	color := []byte{5, 255, 0, 0, 255, 0, 0, 255}
	low := record(brtCFVO, uint32(2), 0.0, uint32(1), uint32(1), uint32(0))
	low14 := record(brtCFVO14, uint32(0), uint32(2), 0.0, uint32(1), uint32(1), uint32(0))
	icon := record(brtCFIcon, uint32(0), uint32(0), uint32(1))
	formula := func(col uint32, tokens, extra []byte) []byte {
		return record(brtFmlaNum, col, uint32(0), 1.0, uint16(0), parsedFormula(tokens, extra))
	}
	return [][]byte{
		join(record(brtBeginBook), record(brtFileVersion, make([]byte, 16), "xl", "7", "4", "1"), record(brtWbProp, uint32(1)), record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(1), "rId1", "S"), record(brtEndBundleShs),
			record(brtCalcProp, make([]byte, 24), uint16(1)), record(brtBeginPivotCacheIDs), record(brtBeginPivotCacheID, uint32(1), "rId2"), record(brtEndPivotCacheIDs), record(brtEndBook)),
		join(record(brtBeginSst), record(brtSSTItem, uint8(0), "a_x0041_\x01"), record(brtSSTItem, uint8(1), "abc", uint32(2), uint16(1), uint16(1), uint16(2), uint16(2)), record(brtEndSst)),
		fuzzStyles(),
		join(record(brtBeginStyleSheet), record(brtBeginFills), record(brtFill, uint32(0x28), color, color, uint32(1), make([]byte, 40), uint32(1), color, 0.5), record(brtEndFills),
			record(brtBeginBorders), record(brtBorder, uint8(3), make([]byte, 50)), record(brtEndBorders), record(brtBeginCellXFs), record(brtXF, make([]byte, 12), uint32(0xFFFF)), record(brtEndCellXFs),
			record(brtBeginDXFs), record(brtDXF, uint16(0), uint16(0), uint16(3), prop(propGradient, make([]byte, 44)), prop(propStop, uint16(0), 0.5, color), prop(propTop, color, uint16(1))), record(brtEndDXFs),
			record(brtBeginTableStyles), record(brtBeginTableStyle, uint16(2), uint32(1), "T"), record(brtTableStyleElement, uint32(1), uint32(1), uint32(0)), record(brtEndTableStyle), record(brtEndTableStyles),
			record(brtFRTBegin, uint32(0)), record(brtDXF14, uint32(0), uint16(0), uint16(0), uint16(1), prop(propTextColor, color)), record(brtFRTEnd), record(brtEndStyleSheet)),
		join(record(brtBeginSheet), record(brtWsProp, make([]byte, 23)), height, record(brtBeginUserShViews), record(brtMargins, make([]byte, 48)), record(brtEndUserShViews), filterOf([4]uint32{}, 0), record(brtBeginColInfos), record(brtColInfo, make([]byte, 18)), record(brtBeginSheetData), rowOf(0),
			record(brtCellMeta, int32(1)), record(brtCellRk, uint32(3), uint32(1), uint32(1)), record(shortCells, uint32(0)), record(brtCellRString, uint32(9), uint32(0), uint8(1), "ab", uint32(1), uint16(1), uint16(1)),
			record(brtFmlaNum, uint32(10), uint32(0), 1.5, make([]byte, 10)), record(brtEndSheetData), record(brtBeginMergeCells), record(brtMergeCell, make([]byte, 16)), record(brtEndMergeCells),
			record(brtHLink, make([]byte, 16), "rId1", "x", "", ""), record(brtMargins, make([]byte, 48)), record(brtPageSetup, make([]byte, 32), uint16(0xFFFF)), record(brtBeginHeaderFooter, uint16(3), "a", "b", "c", "d", "e", "f"),
			record(brtBeginRwBrk), record(brtBrk, make([]byte, 20)), record(brtEndRwBrk), record(brtDrawing, "rId2"),
			record(brtBeginListParts), record(brtListPart, "rId3"), record(brtEndListParts), record(brtEndSheet)),
		join(record(brtBeginSheet), record(brtBeginSheetData), rowOf(0), formula(0, toks(ref(0, 1|rel), area(0, 1, 0, 1), 0x0F, num(1), str("a"), call(4, 3), 0x19, 0x40, 0, 2, 0x15, 0x13, 0x14, 0x23, le(uint32(2)), 0x03), nil),
			formula(1, toks(0x20, make([]byte, 14), 0x26, make([]byte, 6), 0x41, le(uint16(0x13)), 0x08), slicesConcat(le(uint32(1), uint32(2), uint8(1), uint16(1), uint16('a'), uint8(4), uint8(7), make([]byte, 3)), le(uint32(1)), make([]byte, 16))),
			formula(2, toks(0x3A, le(uint16(14), uint32(1), uint16(2)), 0x3B, le(uint16(11), make([]byte, 12)), 0x11, 0x39, le(uint16(16), uint32(1)), 0x08, 0x18, 0x19, le(uint16(0), uint16(0x10<<2|1), uint32(7), uint16(1), uint16(1)), 0x08), nil),
			formula(3, toks(0x01, le(uint32(0))), le(uint32(3))), record(brtShrFmla, make([]byte, 16), parsedFormula(toks(0x2C, le(uint32(9), uint16(rel|3)), 0x2D, make([]byte, 12), 0x10), nil)), formula(4, toks(0x01, le(uint32(0))), le(uint32(3))),
			formula(5, toks(0x01, le(uint32(0))), le(uint32(5))), record(brtArrFmla, make([]byte, 17), parsedFormula(num(1), nil)), formula(6, toks(0x01, le(uint32(0))), le(uint32(6))), record(brtTable, make([]byte, 33)), record(brtEndSheetData), record(brtEndSheet)),
		join(record(brtBeginSheet), record(brtBeginConditionalFormatting, uint32(4), uint32(0), rangesOf([4]uint32{1, 2, 1, 2}, [4]uint32{})), record(brtBeginCFRule, ruleHead(1, 0, 0, 1, 1, 2, 3, 7), noText, parsedFormula(num(1), nil), parsedFormula(toks(0x4C, le(uint32(1), uint16(rel|1))), nil)), record(brtEndCFRule),
			record(brtBeginCFRule, ruleHead(3, 2, 0, 1, 0, 0), noText), record(brtBeginColorScale), record(brtCFVO, uint32(7), 0.0, uint32(1), uint32(0), uint32(3), parsedFormula(num(1), nil)), low, record(brtColor, color), record(brtColor, color), record(brtEndColorScale), record(brtEndCFRule),
			record(brtBeginCFRule, ruleHead(4, 3, 0, 1, 0, 0), noText), record(brtBeginDatabar, uint8(1), uint8(2), uint8(0)), low, low, record(brtColor, color), record(brtEndDatabar), record(brtFRTBegin, uint32(0)), record(brtCFRuleExt, uint32(0), guidBytes), record(brtFRTEnd), record(brtEndCFRule),
			record(brtBeginCFRule, ruleHead(6, 4, 0, 1, 0, 0), noText), record(brtBeginIconSet, uint32(0), uint16(6)), low, low, low, record(brtEndIconSet), record(brtEndCFRule), record(brtEndConditionalFormatting), record(brtEndSheet)),
		join(record(brtBeginSheet), record(brtFRTBegin, uint32(0)), record(brtBeginConditionalFormattings), record(brtBeginConditionalFormatting14, ofFormat(rangesOf([4]uint32{})), uint32(3), uint32(0)),
			record(brtBeginCFRule14, ofFormat(nil, num(1)), ruleHead(4, 3, 0, 1, 0, 0, 3), uint32(0), guidBytes, uint32(1), "a"), record(brtBeginDatabar14, uint32(0), uint8(0), uint8(90), uint8(0), uint8(2), uint8(1), uint16(0)),
			record(brtCFVO14, ofFormat(nil, num(1)), uint32(7), 0.0, uint32(1), uint32(0), uint32(3)), low14, record(brtColor14, uint32(0), color), record(brtColor14, uint32(0), color), record(brtEndDatabar14), record(brtEndCFRule14),
			record(brtBeginCFRule14, uint32(0), ruleHead(6, 4, 0, 1, 0, 0), uint32(0), guidBytes, uint32(1), noText), record(brtBeginIconSet14, uint32(0), uint32(0), uint16(7)), low14, low14, low14, icon, icon, icon, record(brtEndIconSet14), record(brtEndCFRule14),
			record(brtBeginCFRule14, uint32(0), ruleHead(3, 2, 0, 1, 0, 0), uint32(0), guidBytes, uint32(1), noText), record(brtBeginColorScale14, uint32(0)), low14, low14, record(brtColor14, uint32(0), color), record(brtColor14, uint32(0), color), record(brtEndColorScale14), record(brtEndCFRule14), record(brtEndConditionalFormatting14), record(brtEndConditionalFormattings), record(brtFRTEnd),
			record(brtFRTBegin, uint32(0)), record(brtBeginSparklineGroups), record(brtBeginSparklineGroup, ofFormat(nil, ref(1, 1)), uint16(0x1FFD), bytes.Repeat(color, 8), 1.0, 2.0, 0.75, uint32(1)), record(brtBeginSparklines),
			record(brtSparkline, ofFormat(rangesOf([4]uint32{}), ref(1, 1))), record(brtEndSparklines), record(brtEndSparklineGroup), record(brtEndSparklineGroups), record(brtFRTEnd), record(brtEndSheet)),
		join(record(brtBeginBook), record(353), record(brtSupBookSrc, "rIdX"), record(brtSupSelf), record(brtSupSame), record(brtSupAddin), record(brtExternSheet, uint32(1), make([]byte, 12)), record(354),
			record(brtName, uint32(1<<5), uint8(0), uint32(0), "Print_Area", parsedFormula(toks(0x3A, make([]byte, 8)), nil)), record(brtName, uint32(1<<17), uint8(0), uint32(math.MaxUint32), "f", parsedFormula([]byte{0x1C, 0x1D}, nil)), record(brtEndBook)),
		join(record(brtBeginSupBook, uint16(0), "rId1", ""), record(brtSupTabs, uint32(2), "a", "b"), record(brtSupNameStart, "n"), record(brtEndSupBook)),
		join(tableOf(1), filterOf([4]uint32{}, 0), record(brtBeginListCols, uint32(1)), record(brtBeginListCol, make([]byte, 24), uint32(0), "c"), record(brtEndListCols), record(brtTableStyleClient, uint16(15), "s"), record(brtEndList)),
		join(record(brtBeginComments), record(brtBeginCommentAuthors), record(brtCommentAuthor, "a"), record(brtEndCommentAuthors), record(brtBeginCommentList), commentOf(0, 1, 1), record(brtCommentText, uint8(1), "ab", uint32(1), uint16(1), uint16(1)), record(brtEndComment), record(brtEndCommentList), record(brtEndComments)),
		join(record(brtBeginMetadata), record(brtBeginEsmdtinfo, uint32(1)), record(brtMdtinfo, uint64(0), "XLMDX"), record(brtEndEsmdtinfo), record(brtBeginEsstr, uint32(1)), record(brtStr, "a"), record(brtEndEsstr),
			record(brtBeginEsmdx, uint32(4)), record(brtBeginMdx, uint32(0), uint32(2)), record(brtBeginMdxTuple, make([]byte, 12), uint16(3), "en-US"), record(57), record(brtEndMdx), record(brtBeginMdx, uint32(0), uint32(3)), record(brtBeginMdxSet, make([]byte, 12)), record(brtEndMdx),
			record(brtBeginMdx, uint32(0), uint32(6)), record(brtBeginMdxMbrProp, make([]byte, 8)), record(brtEndMdx), record(brtBeginMdx, uint32(0), uint32(7)), record(brtBeginMdxKPI, uint32(0), uint32(1), uint32(0)), record(brtEndMdx), record(brtEndEsmdx),
			record(brtBeginEsfmd, uint32(1), "XLDAPR"), record(brtBeginFmd), record(53), record(brtEndEsfmd), record(brtBeginEsmdb, uint64(1)), record(brtMdb, uint32(1), uint64(1)), record(brtEndEsmdb), record(brtEndMetadata)),
		join(record(brtACBegin, uint16(1), uint32(0x80001000)), record(3072, make([]byte, 16)), record(brtACEnd), viewOf(0, 0), record(brtBeginSXLocation, make([]byte, 36)), record(brtBeginSXVDs, uint32(1)), record(brtBeginSXVD, uint32(15), make([]byte, 16)), record(brtBeginSXVIs, uint32(1)), record(brtBeginSXVI, make([]byte, 7)), record(brtEndSXVIs), record(brtEndSXVD), record(brtEndSXVDs),
			record(brtBeginISXVDRws, uint32(1), int32(-2)), record(brtBeginSXLIRws, uint32(1)), record(brtBeginSXLI, uint32(0), uint32(2), uint32(0)), record(brtBeginISXVIs, uint32(0), uint32(1)), record(brtEndSXLI), record(brtEndSXLIRws), record(brtBeginISXVDCols, uint32(1), int32(0)), record(brtBeginSXLICols, uint32(0)), record(brtEndSXLICols),
			record(brtBeginSXPIs, uint32(1)), record(brtBeginSXPI, make([]byte, 13)), record(brtEndSXPIs), record(brtBeginSXDIs, uint32(1)), record(brtBeginSXDI, make([]byte, 24), uint8(1), "a"), record(brtEndSXDIs), record(brtTableStyleClient, uint16(0), "s"), record(brtEndSXView)),
		fuzzCache(),
		join(record(brtBeginPivotCacheRecords, uint32(2)), record(brtPCRRecord, uint32(0), 1.5, dateOf(2024, 1, 2, 3), "a"), record(brtPCRRecordDt), record(brtPCDIMissing), record(brtPCDIBoolean, uint8(1)), record(brtPCDIError, uint8(7)), record(brtPCDIDatetime, dateOf(1900, 1, 0, 3)), record(brtEndPivotCacheRecords)),
	}
}
