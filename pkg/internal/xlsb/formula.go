package xlsb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// The tokens of a formula ([MS-XLSB] 2.5.98.16 Ptg), those with a class as
// they are without one: [classOf] tells which.
const (
	ptgExp       = 0x01
	ptgAdd       = 0x03
	ptgRange     = 0x11
	ptgUPlus     = 0x12
	ptgUMinus    = 0x13
	ptgPercent   = 0x14
	ptgParen     = 0x15
	ptgMissArg   = 0x16
	ptgStr       = 0x17
	ptgExtended  = 0x18
	ptgAttr      = 0x19
	ptgErr       = 0x1C
	ptgBool      = 0x1D
	ptgInt       = 0x1E
	ptgNum       = 0x1F
	ptgArray     = 0x20
	ptgFunc      = 0x21
	ptgFuncVar   = 0x22
	ptgName      = 0x23
	ptgRef       = 0x24
	ptgArea      = 0x25
	ptgMemArea   = 0x26
	ptgMemErr    = 0x27
	ptgMemNoMem  = 0x28
	ptgMemFunc   = 0x29
	ptgRefErr    = 0x2A
	ptgAreaErr   = 0x2B
	ptgRefN      = 0x2C
	ptgAreaN     = 0x2D
	ptgNameX     = 0x39
	ptgRef3d     = 0x3A
	ptgArea3d    = 0x3B
	ptgRefErr3d  = 0x3C
	ptgAreaErr3d = 0x3D

	// ptgList is the second byte of a PtgList, whose first is ptgExtended.
	ptgList = 0x19

	// The second bytes of the tokens whose first is ptgAttr.
	attrSemi      = 0x01
	attrIf        = 0x02
	attrChoose    = 0x04
	attrGoTo      = 0x08
	attrSum       = 0x10
	attrBaxcel    = 0x20
	attrBaxcelAlt = 0x21
	attrSpace     = 0x40
	attrSpaceSemi = 0x41
	attrIfError   = 0x80
)

// A token from firstClassed on has its class, reference, value or array, in
// the two bits of classMask ([MS-XLSB] 2.5.98.36 PtgDataType). Its text is
// the same in each.
const (
	firstClassed = 0x20
	classMask    = 0x60
	pastClassed  = 0x80
)

// classOf returns the token t without its class.
func classOf(t uint8) uint8 {
	if t < firstClassed {
		return t
	}
	return t&^classMask | firstClassed
}

// maxTokens is the most bytes the tokens of a formula take, which bounds the
// room it is read in ([MS-XLSB] 2.5.98.4 CellParsedFormula, cce).
const maxTokens = 16384

// The strengths of what a formula is made of, from the weakest operator to a
// value on its own. An operand weaker than the operator around it reads only
// between parentheses, which the tokens hold (PtgParen). A union is the
// weakest: outside of parentheses, its comma would end an argument.
const (
	bindsAny = iota
	bindsUnion
	bindsComparison
	bindsConcat
	bindsSum
	bindsProduct
	bindsPower
	bindsSign
	bindsIntersection
	bindsRange
	bindsAll
)

// operator is an operator between two operands.
type operator struct {
	text  string
	binds uint8
}

// operators are those of the tokens from [ptgAdd] to [ptgRange].
var operators = [...]operator{
	{"+", bindsSum},
	{"-", bindsSum},
	{"*", bindsProduct},
	{"/", bindsProduct},
	{"^", bindsPower},
	{"&", bindsConcat},
	{"<", bindsComparison},
	{"<=", bindsComparison},
	{"=", bindsComparison},
	{">=", bindsComparison},
	{">", bindsComparison},
	{"<>", bindsComparison},
	{" ", bindsIntersection},
	{",", bindsUnion},
	{":", bindsRange},
}

// node is a token that stands for a value: an operand, or an operator or a
// function with its operands.
type node struct {
	// at is the place of the token's fields in the tokens of the formula, or
	// of those of a [ptgArray] in what it keeps apart.
	at int32
	// first and count are its operands in the formula's, blank and blanks the
	// white space before it.
	first, count  int32
	blank, blanks int32
	token, binds  uint8
}

// blank is white space of a formula ([MS-XLSB] 2.5.98.32 PtgAttrSpaceType).
type blank struct{ kind, count uint8 }

