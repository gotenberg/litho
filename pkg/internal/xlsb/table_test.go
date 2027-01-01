package xlsb

import (
	"context"
	"testing"
)

// filterOf returns the filter of a range by the values of its columns.
func filterOf(area [4]uint32, columns ...uint32) []byte {
	out := record(brtBeginAFilter, area)
	for _, c := range columns {
		out = append(out, slicesConcat(record(brtBeginFilterColumn, c, uint16(0)), record(165, uint64(0)), record(167, "a"), record(166), record(brtEndFilterColumn))...)
	}
	return append(out, record(brtEndAFilter)...)
}

// TestTable reads the part of a table ([MS-XLSB] 2.1.7.51).
func TestTable(t *testing.T) {
	t.Parallel()
	begin := func(header, totals uint32) []byte {
		return record(brtBeginList, [4]uint32{1, 9, 1, 2}, uint32(0), uint32(7), header, totals, uint32(0), make([]byte, 28), "T", "Sales", noText)
	}
	column := slicesConcat(record(brtBeginListCol, uint32(1), make([]byte, 20), noText, "Year", noText),
		record(351, parsedFormula(num(1), nil)), record(352, parsedFormula(num(1), nil)), record(348))
	columns := slicesConcat(record(brtBeginListCols, uint32(1)), column, record(brtEndListCols))
	style := func(flags uint16, name any) []byte { return record(brtTableStyleClient, flags, name) }
	const named = `<table id="7" name="T" displayName="Sales" ref="B2:C10"`
	const year = `<tableColumns><tableColumn id="1" name="Year"/></tableColumns>`
	for _, tc := range []struct {
		name    string
		records []byte
		want    string
	}{
		{
			"each of its records",
			slicesConcat(begin(1, 1), filterOf([4]uint32{1, 8, 1, 2}, 1, 0), columns, style(0x0F, "TableStyleMedium2"), record(brtEndList)),
			named + ` totalsRowCount="1"><autoFilter ref="B2:C9"><filterColumn colId="1"/><filterColumn colId="0"/></autoFilter>` + year +
				`<tableStyleInfo name="TableStyleMedium2" showFirstColumn="1" showLastColumn="1" showRowStripes="1" showColumnStripes="1"/></table>`,
		},
		{"what identifies it before", slicesConcat(record(brtACBegin, uint16(1), uint32(0x80001000)), record(3072, make([]byte, 16)), record(brtACEnd), begin(1, 0), columns, record(brtEndList)), named + `>` + year + `</table>`},
		{"no header and no style", slicesConcat(begin(0, 0), columns, style(4, noText), record(brtEndList)), named + ` headerRowCount="0">` + year + `<tableStyleInfo showRowStripes="1"/></table>`},
		{"a style cut short", slicesConcat(begin(1, 0), columns, style(1, uint32(9)), record(brtEndList)), named + `>` + year + `</table>`},
		{"a style among the columns", slicesConcat(begin(1, 0), record(brtBeginListCols), style(1, noText), record(brtEndListCols), record(brtEndList)), named + `><tableColumns/></table>`},
	} {
		got, err := readPart(context.Background(), testWorkbook(), tc.records)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if s := show(got); s != tc.want {
			t.Errorf("%s reads as\n%s\nwant\n%s", tc.name, s, tc.want)
		}
	}
}

// TestSheet_FiltersAndTables reads the filter of a sheet and what names its
// tables.
func TestSheet_FiltersAndTables(t *testing.T) {
	t.Parallel()
	parts := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginListParts, uint32(1)), slicesConcat(records...), record(brtEndListParts))
	}
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", []partCase{
		{"a filter of a column", [][]byte{filterOf([4]uint32{0, 4, 0, 1}, 1)}, `<autoFilter ref="A1:B5"><filterColumn colId="1"/></autoFilter>`},
		{"a filter of none", [][]byte{filterOf([4]uint32{0, 4, 0, 1})}, `<autoFilter ref="A1:B5"/>`},
		{"a filter cut short", [][]byte{record(brtBeginAFilter, uint32(1)), record(brtBeginFilterColumn, uint32(0), uint16(0)), record(brtEndFilterColumn), record(brtEndAFilter)}, ""},
		{"a column cut short", [][]byte{record(brtBeginAFilter, make([]byte, 16)), record(brtBeginFilterColumn, uint16(0)), record(brtEndFilterColumn), record(brtEndAFilter)}, `<autoFilter ref="A1"/>`},
		{"that of a custom view", [][]byte{record(brtBeginUserShViews), filterOf([4]uint32{0, 4, 0, 1}, 1), record(brtEndUserShViews)}, ""},
		{"tables", [][]byte{parts(record(brtListPart, "rId1"), record(brtListPart, noText), record(brtListPart, "rId2"))}, `<tableParts><tablePart id="rId1"/><tablePart id="rId2"/></tableParts>`},
		{"a table outside their list", [][]byte{record(brtListPart, "rId1")}, ""},
	})
}

// tableOf begins a table of two rows, without a header, and of columns columns.
func tableOf(columns uint32) []byte {
	return record(brtBeginList, [4]uint32{0, 1, 1, columns}, uint32(0), uint32(7), make([]byte, 40), "T", "T")
}
