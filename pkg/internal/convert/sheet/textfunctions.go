package sheet

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
)

// textFunctionOf returns the text function fn names, one without compute for
// another name.
func textFunctionOf(fn string) function {
	// of is a function of one text.
	of := func(compute func(s string) string) function {
		return function{1, 1, func(a *arguments) fval { return a.result(compute(a.text(0))) }}
	}
	switch fn {
	case "LEN":
		return function{1, 1, func(a *arguments) fval { return numberValue(float64(len(a.e.chars(a.text(0))))) }}
	case "LEFT", "RIGHT":
		return function{1, 2, func(a *arguments) fval {
			s, n := a.e.chars(a.text(0)), a.whole(1, 1)
			if n < 0 {
				return a.fail(errValue)
			}
			k := int(min(n, float64(len(s)))) // fits int: at most the length
			if fn == "LEFT" {
				return a.result(joinChars(s[:k]))
			}
			return a.result(joinChars(s[len(s)-k:]))
		}}
	case "MID":
		return function{3, 3, func(a *arguments) fval {
			from, to, ok := a.part()
			if !ok {
				return a.fail(errValue)
			}
			return a.result(joinChars(a.e.chars(a.text(0))[from:to]))
		}}
	case "REPLACE":
		return function{4, 4, func(a *arguments) fval {
			from, to, ok := a.part()
			if !ok {
				return a.fail(errValue)
			}
			s := a.e.chars(a.text(0))
			return a.result(joinChars(s[:from]) + a.text(3) + joinChars(s[to:]))
		}}
	case "LOWER":
		return of(strings.ToLower)
	case "UPPER":
		return of(strings.ToUpper)
	case "PROPER":
		return of(proper)
	case "TRIM":
		return of(func(s string) string {
			// The space alone counts: a no-break one stays.
			return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' }), " ")
		})
	case "CLEAN":
		return of(func(s string) string {
			return strings.Map(func(r rune) rune {
				if r < ' ' {
					return -1
				}
				return r
			}, s)
		})
	case "T":
		return function{1, 1, func(a *arguments) fval {
			if v := a.value(0); v.Kind == Text {
				return a.result(v.Text)
			}
			return a.result("")
		}}
	case "CONCATENATE":
		return function{1, -1, func(a *arguments) fval {
			parts := make([]string, len(a.list))
			for i := range a.list {
				parts[i] = a.text(i)
			}
			return a.join(parts, "")
		}}
	case "EXACT":
		return function{2, 2, func(a *arguments) fval { return boolValue(a.text(0) == a.text(1)) }}
	case "FIND", "SEARCH":
		return function{2, 3, func(a *arguments) fval { return a.find(fn == "SEARCH") }}
	case "SUBSTITUTE":
		return function{3, 4, (*arguments).substitute}
	case "REPT":
		return function{2, 2, func(a *arguments) fval {
			s, n := a.text(0), a.whole(1, 0)
			if n < 0 || n > maxCellText && s != "" || n*float64(len(a.e.chars(s))) > maxCellText {
				return a.fail(errValue)
			}
			if s == "" {
				return a.result("")
			}
			return a.result(strings.Repeat(s, int(n))) // fits int: at most maxCellText
		}}
	case "CHAR", "UNICHAR":
		return function{1, 1, func(a *arguments) fval {
			n := a.whole(0, 0)
			if n < 1 || fn == "CHAR" && n > 255 || n > unicode.MaxRune || n >= 0xD800 && n < 0xE000 {
				return a.fail(errValue)
			}
			if fn == "CHAR" {
				return a.result(string(charmap.Windows1252.DecodeByte(byte(n)))) // fits byte: checked above
			}
			if c := rune(n); c&0xFFFE == 0xFFFE || c >= 0xFDD0 && c <= 0xFDEF { // fits rune: checked above
				// A noncharacter (Unicode, 23.7) prints nothing: Calc
				// stores an empty text for it, which stays.
				a.refused = true
				return a.fail(errValue)
			}
			return a.result(string(rune(n))) // fits rune: checked above
		}}
	case "CODE", "UNICODE":
		return function{1, 1, func(a *arguments) fval {
			r, size := utf8.DecodeRuneInString(a.text(0))
			if size == 0 {
				return a.fail(errValue)
			}
			if fn == "UNICODE" {
				return numberValue(float64(r))
			}
			b, ok := charmap.Windows1252.EncodeRune(r)
			if !ok {
				b = '?'
			}
			return numberValue(float64(b))
		}}
	case "VALUE":
		return function{1, 1, func(a *arguments) fval {
			if v := a.value(0); v.Kind == Text {
				if strings.ContainsAny(v.Text, ".,$") && a.stored() {
					// Which one is the decimal separator depends on the
					// language of the user.
					a.refused = true
				}
				if n, ok := typedAmount(v.Text); ok {
					return numberValue(n)
				}
				if !a.e.doc.ExcelRules && !strings.ContainsAny(v.Text, "0123456789") {
					return a.fail(errValue)
				}
			}
			return numberValue(a.number(0, 0))
		}}
	case "TEXT":
		return function{2, 2, func(a *arguments) fval {
			v, code := a.value(0), a.text(1)
			if strings.Trim(code, `0#?% hmsHMS:-/"`) != "" && a.stored() {
				// The letters and the separators of a format are those of the
				// language of the user: "TT.MM.JJJJ", "#.##0,00".
				a.refused = true
			}
			return a.formatted(v, code)
		}}
	case "FIXED", "DOLLAR":
		return function{1, 3, func(a *arguments) fval {
			// So are the separators and the currency of the result.
			a.refused = a.stored()
			return a.fixed(fn == "DOLLAR")
		}}
	case "ADDRESS":
		return function{2, 5, (*arguments).address}
	}
	return function{}
}

