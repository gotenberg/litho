package xlsx_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// This file parses the formulas of an .xlsx into the tokens Excel saves in an
// .xlsb ([MS-XLSB] 2.5.98.88), for the writer of binarywriter_test.go. The
// functions are those of the table of the specification, read from its text.

// binaryBook is what the formulas of a workbook name by a number.
type binaryBook struct {
	sheets []string
	links  []binaryLink
	xtis   [][3]int32
	names  []bookName
	tables []binaryTable
}

// binaryLink is another workbook.
type binaryLink struct {
	id            string
	sheets, names []string
	broken        string
}

// bookName is a name of the workbook, of the sheet scope or of none, -1. One
// without a node is what a formula calls and no list of names holds.
type bookName struct {
	name  string
	scope int
	node  *xmlNode
	recs  []byte
}

type binaryTable struct {
	id      uint32
	name    string
	columns []string
	sheet   int
	area    [4]uint32
}

// ftab are the functions of [MS-XLSB] 2.5.98.10: the number of each, and how
// many arguments it takes, -1 for no fixed number.
var ftab = func() map[string][2]int {
	data, err := os.ReadFile("../../xlsb/testdata/ftab.txt")
	if err != nil {
		panic(err)
	}
	table := map[string][2]int{}
	for line := range strings.Lines(string(data)) {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] == "#" {
			continue
		}
		n, err := strconv.ParseUint(f[0], 16, 16)
		if err != nil {
			panic(err)
		}
		grammar := strings.ReplaceAll(strings.Join(f[2:], " "), "(ref / val)", "any")
		arguments := len(strings.Fields(grammar))
		switch {
		case grammar == "none":
			arguments = 0
		case strings.ContainsAny(grammar, "[*"):
			arguments = -1
		}
		if _, ok := table[f[1]]; !ok {
			table[f[1]] = [2]int{int(n), arguments}
		}
	}
	return table
}()

// The classes of a token ([MS-XLSB] 2.5.98.36), as they add to its number.
const (
	byRef   = 0x00
	byValue = 0x20
	byArray = 0x40
)

// The white space before a call and before a parenthesis stands beside the
// token that ends it, as that before any other token does.

// notWritten is why a formula has no tokens here.
type notWritten string

// binaryFormula parses the formula of a cell or of a name.
type binaryFormula struct {
	book  *binaryBook
	text  string
	pos   int
	extra bytes.Buffer
	// blanks are the white space passed since the last token.
	blanks []byte
	// before are the tokens of the white space before the operand being read,
	// nil once a call has them.
	before []byte
	sheet  int
	// row and col are the cell the relative references are counted from when
	// they are written as offsets: in all of them with shared, and in those to
	// a sheet with name.
	row, col     uint32
	shared, name bool
	// at is the cell of the formula.
	atRow, atCol uint32
	volatile     bool
}

// tokens returns the tokens of f and what they keep apart, or why it has none.
func (f *binaryFormula) tokens(class byte) (rgce, rgcb []byte, why string) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case notWritten:
			why = string(r)
		default:
			panic(r)
		}
	}()
	f.skip()
	if f.pos == len(f.text) {
		panic(notWritten("no text"))
	}
	rgce = f.union(class, f.name)
	if f.pos < len(f.text) {
		panic(notWritten("a syntax of its own"))
	}
	if f.volatile {
		rgce = append([]byte{0x19, 0x01, 0, 0}, rgce...)
	}
	if len(rgce) > 16384 {
		panic(notWritten("more tokens than a formula takes"))
	}
	return rgce, f.extra.Bytes(), ""
}

func (f *binaryFormula) rest() string { return f.text[f.pos:] }

// next reports whether s comes next, and passes over it.
func (f *binaryFormula) next(s string) bool {
	if !strings.HasPrefix(f.rest(), s) {
		return false
	}
	f.pos += len(s)
	return true
}

// skip passes over white space, and keeps it: a kind, 1 for ends of line, and
// a count for each run.
func (f *binaryFormula) skip() {
	for f.pos < len(f.text) {
		kind := byte(0)
		switch f.text[f.pos] {
		case ' ':
		case '\n':
			kind = 1
		case '\r':
			f.pos++
			continue
		default:
			return
		}
		f.pos++
		if n := len(f.blanks); n > 0 && f.blanks[n-2] == kind && f.blanks[n-1] < 255 {
			f.blanks[n-1]++
		} else {
			f.blanks = append(f.blanks, kind, 1)
		}
	}
}

// space returns the tokens of the white space kept ([MS-XLSB] 2.5.98.30),
// where kind is added to its kind: 0 before a token, 2 before a parenthesis
// and 4 before the one that closes it.
func (f *binaryFormula) space(kind byte) []byte {
	var out []byte
	for i := 0; i < len(f.blanks); i += 2 {
		out = append(out, 0x19, 0x40, f.blanks[i]+kind, f.blanks[i+1])
	}
	f.blanks = nil
	return out
}

// levels are the operators between two values, from the weakest.
var levels = [][]struct {
	text  string
	token byte
}{
	{{"<=", 0x0A}, {">=", 0x0C}, {"<>", 0x0E}, {"<", 0x09}, {"=", 0x0B}, {">", 0x0D}},
	{{"&", 0x08}},
	{{"+", 0x03}, {"-", 0x04}},
	{{"*", 0x05}, {"/", 0x06}},
	{{"^", 0x07}},
}