// piece is what is still to be written of a formula: a text, or a node, in
// parentheses when it is weaker than least.
type piece struct {
	text  string
	node  int32
	least uint8
}

// formula makes the text of a formula, as an .xlsx holds it, from its tokens
// ([MS-XLSB] 2.2.2 and 2.5.98). The tokens come after their operands, and an
// operator is written among them: they are linked into a tree first, then
// written in order, each in a pass over an explicit stack, so the work is
// that of the tokens and of the text. One serves the formulas of a workbook,
// one after the other.
type formula struct {
	p             *part
	at            place
	tokens, extra []byte

	nodes []node
	// operands are those of the nodes, and stack the nodes that are no
	// operand yet.
	operands, stack []int32
	blanks          []blank
	pieces          []piece
	// taken is how many of the blanks stand before a node.
	taken int

	out   []byte
	runes int
}

// place is where a formula stands.
type place struct {
	// row and col are the cell its relative references count from, where the
	// tokens hold offsets.
	row, col uint32
	// name marks the formula of a defined name, whose references to a sheet
	// hold offsets, and scope is the sheet of the name, [wholeBook] for none.
	name  bool
	scope int
}

// formula reads the tokens of a formula and the data some of them keep apart
// ([MS-XLSB] 2.5.98.4 CellParsedFormula, which the other ones are laid out as).
func (f *fields) formula() (tokens, extra []byte) {
	tokens = f.take(intconv.Clamp(f.u32()))
	extra = f.take(intconv.Clamp(f.u32()))
	return tokens, extra
}

// formula returns the text of the formula tokens at the place at, false for
// one with a token or a function this package does not know, one that names
// what the workbook does not hold, and one whose tokens do not hold together.
// A text past [sheet.MaxFormulaLen] stops there, one character too long.
func (p *part) formula(tokens, extra []byte, at place) (string, bool) {
	x := &p.w.formula
	x.p, x.at, x.tokens, x.extra = p, at, tokens, extra
	ok := x.read() && x.write()
	x.p, x.tokens, x.extra = nil, nil, nil
	if !ok || p.err != nil {
		return "", false
	}
	return string(x.out), true
}

// read links the tokens into a tree.
func (x *formula) read() bool {
	x.nodes, x.operands, x.stack, x.blanks, x.taken = x.nodes[:0], x.operands[:0], x.stack[:0], x.blanks[:0], 0
	if len(x.tokens) > maxTokens {
		return false
	}
	f, extra := fields{b: x.tokens}, fields{b: x.extra}
	for len(f.b) > 0 {
		t := f.u8()
		if t >= pastClassed {
			return false
		}
		if t = classOf(t); !x.token(t, &f, &extra) || f.short || extra.short {
			return false
		}
	}
	return len(x.stack) == 1
}

// token reads the token t, whose fields f begins with, and passes over them.
func (x *formula) token(t uint8, f, extra *fields) bool {
	at := len(x.tokens) - len(f.b)
	switch t {
	case ptgUPlus, ptgUMinus, ptgPercent:
		return x.add(t, at, bindsSign, 1)
	case ptgParen:
		return x.add(t, at, bindsAll, 1)
	case ptgMissArg:
	case ptgStr:
		f.units(uint64(f.u16()))
	case ptgExtended:
		const listFields = 12
		if f.u8() != ptgList {
			return false
		}
		f.skip(listFields)
	case ptgAttr:
		return x.attribute(at, f)
	case ptgErr, ptgBool:
		f.skip(1)
	case ptgInt:
		f.skip(2)
	case ptgNum:
		f.skip(8)
	case ptgArray:
		const unused = 14
		f.skip(unused)
		at = len(x.extra) - len(extra.b)
		if !arrayValues(extra) {
			return false
		}
	case ptgFunc:
		fn, ok := functionAt(f.u16())
		return ok && fn.arguments != variable && x.add(t, at, bindsAll, int(fn.arguments))
	case ptgFuncVar:
		arguments, n := int(f.u8()), f.u16()
		if n == calledOperand {
			return arguments > 0 && x.add(t, at, bindsAll, arguments)
		}
		_, ok := functionAt(n)
		return ok && x.add(t, at, bindsAll, arguments)
	case ptgName:
		f.skip(4)
	case ptgNameX:
		f.skip(2 + 4)
	case ptgRef, ptgRefErr, ptgRefN:
		f.skip(cellFields)
	case ptgArea, ptgAreaErr, ptgAreaN:
		f.skip(areaFields)
	case ptgRef3d, ptgRefErr3d:
		f.skip(2 + cellFields)
	case ptgArea3d, ptgAreaErr3d:
		f.skip(2 + areaFields)
	case ptgMemArea, ptgMemErr, ptgMemNoMem, ptgMemFunc:
		// The result of the reference that follows, whose tokens stand.
		return memory(t, f, extra)
	default:
		if t < ptgAdd || t > ptgRange {
			return false
		}
		return x.add(t, at, operators[t-ptgAdd].binds, 2)
	}
	return x.add(t, at, bindsAll, 0)
}

