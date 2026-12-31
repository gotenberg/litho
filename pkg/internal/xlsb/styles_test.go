package xlsb

import "testing"

func TestStyles_Fonts(t *testing.T) {
	t.Parallel()
	auto := []byte{1, 64, 0, 0, 0, 0, 0, 255}
	font := func(size, flags, weight, script uint16, line, scheme uint8, color []byte) []byte {
		return record(brtFont, size, flags, weight, script, line, []byte{2, 0, 0}, color, scheme, "F")
	}
	fonts := func(want string, recs ...[]byte) partCase {
		all := append([][]byte{record(brtBeginFonts, uint32(1))}, recs...)
		return partCase{records: append(all, record(brtEndFonts)), want: want}
	}
	named := func(name string, c partCase) partCase { c.name = name; return c }
	checkParts(t, brtBeginStyleSheet, brtEndStyleSheet, "styleSheet", []partCase{
		named("plain", fonts(`<fonts><font><sz val="11"/><color auto="1"/><name val="F"/></font></fonts>`, font(220, 0, 400, 0, 0, 0, auto))),
		named("everything", fonts(`<fonts><font><b/><i/><strike/><u val="double"/><vertAlign val="subscript"/><sz val="10.5"/><color rgb="80FF0A00"/><name val="F"/><scheme val="minor"/></font></fonts>`,
			font(210, 0x0A, 700, 2, 2, 2, []byte{5, 0xFF, 0, 0, 0xFF, 0x0A, 0, 0x80}))),
		named("accounting lines, a superscript, the major scheme", fonts(`<fonts><font><u val="singleAccounting"/><vertAlign val="superscript"/><sz val="11"/><color indexed="10"/><name val="F"/><scheme val="major"/></font></fonts>`,
			font(220, 0, 549, 1, 0x21, 1, []byte{3, 10, 0, 0, 0, 0, 0, 255}))),
		named("tint", fonts(`<fonts><font><b/><u val="doubleAccounting"/><sz val="11"/><color theme="4" tint="-0.500015259254738"/><name val="F"/></font></fonts>`,
			font(220, 0, 550, 9, 0x22, 9, []byte{7, 4, 0x00, 0xC0, 0, 0, 0, 255}))),
		named("known fonts", fonts(`<fonts knownFonts="1"><font/></fonts>`, record(brtFont, uint16(220)), record(brtACBegin, uint16(1), uint16(0x0E02), uint16(0x8000)), record(brtKnownFonts), record(brtACEnd))),
	})
}

func TestStyles_FillsAndBorders(t *testing.T) {
	t.Parallel()
	fore, back := []byte{5, 255, 0, 0, 1, 2, 3, 255}, []byte{3, 65, 0, 0, 255, 255, 255, 255}
	fill := func(pattern uint32) []byte {
		return record(brtFill, pattern, fore, back, uint32(0), make([]byte, 40), uint32(0))
	}
	none := le(uint16(0), []byte{1, 0, 0, 0, 0, 0, 0, 0})
	side := func(line uint16) []byte { return le(line, []byte{1, 64, 0, 0, 0, 0, 0, 255}) }
	const colors = `<fgColor rgb="FF010203"/><bgColor indexed="65"/>`
	checkParts(t, brtBeginStyleSheet, brtEndStyleSheet, "styleSheet", []partCase{
		{
			"patterns",
			[][]byte{record(brtBeginFills), fill(0), fill(1), fill(17), fill(18), fill(19), record(brtFill), record(brtEndFills)},
			`<fills><fill><patternFill patternType="none">` + colors + `</patternFill></fill><fill><patternFill patternType="solid">` + colors + `</patternFill></fill>` +
				`<fill><patternFill patternType="gray125">` + colors + `</patternFill></fill><fill><patternFill patternType="gray0625">` + colors + `</patternFill></fill>` +
				`<fill><patternFill>` + colors + `</patternFill></fill><fill/></fills>`,
		},
		{"gradients", [][]byte{
			record(brtBeginFills),
			record(brtFill, uint32(0x28), fore, back, uint32(0), 90.0, 0.0, 0.0, 0.0, 0.0, uint32(2), fore, 0.0, back, 1.0),
			record(brtFill, uint32(0x28), fore, back, uint32(1), 0.0, 0.25, 0.5, 0.75, 1.0, uint32(1<<31), fore, 0.5),
			record(brtEndFills),
		}, `<fills><fill><gradientFill degree="90"><stop position="0"><color rgb="FF010203"/></stop><stop position="1"><color indexed="65"/></stop></gradientFill></fill>` +
			`<fill><gradientFill type="path" left="0.25" right="0.5" top="0.75" bottom="1"><stop position="0.5"><color rgb="FF010203"/></stop></gradientFill></fill></fills>`},
		{"borders", [][]byte{
			record(brtBeginBorders), record(brtBorder, uint8(0), none, none, none, none, none),
			record(brtBorder, uint8(3), side(1), side(2), side(5), side(13), side(14)), record(brtBorder, uint8(1), side(7), none, none, none, side(6)), record(brtBorder), record(brtEndBorders),
		}, `<borders><border/><border diagonalUp="1" diagonalDown="1"><left style="thick"><color auto="1"/></left><right style="slantDashDot"><color auto="1"/></right>` +
			`<top style="thin"><color auto="1"/></top><bottom style="medium"><color auto="1"/></bottom></border>` +
			`<border diagonalDown="1"><top style="hair"><color auto="1"/></top><diagonal style="double"><color auto="1"/></diagonal></border><border/></borders>`},
		{
			"palette",
			[][]byte{record(473), record(brtBeginIndexedColors), record(brtIndexedColor, uint32(0x00CCBBAA)), record(brtIndexedColor), record(brtEndIndexedColors), record(474)},
			`<colors><indexedColors><rgbColor rgb="00AABBCC"/><rgbColor/></indexedColors></colors>`,
		},
	})
}