// expression reads the operators of level and those that bind closer. The
// first operand keeps the class of the whole, where Excel gives it that of a
// value: no text tells them apart.
func (f *binaryFormula) expression(level int, class byte) []byte {
	if level == len(levels) {
		return f.unary(class)
	}
	out := f.expression(level+1, class)
	for {
		f.skip()
		op := byte(0)
		for _, o := range levels[level] {
			if f.next(o.text) {
				op = o.token
				break
			}
		}
		if op == 0 {
			return out
		}
		space := f.space(0)
		out = slices.Concat(out, f.expression(level+1, max(class, byValue)), space, []byte{op})
	}
}

func (f *binaryFormula) unary(class byte) []byte {
	f.skip()
	for text, token := range map[string]byte{"+": 0x12, "-": 0x13} {
		if f.next(text) {
			space := f.space(0)
			return slices.Concat(f.unary(max(class, byValue)), space, []byte{token})
		}
	}
	out := f.reference(class)
	for {
		f.skip()
		if !f.next("%") {
			return out
		}
		out = slices.Concat(out, f.space(0), []byte{0x14})
	}
}

// startsReference reports what may follow the space of an intersection.
var startsReference = regexp.MustCompile(`^[$\pL_\\('\[#]`)

// reference reads references joined by the space that intersects them.
func (f *binaryFormula) reference(class byte) []byte {
	out := f.area(class)
	ops := 0
	for {
		f.skip()
		if len(f.blanks) == 0 || !startsReference.MatchString(f.rest()) {
			break
		}
		// One space is the operator, and the others stand before it.
		if f.blanks[len(f.blanks)-1]--; f.blanks[len(f.blanks)-1] == 0 {
			f.blanks = f.blanks[:len(f.blanks)-2]
		}
		space := f.space(0)
		out = slices.Concat(out, f.area(byRef), space, []byte{0x0F})
		ops++
	}
	return memFunc(out, ops, class)
}

// memFunc returns the tokens of ops operators between references, after the
// one that says how many bytes they take ([MS-XLSB] 2.5.98.56).
func memFunc(tokens []byte, ops int, class byte) []byte {
	if ops == 0 {
		return tokens
	}
	return slices.Concat([]byte{0x29 + class}, le16(len(tokens)), tokens)
}

// area reads operands joined by colons.
func (f *binaryFormula) area(class byte) []byte {
	out := f.operand(class)
	ops := 0
	for f.next(":") {
		out = slices.Concat(out, f.operand(byRef), []byte{0x11})
		ops++
	}
	return memFunc(out, ops, class)
}

func le16(v int) []byte {
	return binary.LittleEndian.AppendUint16(nil, uint16(v)) //nolint:gosec // test data
}

func le32(v int64) []byte {
	return binary.LittleEndian.AppendUint32(nil, uint32(v)) //nolint:gosec // test data
}

var (
	aNumber = regexp.MustCompile(`^(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?`)
	anError = regexp.MustCompile(`^(#NULL!|#DIV/0!|#VALUE!|#REF!|#NAME\?|#NUM!|#N/A|#GETTING_DATA)`)
	aWord   = regexp.MustCompile(`^[\pL_\\][\pL\pN_.\\?]*`)
	aSheet  = regexp.MustCompile(`^(?:'((?:[^']|'')+)'|((?:\[[^\]]+\])?[\pL\pN_.]*(?::[\pL\pN_.]+)?))!`)
	aCell   = regexp.MustCompile(`^(\$?)([A-Za-z]{1,3})(\$?)([1-9]\d{0,6})`)
	columns = regexp.MustCompile(`^(\$?)([A-Za-z]{1,3}):(\$?)([A-Za-z]{1,3})`)
	rows    = regexp.MustCompile(`^(\$?)([1-9]\d{0,6}):(\$?)([1-9]\d{0,6})`)
	goesOn  = regexp.MustCompile(`^[\pL\pN_.(\[!]`)
)

// operand reads a value, a reference or a call, after the white space kept.
func (f *binaryFormula) operand(class byte) []byte {
	if strings.HasPrefix(f.rest(), "(") {
		return f.parentheses(class)
	}
	before := f.space(0)
	f.before = before
	out := f.value(class)
	if f.before == nil {
		return out // a call, which took it
	}
	f.before = nil
	return slices.Concat(before, out)
}

func (f *binaryFormula) value(class byte) []byte {
	rest := f.rest()
	if m := aSheet.FindStringSubmatch(rest); m != nil {
		f.pos += len(m[0])
		return f.inSheet(strings.ReplaceAll(m[1], "''", "'")+m[2], class)
	}
	if out := f.cells(nil, class); out != nil {
		return out
	}
	switch {
	case rest == "":
		panic(notWritten("a syntax of its own"))
	case rest[0] == '"':
		return f.stringToken()
	case rest[0] == '{':
		return f.array(class)
	case rest[0] == '[':
		return f.table("", class)
	}
	if m := aNumber.FindString(rest); m != "" {
		f.pos += len(m)
		v, err := strconv.ParseFloat(m, 64)
		if err != nil {
			panic(notWritten("a number no cell holds"))
		}
		if v == math.Trunc(v) && v <= math.MaxUint16 {
			return append([]byte{0x1E}, le16(int(v))...)
		}
		return binary.LittleEndian.AppendUint64([]byte{0x1F}, math.Float64bits(v))
	}
	if m := anError.FindString(rest); m != "" {
		f.pos += len(m)
		if m == "#REF!" && class == byRef {
			return append([]byte{0x2A + class}, make([]byte, 6)...)
		}
		return []byte{0x1C, berr[m]}
	}
	word := aWord.FindString(rest)
	if word == "" {
		panic(notWritten("a syntax of its own"))
	}
	f.pos += len(word)
	switch {
	case strings.HasPrefix(f.rest(), "("):
		return f.call(word, class)
	case strings.HasPrefix(f.rest(), "["):
		return f.table(word, class)
	case strings.EqualFold(word, "TRUE"):
		return []byte{0x1D, 1}
	case strings.EqualFold(word, "FALSE"):
		return []byte{0x1D, 0}
	}
	return f.named(word, f.sheet, class)
}

