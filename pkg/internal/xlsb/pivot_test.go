package xlsb

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// viewOf returns the record that begins a pivot table.
func viewOf(first, second uint32) []byte {
	return record(brtBeginSXView, first, second, make([]byte, 20), uint32(7), "P", "Values")
}

// TestPivotTable reads each record of a pivot table ([MS-XLSB] 2.1.7.40).
func TestPivotTable(t *testing.T) {
	t.Parallel()
	const grand = 3 << 13
	location := record(brtBeginSXLocation, [4]uint32{2, 6, 1, 3}, uint32(3), uint32(4), uint32(2), uint32(1), uint32(1))
	field := func(subtotals, flags uint32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginSXVD, subtotals, uint32(0), flags, uint64(0)), slicesConcat(more...), record(brtEndSXVD))
	}
	line := func(repeated uint16, kind uint8, items ...uint32) []byte {
		return slicesConcat(record(brtBeginSXLI, repeated, kind, uint8(0), uint32(len(items)), uint32(0)), record(brtBeginISXVIs, items), record(389), record(brtEndSXLI))
	}
	data := func(of, function, display, base uint32, name ...any) []byte {
		return slicesConcat(record(brtBeginSXDI, append([]any{of, function, display, base, make([]byte, 8)}, name...)...), record(294))
	}
	list := func(begin, end recordType, records ...[]byte) []byte {
		return slicesConcat(record(begin, uint32(len(records))), slicesConcat(records...), record(end)) //nolint:gosec // test data
	}
	items := func(records ...[]byte) []byte { return list(brtBeginSXVIs, brtEndSXVIs, records...) }
	item := func(kind uint8) []byte { return record(brtBeginSXVI, kind, uint16(0), uint32(0), noText) }
	// A field on rows, one on columns and two on pages, one of which holds
	// data too.
	fields := list(brtBeginSXVDs, brtEndSXVDs, field(1<<0|1<<8|1<<28, 1<<5|1<<6|1<<8), field(1<<1|1<<8|1<<28, 1<<5|1<<6|1<<8), field(1<<2|1<<8|1<<28, 1<<5|1<<6|1<<8), field(1<<2|1<<3|1<<8|1<<28, 1<<5|1<<6|1<<8, items(item(0), item(1))))
	const shownFields = `<pivotFields><pivotField/><pivotField/><pivotField/><pivotField><items><item x="0"/><item t="default"/></items></pivotField></pivotFields>`
	const open = `<pivotTableDefinition name="P" cacheId="7" dataCaption="Values"`
	for _, tc := range []struct {
		name    string
		view    []byte
		records [][]byte
		want    string
	}{
		{
			"where it stands", viewOf(0, grand),
			[][]byte{location, record(313), record(brtTableStyleClient, uint16(0x3F), "S")},
			`><location ref="B3:D7" firstHeaderRow="1" firstDataRow="2" firstDataCol="1" rowPageCount="1" colPageCount="1"/>` +
				`<pivotTableStyleInfo name="S" showRowHeaders="1" showColHeaders="1" showRowStripes="1" showColStripes="1" showLastColumn="1"/>`,
		},
		{
			"no totals, no buttons and no style", viewOf(1<<20, 0), [][]byte{record(brtTableStyleClient, uint16(1), noText)},
			` rowGrandTotals="0" colGrandTotals="0" showDrill="0"><pivotTableStyleInfo/>`,
		},
		{
			"its fields", viewOf(0, grand),
			[][]byte{
				record(brtBeginSXVDs, uint32(3)),
				field(1<<8|1<<28, 1<<5|1<<6|1<<8, record(brtBeginSXVIs, uint32(2)), record(brtBeginSXVI, uint8(0), uint16(1), uint32(2), noText), record(281), record(brtBeginSXVI, uint8(1), uint16(0), uint32(0xFFFFFFFF), noText), record(brtEndSXVIs)),
				field(0xFFE<<8, 1<<7|1<<12|1<<19), field(1<<8|1<<28, 1<<5|1<<6|1<<8|3<<12), record(brtEndSXVDs),
			},
			`><pivotFields><pivotField><items><item h="1" x="2"/><item t="default"/></items></pivotField>` +
				`<pivotField compact="0" outline="0" subtotalTop="0" multipleItemSelectionAllowed="1" showAll="0" insertBlankRow="1" sortType="descending" defaultSubtotal="0" sumSubtotal="1" countASubtotal="1" avgSubtotal="1" maxSubtotal="1" minSubtotal="1" productSubtotal="1" countSubtotal="1" stdDevSubtotal="1" stdDevPSubtotal="1" varSubtotal="1" varPSubtotal="1"/>` +
				`<pivotField sortType="ascending"/></pivotFields>`,
		},
		{
			"a subtotal in place of the default one", viewOf(0, grand),
			[][]byte{list(brtBeginSXVDs, brtEndSXVDs, field(1<<8|1<<9|1<<28, 1<<5|1<<6|1<<8, items(item(0), item(2))))},
			`><pivotFields><pivotField sumSubtotal="1"><items><item x="0"/><item t="sum"/></items></pivotField></pivotFields>`,
		},
		{
			"its axes", viewOf(0, grand),
			[][]byte{
				fields, record(brtBeginISXVDRws, uint32(2), int32(0), int32(-2)), record(310), record(brtBeginSXLIRws, uint32(2)), line(0, 0, 0, 3), line(1, 13, 1), record(brtEndSXLIRws),
				record(brtBeginISXVDCols, uint32(1), int32(1)), record(312), record(brtBeginSXLICols, uint32(1)), line(0, 0), record(brtEndSXLICols),
				record(brtBeginSXPIs, uint32(2)), record(brtBeginSXPI, uint32(2), uint32(0x001000FE), int32(-1), uint8(0)), record(290), record(brtBeginSXPI, uint32(3), uint32(0), int32(-1), uint8(0)), record(290), record(brtEndSXPIs),
			},
			`>` + shownFields + `<rowFields><field x="0"/><field x="-2"/></rowFields><rowItems><i><x/><x v="3"/></i><i t="grand" r="1"><x v="1"/></i></rowItems>` +
				`<colFields><field x="1"/></colFields><colItems><i/></colItems><pageFields><pageField fld="2"/><pageField fld="3" item="0"/></pageFields>`,
		},
		{
			"its data", viewOf(0, grand),
			[][]byte{fields, list(brtBeginSXDIs, brtEndSXDIs, data(3, 0, 0, 0, uint8(1), "Sum"), data(3, 10, 8, 9, uint8(0)), data(3, 0, 1, 2, uint8(0)))},
			`>` + shownFields + `<dataFields><dataField name="Sum" fld="3"/><dataField fld="3" subtotal="varp" showDataAs="index"/><dataField fld="3" showDataAs="difference"/></dataFields>`,
		},
		{
			"records out of their lists", viewOf(0, grand),
			[][]byte{field(0, 0), record(brtBeginSXVIs), record(brtBeginSXVI, make([]byte, 7)), line(0, 0, 1), record(brtBeginSXPI, make([]byte, 12)), data(0, 0, 0, 0, uint8(0))},
			``,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := readPart(context.Background(), testWorkbook(), slicesConcat(tc.view, slicesConcat(tc.records...), record(brtEndSXView)))
			if err != nil {
				t.Fatal(err)
			}
			want := open + tc.want + "</pivotTableDefinition>"
			if tc.want == "" {
				want = open + "/>"
			}
			if s := show(got); s != want {
				t.Errorf("read as\n%s\nwant\n%s", s, want)
			}
		})
	}

	place := func(corners [4]uint32, head, data, column uint32) []byte {
		return record(brtBeginSXLocation, corners, head, data, column, uint64(0))
	}
	axis := func(typ recordType, x ...int32) []byte { return record(typ, uint32(len(x)), x) } //nolint:gosec // test data
	page := func(x, item uint32) []byte {
		return list(brtBeginSXPIs, brtEndSXPIs, record(brtBeginSXPI, x, item, int32(-1), uint8(0)))
	}
	ofData := func(of, function, display, base uint32) []byte {
		return list(brtBeginSXDIs, brtEndSXDIs, data(of, function, display, base, uint8(0)))
	}
	parts := map[string]malformedPart{
		"a head above the table":          {place([4]uint32{2, 6, 1, 3}, 1, 4, 2), "the place of a pivot table"},
		"data above the head":             {place([4]uint32{2, 6, 1, 3}, 4, 3, 2), "the place of a pivot table"},
		"data before the table":           {place([4]uint32{2, 6, 1, 3}, 3, 4, 0), "the place of a pivot table"},
		"fewer fields than said":          {slicesConcat(record(brtBeginSXVDs, uint32(2)), field(0, 0), record(brtEndSXVDs)), "pivotFields has 1 of the 2 parts"},
		"fewer items than said":           {list(brtBeginSXVDs, brtEndSXVDs, field(0, 0, record(brtBeginSXVIs, uint32(2)), item(0), record(brtEndSXVIs))), "items has 1 of the 2 parts"},
		"an item that is the blank line":  {list(brtBeginSXVDs, brtEndSXVDs, field(0, 0, items(item(14)))), "the type of a pivot item"},
		"an item that is the grand total": {list(brtBeginSXVDs, brtEndSXVDs, field(0, 0, items(item(13)))), "the type of a pivot item"},
		"a subtotal of no item":           {list(brtBeginSXVDs, brtEndSXVDs, field(1<<8|1<<9, 0, items(item(0), item(1)))), "the subtotals of a pivot field"},
		"a default subtotal of no item":   {list(brtBeginSXVDs, brtEndSXVDs, field(1<<8, 0, items(item(0)))), "the subtotals of a pivot field"},
		"an item of a subtotal not said":  {list(brtBeginSXVDs, brtEndSXVDs, field(1<<9, 0, items(item(1), item(2)))), "the subtotals of a pivot field"},
		"a row of a field on columns":     {axis(brtBeginISXVDRws, 1), "the axis of a pivot field"},
		"a column of a field on rows":     {axis(brtBeginISXVDCols, 0), "the axis of a pivot field"},
		"a row of no field":               {axis(brtBeginISXVDRws, 4), "the axis of a pivot field"},
		"a row of a field below zero":     {axis(brtBeginISXVDRws, -1), "the axis of a pivot field"},
		"fewer lines than said":           {slicesConcat(record(brtBeginSXLIRws, uint32(2)), line(0, 0), record(brtEndSXLIRws)), "rowItems has 1 of the 2 parts"},
		"fewer columns than said":         {slicesConcat(record(brtBeginSXLICols, uint32(2)), line(0, 0), record(brtEndSXLICols)), "colItems has 1 of the 2 parts"},
		"a line of fewer items":           {list(brtBeginSXLIRws, brtEndSXLIRws, slicesConcat(record(brtBeginSXLI, uint32(0), uint32(2), uint32(0)), record(brtBeginISXVIs, uint32(0)), record(brtEndSXLI))), "i has 1 of the 2 parts"},
		"a line there is not":             {list(brtBeginSXLIRws, brtEndSXLIRws, line(0, 15)), "the type of a pivot line"},
		"a page of a field on rows":       {page(0, 0x001000FE), "the axis of a pivot field"},
		"a page of an item there is not":  {page(3, 2), "the item of a page field"},
		"fewer pages than said":           {slicesConcat(record(brtBeginSXPIs, uint32(2)), record(brtBeginSXPI, uint32(3), uint32(0), int32(-1), uint8(0)), record(brtEndSXPIs)), "pageFields has 1 of the 2 parts"},
		"data of a field on rows":         {ofData(0, 0, 0, 0), "the axis of a pivot field"},
		"data of no field":                {ofData(4, 0, 0, 0), "the axis of a pivot field"},
		"a function there is not":         {ofData(3, 11, 0, 0), "the function of a data field"},
		"a display there is not":          {ofData(3, 0, 9, 0), "the display of a data field"},
		"a difference from no field":      {ofData(3, 0, 1, 4), "the field data is compared with"},
		"a running total along no field":  {ofData(3, 0, 4, 4), "the field data is compared with"},
		"fewer data fields than said":     {slicesConcat(record(brtBeginSXDIs, uint32(2)), data(3, 0, 0, 0, uint8(0)), record(brtEndSXDIs)), "dataFields has 1 of the 2 parts"},
		"a style whose name is cut short": {record(brtTableStyleClient, uint16(0), uint32(9)), "the style of a pivot table"},
	}
	for name, tc := range parts {
		parts[name] = malformedPart{slicesConcat(viewOf(0, grand), fields, tc.records, record(brtEndSXView)), tc.want}
	}
	malformed(t, parts)
}

