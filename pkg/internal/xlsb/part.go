package xlsb

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// Workbook is what the parts of one workbook share as they are read: a record
// of one names by its number what another holds. It is not safe for
// concurrent use, as the package whose parts it reads is not.
type Workbook struct {
	// runFonts are the properties a run of a string has in each font of the
	// styles part, which every run in that font shares.
	runFonts []*ooxml.Element
	// formats14 are the differential formats of the extension of the styles
	// part.
	formats14 []*ooxml.Element
	// cacheKinds are how the records of each pivot cache hold the values of its
	// fields, by the [partKey] of their part.
	cacheKinds map[string][]cacheKind
	books
	formula formula
	// pkg is the package of the parts, and inner says that a formula of one
	// has another read, which names what it refers to.
	pkg   *ooxml.Package
	inner bool
}

// NewWorkbook returns the Workbook of the package pkg, none of whose parts is
// read.
func NewWorkbook(pkg *ooxml.Package) *Workbook { return &Workbook{pkg: pkg} }

// Reader returns what reads the parts of w's package.
func (w *Workbook) Reader() ooxml.BinaryReader {
	return ooxml.BinaryReader{Begins: begins, Read: w.read}
}

// kind is a kind of part: the element of its root, the record that closes it
// and what each record between makes.
type kind struct {
	root   string
	end    recordType
	record func(p *part, typ recordType, f *fields)
	// extension, if any, is what each record of an extension makes.
	extension func(p *part, typ recordType, f *fields)
	// begin, if any, reads the fields of the record that begins the part.
	begin func(p *part, f *fields)
	// named marks a part a formula of another one names something of.
	named bool
	// done, if any, is called with the root once the part is read.
	done func(p *part, root *ooxml.Element)
}

// kindOf returns the kind of part the record typ begins, false for none
// ([MS-XLSB] 2.1.7).
func kindOf(typ recordType) (kind, bool) {
	switch typ {
	case brtBeginBook:
		return kind{root: "workbook", end: brtEndBook, record: (*part).workbook, done: (*part).nameFormulas}, true
	case brtBeginSst:
		return kind{root: "sst", end: brtEndSst, record: (*part).sharedString}, true
	case brtBeginStyleSheet:
		return kind{root: "styleSheet", end: brtEndStyleSheet, record: (*part).styles, extension: (*part).stylesExtension, done: (*part).shareFonts}, true
	case brtBeginSheet:
		return kind{root: "worksheet", end: brtEndSheet, record: (*part).sheet, extension: (*part).sheetExtension}, true
	case brtBeginComments:
		return kind{root: "comments", end: brtEndComments, record: (*part).comments}, true
	case brtBeginMetadata:
		return kind{root: "metadata", end: brtEndMetadata, record: (*part).metadata}, true
	case brtBeginSXView:
		return kind{root: "pivotTableDefinition", end: brtEndSXView, begin: (*part).pivotTable, record: (*part).pivotTableRecord}, true
	case brtBeginPivotCacheDef:
		return kind{root: "pivotCacheDefinition", end: brtEndPivotCacheDef, record: (*part).pivotCacheRecord, done: (*part).keepCacheKinds}, true
	case brtBeginPivotCacheRecords:
		return kind{root: "pivotCacheRecords", end: brtEndPivotCacheRecords, begin: (*part).pivotRecords, record: (*part).pivotRecordsRecord}, true
	case brtBeginList:
		return kind{root: "table", end: brtEndList, begin: (*part).table, record: (*part).tableRecord, named: true}, true
	case brtBeginSupBook:
		return kind{root: "externalLink", end: brtEndSupBook, begin: (*part).link, record: (*part).linkName, named: true}, true
	}
	return kind{}, false
}

// begins reports whether head begins a part this package reads. No XML does:
// the type of each record that begins a part takes two bytes, the first of
// them past ASCII and in no byte order mark, or is that of the group a later
// version of Excel writes before it, a percent sign.
func begins(head []byte) bool {
	if len(head) < ooxml.BinaryHead {
		return false
	}
	if head[0]&moreBytes == 0 {
		return recordType(head[0]) == brtACBegin
	}
	_, ok := kindOf(longType(head[0], head[1]))
	return ok
}

// part is a part being read into its tree.
type part struct {
	tree
	w   *Workbook
	ctx context.Context //nolint:containedctx // lives for one reading of the part
	// key is the name of the part ([partKey]).
	key string
	// index is what [part.sheetIndex] returns once located.
	index   int
	located bool
	sheetState
	pivotState
	metadataState
	// tableColumns is how many columns the range of the table has.
	tableColumns uint32
}

