package xlsb

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// flagWord is a word of flags of a record.
type flagWord struct {
	name string
	// from and bits are the first bit tried and the one after the last.
	from, bits int
	// beside are the flags each is tried beside.
	beside uint32
	// part returns the records of a part whose record has flags.
	part func(flags uint32) []byte
	// gives is what each flag changes ([changes]), by its bit. The others
	// change nothing.
	gives map[int]string
}

// traits lists the elements below el, their attributes and their text.
func traits(el *ooxml.Element) []string {
	var out []string
	for _, c := range el.Children {
		out = append(out, c.Local)
		if c.Text != "" {
			out = append(out, c.Local+"="+c.Text)
		}
		for _, a := range c.Attrs {
			out = append(out, c.Local+"@"+a.Name.Local+"="+a.Value)
		}
		out = append(out, traits(c)...)
	}
	return out
}

// changes returns what of is without, each after a minus, then what with has
// more than it, each after a plus, in their order.
func changes(of, with []string) string {
	var out []string
	with = slices.Clone(with)
	for _, s := range of {
		if i := slices.Index(with, s); i >= 0 {
			with = slices.Delete(with, i, i+1)
			continue
		}
		out = append(out, "-"+s)
	}
	for _, s := range with {
		out = append(out, "+"+s)
	}
	return strings.Join(out, " ")
}