// column returns the number of the column s, from 0, and whether a sheet has
// it.
func column(s string) (int, bool) {
	n := 0
	for _, c := range strings.ToUpper(s) {
		n = n*26 + int(c-'A') + 1
	}
	return n - 1, n <= 16384
}

// cells reads a cell or an area, after the fields sheet of the sheet it is of,
// nil when none comes.
func (f *binaryFormula) cells(sheet []byte, class byte) []byte {
	type place struct {
		row, col       int
		rowRel, colRel bool
	}
	// One to a sheet holds offsets in a name alone ([MS-XLSB] 2.5.98.69).
	offsets := f.shared && sheet == nil || f.name
	fields := func(p place) (row, col []byte) {
		if offsets && p.rowRel {
			p.row = (p.row - int(f.row) + 1<<20) % (1 << 20)
		}
		if offsets && p.colRel {
			p.col = (p.col - int(f.col) + 1<<14) % (1 << 14)
		}
		if p.colRel {
			p.col |= 1 << 14
		}
		if p.rowRel {
			p.col |= 1 << 15
		}
		return le32(int64(p.row)), le16(p.col)
	}
	token := func(t byte, places ...place) []byte {
		switch {
		case sheet != nil:
			t += 0x3A - 0x24
		case offsets:
			t += 0x2C - 0x24
		}
		out := append([]byte{t + class}, sheet...)
		row, col := fields(places[0])
		if len(places) == 1 {
			return slices.Concat(out, row, col)
		}
		row2, col2 := fields(places[1])
		return slices.Concat(out, row, row2, col, col2)
	}
	rest := f.rest()
	if m := columns.FindStringSubmatch(rest); m != nil && !goesOn.MatchString(rest[len(m[0]):]) {
		first, ok1 := column(m[2])
		last, ok2 := column(m[4])
		if ok1 && ok2 {
			f.pos += len(m[0])
			return token(0x25, place{0, first, false, m[1] == ""}, place{1<<20 - 1, last, false, m[3] == ""})
		}
	}
	if m := rows.FindStringSubmatch(rest); m != nil && !goesOn.MatchString(rest[len(m[0]):]) {
		first, _ := strconv.Atoi(m[2])
		last, _ := strconv.Atoi(m[4])
		if first <= 1<<20 && last <= 1<<20 {
			f.pos += len(m[0])
			return token(0x25, place{first - 1, 0, m[1] == "", false}, place{last - 1, 1<<14 - 1, m[3] == "", false})
		}
	}
	cell := func(s string) (place, int, bool) {
		m := aCell.FindStringSubmatch(s)
		if m == nil || goesOn.MatchString(s[len(m[0]):]) {
			return place{}, 0, false
		}
		col, ok := column(m[2])
		row, _ := strconv.Atoi(m[4])
		return place{row - 1, col, m[3] == "", m[1] == ""}, len(m[0]), ok && row <= 1<<20
	}
	first, n, ok := cell(rest)
	if !ok {
		return nil
	}
	f.pos += n
	if strings.HasPrefix(f.rest(), ":") {
		if last, n, ok := cell(f.rest()[1:]); ok {
			f.pos += 1 + n
			return token(0x25, first, last)
		}
	}
	return token(0x24, first)
}

// xti returns the number of the range of sheets, added when it is new.
func (b *binaryBook) xti(link, first, last int) []byte {
	x := [3]int32{int32(link), int32(first), int32(last)} //nolint:gosec // test data
	i := slices.Index(b.xtis, x)
	if i < 0 {
		i = len(b.xtis)
		b.xtis = append(b.xtis, x)
	}
	return le16(i)
}

func indexFold(names []string, name string) int {
	return slices.IndexFunc(names, func(s string) bool { return strings.EqualFold(s, name) })
}

// inSheet reads what comes after the name of a sheet, or of two that bound a
// range of them, and of the workbook that holds them.
func (f *binaryFormula) inSheet(name string, class byte) []byte {
	link, sheets, linked := 0, f.book.sheets, strings.HasPrefix(name, "[")
	if number, sheet, ok := strings.Cut(strings.TrimPrefix(name, "["), "]"); ok && linked {
		n, err := strconv.Atoi(number)
		if err != nil || n > len(f.book.links) {
			panic(notWritten("a workbook by its file"))
		}
		if name = sheet; n > 0 {
			l := f.book.links[n-1]
			if l.broken != "" {
				panic(notWritten(l.broken))
			}
			link, sheets = n, l.sheets
		}
	}
	first, last := -2, -2
	if !linked && name == "" {
		link = len(f.book.links) + 1
	}
	if name != "" {
		from, to, two := strings.Cut(name, ":")
		if !two {
			to = from
		}
		if first, last = indexFold(sheets, from), indexFold(sheets, to); first < 0 || last < 0 {
			panic(notWritten("a sheet the workbook lacks"))
		}
		first, last = min(first, last), max(first, last)
	}
	if name != "" || !linked {
		if f.next("#REF!") {
			return slices.Concat([]byte{0x3C + class}, f.book.xti(link, first, last), make([]byte, 6))
		}
		xtis := len(f.book.xtis)
		if out := f.cells(f.book.xti(link, first, last), class); out != nil {
			return out
		}
		f.book.xtis = f.book.xtis[:xtis]
	}
	word := aWord.FindString(f.rest())
	if word == "" {
		panic(notWritten("a syntax of its own"))
	}
	f.pos += len(word)
	if link > len(f.book.links) {
		panic(notWritten("a name of the active sheet"))
	}
	if link == 0 {
		return f.named(word, max(first, -1), class)
	}
	i := indexFold(f.book.links[link-1].names, word)
	if i < 0 {
		panic(notWritten("a name another workbook lacks"))
	}
	name2 := slices.Concat([]byte{0x39 + class}, f.book.xti(link, first, last), le32(int64(i+1)))
	if strings.HasPrefix(f.rest(), "(") {
		return f.calls(name2, class)
	}
	return name2
}