func TestStyles_Formats(t *testing.T) {
	t.Parallel()
	xf := func(parent uint16, rotation, indent uint8, flags uint32) []byte {
		return record(brtXF, parent, uint16(14), uint16(1), uint16(2), uint16(3), rotation, indent, flags)
	}
	const ids = `<xf numFmtId="14" fontId="1" fillId="2" borderId="3"`
	checkParts(t, brtBeginStyleSheet, brtEndStyleSheet, "styleSheet", []partCase{
		{"formats", [][]byte{
			record(brtBeginCellStyleXFs), xf(0xFFFF, 0, 0, 0x1010), record(brtEndCellStyleXFs),
			record(brtBeginCellXFs), xf(4, 0, 0, 0x1010), xf(0, 45, 2, 0x1010|2|1<<6|1<<8|2<<10), xf(0, 255, 0, 0x1007), xf(0, 254, 0, 0x1010), record(brtXF), record(brtEndCellXFs),
		}, `<cellStyleXfs>` + ids + `/></cellStyleXfs><cellXfs>` + ids + ` xfId="4"/>` +
			ids + ` xfId="0"><alignment horizontal="center" textRotation="45" wrapText="1" indent="2" shrinkToFit="1" readingOrder="2"/></xf>` +
			ids + ` xfId="0"><alignment horizontal="distributed" vertical="top" textRotation="255"/></xf>` + ids + ` xfId="0"/><xf/></cellXfs>`},
		{"cell styles", [][]byte{
			record(brtBeginStyles), record(brtStyle, uint32(1), uint16(1), uint8(3), uint8(0xFF), "Comma"), record(brtStyle, uint32(2), uint16(0), uint8(3), uint8(0xFF), "Mine"), record(brtEndStyles),
		}, `<cellStyles><cellStyle name="Comma" xfId="1" builtinId="3"/><cellStyle name="Mine" xfId="2"/></cellStyles>`},
		{"table styles", [][]byte{
			record(brtBeginTableStyles, uint32(1), "a", "b"),
			record(brtBeginTableStyle, uint16(4), uint32(3), "T"), record(brtTableStyleElement, uint32(0), uint32(1), uint32(7)), record(brtTableStyleElement, uint32(5), uint32(2), uint32(8)),
			record(brtTableStyleElement, uint32(28), uint32(1), uint32(9)), record(brtTableStyleElement, uint32(27), uint32(1), uint32(9)), record(brtEndTableStyle),
			record(brtBeginTableStyle, uint16(2), uint32(0), "P"), record(brtEndTableStyle), record(brtEndTableStyles),
		}, `<tableStyles><tableStyle name="T" pivot="0"><tableStyleElement type="wholeTable" dxfId="7"/><tableStyleElement type="firstRowStripe" size="2" dxfId="8"/>` +
			`<tableStyleElement type="pageFieldValues" dxfId="9"/></tableStyle><tableStyle name="P" table="0"/></tableStyles>`},
	})
}

// prop returns a property of a differential format ([MS-XLSB] 2.5.159).
func prop(typ property, fields ...any) []byte {
	b := le(fields...)
	return append(le(uint16(typ), uint16(len(b)+4)), b...) //nolint:gosec // test data
}

