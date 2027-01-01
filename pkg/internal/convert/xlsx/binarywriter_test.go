package xlsx_test

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// The writer of this file saves an .xlsx workbook as Excel saves the .xlsb of
// it, from [MS-XLSB] and from the workbooks Excel saved in both forms. It
// shares nothing with the package that reads one: a mistake both would make
// must be made twice.

// xmlNode is an element of a part, or its character data where name is "".
type xmlNode struct {
	space, prefix, name string
	attrs               []xmlAttr
	kids                []*xmlNode
	text                string
}

type xmlAttr struct {
	space, prefix, name, value string
	written                    bool
}

// parseNode parses a part, its prefixes kept.
func parseNode(data []byte) (*xmlNode, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	type open struct {
		n     *xmlNode
		scope map[string]string
	}
	root := &xmlNode{}
	stack := []open{{n: root, scope: map[string]string{"xml": "xml"}}}
	for {
		tok, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			if len(root.kids) == 0 {
				return nil, errors.New("no root")
			}
			for _, k := range root.kids {
				if k.name != "" {
					return k, nil
				}
			}
			return nil, errors.New("no root element")
		}
		if err != nil {
			return nil, err
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			scope := top.scope
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					next := map[string]string{}
					for k, v := range scope {
						next[k] = v
					}
					for _, a := range t.Attr {
						if a.Name.Space == "xmlns" {
							next[a.Name.Local] = a.Value
						} else if a.Name.Space == "" && a.Name.Local == "xmlns" {
							next[""] = a.Value
						}
					}
					scope = next
					break
				}
			}
			n := &xmlNode{space: scope[t.Name.Space], prefix: t.Name.Space, name: t.Name.Local}
			for _, a := range t.Attr {
				attr := xmlAttr{prefix: a.Name.Space, name: a.Name.Local, value: a.Value}
				if a.Name.Space != "" {
					attr.space = scope[a.Name.Space]
				}
				attr.written = a.Name.Space == "xmlns" || a.Name.Local == "xmlns"
				n.attrs = append(n.attrs, attr)
			}
			top.n.kids = append(top.n.kids, n)
			stack = append(stack, open{n: n, scope: scope})
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			top.n.kids = append(top.n.kids, &xmlNode{text: string(t)})
		}
	}
}

// bytes returns the part the node is the root of.
func (n *xmlNode) bytes() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	n.write(&b)
	return b.Bytes()
}

func (n *xmlNode) write(b *bytes.Buffer) {
	if n.name == "" {
		_ = xml.EscapeText(b, []byte(n.text))
		return
	}
	name := func(prefix, local string) string {
		if prefix == "" {
			return local
		}
		return prefix + ":" + local
	}
	b.WriteString("<" + name(n.prefix, n.name))
	for _, a := range n.attrs {
		b.WriteString(" " + name(a.prefix, a.name) + `="`)
		_ = xml.EscapeText(b, []byte(a.value))
		b.WriteString(`"`)
	}
	b.WriteString(">")
	for _, k := range n.kids {
		k.write(b)
	}
	b.WriteString("</" + name(n.prefix, n.name) + ">")
}

// child returns the first child name of SpreadsheetML, nil for none.
func (n *xmlNode) child(name string) *xmlNode {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

// all returns the children name.
func (n *xmlNode) all(name string) []*xmlNode {
	if n == nil {
		return nil
	}
	var out []*xmlNode
	for _, k := range n.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

// data returns the character data of n.
func (n *xmlNode) data() string {
	if n == nil {
		return ""
	}
	var s strings.Builder
	for _, k := range n.kids {
		if k.name == "" {
			s.WriteString(k.text)
		}
	}
	return s.String()
}

// get returns the attribute name, and marks it written.
func (n *xmlNode) get(name string) (string, bool) {
	if n == nil {
		return "", false
	}
	for i := range n.attrs {
		if n.attrs[i].name == name {
			n.attrs[i].written = true
			return n.attrs[i].value, true
		}
	}
	return "", false
}

func (n *xmlNode) put(name, value string) {
	for i := range n.attrs {
		if n.attrs[i].name == name {
			n.attrs[i].value, n.attrs[i].written = value, true
			return
		}
	}
	n.attrs = append(n.attrs, xmlAttr{name: name, value: value, written: true})
}

func (n *xmlNode) drop(name string) {
	n.attrs = slices.DeleteFunc(n.attrs, func(a xmlAttr) bool { return a.name == name })
}

// yes returns the boolean attribute name, def when it is absent.
func (n *xmlNode) yes(name string, def bool) bool {
	v, ok := n.get(name)
	if !ok {
		return def
	}
	return v == "1" || v == "true" || v == "on"
}

func (n *xmlNode) whole(name string, def int64) int64 {
	v, ok := n.get(name)
	if !ok {
		return def
	}
	i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return def
	}
	return i
}

func (n *xmlNode) float(name string, def float64) float64 {
	v, ok := n.get(name)
	if !ok {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return def
	}
	return f
}

// binaryTwin is a workbook in both forms, and what the .xlsb of it cannot say
// or does not say yet, which it leaves out of both, with how often it does.
type binaryTwin struct {
	xml, binary map[string][]byte
	left        map[string]int
	// names maps the names of the .xlsb's own parts to those of the .xlsx.
	names map[string]string
	fonts []*xmlNode
	// strs are the shared strings, book what the formulas name, and formulas
	// those of the sheet being written.
	strs     []*xmlNode
	book     binaryBook
	formulas binaryFormulas
	// formats are the differential formats the rules of 2010 hold.
	formats []*xmlNode
	// cache are what the records of the pivot cache written last hold of each
	// field, one record of all ([recordsOf]).
	cache []string
	// written are the parts to save, when all are written.
	written []writtenPart
}

// writtenPart is a part in both forms.
type writtenPart struct {
	part string
	root *xmlNode
	recs []byte
}

func (w *binaryTwin) leave(what string) { w.left[what]++ }

const (
	nsWorkbook = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	relOffice  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	relTypes   = "http://schemas.openxmlformats.org/package/2006/relationships"
)

// newBinaryTwin writes the workbook of files in both forms. It fails for one
// no .xlsb is written of.
func newBinaryTwin(files map[string][]byte) (*binaryTwin, error) {
	w := &binaryTwin{xml: map[string][]byte{}, binary: map[string][]byte{}, left: map[string]int{}, names: map[string]string{}}
	for name, data := range files {
		name = ownerCase(files, name)
		w.xml[name], w.binary[name] = data, data
	}
	main, err := w.target("", "officeDocument")
	if err != nil {
		return nil, err
	}
	book, err := parseNode(files[main])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", main, err)
	}
	if book.space != nsWorkbook || book.name != "workbook" {
		return nil, fmt.Errorf("a workbook of %s %s", book.space, book.name)
	}
	var strs, styles *xmlNode
	strsPart, err := w.target(main, "sharedStrings")
	if err == nil && files[strsPart] != nil {
		if strs, err = parseNode(files[strsPart]); err != nil {
			return nil, fmt.Errorf("%s: %w", strsPart, err)
		}
	}
	stylesPart, err := w.target(main, "styles")
	if err == nil && files[stylesPart] != nil {
		if styles, err = parseNode(files[stylesPart]); err != nil {
			return nil, fmt.Errorf("%s: %w", stylesPart, err)
		}
	}
	if styles != nil {
		w.fonts = styles.child("fonts").all("font")
	}
	w.strs = strs.all("si")
	if err := w.readBook(main, book); err != nil {
		return nil, err
	}
	rels, err := w.relations(main)
	if err != nil {
		return nil, err
	}
	for _, r := range rels {
		kind := strings.TrimPrefix(r.typ, relOffice)
		if kind != "worksheet" && kind != "chartsheet" && kind != "dialogsheet" || files[r.target] == nil || w.names[binaryName(r.target)] != "" {
			continue
		}
		sheet, err := parseNode(files[r.target])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.target, err)
		}
		if sheet.space != nsWorkbook {
			return nil, fmt.Errorf("%s: a sheet of %s", r.target, sheet.space)
		}
		w.formulas = binaryFormulas{sheet: w.sheetIndex(main, r.target), shared: map[string]*formulaCell{}}
		recs, err := w.sheet(sheet)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.target, err)
		}
		w.written = append(w.written, writtenPart{part: r.target, root: sheet, recs: recs})
		w.names[binaryName(r.target)] = r.target
		if err := w.relatedParts(r.target); err != nil {
			return nil, err
		}
	}
	if err := w.relatedParts(main); err != nil {
		return nil, err
	}
	var recs []byte
	if strs != nil {
		recs = w.sharedStrings(strs)
	}
	if styles != nil {
		// Written after every string, for the styles hold the fonts of runs.
		w.save(stylesPart, styles, w.styleSheet(styles))
	}
	if strs != nil {
		w.save(strsPart, strs, recs)
	}
	for _, p := range w.written {
		w.save(p.part, p.root, p.recs)
	}
	// Written last, for its formulas name what the workbook lists.
	w.save(main, book, w.workbook(book))
	w.rename()
	return w, nil
}