// nameAt returns the number of a name of the sheet scope, or of the workbook,
// from 1: one that is not there is added.
func (b *binaryBook) nameAt(name string, scope int) int {
	global := -1
	for i, n := range b.names {
		if strings.EqualFold(n.name, name) {
			if n.scope == scope {
				return i + 1
			}
			if n.scope == -1 && global < 0 {
				global = i
			}
		}
	}
	if global < 0 {
		global = len(b.names)
		b.names = append(b.names, bookName{name: name, scope: -1})
	}
	return global + 1
}

func (f *binaryFormula) named(name string, scope int, class byte) []byte {
	return append([]byte{0x23 + class}, le32(int64(f.book.nameAt(name, scope)))...)
}

func (f *binaryFormula) stringToken() []byte {
	var s strings.Builder
	for f.pos++; ; f.pos++ {
		if f.pos >= len(f.text) {
			panic(notWritten("a string without an end"))
		}
		if f.text[f.pos] == '"' {
			if f.pos++; f.pos >= len(f.text) || f.text[f.pos] != '"' {
				break
			}
		}
		s.WriteByte(f.text[f.pos])
	}
	u := utf16.Encode([]rune(s.String()))
	if len(u) > 255 {
		panic(notWritten("a string longer than Excel takes"))
	}
	return append([]byte{0x17}, append(le16(len(u)), at2(u)...)...)
}

// array reads an array of constants, whose values lie apart ([MS-XLSB]
// 2.5.98.41).
func (f *binaryFormula) array(class byte) []byte {
	f.pos++
	var values bytes.Buffer
	rows, columns, column := 1, 0, 0
	space := func() { f.pos += len(f.rest()) - len(strings.TrimLeft(f.rest(), " \n")) }
	for {
		space()
		column++
		sign := 1.0
		if f.next("-") {
			sign = -1
		} else {
			f.next("+")
		}
		rest := f.rest()
		number, bad := aNumber.FindString(rest), anError.FindString(rest)
		switch {
		case number != "":
			f.pos += len(number)
			v, _ := strconv.ParseFloat(number, 64)
			values.WriteByte(0)
			_ = binary.Write(&values, binary.LittleEndian, v*sign)
		case strings.HasPrefix(rest, `"`):
			values.WriteByte(1)
			values.Write(f.stringToken()[1:])
		case bad != "":
			f.pos += len(bad)
			values.Write([]byte{4, berr[bad], 0, 0, 0})
		case len(rest) >= 4 && strings.EqualFold(rest[:4], "TRUE"):
			f.pos += 4
			values.Write([]byte{2, 1})
		case len(rest) >= 5 && strings.EqualFold(rest[:5], "FALSE"):
			f.pos += 5
			values.Write([]byte{2, 0})
		default:
			panic(notWritten("an array of its own"))
		}
		space()
		if f.next(",") {
			continue
		}
		if columns != 0 && column != columns {
			panic(notWritten("an array of its own"))
		}
		columns, column = column, 0
		if f.next("}") {
			break
		}
		if !f.next(";") {
			panic(notWritten("an array of its own"))
		}
		rows++
	}
	f.extra.Write(slices.Concat(le32(int64(rows)), le32(int64(columns)), values.Bytes()))
	return append([]byte{0x20 + max(class, byValue)}, make([]byte, 14)...)
}

func (f *binaryFormula) parentheses(class byte) []byte {
	f.pos++
	before := f.space(2)
	out := f.union(class, true)
	if !f.next(")") {
		panic(notWritten("a syntax of its own"))
	}
	return slices.Concat(out, before, f.space(4), []byte{0x15})
}

// union reads operands joined by commas, where may allows them, and the white
// space after the last.
func (f *binaryFormula) union(class byte, may bool) []byte {
	out := f.expression(0, class)
	ops := 0
	for f.skip(); may && f.next(","); f.skip() {
		space := f.space(0)
		out = slices.Concat(out, f.expression(0, byRef), space, []byte{0x10})
		ops++
	}
	return memFunc(out, ops, class)
}

// arguments reads those of a call, each as the tokens of its own.
func (f *binaryFormula) arguments() [][]byte {
	f.pos++
	var out [][]byte
	for {
		f.skip()
		if len(out) == 0 && f.next(")") {
			return nil
		}
		if rest := f.rest(); strings.HasPrefix(rest, ",") || strings.HasPrefix(rest, ")") {
			out = append(out, append(f.space(0), 0x16))
		} else {
			out = append(out, f.expression(0, byRef))
			f.skip()
		}
		if f.next(")") {
			return out
		}
		if !f.next(",") {
			panic(notWritten("a syntax of its own"))
		}
		f.blanks = nil
	}
}

// goTo returns a token that passes over size bytes ([MS-XLSB] 2.5.98.26).
func goTo(kind byte, size int) []byte { return append([]byte{0x19, kind}, le16(size)...) }

// volatile are the functions whose formula is computed at each change.
var volatile = []string{"NOW", "TODAY", "RAND", "RANDBETWEEN", "OFFSET", "INDIRECT", "CELL", "INFO"}