// The fields of a cell and of an area of them ([MS-XLSB] 2.5.98.91 RgceLoc
// and 2.5.98.89 RgceArea).
const (
	cellFields = 4 + 2
	areaFields = 2 * cellFields
)

// memory passes over the token t of a result kept in memory ([MS-XLSB]
// 2.5.98.54 to 2.5.98.57) and over the areas one keeps apart.
func memory(t uint8, f, extra *fields) bool {
	const (
		result = 4
		size   = 2
		area   = 16
	)
	if t != ptgMemFunc {
		f.skip(result)
	}
	f.skip(size)
	if t == ptgMemArea {
		n, ok := intconv.Mul(intconv.Clamp(extra.u32()), area)
		if !ok {
			return false
		}
		extra.skip(n)
	}
	return true
}

// add adds the node of the token t, whose operands are the last count
// nodes that are none yet.
func (x *formula) add(t uint8, at int, binds uint8, count int) bool {
	left := len(x.stack) - count
	if left < 0 {
		return false
	}
	x.nodes = append(x.nodes, node{
		token: t, binds: binds,
		at:    int32(at),                                   //nolint:gosec // fits int: within the bytes of a record
		first: int32(len(x.operands)), count: int32(count), //nolint:gosec // fits int: at most the tokens
		blank: int32(x.taken), blanks: int32(len(x.blanks) - x.taken), //nolint:gosec // fits int: at most the tokens
	})
	x.taken = len(x.blanks)
	x.operands = append(x.operands, x.stack[left:]...)
	x.stack = append(x.stack[:left], int32(len(x.nodes)-1)) //nolint:gosec // fits int: at most the tokens
	return true
}

// attribute reads a token that begins with [ptgAttr], whose fields are at at:
// white space, a sum, or what only the computation of the formula needs.
func (x *formula) attribute(at int, f *fields) bool {
	const data = 2
	switch f.u8() {
	case attrSpace, attrSpaceSemi:
		x.blanks = append(x.blanks, blank{f.u8(), f.u8()})
	case attrSum:
		f.skip(data)
		return x.add(ptgAttr, at, bindsAll, 1)
	case attrChoose:
		// The offsets of the choices, and that of the end.
		f.skip(data * (int(f.u16()) + 1))
	case attrSemi, attrIf, attrGoTo, attrBaxcel, attrBaxcelAlt, attrIfError:
		f.skip(data)
	default:
		return false
	}
	return true
}

// The types of the values of an array ([MS-XLSB] 2.5.98.93 SerAr).
const (
	serNum  = 0x00
	serStr  = 0x01
	serBool = 0x02
	serErr  = 0x04
)

// arrayValues passes over the values of an array ([MS-XLSB] 2.5.98.41
// PtgExtraArray), and reports whether they are those its size says.
func arrayValues(f *fields) bool {
	rows, columns := f.u32(), f.u32()
	n, ok := intconv.Mul(intconv.Clamp(rows), intconv.Clamp(columns))
	if !ok || n == 0 {
		return false
	}
	for ; n > 0 && !f.short; n-- {
		switch f.u8() {
		case serNum:
			f.skip(8)
		case serStr:
			f.units(uint64(f.u16()))
		case serBool:
			f.skip(1)
		case serErr:
			const errFields = 4
			f.skip(errFields)
		default:
			return false
		}
	}
	return !f.short
}