// ownerCase returns the name of a part, in the case of the part it relates for
// one of relationships: a package tells no names apart by their case.
func ownerCase(files map[string][]byte, name string) string {
	owner, ok := strings.CutSuffix(name, ".rels")
	if !ok || files[path.Join(path.Dir(path.Dir(name)), path.Base(owner))] != nil {
		return name
	}
	for part := range files {
		if strings.EqualFold(relsName(part), name) {
			return relsName(part)
		}
	}
	return name
}

func (w *binaryTwin) save(part string, root *xmlNode, recs []byte) {
	w.unwritten(root)
	w.xml[part] = root.bytes()
	name := binaryName(part)
	delete(w.binary, part)
	w.binary[name] = recs
	w.names[name] = part
}

// binaryName returns the name of the .xlsb form of a part.
func binaryName(part string) string { return strings.TrimSuffix(part, path.Ext(part)) + ".bin" }

// relation is a relationship within the package.
type relation struct{ typ, target string }

func relsName(part string) string {
	return path.Join(path.Dir(part), "_rels", path.Base(part)+".rels")
}

func resolvePart(part, target string) string {
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(path.Clean(target), "/")
	}
	return path.Join(path.Dir(part), target)
}

func (w *binaryTwin) relations(part string) ([]relation, error) {
	name := relsName(part)
	if part == "" {
		name = "_rels/.rels"
	}
	data := w.xml[name]
	if data == nil {
		return nil, nil
	}
	root, err := parseNode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var out []relation
	for _, k := range root.all("Relationship") {
		mode, _ := k.get("TargetMode")
		typ, _ := k.get("Type")
		target, _ := k.get("Target")
		if mode != "External" {
			out = append(out, relation{typ: typ, target: resolvePart(part, target)})
		}
	}
	return out, nil
}

func (w *binaryTwin) target(part, kind string) (string, error) {
	rels, err := w.relations(part)
	if err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.typ == relOffice+kind {
			return r.target, nil
		}
	}
	return "", fmt.Errorf("no relationship %s", kind)
}

// rename points the relationships and the content types of the .xlsb at its
// own parts.
func (w *binaryTwin) rename() {
	own := map[string]string{}
	for bin, part := range w.names {
		own[part] = bin
	}
	for name, data := range w.xml {
		switch {
		case name == "[Content_Types].xml":
			root, err := parseNode(data)
			if err != nil {
				continue // as damaged in both
			}
			for _, k := range root.all("Override") {
				part, _ := k.get("PartName")
				bin := own[strings.TrimPrefix(part, "/")]
				if bin == "" {
					continue
				}
				typ, _ := k.get("ContentType")
				typ = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(typ, typeMain), typeExcel), "+xml")
				if strings.HasSuffix(typ, ".main") {
					typ = "sheet.binary.macroEnabled.main"
				}
				k.put("PartName", "/"+bin)
				k.put("ContentType", typeExcel+typ)
			}
			w.binary[name] = root.bytes()
		case strings.HasSuffix(name, ".rels"):
			root, err := parseNode(data)
			if err != nil {
				continue // as damaged in both
			}
			part := strings.TrimSuffix(path.Join(path.Dir(path.Dir(name)), path.Base(name)), ".rels")
			for _, k := range root.all("Relationship") {
				target, _ := k.get("Target")
				if mode, _ := k.get("TargetMode"); mode == "External" {
					continue
				}
				if bin := own[resolvePart(part, target)]; bin != "" {
					k.put("Target", "/"+bin)
				}
			}
			to := name
			if bin := own[part]; bin != "" {
				to = relsName(bin)
				delete(w.binary, name)
			}
			w.binary[to] = root.bytes()
		}
	}
}

