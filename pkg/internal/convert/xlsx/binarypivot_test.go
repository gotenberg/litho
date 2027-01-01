package xlsx_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/xlsx"
)

// Names of what a pivot table holds, in the order of their numbers ([MS-XLSB]
// 2.5.105, 2.5.28, 2.5.134 and 2.4.166).
var (
	pivotItems     = []string{"data", "default", "sum", "countA", "avg", "max", "min", "product", "count", "stdDev", "stdDevP", "var", "varP", "grand", "blank"}
	pivotSums      = []string{"sum", "count", "average", "max", "min", "product", "countNums", "stdDev", "stdDevp", "var", "varp"}
	pivotDisplays  = []string{"normal", "difference", "percent", "percentDiff", "runTotal", "percentOfRow", "percentOfCol", "percentOfTotal", "index"}
	pivotSources   = []string{"worksheet", "external", "consolidation", "scenario"}
	fieldSubtotals = []string{"sumSubtotal", "countASubtotal", "avgSubtotal", "maxSubtotal", "minSubtotal", "productSubtotal", "countSubtotal", "stdDevSubtotal", "stdDevPSubtotal", "varSubtotal", "varPSubtotal"}
)

// u32 is a number of the schema as a field.
func u32(v int64) uint32 { return uint32(v) } //nolint:gosec // test data

// count is the number of ns as a field.
func count(ns []*xmlNode) uint32 { return u32(int64(len(ns))) }

// pivotTable writes a pivot table ([MS-XLSB] 2.1.7.40).
func (w *binaryTwin) pivotTable(root *xmlNode) []byte {
	var r recordWriter
	yes := func(name string, at int) uint32 { return bit(root.yes(name, true), at) }
	r.rec(37, uint16(1), []byte{0, 0x10, 0, 0x80})
	r.rec(3072, make([]byte, 16))
	r.rec(38)
	r.rec(280, byte(6), byte(0x41), byte(0x40|bit(!root.yes("showDrill", true), 4)), byte(0),
		uint32(0x200B05F0)|yes("rowGrandTotals", 13)|yes("colGrandTotals", 14), uint32(0x2DF), byte(0), byte(0), byte(6), byte(3), uint32(0xFFFFFFFF), uint16(1), uint16(0), uint32(0),
		u32(root.whole("cacheId", 0)), units(root.orEmpty("name")), units(root.orEmpty("dataCaption")))
	if l := root.child("location"); l != nil {
		area, ok := areaOf(l.orEmpty("ref"))
		if !ok {
			w.leave("a pivot table of no place")
		}
		r.rec(314, area, area[0]+u32(l.whole("firstHeaderRow", 0)), area[0]+u32(l.whole("firstDataRow", 0)), area[2]+u32(l.whole("firstDataCol", 0)), u32(l.whole("rowPageCount", 0)), u32(l.whole("colPageCount", 0)))
		r.rec(313)
	}
	if fields := root.child("pivotFields").all("pivotField"); len(fields) > 0 {
		r.rec(287, count(fields))
		for i, f := range fields {
			w.pivotField(&r, f, axesOf(root, i))
		}
		r.rec(288)
	}
	axis := func(name string, begin int) {
		fields := root.child(name).all("field")
		if len(fields) == 0 {
			return
		}
		data := []any{count(fields)}
		for _, f := range fields {
			data = append(data, u32(f.whole("x", 0)))
		}
		r.rec(begin, data...)
		r.rec(begin + 1)
	}
	lines := func(name string, begin int) {
		items := root.child(name).all("i")
		if len(items) == 0 {
			return
		}
		r.rec(begin, count(items))
		for _, i := range items {
			entries := i.all("x")
			r.rec(297, uint16(i.whole("r", 0)), byte(w.index(i, "t", pivotItems)), byte(0), count(entries), u32(i.whole("i", 0))) //nolint:gosec // test data
			if len(entries) > 0 {
				var data []any
				for _, x := range entries {
					data = append(data, u32(x.whole("v", 0)))
				}
				r.rec(388, data...)
				r.rec(389)
			}
			r.rec(298)
		}
		r.rec(begin + 1)
	}
	axis("rowFields", 309)
	lines("rowItems", 299)
	axis("colFields", 311)
	lines("colItems", 301)
	if fields := root.child("pageFields").all("pageField"); len(fields) > 0 {
		r.rec(291, count(fields))
		for _, f := range fields {
			r.rec(289, u32(f.whole("fld", 0)), u32(f.whole("item", 0x001000FE)), uint32(0xFFFFFFFF), byte(0))
			r.rec(290)
		}
		r.rec(292)
	}
	if fields := root.child("dataFields").all("dataField"); len(fields) > 0 {
		r.rec(295, count(fields))
		for _, f := range fields {
			data := []any{u32(f.whole("fld", 0)), u32(int64(w.index(f, "subtotal", pivotSums))), u32(int64(w.index(f, "showDataAs", pivotDisplays))), u32(f.whole("baseField", 0)), u32(f.whole("baseItem", 0)), u32(f.whole("numFmtId", 0))}
			if name, ok := f.get("name"); ok {
				data = append(data, byte(1), units(name))
			} else {
				data = append(data, byte(0))
			}
			r.rec(293, data...)
			r.rec(294)
		}
		r.rec(296)
	}
	style := root.child("pivotTableStyleInfo")
	flags := bit(style.yes("showLastColumn", false), 1) | bit(style.yes("showRowStripes", false), 2) | bit(style.yes("showColStripes", false), 3) | bit(style.yes("showRowHeaders", false), 4) | bit(style.yes("showColHeaders", false), 5)
	r.rec(513, uint16(flags), style.orNull("name")) //nolint:gosec // test data
	r.rec(315)
	return r.Bytes()
}

