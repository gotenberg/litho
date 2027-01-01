package xlsb

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestFunctions checks the table against the text of the specification
// ([MS-XLSB] 2.5.98.10), whose grammars say how many arguments a function
// takes: a fixed number where none is optional or repeated.
func TestFunctions(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/ftab.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]function{}
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		number, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		name, grammar, ok := strings.Cut(rest, " ")
		n, err := strconv.ParseUint(number, 16, 16)
		if err != nil || !ok || want[int(n)].name != "" {
			t.Fatalf("the line %q", line)
		}
		arguments := len(strings.Fields(strings.ReplaceAll(grammar, "(ref / val)", "any")))
		switch {
		case grammar == "none":
			arguments = 0
		case strings.ContainsAny(grammar, "[*"):
			arguments = variable
		}
		want[int(n)] = function{name, int8(arguments)} //nolint:gosec // a few arguments
	}
	if len(want) < 470 {
		t.Fatalf("%d functions", len(want))
	}
	// The rules of these two are those of another function, and the last is
	// missing from the table: the workbooks functions.go names tell.
	want[0x0075], want[0x00D3], want[0x01D4] = function{"EXACT", 2}, function{"LENB", 1}, function{"CONVERT", 3}
	for n := range len(functions) + 1<<10 {
		got, ok := functionAt(uint16(n)) //nolint:gosec // a small number
		if w := want[n]; got != w || ok != (w.name != "") {
			t.Errorf("function %#04x is %v %v, want %v", n, got, ok, w)
		}
	}
}

// TestHasFunction checks which names are those of Excel's own functions, and of
// the Analysis ToolPak.
func TestHasFunction(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][2]bool{
		"SUM": {true, false}, "CONVERT": {true, true}, "HEX2BIN": {true, true}, "EDATE": {true, true}, "WORKDAY.INTL": {true, true}, "NETWORKDAYS.INTL": {true, true},
		"ISO.CEILING": {true, false}, "CUBERANKEDMEMBER": {true, false}, "IFERROR": {true, false}, "MYUDF": {}, "XLOOKUP": {}, "sum": {},
	} {
		if has, toolPak := HasFunction(name); has != want[0] || toolPak != want[1] {
			t.Errorf("%s is a function of Excel: %v, and of the Analysis ToolPak: %v, want %v", name, has, toolPak, want)
		}
	}
}