// unwritable are the attributes and elements the reader of a workbook does
// not look at, which the writer leaves out of the .xlsb without a word. Any
// other it does not write is left with one.
var unwritable = map[string]bool{
	"@Ignorable": true, "@uid": true, "@count": true, "@uniqueCount": true, "@dyDescent": true, "@spans": true, "@appName": true,
	"@lowestEdited": true, "@rupBuild": true, "@codeName": true, "@space": true, "@x14ac:dyDescent": true,
	"workbook/bookViews": true, "workbook/extLst": true, "workbook/AlternateContent": true, "workbook/revisionPtr": true,
	"workbook/workbookProtection": true, "workbook/fileRecoveryPr": true, "workbook/customWorkbookViews": true,
	"workbook/fileSharing": true, "workbook/functionGroups": true, "workbook/smartTagPr": true, "workbook/smartTagTypes": true,
	"workbook/webPublishing": true, "workbook/oleSize": true, "workbook/webPublishObjects": true,
	"worksheet/dimension": true, "sheetProtection@*": true, "worksheet/phoneticPr": true, "worksheet/dataValidations": true,
	"worksheet/ignoredErrors": true, "worksheet/sheetCalcPr": true, "worksheet/customSheetViews": true,
	"worksheet/protectedRanges": true, "worksheet/sortState": true, "worksheet/customProperties": true, "worksheet/cellWatches": true,
	"worksheet/smartTags": true, "worksheet/webPublishItems": true, "worksheet/scenarios": true, "worksheet/dataConsolidate": true,
	"chartsheet/sheetProtection": true, "chartsheet/customSheetViews": true, "chartsheet/webPublishItems": true,
	"sheetView/pane": true, "sheetView/selection": true, "sheetView/pivotSelection": true, "sheetView/extLst": true,
	"sheetPr/tabColor": true, "sheetPr/outlinePr": true, "protection@*": true, "xf/extLst": true, "font/family": true, "font/charset": true,
	"font/outline": true, "font/shadow": true, "font/condense": true, "font/extend": true, "rPr/family": true, "rPr/charset": true,
	"rPr/outline": true, "rPr/shadow": true, "rPr/condense": true, "rPr/extend": true, "si/rPh": true, "si/phoneticPr": true,
	"is/rPh": true, "is/phoneticPr": true, "dxf/alignment": true, "dxf/protection": true, "dxf/extLst": true, "colors/mruColors": true,
	"cellStyle/extLst": true, "dxfs/extLst": true,
	"workbookPr@*": true, "calcPr@*": true, "sheetView@*": true, "sheetPr@*": true, "tableStyles@*": true, "row@collapsed": true,
	"row@outlineLevel": true, "col@bestFit": true, "col@customWidth": true, "col@outlineLevel": true, "col@collapsed": true, "col@phonetic": true,
	"f@ca": true, "f@aca": true, "f@bx": true, "definedName@*": true, "externalBook/sheetDataSet": true, "table@*": true,
	"tableColumn@*": true, "tableColumn/calculatedColumnFormula": true, "tableColumn/totalsRowFormula": true, "tableColumn/xmlColumnPr": true,
	"tableColumn/extLst": true, "table/sortState": true, "table/extLst": true, "autoFilter/sortState": true, "autoFilter/extLst": true,
	"filterColumn/*": true, "filterColumn@hiddenButton": true, "filterColumn@showButton": true,
	"row@ph": true, "c@ph": true, "sheetFormatPr@outlineLevelRow": true, "sheetFormatPr@outlineLevelCol": true, "sheetFormatPr@thickTop": true,
	"sheetFormatPr@thickBottom": true, "xf@applyNumberFormat": true, "xf@applyFont": true, "xf@applyFill": true, "xf@applyBorder": true,
	"xf@applyAlignment": true, "xf@applyProtection": true, "xf@quotePrefix": true, "xf@pivotButton": true, "alignment@justifyLastLine": true,
	"alignment@relativeIndent": true, "cellStyle@customBuiltin": true, "cellStyle@hidden": true, "cellStyle@iLevel": true,
	"rowBreaks@manualBreakCount": true, "colBreaks@manualBreakCount": true, "brk@min": true, "brk@max": true, "brk@pt": true,
	"printOptions@gridLinesSet": true, "pageSetup@horizontalDpi": true, "pageSetup@verticalDpi": true, "pageSetup@copies": true,
	"pageSetup@id": true, "hyperlink@display": true, "hyperlink@tooltip": true, "xf@xfId": true, "border@outline": true,
	"tableStyle@count": true,
	// What the sheet says of its controls and of its objects is read in the
	// drawing of its comments, which is of XML in both forms.
	"worksheet/AlternateContent": true, "worksheet/controls": true, "worksheet/oleObjects": true,
	"comments/extLst": true, "comment/commentPr": true, "comment@guid": true, "comment@shapeId": true, "text/rPh": true, "text/phoneticPr": true,
	"metadata/extLst": true, "metadataType@*": true, "bk/extLst": true, "t@c": true, "t@si": true, "t@fi": true, "t@bc": true, "t@fc": true, "ms@c": true,
	"pivotTableDefinition@*": true, "pivotTableDefinition/formats": true, "pivotTableDefinition/conditionalFormats": true, "pivotTableDefinition/chartFormats": true,
	"pivotTableDefinition/pivotHierarchies": true, "pivotTableDefinition/filters": true, "pivotTableDefinition/rowHierarchiesUsage": true, "pivotTableDefinition/colHierarchiesUsage": true,
	"pivotTableDefinition/extLst": true, "pivotField@*": true, "pivotField/autoSortScope": true, "pivotField/extLst": true, "item@*": true, "pageField@*": true, "dataField@*": true, "dataField/extLst": true,
	"pivotCacheDefinition@*": true, "pivotCacheDefinition/cacheHierarchies": true, "pivotCacheDefinition/kpis": true, "pivotCacheDefinition/tupleCache": true, "pivotCacheDefinition/calculatedItems": true,
	"pivotCacheDefinition/calculatedMembers": true, "pivotCacheDefinition/dimensions": true, "pivotCacheDefinition/measureGroups": true, "pivotCacheDefinition/maps": true, "pivotCacheDefinition/extLst": true,
	"cacheSource@connectionId": true, "cacheSource/consolidation": true, "cacheSource/extLst": true, "cacheField@*": true, "cacheField/mpMap": true, "cacheField/extLst": true, "sharedItems@*": true, "rangePr@*": true,
	// What the other extensions of a sheet and those of the styles hold shows
	// on no page.
	"styleSheet/extLst": true,
	"ext@uri":           true, "ext/dataValidations": true, "ext/slicerList": true, "ext/ignoredErrors": true, "ext/protectedRanges": true,
	"ext/timelineRefs": true, "ext/webExtensions": true, "ext/PLV": true, "cfRule@activePresent": true,
}

// unwritten leaves, with a word, each attribute of the tree nothing wrote.
func (w *binaryTwin) unwritten(n *xmlNode) {
	for _, a := range n.attrs {
		if !a.written && !unwritable["@"+a.name] && !unwritable[n.name+"@"+a.name] && !unwritable[n.name+"@*"] {
			w.leave("attribute " + n.name + "@" + a.name)
		}
	}
	for _, k := range n.kids {
		if k.name == "" || unwritable[n.name+"/*"] || unwritable[n.name+"/"+k.name] {
			continue
		}
		w.unwritten(k)
	}
}

// recordWriter writes records ([MS-XLSB] 2.1.4).
type recordWriter struct{ bytes.Buffer }

// rec writes the record typ of the fields: integers of their own size, a
// float64 as an Xnum, a string as an XLWideString.
func (r *recordWriter) rec(typ int, fields ...any) {
	var b bytes.Buffer
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch v := f.(type) {
		case []any:
			fields = slices.Concat(fields[:i+1], v, fields[i+1:])
		case string:
			u := utf16.Encode([]rune(v))
			_ = binary.Write(&b, binary.LittleEndian, uint32(len(u))) //nolint:gosec // test data
			_ = binary.Write(&b, binary.LittleEndian, u)
		case []uint16:
			_ = binary.Write(&b, binary.LittleEndian, uint32(len(v))) //nolint:gosec // test data
			_ = binary.Write(&b, binary.LittleEndian, v)
		case null:
			b.Write([]byte{0xFF, 0xFF, 0xFF, 0xFF})
		default:
			if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
				panic(err)
			}
		}
	}
	if typ < 128 {
		r.WriteByte(byte(typ))
	} else {
		r.Write([]byte{byte(typ&0x7F | 0x80), byte(typ >> 7)})
	}
	size := b.Len()
	for size >= 128 {
		r.WriteByte(byte(size&0x7F | 0x80))
		size >>= 7
	}
	r.WriteByte(byte(size))
	r.Write(b.Bytes())
}

// null is a string that is none.
type null struct{}

var escapedChar = regexp.MustCompile(`_x[0-9A-Fa-f]{4}_`)

// units returns the characters an ST_Xstring stands for.
func units(s string) []uint16 {
	var out []uint16
	for {
		at := escapedChar.FindStringIndex(s)
		if at == nil {
			return append(out, utf16.Encode([]rune(s))...)
		}
		out = append(out, utf16.Encode([]rune(s[:at[0]]))...)
		c, _ := strconv.ParseUint(s[at[0]+2:at[0]+6], 16, 16)
		out = append(out, uint16(c))
		s = s[at[1]:]
	}
}

// orNull returns the attribute name as a string, or none.
func (n *xmlNode) orNull(name string) any {
	if v, ok := n.get(name); ok {
		return units(v)
	}
	return null{}
}

func bit(v bool, at int) uint32 {
	if v {
		return 1 << at
	}
	return 0
}

// steps writes the attribute name of n in whole steps of 1/per, in both
// forms, and returns their number.
func (w *binaryTwin) steps(n *xmlNode, name string, def float64, per float64) int64 {
	v := n.float(name, def)
	s := math.Round(v * per)
	if s/per != v {
		w.leave("a fraction of " + n.name + "@" + name)
	}
	n.put(name, strconv.FormatFloat(s/per, 'g', -1, 64))
	return int64(s)
}

