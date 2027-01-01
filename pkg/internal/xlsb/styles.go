package xlsb

import (
	"encoding/hex"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// styles reads a record of the styles part ([MS-XLSB] 2.1.7.50). Fonts,
// fills, borders, formats and differential formats are named by their place,
// so each record of one makes an element, whatever it says.
func (p *part) styles(typ recordType, f *fields) {
	switch typ {
	case brtBeginFmts:
		p.section("numFmts", brtEndFmts)
	case brtFmt:
		p.numberFormat(f)
	case brtBeginFonts:
		p.section("fonts", brtEndFonts)
	case brtFont:
		p.font(f)
	case brtKnownFonts:
		if p.in("fonts") {
			p.knownFonts()
		}
	case brtBeginFills:
		p.section("fills", brtEndFills)
	case brtFill:
		p.fill(f)
	case brtBeginBorders:
		p.section("borders", brtEndBorders)
	case brtBorder:
		p.border(f)
	case brtBeginCellStyleXFs:
		p.section("cellStyleXfs", brtEndCellStyleXFs)
	case brtBeginCellXFs:
		p.section("cellXfs", brtEndCellXFs)
	case brtXF:
		p.format(f)
	case brtBeginStyles:
		p.section("cellStyles", brtEndStyles)
	case brtStyle:
		p.cellStyle(f)
	case brtBeginDXFs:
		p.section("dxfs", brtEndDXFs)
	case brtDXF:
		p.differential(ooxml.NSSpreadsheet, f)
	case brtBeginTableStyles:
		p.section("tableStyles", brtEndTableStyles)
	case brtBeginTableStyle:
		p.tableStyle(f)
	case brtTableStyleElement:
		p.tableStyleElement(f)
	case brtBeginIndexedColors:
		p.section("colors", noEnd)
		p.begin("indexedColors", brtEndIndexedColors)
	case brtIndexedColor:
		p.paletteColor(f)
	}
}

// numberFormat reads a number format ([MS-XLSB] 2.4.688 BrtFmt).
func (p *part) numberFormat(f *fields) {
	id := f.u16()
	code, _ := f.text()
	if p.holds(f, "a number format") {
		p.numFmt(uint32(id), true, code, true)
	}
}

// numFmt adds a number format (ECMA-376 Part 1, 18.8.30) of the identifier
// and the code that are known.
func (p *part) numFmt(id uint32, hasID bool, code string, hasCode bool) {
	p.begin("numFmt", noEnd)
	if hasID {
		p.num("numFmtId", id)
	}
	if hasCode {
		p.set("formatCode", code)
	}
	p.end()
}

// knownFonts marks the fonts as known to the Excel that saved them ([MS-XLSB]
// 2.4.702 BrtKnownFonts), as an .xlsx does by an attribute of the fonts
// ([MS-XLSX] 2.6.1). The record comes after them, so the element has no
// attribute yet.
func (p *part) knownFonts() {
	fonts := p.open[len(p.open)-1].el
	if len(fonts.Attrs) == 0 {
		p.setNS(ooxml.NSX14ac, "knownFonts", "1")
		p.keepAttrs()
	}
}

// twips are how many twentieths of a point make one.
const twips = 20

// boldWeight is the weight from which a font is bold: those stored are 400
// and 700 ([MS-XLSB] 2.5.6 Bold), and the nearer of the two stands for
// another.
const boldWeight = 550

// scripts and schemes are the values of the vertAlign and the scheme of a font
// by their numbers, "" for the default ([MS-XLSB] 2.5.131 Script, 2.5.54
// FontScheme).
var (
	scripts = [...]string{"", "superscript", "subscript"}
	schemes = [...]string{"", "major", "minor"}
)

// underline returns the value of the u of a font, "" for none ([MS-XLSB]
// 2.5.157 Underline).
func underline(v uint16) string {
	switch v {
	case 1:
		return "single"
	case 2:
		return "double"
	case 0x21:
		return "singleAccounting"
	case 0x22:
		return "doubleAccounting"
	}
	return ""
}

// font reads a font ([MS-XLSB] 2.4.690 BrtFont). What it does not have, an
// .xlsx leaves out.
func (p *part) font(f *fields) {
	const (
		italic = 1 << 1
		strike = 1 << 3
	)
	height, flags, weight, script, line := f.u16(), f.u16(), f.u16(), f.u16(), f.u8()
	f.skip(3) // the family, the character set and a byte without a use
	c := f.color()
	scheme := f.u8()
	name, _ := f.text()
	p.begin("font", noEnd)
	defer p.end()
	if f.short {
		return
	}
	if weight >= boldWeight {
		p.begin("b", noEnd)
		p.end()
	}
	if flags&italic != 0 {
		p.begin("i", noEnd)
		p.end()
	}
	if flags&strike != 0 {
		p.begin("strike", noEnd)
		p.end()
	}
	p.leafIf("u", underline(uint16(line)))
	p.leafIf("vertAlign", named(scripts[:], script))
	p.leaf("sz", double(float64(height)/twips))
	p.color("color", c)
	p.leaf("name", name)
	p.leafIf("scheme", named(schemes[:], scheme))
}

// leafIf adds the element name whose val attribute is v, unless v is the
// default, "".
func (p *part) leafIf(name, v string) {
	if v != "" {
		p.leaf(name, v)
	}
}

// color is a color of a record: a BrtColor ([MS-XLSB] 2.4.337), or the
// XFPropColor (2.5.161) of the same eight bytes.
type color struct {
	kind  uint8
	index uint8
	tint  int16
	rgba  [4]byte
}

// The kinds of a color. An XFPropColor may be unset too, which no element
// says.
const (
	colorAuto = iota
	colorIndexed
	colorRGB
	colorTheme
)

func (f *fields) color() color {
	c := color{kind: f.u8() >> 1, index: f.u8(), tint: int16(f.u16())} //nolint:gosec // the bits of a signed field
	copy(c.rgba[:], f.take(len(c.rgba)))
	return c
}

// color adds the color c as the element name (ECMA-376 Part 1, 18.8.19). Its
// theme index counts as that of an .xlsx does, whatever the specification
// names the first four.
//
// # Corpus evidence
//
//   - poi/xlsb: sample.xlsb and its .xlsx twin give the theme colors of
//     their fonts the same index: 1, the text, for those of the Normal style.
func (p *part) color(name string, c color) { p.colorNS(ooxml.NSSpreadsheet, name, c) }

// colorNS adds the color c as the element space:name.
func (p *part) colorNS(space, name string, c color) {
	if c.kind > colorTheme {
		return
	}
	p.beginNS(space, name, noEnd)
	switch c.kind {
	case colorAuto:
		p.set("auto", "1")
	case colorIndexed:
		p.num("indexed", uint32(c.index))
	case colorRGB:
		p.set("rgb", argb(c.rgba[3], c.rgba[0], c.rgba[1], c.rgba[2]))
	case colorTheme:
		p.num("theme", uint32(c.index))
	}
	if c.tint != 0 {
		const full = 1<<15 - 1
		p.real("tint", float64(c.tint)/full)
	}
	p.end()
}

// argb returns a color as an ST_UnsignedIntHex.
func argb(a, r, g, b byte) string {
	const upper = 0xDF
	var out [8]byte
	hex.Encode(out[:], []byte{a, r, g, b})
	for i, c := range out {
		if c >= 'a' {
			out[i] = c & upper
		}
	}
	return string(out[:])
}

// patterns are the patterns of a fill by their numbers ([MS-XLSB] 2.5.51
// FillPattern; ECMA-376 Part 1, 18.18.55).
var patterns = [...]string{
	"none", "solid", "mediumGray", "darkGray", "lightGray", "darkHorizontal", "darkVertical", "darkDown", "darkUp", "darkGrid",
	"darkTrellis", "lightHorizontal", "lightVertical", "lightDown", "lightUp", "lightGrid", "lightTrellis", "gray125", "gray0625",
}

// gradientFill is the pattern of a gradient ([MS-XLSB] 2.4.681 BrtFill, fls).
const gradientFill = 0x28

// fill reads a fill ([MS-XLSB] 2.4.681 BrtFill), a pattern or a gradient.
func (p *part) fill(f *fields) {
	pattern := f.u32()
	fore, back := f.color(), f.color()
	p.begin("fill", noEnd)
	defer p.end()
	if pattern != gradientFill {
		if !f.short {
			p.patternFill(named(patterns[:], pattern), &fore, &back)
		}
		return
	}
	g := f.gradient()
	const stopSize = 16
	n := min(f.u32(), uint32(len(f.b)/stopSize)) //nolint:gosec // fits uint32: a record is shorter than 2^28 bytes
	if f.short {
		return
	}
	p.gradient(g)
	for range n {
		c := f.color()
		p.stop(f.xnum(), c)
	}
	p.end()
}

// patternFill adds a pattern with those of its colors that are not nil.
func (p *part) patternFill(pattern string, fore, back *color) {
	p.begin("patternFill", noEnd)
	if pattern != "" {
		p.set("patternType", pattern)
	}
	if fore != nil {
		p.color("fgColor", *fore)
	}
	if back != nil {
		p.color("bgColor", *back)
	}
	p.end()
}

// gradientValues are the kind, the angle and the inner rectangle of a
// gradient.
type gradientValues struct {
	kind                             uint32
	degree, left, right, top, bottom float64
}

func (f *fields) gradient() gradientValues {
	return gradientValues{kind: f.u32(), degree: f.xnum(), left: f.xnum(), right: f.xnum(), top: f.xnum(), bottom: f.xnum()}
}

// gradient opens a gradient (ECMA-376 Part 1, 18.8.24), whose stops the
// caller adds.
func (p *part) gradient(g gradientValues) {
	p.begin("gradientFill", noEnd)
	if g.kind == 1 {
		p.set("type", "path")
	}
	for _, v := range [...]struct {
		name  string
		value float64
	}{{"degree", g.degree}, {"left", g.left}, {"right", g.right}, {"top", g.top}, {"bottom", g.bottom}} {
		if v.value != 0 {
			p.real(v.name, v.value)
		}
	}
}

// stop adds a stop of the gradient open.
func (p *part) stop(position float64, c color) {
	p.begin("stop", noEnd)
	p.real("position", position)
	p.color("color", c)
	p.end()
}

// lines are the lines of a border by their numbers, "" for none ([MS-XLSB]
// 2.5.8 BorderStyle; ECMA-376 Part 1, 18.18.3).
var lines = [...]string{
	"", "thin", "medium", "dashed", "dotted", "thick", "double", "hair", "mediumDashed", "dashDot", "mediumDashDot", "dashDotDot",
	"mediumDashDotDot", "slantDashDot",
}

// borderSide is a side of a border.
type borderSide struct {
	line  uint16
	color color
}

// side adds a side of the border open. Excel leaves the color out of a side
// without a line, which a record stores all the same.
func (p *part) side(name string, s borderSide) {
	if line := named(lines[:], s.line); line != "" {
		p.begin(name, noEnd)
		p.set("style", line)
		p.color("color", s.color)
		p.end()
	}
}

// border reads a border ([MS-XLSB] 2.4.314 BrtBorder).
func (p *part) border(f *fields) {
	const (
		diagonalDown = 1 << 0
		diagonalUp   = 1 << 1
	)
	flags := f.u8()
	var sides [5]borderSide
	for i := range sides { // [MS-XLSB] 2.5.5 Blxf
		sides[i] = borderSide{line: f.u16(), color: f.color()}
	}
	p.begin("border", noEnd)
	defer p.end()
	if f.short {
		return
	}
	p.flag("diagonalUp", flags&diagonalUp != 0)
	p.flag("diagonalDown", flags&diagonalDown != 0)
	top, bottom, left, right, diagonal := sides[0], sides[1], sides[2], sides[3], sides[4]
	p.side("left", left)
	p.side("right", right)
	p.side("top", top)
	p.side("bottom", bottom)
	p.side("diagonal", diagonal)
}

// horizontals, verticals and readingOrders are the alignments of a cell by
// their numbers, "" for the default ([MS-XLSB] 2.5.74 HorizAlign, 2.5.158
// VertAlign).
var (
	horizontals = [...]string{"", "left", "center", "right", "fill", "justify", "centerContinuous", "distributed"}
	verticals   = [...]string{"top", "center", "", "justify", "distributed"}
)

// format reads the format of cells or of a cell style ([MS-XLSB] 2.4.878
// BrtXF).
//
// An .xlsx leaves out the alignments that are the default, and with them the
// element: the reader of a workbook aligns a turned text whose format does
// not name its alignment by its angle, and the record cannot say whether
// general was named. So it leaves out the angle 254 as well, of a text that
// follows its context, which no .xlsx can say (ECMA-376 Part 1, 18.8.1 stops
// at 180, but for 255).
func (p *part) format(f *fields) {
	const (
		noParent         = 0xFFFF
		alignmentBits    = 3
		alignmentMask    = 1<<alignmentBits - 1
		wrap             = 1 << 6
		shrink           = 1 << 8
		hidden           = 1 << 13
		readingOrderFrom = 10
		readingOrderMask = 1<<2 - 1
		contextRotation  = 254
	)
	parent := f.u16()
	number, font, fill, border := f.u16(), f.u16(), f.u16(), f.u16()
	rotation, indent, flags := f.u8(), f.u8(), f.u32()
	p.begin("xf", noEnd)
	defer p.end()
	if f.short {
		return
	}
	p.num("numFmtId", uint32(number))
	p.num("fontId", uint32(font))
	p.num("fillId", uint32(fill))
	p.num("borderId", uint32(border))
	if parent != noParent {
		p.num("xfId", uint32(parent))
	}
	if rotation == contextRotation {
		rotation = 0
	}
	horizontal := named(horizontals[:], flags&alignmentMask)
	vertical := named(verticals[:], flags>>alignmentBits&alignmentMask)
	reading := flags >> readingOrderFrom & readingOrderMask
	if horizontal != "" || vertical != "" || rotation != 0 || indent != 0 || reading != 0 || flags&(wrap|shrink) != 0 {
		p.begin("alignment", noEnd)
		if horizontal != "" {
			p.set("horizontal", horizontal)
		}
		if vertical != "" {
			p.set("vertical", vertical)
		}
		if rotation != 0 {
			p.num("textRotation", uint32(rotation))
		}
		p.flag("wrapText", flags&wrap != 0)
		if indent != 0 {
			p.num("indent", uint32(indent))
		}
		p.flag("shrinkToFit", flags&shrink != 0)
		if reading != 0 {
			p.num("readingOrder", reading)
		}
		p.end()
	}
	if flags&hidden != 0 {
		p.begin("protection", noEnd)
		p.set("hidden", "1")
		p.end()
	}
}

// cellStyle reads a cell style ([MS-XLSB] 2.4.811 BrtStyle): the number of a
// built-in one counts for that one alone.
func (p *part) cellStyle(f *fields) {
	const builtin = 1 << 0
	format, flags, id := f.u32(), f.u16(), f.u8()
	f.skip(1) // the level of an outline style
	name, _ := f.text()
	p.begin("cellStyle", noEnd)
	defer p.end()
	if f.short {
		return
	}
	p.set("name", name)
	p.num("xfId", format)
	if flags&builtin != 0 {
		p.num("builtinId", uint32(id))
	}
}

// tableStyle opens a table style ([MS-XLSB] 2.4.283 BrtBeginTableStyle).
func (p *part) tableStyle(f *fields) {
	const (
		forPivots = 1 << 1
		forTables = 1 << 2
	)
	flags := f.u16()
	f.skip(4) // the count of its elements
	name, _ := f.text()
	if !p.in("tableStyles") {
		return
	}
	p.begin("tableStyle", brtEndTableStyle)
	if f.short {
		return
	}
	p.set("name", name)
	// Both are true when an .xlsx leaves them out.
	if flags&forPivots == 0 {
		p.set("pivot", "0")
	}
	if flags&forTables == 0 {
		p.set("table", "0")
	}
}

// tableStyleElements are the parts of a table a style formats by their
// numbers ([MS-XLSB] 2.5.150 TSEType; ECMA-376 Part 1, 18.18.79). Those past
// them are of slicers and timelines.
var tableStyleElements = [...]string{
	"wholeTable", "headerRow", "totalRow", "firstColumn", "lastColumn", "firstRowStripe", "secondRowStripe", "firstColumnStripe",
	"secondColumnStripe", "firstHeaderCell", "lastHeaderCell", "firstTotalCell", "lastTotalCell", "firstSubtotalColumn",
	"secondSubtotalColumn", "thirdSubtotalColumn", "firstSubtotalRow", "secondSubtotalRow", "thirdSubtotalRow", "blankRow",
	"firstColumnSubheading", "secondColumnSubheading", "thirdColumnSubheading", "firstRowSubheading", "secondRowSubheading",
	"thirdRowSubheading", "pageFieldLabels", "pageFieldValues",
}

// tableStyleElement reads the format of one part of a table ([MS-XLSB]
// 2.4.850 BrtTableStyleElement).
func (p *part) tableStyleElement(f *fields) {
	what, size, format := f.u32(), f.u32(), f.u32()
	name := named(tableStyleElements[:], what)
	if f.short || name == "" || !p.in("tableStyle") {
		return
	}
	p.begin("tableStyleElement", noEnd)
	p.set("type", name)
	if size != 1 {
		p.num("size", size)
	}
	p.num("dxfId", format)
	p.end()
}

// paletteColor reads a color of the palette ([MS-XLSB] 2.4.697
// BrtIndexedColor), whose alpha an .xlsx writes as 0.
func (p *part) paletteColor(f *fields) {
	r, g, b := f.u8(), f.u8(), f.u8()
	if !p.in("indexedColors") {
		return
	}
	p.begin("rgbColor", noEnd)
	if !f.short {
		p.set("rgb", argb(0, r, g, b))
	}
	p.end()
}

// property is a formatting property of a differential format ([MS-XLSB]
// 2.5.159 XFProp).
type property uint16

const (
	propPattern property = iota
	propFore
	propBack
	propGradient
	propStop
	propTextColor
	propTop
	propBottom
	propLeft
	propRight
	propDiagonal
	propVertical
	propHorizontal
	propDiagonalUp
	propDiagonalDown

	propFontName   property = 0x18
	propBold       property = 0x19
	propUnderline  property = 0x1A
	propScript     property = 0x1B
	propItalic     property = 0x1C
	propStrike     property = 0x1D
	propFontSize   property = 0x24
	propScheme     property = 0x25
	propFormatCode property = 0x26
	propFormat     property = 0x29
	propCount      property = 0x2D
)

// properties are the bytes of each property a differential format sets, nil
// for the others, and the stops of its gradient.
type properties struct {
	of    [propCount][]byte
	stops [][]byte
}

// get returns the fields of the property v, false when it is not set.
func (s *properties) get(v property) (*fields, bool) {
	b := s.of[v]
	return &fields{b: b}, b != nil
}

// properties reads an XFProps ([MS-XLSB] 2.5.164). A property of a size it
// cannot have ends them.
func (f *fields) properties() *properties {
	const header = 4
	s := &properties{}
	f.skip(2)
	for range f.u16() {
		typ, size := property(f.u16()), int(f.u16())
		b := f.take(size - header)
		if b == nil {
			break
		}
		if typ == propStop {
			s.stops = append(s.stops, b)
		} else if typ < propCount {
			s.of[typ] = b
		}
	}
	return s
}

// differential reads a differential format ([MS-XLSB] 2.4.359 BrtDXF) into
// its font, number format, fill and border (ECMA-376 Part 1, 18.8.14), each
// of which holds the properties the format sets and no other. Its alignment
// and its protection are left out: no reader of a workbook applies them.
func (p *part) differential(space string, f *fields) {
	f.skip(2) // whether the borders may lie within a range
	s := f.properties()
	p.beginNS(space, "dxf", noEnd)
	defer p.end()
	p.differentialFont(s)
	id, hasID := s.get(propFormat)
	code, hasCode := s.get(propFormatCode)
	if hasID || hasCode {
		// [MS-XLS] 2.5.126: the characters after their number.
		text := xstring(code.units(uint64(code.u16())))
		p.numFmt(uint32(id.u16()), hasID, text, hasCode)
	}
	p.differentialFill(s)
	p.differentialBorder(s)
}

// differentialFont adds the font of a differential format, if it sets one.
func (p *part) differentialFont(s *properties) {
	set := false
	begin := func(v property) (*fields, bool) {
		f, ok := s.get(v)
		if ok && !set {
			set = true
			p.begin("font", noEnd)
		}
		return f, ok
	}
	// toggle adds a property that a format may also turn off.
	toggle := func(name string, on bool) {
		p.begin(name, noEnd)
		if !on {
			p.set("val", "0")
		}
		p.end()
	}
	if f, ok := begin(propBold); ok {
		toggle("b", f.u16() >= boldWeight)
	}
	if f, ok := begin(propItalic); ok {
		toggle("i", f.u8() != 0)
	}
	if f, ok := begin(propStrike); ok {
		toggle("strike", f.u8() != 0)
	}
	if f, ok := begin(propUnderline); ok {
		line := underline(f.u16())
		if line == "" {
			line = "none"
		}
		p.leaf("u", line)
	}
	if f, ok := begin(propScript); ok {
		script := named(scripts[:], f.u16())
		if script == "" {
			script = "baseline"
		}
		p.leaf("vertAlign", script)
	}
	if f, ok := begin(propFontSize); ok {
		p.leaf("sz", double(float64(f.u32())/twips))
	}
	if f, ok := begin(propTextColor); ok {
		p.color("color", f.color())
	}
	if f, ok := begin(propFontName); ok {
		p.leaf("name", xstring(f.units(uint64(f.u16())))) // [MS-XLSB] 2.5.92 LPWideString
	}
	if f, ok := begin(propScheme); ok {
		p.leafIf("scheme", named(schemes[:], f.u8()))
	}
	if set {
		p.end()
	}
}

// differentialFill adds the fill of a differential format, if it sets one.
func (p *part) differentialFill(s *properties) {
	pattern, hasPattern := s.get(propPattern)
	fore, hasFore := s.get(propFore)
	back, hasBack := s.get(propBack)
	gradient, hasGradient := s.get(propGradient)
	switch {
	case hasGradient:
		p.begin("fill", noEnd)
		p.gradient(gradient.gradient())
		for _, b := range s.stops { // [MS-XLSB] 2.5.163 XFPropGradientStop
			f := &fields{b: b}
			f.skip(2)
			position := f.xnum()
			p.stop(position, f.color())
			if p.err != nil {
				return
			}
		}
		p.end()
		p.end()
	case hasPattern || hasFore || hasBack:
		p.begin("fill", noEnd)
		name := ""
		if hasPattern {
			name = named(patterns[:], pattern.u8())
		}
		var colors [2]*color
		if hasFore {
			c := fore.color()
			colors[0] = &c
		}
		if hasBack {
			c := back.color()
			colors[1] = &c
		}
		p.patternFill(name, colors[0], colors[1])
		p.end()
	}
}

// differentialBorder adds the border of a differential format, if it sets
// one.
func (p *part) differentialBorder(s *properties) {
	up, hasUp := s.get(propDiagonalUp)
	down, hasDown := s.get(propDiagonalDown)
	set := hasUp || hasDown
	for v := propTop; v <= propHorizontal; v++ {
		_, ok := s.get(v)
		set = set || ok
	}
	if !set {
		return
	}
	p.begin("border", noEnd)
	p.flag("diagonalUp", up.u8() != 0)
	p.flag("diagonalDown", down.u8() != 0)
	for _, side := range [...]struct {
		name string
		of   property
	}{
		{"left", propLeft},
		{"right", propRight},
		{"top", propTop},
		{"bottom", propBottom},
		{"diagonal", propDiagonal},
		{"vertical", propVertical},
		{"horizontal", propHorizontal},
	} {
		if f, ok := s.get(side.of); ok { // [MS-XLSB] 2.5.160 XFPropBorder
			c := f.color()
			p.side(side.name, borderSide{line: f.u16(), color: c})
		}
	}
	p.end()
}
