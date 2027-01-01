package xlsx_test

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/xlsx"
)

// relatedParts writes the parts of records the part owner names, and those that
// each of them names after it.
func (w *binaryTwin) relatedParts(owner string) error {
	rels, err := w.relations(owner)
	if err != nil {
		return err
	}
	for _, r := range rels {
		var write func(root *xmlNode) []byte
		switch path.Base(r.typ) {
		case "comments":
			write = w.comments
		case "sheetMetadata":
			write = w.metadata
		case "pivotTable":
			write = w.pivotTable
		case "pivotCacheDefinition":
			write = w.pivotCache
		case "pivotCacheRecords":
			write = w.cacheRecords
		default:
			continue
		}
		if err := w.write(r.target, write); err != nil {
			return err
		}
	}
	return nil
}

// write writes the records of a part once, for [binaryTwin.save] to keep when
// those of every part are.
func (w *binaryTwin) write(part string, records func(root *xmlNode) []byte) error {
	if w.xml[part] == nil || w.names[binaryName(part)] != "" {
		return nil
	}
	root, err := parseNode(w.xml[part])
	if err != nil {
		return fmt.Errorf("%s: %w", part, err)
	}
	w.names[binaryName(part)] = part
	w.written = append(w.written, writtenPart{part: part, root: root, recs: records(root)})
	return w.relatedParts(part)
}

// comments writes the comments of a sheet ([MS-XLSB] 2.1.7.8).
func (w *binaryTwin) comments(root *xmlNode) []byte {
	var r recordWriter
	r.rec(628)
	r.rec(630)
	for _, a := range root.child("authors").all("author") {
		r.rec(632, units(a.data()))
	}
	r.rec(631)
	r.rec(633)
	for _, c := range root.child("commentList").all("comment") {
		ref, _ := c.get("ref")
		row, col, ok := refOf(ref)
		if !ok {
			w.leave("a comment of no cell")
			c.name = "left"
			continue
		}
		r.rec(635, uint32(c.whole("authorId", 0)), row, row, col, col, make([]byte, 16)) //nolint:gosec // test data
		r.rec(637, w.richFields(c.child("text"))...)
		r.rec(636)
	}
	r.rec(634)
	r.rec(629)
	return r.Bytes()
}

// mdxFunctions and kpiProperties are in the order of their numbers
// ([MS-XLSB] 2.5.149 and 2.5.85).
var (
	mdxFunctions  = []string{"", "m", "v", "s", "c", "r", "p", "k"}
	kpiProperties = []string{"", "v", "g", "s", "t", "w", "m"}
	mdxOrders     = []string{"u", "a", "d", "aa", "ad", "na", "nd"}
)

// metadata writes the metadata of a workbook ([MS-XLSB] 2.1.7.34).
func (w *binaryTwin) metadata(root *xmlNode) []byte {
	var r recordWriter
	number := func(n *xmlNode, name string) uint32 { return uint32(n.whole(name, 0)) } //nolint:gosec // test data
	// list writes the children of a collection between its records.
	list := func(n *xmlNode, begin, end int, kid string, more []any, write func(k *xmlNode)) {
		if n == nil {
			return
		}
		kids := n.all(kid)
		r.rec(begin, append([]any{uint32(len(kids))}, more...)...) //nolint:gosec // test data
		for _, k := range kids {
			write(k)
		}
		r.rec(end)
	}
	r.rec(332)
	list(root.child("metadataTypes"), 334, 336, "metadataType", nil, func(k *xmlNode) {
		name, _ := k.get("name")
		r.rec(335, uint32(0), number(k, "minSupportedVersion"), units(name))
	})
	list(root.child("metadataStrings"), 380, 381, "s", nil, func(k *xmlNode) {
		v, _ := k.get("v")
		r.rec(59, units(v))
	})
	list(root.child("mdxMetadata"), 372, 373, "mdx", nil, func(k *xmlNode) {
		r.rec(54, number(k, "n"), uint32(w.index(k, "f", mdxFunctions))) //nolint:gosec // test data
		for _, t := range k.kids {
			w.mdx(&r, t)
		}
		r.rec(55)
	})
	for _, f := range root.all("futureMetadata") {
		name, _ := f.get("name")
		list(f, 339, 340, "bk", []any{units(name)}, func(*xmlNode) {
			r.rec(52)
			r.rec(35, uint32(0x202))
			r.rec(4096)
			r.rec(4097, uint16(1))
			r.rec(36)
			r.rec(53)
		})
	}
	for i, name := range []string{"cellMetadata", "valueMetadata"} {
		list(root.child(name), 337, 338, "bk", []any{uint32(1 - i)}, func(k *xmlNode) { //nolint:gosec // test data
			fields := []any{uint32(len(k.all("rc")))} //nolint:gosec // test data
			for _, rc := range k.all("rc") {
				fields = append(fields, number(rc, "t"), number(rc, "v"))
			}
			r.rec(51, fields...)
		})
	}
	r.rec(333)
	return r.Bytes()
}