// maxRowHeight is the most points a row is high, which both forms hold
// ([MS-XLSB] 2.4.772, miyRw).
const maxRowHeight = 409.5

// workbook writes the workbook part ([MS-XLSB] 2.1.7.61).
func (w *binaryTwin) workbook(book *xmlNode) []byte {
	var r recordWriter
	r.rec(131)
	if v := book.child("fileVersion"); v != nil {
		app, _ := v.get("appName")
		low, _ := v.get("lowestEdited")
		build, _ := v.get("rupBuild")
		last, _ := v.get("lastEdited")
		r.rec(128, [16]byte{}, app, last, low, build)
	}
	pr := book.child("workbookPr")
	name, _ := pr.get("codeName")
	r.rec(153, bit(pr.yes("date1904", false), 0)|1<<5|1<<16, uint32(pr.whole("defaultThemeVersion", 0)), name)
	r.rec(143)
	for _, s := range book.child("sheets").all("sheet") {
		state, _ := s.get("state")
		id, _ := s.get("id")
		name, _ := s.get("name")
		r.rec(156, uint32(max(slices.Index([]string{"visible", "hidden", "veryHidden"}, state), 0)), uint32(s.whole("sheetId", 1)), id, units(name))
	}
	r.rec(144)
	names := w.nameRecords(book)
	if len(w.book.links) > 0 || len(w.book.xtis) > 0 {
		r.rec(353)
		r.rec(357)
		for _, l := range w.book.links {
			r.rec(355, l.id)
		}
		r.rec(358)
		fields := []any{uint32(len(w.book.xtis))} //nolint:gosec // test data
		for _, x := range w.book.xtis {
			fields = append(fields, x)
		}
		r.rec(362, fields...)
		r.rec(354)
	}
	r.Write(names)
	if c := book.child("calcPr"); c != nil {
		flags := bit(c.yes("fullCalcOnLoad", false), 0) | 1<<1 | 1<<3 | 1<<5 | 1<<6 | 1<<8
		r.rec(157, uint32(c.whole("calcId", 0)), uint32(1), uint32(c.whole("iterateCount", 100)), c.float("iterateDelta", 0.001), uint32(1), uint16(flags))
	}
	if caches := book.child("pivotCaches").all("pivotCache"); len(caches) > 0 {
		r.rec(384)
		for _, c := range caches {
			id, _ := c.get("id")
			r.rec(386, u32(c.whole("cacheId", 0)), id)
			r.rec(387)
		}
		r.rec(385)
	}
	r.rec(132)
	return r.Bytes()
}

// colorBytes returns a color ([MS-XLSB] 2.4.337), def for a nil n: the kind,
// the index, the tint and the red, green, blue and alpha.
func (w *binaryTwin) colorBytes(n *xmlNode, def [8]byte) [8]byte {
	if n == nil {
		return def
	}
	c := [8]byte{0: 1, 7: 0xFF}
	theme, isTheme := n.get("theme")
	rgb, isRGB := n.get("rgb")
	indexed, isIndexed := n.get("indexed")
	n.get("auto")
	number := func(s string) byte {
		v, err := strconv.ParseUint(s, 10, 8)
		if err != nil {
			w.leave("color out of range")
		}
		return byte(v)
	}
	switch {
	case isTheme:
		c[0], c[1] = 3<<1|1, number(theme)
		if isRGB || isIndexed {
			w.leave("color of two kinds")
		}
		n.drop("rgb")
		n.drop("indexed")
	case isRGB:
		v, err := strconv.ParseUint(rgb, 16, 32)
		if err != nil {
			w.leave("color out of range")
			n.put("rgb", "FF000000")
			v = 0xFF000000
		}
		if len(rgb) == 6 {
			w.leave("color without alpha")
			v |= 0xFF000000
			n.put("rgb", fmt.Sprintf("%08X", v))
		}
		c = [8]byte{2<<1 | 1, 0xFF, 0, 0, byte(v >> 16), byte(v >> 8), byte(v), byte(v >> 24)}
	case isIndexed:
		c[0], c[1] = 1<<1|1, number(indexed)
	default:
		c[1] = 64
	}
	if _, ok := n.get("tint"); ok {
		t := int16(w.steps(n, "tint", 0, 32767))
		if t == 0 {
			n.drop("tint")
		}
		binary.LittleEndian.PutUint16(c[2:], uint16(t))
	}
	return c
}

// fontFields returns the fields of a font ([MS-XLSB] 2.4.690) from a font or
// from the properties of a run, whose size and name it adds where they are
// missing: the record has no way to say it.
func (w *binaryTwin) fontFields(n *xmlNode, nameElement string) []any {
	on := func(name string) bool {
		k := n.child(name)
		return k != nil && k.yes("val", true)
	}
	add := func(name, value string) *xmlNode {
		k := n.child(name)
		if k == nil {
			w.leave("a font without " + name)
			k = &xmlNode{space: n.space, prefix: n.prefix, name: name}
			n.kids = append(n.kids, k)
		}
		if v, _ := k.get("val"); strings.TrimSpace(v) == "" {
			k.put("val", value)
		}
		return k
	}
	size := w.steps(add("sz", "11"), "val", 11, 20)
	name, _ := add(nameElement, "Calibri").get("val")
	weight := uint16(400)
	if on("b") {
		weight = 700
	}
	line := byte(0)
	if u := n.child("u"); u != nil {
		v, ok := u.get("val")
		if !ok {
			v = "single"
		}
		line = map[string]byte{"single": 1, "double": 2, "singleAccounting": 0x21, "doubleAccounting": 0x22}[v]
	}
	script := uint16(0)
	if v := n.child("vertAlign"); v != nil {
		s, _ := v.get("val")
		script = map[string]uint16{"superscript": 1, "subscript": 2}[s]
	}
	scheme := byte(0)
	if v := n.child("scheme"); v != nil {
		s, _ := v.get("val")
		scheme = map[string]byte{"major": 1, "minor": 2}[s]
	}
	return []any{
		uint16(size), uint16(bit(on("i"), 1) | bit(on("strike"), 3) | bit(on("outline"), 4) | bit(on("shadow"), 5)), weight, script, line,
		byte(n.child("family").whole("val", 0)), byte(n.child("charset").whole("val", 0)), byte(0),
		w.colorBytes(n.child("color"), [8]byte{1, 64}), scheme, units(name),
	}
}

var fillNames = []string{
	"none", "solid", "mediumGray", "darkGray", "lightGray", "darkHorizontal", "darkVertical", "darkDown", "darkUp", "darkGrid", "darkTrellis",
	"lightHorizontal", "lightVertical", "lightDown", "lightUp", "lightGrid", "lightTrellis", "gray125", "gray0625",
}

var lineNames = []string{
	"none", "thin", "medium", "dashed", "dotted", "thick", "double", "hair", "mediumDashed", "dashDot", "mediumDashDot", "dashDotDot",
	"mediumDashDotDot", "slantDashDot",
}

func (w *binaryTwin) index(n *xmlNode, attr string, names []string) int {
	v, ok := n.get(attr)
	if !ok {
		return 0
	}
	i := slices.Index(names, v)
	if i < 0 {
		w.leave("a value of " + n.name + "@" + attr)
		n.drop(attr)
		return 0
	}
	return i
}

// The colors of a fill that names none: those of the text and of the window.
var (
	textColor   = [8]byte{3, 64, 0, 0, 0, 0, 0, 0xFF}
	windowColor = [8]byte{3, 65, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}
)

