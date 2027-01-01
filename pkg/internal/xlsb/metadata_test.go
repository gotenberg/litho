package xlsb

import (
	"bytes"
	"strings"
	"testing"
)

// TestMetadata reads the metadata of the cells and of their values ([MS-XLSB]
// 2.1.7.34).
func TestMetadata(t *testing.T) {
	t.Parallel()
	function := func(connection, of uint32, records ...[]byte) []byte {
		return slicesConcat(record(brtBeginMdx, connection, of), slicesConcat(records...), record(brtEndMdx))
	}
	functions := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginEsmdx, uint32(len(records))), slicesConcat(records...), record(brtEndEsmdx)) //nolint:gosec // test data
	}
	strs := func(n uint32) []byte {
		return slicesConcat(record(brtBeginEsstr, n), bytes.Repeat(record(brtStr, "a"), int(n)), record(brtEndEsstr))
	}
	types := func(names ...string) []byte {
		out := record(brtBeginEsmdtinfo, uint32(len(names))) //nolint:gosec // test data
		for _, name := range names {
			out = append(out, record(brtMdtinfo, uint32(0), uint32(120000), name)...)
		}
		return append(out, record(brtEndEsmdtinfo)...)
	}
	blocks := func(of uint32, records ...[]byte) []byte {
		return slicesConcat(record(brtBeginEsmdb, uint32(len(records)), of), slicesConcat(records...), record(brtEndEsmdb)) //nolint:gosec // test data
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
				types("XLDAPR"), future, blocks(1, record(brtMdb, uint32(1), uint32(1), uint32(0))),
			},
			`<metadataTypes><metadataType name="XLDAPR" minSupportedVersion="120000"/></metadataTypes><futureMetadata name="XLDAPR"><bk/></futureMetadata>` +
				`<cellMetadata><bk><rc t="1" v="0"/></bk></cellMetadata>`,
		},
		{
			"values of a server",
			[][]byte{
				types("XLMDX", "XLDAPR"), record(brtBeginEsstr, uint32(1)), record(brtStr, "Sales"), record(brtEndEsstr), future,
				functions(function(0, 2, tuple(3, "en-US")), function(0, 1, tuple(3, noText)), function(0, 5, tuple(1, uint32(9)))),
				blocks(0, record(brtMdb, uint32(2), uint32(1), uint32(2), uint64(2)), record(brtMdb, uint32(0))),
			},
			`<metadataTypes><metadataType name="XLMDX" minSupportedVersion="120000"/><metadataType name="XLDAPR" minSupportedVersion="120000"/></metadataTypes><metadataStrings><s v="Sales"/></metadataStrings>` +
				`<futureMetadata name="XLDAPR"><bk/></futureMetadata><mdxMetadata><mdx n="0" f="v"><t ct="en-US"/></mdx><mdx n="0" f="m"><t/></mdx><mdx n="0" f="r"><t/></mdx></mdxMetadata>` +
				`<valueMetadata><bk><rc t="1" v="2"/><rc t="2" v="0"/></bk><bk/></valueMetadata>`,
		},
		{
			"the other functions",
			[][]byte{strs(6), functions(function(1, 3, record(brtBeginMdxSet, uint32(5), uint32(0), uint32(0)), record(375)), function(1, 6, record(brtBeginMdxMbrProp, uint32(2), uint32(3)), record(377)),
				function(1, 7, record(brtBeginMdxKPI, uint32(4), uint32(2), uint32(5)), record(379)))},
			`<metadataStrings>` + strings.Repeat(`<s v="a"/>`, 6) + `</metadataStrings><mdxMetadata><mdx n="1" f="s"><ms ns="5"/></mdx><mdx n="1" f="p"><p n="2" np="3"/></mdx><mdx n="1" f="k"><k n="4" np="5" p="g"/></mdx></mdxMetadata>`,
		},
		{"records out of their lists", [][]byte{record(brtMdtinfo, uint64(0), "a"), record(brtStr, "a"), record(brtBeginMdx, uint64(0)), tuple(0), record(brtBeginFmd), record(brtMdb, uint32(1), uint64(0))}, ""},
	})

	const (
		ofStrings = "the strings of a cube function"
		ofCube    = "a cube function"
		ofKPI     = "the property of an indicator"
		ofType    = "a type of metadata"
		ofRecords = "the records of a type of metadata"
	)
	set := func(x uint32) []byte { return record(brtBeginMdxSet, x, uint64(0)) }
	member := func(of, property uint32) []byte { return record(brtBeginMdxMbrProp, of, property) }
	indicator := func(name, property, member uint32) []byte {
		return record(brtBeginMdxKPI, name, property, member)
	}
	one := record(brtMdb, uint32(1), uint32(1), uint32(0))
	parts := map[string]malformedPart{
		"fewer types than said":               {slicesConcat(record(brtBeginEsmdtinfo, uint32(1)), record(brtEndEsmdtinfo)), "metadataTypes has 0 of the 1 parts"},
		"fewer strings than said":             {slicesConcat(record(brtBeginEsstr, uint32(1)), record(brtEndEsstr)), "metadataStrings has 0 of the 1 parts"},
		"fewer functions than said":           {slicesConcat(record(brtBeginEsmdx, uint32(1)), record(brtEndEsmdx)), "mdxMetadata has 0 of the 1 parts"},
		"fewer future records than said":      {slicesConcat(record(brtBeginEsfmd, uint32(1), "a"), record(brtEndEsfmd)), "futureMetadata has 0 of the 1 parts"},
		"fewer blocks than said":              {slicesConcat(record(brtBeginEsmdb, uint64(1)), record(brtEndEsmdb)), "valueMetadata has 0 of the 1 parts"},
		"blocks of neither cells nor values":  {slicesConcat(record(brtBeginEsmdb, uint32(0), uint32(2)), record(brtEndEsmdb)), "what a collection of metadata is of"},
		"a connection of no string":           {functions(function(2, 2, tuple(0))), ofStrings},
		"a set of no string":                  {functions(function(1, 3, set(2))), ofStrings},
		"a member of no string":               {functions(function(1, 6, member(2, 0))), ofStrings},
		"a property of no string":             {functions(function(1, 6, member(0, 2))), ofStrings},
		"an indicator of no string":           {functions(function(1, 7, indicator(2, 1, 0))), ofStrings},
		"an indicator of a member of none":    {functions(function(1, 7, indicator(0, 1, 2))), ofStrings},
		"an indicator of no property":         {functions(function(1, 7, indicator(0, 0, 0))), ofKPI},
		"an indicator of an unknown property": {functions(function(1, 7, indicator(0, 7, 0))), ofKPI},
		"no function":                         {functions(function(1, 0, tuple(0))), ofCube},
		"an unknown function":                 {functions(function(1, 8, tuple(0))), ofCube},
		"a function of nothing":               {functions(function(1, 2)), "mdx has 0 of the 1 parts"},
		"a tuple of a set":                    {functions(function(1, 3, tuple(0))), ofCube},
		"a set of a tuple":                    {functions(function(1, 2, set(0))), ofCube},
		"a member of a tuple":                 {functions(function(1, 2, member(0, 0))), ofCube},
		"an indicator of a tuple":             {functions(function(1, 2, indicator(0, 1, 0))), ofCube},
		"a block of fewer types":              {slicesConcat(types("XLDAPR"), future, blocks(1, record(brtMdb, uint32(2), uint32(1), uint32(0)))), "too short"},
		"the type zero":                       {slicesConcat(types("XLDAPR"), future, blocks(1, record(brtMdb, uint32(1), uint32(0), uint32(0)))), ofType},
		"a type past the last":                {slicesConcat(types("XLDAPR"), future, blocks(1, record(brtMdb, uint32(1), uint32(2), uint32(0)))), ofType},
		"a record past those of its type":     {slicesConcat(types("XLDAPR"), future, blocks(1, record(brtMdb, uint32(1), uint32(1), uint32(1)))), ofRecords},
		"a record of a type that has none":    {slicesConcat(types("other"), future, blocks(1, one)), ofRecords},
		"a record past the functions":         {slicesConcat(types("XLMDX"), blocks(1, one)), ofRecords},
	}
	for name, tc := range parts {
		parts[name] = malformedPart{slicesConcat(record(brtBeginMetadata), strs(2), tc.records, record(brtEndMetadata)), tc.want}
	}
	malformed(t, parts)
}