func (f *binaryFormula) call(name string, class byte) []byte {
	name = strings.ToUpper(name)
	fn, ok := ftab[name]
	if !ok {
		if strings.HasPrefix(name, "_XLL.") {
			panic(notWritten("a function of an add-in"))
		}
		at := f.pos
		return f.calls(f.named(f.text[at-len(name):at], f.sheet, byRef), class)
	}
	f.volatile = f.volatile || slices.Contains(volatile, name)
	before := f.before
	args := f.arguments()
	closing := slices.Concat(before, f.space(4))
	f.before = nil
	all := slices.Concat(args...)
	many := append([]byte{0x22 + max(class, byValue), byte(len(args))}, le16(fn[0])...)
	fixed := append([]byte{0x21 + max(class, byValue)}, le16(fn[0])...)
	const jump = 4
	switch {
	case fn[1] >= 0 && fn[1] != len(args) || len(args) > 255:
		panic(notWritten("a call of a wrong number of arguments"))
	case name == "SUM" && len(args) == 1:
		return slices.Concat(all, closing, goTo(0x10, 0))
	case name == "IF" && len(args) == 2:
		return slices.Concat(args[0], goTo(0x02, len(args[1])+jump), args[1], goTo(0x08, len(closing)+len(many)-1), closing, many)
	case name == "IF" && len(args) == 3:
		end := len(closing) + len(many) - 1
		return slices.Concat(args[0], goTo(0x02, len(args[1])+jump), args[1], goTo(0x08, len(args[2])+jump+end), args[2], goTo(0x08, end), closing, many)
	case name == "IFERROR":
		return slices.Concat(args[0], goTo(0x80, len(args[1])+jump), args[1], goTo(0x08, len(closing)+len(fixed)-1), closing, fixed)
	case name == "CHOOSE" && len(args) > 1:
		head := append([]byte{0x19, 0x04}, le16(len(args)-1)...)
		at := 2 * len(args)
		left := len(closing) + len(many)
		for _, a := range args[1:] {
			left += len(a) + jump
		}
		var choices []byte
		for _, a := range args[1:] {
			head = append(head, le16(at)...)
			at += len(a) + jump
			left -= len(a) + jump
			choices = slices.Concat(choices, a, goTo(0x08, left-1))
		}
		return slices.Concat(args[0], head, le16(at), choices, closing, many)
	case fn[1] >= 0:
		return slices.Concat(all, closing, fixed)
	}
	return slices.Concat(all, closing, many)
}

// calls reads the arguments of a function the first operand names.
func (f *binaryFormula) calls(name []byte, class byte) []byte {
	before := f.before
	args := f.arguments()
	closing := slices.Concat(before, f.space(4))
	f.before = nil
	return slices.Concat(name, slices.Concat(args...), closing, []byte{0x22 + max(class, byValue), byte(len(args) + 1)}, le16(0xFF))
}

// table reads the brackets after the name of a table, those of the table the
// cell lies in without one ([MS-XLSB] 2.5.98.52).
func (f *binaryFormula) table(name string, class byte) []byte {
	i := slices.IndexFunc(f.book.tables, func(t binaryTable) bool {
		if name == "" {
			return t.sheet == f.sheet && f.atRow >= t.area[0] && f.atRow <= t.area[1] && f.atCol >= t.area[2] && f.atCol <= t.area[3]
		}
		return strings.EqualFold(t.name, name)
	})
	if i < 0 {
		panic(notWritten("a table the workbook lacks"))
	}
	t := f.book.tables[i]
	content := f.brackets()
	kinds := map[string]int{"#ALL": 0x01, "#HEADERS": 0x02, "#DATA": 0x04, "#TOTALS": 0x08, "#THIS ROW": 0x10}
	flags, columns := 0, []string(nil)
	part := func(s string) {
		if kind, ok := kinds[strings.ToUpper(s)]; ok {
			flags |= kind << 2
			return
		}
		columns = append(columns, unquoteColumn(s))
	}
	if trimmed := strings.TrimSpace(content); strings.HasPrefix(trimmed, "[") {
		if trimmed != content {
			flags |= 1 << 7
		}
		in := binaryFormula{text: trimmed}
		for {
			part(in.brackets())
			gap := strings.TrimLeft(in.rest(), " ")
			in.pos = len(in.text) - len(gap)
			if in.pos == len(in.text) {
				break
			}
			if !in.next(",") && !in.next(":") {
				panic(notWritten("a syntax of its own"))
			}
			if in.next(" ") {
				flags |= 1 << 8
			}
		}
	} else if content != "" {
		part(content)
	}
	var at [2]int
	for i, c := range columns {
		n := indexFold(t.columns, c)
		if n < 0 || i > 1 {
			panic(notWritten("a column the table lacks"))
		}
		at[i] = n
	}
	if len(columns) == 2 && at[0] > at[1] {
		at[0], at[1] = at[1], at[0]
	}
	flags |= len(columns) | int(max(class, byValue)>>5)<<10
	return slices.Concat([]byte{0x18, 0x19}, f.book.xti(0, -2, -2), le16(flags), le32(int64(t.id)), le16(at[0]), le16(at[1]))
}

// brackets reads a pair of brackets, and returns what is between them.
func (f *binaryFormula) brackets() string {
	if !f.next("[") {
		panic(notWritten("a syntax of its own"))
	}
	start := f.pos
	for depth := 1; f.pos < len(f.text); f.pos++ {
		switch f.text[f.pos] {
		case '\'':
			f.pos++
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				f.pos++
				return f.text[start : f.pos-1]
			}
		}
	}
	panic(notWritten("a syntax of its own"))
}

