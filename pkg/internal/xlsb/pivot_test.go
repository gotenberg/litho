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
		return slicesConcat(record(brtBeginSXLI, repeated, kind, uint8(0), uint64(0)), record(brtBeginISXVIs, items), record(389), record(brtEndSXLI))
	}
	data := func(function, display uint32, name ...any) []byte {
		return slicesConcat(record(brtBeginSXDI, append([]any{uint32(1), function, display, make([]byte, 12)}, name...)...), record(294))
	}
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
		{"data above the table", viewOf(0, grand), [][]byte{record(brtBeginSXLocation, [4]uint32{2, 2, 1, 1}, make([]byte, 20))}, `><location ref="B3" firstHeaderRow="0" firstDataRow="0" firstDataCol="0"/>`},
		{
			"its fields", viewOf(0, grand),
			[][]byte{
				record(brtBeginSXVDs, uint32(3)),
				field(1<<8|1<<28, 1<<5|1<<6|1<<8, record(brtBeginSXVIs, uint32(3)), record(brtBeginSXVI, uint8(0), uint16(1), uint32(2), noText), record(281), record(brtBeginSXVI, uint8(1), uint16(0), uint32(0xFFFFFFFF), noText), record(brtEndSXVIs)),
				field(0xFFE<<8, 1<<7|1<<12|1<<19), field(1<<8|1<<28, 1<<5|1<<6|1<<8|3<<12), record(brtEndSXVDs),
			},
			`><pivotFields><pivotField><items><item h="1" x="2"/><item t="default"/></items></pivotField>` +
				`<pivotField compact="0" outline="0" subtotalTop="0" multipleItemSelectionAllowed="1" showAll="0" insertBlankRow="1" sortType="descending" defaultSubtotal="0" sumSubtotal="1" countASubtotal="1" avgSubtotal="1" maxSubtotal="1" minSubtotal="1" productSubtotal="1" countSubtotal="1" stdDevSubtotal="1" stdDevPSubtotal="1" varSubtotal="1" varPSubtotal="1"/>` +
				`<pivotField sortType="ascending"/></pivotFields>`,
		},
		{
			"its axes", viewOf(0, grand),
			[][]byte{
				record(brtBeginISXVDRws, uint32(2), int32(0), int32(-2)), record(310), record(brtBeginSXLIRws, uint32(2)), line(0, 0, 0, 3), line(1, 13, 1), record(brtEndSXLIRws),
				record(brtBeginISXVDCols, uint32(1), int32(1)), record(312), record(brtBeginSXLICols, uint32(1)), line(0, 0), record(brtEndSXLICols),
				record(brtBeginSXPIs, uint32(2)), record(brtBeginSXPI, uint32(4), uint32(0x001000FE), int32(-1), uint8(0)), record(290), record(brtBeginSXPI, uint32(5), uint32(6), int32(-1), uint8(0)), record(290), record(brtEndSXPIs),
			},
			`><rowFields><field x="0"/><field x="-2"/></rowFields><rowItems><i><x/><x v="3"/></i><i t="grand" r="1"><x v="1"/></i></rowItems>` +
				`<colFields><field x="1"/></colFields><colItems><i/></colItems><pageFields><pageField fld="4"/><pageField fld="5" item="6"/></pageFields>`,
		},
		{
			"its data", viewOf(0, grand),
			[][]byte{record(brtBeginSXDIs, uint32(2)), data(0, 0, uint8(1), "Sum"), data(10, 8, uint8(0)), data(99, 99, uint8(0)), record(brtEndSXDIs)},
			`><dataFields><dataField name="Sum" fld="1"/><dataField fld="1" subtotal="varp" showDataAs="index"/><dataField fld="1"/></dataFields>`,
		},
		{
			"records out of their lists", viewOf(0, grand),
			[][]byte{field(0, 0), record(brtBeginSXVIs), record(brtBeginSXVI, make([]byte, 7)), line(0, 0, 1), record(brtBeginSXPI, make([]byte, 12)), data(0, 0, uint8(0))},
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

// TestPivotCache reads the definition of a pivot cache ([MS-XLSB] 2.1.7.38).
func TestPivotCache(t *testing.T) {
	t.Parallel()
	source := func(typ uint32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginPCDSource, typ, uint32(0)), slicesConcat(more...), record(brtEndPCDSource))
	}
	fields := func(more ...[]byte) []byte {
		return slicesConcat(record(brtBeginPCDFields, uint32(1)), slicesConcat(more...), record(brtEndPCDFields))
	}
	group := func(parent, base int32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginPCDFGroup, parent, base), slicesConcat(more...), record(brtEndPCDFGroup))
	}
	checkParts(t, brtBeginPivotCacheDef, brtEndPivotCacheDef, "pivotCacheDefinition", []partCase{
		{"a range", [][]byte{source(0, record(brtBeginPCDSRange, uint8(0), uint8(0), uint8(2), "S", [4]uint32{0, 3, 0, 1}), record(188))}, `<cacheSource type="worksheet"><worksheetSource ref="A1:B4" sheet="S"/></cacheSource>`},
		{"a name of another book", [][]byte{source(0, record(brtBeginPCDSRange, uint8(1), uint8(1), uint8(3), "S", "rId1", "Print_Area"))}, `<cacheSource type="worksheet"><worksheetSource name="_xlnm.Print_Area" sheet="S" id="rId1"/></cacheSource>`},
		{"a name", [][]byte{source(0, record(brtBeginPCDSRange, uint8(1), uint8(0), uint8(0), "T"))}, `<cacheSource type="worksheet"><worksheetSource name="T"/></cacheSource>`},
		{"a source outside", [][]byte{source(1)}, `<cacheSource type="external"/>`},
		{
			"its items",
			[][]byte{fields(record(brtBeginPCDField, uint16(ofSource|1<<3), make([]byte, 18), "a", "caption"), record(brtEndPCDField), cacheFieldOf(ofSource, "b", itemsOfField(0, 9,
				record(brtPCDIMissing), record(brtPCDINumber, 1.5), record(brtPCDIBoolean, uint8(1)), record(brtPCDIError, uint8(0x2A)), record(brtPCDIString, "x"), record(brtPCDIDatetime, dateOf(2024, 2, 9, 13)), record(brtPCDIDatetime, dateOf(1900, 1, 0, 1)),
				record(28, 2.0, uint16(1), uint32(0)), record(brtPCDIAMissing, uint16(0), uint32(0)), record(brtPCDIBoolean, uint8(0)))))},
			`<cacheFields><cacheField name="a"/><cacheField name="b"><sharedItems><m/><n v="1.5"/><b v="1"/><e v="#N/A"/><s v="x"/><d v="2024-02-09T13:30:05"/><d v="1899-12-30T01:30:05"/><n v="2"/><m/><b v="0"/></sharedItems></cacheField></cacheFields>`,
		},
		{
			"items of one type",
			[][]byte{fields(cacheFieldOf(ofSource, "a", itemsOfField(0, 5, record(brtBeginPCDIRun, uint16(1), uint32(2), 1.0, 2.0), record(192), record(brtBeginPCDIRun, uint16(2), uint32(1), "x"), record(brtBeginPCDIRun, uint16(0x10), uint32(1), uint8(7)),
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
}

// TestPivotRecords reads the records of a pivot cache ([MS-XLSB] 2.1.7.39),
// whose fields are as its definition says.
func TestPivotRecords(t *testing.T) {
	t.Parallel()
	definition := slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDFields),
		cacheFieldOf(ofSource, "index", itemsOfField(1<<6, 1, record(brtPCDIString, "x"))), cacheFieldOf(0, "group"), cacheFieldOf(0, "items of a group", itemsOfField(0, 1)), cacheFieldOf(ofSource, "number", itemsOfField(1<<6|1<<2, 0)),
		cacheFieldOf(ofSource, "date", itemsOfField(1<<2, 0)), cacheFieldOf(ofSource, "text", itemsOfField(1<<2|1<<3, 0)), cacheFieldOf(ofSource, "nothing said"), record(brtEndPCDFields), record(brtEndPivotCacheDef))
	const name = "xl/pivotCache/records.bin"
	read := func(records ...[]byte) (*ooxml.Element, error) {
		pkg := ooxml.NewPackage(nil)
		pkg.Relate("xl/pivotCache/definition.bin", ooxml.Relationship{ID: "r", Type: relPivotRecords, Target: name})
		for part, data := range map[string][]byte{"xl/pivotCache/definition.bin": definition, name: slicesConcat(record(brtBeginPivotCacheRecords, uint32(2)), slicesConcat(records...), record(brtEndPivotCacheRecords))} {
			pkg.AddPart(part, func() io.Reader { return bytes.NewReader(data) })
		}
		w := NewWorkbook(pkg)
		pkg.ReadBinary(w.Reader())
		if _, err := pkg.ParseXML(context.Background(), "xl/pivotCache/definition.bin", nil); err != nil {
			t.Fatal(err)
		}
		return pkg.ParseXML(context.Background(), name, nil)
	}
	got, err := read(record(brtPCRRecord, uint32(3), 1.5, dateOf(2024, 1, 2, 3), "a", "b"), record(brtPCRRecordDt), record(brtPCDIIndex, uint32(0)), record(brtPCDIMissing), record(brtPCDIMissing), record(brtPCDINumber, 2.0), record(brtPCDIBoolean, uint8(1)))
	if err != nil {
		t.Fatal(err)
	}
	const want = `<pivotCacheRecords><r><x v="3"/><n v="1.5"/><d v="2024-01-02T03:30:05"/><s v="a"/><s v="b"/></r><r><x v="0"/><m/><m/><n v="2"/><b v="1"/></r></pivotCacheRecords>`
	if s := show(got); s != want {
		t.Errorf("read as\n%s\nwant\n%s", s, want)
	}
	if _, err := read(record(brtPCRRecord, uint32(3), 1.5)); !errors.Is(err, office.ErrMalformed) {
		t.Errorf("a record of two fields of five: %v", err)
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
	if _, err := w.read(context.Background(), "", office.NewTokenReader(repeated(slicesConcat(record(brtBeginPivotCacheDef), record(brtBeginPCDFields)), cacheFieldOf(0, ""), slicesConcat(record(brtEndPCDFields), record(brtEndPivotCacheDef)), n), nil), ooxml.NewTreeCharge(nil, new(int))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := w.read(ctx, "", office.NewTokenReader(repeated(record(brtBeginPivotCacheRecords), record(brtPCRRecord), record(brtEndPivotCacheRecords), n), nil), ooxml.NewTreeCharge(nil, new(int))); err != nil {
		t.Error(err)
	}
}
