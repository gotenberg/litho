package sheet

import (
	"bytes"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// formulaToken is a piece of a formula's text (ECMA-376 Part 1, 18.17.2).
type formulaToken uint8

// The pieces of a formula.
const (
	// symbolToken is an operator, a parenthesis, a separator, a space or any
	// other character nothing longer begins with.
	symbolToken formulaToken = iota
	// stringToken is a text, sheetToken the quoted name of a sheet or of a
	// workbook, arrayToken an array constant and errorToken an error value.
	stringToken
	sheetToken
	arrayToken
	errorToken
	// wordToken is what names, functions and references are made of, and
	// numberToken a number without its sign.
	wordToken
	numberToken
	// bracketToken is the brackets of a structured reference or of the number
	// of a workbook.
	bracketToken
)

// nextToken returns the kind and the end of the piece f holds from at on. A
// piece that nothing ends runs to the end of f.
func nextToken(f string, at int) (formulaToken, int) {
	r, size := utf8.DecodeRuneInString(f[at:])
	switch {
	case r == '"' || r == '\'':
		kind := stringToken
		if r == '\'' {
			kind = sheetToken
		}
		return kind, quotedEnd(f, at)
	case r == '{':
		for i := at + 1; i < len(f); i++ {
			switch f[i] {
			case '}':
				return arrayToken, i + 1
			case '"':
				i = quotedEnd(f, i) - 1
			}
		}
		return arrayToken, len(f)
	case r == '[':
		return bracketToken, bracketEnd(f, at)
	case r == '#':
		for _, code := range errorCodes {
			if strings.HasPrefix(f[at:], code) {
				return errorToken, at + len(code)
			}
		}
	case isDigit(r) || r == '.' && at+1 < len(f) && isDigit(rune(f[at+1])):
		p := &fparser{src: f, pos: at}
		p.number()
		return numberToken, p.pos
	case nameRune(r):
		for size < len(f)-at {
			r, n := utf8.DecodeRuneInString(f[at+size:])
			if !nameRune(r) {
				break
			}
			size += n
		}
		return wordToken, at + size
	}
	return symbolToken, at + size
}

// isDigit reports a digit of a number or of a reference.
func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// nameRune reports a character of a name, a function or a reference: those
// [fparser.word] reads, and the "?" and "\" a name may hold.
func nameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(`_.$?\`, r)
}

// quotedEnd returns the end of the text of f from the quote f[at] to the one
// that closes it, a doubled quote standing for one.
func quotedEnd(f string, at int) int {
	for i := at + 1; i < len(f); i++ {
		if f[i] != f[at] {
			continue
		}
		if i++; i == len(f) || f[i] != f[at] {
			return i
		}
	}
	return len(f)
}

// bracketEnd returns the end of the brackets that f[at] opens, a "'" taking
// the character after it out of the count ([fparser.tableRef]).
func bracketEnd(f string, at int) int {
	open := 0
	for i := at; i < len(f); i++ {
		switch f[i] {
		case '\'':
			i++
		case '[':
			open++
		case ']':
			if open--; open == 0 {
				return i + 1
			}
		}
	}
	return len(f)
}

// corner is an end of a reference as a formula writes it: a cell, a whole
// column or a whole row, the part it has none of being -1.
type corner struct {
	row, col              int
	fixedRow, fixedColumn bool
}

// readCorner reads the corner of a reference that f[at] starts, false for none.
func readCorner(f string, at int) (c corner, end int, ok bool) {
	c = corner{row: -1, col: -1}
	dollar := func() bool {
		if at < len(f) && f[at] == '$' {
			at++
			return true
		}
		return false
	}
	c.fixedColumn = dollar()
	start := at
	for at < len(f) && at-start < maxRefLetters && (f[at]|0x20 >= 'a' && f[at]|0x20 <= 'z') {
		c.col = (c.col+1)*26 + int(f[at]|0x20-'a')
		at++
	}
	if at == start {
		c.fixedRow, c.fixedColumn = c.fixedColumn, false
	} else if c.fixedRow = dollar(); c.fixedRow && (at == len(f) || !isDigit(rune(f[at]))) {
		return c, at, false
	}
	start = at
	for row := 0; at < len(f) && at-start < maxRefDigits && isDigit(rune(f[at])); at++ {
		row = row*10 + int(f[at]-'0')
		c.row = row - 1
	}
	if at > start && c.row < 0 {
		return c, at, false // row 0
	}
	return c, at, (c.row >= 0 || c.col >= 0) && c.row < maxRows && c.col < maxColumns
}

// reference is a reference of a formula without the name of its sheet.
type reference struct {
	from, to corner
	// area marks one of two corners.
	area bool
}

// readReference reads the reference f[at] starts: a cell, cells, whole columns
// or whole rows. It is false for the start of a name, a function or the name of
// a sheet.
func readReference(f string, at int) (ref reference, end int, ok bool) {
	if ref.from, end, ok = readCorner(f, at); !ok {
		return ref, at, false
	}
	whole := ref.from.row < 0 || ref.from.col < 0
	if end < len(f) && f[end] == ':' {
		to, last, ok := readCorner(f, end+1)
		if ok && (to.row < 0) == (ref.from.row < 0) && (to.col < 0) == (ref.from.col < 0) && referenceEnds(f, last) {
			ref.to, ref.area = to, true
			return ref, last, true
		}
	}
	return ref, end, !whole && referenceEnds(f, end)
}

// referenceEnds reports whether a reference to cells may end before f[at].
func referenceEnds(f string, at int) bool {
	r, _ := utf8.DecodeRuneInString(f[at:])
	return at == len(f) || !nameRune(r) && r != '(' && r != '!' && r != '['
}

// appendTo appends the corner to b as Excel writes it, its relative parts moved
// by rows and columns. One that leaves the sheet comes back at its other side,
// as that of a shared formula does ([MS-XLSB] 2.5.98.92 RgceLocRel): Excel
// shares no formula whose reference it lost.
func (c corner) appendTo(b []byte, rows, columns int) []byte {
	part := func(at, move, end int, fixed bool) int {
		if fixed {
			b = append(b, '$')
			return at
		}
		return ((at+move)%end + end) % end
	}
	if c.col >= 0 {
		b = append(b, ColumnName(part(c.col, columns, maxColumns, c.fixedColumn))...)
	}
	if c.row >= 0 {
		b = strconv.AppendInt(b, int64(part(c.row, rows, maxRows, c.fixedRow))+1, 10)
	}
	return b
}

// appendTo appends the reference to b as [corner.appendTo] does each end.
func (r reference) appendTo(b []byte, rows, columns int) []byte {
	b = r.from.appendTo(b, rows, columns)
	if r.area {
		b = r.to.appendTo(append(b, ':'), rows, columns)
	}
	return b
}

// formulaWriter writes the formulas of a book as Excel shows them.
type formulaWriter struct {
	// e knows the functions, the names and the tables of the book, and builtIn
	// the functions Excel itself has ([Document.BuiltInFunction]).
	e       *formulaEval
	builtIn func(name string) (builtIn, toolPak bool)
	// books are the names of the workbooks the formulas number from 1, "" for
	// one without.
	books []string
	// sheet is the index of the sheet of the formula.
	sheet int
	// several holds the names read, by whether they stand for several cells
	// ([formulaWriter.severalCells]).
	several map[nameKey]bool
	// sheets holds the indexes of the sheets by name, as the book and as
	// [foldedName] write it, nil until the first is looked up
	// ([formulaWriter.sheetIndex]).
	sheets map[string]int

	out []byte
	// open are the parentheses not closed yet, after the formula itself.
	open []openCall
	// array reports a formula entered as an array, which has no "@".
	array bool
	// unnamed reports a formula that reads a workbook without a name.
	unnamed bool
}

// openCall is an open parenthesis of a formula: a call's, or one around a part
// of it, whose fn is "".
type openCall struct {
	fn  string
	arg int
	// takes is what stands here, and ranged that a call around it takes a range
	// or an array.
	takes  taken
	ranged bool
	// at is where the "@" of the operand read last goes in the text, past its
	// first byte, 0 for one that takes none, and several that the operand may
	// give several values. last is that operand when it is a number, the name of
	// its function when it is a call, and its first byte when it is an array,
	// "" for another.
	at      int
	several bool
	last    string
	// operated reports that an operator stood before it here, joined that a ":"
	// or an intersection did, which makes one range of both, and listed that a
	// "," did in a parenthesis of no call, which lists areas.
	operated, joined, listed bool
	// ranges reports a call each argument of which takes a range. gives reports
	// one that may give several values for what it is or for an argument it
	// gives back, and single what the arguments of INDEX, OFFSET and XLOOKUP
	// say of that ([formulaWriter.severalValues]).
	ranges, gives, single bool
	// end is what the closing parenthesis is written as.
	end string
}

// noIntersection holds the place of an "@" that may not be needed.
const noIntersection = 0

// shown returns the formula f of a cell of the sheet of index sheet as Excel
// shows it, without the "=", and whether every workbook it reads has a name.
// The file holds a formula in the words of the first Excel that could read it,
// and Excel 365 shows it in its own: "_xlfn." and the prefixes after it go
// ([shownWord]), "_xlfn.SINGLE(A1:A3)" is "@A1:A3" and "_xlfn.ANCHORARRAY(A1)"
// is "A1#", "[1]" names its workbook, and "[[#This Row],[Qty]]" is "[@Qty]".
//
// An "@" stands before what may give several values where one is taken, by the
// row or the column of the cell of the formula: a range, even of one cell,
// before the first operand of an intersection, an array constant, a name of
// anything but one cell or a constant, and a call that may
// ([formulaWriter.severalValues]). One is taken by an operator and by every
// argument that is no range nor array ([formulaWriter.argument]). What is
// computed of a range is marked in an argument that takes a range too, as in
// SUM(@A1:A3*2), not in one that takes an array, as in SUMPRODUCT(A1:A3*2), nor
// in a formula entered as one. An array constant is marked where no call around
// it takes a range or an array.
//
// # Corpus evidence
//
//   - probe, xlsx: showf-formulas prints =@A1:A3, =LET(x,5,x+1), =SUM(Items)
//     and the array formula =SUM(A1:A3*B1:B3), and showf-external "@" before
//     the name Rate of another workbook.
//   - probe, xlsx: showf-at, showf-fn-ref, showf-fn-1, showf-fn-2, showf-fn-3,
//     showf-fn-new and showf-fn-4a print 1343 formulas, which give a range to
//     each argument of some 350 functions, with the "@" this writes. INDEX of a
//     number alone, which has none there, has one here.
func (w *formulaWriter) shown(f string, sheet int, array bool) (string, bool) {
	w.sheet, w.array, w.unnamed = sheet, array, false
	w.out, w.open = w.out[:0], append(w.open[:0], openCall{takes: valueTaken})
	for at := 0; at < len(f) && !w.unnamed; {
		at = w.next(f, at)
	}
	if w.unnamed {
		return "", false
	}
	for i := range w.open {
		w.settle(i, false)
	}
	if bytes.ContainsAny(w.out, unshown) {
		w.out = slices.DeleteFunc(w.out, func(c byte) bool { return strings.IndexByte(unshown, c) >= 0 })
	}
	return string(w.out), true
}

// unshown are the characters that leave no trace in the formula a cell shows:
// the place of an "@" it does not need, and a line end, within a text too, as a
// cell shows its formula on one line.
const unshown = string(rune(noIntersection)) + "\r\n"

// next writes the piece that f[at] starts, and returns where the one after it
// does.
func (w *formulaWriter) next(f string, at int) int {
	kind, end := nextToken(f, at)
	switch kind {
	case symbolToken:
		w.symbol(f, at, end)
		return end
	case numberToken:
		if ref, last, ok := readReference(f, at); ok {
			return w.operand(f, last, string(ref.appendTo(nil, 0, 0)), true)
		}
	case sheetToken, wordToken, bracketToken:
		return w.named(f, at)
	case arrayToken:
		w.operand(f, end, f[at:end], !w.open[len(w.open)-1].ranged)
		w.open[len(w.open)-1].last = "{"
		return end
	case stringToken, errorToken:
	}
	w.operand(f, end, f[at:end], false)
	if kind == numberToken {
		w.open[len(w.open)-1].last = f[at:end]
	}
	return end
}

// symbol writes the character of f from at to end.
func (w *formulaWriter) symbol(f string, at, end int) {
	s := f[at:end]
	i := len(w.open) - 1
	top := &w.open[i]
	switch s {
	case "(":
		w.out = append(w.out, '(')
		w.open = append(w.open, openCall{takes: top.takes, ranged: top.ranged, end: ")"})
		return
	case ")":
		if i == 0 {
			break
		}
		w.out = append(w.out, top.end...)
		w.close()
		return
	case ",":
		if top.fn == "" {
			top.joined, top.listed = false, true
		} else {
			w.settle(i, false)
			top.arg++
			w.enter(top)
		}
		top.operated = false
	case ":":
		top.several, top.joined = true, true
	case " ", "\t", "\r", "\n":
	default:
		if operates(s[0]) {
			w.settle(i, true)
			top.operated = true
		}
	}
	w.out = append(w.out, s...)
}

// operates reports an operator that computes one value from others.
func operates(c byte) bool { return strings.IndexByte("+-*/^&=<>%", c) >= 0 }

// settle writes the "@" of the operand read last in the parenthesis of index i,
// if it takes one, now that what follows it is read: an operator when operated
// is set.
func (w *formulaWriter) settle(i int, operated bool) {
	c := &w.open[i]
	operated = operated || c.operated
	at, several, last := c.at, c.several, c.last
	c.at, c.several, c.joined, c.last = 0, false, false, ""
	switch {
	case c.fn == "INDEX" && c.arg == 0:
		// A reference, not what is computed of one.
		c.single = at > 0 && !operated && (last == "" || last == "IF" || referenceFunctions[last])
	case c.fn == "INDEX":
		c.single = c.single && !operated && (last == "MATCH" || last != "" && isDigit(rune(last[0])) && strings.Trim(last, "0.") != "")
	case c.fn == "OFFSET" && c.arg == 0, c.fn == "XLOOKUP" && c.arg == 1:
		c.single = !several
	case c.fn == "OFFSET" && c.arg > 2:
		c.single = !operated && last == "1" && (c.arg == 3 || c.single)
	}
	switch {
	case at == 0 || !several || w.array:
	case operated && c.takes != arrayTaken || c.takes == valueTaken:
		w.out[at-1] = '@'
	case c.takes == valueGiven:
		c.gives = true
	case c.takes == placeGiven:
		if call := w.open[i-1].at; call > 0 {
			w.out[call-1] = '@'
		}
	}
}

// close closes the last open parenthesis: what it gives is an operand of the
// one around it.
func (w *formulaWriter) close() {
	i := len(w.open) - 1
	c, outer := &w.open[i], &w.open[i-1]
	several := c.several && !c.listed
	switch {
	case c.fn != "":
		w.settle(i, false)
		several, c.last = w.severalValues(c), c.fn
	case c.operated:
		w.settle(i, false)
		several, c.last = false, "("
	case !outer.joined:
		// The "@" goes before what the parenthesis holds.
		outer.at = c.at
	}
	outer.several, outer.last = outer.several || several, c.last
	outer.joined = false
	w.open = w.open[:i]
}

// enter sets what the argument the call c, the last open, has come to takes.
func (w *formulaWriter) enter(c *openCall) {
	outer := &w.open[len(w.open)-2]
	c.takes = w.argument(c)
	c.ranged = outer.ranged || c.takes == rangeTaken || c.takes == arrayTaken
	if outer.takes == arrayTaken && (c.fn != "IF" || c.arg > 0) {
		c.takes = arrayTaken
	}
}

// start leaves the place of an "@" before an operand of c, unless a ":" or an
// intersection joins it to the one before.
func (w *formulaWriter) start(c *openCall, several bool) {
	if !c.joined {
		w.out = append(w.out, noIntersection)
		c.at, c.several = len(w.out), several
	}
	c.last = ""
}

// operand writes the text of what ends at end in f, which may give several
// values or not, and returns end.
func (w *formulaWriter) operand(f string, end int, text string, several bool) int {
	top := &w.open[len(w.open)-1]
	w.start(top, several)
	w.out = append(w.out, text...)
	top.joined = intersects(f[end:])
	return end
}

// intersects reports whether the spaces f starts with stand between two
// references, whose common cells they give.
func intersects(f string) bool {
	rest := strings.TrimLeft(f, " \t\r\n")
	if rest == "" || len(rest) == len(f) {
		return false
	}
	kind, _ := nextToken(rest, 0)
	return kind == wordToken || kind == sheetToken || kind == bracketToken || kind == numberToken
}

// named writes what starts with a word, a quoted name or brackets at f[at]: a
// reference, a name, a call or a structured reference, after the workbook and
// the sheet it is of.
func (w *formulaWriter) named(f string, at int) int {
	q, at := w.qualifier(f, at)
	if w.unnamed || at == len(f) {
		return w.operand(f, at, q.text, false)
	}
	if ref, end, ok := readReference(f, at); ok {
		return w.operand(f, end, string(ref.appendTo([]byte(q.text), 0, 0)), ref.area)
	}
	kind, end := nextToken(f, at)
	if kind == bracketToken {
		text, one := shownBrackets(f[at:end])
		return w.operand(f, end, q.text+text, !one)
	}
	if kind != wordToken {
		return w.operand(f, end, q.text+f[at:end], false)
	}
	word, later, variable := shownWord(f[at:end])
	switch {
	case strings.HasPrefix(f[end:], "("):
		w.call(q.text+word, word, later, variable)
		return end + 1
	case strings.HasPrefix(f[end:], "["):
		last := bracketEnd(f, end)
		text, one := shownBrackets(f[end:last])
		return w.operand(f, last, q.text+word+text, !one)
	}
	return w.operand(f, end, q.text+word, q.other || !variable && w.severalCells(q.sheet, word))
}

// maxBookName is the longest name of a linked workbook a formula shows, in
// characters. Anti-DoS guard, not spec-mandated: no file system names a file
// with more than 255, and a formula may name its workbook a thousand times.
const maxBookName = 255

// BookName returns the name a formula shows for the workbook at the path or the
// URL target, its file alone, "" for none.
func BookName(target string) string {
	name := target[strings.LastIndexAny(target, `/\`)+1:]
	if plain, err := url.PathUnescape(name); err == nil {
		name = plain
	}
	if utf8.RuneCountInString(name) > maxBookName || !utf8.ValidString(name) {
		return ""
	}
	return strings.TrimSpace(name)
}

// bookIn returns what stands between the brackets f starts with when they are
// those of a workbook: its number, or its name or its path, which holds no "]"
// and which some programs write between quotes. The brackets of a structured
// reference read so too, and no "!" comes after them.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/52575_main.xlsx reads the cell A1 of Tabelle1 in
//     the workbook ['file:///home/.../source_dummy.xlsx'].
func bookIn(f string) (string, bool) {
	// Asked first: a formula is read by its words, and each of them comes here.
	rest, opened := strings.CutPrefix(f, "[")
	if !opened {
		return "", false
	}
	book, _, closed := strings.Cut(rest, "]")
	return book, closed
}

// qualifier is the workbook and the sheet, or sheets, before a "!".
type qualifier struct {
	// text is both as Excel shows them, the "!" included, "" for none.
	text string
	// sheet is the name of the sheet, "" for none, and other reports another
	// workbook's.
	sheet string
	other bool
}

// qualifier reads the qualifier that f[at] starts and returns where what it
// qualifies starts.
func (w *formulaWriter) qualifier(f string, at int) (qualifier, int) {
	word := func(at int) int {
		if at < len(f) {
			if kind, end := nextToken(f, at); kind == wordToken {
				return end
			}
		}
		return at
	}
	var book, name string
	var linked bool
	end, quoted := at, f[at] == '\''
	if quoted {
		if end = quotedEnd(f, at); end < at+2 {
			return qualifier{}, at
		}
		name = f[at+1 : end-1]
		if book, linked = bookIn(name); linked {
			name = name[len(book)+2:]
		}
	} else {
		if book, linked = bookIn(f[at:]); linked {
			end += len(book) + 2
		}
		start := end
		if end = word(start); strings.HasPrefix(f[end:], ":") {
			if last := word(end + 1); strings.HasPrefix(f[last:], "!") {
				end = last
			}
		}
		name = f[start:end]
	}
	if !strings.HasPrefix(f[end:], "!") {
		return qualifier{}, at
	}
	q := qualifier{text: f[at : end+1], sheet: strings.ReplaceAll(name, "''", "'"), other: linked}
	end++
	if quoted {
		// Excel writes no quotes around what needs none.
		first, last, several := strings.Cut(name, ":")
		quoted = name != "" && !PlainName(first) || several && !PlainName(last)
	}
	if !linked {
		if !quoted {
			q.text = name + "!"
		}
		return q, end
	}
	// The number 0 is the workbook itself, whose names Excel writes so.
	n, err := intconv.Atoi(book)
	q.other = err != nil || n != 0
	switch {
	case err != nil:
		if inner, ok := strings.CutPrefix(book, "'"); ok {
			book = strings.TrimSuffix(inner, "'")
		}
		book = BookName(strings.ReplaceAll(book, "''", "'"))
	case n > 0 && n <= len(w.books):
		book = w.books[n-1]
	default:
		book = ""
	}
	if q.other {
		if book == "" {
			w.unnamed = true
			return q, end
		}
		quoted = quoted || strings.ContainsFunc(book, func(r rune) bool { return !nameRune(r) }) || name == "" && isDigit(rune(book[0]))
		if book = strings.ReplaceAll(book, "'", "''"); name != "" {
			book = "[" + book + "]"
		}
	}
	switch q.text = book + name; {
	case q.text == "":
	case quoted:
		q.text = "'" + q.text + "'!"
	default:
		q.text += "!"
	}
	return q, end
}

// shownWord returns word without the prefixes that mark a later function of
// Excel and a variable of LET or LAMBDA, whether it had that of a function and
// whether that of a variable or of a function given as an argument.
func shownWord(word string) (shown string, later, variable bool) {
	for again := true; again; {
		again = false
		for _, p := range []string{"_xlfn.", "_xlws.", "_xlpm.", "_xleta.", "_xlnm."} {
			if len(word) > len(p) && strings.EqualFold(word[:len(p)], p) {
				word, again = word[len(p):], true
				later, variable = later || p == "_xlfn.", variable || p == "_xlpm." || p == "_xleta."
			}
		}
	}
	return word, later, variable
}

// call writes the name of the function word, its qualifier before it in text,
// and opens its parenthesis. later and variable are what [shownWord] says of
// it.
func (w *formulaWriter) call(text, word string, later, variable bool) {
	top := &w.open[len(w.open)-1]
	fn := w.e.calledFunction(word)
	switch {
	case later && fn == "SINGLE":
		w.out = append(w.out, '@')
		w.open = append(w.open, openCall{fn: fn, takes: arrayTaken})
		return
	case later && fn == "ANCHORARRAY":
		w.open = append(w.open, openCall{fn: fn, takes: arrayTaken, end: "#"})
		return
	}
	w.start(top, false)
	w.out = append(append(w.out, text...), '(')
	c := openCall{fn: fn, end: ")", gives: givesSeveral[fn]}
	if !later && !variable && w.builtIn != nil {
		var known bool
		if known, c.ranges = w.builtIn(fn); !known {
			// A name whose formula is an error is what the file keeps for a
			// function it does not hold.
			f, named := w.e.definedName(w.sheet, word)
			c.ranges, c.gives = true, !named || strings.HasPrefix(f, "#")
		}
	}
	w.open = append(w.open, c)
	w.enter(&w.open[len(w.open)-1])
}

// sheetIndex is [formulaEval.sheetIndex] for a book whose formulas may name as
// many sheets as it has: it looks at each of them once.
func (w *formulaWriter) sheetIndex(name string) int {
	if w.sheets == nil {
		w.sheets = map[string]int{}
		if !w.e.mem.Take(int64(len(w.e.doc.Sheets)), 2*sharedValueCost, "names") {
			return -1 // the refusal stops the conversion
		}
		for i, sh := range w.e.doc.Sheets {
			if sh == nil {
				continue
			}
			folded := foldedName(sh.Name)
			if _, ok := w.sheets[folded]; !ok {
				w.sheets[folded] = i
			}
			w.sheets[sh.Name] = w.sheets[folded]
		}
	}
	if i, ok := w.sheets[name]; ok {
		return i
	}
	if i, ok := w.sheets[foldedName(name)]; ok {
		return i
	}
	return -1
}

// foldedName returns what the names that [strings.EqualFold] finds equal to
// name have in common.
func foldedName(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next // the first of those that fold to one another
			}
			r = next
		}
	}, name)
}

// severalCells reports a name of the sheet, that of the formula for "", that may
// stand for several values: a table, and any name but one whose formula is a
// cell or a constant.
func (w *formulaWriter) severalCells(sheet, word string) bool {
	if strings.EqualFold(word, "TRUE") || strings.EqualFold(word, "FALSE") {
		return false
	}
	k := nameKey{w.sheet, strings.ToLower(word)}
	if sheet != "" {
		k.sheet = w.sheetIndex(sheet)
	}
	if several, ok := w.several[k]; ok {
		return several
	}
	several := true
	// A longer formula than Excel holds is neither, and each sheet without such
	// a name of its own would read that of the book again.
	if f, ok := w.e.definedName(k.sheet, word); ok && len(f) <= MaxFormulaLen*utf8.UTFMax {
		several = !oneCell(strings.TrimPrefix(strings.TrimSpace(f), "="))
	}
	if w.e.mem.Take(1, sharedValueCost+int64(len(word)), "names") {
		if w.several == nil {
			w.several = map[nameKey]bool{}
		}
		w.several[k] = several
	}
	return several
}

// oneCell reports whether the formula f is a cell or a constant.
func oneCell(f string) bool {
	if f == "" || strings.EqualFold(f, "TRUE") || strings.EqualFold(f, "FALSE") {
		return true
	}
	if f[0] != '"' {
		f = f[strings.LastIndexByte(f, '!')+1:]
		if ref, end, ok := readReference(f, 0); ok {
			return !ref.area && end == len(f)
		}
		f = strings.TrimPrefix(f, "-")
	}
	if f == "" {
		return false
	}
	kind, end := nextToken(f, 0)
	return end == len(f) && (kind == stringToken || kind == numberToken || kind == errorToken)
}

// shownBrackets returns the brackets s of a structured reference as Excel shows
// them, "@" for the row of the formula and none for the whole of a table, and
// whether they name one cell.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: PayrollCalculator_TP10193213.xltx, saved by Excel, holds
//     VLOOKUP(H27,Table2[],3,FALSE) for the table that Excel shows as Table2.
func shownBrackets(s string) (string, bool) {
	if s == "[]" {
		return "", false
	}
	part, rest, listed := strings.Cut(strings.TrimPrefix(s, "["), "]")
	part = strings.TrimPrefix(part, "[")
	column, more := strings.CutPrefix(rest, ",")
	column = strings.TrimSuffix(strings.TrimLeft(column, " "), "]")
	// Brackets that nothing closes end with the text too.
	single := listed && more && strings.HasPrefix(column, "[") && strings.HasSuffix(column, "]") && bracketEnd(column, 0) == len(column)
	switch strings.ToLower(part) {
	case "#headers", "#totals":
		return s, single
	case "#this row":
	default:
		return s, strings.HasPrefix(part, "@") && !strings.Contains(rest, ":")
	}
	switch {
	case !more:
		return "[@]", false
	case single && !strings.ContainsFunc(column[1:len(column)-1], func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }):
		return "[@" + column[1:len(column)-1] + "]", true
	}
	return "[@" + column + "]", single
}

// placedFormula returns the formula f, as [formulaWriter.shown] gives it, as
// the cell at the row and the column of at shows it, "=" before it: its
// relative references moved by rows and columns, and the name of a table left
// out of what a cell of that table reads of its columns, tables holding them by
// name in lower case. It stays before a part of the table that is named,
// "Sales[#Totals]", and alone. The text stops once it holds more characters
// than a cell shows.
func placedFormula(f string, sheet int, at [2]int, rows, columns int, tables map[string]*Table) string {
	out := append(make([]byte, 0, min(len(f), excelShownText)+16), '=')
	for i, chars := 0, 1; i < len(f) && chars <= excelShownText; {
		start := len(out)
		kind, end := nextToken(f, i)
		ref, last, ok := reference{}, 0, false
		if kind == wordToken || kind == numberToken {
			ref, last, ok = readReference(f, i)
		}
		switch {
		case ok:
			out, end = ref.appendTo(out, rows, columns), last
		case kind == wordToken && namesColumns(f[end:]) && tables[strings.ToLower(f[i:end])].holds(sheet, at) && !strings.HasSuffix(f[:i], "!"):
		default:
			out = append(out, f[i:end]...)
		}
		i = end
		chars += utf8.RuneCount(out[start:])
	}
	return string(out)
}

// namesColumns reports whether f starts with the brackets of a structured
// reference that names columns alone, or the row of the formula.
func namesColumns(f string) bool {
	list, ok := strings.CutPrefix(f, "[")
	return ok && !strings.HasPrefix(strings.TrimPrefix(strings.TrimLeft(list, " "), "["), "#")
}

// holds reports whether the cell at of the sheet of index sheet is one of the
// table, which may be nil.
func (t *Table) holds(sheet int, at [2]int) bool {
	return t != nil && t.Sheet == sheet && inRange(t.Area, at)
}