// result returns s as the value of a formula, an error past what a cell holds.
func (a *arguments) result(s string) fval {
	if len(s) > maxCellText && len(utf16.Encode([]rune(s))) > maxCellText {
		return errorValue(errValue)
	}
	return fval{v: Value{Kind: Text, Text: s}}
}

// join returns parts with sep between them, an error past what a cell holds.
func (a *arguments) join(parts []string, sep string) fval {
	n := 0
	for i, s := range parts {
		if n += len(s); i > 0 {
			n += len(sep)
		}
	}
	if n > 4*maxCellText {
		// No character takes more than four bytes.
		return errorValue(errValue)
	}
	return a.result(strings.Join(parts, sep))
}

// text returns the text of v, as "&" and the text functions read it: a
// boolean is a number to Calc.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes a1 for "a"&TRUE and
//     a0.0000000001 for "a"&0.0000000001, and a1E+020 for "a"&1E+20.
func (e *formulaEval) text(v Value) string {
	switch {
	case (v.Kind == Bool || v.Kind == Number) && !e.doc.ExcelRules:
		if x := math.Abs(v.Number); x < 1 && x >= 1e-15 {
			return strconv.FormatFloat(excelDigits(v.Number), 'f', -1, 64)
		}
		return numfmt.General.Apply(numfmt.Value{Kind: numfmt.Number, Number: v.Number}).Text
	case v.Kind == Number:
		return excelNumber(v.Number)
	}
	return textOfValue(v)
}

// excelNumber returns x as Excel writes a number in full, with a ".": its 15
// digits, in an exponent from 1E+21 on and below 1E-19.
func excelNumber(x float64) string {
	if a := math.Abs(x); a != 0 && a < 1e21 && a >= 1e-19 {
		return strconv.FormatFloat(excelDigits(x), 'f', -1, 64)
	}
	return strings.ToUpper(textOfValue(Value{Kind: Number, Number: x}))
}

// chars returns the characters of s as the text functions count them: Excel
// counts one past U+FFFF as two, its UTF-16 surrogates.
func (e *formulaEval) chars(s string) []rune {
	if !e.doc.ExcelRules {
		return []rune(s)
	}
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if hi, lo := utf16.EncodeRune(r); hi != unicode.ReplacementChar {
			out = append(out, hi, lo)
			continue
		}
		out = append(out, r)
	}
	return out
}