// axesOf returns the axes the field i of the pivot table root is on, a bit for
// each of its rows, its columns, its pages and its data ([MS-XLSB] 2.5.146
// SXAxis).
func axesOf(root *xmlNode, i int) uint32 {
	var axes uint32
	for at, axis := range []struct{ list, field, number string }{{"rowFields", "field", "x"}, {"colFields", "field", "x"}, {"pageFields", "pageField", "fld"}, {"dataFields", "dataField", "fld"}} {
		if slices.ContainsFunc(root.child(axis.list).all(axis.field), func(n *xmlNode) bool { return n.whole(axis.number, 0) == int64(i) }) {
			axes |= 1 << at
		}
	}
	return axes
}

// pivotField writes a field of a pivot table, which is on axes, with its items.
func (w *binaryTwin) pivotField(r *recordWriter, f *xmlNode, axes uint32) {
	subtotals := axes | bit(f.yes("defaultSubtotal", true), 8) | bit(f.yes("compact", true), 28)
	for i, name := range fieldSubtotals {
		subtotals |= bit(f.yes(name, false), 9+i)
	}
	flags := uint32(0x1F) | bit(f.yes("showAll", true), 5) | bit(f.yes("outline", true), 6) | bit(f.yes("insertBlankRow", false), 7) | bit(f.yes("subtotalTop", true), 8) | bit(f.yes("multipleItemSelectionAllowed", false), 19)
	switch f.orEmpty("sortType") {
	case "ascending":
		flags |= 3 << 12
	case "descending":
		flags |= 1 << 12
	}
	r.rec(285, subtotals, uint32(0), flags, uint32(10), uint32(0xFFFFFFFF))
	if items := f.child("items").all("item"); len(items) > 0 {
		r.rec(283, count(items))
		for _, i := range items {
			data := []any{byte(w.index(i, "t", pivotItems)), uint16(bit(i.yes("h", false), 0)), u32(i.whole("x", -1))} //nolint:gosec // test data
			r.rec(282, data...)
			r.rec(281)
		}
		r.rec(284)
	}
	r.rec(286)
}

