package xlsx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
)

// TestRead_CellsLostAreWarnedOf checks the cells whose value or place the
// sheet cannot hold: each is warned of, and one whose value is no number
// prints empty.
func TestRead_CellsLostAreWarnedOf(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		cells string
		want  string
		text  string
	}{
		"string past the table":  {`<row r="1"><c r="A1" t="s"><v>5</v></c></row>`, "a cell whose text the shared strings lack prints empty", ""},
		"number of letters":      {`<row r="1"><c r="A1"><v>12,5 EUR</v></c></row>`, "is marked as prints empty", ""},
		"date of no date":        {`<row r="1"><c r="A1" t="d"><v>soon</v></c></row>`, "is marked as prints empty", ""},
		"row past the last":      {`<row r="1048577"><c><v>1</v></c></row>`, "past row 1048576 or column XFD", ""},
		"column past the last":   {`<row r="1"><c r="XFE1"><v>1</v></c></row>`, "past row 1048576 or column XFD", ""},
		"cell listed twice":      {`<row r="1"><c r="A1" t="str"><v>one</v></c><c r="A1" t="str"><v>two</v></c></row>`, "lists twice", "one"},
		"formula past the limit": {`<row r="1"><c r="A1"><f>1` + strings.Repeat("+1", sheet.MaxFormulaLen) + `</f></c></row>`, "a formula of more than 8192 characters is not computed", ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc, warnings := readBytes(t, oneSheet(t, `<sheetData>`+tc.cells+`</sheetData>`))
			if !hasWarning(warnings, tc.want) {
				t.Errorf("warnings %v, want %q", warnings, tc.want)
			}
			if c, _ := cellAt(doc.Sheets[0], 0, 0); c.Value.Text != tc.text || tc.text == "" && c.Value.Kind != sheet.Empty {
				t.Errorf("cell %+v, want the text %q", c.Value, tc.text)
			}
		})
	}
	_, warnings := readBytes(t, oneSheet(t, `<sheetData><row r="1"><c r="A1"><v> 1.5 </v></c><c r="B1"><v/></c><c r="XFD1"><v>2</v></c></row></sheetData>`))
	if len(warnings) != 0 {
		t.Errorf("warnings %v for cells a sheet holds, want none", warnings)
	}
}

// TestRead_LongNumberFormat checks that a number format past the longest
// one read shows General, with a warning, and not the start of its code.
func TestRead_LongNumberFormat(t *testing.T) {
	t.Parallel()
	styles := `<numFmts><numFmt numFmtId="200" formatCode="` + strings.Repeat("é", maxFormatCode/2) + `0.0"/></numFmts>` +
		strings.Replace(minimalStyles, `<cellXfs><xf numFmtId="0"`, `<cellXfs><xf numFmtId="200"`, 1)
	doc, warnings := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: `<sheetData><row r="1"><c r="A1" s="0"><v>1</v></c></row></sheetData>`}}, styles, "", "", nil)))
	if c, _ := cellAt(doc.Sheets[0], 0, 0); c.Style == nil || c.Style.Format != "General" || !hasWarning(warnings, "a number format of more than 1024 bytes") {
		t.Errorf("style %+v, warnings %v, want General and a warning", c.Style, warnings)
	}
}
