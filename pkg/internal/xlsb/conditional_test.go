package xlsb

import (
	"bytes"
	"context"
	"math"
	"testing"
)

// rangesOf returns an UncheckedSqRfX of areas, each its two rows then its two
// columns.
func rangesOf(areas ...[4]uint32) []byte {
	out := le(uint32(len(areas))) //nolint:gosec // test data
	for _, a := range areas {
		out = append(out, le(a)...)
	}
	return out
}

// formatOf begins a conditional format of areas.
func formatOf(areas ...[4]uint32) []byte {
	return record(brtBeginConditionalFormatting, uint32(1), uint32(0), rangesOf(areas...))
}

// ruleHead are the fields the two forms of a rule have alike, whose formulas
// are those with a size.
func ruleHead(kind, condition, format uint32, priority int32, param uint32, flags uint16, sizes ...uint32) []byte {
	return le(kind, condition, format, priority, param, uint64(0), flags, append(sizes, 0, 0, 0)[:3])
}

// noText is a string that is none.
const noText = uint32(math.MaxUint32)

// extensionOf returns the records of a group for a newer Excel.
func extensionOf(records ...[]byte) []byte {
	return slicesConcat(record(brtFRTBegin, uint32(0)), slicesConcat(records...), record(brtFRTEnd))
}

// ofFormat returns the header of a record of an extension with ranges and
// formulas.
func ofFormat(ranges []byte, formulas ...[]byte) []byte {
	flags := uint32(0)
	var out []byte
	if ranges != nil {
		flags |= 1 << 1
		out = le(uint32(1), uint32(2), ranges)
	}
	if len(formulas) > 0 {
		flags |= 1 << 2
		out = append(out, le(uint32(len(formulas)))...) //nolint:gosec // test data
		for _, f := range formulas {
			out = append(out, le(uint32(2), uint32(len(f)), uint32(0), f)...) //nolint:gosec // test data
		}
	}
	return append(le(flags), out...)
}

var (
	red = []byte{5, 255, 0, 0, 255, 0, 0, 255}
	// guidBytes is {00112233-4455-6677-8899-AABBCCDDEEFF}.
	guidBytes = []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
)