func TestStyles_DifferentialFormats(t *testing.T) {
	t.Parallel()
	red, unset := []byte{5, 255, 0, 0, 255, 0, 0, 255}, []byte{8, 0, 0, 0, 0, 0, 0, 0}
	dxf := func(props ...[]byte) []byte {
		all := []any{uint16(0), uint16(0), uint16(len(props))} //nolint:gosec // test data
		for _, p := range props {
			all = append(all, p)
		}
		return record(brtDXF, all...)
	}
	cases := []partCase{
		{"nothing", [][]byte{dxf()}, `<dxf/>`},
		{
			"a font",
			[][]byte{dxf(prop(propTextColor, red), prop(propFontName, uint16(2), []uint16{'A', 'b'}), prop(propBold, uint16(700)), prop(propUnderline, uint16(1)), prop(propScript, uint16(1)),
				prop(propItalic, uint8(1)), prop(propStrike, uint8(1)), prop(propFontSize, uint32(240)), prop(propScheme, uint8(2)))},
			`<dxf><font><b/><i/><strike/><u val="single"/><vertAlign val="superscript"/><sz val="12"/><color rgb="FFFF0000"/><name val="Ab"/><scheme val="minor"/></font></dxf>`,
		},
		{
			"a font that turns off",
			[][]byte{dxf(prop(propBold, uint16(400)), prop(propItalic, uint8(0)), prop(propStrike, uint8(0)), prop(propUnderline, uint16(0)), prop(propScript, uint16(0)))},
			`<dxf><font><b val="0"/><i val="0"/><strike val="0"/><u val="none"/><vertAlign val="baseline"/></font></dxf>`,
		},
		{"a number format", [][]byte{dxf(prop(propFormatCode, uint16(2), []uint16{'0', '%'}), prop(propFormat, uint16(165)))}, `<dxf><numFmt numFmtId="165" formatCode="0%"/></dxf>`},
		{"a fill", [][]byte{dxf(prop(propBack, red))}, `<dxf><fill><patternFill><bgColor rgb="FFFF0000"/></patternFill></fill></dxf>`},
		{"a fill of a pattern", [][]byte{dxf(prop(propPattern, uint8(4)), prop(propFore, red), prop(propBack, unset))}, `<dxf><fill><patternFill patternType="lightGray"><fgColor rgb="FFFF0000"/></patternFill></fill></dxf>`},
		{
			"a gradient",
			[][]byte{dxf(prop(propGradient, uint32(0), 45.0, 0.0, 0.0, 0.0, 0.0), prop(propStop, uint16(0), 0.0, red), prop(propStop, uint16(0), 1.0, red))},
			`<dxf><fill><gradientFill degree="45"><stop position="0"><color rgb="FFFF0000"/></stop><stop position="1"><color rgb="FFFF0000"/></stop></gradientFill></fill></dxf>`,
		},
		{
			"a border",
			[][]byte{dxf(prop(propTop, red, uint16(1)), prop(propLeft, red, uint16(0)), prop(propVertical, red, uint16(2)), prop(propDiagonal, red, uint16(6)), prop(propDiagonalUp, uint8(1)))},
			`<dxf><border diagonalUp="1"><top style="thin"><color rgb="FFFF0000"/></top><diagonal style="double"><color rgb="FFFF0000"/></diagonal><vertical style="medium"><color rgb="FFFF0000"/></vertical></border></dxf>`,
		},
		{"properties that lie", [][]byte{
			record(brtDXF, uint16(0), uint16(0), uint16(0xFFFF), prop(propBold, uint16(700))),
			record(brtDXF, uint16(0), uint16(0), uint16(2), le(uint16(propBold), uint16(3)), prop(propItalic, uint8(1))),
			record(brtDXF, uint16(0), uint16(0), uint16(1), le(uint16(propBold), uint16(0xFFFF))),
			dxf(prop(0x2B, uint8(1)), prop(0xFFFF, uint8(1)), prop(propItalic, uint8(1))),
			record(brtDXF),
		}, `<dxf><font><b/></font></dxf><dxf/><dxf/><dxf><font><i/></font></dxf><dxf/>`},
	}
	for i, c := range cases {
		cases[i].records = append(append([][]byte{record(brtBeginDXFs)}, c.records...), record(brtEndDXFs))
		cases[i].want = "<dxfs>" + c.want + "</dxfs>"
	}
	checkParts(t, brtBeginStyleSheet, brtEndStyleSheet, "styleSheet", cases)
}
