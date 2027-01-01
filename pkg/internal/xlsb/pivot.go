package xlsb

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// relPivotRecords is the relationship of a pivot cache to its records (ECMA-376
// Part 1, 12.3.13).
const relPivotRecords = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/pivotCacheRecords"

// The names of what a pivot table holds, by their numbers, "" for the default:
// the kinds of its items and lines, the functions and the displays of its data,
// and the sources of its cache ([MS-XLSB] 2.5.105 PivotItemType, 2.5.28
// DataConsolidationFunction, 2.5.134 ShowDataAs and 2.4.166 BrtBeginPCDSource;
// ECMA-376 Part 1, 18.18.43, 18.18.17, 18.18.70 and 18.18.79).
var (
	pivotItemTypes = [...]string{"", "default", "sum", "countA", "avg", "max", "min", "product", "count", "stdDev", "stdDevP", "var", "varP", "grand", "blank"}
	dataFunctions  = [...]string{"", "count", "average", "max", "min", "product", "countNums", "stdDev", "stdDevp", "var", "varp"}
	dataDisplays   = [...]string{"", "difference", "percent", "percentDiff", "runTotal", "percentOfRow", "percentOfCol", "percentOfTotal", "index"}
	cacheSources   = [...]string{"worksheet", "external", "consolidation", "scenario"}
)

// pivotSubtotals are the subtotals of a field by their bits, past that of the
// default one ([MS-XLSB] 2.4.273 BrtBeginSXVD; ECMA-376 Part 1, 18.10.1.69).
var pivotSubtotals = [...]string{
	"sumSubtotal", "countASubtotal", "avgSubtotal", "maxSubtotal", "minSubtotal", "productSubtotal", "countSubtotal", "stdDevSubtotal", "stdDevPSubtotal",
	"varSubtotal", "varPSubtotal",
}

// off sets the attribute local to false when v is not, and leaves it out when
// it is: true is the default of each attribute it is used for.
func (t *tree) off(local string, v bool) {
	if !v {
		t.set(local, "0")
	}
}

// pivotTable reads the record that begins a pivot table ([MS-XLSB] 2.4.278
// BrtBeginSXView).
func (p *part) pivotTable(f *fields) {
	const (
		hideDrill = 1 << 20 // in the first four bytes
		rowGrand  = 1 << 13 // in the next four
		colGrand  = 1 << 14
		// The rest of the flags, the place of the data and the format.
		beforeCache = 4 + 4 + 4 + 4 + 4
	)
	first, second := f.u32(), f.u32()
	f.skip(beforeCache)
	cache := f.u32()
	name, _ := f.text()
	caption, _ := f.text()
	if !p.holds(f, "a pivot table") {
		return
	}
	p.set("name", name)
	p.num("cacheId", cache)
	p.set("dataCaption", caption)
	p.off("rowGrandTotals", second&rowGrand != 0)
	p.off("colGrandTotals", second&colGrand != 0)
	p.off("showDrill", first&hideDrill == 0)
}

// pivotTableRecord reads a record of a pivot table ([MS-XLSB] 2.1.7.40).
func (p *part) pivotTableRecord(typ recordType, f *fields) {
	switch typ {
	case brtBeginSXLocation:
		p.pivotLocation(f)
	case brtBeginSXVDs:
		p.section("pivotFields", brtEndSXVDs)
	case brtBeginSXVD:
		if p.in("pivotFields") {
			p.pivotField(f)
		}
	case brtBeginSXVIs:
		if p.in("pivotField") {
			p.begin("items", brtEndSXVIs)
		}
	case brtBeginSXVI:
		if p.in("items") {
			p.pivotItem(f)
		}
	case brtBeginISXVDRws:
		p.axisFields("rowFields", f)
	case brtBeginISXVDCols:
		p.axisFields("colFields", f)
	case brtBeginSXLIRws:
		p.section("rowItems", brtEndSXLIRws)
	case brtBeginSXLICols:
		p.section("colItems", brtEndSXLICols)
	case brtBeginSXLI:
		if p.in("rowItems") || p.in("colItems") {
			p.pivotLine(f)
		}
	case brtBeginISXVIs: // [MS-XLSB] 2.4.98
		for p.in("i") && p.err == nil {
			item := f.u32()
			if f.short {
				return
			}
			p.begin("x", noEnd)
			if item != 0 {
				p.num("v", item)
			}
			p.end()
		}
	case brtBeginSXPIs:
		p.section("pageFields", brtEndSXPIs)
	case brtBeginSXPI:
		if p.in("pageFields") {
			p.pageField(f)
		}
	case brtBeginSXDIs:
		p.section("dataFields", brtEndSXDIs)
	case brtBeginSXDI:
		if p.in("dataFields") {
			p.dataField(f)
		}
	case brtTableStyleClient:
		p.pivotStyleInfo(f)
	}
}