// TestFlags sets one flag at a time in each word of flags of the records, and
// checks that it gives what it stands for and nothing else, and that one of no
// use gives nothing.
func TestFlags(t *testing.T) {
	t.Parallel()
	const refused = "refused"
	sheet := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginSheet), slicesConcat(records...), record(brtEndSheet))
	}
	book := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginBook), slicesConcat(records...), record(brtEndBook))
	}
	styles := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginStyleSheet), slicesConcat(records...), record(brtEndStyleSheet))
	}
	// The cell A1 of the first sheet of [formulaPackage], whose formula is
	// tokens.
	formula := func(tokens []byte) []byte {
		return sheet(record(brtBeginSheetData), rowOf(0), record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), parsedFormula(tokens, nil)), record(brtEndSheetData))
	}
	list := func(flags uint32) []byte {
		return formula(le(uint8(0x18), uint8(0x19), uint16(0), uint16(flags), uint32(7), uint16(0), uint16(2))) //nolint:gosec // a word of 16 bits
	}
	colors := func(n int) []byte {
		var out []byte
		for i := range n {
			out = append(out, 3, byte(i), 0, 0, 0, 0, 0, 0) //nolint:gosec // test data
		}
		return out
	}
	format := func(rule ...[]byte) []byte {
		return sheet(formatOf([4]uint32{}), slicesConcat(rule...), record(brtEndCFRule), record(brtEndConditionalFormatting))
	}
	rule := func(kind, condition, param uint32, flags uint32) []byte {
		return format(record(brtBeginCFRule, ruleHead(kind, condition, 0, 1, param, uint16(flags)), noText)) //nolint:gosec // a word of 16 bits
	}
	least := func(typ recordType, header ...any) []byte {
		return record(typ, append(header, uint32(2), 0.0, uint32(1), uint32(1), uint32(0))...)
	}
	blank := uint32(0)
	format14 := func(kind, condition uint32, records ...[]byte) []byte {
		return sheet(extensionOf(record(brtBeginConditionalFormattings), record(brtBeginConditionalFormatting14, ofFormat(rangesOf([4]uint32{})), uint32(1), uint32(0)),
			record(brtBeginCFRule14, blank, ruleHead(kind, condition, noFormat, 1, 0, 0), uint32(0), guidBytes, uint32(0), noText), slicesConcat(records...),
			record(brtEndCFRule14), record(brtEndConditionalFormatting14), record(brtEndConditionalFormattings)))
	}
	view := func(records ...[]byte) []byte {
		return slicesConcat(viewOf(0, 3<<13), slicesConcat(records...), record(brtEndSXView))
	}
	fieldOf := func(first, second uint32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginSXVDs, uint32(1)), record(brtBeginSXVD, first, uint32(0), second, uint64(0)), slicesConcat(more...), record(brtEndSXVD), record(brtEndSXVDs))
	}
	cache := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginPivotCacheDef), slicesConcat(records...), record(brtEndPivotCacheDef))
	}
	cacheField := func(fields ...[]byte) []byte {
		return cache(record(brtBeginPCDFields, uint32(1)), slicesConcat(fields...), record(brtEndPCDFields))
	}
	item := func(value ...[]byte) func(uint32) []byte {
		return func(flags uint32) []byte {
			return cacheField(cacheFieldOf(ofSource, "a", itemsOfField(uint16(flags), 1, value...))) //nolint:gosec // a word of 16 bits
		}
	}
	w16 := func(flags uint32) uint16 { return uint16(flags) } //nolint:gosec // a word of 16 bits
	const (
		// accepted is what a flag gives without which the part is refused.
		accepted = "-" + refused
		dxf      = "+cfRule@"
	)
	words := []flagWord{
		{name: "the date of a workbook", bits: 32, part: func(f uint32) []byte { return book(record(brtWbProp, f, uint32(0), "")) }, gives: map[int]string{0: "+workbookPr@date1904=1"}},
		{name: "the calculation", bits: 16, part: func(f uint32) []byte { return book(record(brtCalcProp, make([]byte, 24), w16(f))) }, gives: map[int]string{0: "+calcPr@fullCalcOnLoad=1"}},
		{name: "a defined name", bits: 32, part: func(f uint32) []byte {
			return book(record(brtName, f, uint8(0), noText, "n", parsedFormula(num(7), nil)))
		}, gives: map[int]string{5: "-definedName@name=n +definedName@name=_xlnm.n", 17: "-definedNames -definedName -definedName=7 -definedName@name=n"}},
		{name: "a sheet", bits: 16, part: func(f uint32) []byte { return sheet(record(brtWsProp, w16(f), make([]byte, 21))) }, gives: map[int]string{8: "+sheetPr +pageSetUpPr +pageSetUpPr@fitToPage=1"}},
		{name: "a view", bits: 16, part: func(f uint32) []byte {
			return sheet(record(brtBeginWsViews), record(brtBeginWsView, w16(f), make([]byte, 28)), record(brtEndWsViews))
		}, gives: map[int]string{1: "+sheetView@showFormulas=1", 4: "-sheetView@showZeros=0", 5: "+sheetView@rightToLeft=1"}},
		{name: "the default row", bits: 16, part: func(f uint32) []byte {
			return sheet(record(brtWsFmtInfo, noText, uint16(8), uint16(300), w16(f), uint16(0)))
		}, gives: map[int]string{0: "+sheetFormatPr@customHeight=1", 1: "+sheetFormatPr@zeroHeight=1"}},
		{name: "columns", bits: 16, part: func(f uint32) []byte {
			return sheet(record(brtBeginColInfos), record(brtColInfo, make([]byte, 16), w16(f)))
		}, gives: map[int]string{0: "+col@hidden=1"}},
		{name: "a row", bits: 16, part: func(f uint32) []byte {
			return sheet(height, record(brtBeginSheetData), record(brtRowHdr, uint32(0), uint32(5), uint16(300), w16(f), uint8(0), uint32(0)))
		}, gives: map[int]string{
			0: "+row@thickTop=1", 1: "+row@thickBot=1", 12: "+row@hidden=1", 13: "+row@ht=15 +row@customHeight=1", 14: "+row@s=5 +row@customFormat=1",
		}},
		{name: "what prints", bits: 16, part: func(f uint32) []byte { return sheet(record(brtPrintOptions, w16(f))) }, gives: map[int]string{
			0: "+printOptions +printOptions@horizontalCentered=1", 1: "+printOptions +printOptions@verticalCentered=1", 2: "+printOptions +printOptions@headings=1", 3: "+printOptions +printOptions@gridLines=1",
		}},
		{name: "the page", bits: 16, part: pageOf(sheet), gives: map[int]string{
			0: "+pageSetup@pageOrder=overThenDown", 1: "-pageSetup@orientation=portrait +pageSetup@orientation=landscape", 3: "+pageSetup@blackAndWhite=1", 4: "+pageSetup@draft=1", 5: "+pageSetup@cellComments=asDisplayed",
			6: "-pageSetup@orientation=portrait", 7: "+pageSetup@firstPageNumber=3 +pageSetup@useFirstPageNumber=1", 9: "+pageSetup@errors=blank", 10: "+pageSetup@errors=dash",
		}},
		{name: "the page and its comments", from: 8, bits: 9, beside: 1 << 5, part: pageOf(sheet), gives: map[int]string{8: "-pageSetup@cellComments=asDisplayed +pageSetup@cellComments=atEnd"}},
		{name: "the page of a chart sheet", bits: 16, part: func(f uint32) []byte {
			return sheet(record(brtCsPageSetup, uint32(9), make([]byte, 12), uint16(3), w16(f), noText))
		}, gives: map[int]string{
			0: "-pageSetup@orientation=portrait +pageSetup@orientation=landscape", 2: "+pageSetup@blackAndWhite=1", 3: "-pageSetup@orientation=portrait", 4: "+pageSetup@firstPageNumber=3 +pageSetup@useFirstPageNumber=1",
			5: "+pageSetup@draft=1",
		}},
		{name: "headers", bits: 16, part: func(f uint32) []byte {
			return sheet(record(brtBeginHeaderFooter, w16(f), [6]uint32{noText, noText, noText, noText, noText, noText}))
		}, gives: map[int]string{
			0: "+headerFooter@differentOddEven=1", 1: "+headerFooter@differentFirst=1", 2: "-headerFooter@scaleWithDoc=0", 3: "-headerFooter@alignWithMargins=0",
		}},
		{name: "a string", bits: 8, part: func(f uint32) []byte {
			return slicesConcat(record(brtBeginSst), record(brtSSTItem, uint8(f), "ab", uint32(1), uint16(1), uint16(0)), record(brtEndSst)) //nolint:gosec // a byte
		}, gives: map[int]string{0: "-t=ab +r +t=a +r +t +t=b"}},
		{name: "a font", bits: 16, part: func(f uint32) []byte {
			return styles(record(brtBeginFonts), record(brtFont, uint16(220), w16(f), uint16(400), make([]byte, 15), "f"))
		}, gives: map[int]string{1: "+i", 3: "+strike"}},
		{name: "a border", bits: 8, part: func(f uint32) []byte {
			return styles(record(brtBeginBorders), record(brtBorder, uint8(f), make([]byte, 50)))
		}, //nolint:gosec // a byte
			gives: map[int]string{0: "+border@diagonalDown=1", 1: "+border@diagonalUp=1"}},
		{name: "an alignment", bits: 32, part: func(f uint32) []byte { return styles(record(brtBeginCellXFs), record(brtXF, make([]byte, 12), f)) }, gives: map[int]string{
			0: "+alignment@horizontal=left", 1: "+alignment@horizontal=center", 2: "+alignment@horizontal=fill", 3: "-alignment@vertical=top +alignment@vertical=center", 4: "-alignment -alignment@vertical=top",
			5: "-alignment@vertical=top +alignment@vertical=distributed", 6: "+alignment@wrapText=1", 8: "+alignment@shrinkToFit=1", 10: "+alignment@readingOrder=1", 11: "+alignment@readingOrder=2",
			13: "+protection +protection@hidden=1",
		}},
		{name: "a cell style", bits: 16, part: func(f uint32) []byte {
			return styles(record(brtBeginStyles), record(brtStyle, uint32(0), w16(f), uint8(4), uint8(0), "s"))
		}, gives: map[int]string{0: "+cellStyle@builtinId=4"}},
		{name: "a table style", bits: 16, part: func(f uint32) []byte {
			return styles(record(brtBeginTableStyles), record(brtBeginTableStyle, w16(f), uint32(0), "s"))
		}, gives: map[int]string{1: "-tableStyle@pivot=0", 2: "-tableStyle@table=0"}},
		{name: "the style of a table", bits: 16, part: func(f uint32) []byte {
			return slicesConcat(tableOf(1), record(brtTableStyleClient, w16(f), noText), record(brtEndList))
		}, gives: map[int]string{
			0: "+tableStyleInfo@showFirstColumn=1", 1: "+tableStyleInfo@showLastColumn=1", 2: "+tableStyleInfo@showRowStripes=1", 3: "+tableStyleInfo@showColumnStripes=1",
		}},
		{name: "the style of a pivot table", bits: 16, part: func(f uint32) []byte { return view(record(brtTableStyleClient, w16(f), noText)) }, gives: map[int]string{
			1: "+pivotTableStyleInfo@showLastColumn=1", 2: "+pivotTableStyleInfo@showRowStripes=1", 3: "+pivotTableStyleInfo@showColStripes=1", 4: "+pivotTableStyleInfo@showRowHeaders=1", 5: "+pivotTableStyleInfo@showColHeaders=1",
		}},
		{name: "a table in a formula", bits: 16, part: list, gives: map[int]string{
			0: "-f=Sales[] +f=Sales[Year]", 1: "-f=Sales[] +f=Sales[[Year]:[Sum]]", 2: "-f=Sales[] +f=Sales[#All]", 3: "-f=Sales[] +f=Sales[#Headers]", 4: "-f=Sales[] +f=Sales[#Data]", 5: "-f=Sales[] +f=Sales[#Totals]",
			6: "-f=Sales[] +f=Sales[#This Row]", 12: "-f=Sales[] +f=#REF!", 13: "-f=Sales[]",
		}},
		{name: "the spaces of a table in a formula", from: 7, bits: 9, beside: 1 | 1<<2, part: list, gives: map[int]string{
			7: "-f=Sales[[#All],[Year]] +f=Sales[ [#All],[Year] ]", 8: "-f=Sales[[#All],[Year]] +f=Sales[[#All], [Year]]",
		}},
		{name: "a cell in a formula", from: 14, bits: 16, part: func(f uint32) []byte { return formula(ref(0, w16(f))) }, gives: map[int]string{14: "-f=$A$1 +f=A$1", 15: "-f=$A$1 +f=$A1"}},
		{name: "a rule", bits: 16, part: func(f uint32) []byte { return rule(ruleExpression, whenBlank, 0, f) }, gives: map[int]string{1: dxf + "stopIfTrue=1"}},
		{name: "a rule of the top", bits: 16, part: func(f uint32) []byte { return rule(ruleTop, whenTop, 5, f) }, gives: map[int]string{1: dxf + "stopIfTrue=1", 3: dxf + "bottom=1", 4: dxf + "percent=1"}},
		{name: "a rule on the average", from: 2, bits: 3, part: func(f uint32) []byte { return rule(ruleExpression, whenAboveAverage, 0, f) }, gives: map[int]string{
			2: "-cfRule@type=expression +cfRule@type=aboveAverage +cfRule@dxfId=0",
		}},
		{name: "a data bar", bits: 16, part: func(f uint32) []byte {
			// The color of the bar and that of its axis, with those the flags say.
			n := 2
			for _, given := range []uint32{1, 1 << 2, 1 | 1<<3} {
				if f&given == given {
					n++
				}
			}
			records := slicesConcat(record(brtBeginDatabar14, blank, uint8(0), uint8(100), uint8(1), uint8(0), uint8(0), w16(f)), least(brtCFVO14, blank), least(brtCFVO14, blank))
			for c := range slices.Chunk(colors(n), 8) {
				records = append(records, record(brtColor14, blank, c)...)
			}
			return format14(ruleDataBar, whenBar, records, record(brtEndDatabar14))
		}, gives: map[int]string{
			0: "-axisColor@indexed=1 +dataBar@border=1 +borderColor +borderColor@indexed=1 +axisColor@indexed=2", 1: "-dataBar@gradient=0",
			2: "-dataBar@negativeBarColorSameAsPositive=1 -axisColor@indexed=1 +negativeFillColor +negativeFillColor@indexed=1 +axisColor@indexed=2", 3: "+dataBar@negativeBarBorderColorSameAsPositive=0",
		}},
		{name: "icons", bits: 16, part: func(f uint32) []byte {
			return format(record(brtBeginCFRule, ruleHead(ruleIconSet, whenIcon, 0, 1, 0, 0), noText), record(brtBeginIconSet, uint32(0), w16(f)), bytes.Repeat(least(brtCFVO), 3), record(brtEndIconSet))
		}, gives: map[int]string{1: "+iconSet@showValue=0", 2: "+iconSet@reverse=1"}},
		{name: "icons of the extension", bits: 16, part: func(f uint32) []byte {
			return format14(ruleIconSet, whenIcon, record(brtBeginIconSet14, blank, uint32(0), w16(f)), bytes.Repeat(least(brtCFVO14, blank), 3), bytes.Repeat(record(brtCFIcon, blank, uint32(0), uint32(0)), int(3*(f&1))), record(brtEndIconSet14)) //nolint:gosec // 0 or 3
		}, gives: map[int]string{0: "+iconSet@custom=1" + strings.Repeat(" +cfIcon +cfIcon@iconSet=3Arrows +cfIcon@iconId=0", 3), 1: "+iconSet@showValue=0", 2: "+iconSet@reverse=1"}},
		{name: "sparklines", bits: 16, part: func(f uint32) []byte {
			return sheet(extensionOf(record(brtBeginSparklineGroups), record(brtBeginSparklineGroup, blank, w16(f), colors(8), 9.5, -1.5, 2.25, uint32(0)), record(brtEndSparklineGroup), record(brtEndSparklineGroups)))
		}, gives: map[int]string{
			0: "+sparklineGroup@dateAxis=1", 1: "-sparklineGroup@displayEmptyCellsAs=zero +sparklineGroup@displayEmptyCellsAs=gap", 2: "-sparklineGroup@displayEmptyCellsAs=zero +sparklineGroup@displayEmptyCellsAs=span",
			3: "+sparklineGroup@markers=1", 4: "+sparklineGroup@high=1", 5: "+sparklineGroup@low=1", 6: "+sparklineGroup@first=1", 7: "+sparklineGroup@last=1", 8: "+sparklineGroup@negative=1", 9: "+sparklineGroup@displayXAxis=1",
			10: "+sparklineGroup@displayHidden=1", 11: "-sparklineGroup@maxAxisType=custom -sparklineGroup@manualMax=9.5", 12: "-sparklineGroup@minAxisType=custom -sparklineGroup@manualMin=-1.5",
			13: "-sparklineGroup@maxAxisType=custom -sparklineGroup@manualMax=9.5 +sparklineGroup@maxAxisType=group", 14: "-sparklineGroup@minAxisType=custom -sparklineGroup@manualMin=-1.5 +sparklineGroup@minAxisType=group",
			15: "+sparklineGroup@rightToLeft=1",
		}},
		{name: "the header of an extension", bits: 32, beside: 1 << 1, part: headerOf(sheet), gives: map[int]string{
			0: "-sqref=B2 +f +sqref=A1", 2: "+f +f=7", 3: "-sqref=B2 +f +sqref=A1",
		}},
		{name: "the ranges of the header of an extension", from: 1, bits: 2, part: headerOf(sheet), gives: map[int]string{1: "-f -sqref=A1 +sqref=B2"}},
		{name: "a pivot table", bits: 32, part: func(f uint32) []byte { return slicesConcat(viewOf(f, 0), record(brtEndSXView)) }, gives: map[int]string{20: "+pivotTableDefinition@showDrill=0"}},
		{name: "the totals of a pivot table", bits: 32, part: func(f uint32) []byte { return slicesConcat(viewOf(0, f), record(brtEndSXView)) }, gives: map[int]string{
			13: "-pivotTableDefinition@rowGrandTotals=0", 14: "-pivotTableDefinition@colGrandTotals=0",
		}},
		{name: "a pivot field", bits: 32, part: func(f uint32) []byte { return view(fieldOf(f, 0)) }, gives: map[int]string{
			8: "-pivotField@defaultSubtotal=0", 9: "+pivotField@sumSubtotal=1", 10: "+pivotField@countASubtotal=1", 11: "+pivotField@avgSubtotal=1", 12: "+pivotField@maxSubtotal=1", 13: "+pivotField@minSubtotal=1",
			14: "+pivotField@productSubtotal=1", 15: "+pivotField@countSubtotal=1", 16: "+pivotField@stdDevSubtotal=1", 17: "+pivotField@stdDevPSubtotal=1", 18: "+pivotField@varSubtotal=1", 19: "+pivotField@varPSubtotal=1",
			28: "-pivotField@compact=0",
		}},
		{name: "how a pivot field shows", bits: 32, part: func(f uint32) []byte { return view(fieldOf(0, f)) }, gives: map[int]string{
			5: "-pivotField@showAll=0", 6: "-pivotField@outline=0", 7: "+pivotField@insertBlankRow=1", 8: "-pivotField@subtotalTop=0", 12: "+pivotField@sortType=descending", 19: "+pivotField@multipleItemSelectionAllowed=1",
		}},
		{name: "the order of a pivot field", from: 13, bits: 14, beside: 1 << 12, part: func(f uint32) []byte { return view(fieldOf(0, f)) }, gives: map[int]string{13: "-pivotField@sortType=descending +pivotField@sortType=ascending"}},
		{name: "a field on rows", bits: 8, part: func(f uint32) []byte { return view(fieldOf(f, 0), record(brtBeginISXVDRws, uint32(1), uint32(0))) }, gives: map[int]string{0: accepted}},
		{name: "a field on columns", bits: 8, part: func(f uint32) []byte { return view(fieldOf(f, 0), record(brtBeginISXVDCols, uint32(1), uint32(0))) }, gives: map[int]string{1: accepted}},
		{name: "a field on pages", bits: 8, part: func(f uint32) []byte {
			return view(fieldOf(f, 0), record(brtBeginSXPIs, uint32(1)), record(brtBeginSXPI, uint32(0), uint32(0x001000FE)), record(brtEndSXPIs))
		}, gives: map[int]string{2: accepted}},
		{name: "a field of data", bits: 8, part: func(f uint32) []byte {
			return view(fieldOf(f, 0), record(brtBeginSXDIs, uint32(1)), record(brtBeginSXDI, make([]byte, 25)), record(brtEndSXDIs))
		}, gives: map[int]string{3: accepted}},
		{name: "a pivot item", bits: 16, part: func(f uint32) []byte {
			return view(fieldOf(0, 0, record(brtBeginSXVIs, uint32(1)), record(brtBeginSXVI, uint8(0), w16(f), uint32(0), noText), record(brtEndSXVIs)))
		}, gives: map[int]string{0: "+item@h=1"}},
		{name: "a cache field", bits: 16, part: func(f uint32) []byte { return cacheField(cacheFieldOf(w16(f), "a")) }, gives: map[int]string{
			2: "-cacheField@databaseField=0", 3: "-pivotCacheDefinition -cacheFields -cacheField -cacheField@name=a -cacheField@databaseField=0 +" + refused, 8: "+cacheField@formula=0",
		}},
		{name: "a missing item", bits: 16, part: item(record(brtPCDIMissing)), gives: map[int]string{4: accepted}},
		{name: "a number", bits: 16, part: item(record(brtPCDINumber, 1.0)), gives: map[int]string{2: accepted, 6: accepted}},
		{name: "a text", bits: 16, part: item(record(brtPCDIString, "s")), gives: map[int]string{3: accepted}},
		{name: "a date", bits: 16, part: item(record(brtPCDIDatetime, dateOf(2024, 1, 2, 3))), gives: map[int]string{2: accepted}},
		{name: "the source of a cache", bits: 24, part: func(f uint32) []byte { return cache(sourceOf(f)) }, gives: map[int]string{
			0: "-worksheetSource@ref=A1 +worksheetSource@name=n", 8: "-pivotCacheDefinition -cacheSource -cacheSource@type=worksheet -worksheetSource -worksheetSource@ref=A1 +" + refused,
			16: "-pivotCacheDefinition -cacheSource -cacheSource@type=worksheet -worksheetSource -worksheetSource@ref=A1 +" + refused, 17: "+worksheetSource@sheet=S",
		}},
		{name: "the name a cache is of", from: 8, bits: 9, beside: 1, part: func(f uint32) []byte { return cache(sourceOf(f)) }, gives: map[int]string{8: "-worksheetSource@name=n +worksheetSource@name=_xlnm.n"}},
		{name: "a format of cube values", from: 1, bits: 16, beside: 1, part: tupleOf, gives: map[int]string{1: "+t@ct=c"}},
		{name: "a currency of cube values", bits: 1, beside: 1 << 1, part: tupleOf, gives: map[int]string{0: "+t@ct=c"}},
	}
	for _, w := range words {
		t.Run(w.name, func(t *testing.T) {
			t.Parallel()
			read := func(flags uint32) []string {
				pkg, book := formulaPackage(t)
				if _, err := pkg.ParseXML(context.Background(), "xl/workbook.bin", nil); err != nil {
					t.Fatal(err)
				}
				root, err := readPart(context.Background(), book, w.part(flags))
				if err != nil {
					return []string{refused}
				}
				return traits(&ooxml.Element{Children: []*ooxml.Element{root}})
			}
			without := read(w.beside)
			for bit := w.from; bit < w.bits; bit++ {
				if w.beside&(1<<bit) != 0 {
					continue
				}
				got := changes(without, read(w.beside|1<<bit))
				want := w.gives[bit]
				if want == accepted {
					// What was refused is read, whatever it is.
					got, _, _ = strings.Cut(got, " ")
				}
				if got != want {
					t.Errorf("the bit %d gives\n%s\nwant\n%s", bit, got, want)
				}
			}
			for bit := range w.gives {
				if bit < w.from || bit >= w.bits {
					t.Errorf("the bit %d is not tried", bit)
				}
			}
		})
	}
}