// joinChars returns the text of the characters of [formulaEval.chars].
func joinChars(chars []rune) string {
	var b strings.Builder
	for i := 0; i < len(chars); i++ {
		r := chars[i]
		if utf16.IsSurrogate(r) && i+1 < len(chars) {
			if whole := utf16.DecodeRune(r, chars[i+1]); whole != unicode.ReplacementChar {
				r = whole
				i++
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// part returns the characters of the first argument that the second and the
// third name, by the place of the first from 1 and their number.
func (a *arguments) part() (from, to int, ok bool) {
	start, n := a.whole(1, 1), a.whole(2, 0)
	if start < 1 || n < 0 {
		return 0, 0, false
	}
	size := float64(len(a.e.chars(a.text(0))))
	start = min(start-1, size)
	return int(start), int(min(start+n, size)), true // fit int: at most the length
}

// proper returns s with its words in capitals: the letter after any other
// character is one, "It'S" too.
func proper(s string) string {
	letter := false
	return strings.Map(func(r rune) rune {
		first := !letter
		if letter = unicode.IsLetter(r); first {
			return unicode.ToTitle(r)
		}
		return unicode.ToLower(r)
	}, s)
}

// find computes FIND, or SEARCH when pattern is set, which matches capitals with
// small letters and takes wildcards: the place of the first argument in the
// second, from the place the third gives.
func (a *arguments) find(pattern bool) fval {
	what, in, start := a.text(0), a.e.chars(a.text(1)), a.whole(2, 1)
	if start < 1 || start > float64(len(in)+1) {
		return a.fail(errValue)
	}
	from := int(start) // fits int: at most the length and 1
	rest := joinChars(in[from-1:])
	if pattern {
		if a.e.special(what) {
			if !a.e.doc.ExcelRules {
				a.refused = true
				return fval{}
			}
			return a.findPattern([]rune(strings.ToLower(what)), rest, from)
		}
		what, rest = strings.Map(unicode.ToLower, what), strings.Map(unicode.ToLower, rest)
	}
	at := strings.Index(rest, what)
	if at < 0 || what == "" && !a.e.doc.ExcelRules {
		return errorValue(errValue)
	}
	return numberValue(float64(from + len(a.e.chars(rest[:at]))))
}

// findPattern returns the place, rest being the text from the place from, of
// the first part of rest that pattern matches.
func (a *arguments) findPattern(pattern []rune, rest string, from int) fval {
	pattern = append(pattern, '*')
	// head is the pattern to its first "*".
	head := pattern
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '~' {
			i++
		} else if pattern[i] == '*' {
			head = pattern[:i+1]
			break
		}
	}
	in := []rune(rest)
	lower := make([]rune, len(in))
	for i, r := range in {
		lower[i] = unicode.ToLower(r)
	}
	for i, r := range in {
		if a.e.matches(lower[i:], head) {
			if len(head) == len(pattern) || a.e.matches(lower[i:], pattern) {
				return numberValue(float64(from))
			}
			if a.e.err == nil {
				// What does not match after the "*" here does not after a
				// later place, whose text is a part of this one's.
				break
			}
		}
		if a.e.err != nil {
			a.refused = true
			return fval{}
		}
		from += len(a.e.chars(string(r)))
	}
	return errorValue(errValue)
}

// special reports whether the application may read s as a pattern: Excel has
// its three wildcards, and a document of Calc may take regular expressions.
func (e *formulaEval) special(s string) bool {
	if e.doc.ExcelRules {
		return strings.ContainsAny(s, "*?~")
	}
	return strings.ContainsAny(s, calcPattern)
}

// calcPattern are the characters of the wildcards and of the regular
// expressions of Calc.
const calcPattern = `*?~.^$[](){}|+\`

// substitute computes SUBSTITUTE: every occurrence of a text replaced, or the
// one whose number the fourth argument gives.
func (a *arguments) substitute() fval {
	s, old, with, nth := a.text(0), a.text(1), a.text(2), a.whole(3, 0)
	if len(a.list) > 3 && nth < 1 {
		return a.fail(errValue)
	}
	if old == "" {
		return a.result(s)
	}
	if nth == 0 {
		if n := strings.Count(s, old); n > 0 && len(with) > 4*maxCellText/n {
			return errorValue(errValue)
		}
		return a.result(strings.ReplaceAll(s, old, with))
	}
	for at := 0; ; nth-- {
		i := strings.Index(s[at:], old)
		if i < 0 {
			return a.result(s)
		}
		if at += i; nth == 1 {
			return a.result(s[:at] + with + s[at+len(old):])
		}
		at += len(old)
	}
}

// typedAmount returns the number a text of digits types with the group
// separators, the dollar sign, the parentheses or the percent sign of English.
func typedAmount(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	scale := 1.0
	if in, ok := strings.CutPrefix(s, "("); ok {
		if s, ok = strings.CutSuffix(in, ")"); !ok {
			return 0, false
		}
		scale = -1
	}
	if in, ok := strings.CutPrefix(s, "-"); ok && scale > 0 {
		s, scale = in, -1
	}
	s = strings.TrimPrefix(s, "$")
	if in, ok := strings.CutSuffix(s, "%"); ok {
		s = in
		scale /= 100
	}
	before, _, _ := strings.Cut(s, ".")
	groups := strings.Split(before, ",")
	for i, g := range groups {
		if len(groups) > 1 && (i > 0 && len(g) != 3 || i == 0 && (g == "" || len(g) > 3)) {
			return 0, false
		}
	}
	if strings.Trim(s, "0123456789,.") != "" || strings.Contains(s[len(before):], ",") {
		return 0, false
	}
	n, ok := typedNumber(strings.ReplaceAll(s, ",", ""))
	return excelDigits(n * scale), ok
}

// formatted returns v as the number format code writes it (TEXT).
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 1,234,567.89 for
//     TEXT(1234567.891,"#,##0.00"), 5.00 for TEXT("5","0.00"), abc for
//     TEXT("abc","0.00") and an empty text for TEXT(3,"").
func (a *arguments) formatted(v Value, code string) fval {
	if v.Kind == Text {
		if n, ok := typedNumber(v.Text); ok {
			v = Value{Kind: Number, Number: n}
		} else if strings.ContainsAny(v.Text, "0123456789") {
			// It may be a date or a price ([arguments.number]).
			a.refused = true
		}
	}
	if v.Kind == Empty {
		v = Value{Kind: Number}
	}
	switch {
	case code == "" && v.Kind == Text:
		return a.result(v.Text)
	case code == "":
		return a.result("")
	case v.Kind == Bool && a.e.doc.ExcelRules, v.Kind == Number && !a.e.doc.ExcelRules && strings.EqualFold(code, "General"):
		return a.result(a.e.text(v))
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		a.refused = true
		return fval{}
	}
	if a.e.doc.ExcelRules {
		f = f.Excel()
		if a.e.doc.Date1904 {
			f = f.SignedDates()
		}
	}
	f = f.WithLocale(a.e.locale)
	if v.Kind == Text && f.TextBytes(v.Text) > 4*maxCellText+MaxFormulaLen {
		// No character takes more than four bytes, and the count is over by two
		// a character of the code at most: the text is past what a cell holds.
		return errorValue(errValue)
	}
	r := f.Apply(numValue(v))
	if r.Fill == '#' {
		// A date before the first one.
		return errorValue(errValue)
	}
	return a.result(strings.ReplaceAll(r.Text, "\u2007", " "))
}

// fixed computes FIXED, or DOLLAR when dollar is set: a number written with
// the decimals of the second argument.
func (a *arguments) fixed(dollar bool) fval {
	x, places := a.number(0, 0), a.whole(1, 2)
	if len(a.list) > 2 && dollar {
		a.refused = true
	}
	if places > 127 {
		return a.fail(errValue)
	}
	code := "#,##0"
	if a.truth(2, false) {
		code = "0"
	}
	if places > 0 {
		code += "." + strings.Repeat("0", int(places)) // fits int: at most 127
	}
	if x = excelRound(x, detmath.Pow(10, max(places, -400))); dollar {
		if code = "$" + code; a.e.doc.ExcelRules {
			code += ";(" + code + ")"
		} else {
			code += ";-" + code
		}
	}
	return a.formatted(Value{Kind: Number, Number: x}, code)
}

// address computes ADDRESS: the reference to the row and the column its first
// two arguments number.
func (a *arguments) address() fval {
	row, column, kind, letters := a.whole(0, 0), a.whole(1, 0), 1.0, true
	if a.given(2) {
		kind = a.whole(2, 1)
	}
	if a.given(3) {
		letters = a.truth(3, true)
	}
	if row < 1 || row > maxRows || column < 1 || column > maxColumns || kind < 1 || kind > 4 {
		return a.fail(errValue)
	}
	fixedRow, fixedColumn := kind == 1 || kind == 2, kind == 1 || kind == 3
	r, c := strconv.Itoa(int(row)), int(column) // fit int: within the sheet
	var ref string
	if !letters {
		ref = "R" + map[bool]string{true: r, false: "[" + r + "]"}[fixedRow] + "C" + map[bool]string{true: strconv.Itoa(c), false: "[" + strconv.Itoa(c) + "]"}[fixedColumn]
	} else {
		dollar := map[bool]string{true: "$"}
		ref = dollar[fixedColumn] + ColumnName(c-1) + dollar[fixedRow] + r
	}
	if len(a.list) < 5 {
		return a.result(ref)
	}
	name := a.text(4)
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' }) {
		name = "'" + strings.ReplaceAll(name, "'", "''") + "'"
	}
	if a.e.doc.ExcelRules || !letters {
		return a.result(name + "!" + ref)
	}
	return a.result(name + "." + ref)
}