// pivotLocation reads where a pivot table stands ([MS-XLSB] 2.4.255
// BrtBeginSXLocation), whose records count the rows and the columns of the
// sheet where an .xlsx counts those of the table.
func (p *part) pivotLocation(f *fields) {
	corner := fields{b: f.b}
	top := corner.u32()
	corner.skip(4)
	left := corner.u32()
	area := f.area()
	head, data, column := f.u32(), f.u32(), f.u32()
	rows, columns := f.u32(), f.u32()
	if !p.holds(f, "the place of a pivot table") || !p.leafOfRoot() {
		return
	}
	within := func(v, first uint32) uint32 { return max(v, first) - first }
	p.begin("location", noEnd)
	p.set("ref", area)
	p.num("firstHeaderRow", within(head, top))
	p.num("firstDataRow", within(data, top))
	p.num("firstDataCol", within(column, left))
	if rows != 0 {
		p.num("rowPageCount", rows)
	}
	if columns != 0 {
		p.num("colPageCount", columns)
	}
	p.end()
}

// pivotField reads what a field of a pivot table says ([MS-XLSB] 2.4.273
// BrtBeginSXVD).
func (p *part) pivotField(f *fields) {
	const (
		// In the first four bytes, past the axes of the field.
		defaultSubtotal = 1 << 8
		compact         = 1 << 28
		// In the four after its format.
		showAll       = 1 << 5
		outline       = 1 << 6
		blankRow      = 1 << 7
		subtotalTop   = 1 << 8
		sorted        = 1 << 12
		ascending     = 1 << 13
		multipleItems = 1 << 19
	)
	subtotals := f.u32()
	f.skip(4)
	flags := f.u32()
	if !p.holds(f, "a field of a pivot table") {
		return
	}
	p.begin("pivotField", brtEndSXVD)
	p.off("compact", subtotals&compact != 0)
	p.off("outline", flags&outline != 0)
	p.off("subtotalTop", flags&subtotalTop != 0)
	p.flag("multipleItemSelectionAllowed", flags&multipleItems != 0)
	p.off("showAll", flags&showAll != 0)
	p.flag("insertBlankRow", flags&blankRow != 0)
	switch {
	case flags&sorted == 0:
	case flags&ascending != 0:
		p.set("sortType", "ascending")
	default:
		p.set("sortType", "descending")
	}
	p.off("defaultSubtotal", subtotals&defaultSubtotal != 0)
	for i, name := range pivotSubtotals {
		p.flag(name, subtotals&(defaultSubtotal<<(i+1)) != 0)
	}
}

// pivotItem reads an item of a field ([MS-XLSB] 2.4.277 BrtBeginSXVI), which
// names one of the field's cache unless it is a subtotal.
func (p *part) pivotItem(f *fields) {
	const hidden = 1 << 0
	kind, flags, item := f.u8(), f.u16(), f.u32()
	if !p.holds(f, "an item of a pivot table") {
		return
	}
	p.begin("item", noEnd)
	p.flag("h", flags&hidden != 0)
	if t := named(pivotItemTypes[:], kind); t != "" {
		p.set("t", t)
	} else {
		p.num("x", item)
	}
	p.end()
}

// axisFields reads the fields of an axis ([MS-XLSB] 2.4.97 BrtBeginISXVDRws and
// 2.4.96 BrtBeginISXVDCols), -2 for the place of the data.
func (p *part) axisFields(name string, f *fields) {
	p.section(name, noEnd)
	for range f.u32() {
		x := int32(f.u32()) //nolint:gosec // the bits of a signed field
		if f.short || p.err != nil {
			break
		}
		p.begin("field", noEnd)
		p.set("x", strconv.Itoa(int(x)))
		p.end()
	}
	p.holds(f, "the fields of a pivot table")
	p.end()
}

