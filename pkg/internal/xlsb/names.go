package xlsb

import (
	"encoding/binary"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// sheetName is the name of a sheet as a formula writes it, its apostrophes
// doubled, and whether it stands without quotes.
type sheetName struct {
	text  string
	plain bool
}

// book is a workbook the formulas refer to: this one, or another by its link.
type book struct {
	kind bookKind
	// number is the place of a linked one among those, from 1, by which a
	// formula names it.
	number int
	// rel is the relationship of the link's part, whose sheets and names are
	// read when a formula first needs them.
	rel  string
	read bool
	linkNames
}

// linkNames are the sheets and the defined names of a linked workbook.
type linkNames struct {
	sheets []sheetName
	names  []string
}

// bookKind says what a [book] is.
type bookKind uint8

const (
	// unnamed is what no formula of an .xlsx is known to name: the functions
	// of an add-in.
	unnamed bookKind = iota
	// activeSheet is whichever sheet of this one is active.
	activeSheet
	thisBook
	linkedBook
)

// definedName is a name of the workbook, in the order the formulas count them.
type definedName struct {
	// text is the name, "" for one whose record is damaged.
	text string
	// id tells the names apart whatever their case.
	id int32
	// sheet is the sheet it is of, [wholeBook] for none.
	sheet int
	// el is its element, whose text its formula makes once every name is
	// read: tokens and what they keep apart, from split on.
	el      *ooxml.Element
	formula []byte
	split   int
}

// wholeBook is the sheet of what belongs to none.
const wholeBook = -1

// scoped names a defined name of a sheet.
type scoped struct {
	sheet int
	id    int32
}

// What the lists of a [Workbook] take in memory beside their strings, on a
// machine of 64 bits: an entry comes from a record of a few bytes.
const (
	bookBytes  = 96
	sheetBytes = 128
	nameBytes  = 160
)

// books are the workbooks the formulas refer to, with what those formulas
// name by its number.
type books struct {
	// main is the workbook part, and sheets and parts the names of its sheets
	// and their relationships.
	main   string
	sheets []sheetName
	rels   []string
	// sheetAt gives the sheet of a part.
	sheetAt map[string]int
	linked  []book
	// linkParts are what the parts of the links read hold, by their
	// [partKey]: several links may name one part.
	linkParts map[string]linkNames
	// ranges are the Xti structures of BrtExternSheet, which a formula names a
	// sheet by ([MS-XLSB] 2.5.173).
	ranges []byte
	links  int

	names []definedName
	ids   map[string]int32
	local map[scoped]bool

	tables map[uint32]table
}

// linkBook adds the workbook a supporting link refers to ([MS-XLSB] 2.2.7.3),
// a linked one by its relationship rel.
func (p *part) linkBook(kind bookKind, rel string) {
	b := book{kind: kind, rel: rel}
	if kind == linkedBook {
		p.w.links++
		b.number = p.w.links
	}
	p.fail(p.charge.Text(bookBytes))
	p.w.linked = append(p.w.linked, b)
}

// externalBook reads a link to another workbook ([MS-XLSB] 2.4.813
// BrtSupBookSrc).
func (p *part) externalBook(f *fields) {
	rel, ok := f.text()
	p.linkBook(linkedBook, rel)
	if !ok {
		return
	}
	if !p.in("externalReferences") {
		p.section("externalReferences", noEnd)
	}
	p.begin("externalReference", noEnd)
	p.relation(rel, true)
	p.end()
}

// xtiBytes is the size of an Xti.
const xtiBytes = 3 * 4

// externSheet keeps the ranges of sheets the formulas name ([MS-XLSB] 2.4.672
// BrtExternSheet).
func (p *part) externSheet(f *fields) {
	f.skip(4)
	p.fail(p.charge.Text(len(f.b)))
	p.w.ranges = slices.Clone(f.b)
}

// sheetRange is a sheet of a workbook, or several that follow one another.
type sheetRange struct {
	// book is the number of the workbook, 0 for this one.
	book        int
	first, last sheetName
	// several marks one of more than its first sheet, and deleted one whose
	// sheet is no more.
	several, deleted bool
}

// sheetsOf returns the sheets the Xti i names, false for one that names none.
func (p *part) sheetsOf(i uint16) (sheetRange, bool) {
	b, first, last, ok := p.linkOf(i)
	switch {
	case !ok || b.kind == unnamed:
		return sheetRange{}, false
	case b.kind == activeSheet:
		return sheetRange{first: sheetName{plain: true}, last: sheetName{plain: true}}, true
	case first == noSheet || last == noSheet:
		return sheetRange{deleted: true}, true
	}
	names := b.sheets
	if b.kind == thisBook {
		names = p.w.sheets
	}
	if first < 0 || last < first || int64(last) >= int64(len(names)) {
		return sheetRange{}, false
	}
	return sheetRange{book: b.number, first: names[first], last: names[last], several: first < last}, true
}

// The numbers of an Xti that are no sheet's ([MS-XLSB] 2.5.173).
const (
	noSheet  = -1
	anySheet = -2
)

// linkOf returns the workbook of the Xti i, read when it is another one, and
// its first and last sheets.
func (p *part) linkOf(i uint16) (b *book, first, last int32, ok bool) {
	at := int(i) * xtiBytes
	if at+xtiBytes > len(p.w.ranges) {
		return nil, 0, 0, false
	}
	xti := p.w.ranges[at:]
	n := binary.LittleEndian.Uint32(xti)
	if uint64(n) >= uint64(len(p.w.linked)) {
		return nil, 0, 0, false
	}
	b = &p.w.linked[n]
	if b.kind == linkedBook && !b.read {
		b.read = true
		p.readLink(b)
	}
	return b, int32(binary.LittleEndian.Uint32(xti[4:])), int32(binary.LittleEndian.Uint32(xti[8:])), true //nolint:gosec // signed fields
}

// partTree returns the root of the part the relationship r of another names,
// nil for one the package does not hold or that is damaged, whose names no
// formula then has. Another failure ends the reading of the part.
func (p *part) partTree(r ooxml.Relationship) *ooxml.Element {
	if r.External || !p.w.pkg.Has(r.Target) {
		return nil
	}
	p.w.inner = true
	root, err := p.w.pkg.ParseXML(p.ctx, r.Target, nil)
	p.w.inner = false
	if err != nil {
		if !errors.Is(err, office.ErrMalformed) {
			p.fail(err)
		}
		return nil
	}
	return root
}

// readLink reads the names of the sheets and of the defined names of b from
// the part of its link (ECMA-376 Part 1, 18.14). The budget holds the charge of
// the part's tree until the conversion ends ([ooxml.Package.ParseXML]), which
// is more than the names b keeps of it.
func (p *part) readLink(b *book) {
	rel, ok := p.w.pkg.RelationshipByID(p.ctx, p.w.main, b.rel)
	if !ok {
		return
	}
	key := partKey(rel.Target)
	if names, ok := p.w.linkParts[key]; ok {
		b.linkNames = names
		return
	}
	external := p.partTree(rel).Child(ooxml.NSSpreadsheet, "externalBook")
	for _, s := range external.Child(ooxml.NSSpreadsheet, "sheetNames").Kids() {
		name, _ := s.Attr("val")
		b.sheets = append(b.sheets, p.sheetName(name))
	}
	for _, d := range external.Child(ooxml.NSSpreadsheet, "definedNames").Kids() {
		name, _ := d.Attr("name")
		b.names = append(b.names, name)
	}
	if p.w.linkParts == nil {
		p.w.linkParts = map[string]linkNames{}
	}
	p.w.linkParts[key] = b.linkNames
}

// sheetName returns the name of a sheet as a formula writes it.
func (p *part) sheetName(name string) sheetName {
	s := sheetName{text: name, plain: plainSheet(name)}
	if !s.plain {
		s.text = strings.ReplaceAll(name, "'", "''")
		p.fail(p.charge.Text(len(s.text)))
	}
	p.fail(p.charge.Text(sheetBytes))
	return s
}

// plainSheet reports whether a formula names a sheet without quotes, as Excel
// writes it: a name of letters, digits, underscores and periods that does not
// begin with a digit or a period, and that is no cell, by either way of
// naming one, and no boolean (ECMA-376 Part 1, 18.17.2.3).
func plainSheet(name string) bool {
	for i, r := range name {
		if r != '_' && !unicode.IsLetter(r) && (i == 0 || r != '.' && !unicode.IsDigit(r)) {
			return false
		}
	}
	return name != "" && !cellName(name) && !strings.EqualFold(name, "TRUE") && !strings.EqualFold(name, "FALSE")
}

// cellName reports whether s reads as a cell, a row or a column of Excel:
// B7, R1C1, R or C.
func cellName(s string) bool {
	upper := strings.ToUpper(s)
	if rest, ok := strings.CutPrefix(upper, "R"); ok {
		if rest = strings.TrimLeft(rest, digits); rest == "" || rest[0] == 'C' && strings.Trim(rest[1:], digits) == "" {
			return true
		}
	}
	if rest, ok := strings.CutPrefix(upper, "C"); ok && strings.Trim(rest, digits) == "" {
		return true
	}
	number := strings.TrimLeftFunc(upper, func(r rune) bool { return r >= 'A' && r <= 'Z' })
	letters := upper[:len(upper)-len(number)]
	row, err := intconv.Atoi(number)
	last := sheet.ColumnName(sheetColumns - 1)
	return err == nil && row > 0 && row <= sheetRows && letters != "" && strings.Trim(number, digits) == "" &&
		(len(letters) < len(last) || len(letters) == len(last) && letters <= last)
}

const digits = "0123456789"

// saySheets writes the sheets of s, before a reference to them. The active one
// has no name.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: forum-mso-en4-145327.xlsx holds CELL("filename",!A1).
func (x *formula) saySheets(s sheetRange) {
	quoted := !s.first.plain || !s.last.plain
	if quoted {
		x.say("'")
	}
	if s.book > 0 {
		x.say("[" + strconv.Itoa(s.book) + "]")
	}
	x.say(s.first.text)
	if s.several {
		x.say(":")
		x.say(s.last.text)
	}
	if quoted {
		x.say("'")
	}
	x.say("!")
}

// namedSheet returns the sheet i of the workbook alone.
func (w *Workbook) namedSheet(i int) (sheetRange, bool) {
	if i < 0 || i >= len(w.sheets) {
		return sheetRange{}, false
	}
	return sheetRange{first: w.sheets[i], last: w.sheets[i]}, true
}

// sayName writes the defined name i, from 1 ([MS-XLSB] 2.5.98.60 PtgName). One
// of another sheet than the formula's is written with its sheet, and one of
// the workbook that a name of the formula's sheet hides with the workbook,
// whose number is 0.
//
// # Corpus evidence
//
//   - poi/xlsx: 56737.xlsx, saved by Excel, holds [0]!NR_Global_B2 for a name
//     of the workbook.
func (x *formula) sayName(i uint32) bool {
	w := x.p.w
	if i == 0 || uint64(i) > uint64(len(w.names)) || w.names[i-1].text == "" {
		return false
	}
	n := &w.names[i-1]
	if len(w.local) > 0 {
		at := x.at.scope
		if !x.at.name {
			at = x.p.sheetIndex()
		}
		switch {
		case n.sheet == wholeBook:
			if w.local[scoped{at, n.id}] {
				x.say("[0]!")
			}
		case n.sheet != at:
			s, ok := w.namedSheet(n.sheet)
			if !ok {
				return false
			}
			x.saySheets(s)
		}
	}
	x.say(n.text)
	return true
}

// sayExternalName writes the name i, from 1, of the workbook the Xti r is of
// ([MS-XLSB] 2.5.98.61 PtgNameX).
//
// # Corpus evidence
//
//   - poi/xlsx, litho/xlsx: 56502.xlsx, saved by Excel, holds
//     [1]!LUCANET("Ist"), and external_links.xlsx [1]!TaxRate.
func (x *formula) sayExternalName(r uint16, i uint32) bool {
	b, first, _, ok := x.p.linkOf(r)
	if !ok || b.kind != linkedBook || i == 0 || uint64(i) > uint64(len(b.names)) {
		return false
	}
	if first == anySheet {
		x.say("[" + strconv.Itoa(b.number) + "]!")
	} else {
		s, ok := x.p.sheetsOf(r)
		if !ok {
			return false
		}
		if s.deleted {
			x.say(deletedCells)
			return true
		}
		x.saySheets(s)
	}
	x.say(b.names[i-1])
	return true
}

// builtInPrefix begins the names of Excel's own in an .xlsx, which Excel writes
// there alone (ECMA-376 Part 1, 18.2.5).
const builtInPrefix = "_xlnm."

// partKey is the name of a part, for [books.sheetAt].
func partKey(name string) string { return strings.ToLower(strings.TrimPrefix(name, "/")) }

// sheetIndex returns the place in the workbook of the sheet p reads,
// [wholeBook] for a part that is none.
func (p *part) sheetIndex() int {
	if p.located {
		return p.index
	}
	p.located, p.index = true, wholeBook
	w := p.w
	if w.sheetAt == nil {
		w.sheetAt = make(map[string]int, len(w.rels))
		for i, id := range w.rels {
			if rel, ok := w.pkg.RelationshipByID(p.ctx, w.main, id); ok {
				w.sheetAt[partKey(rel.Target)] = i
			}
		}
	}
	if i, ok := w.sheetAt[p.key]; ok {
		p.index = i
	}
	return p.index
}

// definedName reads a defined name ([MS-XLSB] 2.4.718 BrtName). The formulas
// count every one, and an .xlsx lists those that say something: not the
// functions newer than the format, whose names Excel keeps for itself, nor
// those of an unknown function, which have no formula.
func (p *part) definedName(f *fields) {
	const (
		builtIn        = 1 << 5
		futureFunction = 1 << 17
		noScope        = 0xFFFFFFFF
	)
	flags := f.u32()
	f.skip(1)
	scope := f.u32()
	name, _ := f.text()
	tokens, extra := f.formula()
	if f.short {
		name, tokens = "", nil
	}
	if flags&builtIn != 0 && name != "" {
		name = builtInPrefix + name
	}
	n := definedName{text: name, sheet: wholeBook}
	if scope != noScope {
		n.sheet = int(min(scope, 1<<30)) // fits int: capped, past any sheet
	}
	p.keepName(&n)
	if name != "" && len(tokens) > 0 && flags&futureFunction == 0 {
		if !p.in("definedNames") {
			p.section("definedNames", noEnd)
		}
		p.begin("definedName", noEnd)
		n.el = p.open[len(p.open)-1].el
		p.set("name", name)
		if scope != noScope {
			p.num("localSheetId", scope)
		}
		p.end()
		n.split = len(tokens)
		p.fail(p.charge.Text(len(tokens) + len(extra)))
		n.formula = slices.Concat(tokens, extra)
	}
	p.w.names = append(p.w.names, n)
}

// keepName gives n its identifier, and keeps that its sheet has it.
func (p *part) keepName(n *definedName) {
	w := p.w
	if w.ids == nil {
		w.ids, w.local = map[string]int32{}, map[scoped]bool{}
	}
	key := strings.ToLower(n.text)
	id, ok := w.ids[key]
	if !ok {
		id = int32(len(w.ids)) //nolint:gosec // fits int: at most the names the budget holds
		w.ids[key] = id
	}
	n.id = id
	if n.sheet != wholeBook {
		w.local[scoped{n.sheet, id}] = true
	}
	p.fail(p.charge.Text(nameBytes + 2*len(n.text)))
}

// nameFormulas gives the defined names their formulas, once every name they
// may refer to is read. Their relative references are those of the first cell
// of a sheet (ECMA-376 Part 1, 18.2.5).
func (p *part) nameFormulas(*ooxml.Element) {
	for i := range p.w.names {
		// The bytes of the part are read, and the context with them.
		if p.fail(p.ctx.Err()); p.err != nil {
			return
		}
		n := &p.w.names[i]
		if n.el == nil {
			continue
		}
		n.el.Text, _ = p.formula(n.formula[:n.split], n.formula[n.split:], place{name: true, scope: n.sheet})
		p.fail(p.charge.Text(len(n.el.Text)))
		n.el, n.formula = nil, nil
	}
}

// sheetTables reads the tables of every sheet, for the formulas to name them.
func (p *part) sheetTables() map[uint32]table {
	if p.w.tables != nil {
		return p.w.tables
	}
	p.w.tables = map[uint32]table{}
	// Each part is read once, however many sheets name it.
	seen := map[string]bool{}
	first := func(part string) bool {
		key := partKey(part)
		again := seen[key]
		seen[key] = true
		return !again
	}
	for _, id := range p.w.rels {
		rel, ok := p.w.pkg.RelationshipByID(p.ctx, p.w.main, id)
		if !ok || rel.External || !first(rel.Target) {
			continue
		}
		rels, err := p.w.pkg.Relationships(p.ctx, rel.Target)
		if err != nil {
			if !errors.Is(err, office.ErrMalformed) {
				p.fail(err)
			}
			continue
		}
		for _, r := range rels {
			if r.Type == ooxml.RelTable && first(r.Target) {
				p.addTable(p.partTree(r))
			}
		}
	}
	return p.w.tables
}
