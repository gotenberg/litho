package xlsb

import "testing"

// TestMetadata reads the metadata of the cells and of their values ([MS-XLSB]
// 2.1.7.34).
func TestMetadata(t *testing.T) {
	t.Parallel()
	function := func(connection, of uint32, records ...[]byte) []byte {
		return slicesConcat(record(brtBeginMdx, connection, of), slicesConcat(records...), record(brtEndMdx))
	}
	functions := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginEsmdx, uint32(1)), slicesConcat(records...), record(brtEndEsmdx))
	}
	tuple := func(flags uint16, more ...any) []byte {
		return slicesConcat(record(brtBeginMdxTuple, append([]any{uint32(1), uint64(0), flags}, more...)...), record(58, uint32(3), uint8(0)), record(57))
	}
	future := slicesConcat(record(brtBeginEsfmd, uint32(1), "XLDAPR"),
		record(brtBeginFmd), record(brtFRTBegin, uint32(0)), record(4096), record(4097, uint16(1)), record(brtFRTEnd), record(53), record(brtEndEsfmd))
	checkParts(t, brtBeginMetadata, brtEndMetadata, "metadata", []partCase{
		{
			"a dynamic array",
			[][]byte{
				record(brtBeginEsmdtinfo, uint32(1)), record(brtMdtinfo, uint32(0), uint32(120000), "XLDAPR"), record(brtEndEsmdtinfo), future,
				record(brtBeginEsmdb, uint32(1), uint32(1)), record(brtMdb, uint32(1), uint32(1), uint32(0)), record(brtEndEsmdb),
			},
			`<metadataTypes><metadataType name="XLDAPR" minSupportedVersion="120000"/></metadataTypes><futureMetadata name="XLDAPR"><bk/></futureMetadata>` +
				`<cellMetadata><bk><rc t="1" v="0"/></bk></cellMetadata>`,
		},
		{
			"values of a server",
			[][]byte{
				record(brtBeginEsstr, uint32(1)), record(brtStr, "Sales"), record(brtEndEsstr),
				functions(function(0, 2, tuple(3, "en-US")), function(0, 1, tuple(3, noText)), function(0, 5, tuple(1, uint32(9)))),
				record(brtBeginEsmdb, uint32(2), uint32(0)), record(brtMdb, uint32(2), uint64(1), uint64(2)), record(brtMdb), record(brtEndEsmdb),
			},
			`<metadataStrings><s v="Sales"/></metadataStrings><mdxMetadata><mdx n="0" f="v"><t ct="en-US"/></mdx><mdx n="0" f="m"><t/></mdx><mdx n="0" f="r"><t/></mdx></mdxMetadata>` +
				`<valueMetadata><bk><rc t="1" v="0"/><rc t="2" v="0"/></bk><bk/></valueMetadata>`,
		},
		{
			"the other functions",
			[][]byte{functions(function(1, 3, record(brtBeginMdxSet, uint32(7), uint32(0), uint32(0)), record(375)), function(1, 6, record(brtBeginMdxMbrProp, uint32(2), uint32(3)), record(377)),
				function(1, 7, record(brtBeginMdxKPI, uint32(4), uint32(2), uint32(5)), record(379)), function(1, 99))},
			`<mdxMetadata><mdx n="1" f="s"><ms ns="7"/></mdx><mdx n="1" f="p"><p n="2" np="3"/></mdx><mdx n="1" f="k"><k n="4" np="5" p="g"/></mdx><mdx/></mdxMetadata>`,
		},
		{"records out of their lists", [][]byte{record(brtMdtinfo, uint64(0), "a"), record(brtStr, "a"), record(brtBeginMdx, uint64(0)), tuple(0), record(brtBeginFmd), record(brtMdb, uint32(1), uint64(0))}, ""},
	})
}