// pivotLine opens a row or a column of a pivot table ([MS-XLSB] 2.4.252
// BrtBeginSXLI), whose items the next record holds.
func (p *part) pivotLine(f *fields) {
	repeated, kind := f.u16(), f.u8()
	if !p.holds(f, "a line of a pivot table") {
		return
	}
	p.begin("i", brtEndSXLI)
	if t := named(pivotItemTypes[:], kind); t != "" {
		p.set("t", t)
	}
	if repeated != 0 {
		p.num("r", uint32(repeated))
	}
}

// pageField reads a field that chooses the page ([MS-XLSB] 2.4.256
// BrtBeginSXPI).
func (p *part) pageField(f *fields) {
	const everyItem = 0x001000FE
	field, item := f.u32(), f.u32()
	if !p.holds(f, "a page field of a pivot table") {
		return
	}
	p.begin("pageField", noEnd)
	p.num("fld", field)
	if item != everyItem {
		p.num("item", item)
	}
	p.end()
}

// dataField reads a field of the data ([MS-XLSB] 2.4.244 BrtBeginSXDI). A
// display Excel 2010 added is in an extension here as in an .xlsx, where no
// reader of a workbook looks for it.
func (p *part) dataField(f *fields) {
	const (
		// The field and the item a display compares with, and the format.
		beforeName = 4 + 4 + 4
	)
	field, function, display := f.u32(), f.u32(), f.u32()
	f.skip(beforeName)
	name, ok := "", false
	if f.u8() != 0 {
		name, ok = f.text()
	}
	if !p.holds(f, "a data field of a pivot table") {
		return
	}
	p.begin("dataField", noEnd)
	if ok {
		p.set("name", name)
	}
	p.num("fld", field)
	if s := named(dataFunctions[:], function); s != "" {
		p.set("subtotal", s)
	}
	if s := named(dataDisplays[:], display); s != "" {
		p.set("showDataAs", s)
	}
	p.end()
}

// pivotStyleInfo reads the style of a pivot table and the parts of it that
// show ([MS-XLSB] 2.4.849 BrtTableStyleClient; ECMA-376 Part 1, 18.10.1.74
// pivotTableStyleInfo).
func (p *part) pivotStyleInfo(f *fields) {
	const (
		_ = 1 << iota // the first column, which is of a table alone
		lastColumn
		rowStripes
		columnStripes
		rowHeaders
		columnHeaders
	)
	flags := f.u16()
	name, styled := f.text()
	if f.short || !p.leafOfRoot() {
		return
	}
	p.begin("pivotTableStyleInfo", noEnd)
	if styled {
		p.set("name", name)
	}
	p.flag("showRowHeaders", flags&rowHeaders != 0)
	p.flag("showColHeaders", flags&columnHeaders != 0)
	p.flag("showRowStripes", flags&rowStripes != 0)
	p.flag("showColStripes", flags&columnStripes != 0)
	p.flag("showLastColumn", flags&lastColumn != 0)
	p.end()
}

// pivotCacheRecord reads a record of the definition of a pivot cache ([MS-XLSB]
// 2.1.7.38).
func (p *part) pivotCacheRecord(typ recordType, f *fields) {
	switch typ {
	case brtBeginPCDSource: // [MS-XLSB] 2.4.166
		if source := named(cacheSources[:], f.u32()); p.holds(f, "the source of a pivot cache") {
			p.section("cacheSource", brtEndPCDSource)
			p.set("type", source)
		}
	case brtBeginPCDSRange:
		if p.in("cacheSource") {
			p.pivotRange(f)
		}
	case brtBeginPCDFields:
		p.section("cacheFields", brtEndPCDFields)
	case brtBeginPCDField:
		if p.in("cacheFields") {
			p.cacheField(f)
		}
	case brtBeginPCDFAtbl:
		if p.in("cacheField") {
			p.begin("sharedItems", brtEndPCDFAtbl)
			p.itemsOf(f)
		}
	case brtBeginPCDFGroup: // [MS-XLSB] 2.4.135
		parent, base := f.u32(), f.u32()
		if !p.in("cacheField") || !p.holds(f, "the groups of a pivot cache") {
			return
		}
		p.begin("fieldGroup", brtEndPCDFGroup)
		if parent != nullString {
			p.num("par", parent)
		}
		if base != nullString {
			p.num("base", base)
		}
	case brtBeginPCDFGRange:
		if p.in("fieldGroup") {
			p.begin("rangePr", noEnd)
			p.end()
		}
	case brtBeginPCDFGDiscrete:
		if p.in("fieldGroup") {
			p.begin("discretePr", brtEndPCDFGDiscrete)
		}
	case brtPCDIIndex:
		if p.in("discretePr") {
			p.cacheItem(typ, f)
		}
	case brtBeginPCDIRun:
		if p.in("sharedItems") {
			p.cacheRun(f)
		}
	default:
		if p.in("sharedItems") {
			p.cacheItem(typ, f)
		}
	}
}