// write writes the tree into x.out.
func (x *formula) write() bool {
	x.out, x.runes = x.out[:0], 0
	x.pieces = append(x.pieces[:0], piece{node: x.stack[0]})
	for len(x.pieces) > 0 && x.runes <= sheet.MaxFormulaLen {
		last := len(x.pieces) - 1
		next := x.pieces[last]
		x.pieces = x.pieces[:last]
		if next.text != "" {
			x.say(next.text)
			continue
		}
		if !x.writeNode(next) {
			return false
		}
	}
	return true
}

// say writes s, up to one character past the longest formula.
func (x *formula) say(s string) {
	s, n := x.room(s)
	x.runes += n
	x.out = append(x.out, s...)
}

// room returns what there is still room for of s, up to one character past the
// longest formula, and how many characters that is. What is written of a name
// passes through it before anything else is made of it: a formula of a few
// bytes names one of millions of characters, and so does each of the others.
func (x *formula) room(s string) (string, int) {
	n := 0
	for i := range s {
		if x.runes+n > sheet.MaxFormulaLen {
			return s[:i], n
		}
		n++
	}
	return s, n
}

// then leaves the pieces to be written next, the first of them first.
func (x *formula) then(pieces ...piece) {
	for _, p := range slices.Backward(pieces) {
		x.pieces = append(x.pieces, p)
	}
}

// writeNode writes the node of next, and leaves its operands to be written.
func (x *formula) writeNode(next piece) bool {
	n := x.nodes[next.node]
	if n.binds < next.least {
		x.then(piece{text: "("}, piece{node: next.node}, piece{text: ")"})
		return true
	}
	operand := func(i int32, least uint8) piece { return piece{node: x.operands[n.first+i], least: least} }
	switch {
	case n.token >= ptgAdd && n.token <= ptgRange:
		// Operators of one strength read from the left.
		op := operators[n.token-ptgAdd]
		x.then(operand(0, op.binds), piece{text: x.blanksOf(n, false) + op.text}, operand(1, op.binds+1))
	case n.token == ptgPercent:
		x.then(operand(0, bindsSign), piece{text: x.blanksOf(n, false) + "%"})
	case n.token == ptgUPlus, n.token == ptgUMinus:
		x.say(x.blanksOf(n, false))
		x.say(map[bool]string{true: "+", false: "-"}[n.token == ptgUPlus])
		x.then(operand(0, bindsSign))
	case n.token == ptgParen:
		x.say(x.blanksOf(n, false) + "(")
		x.then(operand(0, bindsAny), piece{text: x.blanksOf(n, true) + ")"})
	case n.token == ptgFunc, n.token == ptgFuncVar, n.token == ptgAttr:
		x.say(x.blanksOf(n, false))
		return x.writeCall(n)
	default:
		x.say(x.blanksOf(n, false))
		return x.writeOperand(n)
	}
	return true
}

// The kinds of white space that are none before a node ([MS-XLSB] 2.5.98.32
// PtgAttrSpaceType): ends of line, before a node or its opening parenthesis,
// and what stands before the closing one.
const (
	newLines      = 0x01
	openingLines  = 0x03
	closingSpaces = 0x04
	closingLines  = 0x05
)

// blanksOf returns the white space of n: that before it, or before the
// parenthesis that ends it when closing. The specification gives the latter
// to parentheses alone, and Excel keeps that of a call too.
//
// # Corpus evidence
//
//   - poi/xlsx: functions-excel-2010.xlsx and NewlineInFormulas.xlsx, saved by
//     Excel, hold _xlfn.T.INV.2T(F5,G7 ) and a SUM that ends on a line of its
//     own.
func (x *formula) blanksOf(n node, closing bool) string {
	if n.blanks == 0 {
		return ""
	}
	var s strings.Builder
	for _, b := range x.blanks[n.blank : n.blank+n.blanks] {
		if s.Len() > sheet.MaxFormulaLen {
			break
		}
		if (b.kind == closingSpaces || b.kind == closingLines) != closing {
			continue
		}
		c := " "
		if b.kind == newLines || b.kind == openingLines || b.kind == closingLines {
			c = "\n"
		}
		s.WriteString(strings.Repeat(c, int(b.count)))
	}
	return s.String()
}

