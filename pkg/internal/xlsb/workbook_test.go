package xlsb

import "testing"

func TestWorkbook(t *testing.T) {
	t.Parallel()
	guid := make([]byte, 16)
	sheet := func(state, id uint32, rel any, name string) []byte { return record(brtBundleSh, state, id, rel, name) }
	const null = uint32(nullString)
	checkParts(t, brtBeginBook, brtEndBook, "workbook", []partCase{
		{"nothing", nil, ``},
		{"file version", [][]byte{record(brtFileVersion, guid, "xl", "7", "4", "10")}, `<fileVersion lastEdited="7"/>`},
		{"file version of a beta", [][]byte{record(brtFileVersion, guid, uint32(0))}, `<fileVersion/>`},
		{"epoch of 1900", [][]byte{record(brtWbProp, uint32(0x10020), uint32(0), "")}, `<workbookPr/>`},
		{"epoch of 1904", [][]byte{record(brtWbProp, uint32(0x10021), uint32(0), "")}, `<workbookPr date1904="1"/>`},
		{
			"sheets",
			[][]byte{record(brtBeginBundleShs), sheet(0, 1, "rId1", "A"), sheet(1, 2, "rId2", "B"), sheet(2, 3, null, "C"), sheet(9, 4, "rId4", "D"), record(brtEndBundleShs)},
			`<sheets><sheet name="A" sheetId="1" id="rId1"/><sheet name="B" sheetId="2" state="hidden" id="rId2"/><sheet name="C" sheetId="3" state="veryHidden"/><sheet name="D" sheetId="4" id="rId4"/></sheets>`,
		},
		{
			"sheets of a beta",
			[][]byte{record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(0), uint32(3), "rId3", "S"), record(brtEndBundleShs)},
			`<sheets><sheet name="S" sheetId="3" id="rId3"/></sheets>`,
		},
		{
			"a sheet of a beta without an identifier",
			[][]byte{record(brtBeginBundleShs), record(brtBundleSh, uint32(0), uint32(0), uint32(0), "rId3", "S"), record(brtEndBundleShs)},
			`<sheets><sheet name="S" sheetId="0" id="rId3"/></sheets>`,
		},
		{
			"a sheet of the identifier 0",
			[][]byte{record(brtBeginBundleShs), sheet(1, 0, "rId1", "A"), sheet(0, 0, null, "B"), record(brtEndBundleShs)},
			`<sheets><sheet name="A" sheetId="0" state="hidden" id="rId1"/><sheet name="B" sheetId="0"/></sheets>`,
		},
		{
			"properties among the sheets",
			[][]byte{record(brtBeginBundleShs), record(brtWbProp), sheet(0, 1, "rId1", "A"), record(brtEndBundleShs)},
			`<sheets><sheet name="A" sheetId="1" id="rId1"/></sheets>`,
		},
		{"a sheet out of the list", [][]byte{sheet(0, 1, "rId1", "A")}, ``},
		{"calculation", [][]byte{record(brtCalcProp, uint32(191029), uint32(1), uint32(100), 0.001, uint32(1), uint16(0x16B))}, `<calcPr fullCalcOnLoad="1"/>`},
		{"calculated already", [][]byte{record(brtCalcProp, uint32(191029), uint32(1), uint32(100), 0.001, uint32(1), uint16(0x16A))}, `<calcPr/>`},
		{
			"pivot caches",
			[][]byte{record(brtBeginPivotCacheIDs), record(brtBeginPivotCacheID, uint32(7), "rId9"), record(387), record(brtEndPivotCacheIDs)},
			`<pivotCaches><pivotCache cacheId="7" id="rId9"/></pivotCaches>`,
		},
		{"unknown records", [][]byte{record(3000, uint64(1)), record(brtEndSheetData)}, ``},
	})
}