// pivotRange reads the range or the name a pivot cache is of ([MS-XLSB]
// 2.4.167 BrtBeginPCDSRange).
func (p *part) pivotRange(f *fields) {
	const (
		isName    = 1 << 0
		builtIn   = 1 << 8
		ofBook    = 1 << 16
		ofSheet   = 1 << 17
		thirdByte = 16
	)
	flags := uint32(f.u16())
	flags |= uint32(f.u8()) << thirdByte
	var sheetName, rel string
	if flags&ofSheet != 0 {
		sheetName, _ = f.text()
	}
	if flags&ofBook != 0 {
		rel, _ = f.text()
	}
	where := "ref"
	var source string
	if flags&isName == 0 {
		source = f.area()
	} else {
		where = "name"
		source, _ = f.text()
		if flags&builtIn != 0 {
			source = builtInPrefix + source
		}
	}
	if !p.holds(f, "the source of a pivot cache") {
		return
	}
	p.begin("worksheetSource", noEnd)
	p.set(where, source)
	if flags&ofSheet != 0 {
		p.set("sheet", sheetName)
	}
	p.relation(rel, flags&ofBook != 0)
	p.end()
}

// cacheField opens a field of a pivot cache ([MS-XLSB] 2.4.136
// BrtBeginPCDField).
func (p *part) cacheField(f *fields) {
	const (
		ofSource   = 1 << 2
		hasCaption = 1 << 3
		computed   = 1 << 8
		// The format, the type, the hierarchy, its level and its properties.
		beforeName = 4 + 2 + 4 + 4 + 4
	)
	flags := f.u16()
	f.skip(beforeName)
	name, _ := f.text()
	if flags&hasCaption != 0 {
		f.wide()
	}
	if !p.holds(f, "a field of a pivot cache") {
		return
	}
	p.begin("cacheField", brtEndPCDField)
	p.set("name", name)
	p.off("databaseField", flags&ofSource != 0)
	if flags&computed != 0 {
		// A reader of a workbook asks whether a field is computed, not how: this
		// is the formula Excel offers for a new one.
		p.set("formula", "0")
	}
	kind := brtPCDIString
	if flags&ofSource == 0 {
		kind = notOfSource
	}
	p.cacheKinds = append(p.cacheKinds, kind)
}

// notOfSource stands among the types of the values of the fields for one the
// source lacks, as a group or a computed field.
const notOfSource recordType = 0

// kindBytes is the size of the type of a value.
const kindBytes = 2

// itemsOf reads how the records hold the values of the field open ([MS-XLSB]
// 2.4.131 BrtBeginPCDFAtbl, 2.4.742 BrtPCRRecord): by the number of an item if
// it has items.
func (p *part) itemsOf(f *fields) {
	const (
		dates    = 1 << 2
		hasText  = 1 << 3
		isNumber = 1 << 6
	)
	flags, items := f.u16(), f.u32()
	if !p.holds(f, "the items of a pivot cache") {
		return
	}
	kind := brtPCDIString
	switch {
	case items > 0:
		kind = brtPCDIIndex
	case flags&isNumber != 0:
		kind = brtPCDINumber
	case flags&dates != 0 && flags&hasText == 0:
		kind = brtPCDIDatetime
	}
	if last := len(p.cacheKinds) - 1; p.cacheKinds[last] != notOfSource {
		p.cacheKinds[last] = kind
	}
}