// writeCall writes the call n of a function.
func (x *formula) writeCall(n node) bool {
	f := fields{b: x.tokens[n.at:]}
	arguments := x.operands[n.first : n.first+n.count]
	name := "SUM"
	switch n.token {
	case ptgFunc:
		fn, _ := functionAt(f.u16())
		name = fn.name
	case ptgFuncVar:
		f.skip(1)
		number := f.u16()
		if number == calledOperand {
			// Its first operand is the function, by its name or by a formula
			// that makes one.
			x.writeArguments(n, arguments[1:])
			x.then(piece{node: arguments[0], least: bindsAll}, piece{text: "("})
			return true
		}
		fn, _ := functionAt(number)
		name = fn.name
	}
	x.say(name)
	x.say("(")
	x.writeArguments(n, arguments)
	return true
}

// writeArguments leaves the arguments of the call n and its end to be written.
func (x *formula) writeArguments(n node, arguments []int32) {
	x.then(piece{text: x.blanksOf(n, true) + ")"})
	for i, a := range slices.Backward(arguments) {
		x.then(piece{node: a, least: bindsUnion + 1})
		if i > 0 {
			x.then(piece{text: ","})
		}
	}
}

// writeOperand writes the operand n, a value or a reference.
func (x *formula) writeOperand(n node) bool {
	f := fields{b: x.tokens[n.at:]}
	switch n.token {
	case ptgMissArg:
	case ptgStr:
		x.sayString(f.units(uint64(f.u16())))
	case ptgErr:
		return x.sayError(f.u8())
	case ptgBool:
		x.sayBool(f.u8())
	case ptgInt:
		x.say(strconv.Itoa(int(f.u16())))
	case ptgNum:
		return x.sayNumber(f.xnum())
	case ptgArray:
		return x.writeArray(&fields{b: x.extra[n.at:]})
	case ptgRef:
		return x.sayCell(f.cell(), false)
	case ptgRefN:
		return x.sayCell(f.cell(), true)
	case ptgArea:
		return x.sayArea(&f, false)
	case ptgAreaN:
		return x.sayArea(&f, true)
	case ptgRefErr, ptgAreaErr:
		x.say(deletedCells)
	default:
		return x.writeNamed(n.token, &f)
	}
	return true
}

// deletedCells is what a formula says for cells that are no more.
const deletedCells = "#REF!"

// sayString writes the string of the UTF-16 text b.
func (x *formula) sayString(b []byte) {
	x.say(`"`)
	x.say(strings.ReplaceAll(xstring(b), `"`, `""`))
	x.say(`"`)
}

// sayError writes the error of the number v, false for one that is none.
func (x *formula) sayError(v uint8) bool {
	s := errorValue(v)
	x.say(s)
	return s != ""
}

// sayBool writes TRUE for a v that is not 0.
func (x *formula) sayBool(v uint8) {
	if v != 0 {
		x.say("TRUE")
		return
	}
	x.say("FALSE")
}

// sayNumber writes v, false for one no formula holds: with its digits alone
// while they are few, as Excel does.
//
// # Corpus evidence
//
//   - govdocs/xlsx, poi/xlsx: 512756.xlsx and FormulaEvalTestData_Copy.xlsx,
//     saved by Excel, hold 1000000 and 0.00001001.
func (x *formula) sayNumber(v float64) bool {
	const least, most = 1e-10, 1e21
	if a := math.Abs(v); a >= least && a < most {
		x.say(strconv.FormatFloat(v, 'f', -1, 64))
		return true
	}
	x.say(strings.ToUpper(double(v)))
	return finite(v)
}

// writeArray writes the values f begins with, which [arrayValues] took, row by
// row.
func (x *formula) writeArray(f *fields) bool {
	rows, columns := f.u32(), f.u32()
	x.say("{")
	for r := range rows {
		for c := range columns {
			switch {
			case x.runes > sheet.MaxFormulaLen:
				return true
			case c > 0:
				x.say(",")
			case r > 0:
				x.say(";")
			}
			ok := true
			switch f.u8() {
			case serNum:
				ok = x.sayNumber(f.xnum())
			case serStr:
				x.sayString(f.units(uint64(f.u16())))
			case serBool:
				x.sayBool(f.u8())
			case serErr:
				const reserved = 3
				ok = x.sayError(f.u8())
				f.skip(reserved)
			}
			if !ok {
				return false
			}
		}
	}
	x.say("}")
	return true
}