// malformedPart is a part of whole records that do not hold together, and what
// the error says of it.
type malformedPart struct {
	records []byte
	want    string
}

// malformed checks that each of parts, whose records are all whole, is refused
// with what its error says.
func malformed(t *testing.T, parts map[string]malformedPart) {
	t.Helper()
	for name, tc := range parts {
		_, err := readPart(context.Background(), testWorkbook(), tc.records)
		if !errors.Is(err, office.ErrMalformed) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// cacheFieldOf returns the records of a field of a pivot cache.
func cacheFieldOf(flags uint16, name string, more ...[]byte) []byte {
	return slicesConcat(record(brtBeginPCDField, flags, make([]byte, 18), name), slicesConcat(more...), record(brtEndPCDField))
}

// itemsOfField returns the records of its items.
func itemsOfField(flags uint16, n uint32, more ...[]byte) []byte {
	return slicesConcat(record(brtBeginPCDFAtbl, flags, n), slicesConcat(more...), record(brtEndPCDFAtbl))
}

const ofSource = 1 << 2

// dateOf is the date of a value ([MS-XLSB] 2.5.101).
func dateOf(year, month uint16, day, hour uint8) []byte {
	return le(year, month, day, hour, uint8(30), uint8(5))
}

// TestPivotCache reads the definition of a pivot cache ([MS-XLSB] 2.1.7.38).
func TestPivotCache(t *testing.T) {
	t.Parallel()
	source := func(typ uint32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginPCDSource, typ, uint32(0)), slicesConcat(more...), record(brtEndPCDSource))
	}
	fields := func(more ...[]byte) []byte {
		return slicesConcat(record(brtBeginPCDFields, uint32(len(more))), slicesConcat(more...), record(brtEndPCDFields)) //nolint:gosec // test data
	}
	group := func(parent, base int32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginPCDFGroup, parent, base), slicesConcat(more...), record(brtEndPCDFGroup))
	}
	checkParts(t, brtBeginPivotCacheDef, brtEndPivotCacheDef, "pivotCacheDefinition", []partCase{
		{"a range", [][]byte{source(0, record(brtBeginPCDSRange, uint8(0), uint8(0), uint8(2), "S", [4]uint32{0, 3, 0, 1}), record(188))}, `<cacheSource type="worksheet"><worksheetSource ref="A1:B4" sheet="S"/></cacheSource>`},
		{"a name", [][]byte{source(0, record(brtBeginPCDSRange, uint8(1), uint8(1), uint8(0), "Print_Area"))}, `<cacheSource type="worksheet"><worksheetSource name="_xlnm.Print_Area"/></cacheSource>`},
		{"a source outside", [][]byte{source(1)}, `<cacheSource type="external"/>`},
		{
			"its items",
			[][]byte{fields(slicesConcat(record(brtBeginPCDField, uint16(ofSource|1<<3), make([]byte, 18), "a", "caption"), record(brtEndPCDField)), cacheFieldOf(ofSource, "b", itemsOfField(1<<2|1<<3|1<<4|1<<6, 10,
				record(brtPCDIMissing), record(brtPCDINumber, 1.5), record(brtPCDIBoolean, uint8(1)), record(brtPCDIError, uint8(0x2A)), record(brtPCDIString, "x"), record(brtPCDIDatetime, dateOf(2024, 2, 9, 13)), record(brtPCDIDatetime, dateOf(1900, 1, 0, 1)),
				record(28, 2.0, uint16(1), uint32(0)), record(brtPCDIAMissing, uint16(0), uint32(0)), record(brtPCDIBoolean, uint8(0)))))},
			`<cacheFields><cacheField name="a"/><cacheField name="b"><sharedItems><m/><n v="1.5"/><b v="1"/><e v="#N/A"/><s v="x"/><d v="2024-02-09T13:30:05"/><d v="1899-12-30T01:30:05"/><n v="2"/><m/><b v="0"/></sharedItems></cacheField></cacheFields>`,
		},
		{
			"items of one type",
			[][]byte{fields(cacheFieldOf(ofSource, "a", itemsOfField(1<<2|1<<3|1<<6, 5, record(brtBeginPCDIRun, uint16(1), uint32(2), 1.0, 2.0), record(192), record(brtBeginPCDIRun, uint16(2), uint32(1), "x"), record(brtBeginPCDIRun, uint16(0x10), uint32(1), uint8(7)),
				record(brtBeginPCDIRun, uint16(0x20), uint32(1), dateOf(1999, 1, 2, 3)))))},
			`<cacheFields><cacheField name="a"><sharedItems><n v="1"/><n v="2"/><s v="x"/><e v="#DIV/0!"/><d v="1999-01-02T03:30:05"/></sharedItems></cacheField></cacheFields>`,
		},
		{
			"groups and a computed field",
			[][]byte{fields(cacheFieldOf(ofSource, "a", group(1, -1)), cacheFieldOf(0, "b", group(-1, 0, record(brtBeginPCDFGDiscrete, uint32(2)), record(brtPCDIIndex, uint32(1)), record(brtPCDIIndex, uint32(0)), record(brtEndPCDFGDiscrete), record(221, uint32(1)), record(brtPCDIString, "g"), record(222))),
				cacheFieldOf(ofSource, "c", group(-1, 2, record(brtBeginPCDFGRange, make([]byte, 26)), record(224))), cacheFieldOf(1<<8, "d"))},
			`<cacheFields><cacheField name="a"><fieldGroup par="1"/></cacheField><cacheField name="b" databaseField="0"><fieldGroup base="0"><discretePr><x v="1"/><x v="0"/></discretePr></fieldGroup></cacheField>` +
				`<cacheField name="c"><fieldGroup base="2"><rangePr/></fieldGroup></cacheField><cacheField name="d" databaseField="0" formula="0"/></cacheFields>`,
		},
		{"records out of their lists", [][]byte{cacheFieldOf(0, "a"), itemsOfField(0, 1, record(brtPCDIString, "a")), record(brtBeginPCDSRange), group(0, 0), record(brtPCDIIndex, uint32(0)), record(brtBeginPCDIRun), record(brtBeginPCDFGRange), record(brtBeginPCDFGDiscrete)}, ""},
	})

	// A date each of whose numbers is the last there is, but for those of more.
	date := func(year, month uint16, day, hour, minute, second uint8) []byte {
		return itemsOfField(1<<2, 1, record(brtPCDIDatetime, year, month, day, hour, minute, second))
	}
	pkg := ooxml.NewPackage(nil)
	pkg.Relate("xl/pivotCache/definition.bin", ooxml.Relationship{ID: "rId1", Type: ooxml.NSR + "/externalLinkPath", Target: "book.xlsb", External: true})
	another := slicesConcat(record(brtBeginPivotCacheDef), source(0, record(brtBeginPCDSRange, uint8(1), uint8(0), uint8(3), "S", "rId1", "T")), record(brtEndPivotCacheDef))
	got, err := NewWorkbook(pkg).read(context.Background(), "xl/pivotCache/definition.bin", office.NewTokenReader(bytes.NewReader(another), nil), ooxml.NewTreeCharge(nil, new(int)), false)
	if err != nil {
		t.Fatal(err)
	}
	if s := show(got); s != `<pivotCacheDefinition><cacheSource type="worksheet"><worksheetSource name="T" sheet="S" id="rId1"/></cacheSource></pivotCacheDefinition>` {
		t.Errorf("the source in another book reads as %s", s)
	}

	if _, err := readPart(context.Background(), testWorkbook(), record(brtBeginPivotCacheDef), fields(cacheFieldOf(ofSource, "a", date(9999, 12, 31, 23, 59, 59))), record(brtEndPivotCacheDef)); err != nil {
		t.Errorf("the last date: %v", err)
	}
	typed := func(flags uint16, item []byte) []byte {
		return fields(cacheFieldOf(ofSource, "a", itemsOfField(flags, 1, item)))
	}
	dated := func(items []byte) []byte { return fields(cacheFieldOf(ofSource, "a", items)) }
	const ofTypes, ofValues = "the types of the items", "the values of a pivot cache"
	parts := map[string]malformedPart{
		"a source there is not":              {source(4), "the source of a pivot cache"},
		"a built-in name that is none":       {source(0, record(brtBeginPCDSRange, uint8(0), uint8(1), uint8(0), [4]uint32{})), "the source of a pivot cache"},
		"another book there is not":          {source(0, record(brtBeginPCDSRange, uint8(0), uint8(0), uint8(1), "rId9", [4]uint32{})), "the book of a pivot cache"},
		"fewer fields than said":             {slicesConcat(record(brtBeginPCDFields, uint32(2)), cacheFieldOf(ofSource, "a"), record(brtEndPCDFields)), "cacheFields has 1 of the 2 parts"},
		"fewer items than said":              {dated(itemsOfField(1<<3, 2, record(brtPCDIString, "x"))), "sharedItems has 1 of the 2 parts"},
		"a blank among none":                 {typed(1<<3, record(brtPCDIMissing)), ofTypes},
		"a text among numbers":               {typed(1<<6, record(brtPCDIString, "x")), ofTypes},
		"an error of no name":                {typed(1<<3, record(brtPCDIError, uint8(99))), "the error of a value"},
		"an error among numbers":             {typed(1<<6, record(brtPCDIError, uint8(7))), ofTypes},
		"a number among texts":               {typed(1<<3, record(brtPCDINumber, 1.0)), ofTypes},
		"a date among numbers":               {typed(1<<6, record(brtPCDIDatetime, dateOf(2024, 1, 2, 3))), ofTypes},
		"a group within no field":            {fields(cacheFieldOf(ofSource, "a", group(1, -1))), "the groups of a pivot cache"},
		"a group of no field":                {fields(cacheFieldOf(ofSource, "a", group(-1, 1))), "the groups of a pivot cache"},
		"fewer members of a group than said": {fields(cacheFieldOf(0, "b", group(-1, 0, record(brtBeginPCDFGDiscrete, uint32(2)), record(brtPCDIIndex, uint32(1)), record(brtEndPCDFGDiscrete)))), "discretePr has 1 of the 2 parts"},
		"values that take less than said":    {typed(1<<6, record(brtBeginPCDIRun, uint16(1), uint32(1), 1.0, uint8(0))), ofValues},
		"values of no type":                  {typed(1<<6, record(brtBeginPCDIRun, uint16(3), uint32(1))), "values of a pivot cache of no type"},
		"the year 1899":                      {dated(date(1899, 12, 31, 0, 0, 0)), "too short"},
		"the year 10000":                     {dated(date(10000, 1, 1, 0, 0, 0)), "too short"},
		"no month":                           {dated(date(2024, 0, 1, 0, 0, 0)), "too short"},
		"a month past the last":              {dated(date(2024, 13, 1, 0, 0, 0)), "too short"},
		"a day past the last":                {dated(date(2024, 1, 32, 0, 0, 0)), "too short"},
		"no day":                             {dated(date(2024, 1, 0, 0, 0, 0)), "too short"},
		"an hour past the last":              {dated(date(2024, 1, 1, 24, 0, 0)), "too short"},
		"a minute past the last":             {dated(date(2024, 1, 1, 0, 60, 0)), "too short"},
		"a second past the last":             {dated(date(2024, 1, 1, 0, 0, 60)), "too short"},
	}
	for name, tc := range parts {
		parts[name] = malformedPart{slicesConcat(record(brtBeginPivotCacheDef), tc.records, record(brtEndPivotCacheDef)), tc.want}
	}
	malformed(t, parts)
}