// TestSheet_ConditionalFormats reads the conditional formats of Excel 2007
// ([MS-XLSB] 2.4.23 to 2.4.34).
func TestSheet_ConditionalFormats(t *testing.T) {
	t.Parallel()
	one := formatOf([4]uint32{1, 1, 2, 2})
	endRule, end := record(brtEndCFRule), record(brtEndConditionalFormatting)
	rule := func(fields ...any) []byte { return slicesConcat(record(brtBeginCFRule, fields...), endRule) }
	value := func(kind uint32, v float64, above, size uint32, more ...any) []byte {
		return record(brtCFVO, kind, v, uint32(1), above, size, le(more...))
	}
	theme := record(brtColor, []byte{3 << 1, 4, 0, 0, 0, 0, 0, 0})
	// The rules of a scale, a bar and a set of icons, with what they hold.
	scale := func(more ...[]byte) []byte {
		return slicesConcat(record(brtBeginCFRule, ruleHead(3, 2, 5, 1, 0, 0), noText), record(brtBeginColorScale), slicesConcat(more...), record(brtEndColorScale), endRule)
	}
	bar := func(shortest, longest, shown uint8, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginCFRule, ruleHead(4, 3, 5, 1, 0, 0), noText), record(brtBeginDatabar, shortest, longest, shown), slicesConcat(more...), record(brtEndDatabar), endRule)
	}
	icons := func(set uint32, more ...[]byte) []byte {
		return slicesConcat(record(brtBeginCFRule, ruleHead(6, 4, 5, 1, 0, 0), noText), record(brtBeginIconSet, set, uint16(0)), slicesConcat(more...), record(brtEndIconSet), endRule)
	}
	const unread = `<conditionalFormatting sqref="A1"><cfRule type="expression" priority="1"/></conditionalFormatting>`
	low, high := value(2, 0, 1, 0), value(3, 0, 1, 0)
	var cases []partCase
	for _, tc := range []struct {
		name    string
		records []byte
		want    string
	}{
		{
			"a comparison whose references count from the first cell",
			// The cell above and to the left, and one written as it is.
			rule(ruleHead(1, 0, 3, 7, 1, 1<<1, 7, 7), noText, parsedFormula(toks(0x4C, le(uint32(1<<20-1), uint16(rel|0x3FFF))), nil), parsedFormula(ref(4, 1), nil)),
			`<cfRule type="cellIs" priority="7" stopIfTrue="1" operator="between" dxfId="3"><formula>B1</formula><formula>$B$5</formula></cfRule>`,
		},
		{
			"an expression",
			rule(ruleHead(2, 1, noFormat, 1, 0, 0, 3), noText, parsedFormula(num(1), nil)),
			`<cfRule type="expression" priority="1"><formula>1</formula></cfRule>`,
		},
		{
			"a formula without a text",
			rule(ruleHead(1, 0, 0, 1, 1, 0, 3, 5), noText, parsedFormula(num(1), nil), parsedFormula(toks(0x01, le(uint32(0))), nil)),
			`<cfRule type="cellIs" priority="1" operator="between" dxfId="0"/>`,
		},
		{"text", rule(ruleHead(2, 8, 0, 1, 1, 0, 3), "ab", parsedFormula(num(1), nil)), `<cfRule type="notContainsText" priority="1" operator="notContains" text="ab" dxfId="0"><formula>1</formula></cfRule>`},
		{"the end of a text", rule(ruleHead(2, 8, 0, 1, 3, 0), "b"), `<cfRule type="endsWith" priority="1" operator="endsWith" text="b" dxfId="0"/>`},
		{"blanks", rule(ruleHead(2, 9, 0, 1, 0, 0), noText), `<cfRule type="containsBlanks" priority="1" dxfId="0"/>`},
		{"no blanks", rule(ruleHead(2, 10, 0, 1, 0, 0), noText), `<cfRule type="notContainsBlanks" priority="1" dxfId="0"/>`},
		{"errors", rule(ruleHead(2, 11, 0, 1, 0, 0), noText), `<cfRule type="containsErrors" priority="1" dxfId="0"/>`},
		{"no errors", rule(ruleHead(2, 12, 0, 1, 0, 0), noText), `<cfRule type="notContainsErrors" priority="1" dxfId="0"/>`},
		{"unique values", rule(ruleHead(2, 7, 0, 1, 0, 0), noText), `<cfRule type="uniqueValues" priority="1" dxfId="0"/>`},
		{"duplicates", rule(ruleHead(2, 27, 0, 1, 0, 0), noText), `<cfRule type="duplicateValues" priority="1" dxfId="0"/>`},
		{"the first period", rule(ruleHead(2, 15, 0, 1, 0, 0), noText), `<cfRule type="timePeriod" priority="1" timePeriod="today" dxfId="0"/>`},
		{"the last period", rule(ruleHead(2, 24, 0, 1, 9, 0), noText), `<cfRule type="timePeriod" priority="1" timePeriod="thisMonth" dxfId="0"/>`},
		{"above the average", rule(ruleHead(2, 25, 0, 1, 2, 1<<2), noText), `<cfRule type="aboveAverage" priority="1" stdDev="2" dxfId="0"/>`},
		{"below the average", rule(ruleHead(2, 26, 0, 1, 0, 0), noText), `<cfRule type="aboveAverage" priority="1" aboveAverage="0" dxfId="0"/>`},
		{"at or above the average", rule(ruleHead(2, 29, 0, 1, 0, 1<<2), noText), `<cfRule type="aboveAverage" priority="1" equalAverage="1" dxfId="0"/>`},
		{"at or below the average", rule(ruleHead(2, 30, 0, 1, 0, 0), noText), `<cfRule type="aboveAverage" priority="1" aboveAverage="0" equalAverage="1" dxfId="0"/>`},
		{"the bottom percent", rule(ruleHead(5, 5, 0, 1, 20, 1<<3|1<<4), noText), `<cfRule type="top10" priority="1" rank="20" bottom="1" percent="1" dxfId="0"/>`},
		{"a rule cut short", record(brtBeginCFRule, uint32(1)), `<cfRule type="expression" priority="0"/>`},
		{"two rules of one", slicesConcat(rule(ruleHead(2, 9, 0, 1, 0, 0), noText), rule(ruleHead(2, 10, 0, 2, 0, 0), noText)), `<cfRule type="containsBlanks" priority="1" dxfId="0"/><cfRule type="notContainsBlanks" priority="2" dxfId="0"/><cfRule type="expression" priority="1"/>`},
		{
			"a color scale",
			slicesConcat(record(brtBeginCFRule, ruleHead(3, 2, 5, 1, 0, 0), noText), record(brtBeginColorScale), value(2, 9, 1, 0), value(4, 50, 0, 0), value(7, 0, 1, 7, parsedFormula(ref(4, 1), nil)),
				record(brtColor, red), theme, record(brtColor, red), record(brtEndColorScale), endRule),
			`<cfRule type="colorScale" priority="1"><colorScale><cfvo type="min"/><cfvo type="percent" val="50"/><cfvo type="formula" val="$B$5"/><color rgb="FFFF0000"/><color theme="4"/><color rgb="FFFF0000"/></colorScale></cfRule>`,
		},
		{
			"a threshold of a formula without a text",
			scale(value(7, 0, 1, 1, parsedFormula([]byte{1}, nil)), value(3, 0, 1, 99), theme, theme),
			`<cfRule type="colorScale" priority="1"><colorScale><cfvo type="num"/><cfvo type="max"/><color theme="4"/><color theme="4"/></colorScale></cfRule>`,
		},
		{
			"a data bar with more in the extension",
			slicesConcat(record(brtBeginCFRule, ruleHead(4, 3, 5, 1, 0, 0), noText), record(brtBeginDatabar, uint8(5), uint8(80), uint8(0)), value(2, 0, 1, 0), value(3, 0, 1, 0), record(brtColor, red), record(brtEndDatabar),
				extensionOf(record(brtCFRuleExt, uint32(0), guidBytes)), endRule),
			`<cfRule type="dataBar" priority="1"><dataBar minLength="5" maxLength="80" showValue="0"><cfvo type="min"/><cfvo type="max"/><color rgb="FFFF0000"/></dataBar>` +
				`<extLst><ext uri="{B025F937-C7B1-47D3-B67F-A62EFF666E3E}"><x14:id>{00112233-4455-6677-8899-AABBCCDDEEFF}</x14:id></ext></extLst></cfRule>`,
		},
		{
			"icons in the other order without the values",
			slicesConcat(record(brtBeginCFRule, ruleHead(6, 4, 5, 1, 0, 0), noText), record(brtBeginIconSet, uint32(16), uint16(1<<0|1<<1|1<<2)), value(4, 0, 1, 0), value(5, 33.5, 0, 0), value(1, math.NaN(), 1, 0), value(4, 60, 1, 0), value(4, 80, 1, 0), record(brtEndIconSet), endRule),
			`<cfRule type="iconSet" priority="1"><iconSet iconSet="5Quarters" showValue="0" reverse="1"><cfvo type="percent" val="0"/><cfvo type="percentile" gte="0" val="33.5"/><cfvo type="num"/><cfvo type="percent" val="60"/><cfvo type="percent" val="80"/></iconSet></cfRule>`,
		},
	} {
		want := `<conditionalFormatting sqref="C2">` + tc.want + `</conditionalFormatting>`
		if tc.want == "" {
			want = `<conditionalFormatting sqref="C2"/>`
		}
		cases = append(cases, partCase{tc.name, [][]byte{one, tc.records, end}, want})
	}
	// What does not hold together is a rule no reader applies.
	for name, records := range map[string][]byte{
		"a kind there is not":                    rule(ruleHead(9, 0, 0, 1, 0, 0), noText),
		"a comparison of another condition":      rule(ruleHead(1, 9, 0, 1, 5, 0, 3), noText, parsedFormula(num(1), nil)),
		"a comparison there is not":              rule(ruleHead(1, 0, 0, 1, 9, 0, 3), noText, parsedFormula(num(1), nil)),
		"a comparison with nothing":              rule(ruleHead(1, 0, 0, 1, 5, 0), noText),
		"a comparison with one value of two":     rule(ruleHead(1, 0, 0, 1, 2, 0, 3), noText, parsedFormula(num(1), nil)),
		"an expression of none":                  rule(ruleHead(2, 1, 0, 1, 0, 0), noText),
		"an expression of a scale":               rule(ruleHead(2, 2, 0, 1, 0, 0), noText),
		"an expression of no condition":          rule(ruleHead(2, 99, 0, 1, 0, 0), noText),
		"a text operator there is not":           rule(ruleHead(2, 8, 0, 1, 4, 0), "a"),
		"a period of another number":             rule(ruleHead(2, 15, 0, 1, 1, 0), noText),
		"four deviations of the average":         rule(ruleHead(2, 25, 0, 1, 4, 1<<2), noText),
		"the first none":                         rule(ruleHead(5, 5, 0, 1, 0, 0), noText),
		"the first 1001":                         rule(ruleHead(5, 5, 0, 1, 1001, 0), noText),
		"the first 101 percent":                  rule(ruleHead(5, 5, 0, 1, 101, 1<<4), noText),
		"equal to a deviation of the average":    rule(ruleHead(2, 30, 0, 1, 1, 0), noText),
		"above the average and below it":         rule(ruleHead(2, 25, 0, 1, 0, 0), noText),
		"below the average and above it":         rule(ruleHead(2, 26, 0, 1, 0, 1<<2), noText),
		"at the average and above it":            rule(ruleHead(2, 29, 0, 1, 0, 0), noText),
		"at the average and below it":            rule(ruleHead(2, 30, 0, 1, 0, 1<<2), noText),
		"the first percent of another condition": rule(ruleHead(5, 1, 0, 1, 10, 1<<4), noText),
		"the first of another condition":         rule(ruleHead(5, 1, 0, 1, 10, 0), noText),
		"a scale of another condition":           slicesConcat(record(brtBeginCFRule, ruleHead(3, 3, 5, 1, 0, 0), noText), record(brtBeginColorScale), low, high, theme, theme, record(brtEndColorScale), endRule),
		"a scale that is not there":              rule(ruleHead(3, 2, 5, 1, 0, 0), noText),
		"a scale of one color":                   scale(low, theme),
		"a scale of more thresholds":             scale(low, high, high, theme, theme),
		"a scale with a color cut short":         scale(low, high, theme, record(brtColor, uint16(0))),
		"a scale with a threshold cut short":     scale(low, record(brtCFVO), theme, theme),
		"a scale with an unknown threshold":      scale(low, value(6, 1, 1, 0), theme, theme),
		"a threshold of a formula it has not":    scale(low, value(7, 1, 1, 0), theme, theme),
		"a threshold of 101 percent":             scale(low, value(4, 101, 1, 0), theme, theme),
		"a threshold below zero percent":         scale(low, value(5, -1, 1, 0), theme, theme),
		"a threshold whose formula is longer":    scale(low, value(7, 0, 1, 6, parsedFormula(ref(4, 1), nil)), theme, theme),
		"a bar of another condition":             slicesConcat(record(brtBeginCFRule, ruleHead(4, 2, 5, 1, 0, 0), noText), record(brtBeginDatabar, uint8(5), uint8(80), uint8(0)), low, high, theme, record(brtEndDatabar), endRule),
		"a bar of one threshold":                 bar(10, 90, 1, low, theme),
		"a bar without a color":                  bar(10, 90, 1, low, high),
		"a bar longer than its cell":             bar(10, 101, 1, low, high, theme),
		"a bar whose longest is the shortest":    bar(90, 10, 1, low, high, theme),
		"a bar that shows its value in part":     bar(10, 90, 2, low, high, theme),
		"a bar cut short":                        slicesConcat(record(brtBeginCFRule, ruleHead(4, 3, 5, 1, 0, 0), noText), record(brtBeginDatabar, uint16(0)), low, high, theme, record(brtEndDatabar), endRule),
		"icons of another condition":             slicesConcat(record(brtBeginCFRule, ruleHead(6, 3, 5, 1, 0, 0), noText), record(brtBeginIconSet, uint32(0), uint16(0)), low, high, high, record(brtEndIconSet), endRule),
		"icons of an unknown set":                icons(99, low, high, high),
		"three icons of two thresholds":          icons(0, low, high),
		"three icons of four":                    icons(0, low, high, high, high),
	} {
		cases = append(cases, partCase{name, [][]byte{one, records, end}, `<conditionalFormatting sqref="C2"><cfRule type="expression" priority="1"/></conditionalFormatting>`})
	}
	cases = append(cases,
		partCase{"two ranges", [][]byte{record(brtBeginConditionalFormatting, uint64(0), rangesOf([4]uint32{0, 9, 0, 1}, [4]uint32{3, 3, 3, 3})), end}, `<conditionalFormatting sqref="A1:B10 D4"/>`},
		partCase{"no range", [][]byte{formatOf(), rule(ruleHead(2, 9, 0, 1, 0, 0), noText), end}, ""},
		partCase{"a null range", [][]byte{record(brtBeginConditionalFormatting, uint64(0), uint32(math.MaxUint32)), end}, unread},
		partCase{"more ranges than the record holds", [][]byte{record(brtBeginConditionalFormatting, uint64(0), uint32(1<<31-1), make([]byte, 40)), rule(ruleHead(2, 9, 0, 3, 0, 0), noText), end}, `<conditionalFormatting sqref="A1"><cfRule type="expression" priority="3"/></conditionalFormatting>`},
		partCase{"a scale in no rule", [][]byte{formatOf([4]uint32{}), record(brtBeginColorScale), record(brtColor, red), record(brtEndColorScale), end}, unread},
		partCase{"a rule in no format", [][]byte{rule(ruleHead(2, 9, 0, 1, 0, 0), noText), record(brtColor, red), value(2, 0, 1, 0)}, ""},
	)
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", cases)
}

