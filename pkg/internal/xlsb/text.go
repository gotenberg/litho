package xlsb

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// xstring returns the UTF-16 text b as an ST_Xstring (ECMA-376 Part 1,
// 22.9.2.19), which is how an .xlsx holds it: a character XML does not hold
// is _xHHHH_, and so is an underscore that would begin such an escape.
func xstring(b []byte) string {
	n, plain := 0, true
	eachChar(b, func(i int, c rune) {
		switch {
		case escaped(b, i, c):
			n, plain = n+escapeLen, false
		default:
			n += utf8.RuneLen(c)
			plain = plain && c < utf8.RuneSelf
		}
	})
	var s strings.Builder
	s.Grow(n)
	if plain {
		for i := 0; i+1 < len(b); i += 2 {
			s.WriteByte(b[i])
		}
		return s.String()
	}
	eachChar(b, func(i int, c rune) {
		if escaped(b, i, c) {
			s.WriteString("_x")
			for shift := 12; shift >= 0; shift -= 4 {
				s.WriteByte(hexDigits[c>>shift&0xF])
			}
			s.WriteByte('_')
			return
		}
		s.WriteRune(c)
	})
	return s.String()
}

const (
	hexDigits = "0123456789ABCDEF"
	// escapeLen is the length of an _xHHHH_.
	escapeLen = 7
)

// unit returns the code unit i of the UTF-16 text b, 0 past its end.
func unit(b []byte, i int) rune {
	if i > len(b)/2-1 {
		return 0
	}
	return rune(binary.LittleEndian.Uint16(b[2*i:]))
}

// eachChar calls f with each character of the UTF-16 text b and the index of
// its first code unit, a surrogate without its pair as itself.
func eachChar(b []byte, f func(i int, c rune)) {
	for i := 0; i < len(b)/2; i++ {
		c := unit(b, i)
		at := i
		if utf16.IsSurrogate(c) {
			if pair := utf16.DecodeRune(c, unit(b, i+1)); pair != utf8.RuneError {
				c = pair
				i++
			}
		}
		f(at, c)
	}
}

// escaped reports whether the character c, at code unit i of b, is written as
// an escape: XML 1.0, 2.2 holds no control character but the tab and the line
// feed, a carriage return reads as a line feed (2.11), and it holds no
// surrogate and neither U+FFFE nor U+FFFF.
func escaped(b []byte, i int, c rune) bool {
	switch {
	case c == '_':
		if unit(b, i+1) != 'x' || unit(b, i+escapeLen-1) != '_' {
			return false
		}
		for k := i + 2; k < i+escapeLen-1; k++ {
			if !hexDigit(unit(b, k)) {
				return false
			}
		}
		return true
	case c < ' ':
		return c != '\t' && c != '\n'
	}
	return c >= 0xD800 && c < 0xE000 || c == 0xFFFE || c == 0xFFFF
}

// hexDigit reports whether c is a hexadecimal digit.
func hexDigit(c rune) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f'
}