// TestPivotRecords reads the records of a pivot cache ([MS-XLSB] 2.1.7.39),
// whose fields are as its definition says.
func TestPivotRecords(t *testing.T) {
	t.Parallel()
	definition := slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(7)),
		cacheFieldOf(ofSource, "index", itemsOfField(1<<3, 2, record(brtPCDIString, "x"), record(brtPCDIString, "y"))), cacheFieldOf(0, "group"), cacheFieldOf(0, "items of a group", itemsOfField(1<<3, 1, record(brtPCDIString, "x"))), cacheFieldOf(ofSource, "number", itemsOfField(1<<6|1<<2, 0)),
		cacheFieldOf(ofSource, "date", itemsOfField(1<<2, 0)), cacheFieldOf(ofSource, "text", itemsOfField(1<<2|1<<3, 0)), cacheFieldOf(ofSource, "nothing said"), record(brtEndPCDFields), record(brtEndPivotCacheDef))
	const name = "xl/pivotCache/records.bin"
	read := func(n uint32, records ...[]byte) (*ooxml.Element, error) {
		pkg := ooxml.NewPackage(nil)
		pkg.Relate("xl/pivotCache/definition.bin", ooxml.Relationship{ID: "r", Type: ooxml.RelPivotRecords, Target: name})
		for part, data := range map[string][]byte{"xl/pivotCache/definition.bin": definition, name: slicesConcat(record(brtBeginPivotCacheRecords, n), slicesConcat(records...), record(brtEndPivotCacheRecords))} {
			pkg.AddPart(part, func() io.Reader { return bytes.NewReader(data) })
		}
		w := NewWorkbook(pkg)
		pkg.ReadBinary(w.Reader())
		if _, err := pkg.ParseXML(context.Background(), "xl/pivotCache/definition.bin", nil); err != nil {
			t.Fatal(err)
		}
		return pkg.ParseXML(context.Background(), name, nil)
	}
	got, err := read(2, record(brtPCRRecord, uint32(1), 1.5, dateOf(2024, 1, 2, 3), "a", "b"), record(brtPCRRecordDt), record(brtPCDIIndex, uint32(0)), record(brtPCDIMissing), record(brtPCDIMissing), record(brtPCDINumber, 2.0), record(brtPCDIBoolean, uint8(1)))
	if err != nil {
		t.Fatal(err)
	}
	const want = `<pivotCacheRecords><r><x v="1"/><n v="1.5"/><d v="2024-01-02T03:30:05"/><s v="a"/><s v="b"/></r><r><x v="0"/><m/><m/><n v="2"/><b v="1"/></r></pivotCacheRecords>`
	if s := show(got); s != want {
		t.Errorf("read as\n%s\nwant\n%s", s, want)
	}
	packed := func(index uint32, more ...any) []byte {
		return record(brtPCRRecord, append([]any{index, 1.5, dateOf(2024, 1, 2, 3), "a", "b"}, more...)...)
	}
	apart := func(n int, first []byte) []byte {
		return slicesConcat(record(brtPCRRecordDt), first, bytes.Repeat(record(brtPCDIMissing), n-1))
	}
	for name, tc := range map[string]malformedPart{
		"a record of two fields of five":      {record(brtPCRRecord, uint32(1), 1.5), "too short"},
		"a record of more than its fields":    {packed(1, uint8(0)), "the values of a pivot cache"},
		"an item past those of its field":     {packed(2), "the items of a pivot cache"},
		"an item past them in its own record": {apart(5, record(brtPCDIIndex, uint32(2))), "the items of a pivot cache"},
		"records of four values of five":      {apart(4, record(brtPCDIIndex, uint32(1))), "r has 4 of the 5 parts"},
		"records of six values of five":       {apart(6, record(brtPCDIIndex, uint32(1))), "r has 6 of the 5 parts"},
	} {
		if _, err := read(1, tc.records); !errors.Is(err, office.ErrMalformed) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := read(2, packed(1)); !errors.Is(err, office.ErrMalformed) || !strings.Contains(err.Error(), "pivotCacheRecords has 1 of the 2 parts") {
		t.Errorf("one record of two: %v", err)
	}
	if _, err := readPart(context.Background(), testWorkbook(), record(brtBeginPivotCacheRecords), record(brtEndPivotCacheRecords)); !errors.Is(err, office.ErrMalformed) || !strings.Contains(err.Error(), "without a definition") {
		t.Errorf("records without a definition: %v", err)
	}
}

// TestPivotRecords_Empty checks that the records of a cache of many fields that
// hold nothing take the time of their bytes, not that of the fields of each.
func TestPivotRecords_Empty(t *testing.T) {
	t.Parallel()
	const n = 100_000
	w := testWorkbook()
	if _, err := w.read(context.Background(), "", office.NewTokenReader(repeated(slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDFields, uint32(n))), cacheFieldOf(0, ""), slicesConcat(record(brtEndPCDFields), record(brtEndPivotCacheDef)), n), nil), ooxml.NewTreeCharge(nil, new(int)), false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := w.read(ctx, "", office.NewTokenReader(repeated(record(brtBeginPivotCacheRecords, uint32(n)), record(brtPCRRecord), record(brtEndPivotCacheRecords), n), nil), ooxml.NewTreeCharge(nil, new(int)), false); err != nil {
		t.Error(err)
	}
}