// pivotCache writes the definition of a pivot cache ([MS-XLSB] 2.1.7.38), and
// keeps its fields for the records.
func (w *binaryTwin) pivotCache(root *xmlNode) []byte {
	var r recordWriter
	r.rec(179, byte(3), byte(3), byte(3), byte(0x10), uint32(0xFFFFFFFF), float64(40000), byte(0), uint32(0), uint32(0))
	source := root.child("cacheSource")
	r.rec(185, u32(int64(w.index(source, "type", pivotSources))), uint32(0))
	if s := source.child("worksheetSource"); s != nil {
		name, isName := s.get("name")
		sheetName, ofSheet := s.get("sheet")
		id, ofBook := s.get("id")
		builtIn := strings.HasPrefix(name, "_xlnm.")
		data := []any{byte(bit(isName, 0)), byte(bit(builtIn, 0)), byte(bit(ofBook, 0) | bit(ofSheet, 1))}
		if ofSheet {
			data = append(data, units(sheetName))
		}
		if ofBook {
			data = append(data, units(id))
		}
		if isName {
			data = append(data, units(strings.TrimPrefix(name, "_xlnm.")))
		} else {
			area, ok := areaOf(s.orEmpty("ref"))
			if !ok {
				w.leave("a pivot cache of no range")
			}
			data = append(data, area)
		}
		r.rec(187, data...)
		r.rec(188)
	}
	r.rec(186)
	fields := root.child("cacheFields").all("cacheField")
	w.cache = nil
	r.rec(181, count(fields))
	for _, f := range fields {
		name := f.orEmpty("name")
		_, computed := f.get("formula")
		ofSource := f.yes("databaseField", true)
		data := []any{uint16(bit(ofSource, 2) | bit(computed, 8)), uint32(0), uint16(0), uint32(0), uint32(0), uint32(0), units(name)} //nolint:gosec // test data
		if computed {
			data = append(data, uint32(3), []byte{0x1E, 1, 0}, uint32(0))
		}
		r.rec(183, data...)
		items := f.child("sharedItems")
		if items != nil {
			w.sharedItems(&r, items)
		}
		if ofSource {
			w.cache = append(w.cache, recordsOf(items))
		}
		if g := f.child("fieldGroup"); g != nil {
			r.rec(219, u32(g.whole("par", -1)), u32(g.whole("base", -1)))
			if g.child("rangePr") != nil {
				r.rec(223, byte(0), byte(3), make([]byte, 24))
				r.rec(224)
			}
			if d := g.child("discretePr"); d != nil {
				r.rec(225, count(d.all("x")))
				for _, x := range d.all("x") {
					r.rec(26, u32(x.whole("v", 0)))
				}
				r.rec(226)
			}
			if items := g.child("groupItems"); items != nil {
				r.rec(221, count(items.kids))
				for _, k := range items.kids {
					w.cacheItem(&r, k)
				}
				r.rec(222)
			}
			r.rec(220)
		}
		r.rec(184)
	}
	r.rec(182)
	r.rec(180)
	return r.Bytes()
}

// recordsOf returns what the records of a cache hold of a field of these shared
// items: an element of that name alone, in the record of all ("x", "n", "d" or
// "s").
func recordsOf(items *xmlNode) string {
	switch {
	case len(items.elements()) > 0:
		return "x"
	case items.yes("containsNumber", false):
		return "n"
	case items.yes("containsDate", false) && !items.yes("containsString", true):
		return "d"
	}
	return "s"
}

// elements returns the children of n that are elements.
func (n *xmlNode) elements() []*xmlNode {
	if n == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(n.kids), func(k *xmlNode) bool { return k.name == "" })
}

// sharedItems writes the values of a field of a cache, those of one type that
// follow one another in one record.
func (w *binaryTwin) sharedItems(r *recordWriter, n *xmlNode) {
	items := n.elements()
	_, ranged := n.get("minValue")
	flags := bit(n.yes("containsSemiMixedTypes", true), 0) | bit(n.yes("containsNonDate", true), 1) | bit(n.yes("containsDate", false), 2) | bit(n.yes("containsString", true), 3) | bit(n.yes("containsBlank", false), 4) |
		bit(n.yes("containsMixedTypes", false), 5) | bit(n.yes("containsNumber", false), 6) | bit(n.yes("containsInteger", false), 7) | bit(ranged, 8) | bit(n.yes("longText", false), 9)
	data := []any{uint16(flags), count(items)} //nolint:gosec // test data
	if ranged {
		data = append(data, n.float("minValue", 0), n.float("maxValue", 0))
	}
	r.rec(189, data...)
	runs := map[string]uint16{"n": 1, "s": 2, "e": 0x10, "d": 0x20}
	plain := func(k *xmlNode) bool { return runs[k.name] != 0 && len(k.attrs) == 1 }
	for len(items) > 0 {
		n := 1
		for n < len(items) && plain(items[0]) && plain(items[n]) && items[n].name == items[0].name {
			n++
		}
		if n < 4 {
			w.cacheItem(r, items[0])
			items = items[1:]
			continue
		}
		data := []any{runs[items[0].name], u32(int64(n))}
		for _, k := range items[:n] {
			data = append(data, w.cacheValue(k))
		}
		r.rec(191, data...)
		r.rec(192)
		items = items[n:]
	}
	r.rec(190)
}