// pageOf returns the sheet that sheet makes of a page setup of flags.
func pageOf(sheet func(...[]byte) []byte) func(uint32) []byte {
	return func(flags uint32) []byte {
		return sheet(record(brtPageSetup, uint32(9), make([]byte, 16), uint32(3), uint64(0), uint16(flags), noText)) //nolint:gosec // a word of 16 bits
	}
}

// headerOf returns the sheet that sheet makes of a sparkline, in the cell B2 and
// of the formula 7 where the flags of its header say it has them.
func headerOf(sheet func(...[]byte) []byte) func(uint32) []byte {
	return func(flags uint32) []byte {
		header := le(flags)
		if flags&(1<<1) != 0 {
			header = append(header, ofFormat(rangesOf([4]uint32{1, 1, 1, 1}))[4:]...)
		}
		if flags&(1<<2) != 0 {
			header = append(header, ofFormat(nil, num(7))[4:]...)
		}
		return sheet(extensionOf(record(brtBeginSparklineGroups), record(brtBeginSparklineGroup, uint32(0), uint16(0), bytes.Repeat([]byte{3, 0, 0, 0, 0, 0, 0, 0}, 8), 0.0, 0.0, 0.0, uint32(0)),
			record(brtBeginSparklines), record(brtSparkline, header), record(brtEndSparklines), record(brtEndSparklineGroup), record(brtEndSparklineGroups)))
	}
}