func (w *binaryTwin) fillFields(n *xmlNode) []any {
	pattern, fore, back := uint32(0), textColor, windowColor
	var kind uint32
	var g [5]float64
	var stops []any
	if p := n.child("patternFill"); p != nil {
		pattern = uint32(w.index(p, "patternType", fillNames)) //nolint:gosec // test data
		fore = w.colorBytes(p.child("fgColor"), textColor)
		back = w.colorBytes(p.child("bgColor"), windowColor)
	} else if p := n.child("gradientFill"); p != nil {
		pattern = 0x28
		kind = uint32(w.index(p, "type", []string{"linear", "path"})) //nolint:gosec // test data
		for i, name := range []string{"degree", "left", "right", "top", "bottom"} {
			g[i] = p.float(name, 0)
		}
		for _, s := range p.all("stop") {
			stops = append(stops, w.colorBytes(s.child("color"), [8]byte{1, 64}), s.float("position", 0))
		}
	}
	out := []any{pattern, fore, back, kind, g, uint32(len(stops) / 2)} //nolint:gosec // test data
	return append(out, stops...)
}

// styleSheet writes the styles part ([MS-XLSB] 2.1.7.50), the fonts of the
// runs after its own.
func (w *binaryTwin) styleSheet(root *xmlNode) []byte {
	var r recordWriter
	r.rec(278)
	group := func(section, item string, begin, end int, each func(n *xmlNode)) {
		s := root.child(section)
		if s == nil {
			return
		}
		items := s.all(item)
		r.rec(begin, uint32(len(items))) //nolint:gosec // test data
		for _, n := range items {
			each(n)
		}
		r.rec(end)
	}
	group("numFmts", "numFmt", 615, 616, func(n *xmlNode) {
		code, _ := n.get("formatCode")
		r.rec(44, uint16(n.whole("numFmtId", 0)), units(code))
	})
	if fonts := root.child("fonts"); fonts != nil {
		own := len(fonts.all("font"))
		r.rec(611, uint32(len(w.fonts))) //nolint:gosec // test data
		for i, f := range w.fonts {
			name := "name"
			if i >= own {
				name = "rFont"
			}
			r.rec(43, w.fontFields(f, name)...)
		}
		if fonts.yes("knownFonts", false) {
			r.rec(37, uint16(1), uint16(0x0E02), uint16(0x8000))
			r.rec(1025)
			r.rec(38)
		}
		r.rec(612)
	}
	group("fills", "fill", 603, 604, func(n *xmlNode) { r.rec(45, w.fillFields(n)...) })
	group("borders", "border", 613, 614, func(n *xmlNode) {
		fields := []any{byte(bit(n.yes("diagonalDown", false), 0) | bit(n.yes("diagonalUp", false), 1))}
		for _, names := range [][]string{{"top"}, {"bottom"}, {"left", "start"}, {"right", "end"}, {"diagonal"}} {
			var side *xmlNode
			for _, name := range names {
				if side == nil {
					side = n.child(name)
				}
			}
			fields = append(fields, uint16(w.index(side, "style", lineNames)), w.colorBytes(side.child("color"), [8]byte{1})) //nolint:gosec // test data
		}
		r.rec(46, fields...)
	})
	xf := func(style bool) func(n *xmlNode) {
		return func(n *xmlNode) {
			parent := uint16(n.whole("xfId", 0))
			if style {
				parent = 0xFFFF
			}
			a := n.child("alignment")
			flags := uint32(w.index(a, "horizontal", []string{"general", "left", "center", "right", "fill", "justify", "centerContinuous", "distributed"})) //nolint:gosec // test data
			vertical := 2
			if _, ok := a.get("vertical"); ok {
				vertical = w.index(a, "vertical", []string{"top", "center", "bottom", "justify", "distributed"})
			}
			flags |= uint32(vertical)<<3 | bit(a.yes("wrapText", false), 6) | bit(a.yes("shrinkToFit", false), 8) | uint32(a.whole("readingOrder", 0))<<10 | bit(n.child("protection").yes("locked", true), 12) | bit(n.child("protection").yes("hidden", false), 13) //nolint:gosec // test data
			if h, ok := a.get("horizontal"); ok && h == "general" {
				if a.whole("textRotation", 0) != 0 {
					w.leave("a turned text aligned as general")
				}
				a.drop("horizontal")
			}
			r.rec(47, parent, uint16(n.whole("numFmtId", 0)), uint16(n.whole("fontId", 0)), uint16(n.whole("fillId", 0)), uint16(n.whole("borderId", 0)),
				byte(a.whole("textRotation", 0)), byte(a.whole("indent", 0)), flags)
		}
	}
	group("cellStyleXfs", "xf", 626, 627, xf(true))
	group("cellXfs", "xf", 617, 618, xf(false))
	group("cellStyles", "cellStyle", 619, 620, func(n *xmlNode) {
		id, builtin := n.get("builtinId")
		name, _ := n.get("name")
		number, _ := strconv.Atoi(id)
		r.rec(48, uint32(n.whole("xfId", 0)), uint16(bit(builtin, 0)), byte(number), byte(n.whole("iLevel", 0xFF)), units(name))
	})
	group("dxfs", "dxf", 505, 506, func(n *xmlNode) { r.rec(507, w.dxfFields(n)...) })
	if s := root.child("tableStyles"); s != nil {
		table, _ := s.get("defaultTableStyle")
		pivot, _ := s.get("defaultPivotStyle")
		styles := s.all("tableStyle")
		r.rec(508, uint32(len(styles)), table, pivot) //nolint:gosec // test data
		for _, n := range styles {
			name, _ := n.get("name")
			items := n.all("tableStyleElement")
			r.rec(510, uint16(bit(n.yes("pivot", true), 1)|bit(n.yes("table", true), 2)), uint32(len(items)), units(name)) //nolint:gosec // test data
			for _, e := range items {
				r.rec(512, uint32(w.index(e, "type", tableStyleParts)), uint32(e.whole("size", 1)), uint32(e.whole("dxfId", 0))) //nolint:gosec // test data
			}
			r.rec(511)
		}
		r.rec(509)
	}
	if s := root.child("colors").child("indexedColors"); s != nil {
		r.rec(473)
		r.rec(565)
		for _, n := range s.all("rgbColor") {
			c := w.colorBytes(n, [8]byte{})
			r.rec(475, c[4], c[5], c[6], byte(0))
			n.put("rgb", fmt.Sprintf("00%02X%02X%02X", c[4], c[5], c[6]))
		}
		r.rec(566)
		r.rec(474)
	}
	w.futureFormats(&r)
	r.rec(279)
	return r.Bytes()
}

var tableStyleParts = []string{
	"wholeTable", "headerRow", "totalRow", "firstColumn", "lastColumn", "firstRowStripe", "secondRowStripe", "firstColumnStripe",
	"secondColumnStripe", "firstHeaderCell", "lastHeaderCell", "firstTotalCell", "lastTotalCell", "firstSubtotalColumn", "secondSubtotalColumn",
	"thirdSubtotalColumn", "firstSubtotalRow", "secondSubtotalRow", "thirdSubtotalRow", "blankRow", "firstColumnSubheading",
	"secondColumnSubheading", "thirdColumnSubheading", "firstRowSubheading", "secondRowSubheading", "thirdRowSubheading", "pageFieldLabels",
	"pageFieldValues",
}