// TestSheet_ConditionalFormats14 reads the conditional formats of the
// extension ([MS-XLSB] 2.4.24 to 2.4.44, [MS-XLSX] 2.6.30).
func TestSheet_ConditionalFormats14(t *testing.T) {
	t.Parallel()
	// The rule of a header, its fields, its identifier and its text.
	rule := func(header, head []byte, id bool, more ...any) []byte {
		has := uint32(0)
		if id {
			has = 1
		}
		return record(brtBeginCFRule14, header, head, uint32(0), guidBytes, has, le(more...))
	}
	value := func(header []byte, kind uint32, v float64, above, size uint32) []byte {
		return record(brtCFVO14, header, kind, v, uint32(1), above, size)
	}
	blank := le(uint32(0))
	color := func(c byte) []byte { return record(brtColor14, blank, []byte{3, c, 0, 0, 0, 0, 0, 0}) }
	endRule := record(brtEndCFRule14)
	low, high := value(blank, 2, 0, 1, 0), value(blank, 3, 0, 1, 0)
	icon := func(set, index int32) []byte { return record(brtCFIcon, blank, set, index) }
	// The rules of a scale, a bar and a set of icons, with what they hold.
	scale := func(more ...[]byte) []byte {
		return slicesConcat(rule(blank, ruleHead(3, 2, noFormat, 1, 0, 0), false, noText), record(brtBeginColorScale14, blank), slicesConcat(more...), record(brtEndColorScale14), endRule)
	}
	bar := func(shown, direction, axis uint8, flags uint16, more ...[]byte) []byte {
		return slicesConcat(rule(blank, ruleHead(4, 3, noFormat, 1, 0, 0), false, noText), record(brtBeginDatabar14, blank, uint8(10), uint8(90), shown, direction, axis, flags), slicesConcat(more...), record(brtEndDatabar14), endRule)
	}
	icons := func(flags uint16, more ...[]byte) []byte {
		return slicesConcat(rule(blank, ruleHead(6, 4, noFormat, 1, 0, 0), false, noText), record(brtBeginIconSet14, blank, uint32(17), flags), slicesConcat(more...), record(brtEndIconSet14), endRule)
	}
	const unread = `<x14:cfRule type="expression" priority="1"/>`
	outer := func(records ...[]byte) [][]byte {
		return [][]byte{extensionOf(record(brtBeginConditionalFormattings), record(brtBeginConditionalFormatting14, ofFormat(rangesOf([4]uint32{1, 1, 2, 2})), uint32(1), uint32(0)),
			slicesConcat(records...), record(brtEndConditionalFormatting14), record(brtEndConditionalFormattings))}
	}
	const uri = `<extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}"><x14:conditionalFormattings>`
	var cases []partCase
	for _, tc := range []struct {
		name    string
		records []byte
		want    string
	}{
		{
			"a comparison",
			slicesConcat(rule(ofFormat(nil, toks(0x4C, le(uint32(1), uint16(rel|1))), ref(4, 1)), ruleHead(1, 0, noFormat, 7, 2, 0, 7, 7), true, noText), endRule),
			`<x14:cfRule type="cellIs" priority="7" operator="notBetween" id="{00112233-4455-6677-8899-AABBCCDDEEFF}"><xm:f>D3</xm:f><xm:f>$B$5</xm:f></x14:cfRule>`,
		},
		{
			"a format past those of the styles",
			slicesConcat(rule(blank, ruleHead(2, 9, 0, 1, 0, 0), false, noText), endRule),
			`<x14:cfRule type="containsBlanks" priority="1"/>`,
		},
		{
			"a color scale",
			slicesConcat(rule(blank, ruleHead(3, 2, noFormat, 1, 0, 0), false, noText), record(brtBeginColorScale14, blank), value(blank, 2, 0, 1, 0), value(ofFormat(nil, ref(4, 1)), 7, 0, 1, 7), color(1), color(2), record(brtEndColorScale14), endRule),
			`<x14:cfRule type="colorScale" priority="1"><x14:colorScale><x14:cfvo type="min"/><x14:cfvo type="formula"><xm:f>$B$5</xm:f></x14:cfvo><x14:color indexed="1"/><x14:color indexed="2"/></x14:colorScale></x14:cfRule>`,
		},
		{
			"a data bar with each color",
			slicesConcat(rule(blank, ruleHead(4, 3, noFormat, 2, 0, 0), true, noText), record(brtBeginDatabar14, blank, uint8(0), uint8(100), uint8(1), uint8(2), uint8(1), uint16(0b1101)), value(blank, 8, 0, 1, 0), value(blank, 9, 0, 1, 0),
				color(1), color(2), color(3), color(4), color(5), record(brtEndDatabar14), endRule),
			`<x14:cfRule type="dataBar" priority="2" id="{00112233-4455-6677-8899-AABBCCDDEEFF}"><x14:dataBar minLength="0" maxLength="100" direction="rightToLeft" axisPosition="middle" border="1" gradient="0" negativeBarBorderColorSameAsPositive="0">` +
				`<x14:cfvo type="autoMin"/><x14:cfvo type="autoMax"/><x14:fillColor indexed="1"/><x14:borderColor indexed="2"/><x14:negativeFillColor indexed="3"/><x14:negativeBorderColor indexed="4"/><x14:axisColor indexed="5"/></x14:dataBar></x14:cfRule>`,
		},
		{
			"a data bar that says more of another",
			slicesConcat(rule(blank, ruleHead(4, 3, noFormat, -1, 0, 0), true, noText), record(brtBeginDatabar14, blank, uint8(10), uint8(90), uint8(0), uint8(0), uint8(2), uint16(0b0111)), low, high, color(1), color(2), record(brtEndDatabar14), endRule),
			`<x14:cfRule type="dataBar" id="{00112233-4455-6677-8899-AABBCCDDEEFF}"><x14:dataBar minLength="10" maxLength="90" showValue="0" axisPosition="none" border="1"><x14:cfvo type="min"/><x14:cfvo type="max"/><x14:borderColor indexed="1"/><x14:negativeFillColor indexed="2"/></x14:dataBar></x14:cfRule>`,
		},
		{
			"a data bar with a border below zero alone",
			slicesConcat(rule(blank, ruleHead(4, 3, noFormat, 1, 0, 0), false, noText), record(brtBeginDatabar14, blank, uint8(10), uint8(90), uint8(1), uint8(0), uint8(2), uint16(0b1010)), low, high, color(1), record(brtCFIcon, blank, uint32(0), uint32(0)), record(brtEndDatabar14), endRule),
			`<x14:cfRule type="dataBar" priority="1"><x14:dataBar minLength="10" maxLength="90" axisPosition="none" negativeBarColorSameAsPositive="1" negativeBarBorderColorSameAsPositive="0"><x14:cfvo type="min"/><x14:cfvo type="max"/><x14:fillColor indexed="1"/></x14:dataBar></x14:cfRule>`,
		},
		{
			"chosen icons",
			icons(1, value(blank, 4, 0, 1, 0), value(blank, 4, 50, 0, 0), high, icon(19, 4), icon(-1, -1), icon(0, 2)),
			`<x14:cfRule type="iconSet" priority="1"><x14:iconSet iconSet="3Stars" custom="1"><x14:cfvo type="percent"><xm:f>0</xm:f></x14:cfvo><x14:cfvo type="percent" gte="0"><xm:f>50</xm:f></x14:cfvo><x14:cfvo type="max"/>` +
				`<x14:cfIcon iconSet="5Boxes" iconId="4"/><x14:cfIcon iconSet="NoIcons" iconId="0"/><x14:cfIcon iconSet="3Arrows" iconId="2"/></x14:iconSet></x14:cfRule>`,
		},
		{"an extension of a rule of the extension", slicesConcat(rule(blank, ruleHead(2, 9, noFormat, 1, 0, 0), false, noText), record(brtCFRuleExt, blank, guidBytes), endRule), `<x14:cfRule type="containsBlanks" priority="1"/>`},
		{"a header with references", rule(le(uint32(1)), ruleHead(2, 9, noFormat, 1, 0, 0), false, noText), `<x14:cfRule type="expression" priority="0"/>`},
		{"a header of too many formulas", rule(le(uint32(4), uint32(4), make([]byte, 48)), ruleHead(2, 9, noFormat, 1, 0, 0), false, noText), `<x14:cfRule type="expression" priority="0"/>`},
		{"no rule of the one said", nil, unread},
		{"a formula the header does not hold", slicesConcat(rule(blank, ruleHead(1, 0, noFormat, 1, 5, 0, 3), false, noText), endRule), unread},
		{"a formula the rule does not say", slicesConcat(rule(ofFormat(nil, num(1)), ruleHead(2, 9, noFormat, 1, 0, 0), false, noText), endRule), unread},
		{"a number the header does not hold", scale(low, value(blank, 1, 0, 1, 7), color(1), color(2)), unread},
		{"a threshold the header does not hold", scale(low, value(blank, 7, 0, 1, 7), color(1), color(2)), unread},
		{"a threshold of another size", scale(low, value(ofFormat(nil, ref(4, 1)), 7, 0, 1, 6), color(1), color(2)), unread},
		{"a color cut short", scale(low, high, color(1), record(brtColor14, blank)), unread},
		{"a bar without the color it says", bar(1, 2, 2, 0b0101, low, high, color(1)), unread},
		{"a bar with a color it does not say", bar(1, 0, 2, 0b0010, low, high, color(1), color(2)), unread},
		{"a bar of one threshold", bar(1, 0, 2, 0b0010, low, color(1)), unread},
		{"a bar in no direction", bar(1, 3, 2, 0b0010, low, high, color(1)), unread},
		{"a bar on no axis", bar(1, 0, 3, 0b0010, low, high, color(1), color(2)), unread},
		{"a bar cut short", slicesConcat(rule(blank, ruleHead(4, 3, noFormat, 1, 0, 0), false, noText), record(brtBeginDatabar14, blank, uint8(10), uint8(90), uint8(1)), low, high, color(1), color(2), record(brtEndDatabar14), endRule), unread},
		{"a bar with a color cut short", bar(1, 0, 2, 0b0010, low, high, record(brtColor14, blank)), unread},
		{"chosen icons of fewer thresholds", icons(1, low, high, high, icon(0, 0), icon(0, 1)), unread},
		{"chosen icons of two thresholds", icons(1, low, high, icon(0, 0), icon(0, 1)), unread},
		{"chosen icons of six thresholds", icons(1, low, high, high, high, high, high, icon(0, 0), icon(0, 0), icon(0, 0), icon(0, 0), icon(0, 0), icon(0, 0)), unread},
		{"chosen icons not said", icons(0, low, high, high, icon(0, 0), icon(0, 1), icon(0, 2)), unread},
		{"an icon past its set", icons(1, low, high, high, icon(0, 0), icon(0, 3), icon(0, 2)), unread},
		{"an icon of an unknown set", icons(1, low, high, high, icon(0, 0), icon(20, 0), icon(0, 2)), unread},
		{"an icon of no set", icons(1, low, high, high, icon(0, 0), icon(-1, 0), icon(0, 2)), unread},
		{"an icon cut short", icons(1, low, high, high, icon(0, 0), record(brtCFIcon, blank), icon(0, 2)), unread},
	} {
		cases = append(cases, partCase{tc.name, outer(tc.records), uri + `<x14:conditionalFormatting>` + tc.want + `<xm:sqref>C2</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>`})
	}
	cases = append(cases,
		partCase{"a format of two lists of ranges", [][]byte{extensionOf(record(brtBeginConditionalFormattings), record(brtBeginConditionalFormatting14, le(uint32(2), uint32(2), uint32(2), rangesOf([4]uint32{})), make([]byte, 40)), record(brtEndConditionalFormatting14))}, uri + `<x14:conditionalFormatting>` + unread + `<xm:sqref>A1</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>`},
		partCase{"a format in no group", [][]byte{extensionOf(record(brtBeginConditionalFormatting14, ofFormat(rangesOf([4]uint32{})), uint32(1), uint32(0)))}, ""},
		partCase{"its records outside an extension", [][]byte{record(brtBeginConditionalFormattings), record(brtBeginSparklineGroups)}, ""},
		partCase{"those of Excel 2007 in an extension", [][]byte{extensionOf(formatOf([4]uint32{}))}, ""},
		partCase{"an extension in a section", [][]byte{record(brtBeginMergeCells), extensionOf(record(brtBeginConditionalFormattings), record(brtEndConditionalFormattings)), record(brtMergeCell, make([]byte, 16)), record(brtEndMergeCells)}, `<mergeCells><mergeCell ref="A1"/></mergeCells>`},
		partCase{"an extension for an older Excel", [][]byte{record(brtACBegin, uint16(1), uint16(0x0C00), uint16(0)), extensionOf(record(brtBeginConditionalFormattings)), record(brtACEnd), record(brtBeginMergeCells), record(brtMergeCell, make([]byte, 16)), record(brtEndMergeCells)}, `<mergeCells><mergeCell ref="A1"/></mergeCells>`},
		partCase{"two extensions", [][]byte{extensionOf(record(brtBeginConditionalFormattings)), extensionOf(record(brtBeginSparklineGroups))}, uri[:len(uri)-1] + `/></ext><ext uri="{05C60535-1F16-4fd2-B633-F4F36F0B64E0}"><x14:sparklineGroups/></ext></extLst>`},
	)
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", cases)
}