// unquoteColumn returns the name of a column without the apostrophes that
// stand before some characters.
func unquoteColumn(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' && i+1 < len(s) {
			i++
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

// parsed returns the fields of a formula ([MS-XLSB] 2.5.98.4).
func parsed(rgce, rgcb []byte) []byte {
	return slices.Concat(le32(int64(len(rgce))), rgce, le32(int64(len(rgcb))), rgcb)
}

// writeNames writes the defined names, those the formulas call without one
// after the others, and takes out of the .xlsx those that are not written.
func (w *binaryTwin) writeNames(list *xmlNode) {
	flag := func(n *xmlNode, name string, at int) uint32 { return bit(n.yes(name, false), at) }
	for i := 0; i < len(w.book.names); i++ {
		n := w.book.names[i]
		var r recordWriter
		if n.node == nil {
			if strings.HasPrefix(strings.ToLower(n.name), "_xlfn.") {
				r.rec(39, uint32(1|1<<1|1<<3|1<<17), byte(0), uint32(math.MaxUint32), n.name, parsed([]byte{0x1C, 0x1D}, nil), null{}, null{}, null{}, null{}, null{})
			} else {
				r.rec(39, uint32(0), byte(0), uint32(math.MaxUint32), n.name, parsed(nil, nil), null{})
			}
			w.book.names[i].recs = r.Bytes()
			continue
		}
		scope := max(n.scope, 0)
		f := binaryFormula{book: &w.book, text: n.node.data(), sheet: scope, name: true}
		rgce, rgcb, why := f.tokens(byRef)
		if why != "" {
			w.leave("a name of " + why)
			rgce, rgcb = nil, nil
			list.kids = slices.DeleteFunc(list.kids, func(k *xmlNode) bool { return k == n.node })
		}
		name, builtin := strings.CutPrefix(n.name, "_xlnm.")
		flags := flag(n.node, "hidden", 0) | flag(n.node, "function", 1) | flag(n.node, "vbProcedure", 2) | flag(n.node, "xlm", 3) | bit(builtin, 5)
		if flags&(1<<1|1<<2) != 0 {
			flags |= 1 << 3
		}
		fields := []any{flags, byte(0), uint32(n.node.whole("localSheetId", math.MaxUint32)), units(name), parsed(rgce, rgcb), n.node.orNull("comment")} //nolint:gosec // test data
		if flags&(1<<3) != 0 {
			fields = append(fields, null{}, null{}, null{}, null{})
		}
		r.rec(39, fields...)
		w.book.names[i].recs = r.Bytes()
	}
}

// formulaCell is what the cells of a sheet share of its formulas.
type formulaCell struct {
	row, col uint32
	area     [4]uint32
}

// binaryFormulas are those of the sheet being written.
type binaryFormulas struct {
	sheet  int
	shared map[string]*formulaCell
	arrays []formulaCell
}

// formulaOf returns the fields of the formula of the cell c at row and col,
// after its flags, and the record that follows it, nil for a cell without a
// formula. One that is not written is taken out of both forms.
func (w *binaryTwin) formulaOf(c *xmlNode, row, col uint32) (fields, after []byte) {
	n := c.child("f")
	in := func(a [4]uint32) bool { return row >= a[0] && row <= a[1] && col >= a[2] && col <= a[3] }
	held := func(row, col uint32) []byte {
		return parsed(append([]byte{0x01}, le32(int64(row))...), le32(int64(col)))
	}
	if n == nil {
		for _, a := range w.formulas.arrays {
			if in(a.area) {
				return held(a.row, a.col), nil
			}
		}
		return nil, nil
	}
	drop := func(why string) ([]byte, []byte) {
		w.leave("a formula of " + why)
		c.kids = slices.DeleteFunc(c.kids, func(k *xmlNode) bool { return k == n })
		return nil, nil
	}
	f := binaryFormula{book: &w.book, text: n.data(), sheet: w.formulas.sheet, row: row, col: col, atRow: row, atCol: col}
	kind, _ := n.get("t")
	ref, _ := n.get("ref")
	area, ok := areaOf(ref)
	if !ok {
		area = [4]uint32{row, row, col, col}
	}
	var r recordWriter
	switch kind {
	case "shared":
		id, _ := n.get("si")
		if strings.TrimSpace(f.text) == "" {
			first := w.formulas.shared[id]
			if first == nil {
				return drop("a cell that shares one that is not written")
			}
			return held(first.row, first.col), nil
		}
		f.shared = true
		rgce, rgcb, why := f.tokens(byValue)
		if why != "" {
			delete(w.formulas.shared, id)
			return drop(why)
		}
		w.formulas.shared[id] = &formulaCell{row: row, col: col}
		r.rec(427, area, parsed(rgce, rgcb))
		return held(row, col), r.Bytes()
	case "array":
		rgce, rgcb, why := f.tokens(byArray)
		if why != "" {
			return drop(why)
		}
		w.formulas.arrays = append(w.formulas.arrays, formulaCell{row, col, area})
		r.rec(426, area, byte(0), parsed(rgce, rgcb))
		return held(row, col), r.Bytes()
	case "dataTable":
		input := func(name string) []uint32 {
			s, _ := n.get(name)
			row, col, _ := refOf(s)
			return []uint32{row, col}
		}
		w.formulas.arrays = append(w.formulas.arrays, formulaCell{row, col, area})
		first, second := input("r1"), input("r2")
		r.rec(428, area, first[0], first[1], second[0], second[1],
			byte(bit(n.yes("dtr", false), 0)|bit(n.yes("dt2D", false), 1)|bit(n.yes("del1", false), 2)|bit(n.yes("del2", false), 3)))
		return held(row, col), r.Bytes()
	}
	rgce, rgcb, why := f.tokens(byValue)
	if why != "" {
		return drop(why)
	}
	return parsed(rgce, rgcb), nil
}

// readLinks reads the workbooks the book links to, and writes the part of
// each link ([MS-XLSB] 2.1.7.25).
func (w *binaryTwin) readLinks(main string, book *xmlNode) error {
	rels, err := w.relationsByID(main)
	if err != nil {
		return err
	}
	for _, e := range book.child("externalReferences").all("externalReference") {
		id, _ := e.get("id")
		link := binaryLink{id: id}
		part := rels[id]
		if w.xml[part] == nil {
			link.broken = "a link without a part"
			w.book.links = append(w.book.links, link)
			continue
		}
		root, err := parseNode(w.xml[part])
		if err != nil {
			return fmt.Errorf("%s: %w", part, err)
		}
		var r recordWriter
		if b := root.child("externalBook"); b != nil {
			r.rec(360, uint16(0), b.orNull("id"), null{})
			if s := b.child("sheetNames"); s != nil {
				var fields []any
				for _, n := range s.all("sheetName") {
					name, _ := n.get("val")
					link.sheets = append(link.sheets, name)
					fields = append(fields, units(name))
				}
				r.rec(359, append([]any{uint32(len(link.sheets))}, fields...)...) //nolint:gosec // test data
			}
			for _, n := range b.child("definedNames").all("definedName") {
				name, _ := n.get("name")
				link.names = append(link.names, name)
				r.rec(577, units(name))
				r.rec(586, [7]byte{})
				r.rec(587)
			}
		} else {
			link.broken = "a link that is no workbook"
			root.kids = nil
			r.rec(360, uint16(1), "server", "topic")
		}
		r.rec(588)
		w.book.links = append(w.book.links, link)
		if w.names[binaryName(part)] == "" {
			w.save(part, root, r.Bytes())
		}
	}
	return nil
}

// relationsByID returns the parts part names, by the relationship.
func (w *binaryTwin) relationsByID(part string) (map[string]string, error) {
	out := map[string]string{}
	data := w.xml[relsName(part)]
	if data == nil {
		return out, nil
	}
	root, err := parseNode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", relsName(part), err)
	}
	for _, k := range root.all("Relationship") {
		id, _ := k.get("Id")
		target, _ := k.get("Target")
		if mode, _ := k.get("TargetMode"); mode != "External" {
			out[id] = resolvePart(part, target)
		}
	}
	return out, nil
}