// sourceOf returns the source of a pivot cache, with the fields its flags say it
// has.
func sourceOf(flags uint32) []byte {
	fields := le(uint16(flags), uint8(flags>>16)) //nolint:gosec // 24 bits
	if flags&(1<<17) != 0 {
		fields = append(fields, le("S")...)
	}
	if flags&(1<<16) != 0 {
		fields = append(fields, le("rId1")...)
	}
	if flags&1 != 0 {
		fields = append(fields, le("n")...)
	} else {
		fields = append(fields, make([]byte, 16)...)
	}
	return slicesConcat(record(brtBeginPCDSource, uint32(0), uint32(0)), record(brtBeginPCDSRange, fields), record(brtEndPCDSource))
}

// tupleOf returns metadata whose one cube function has a tuple of flags.
func tupleOf(flags uint32) []byte {
	return slicesConcat(record(brtBeginMetadata), record(brtBeginEsstr, uint32(1)), record(brtStr, "s"), record(brtEndEsstr), record(brtBeginEsmdx, uint32(1)), record(brtBeginMdx, uint32(0), uint32(1)),
		record(brtBeginMdxTuple, uint32(1), uint64(0), uint16(flags), "c"), record(brtEndMdx), record(brtEndEsmdx), record(brtEndMetadata)) //nolint:gosec // a word of 16 bits
}
