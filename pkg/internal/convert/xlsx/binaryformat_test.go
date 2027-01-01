package xlsx_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/xlsx"
)

// TestConvert_BinaryFormulaWithoutText checks that an .xlsb whose formula has
// no text says so of each rule and each sparkline that needs it, as the .xlsx
// of its trees does: nothing is left off a page without a word.
func TestConvert_BinaryFormulaWithoutText(t *testing.T) {
	t.Parallel()
	const (
		// formula is one that tokens stand for, and unknown is no token.
		formula     = "12345"
		tokens      = "\x1E\x39\x30"
		unknown     = "\xFF\x39\x30"
		excel2007   = `<conditionalFormatting sqref="A1:A3">%s</conditionalFormatting>`
		excel2010   = `<extLst><ext xmlns:x14="` + nsExcel2010 + `" xmlns:xm="http://schemas.microsoft.com/office/excel/2006/main" uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}"><x14:conditionalFormattings><x14:conditionalFormatting>%s<xm:sqref>A1:A3</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>`
		scaleColors = `<color rgb="FFFF0000"/><color rgb="FF00FF00"/>`
		rule        = "1 conditional formatting rules are not applied"
	)
	fonts := xlsx.FontDir(t)
	for _, tc := range []struct{ name, place, body, want string }{
		{"a comparison", excel2007, `<cfRule type="cellIs" priority="1" operator="greaterThan"><formula>` + formula + `</formula></cfRule>`, rule},
		{"a comparison with two values", excel2007, `<cfRule type="cellIs" priority="1" operator="between"><formula>1</formula><formula>` + formula + `</formula></cfRule>`, rule},
		{"an expression", excel2007, `<cfRule type="expression" priority="1"><formula>` + formula + `</formula></cfRule>`, rule},
		{"a color scale", excel2007, `<cfRule type="colorScale" priority="1"><colorScale><cfvo type="min"/><cfvo type="formula" val="` + formula + `"/>` + scaleColors + `</colorScale></cfRule>`, rule},
		{"a data bar", excel2007, `<cfRule type="dataBar" priority="1"><dataBar><cfvo type="min"/><cfvo type="formula" val="` + formula + `"/><color rgb="FFFF0000"/></dataBar></cfRule>`, rule},
		{"an icon set", excel2007, `<cfRule type="iconSet" priority="1"><iconSet iconSet="3Arrows"><cfvo type="percent" val="0"/><cfvo type="percent" val="33"/><cfvo type="formula" val="` + formula + `"/></iconSet></cfRule>`, rule},
		{"a comparison of 2010", excel2010, `<x14:cfRule type="cellIs" priority="1" operator="greaterThan"><xm:f>` + formula + `</xm:f></x14:cfRule>`, rule},
		{"an expression of 2010", excel2010, `<x14:cfRule type="expression" priority="1"><xm:f>` + formula + `</xm:f></x14:cfRule>`, rule},
		{"a color scale of 2010", excel2010, `<x14:cfRule type="colorScale" priority="1"><x14:colorScale><x14:cfvo type="min"/><x14:cfvo type="formula"><xm:f>` + formula + `</xm:f></x14:cfvo><x14:color rgb="FFFF0000"/><x14:color rgb="FF00FF00"/></x14:colorScale></x14:cfRule>`, rule},
		{"a data bar of 2010", excel2010, `<x14:cfRule type="dataBar" priority="1"><x14:dataBar axisPosition="none"><x14:cfvo type="min"/><x14:cfvo type="formula"><xm:f>` + formula + `</xm:f></x14:cfvo><x14:fillColor rgb="FFFF0000"/></x14:dataBar></x14:cfRule>`, rule},
		{"an icon set of 2010", excel2010, `<x14:cfRule type="iconSet" priority="1"><x14:iconSet iconSet="3Stars"><x14:cfvo type="percent"><xm:f>0</xm:f></x14:cfvo><x14:cfvo type="percent"><xm:f>33</xm:f></x14:cfvo><x14:cfvo type="formula"><xm:f>` + formula + `</xm:f></x14:cfvo></x14:iconSet></x14:cfRule>`, rule},
		{"a sparkline", `<extLst><ext xmlns:x14="` + nsExcel2010 + `" xmlns:xm="http://schemas.microsoft.com/office/excel/2006/main" uri="{05C60535-1F16-4fd2-B633-F4F36F0B64E0}"><x14:sparklineGroups><x14:sparklineGroup><x14:sparklines>%s</x14:sparklines></x14:sparklineGroup></x14:sparklineGroups></ext></extLst>`,
			`<x14:sparkline><xm:f>` + formula + `</xm:f><xm:sqref>B1</xm:sqref></x14:sparkline>`, "1 sparklines are left out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := readParts(t, "../../../../test/integration/corpus/litho/xlsx/parts/rich_text")
			for name := range files {
				if strings.HasSuffix(name, "worksheets/sheet1.xml") {
					files[name] = []byte(`<worksheet xmlns="` + nsWorkbook + `"><sheetData><row r="1"><c r="A1"><v>1</v></c></row><row r="2"><c r="A2"><v>2</v></c></row><row r="3"><c r="A3"><v>3</v></c></row></sheetData>` + strings.Replace(tc.place, "%s", tc.body, 1) + `</worksheet>`)
				}
			}
			twin, err := newBinaryTwin(files)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for name, part := range twin.binary {
				if strings.HasSuffix(name, "worksheets/sheet1.bin") {
					n = bytes.Count(part, []byte(tokens))
					twin.binary[name] = bytes.ReplaceAll(part, []byte(tokens), []byte(unknown))
				}
			}
			if n != 1 {
				t.Fatalf("the sheet holds the formula %d times (%v)", n, twin.left)
			}
			if _, says := convertBook(t, packFiles(t, twin.binary), fonts); !strings.Contains(says, tc.want) {
				t.Errorf("says %q, want %q", says, tc.want)
			}
			if diff := sameDerived(t, twin.binary, fonts); diff != "" {
				t.Error(diff)
			}
		})
	}
}