// readTables reads the tables of the sheet of a part, and writes the part of
// each ([MS-XLSB] 2.1.7.51).
func (w *binaryTwin) readTables(part string, sheet int) error {
	rels, err := w.relations(part)
	if err != nil {
		return err
	}
	for _, rel := range rels {
		if rel.typ != relOffice+"table" || w.xml[rel.target] == nil || w.names[binaryName(rel.target)] != "" {
			continue
		}
		root, err := parseNode(w.xml[rel.target])
		if err != nil {
			return fmt.Errorf("%s: %w", rel.target, err)
		}
		ref, _ := root.get("ref")
		area, _ := areaOf(ref)
		name, _ := root.get("displayName")
		t := binaryTable{id: uint32(root.whole("id", 0)), name: name, sheet: sheet, area: area} //nolint:gosec // test data
		var r recordWriter
		none := uint32(math.MaxUint32)
		r.rec(343, area, uint32(0), t.id, uint32(root.whole("headerRowCount", 1)), uint32(root.whole("totalsRowCount", 0)), uint32(0), //nolint:gosec // test data
			[6]uint32{none, none, none, none, none, none}, uint32(0), root.orNull("name"), units(name), null{}, null{}, null{}, null{})
		w.autoFilter(&r, root)
		columns := root.child("tableColumns").all("tableColumn")
		r.rec(345, uint32(len(columns))) //nolint:gosec // test data
		for _, c := range columns {
			name, _ := c.get("name")
			t.columns = append(t.columns, decodeUnits(name))
			r.rec(347, uint32(c.whole("id", 0)), uint32(0), none, none, none, uint32(0), null{}, units(name), null{}, null{}, null{}, null{}) //nolint:gosec // test data
			r.rec(348)
		}
		r.rec(346)
		style := root.child("tableStyleInfo")
		r.rec(513, uint16(bit(style.yes("showFirstColumn", false), 0)|bit(style.yes("showLastColumn", false), 1)|bit(style.yes("showRowStripes", false), 2)|bit(style.yes("showColumnStripes", false), 3)), style.orNull("name"))
		r.rec(344)
		w.book.tables = append(w.book.tables, t)
		w.save(rel.target, root, r.Bytes())
	}
	return nil
}

// autoFilter writes the filter of a sheet or of a table ([MS-XLSB] 2.4.8). Of
// what each column chooses, it writes the values and the comparisons.
func (w *binaryTwin) autoFilter(r *recordWriter, root *xmlNode) {
	n := root.child("autoFilter")
	if n == nil {
		return
	}
	ref, _ := n.get("ref")
	area, ok := areaOf(ref)
	if !ok {
		w.without(root, n, "a filter of no range")
		return
	}
	r.rec(161, area)
	for _, c := range n.all("filterColumn") {
		r.rec(163, uint32(c.whole("colId", 0)), uint16(bit(c.yes("hiddenButton", false), 0)|bit(c.yes("showButton", true), 1))) //nolint:gosec // test data
		if k := c.child("filters"); k != nil {
			r.rec(165, bit(k.yes("blank", false), 0), uint32(0))
			for _, v := range k.all("filter") {
				val, _ := v.get("val")
				r.rec(167, units(val))
			}
			r.rec(166)
		}
		if k := c.child("customFilters"); k != nil {
			r.rec(172, bit(!k.yes("and", false), 0))
			for _, v := range k.all("customFilter") {
				val, _ := v.get("val")
				r.rec(174, byte(6), byte(2), uint64(0), units(val))
			}
			r.rec(173)
		}
		r.rec(164)
	}
	r.rec(162)
}