// dxfFields returns the fields of a differential format ([MS-XLSB] 2.4.359),
// a property for each its elements set.
func (w *binaryTwin) dxfFields(n *xmlNode) []any {
	var props bytes.Buffer
	count := uint16(0)
	prop := func(typ uint16, fields ...any) {
		var b bytes.Buffer
		for _, f := range fields {
			if err := binary.Write(&b, binary.LittleEndian, f); err != nil {
				panic(err)
			}
		}
		_ = binary.Write(&props, binary.LittleEndian, []uint16{typ, uint16(b.Len() + 4)}) //nolint:gosec // test data
		props.Write(b.Bytes())
		count++
	}
	short := func(s string) (uint16, []uint16) {
		u := units(s)
		return uint16(len(u)), u //nolint:gosec // test data
	}
	fill := n.child("fill")
	if p := fill.child("patternFill"); p != nil {
		if _, ok := p.get("patternType"); ok {
			prop(0, byte(w.index(p, "patternType", fillNames))) //nolint:gosec // test data
		}
		if c := p.child("fgColor"); c != nil {
			prop(1, w.colorBytes(c, [8]byte{}))
		}
		if c := p.child("bgColor"); c != nil {
			prop(2, w.colorBytes(c, [8]byte{}))
		}
	}
	if p := fill.child("gradientFill"); p != nil {
		prop(3, uint32(w.index(p, "type", []string{"linear", "path"})), p.float("degree", 0), p.float("left", 0), p.float("right", 0), p.float("top", 0), p.float("bottom", 0)) //nolint:gosec // test data
		for _, s := range p.all("stop") {
			prop(4, uint16(0), s.float("position", 0), w.colorBytes(s.child("color"), [8]byte{1, 64}))
		}
	}
	if b := n.child("border"); b != nil {
		for i, names := range [][]string{{"top"}, {"bottom"}, {"left", "start"}, {"right", "end"}, {"diagonal"}, {"vertical"}, {"horizontal"}} {
			for _, name := range names {
				if s := b.child(name); s != nil {
					prop(uint16(6+i), w.colorBytes(s.child("color"), [8]byte{1}), uint16(w.index(s, "style", lineNames))) //nolint:gosec // test data
				}
			}
		}
		if b.yes("diagonalUp", false) {
			prop(0x0D, byte(1))
		}
		if b.yes("diagonalDown", false) {
			prop(0x0E, byte(1))
		}
	}
	if f := n.child("font"); f != nil {
		if c := f.child("color"); c != nil {
			prop(5, w.colorBytes(c, [8]byte{}))
		}
		if k := f.child("name"); k != nil {
			v, _ := k.get("val")
			size, text := short(v)
			prop(0x18, size, text)
		}
		if k := f.child("b"); k != nil {
			weight := uint16(400)
			if k.yes("val", true) {
				weight = 700
			}
			prop(0x19, weight)
		}
		if k := f.child("u"); k != nil {
			v, ok := k.get("val")
			if !ok {
				v = "single"
			}
			prop(0x1A, map[string]uint16{"single": 1, "double": 2, "singleAccounting": 0x21, "doubleAccounting": 0x22}[v])
		}
		if k := f.child("vertAlign"); k != nil {
			v, _ := k.get("val")
			prop(0x1B, map[string]uint16{"superscript": 1, "subscript": 2}[v])
		}
		if k := f.child("i"); k != nil {
			prop(0x1C, byte(bit(k.yes("val", true), 0)))
		}
		if k := f.child("strike"); k != nil {
			prop(0x1D, byte(bit(k.yes("val", true), 0)))
		}
		if k := f.child("sz"); k != nil {
			prop(0x24, uint32(w.steps(k, "val", 11, 20))) //nolint:gosec // test data
		}
		if k := f.child("scheme"); k != nil {
			v, _ := k.get("val")
			prop(0x25, map[string]byte{"major": 1, "minor": 2}[v])
		}
	}
	if f := n.child("numFmt"); f != nil {
		code, _ := f.get("formatCode")
		size, text := short(code)
		prop(0x26, size, text)
		prop(0x29, uint16(f.whole("numFmtId", 0)))
	}
	return []any{uint16(0), uint16(0), count, props.Bytes()}
}

// richFields returns the fields of a string ([MS-XLSB] 2.5.122) from a
// CT_Rst, whose fonts it adds to those of the workbook.
func (w *binaryTwin) richFields(n *xmlNode) []any {
	runs := n.all("r")
	if len(runs) == 0 {
		return []any{byte(0), units(n.child("t").data())}
	}
	var at []uint16
	last := -1
	// The text beside runs comes before them, in the font of the cell.
	text := units(n.child("t").data())
	for i, r := range runs {
		font := -1
		if p := r.child("rPr"); p != nil {
			font = len(w.fonts)
			w.fonts = append(w.fonts, p)
		} else if i > 0 || len(text) > 0 {
			w.leave("a run without a font after one with one")
			p := &xmlNode{space: n.space, prefix: n.prefix, name: "rPr"}
			r.kids = append([]*xmlNode{p}, r.kids...)
			font = len(w.fonts)
			w.fonts = append(w.fonts, p)
		}
		run := units(r.child("t").data())
		if font != last && len(run) > 0 {
			at = append(at, uint16(len(text)), uint16(font)) //nolint:gosec // test data
			last = font
		}
		text = append(text, run...)
	}
	if len(at) == 0 {
		return []any{byte(0), text}
	}
	return []any{byte(1), text, uint32(len(at) / 2), at2(at)} //nolint:gosec // test data
}