// mdx writes what a cube function says of its value.
func (w *binaryTwin) mdx(r *recordWriter, n *xmlNode) {
	number := func(name string) uint32 { return uint32(n.whole(name, 0)) } //nolint:gosec // test data
	members := n.all("n")
	switch n.name {
	case "t":
		flags := uint16(bit(n.yes("i", false), 5) | bit(n.yes("u", false), 6) | bit(n.yes("b", false), 7) | bit(n.yes("st", false), 8)) //nolint:gosec // test data
		var culture []any
		if ct, ok := n.get("ct"); ok {
			flags |= 3
			culture = []any{units(ct)}
		}
		r.rec(56, append([]any{uint32(len(members)), uint32(0), uint32(0), flags}, culture...)...) //nolint:gosec // test data
	case "ms":
		r.rec(374, number("ns"), uint32(max(slices.Index(mdxOrders, n.orEmpty("o")), 0)), uint32(len(members))) //nolint:gosec // test data
	case "p":
		r.rec(376, number("n"), number("np"))
	case "k":
		r.rec(378, number("n"), uint32(w.index(n, "p", kpiProperties)), number("np")) //nolint:gosec // test data
	default:
		return
	}
	for _, m := range members {
		r.rec(58, uint32(m.whole("x", 0)), byte(bit(m.yes("s", false), 0))) //nolint:gosec // test data
	}
	r.rec(map[string]int{"t": 57, "ms": 375, "p": 377, "k": 379}[n.name])
}

// orEmpty returns the attribute name of n, "" for none.
func (n *xmlNode) orEmpty(name string) string {
	v, _ := n.get(name)
	return v
}

// TestConvert_BinaryServerFormats prints the values of cube functions, whose
// currency the metadata of the workbook holds, the same from both forms.
func TestConvert_BinaryServerFormats(t *testing.T) {
	t.Parallel()
	files := readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/dynamic_arrays")
	files["xl/worksheets/sheet1.xml"] = []byte(`<worksheet xmlns="` + nsWorkbook + `"><sheetData><row r="1"><c r="A1" vm="1"><v>39591</v></c><c r="B1" vm="2"><v>1</v></c><c r="C1" vm="3"><v>1</v></c><c r="D1" vm="4"><v>1</v></c></row></sheetData></worksheet>`)
	files["xl/metadata.xml"] = []byte(`<metadata xmlns="` + nsWorkbook + `"><metadataTypes><metadataType name="XLDAPR" minSupportedVersion="120000"/><metadataType name="XLMDX" minSupportedVersion="120000"/></metadataTypes><metadataStrings><s v="Sales"/><s v="[Profit]"/></metadataStrings>` +
		`<mdxMetadata><mdx n="0" f="v"><t c="1" ct="en-US"><n x="1"/></t></mdx><mdx n="0" f="s"><ms ns="1" c="1" o="d"><n x="1"/></ms></mdx><mdx n="0" f="p"><p n="1" np="1"/></mdx><mdx n="0" f="k"><k n="1" np="1" p="g"/></mdx><mdx n="0" f="m"><t c="1" ct="ja-JP" b="1"><n x="1"/></t></mdx></mdxMetadata>` +
		`<futureMetadata name="XLDAPR"><bk/></futureMetadata><cellMetadata><bk><rc t="1" v="0"/></bk></cellMetadata>` +
		`<valueMetadata><bk><rc t="2" v="0"/></bk><bk><rc t="2" v="4"/></bk><bk><rc t="1" v="0"/></bk><bk><rc t="2" v="1"/></bk></valueMetadata></metadata>`)
	twin, err := newBinaryTwin(files)
	if err != nil {
		t.Fatal(err)
	}
	fonts := xlsx.FontDir(t)
	if diff := sameBook(t, twin, fonts); diff != "" {
		t.Error(diff)
	}
	if diff := sameDerived(t, twin.binary, fonts); diff != "" {
		t.Error(diff)
	}
	with, _ := convertBook(t, packFiles(t, twin.binary), fonts)
	for name, part := range twin.binary {
		if strings.HasSuffix(name, "metadata.bin") {
			twin.binary[name] = bytes.ReplaceAll(part, []byte("e\x00n\x00-\x00U\x00S\x00"), []byte("x\x00x\x00-\x00X\x00X\x00"))
		}
	}
	if without, _ := convertBook(t, packFiles(t, twin.binary), fonts); bytes.Equal(with, without) {
		t.Error("the currency of the metadata is not that of the cells")
	}
}

// TestConvert_BinaryOtherSheets reports the sheets that are no worksheets, of
// a dialog and of macros, as their .xlsx does.
func TestConvert_BinaryOtherSheets(t *testing.T) {
	t.Parallel()
	fonts := xlsx.FontDir(t)
	for _, kind := range []string{relOffice + "dialogsheet", "http://schemas.microsoft.com/office/2006/relationships/xlMacrosheet", "http://schemas.microsoft.com/office/2006/relationships/xlIntlMacrosheet"} {
		files := readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/many_sheets")
		const rels = "xl/_rels/workbook.xml.rels"
		files[rels] = bytes.Replace(files[rels], []byte(relOffice+"worksheet"), []byte(kind), 1)
		twin, err := newBinaryTwin(files)
		if err != nil {
			t.Fatal(err)
		}
		if diff := sameBook(t, twin, fonts); diff != "" {
			t.Errorf("%s: %s", kind, diff)
		}
		if _, says := convertBook(t, packFiles(t, twin.binary), fonts); !strings.Contains(says, "is not a worksheet: it prints empty") {
			t.Errorf("%s: says %q", kind, says)
		}
	}
}