// cacheValue returns the field of a value of a cache.
func (w *binaryTwin) cacheValue(n *xmlNode) any {
	v := n.orEmpty("v")
	switch n.name {
	case "n":
		return n.float("v", 0)
	case "s":
		return units(v)
	case "b":
		return byte(bit(n.yes("v", false), 0))
	case "e":
		return berr[v]
	case "x":
		return u32(n.whole("v", 0))
	case "d":
		at, err := time.Parse("2006-01-02T15:04:05", v)
		if err != nil {
			w.leave("a date " + v)
			return make([]byte, 8)
		}
		y, m, d := at.Year(), int(at.Month()), at.Day()
		if y == 1899 {
			y, m, d = 1900, 1, 0
		}
		return []byte{byte(y), byte(y >> 8), byte(m), 0, byte(d), byte(at.Hour()), byte(at.Minute()), byte(at.Second())} //nolint:gosec // test data
	}
	return []byte{} // of a missing value
}

// cacheItem writes a value of a cache in a record of its own, which has more to
// say of one gone from the source or computed.
func (w *binaryTwin) cacheItem(r *recordWriter, n *xmlNode) {
	typ := strings.Index("mnbesdx", n.name)
	if n.name == "" || typ < 0 {
		return
	}
	gone, computed := n.yes("u", false), n.yes("f", false)
	if !gone && !computed {
		r.rec(20+typ, w.cacheValue(n))
		return
	}
	r.rec(27+typ, w.cacheValue(n), uint16(bit(gone, 0)|bit(computed, 1)), uint32(0))
}

// cacheRecords writes the records of the cache written last ([MS-XLSB]
// 2.1.7.39).
func (w *binaryTwin) cacheRecords(root *xmlNode) []byte {
	var r recordWriter
	records := root.all("r")
	r.rec(193, count(records))
	for _, rec := range records {
		items := rec.elements()
		if slices.EqualFunc(items, w.cache, func(n *xmlNode, kind string) bool { return n.name == kind }) {
			var data []any
			for _, n := range items {
				data = append(data, w.cacheValue(n))
			}
			r.rec(33, data...)
			continue
		}
		r.rec(34)
		for _, n := range items {
			w.cacheItem(&r, n)
		}
	}
	r.rec(194)
	return r.Bytes()
}