// read reads the part in into the tree of its XML form, as
// [ooxml.BinaryReader] says.
func (w *Workbook) read(ctx context.Context, name string, in *office.TokenReader, charge *ooxml.TreeCharge, first bool) (*ooxml.Element, error) {
	recs := &records{in: in}
	typ, head, err := recs.next()
	// The group before a pivot table, a pivot cache or a table identifies it to
	// those who edit it together ([MS-XLSB] 2.4.857 BrtUid).
	for before := typ == brtACBegin; before && err == nil; typ, head, err = recs.next() {
		before = typ != brtACEnd
	}
	if err != nil {
		return nil, unfinished(err)
	}
	k, ok := kindOf(typ)
	if !ok || w.inner && !k.named {
		return nil, fmt.Errorf("%w: record %d begins no part a workbook has there", office.ErrMalformed, typ)
	}
	if typ == brtBeginBook {
		w.main = name
	}
	p := &part{tree: tree{charge: charge}, w: w, ctx: ctx, key: partKey(name), sheetState: sheetState{defaultHeight: -1}}
	p.begin(k.root, k.end)
	root := p.open[0].el
	if k.begin != nil {
		k.begin(p, head)
	}
	// passed counts the groups open that are not for Excel as it is now, or
	// that this package does not know, each in the one before, and extending
	// says that one it may know is open around them.
	passed, extending := 0, false
	for len(p.open) > 0 && p.err == nil {
		if of := p.open[0].first; first && len(p.kids) > of {
			p.endTo(1)
			return p.kids[of], p.err
		}
		typ, f, err := recs.next()
		if err != nil {
			return nil, unfinished(err)
		}
		if typ == brtSheetProtection {
			p.protection(f) // wherever it stands
		}
		switch {
		case typ == brtFRTBegin && k.extension != nil && passed == 0 && !extending:
			extending = true
		case typ == brtFRTBegin, typ == brtACBegin && (passed > 0 || !current(f)):
			passed++
		case typ == brtFRTEnd && passed == 0:
			extending = false
		case typ == brtFRTEnd, typ == brtACEnd:
			passed = max(passed-1, 0)
		case passed > 0, typ == brtACBegin, p.endBy(typ):
		case extending:
			k.extension(p, typ, f)
		default:
			k.record(p, typ, f)
		}
	}
	if p.err == nil && k.done != nil {
		k.done(p, root)
	}
	if p.err != nil {
		return nil, p.err
	}
	return root, nil
}

// unfinished returns the error of a part that ends before its last record,
// err for another failure.
func unfinished(err error) error {
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: the part ends before its last record", office.ErrMalformed)
	}
	return err
}

// everLater is the bit of an ACProductVersion that gives the group to every
// version from the one it names on, in the field that holds the application,
// 0 for Excel ([MS-XLSB] 2.5.1).
const everLater = 0x8000

// current reports whether the group a BrtACBegin begins is for Excel as it is
// now ([MS-XLSB] 2.1.6.2, 2.4.2): one of the versions it lists is of Excel
// and stands for those after it. A version named alone is one of the past,
// whose group Excel writes beside another for the versions since.
func current(f *fields) bool {
	for range f.u16() {
		b := f.take(4)
		if b == nil {
			return false
		}
		if binary.LittleEndian.Uint16(b[2:]) == everLater {
			return true
		}
	}
	return false
}

// holds fails the part when the record of f is too short for its fields, and
// reports whether it is not.
func (p *part) holds(f *fields, what string) bool {
	if f.short {
		p.fail(fmt.Errorf("%w: the record of %s is too short for its fields", office.ErrMalformed, what))
	}
	return !f.short
}

// list opens the element name of the root, whose record f begins with how many
// children it has.
func (p *part) list(name string, end recordType, f *fields) {
	p.section(name, end)
	p.counted(f)
}

// counted reads how many children the last element open has ([tree.count]).
func (p *part) counted(f *fields) uint32 {
	n := f.u32()
	if p.holds(f, p.open[len(p.open)-1].el.Local) {
		p.count(n)
	}
	return n
}

// agrees fails the part when what its records say of one thing does not hold
// together, and reports whether it does: a value read amiss is not printed for
// the one the file holds.
func (p *part) agrees(ok bool, what string) bool {
	if !ok {
		p.fail(fmt.Errorf("%w: the records do not agree on %s", office.ErrMalformed, what))
	}
	return ok
}

// oneOf returns the name of v in names, and fails the part for a number past
// them.
func (p *part) oneOf(names []string, v uint32, what string) string {
	p.agrees(uint64(v) < uint64(len(names)), what)
	return named(names, v)
}