func decodeUnits(s string) string { return string(utf16.Decode(units(s))) }

// readBook reads what the formulas of the workbook name: its sheets, their
// tables, its links and its names.
func (w *binaryTwin) readBook(main string, book *xmlNode) error {
	rels, err := w.relationsByID(main)
	if err != nil {
		return err
	}
	for i, s := range book.child("sheets").all("sheet") {
		name, _ := s.get("name")
		w.book.sheets = append(w.book.sheets, decodeUnits(name))
		id, _ := s.get("id")
		if err := w.readTables(rels[id], i); err != nil {
			return err
		}
	}
	if err := w.readLinks(main, book); err != nil {
		return err
	}
	for _, n := range book.child("definedNames").all("definedName") {
		name, _ := n.get("name")
		w.book.names = append(w.book.names, bookName{name: name, scope: int(n.whole("localSheetId", -1)), node: n})
	}
	return nil
}

// sheetIndex returns the place of the sheet of a part in the workbook.
func (w *binaryTwin) sheetIndex(main, part string) int {
	rels, _ := w.relationsByID(main)
	book, _ := parseNode(w.xml[main])
	return max(slices.IndexFunc(book.child("sheets").all("sheet"), func(n *xmlNode) bool {
		id, _ := n.get("id")
		return rels[id] == part
	}), 0)
}

// nameRecords returns the records of the defined names.
func (w *binaryTwin) nameRecords(book *xmlNode) []byte {
	list := book.child("definedNames")
	w.writeNames(list)
	var out []byte
	for _, n := range w.book.names {
		out = append(out, n.recs...)
	}
	if list != nil && len(list.all("definedName")) == 0 {
		book.kids = slices.DeleteFunc(book.kids, func(k *xmlNode) bool { return k == list })
	}
	return out
}

// giveResult gives the cell c the result its formula has in an .xlsb, which
// holds one of its own for each: an empty string for one without, and the text
// of a shared string.
func (w *binaryTwin) giveResult(c *xmlNode) {
	if c.child("f") == nil {
		return
	}
	v := c.child("v")
	text := ""
	switch kind, _ := c.get("t"); {
	case kind == "s":
		w.leave("a formula whose result is a shared string")
		if n, err := strconv.Atoi(strings.TrimSpace(v.data())); err == nil && n < len(w.strs) {
			text = w.strs[n].child("t").data()
			for _, r := range w.strs[n].all("r") {
				text += r.child("t").data()
			}
		}
	case kind != "inlineStr" && strings.TrimSpace(v.data()) == "" && kind != "str" || v == nil && kind == "str":
		w.leave("a formula without a result")
	default:
		return
	}
	c.put("t", "str")
	if v == nil {
		v = &xmlNode{space: c.space, prefix: c.prefix, name: "v"}
		c.kids = append(c.kids, v)
	}
	v.kids = []*xmlNode{{text: text}}
}

// formulaTexts returns the text of each formula and of each defined name of
// the workbook of files, an .xlsx, by where it stands.
func formulaTexts(files map[string][]byte) map[string]string {
	texts := map[string]string{}
	for name, data := range files {
		if !bytes.Contains(data, []byte(nsWorkbook)) || strings.HasSuffix(name, ".rels") {
			continue
		}
		root, err := parseNode(data)
		if err != nil {
			continue // as damaged in both
		}
		part := strings.TrimSuffix(name, path.Ext(name))
		for _, n := range root.child("definedNames").all("definedName") {
			name, _ := n.get("name")
			scope, _ := n.get("localSheetId")
			texts[fmt.Sprintf("%s, name %s of %q", part, decodeUnits(name), scope)] = n.data()
		}
		row, col := uint32(0), uint32(0)
		for _, r := range root.child("sheetData").all("row") {
			row, col = uint32(r.whole("r", int64(row)+1)), 0 //nolint:gosec // test data
			for _, c := range r.all("c") {
				ref, _ := c.get("r")
				if _, at, ok := refOf(ref); ok {
					col = at
				}
				if f := c.child("f"); f != nil {
					kind, _ := f.get("t")
					texts[fmt.Sprintf("%s, row %d column %d", part, row, col+1)] = strings.TrimSpace(kind + " " + f.data())
				}
				col++
			}
		}
	}
	return texts
}

// sameTexts returns the formulas of files, an .xlsb, that do not read as those
// of its twin, an .xlsx, and how many read so.
func sameTexts(files, twin map[string][]byte, data []byte) (same int, differ []string, err error) {
	derived, _, err := deriveBook(files, data, false)
	if err != nil {
		return 0, nil, err
	}
	got, want := formulaTexts(derived), formulaTexts(twin)
	for at, text := range got {
		if _, ok := want[at]; !ok {
			differ = append(differ, fmt.Sprintf("%s: %q, want none", at, text))
		}
	}
	for at, text := range want {
		switch read, ok := got[at]; {
		case !ok:
			differ = append(differ, fmt.Sprintf("%s: none, want %q", at, text))
		case read != text:
			differ = append(differ, fmt.Sprintf("%s: %q, want %q", at, read, text))
		default:
			same++
		}
	}
	slices.Sort(differ)
	return same, differ, nil
}