// TestConvert_BinaryPivots reads pivot tables whose source is gone, restored
// from the records of their caches, the same from both forms: the fields hold
// values of each type, in records of all and of one each.
func TestConvert_BinaryPivots(t *testing.T) {
	t.Parallel()
	const (
		table      = "xl/pivotTables/pivotTable1.xml"
		definition = "xl/pivotCache/pivotCacheDefinition1.xml"
		records    = "xl/pivotCache/pivotCacheRecords1.xml"
	)
	fonts := xlsx.FontDir(t)
	for name, tc := range map[string]struct{ region, product, sales, records string }{
		"values in the records": {
			`<sharedItems containsSemiMixedTypes="0" containsNonDate="0" containsDate="1" containsString="0" minDate="2024-01-02T00:00:00" maxDate="2024-03-04T00:00:00"/>`,
			`<sharedItems/>`,
			`<sharedItems containsSemiMixedTypes="0" containsString="0" containsNumber="1" minValue="1" maxValue="40"/>`,
			`<r><d v="2024-01-02T00:00:00"/><s v="Apples"/><n v="10.5"/></r><r><d v="2024-03-04T12:30:00"/><s v="Pears"/><n v="40"/></r><r><d v="1899-12-30T06:00:00"/><m/><n v="1"/></r>`,
		},
		"values of each type": {
			`<sharedItems containsBlank="1" containsMixedTypes="1" containsDate="1" count="7"><s v="East"/><m/><n v="12.5"/><b v="1"/><e v="#N/A"/><d v="2024-01-02T00:00:00"/><s v="gone" u="1"/></sharedItems>`,
			`<sharedItems containsMixedTypes="1" containsNumber="1" count="6"><n v="1"/><n v="2"/><n v="3"/><n v="4"/><n v="5"/><s v="Pears"/></sharedItems>`,
			`<sharedItems containsBlank="1" containsString="0" containsNumber="1" minValue="1" maxValue="40"/>`,
			`<r><x v="0"/><x v="1"/><n v="1"/></r><r><x v="1"/><x v="5"/><m/></r><r><x v="2"/><x v="0"/><n v="3"/></r><r><x v="3"/><x v="2"/><n v="4"/></r><r><x v="4"/><x v="3"/><n v="5"/></r><r><x v="5"/><x v="4"/><n v="6"/></r>`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/pivot_table")
			const fieldEnd, root = `</cacheField>`, ` xmlns="` + nsWorkbook + `"`
			files[definition] = []byte(`<pivotCacheDefinition` + root + ` xmlns:r="` + relOffice[:len(relOffice)-1] + `"><cacheSource type="worksheet"><worksheetSource ref="A1:C9" sheet="Gone" r:id="rId9"/></cacheSource>` +
				`<cacheFields><cacheField name="Region">` + tc.region + fieldEnd + `<cacheField name="Product">` + tc.product + fieldEnd + `<cacheField name="Sales">` + tc.sales + fieldEnd + `</cacheFields></pivotCacheDefinition>`)
			const rels = "xl/pivotCache/_rels/pivotCacheDefinition1.xml.rels"
			files[rels] = bytes.Replace(files[rels], []byte("</Relationships>"), []byte(`<Relationship Id="rId9" Type="`+relOffice+`externalLinkPath" Target="book.xlsx" TargetMode="External"/></Relationships>`), 1)
			files[records] = []byte(`<pivotCacheRecords` + root + `>` + tc.records + `</pivotCacheRecords>`)
			files[table] = []byte(`<pivotTableDefinition` + root + ` name="P" cacheId="1" dataCaption="Values"><location ref="A3:D8" firstHeaderRow="1" firstDataRow="2" firstDataCol="1"/>` +
				`<pivotFields><pivotField axis="axisRow" outline="0" showAll="0" sortType="descending"/><pivotField axis="axisCol" compact="0" showAll="0"/><pivotField dataField="1" showAll="0"/></pivotFields>` +
				`<rowFields><field x="0"/></rowFields><colFields><field x="1"/></colFields><dataFields><dataField name="Most" fld="2" subtotal="max"/></dataFields><pivotTableStyleInfo name="PivotStyleMedium4" showRowHeaders="1" showColHeaders="1" showRowStripes="1"/></pivotTableDefinition>`)
			twin, err := newBinaryTwin(files)
			if err != nil {
				t.Fatal(err)
			}
			if len(twin.left) > 0 {
				t.Errorf("neither form holds %v", twin.left)
			}
			if diff := sameBook(t, twin, fonts); diff != "" {
				t.Error(diff)
			}
			if diff := sameDerived(t, twin.binary, fonts); diff != "" {
				t.Error(diff)
			}
			if diff := samePivots(t, twin); diff != "" {
				t.Error(diff)
			}
			pivots, restored, err := xlsx.Pivots(t, packFiles(t, twin.binary))
			if err != nil || len(pivots["Pivot"]) != 1 || len(restored["DPCache_Gone"]) != 1+strings.Count(tc.records, "<r>") {
				t.Errorf("the pivot tables are %+v of %+v, %v", pivots, restored, err)
			}
		})
	}
}