// at2 is runs written without a count of their own.
func at2(v []uint16) []byte {
	b := make([]byte, 0, 2*len(v))
	for _, u := range v {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func (w *binaryTwin) sharedStrings(root *xmlNode) []byte {
	var r recordWriter
	items := root.all("si")
	r.rec(159, uint32(len(items)), uint32(len(items))) //nolint:gosec // test data
	for _, s := range items {
		r.rec(19, w.richFields(s)...)
	}
	r.rec(160)
	return r.Bytes()
}

var plainRef = regexp.MustCompile(`^\$?([A-Za-z]{1,3})\$?([0-9]+)$`)

func refOf(s string) (row, col uint32, ok bool) {
	m := plainRef.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, false
	}
	for _, c := range strings.ToUpper(m[1]) {
		col = col*26 + uint32(c-'A'+1) //nolint:gosec // test data
	}
	n, err := strconv.ParseUint(m[2], 10, 32)
	if err != nil || n == 0 {
		return 0, 0, false
	}
	return uint32(n - 1), col - 1, true
}

// areaOf returns the rows and the columns of a reference ([MS-XLSB] 2.5.154).
func areaOf(s string) ([4]uint32, bool) {
	from, to, two := strings.Cut(s, ":")
	if !two {
		to = from
	}
	r1, c1, ok1 := refOf(from)
	r2, c2, ok2 := refOf(to)
	return [4]uint32{r1, r2, c1, c2}, ok1 && ok2
}

// sheet writes a worksheet or a chart sheet ([MS-XLSB] 2.1.7.62 and 2.1.7.7).
func (w *binaryTwin) sheet(root *xmlNode) ([]byte, error) {
	var r recordWriter
	r.rec(129)
	chart := root.name == "chartsheet"
	pr := root.child("sheetPr")
	code, _ := pr.get("codeName")
	tab := w.colorBytes(pr.child("tabColor"), [8]byte{0, 64})
	if chart {
		r.rec(651, uint16(0), tab, code)
		r.rec(139)
		r.rec(141, uint16(0), uint32(100), uint32(0))
		r.rec(142)
		r.rec(140)
	} else {
		fit := pr.child("pageSetUpPr").yes("fitToPage", false)
		flags := 0x04C9 | bit(fit, 8) | 1<<17
		r.rec(147, [3]byte{byte(flags), byte(flags >> 8), byte(flags >> 16)}, tab, uint32(math.MaxUint32), uint32(math.MaxUint32), code)
		r.rec(148, [4]uint32{})
		r.rec(133)
		views := root.child("sheetViews").all("sheetView")
		if len(views) == 0 {
			views = []*xmlNode{nil}
		}
		for _, v := range views {
			flags := 0x038C | bit(v.yes("showFormulas", false), 1) | bit(v.yes("showZeros", true), 4) | bit(v.yes("rightToLeft", false), 5)
			r.rec(137, uint16(flags), uint32(0), uint32(0), uint32(0), byte(64), [3]byte{}, uint16(100), [3]uint16{}, uint32(0))
			r.rec(138)
		}
		r.rec(134)
		w.cells(&r, root)
	}
	if e := root.child("sheetProtection"); e != nil && !chart {
		on, rest := uint32(bit(e.yes("sheet", false), 0)), [15]uint32{} //nolint:gosec // test data
		if _, ok := e.get("algorithmName"); ok {
			r.rec(677, uint32(0), on, rest)
		}
		r.rec(535, uint16(0), on, rest)
	}
	w.autoFilter(&r, root)
	w.customViews(&r, root, chart)
	if m := root.child("mergeCells"); m != nil {
		r.rec(177, uint32(len(m.all("mergeCell")))) //nolint:gosec // test data
		for _, c := range m.all("mergeCell") {
			ref, _ := c.get("ref")
			area, ok := areaOf(ref)
			if !ok {
				return nil, fmt.Errorf("the merged cells %q", ref)
			}
			r.rec(176, area)
		}
		r.rec(178)
	}
	w.conditionalFormats(&r, root)
	for _, l := range root.child("hyperlinks").all("hyperlink") {
		ref, _ := l.get("ref")
		area, ok := areaOf(ref)
		if !ok {
			return nil, fmt.Errorf("the hyperlink of %q", ref)
		}
		id, _ := l.get("id")
		place, _ := l.get("location")
		tip, _ := l.get("tooltip")
		display, _ := l.get("display")
		r.rec(494, area, id, units(place), units(tip), units(display))
	}
	w.page(&r, root, chart)
	for _, d := range []struct {
		name string
		typ  int
	}{{"drawing", 550}, {"legacyDrawing", 551}, {"legacyDrawingHF", 552}, {"picture", 562}} {
		if k := root.child(d.name); k != nil {
			r.rec(d.typ, k.orNull("id"))
		}
	}
	if t := root.child("tableParts"); t != nil {
		r.rec(660, uint32(len(t.all("tablePart")))) //nolint:gosec // test data
		for _, k := range t.all("tablePart") {
			r.rec(661, k.orNull("id"))
		}
		r.rec(662)
	}
	w.extensions(&r, root)
	r.rec(130)
	return r.Bytes(), nil
}

// page writes what a sheet, or a custom view of it, says of its pages.
func (w *binaryTwin) page(r *recordWriter, root *xmlNode, chart bool) {
	if !chart {
		p := root.child("printOptions")
		r.rec(477, uint16(bit(p.yes("horizontalCentered", false), 0)|bit(p.yes("verticalCentered", false), 1)|bit(p.yes("headings", false), 2)|bit(p.yes("gridLines", false), 3)|1<<4))
	}
	if m := root.child("pageMargins"); m != nil {
		var v [6]float64
		for i, name := range []string{"left", "right", "top", "bottom", "header", "footer"} {
			if _, ok := m.get(name); !ok {
				w.leave("margins without " + name)
			}
			v[i] = m.float(name, []float64{0.7, 0.7, 0.75, 0.75, 0.3, 0.3}[i])
			m.put(name, strconv.FormatFloat(v[i], 'g', -1, 64))
		}
		r.rec(476, v)
	}
	if p := root.child("pageSetup"); p != nil {
		w.pageSetup(r, p, chart)
	}
	if h := root.child("headerFooter"); h != nil {
		flags := bit(h.yes("differentOddEven", false), 0) | bit(h.yes("differentFirst", false), 1) | bit(h.yes("scaleWithDoc", true), 2) | bit(h.yes("alignWithMargins", true), 3)
		fields := []any{uint16(flags)}
		for _, name := range []string{"oddHeader", "oddFooter", "evenHeader", "evenFooter", "firstHeader", "firstFooter"} {
			if k := h.child(name); k != nil {
				fields = append(fields, units(k.data()))
			} else {
				fields = append(fields, null{})
			}
		}
		r.rec(479, fields...)
		r.rec(480)
	}
	for _, b := range []struct {
		name       string
		begin, end int
	}{{"rowBreaks", 392, 393}, {"colBreaks", 394, 395}} {
		s := root.child(b.name)
		if s == nil {
			continue
		}
		r.rec(b.begin, uint32(len(s.all("brk"))), uint32(s.whole("manualBreakCount", 0))) //nolint:gosec // test data
		for _, k := range s.all("brk") {
			r.rec(396, uint32(k.whole("id", 0)), uint32(k.whole("min", 0)), uint32(k.whole("max", 0)), bit(k.yes("man", false), 0), uint32(0)) //nolint:gosec // test data
		}
		r.rec(b.end)
	}
}

// customViews writes the custom views of a sheet, each with a page, a filter
// and breaks of its own, which no page shows.
func (w *binaryTwin) customViews(r *recordWriter, root *xmlNode, chart bool) {
	views := root.child("customSheetViews").all("customSheetView")
	if len(views) == 0 {
		return
	}
	if chart {
		r.rec(653)
	} else {
		r.rec(422)
	}
	for _, v := range views {
		id, _ := v.get("guid")
		if chart {
			r.rec(655, guid(id), uint32(1), uint32(100), uint32(0))
			w.page(r, v, true)
			r.rec(656)
			continue
		}
		r.rec(423, guid(id), uint32(1), uint32(v.whole("scale", 100)), uint32(64), uint32(0b111100), [4]uint32{}) //nolint:gosec // test data
		w.page(r, v, false)
		r.rec(424)
	}
	if chart {
		r.rec(654)
	} else {
		r.rec(425)
	}
}

func (w *binaryTwin) pageSetup(r *recordWriter, p *xmlNode, chart bool) {
	for _, name := range []string{"usePrinterDefaults", "paperHeight", "paperWidth"} {
		if _, ok := p.get(name); ok {
			w.leave("attribute pageSetup@" + name)
			p.drop(name)
		}
	}
	paper := uint32(p.whole("paperSize", 1)) //nolint:gosec // test data
	orientation, _ := p.get("orientation")
	landscape := orientation == "landscape"
	none := orientation == "" || orientation == "default"
	first := int32(uint32(p.whole("firstPageNumber", 1))) //nolint:gosec // its two's complement
	use := p.yes("useFirstPageNumber", false)
	gray, draft := p.yes("blackAndWhite", false), p.yes("draft", false)
	if chart {
		flags := bit(landscape, 0) | bit(gray, 2) | bit(none, 3) | bit(use, 4) | bit(draft, 5)
		r.rec(652, paper, uint32(600), uint32(600), uint32(1), int16(first), uint16(flags), null{})
		return
	}
	comments, _ := p.get("cellComments")
	order, _ := p.get("pageOrder")
	flags := bit(order == "overThenDown", 0) | bit(landscape, 1) | bit(gray, 3) | bit(draft, 4) | bit(comments == "asDisplayed" || comments == "atEnd", 5) |
		bit(none, 6) | bit(use, 7) | bit(comments == "atEnd", 8) | uint32(w.index(p, "errors", []string{"displayed", "blank", "dash", "NA"}))<<9 //nolint:gosec // test data
	r.rec(478, paper, uint32(p.whole("scale", 100)), uint32(600), uint32(600), uint32(1), first, //nolint:gosec // test data
		uint32(p.whole("fitToWidth", 1)), uint32(p.whole("fitToHeight", 1)), uint16(flags), null{}) //nolint:gosec // test data
}

// cells writes the columns and the rows of a worksheet. A row states its
// height whether or not it is its own: a sheet or a row that does not is given
// the one Excel would.
func (w *binaryTwin) cells(r *recordWriter, root *xmlNode) {
	const twips = 20
	f := root.child("sheetFormatPr")
	if f == nil {
		w.leave("a sheet without sheetFormatPr")
		f = &xmlNode{space: root.space, prefix: root.prefix, name: "sheetFormatPr"}
		at := slices.IndexFunc(root.kids, func(k *xmlNode) bool { return k.name == "cols" || k.name == "sheetData" })
		root.kids = slices.Insert(root.kids, max(at, 0), f)
	}
	width := uint32(math.MaxUint32)
	if _, ok := f.get("defaultColWidth"); ok {
		width = uint32(w.steps(f, "defaultColWidth", 0, 256)) //nolint:gosec // test data
	}
	if _, ok := f.get("defaultRowHeight"); !ok {
		w.leave("a sheet without defaultRowHeight")
	}
	height := w.steps(f, "defaultRowHeight", 15, twips)
	r.rec(485, width, uint16(f.whole("baseColWidth", 8)), uint16(height), //nolint:gosec // test data
		uint16(bit(f.yes("customHeight", false), 0)|bit(f.yes("zeroHeight", false), 1)), byte(0), byte(0))
	for _, cols := range root.all("cols") {
		r.rec(390)
		for _, c := range cols.all("col") {
			if _, ok := c.get("width"); !ok {
				w.leave("a column without width")
			}
			r.rec(60, uint32(c.whole("min", 1)-1), uint32(c.whole("max", 1)-1), uint32(w.steps(c, "width", 9.140625, 256)), uint32(c.whole("style", 0)), //nolint:gosec // test data
				uint16(bit(c.yes("hidden", false), 0)|bit(c.yes("customWidth", true), 1)))
			if c.whole("style", 0) == 0 {
				c.drop("style")
			}
		}
		r.rec(391)
	}
	r.rec(145)
	next := uint32(0)
	for _, row := range root.child("sheetData").all("row") {
		at := uint32(row.whole("r", int64(next)+1) - 1) //nolint:gosec // test data
		next = at + 1
		custom, formatted := row.yes("customHeight", false), row.yes("customFormat", false)
		own := height
		if row.float("ht", 0) > maxRowHeight {
			w.leave("a row higher than one may be")
			row.put("ht", "409.5")
		}
		if _, ok := row.get("ht"); ok {
			if own = w.steps(row, "ht", 0, twips); own == height && !custom {
				w.leave("a row that names the default height")
				row.drop("ht")
			}
		} else if custom {
			w.leave("a custom height that is missing")
			row.drop("customHeight")
			custom = false
		}
		style := uint32(row.whole("s", 0)) //nolint:gosec // test data
		if !formatted {
			row.drop("s")
		}
		// The flags lie in the second and the third byte after the height.
		flags := bit(row.yes("thickTop", false), 0) | bit(row.yes("thickBot", false), 1) |
			uint32(row.whole("outlineLevel", 0))<<8 | bit(row.yes("collapsed", false), 11) | bit(row.yes("hidden", false), 12) | bit(custom, 13) | bit(formatted, 14) //nolint:gosec // test data
		r.rec(0, at, style, uint16(own), uint16(flags), byte(0), uint32(1), uint32(0), uint32(0)) //nolint:gosec // test data
		col := uint32(0)
		for _, c := range row.all("c") {
			if ref, ok := c.get("r"); ok {
				if _, cc, ok := refOf(ref); ok {
					col = cc
				} else {
					w.leave("a cell without a place")
				}
			}
			w.cell(r, c, at, col)
			col++
		}
	}
	r.rec(146)
}

// berr are the errors a cell may hold ([MS-XLSB] 2.5.98.2).
var berr = map[string]byte{"#NULL!": 0, "#DIV/0!": 7, "#VALUE!": 0x0F, "#REF!": 0x17, "#NAME?": 0x1D, "#NUM!": 0x24, "#N/A": 0x2A, "#GETTING_DATA": 0x2B}

func (w *binaryTwin) cell(r *recordWriter, c *xmlNode, row, col uint32) {
	style := uint32(c.whole("s", 0)) //nolint:gosec // test data
	if v, ok := c.get("s"); ok && style == 0 {
		_ = v
		c.drop("s")
		w.leave("a cell that names the style 0")
	}
	for _, m := range []struct {
		attr string
		typ  int
	}{{"cm", 49}, {"vm", 50}} {
		if v := c.whole(m.attr, 0); v != 0 {
			r.rec(m.typ, int32(v)) //nolint:gosec // test data
		} else {
			c.drop(m.attr)
		}
	}
	head := []any{col, style}
	formula, after := w.formulaOf(c, row, col)
	w.giveResult(c)
	defer func() { r.Write(after) }()
	// put writes the record of a constant, or that of a formula with its
	// result and its flags.
	put := func(constant, result int, v any) {
		if formula != nil && result != 0 {
			r.rec(result, append(head, v, uint16(0), formula)...)
			return
		}
		r.rec(constant, append(head, v)...)
	}
	kind, _ := c.get("t")
	text := c.child("v").data()
	blank := func(why string) {
		if why != "" {
			w.leave(why)
		}
		c.kids = nil
		c.drop("t")
		r.rec(1, head...)
	}
	switch kind {
	case "", "n":
		v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if c.child("v") == nil || strings.TrimSpace(text) == "" {
			blank("")
			return
		}
		if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
			blank("a number that is none")
			return
		}
		if rk, ok := rkOf(v); ok && formula == nil {
			r.rec(2, append(head, rk)...)
			return
		}
		put(5, 9, v)
	case "b":
		b := strings.TrimSpace(text)
		put(4, 10, byte(bit(b == "1" || b == "true", 0)))
	case "e":
		e, ok := berr[strings.TrimSpace(text)]
		if !ok {
			w.leave("an error of a newer Excel")
			c.child("v").kids = []*xmlNode{{text: "#VALUE!"}}
			e = 0x0F
		}
		put(3, 11, e)
	case "s":
		n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 32)
		if err != nil {
			blank("a shared string without a number")
			return
		}
		put(7, 0, uint32(n))
	case "str":
		put(6, 8, units(text))
	case "inlineStr":
		is := c.child("is")
		if is == nil {
			blank("an inline string that is missing")
			return
		}
		if len(is.all("r")) == 0 || c.child("f") != nil {
			put(6, 8, units(is.child("t").data()))
			return
		}
		r.rec(62, append(head, w.richFields(is)...)...)
	default:
		blank("a cell of type " + kind)
	}
}

// rkOf returns v as an RkNumber ([MS-XLSB] 2.5.123), if one is v.
func rkOf(v float64) (uint32, bool) {
	const limit = 1 << 29
	whole := func(f float64) (uint32, bool) {
		if f != math.Trunc(f) || math.Abs(f) >= limit || f == 0 && math.Signbit(f) {
			return 0, false
		}
		return uint32(int32(f)<<2 | 2), true //nolint:gosec // the bits of a signed field
	}
	if b := math.Float64bits(v); b&(1<<34-1) == 0 {
		return uint32(b >> 32), true
	}
	if rk, ok := whole(v); ok {
		return rk, true
	}
	if rk, ok := whole(math.Round(v * 100)); ok && math.Round(v*100)/100 == v {
		return rk | 1, true
	}
	return 0, false
}