// TestStyles_Formats14 reads the differential formats of the extension of the
// styles into the rules that name them, each after what else its rule holds.
func TestStyles_Formats14(t *testing.T) {
	t.Parallel()
	w := testWorkbook()
	bold := prop(propBold, uint16(700))
	styles, err := readPart(context.Background(), w, record(brtBeginStyleSheet), extensionOf(record(1172, make([]byte, 8)), record(brtDXF14, uint32(0), uint16(0), uint16(0), uint16(0)), record(brtDXF14, uint32(0), uint16(0), uint16(0), uint16(1), bold), record(1173)), record(brtEndStyleSheet))
	if err != nil {
		t.Fatal(err)
	}
	if s := show(styles); s != "<styleSheet/>" {
		t.Errorf("the styles read as %s", s)
	}
	sheet, err := readPart(context.Background(), w, record(brtBeginSheet), extensionOf(record(brtBeginConditionalFormattings), record(brtBeginConditionalFormatting14, ofFormat(rangesOf([4]uint32{})), uint32(1), uint32(0)),
		record(brtBeginCFRule14, ofFormat(nil, num(1)), ruleHead(2, 1, 1, 1, 0, 0, 3), uint32(0), guidBytes, uint32(0), noText), record(brtEndCFRule14), record(brtEndConditionalFormatting14), record(brtEndConditionalFormattings)), record(brtEndSheet))
	if err != nil {
		t.Fatal(err)
	}
	const want = `<worksheet><extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}"><x14:conditionalFormattings><x14:conditionalFormatting><x14:cfRule type="expression" priority="1"><xm:f>1</xm:f>` +
		`<x14:dxf><font><b/></font></x14:dxf></x14:cfRule><xm:sqref>A1</xm:sqref></x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst></worksheet>`
	if s := show(sheet); s != want {
		t.Errorf("the sheet reads as\n%s\nwant\n%s", s, want)
	}
}

