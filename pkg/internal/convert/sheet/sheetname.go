package sheet

import (
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// PlainName reports whether a formula names a sheet without quotes, as Excel
// writes it: a name of letters, digits, underscores and periods that does not
// begin with a digit or a period, and that is no cell, by either way of
// naming one, and no boolean (ECMA-376 Part 1, 18.17.2.3).
func PlainName(name string) bool {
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
	last := ColumnName(maxColumns - 1)
	return err == nil && row > 0 && row <= maxRows && letters != "" && strings.Trim(number, digits) == "" &&
		(len(letters) < len(last) || len(letters) == len(last) && letters <= last)
}

// digits are those of a row or a column by its number.
const digits = "0123456789"