// keepCacheKinds keeps how the records of the cache read hold their values, for
// the part that has them.
func (p *part) keepCacheKinds(*ooxml.Element) {
	// The records hold nothing of a field the source lacks.
	p.cacheKinds = slices.DeleteFunc(p.cacheKinds, func(k recordType) bool { return k == notOfSource })
	p.fail(p.charge.Text(kindBytes * len(p.cacheKinds)))
	if p.w.cacheKinds == nil {
		p.w.cacheKinds = map[string][]recordType{}
	}
	p.w.cacheKinds[partKey(p.w.pkg.RelatedPart(p.ctx, p.key, relPivotRecords))] = p.cacheKinds
}

// pivotRecords finds how the records of a pivot cache hold their values, which
// the definition says: it is read before them.
func (p *part) pivotRecords(*fields) {
	kinds, ok := p.w.cacheKinds[p.key]
	if !ok {
		p.fail(fmt.Errorf("%w: the records of a pivot cache without a definition", office.ErrMalformed))
	}
	p.cacheKinds = kinds
}

// pivotRecordsRecord reads a record of the records of a pivot cache ([MS-XLSB]
// 2.1.7.39), whose values stand in one record or in one each.
func (p *part) pivotRecordsRecord(typ recordType, f *fields) {
	switch typ {
	case brtPCRRecord: // [MS-XLSB] 2.4.742
		p.section("r", noEnd)
		for _, kind := range p.cacheKinds {
			if p.cacheItem(kind, f); p.err != nil {
				return
			}
		}
		p.end()
	case brtPCRRecordDt:
		p.section("r", noEnd)
	default:
		if p.in("r") {
			p.cacheItem(typ, f)
		}
	}
}

// cacheItem reads a value of a pivot cache ([MS-XLSB] 2.4.734 to 2.4.740), or
// one with more to say than it ([MS-XLSB] 2.4.728 to 2.4.733), which comes
// after it. A record that is no value is passed over.
func (p *part) cacheItem(typ recordType, f *fields) {
	if typ >= brtPCDIAMissing && typ <= brtPCDIADatetime {
		typ -= brtPCDIAMissing - brtPCDIMissing
	}
	var name, value string
	switch typ {
	case brtPCDIMissing:
		name = "m"
	case brtPCDINumber:
		v := f.xnum()
		if name, value = "n", double(v); !finite(v) {
			name, value = "e", outOfRange
		}
	case brtPCDIBoolean:
		if name, value = "b", "0"; f.u8() != 0 {
			value = "1"
		}
	case brtPCDIError:
		name, value = "e", errorValue(f.u8())
	case brtPCDIString:
		name = "s"
		value, _ = f.text()
	case brtPCDIDatetime:
		name, value = "d", f.date()
	case brtPCDIIndex:
		name, value = "x", integer(f.u32())
	default:
		return
	}
	if !p.holds(f, "a value of a pivot cache") {
		return
	}
	p.begin(name, noEnd)
	if name != "m" {
		p.set("v", value)
	}
	p.end()
}

// cacheRun reads values of one type that stand in one record ([MS-XLSB] 2.4.147
// BrtBeginPCDIRun).
func (p *part) cacheRun(f *fields) {
	var typ recordType
	switch f.u16() {
	case 0x01:
		typ = brtPCDINumber
	case 0x02:
		typ = brtPCDIString
	case 0x10:
		typ = brtPCDIError
	case 0x20:
		typ = brtPCDIDatetime
	default:
		p.fail(fmt.Errorf("%w: values of a pivot cache of no type", office.ErrMalformed))
		return
	}
	items := f.u32()
	p.holds(f, "the values of a pivot cache")
	for range items {
		if p.err != nil {
			return
		}
		p.cacheItem(typ, f)
	}
}

// date reads a date and its time ([MS-XLSB] 2.5.101 PCDIDateTime). The day 0 of
// January 1900, where a time without a date stands, is the day before the first
// serial, as a reader of a workbook counts from December 30, 1899.
func (f *fields) date() string {
	year, month := f.u16(), f.u16()
	day, hour, minute, second := f.u8(), f.u8(), f.u8(), f.u8()
	if day == 0 {
		year, month, day = 1899, 12, 30
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d", year, month, day, hour, minute, second)
}