// TestSheet_Sparklines reads the sparklines of a sheet ([MS-XLSB] 2.4.228 to
// 2.4.230 and 2.4.808).
func TestSheet_Sparklines(t *testing.T) {
	t.Parallel()
	colors := func() []byte {
		var out []byte
		for i := range byte(8) {
			out = append(out, 3, i, 0, 0, 0, 0, 0, 0)
		}
		return out
	}()
	group := func(header []byte, flags uint16, kind uint32) []byte {
		return record(brtBeginSparklineGroup, header, flags, colors, 9.5, -1.5, 2.25, kind)
	}
	const shown = `<x14:colorSeries indexed="0"/><x14:colorNegative indexed="1"/><x14:colorAxis indexed="2"/><x14:colorMarkers indexed="3"/><x14:colorFirst indexed="4"/><x14:colorLast indexed="5"/><x14:colorHigh indexed="6"/><x14:colorLow indexed="7"/>`
	const uri = `<extLst><ext uri="{05C60535-1F16-4fd2-B633-F4F36F0B64E0}"><x14:sparklineGroups>`
	blank := le(uint32(0))
	end := slicesConcat(record(brtEndSparklines), record(brtEndSparklineGroup))
	// A sparkline of a group that does not hold together has no range.
	of := func(group []byte) []byte {
		return slicesConcat(group, record(brtBeginSparklines), record(brtSparkline, ofFormat(rangesOf([4]uint32{2, 2, 3, 3}), area(0, 9, 0, 0))), end)
	}
	const unread = `<x14:sparklineGroup><x14:sparklines><x14:sparkline><xm:f/><xm:sqref>D3</xm:sqref></x14:sparkline></x14:sparklines></x14:sparklineGroup>`
	var cases []partCase
	for _, tc := range []struct {
		name    string
		records []byte
		want    string
	}{
		{
			"columns with each thing shown",
			slicesConcat(group(ofFormat(nil, ref(1, 1)), 0b1_00_00_1_1_1_1_1_1_1_1_10_1, 1), record(brtACBegin, uint16(1), uint16(0x0E02), uint16(0x8000)), record(3072, make([]byte, 20)), record(brtACEnd),
				record(brtBeginSparklines), record(brtSparkline, ofFormat(rangesOf([4]uint32{2, 2, 3, 3}), area(0, 9, 0, 0))), record(brtSparkline, ofFormat(rangesOf([4]uint32{3, 3, 3, 3}))), end),
			`<x14:sparklineGroup type="column" lineWeight="2.25" displayEmptyCellsAs="span" dateAxis="1" markers="1" high="1" low="1" first="1" last="1" negative="1" displayXAxis="1" displayHidden="1" rightToLeft="1" maxAxisType="custom" manualMax="9.5" minAxisType="custom" manualMin="-1.5">` +
				shown + `<xm:f>$B$2</xm:f><x14:sparklines><x14:sparkline><xm:f>$A$1:$A$10</xm:f><xm:sqref>D3</xm:sqref></x14:sparkline><x14:sparkline><xm:sqref>D4</xm:sqref></x14:sparkline></x14:sparklines></x14:sparklineGroup>`,
		},
		{"lines of a group", group(blank, 1<<1|1<<13|1<<14, 0), `<x14:sparklineGroup lineWeight="2.25" displayEmptyCellsAs="gap" maxAxisType="group" minAxisType="group">` + shown + `</x14:sparklineGroup>`},
		{"lines alone", group(blank, 1<<11|1<<12, 2), `<x14:sparklineGroup type="stacked" lineWeight="2.25" displayEmptyCellsAs="zero">` + shown + `</x14:sparklineGroup>`},
		{"a sparkline cut short", slicesConcat(group(blank, 1<<11|1<<12, 2), record(brtBeginSparklines), record(brtSparkline, blank), end), `<x14:sparklineGroup type="stacked" lineWeight="2.25" displayEmptyCellsAs="zero">` + shown + `<x14:sparklines><x14:sparkline><xm:f/><xm:sqref>A1</xm:sqref></x14:sparkline></x14:sparklines></x14:sparklineGroup>`},
		{
			"a sparkline whose formula is cut short",
			slicesConcat(group(blank, 1<<11|1<<12, 2), record(brtBeginSparklines), record(brtSparkline, uint32(1<<1|1<<2), uint32(1), uint32(2), rangesOf([4]uint32{2, 2, 3, 3}), uint32(1), uint32(2), uint32(9), uint32(0)), end),
			`<x14:sparklineGroup type="stacked" lineWeight="2.25" displayEmptyCellsAs="zero">` + shown + `<x14:sparklines><x14:sparkline><xm:f/><xm:sqref>A1</xm:sqref></x14:sparkline></x14:sparklines></x14:sparklineGroup>`,
		},
		{"a group cut short", of(record(brtBeginSparklineGroup, blank, uint16(0), colors, 0.0, 0.0, 1.0)), unread},
		{"a type there is not", of(group(blank, 0, 3)), unread},
		{"empty cells of no kind", of(group(blank, 3<<1, 0)), unread},
		{"a maximum of its own and of the group", of(group(blank, 1<<11|1<<13, 0)), unread},
		{"a minimum of its own and of the group", of(group(blank, 1<<12|1<<14, 0)), unread},
		{"no weight", of(record(brtBeginSparklineGroup, blank, uint16(0), colors, 0.0, 0.0, math.NaN(), uint32(0))), unread},
		{"a weight below zero", of(record(brtBeginSparklineGroup, blank, uint16(0), colors, 0.0, 0.0, -1.0, uint32(0))), unread},
		{"a color there is not", of(record(brtBeginSparklineGroup, blank, uint16(0), make([]byte, 8), colors[8:], 0.0, 0.0, 1.0, uint32(0))), unread},
		{"a weight past the widest", of(record(brtBeginSparklineGroup, blank, uint16(0), colors, 0.0, 0.0, 1585.0, uint32(0))), unread},
		{"a color of no kind", of(record(brtBeginSparklineGroup, blank, uint16(0), colors[:56], uint8(4<<1), make([]byte, 7), 0.0, 0.0, 1.0, uint32(0))), unread},
	} {
		cases = append(cases, partCase{tc.name, [][]byte{extensionOf(record(brtBeginSparklineGroups), tc.records, record(brtEndSparklineGroups))}, uri + tc.want + `</x14:sparklineGroups></ext></extLst>`})
	}
	checkParts(t, brtBeginSheet, brtEndSheet, "worksheet", cases)
}

// TestSheet_LongRanges checks that the ranges of one record make a text of its
// length, and that one of more than the budget holds is refused.
func TestSheet_LongRanges(t *testing.T) {
	t.Parallel()
	const n = 200_000
	areas := bytes.Repeat(le([4]uint32{999999, 1048575, 16000, 16383}), n)
	rec := record(brtBeginConditionalFormatting, uint64(0), uint32(n), areas)
	ctx, mem := budget(t, 1<<30)
	root, err := readPart(ctx, testWorkbook(), record(brtBeginSheet), rec, record(brtEndConditionalFormatting), record(brtEndSheet))
	if err != nil {
		t.Fatal(err)
	}
	ranges, _ := root.Children[0].Attr("sqref")
	if want := int64(len(ranges)); want != n*22-1 || mem.Peak() < want {
		t.Errorf("ranges of %d bytes are charged %d", want, mem.Peak())
	}
}
