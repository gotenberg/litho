package xlsx_test

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
)

// This file writes the conditional formats and the sparklines of a sheet as
// Excel saves them in an .xlsb, for the writer of binarywriter_test.go: those
// of 2007 in records of their own, and those of 2010, which an .xlsx holds in
// its extLst, between the records of a future one ([MS-XLSB] 2.1.6).

const (
	nsExcel2010 = "http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"
	noIndex     = uint32(math.MaxUint32)
)

// sheetFormats is where a conditional format stands.
type sheetFormats struct {
	// row and col are the first cell of the one being written, which is of
	// 2010 with future.
	row, col uint32
	future   bool
}

// ruleConditions are the numbers of what the type of a rule says of it
// ([MS-XLSB] 2.5.16).
var ruleConditions = map[string]uint32{
	"expression": 1, "uniqueValues": 7, "containsText": 8, "notContainsText": 8, "beginsWith": 8, "endsWith": 8,
	"containsBlanks": 9, "notContainsBlanks": 10, "containsErrors": 11, "notContainsErrors": 12, "duplicateValues": 0x1B,
}

// periodNumbers are the condition and the comparison of each period
// ([MS-XLSB] 2.5.16 and 2.5.12).
var periodNumbers = map[string][2]uint32{
	"today": {0x0F, 0}, "tomorrow": {0x10, 6}, "yesterday": {0x11, 1}, "last7Days": {0x12, 2}, "lastMonth": {0x13, 5},
	"nextMonth": {0x14, 8}, "thisWeek": {0x15, 3}, "nextWeek": {0x16, 7}, "lastWeek": {0x17, 4}, "thisMonth": {0x18, 9},
}

var comparisons = map[string]uint32{
	"between": 1, "notBetween": 2, "equal": 3, "notEqual": 4, "greaterThan": 5, "lessThan": 6, "greaterThanOrEqual": 7, "lessThanOrEqual": 8,
}

var iconSetNumbers = map[string]uint32{
	"NoIcons": noIndex, "3Arrows": 0, "3ArrowsGray": 1, "3Flags": 2, "3TrafficLights1": 3, "3TrafficLights2": 4, "3Signs": 5, "3Symbols": 6,
	"3Symbols2": 7, "4Arrows": 8, "4ArrowsGray": 9, "4RedToBlack": 10, "4Rating": 11, "4TrafficLights": 12, "5Arrows": 13, "5ArrowsGray": 14,
	"5Rating": 15, "5Quarters": 16, "3Stars": 17, "3Triangles": 18, "5Boxes": 19,
}

var thresholdNumbers = map[string]uint32{
	"num": 1, "min": 2, "max": 3, "percent": 4, "percentile": 5, "formula": 7, "autoMin": 8, "autoMax": 9,
}

// without takes the child k of n out of both forms, and says why.
func (w *binaryTwin) without(n, k *xmlNode, why string) {
	w.leave(why)
	n.kids = slices.DeleteFunc(n.kids, func(o *xmlNode) bool { return o == k })
}

// sqrfx returns the ranges of a format ([MS-XLSB] 2.5.156) and the first cell
// of the first one.
func sqrfx(s string) (fields []byte, row, col uint32, ok bool) {
	refs := strings.Fields(s)
	fields = le32(int64(len(refs)))
	for i, ref := range refs {
		a, ok := areaOf(ref)
		if !ok {
			return nil, 0, 0, false
		}
		if i == 0 {
			row, col = a[0], a[2]
		}
		for _, v := range a {
			fields = append(fields, le32(int64(v))...)
		}
	}
	return fields, row, col, len(refs) > 0
}

// futureHeader returns the header of a record of 2010
// ([MS-XLSB] 2.5.61) with the ranges or the formulas it holds.
func futureHeader(ranges []byte, formulas [][]byte) []byte {
	flags := int64(0)
	var out []byte
	if ranges != nil {
		flags |= 1 << 1
		out = slices.Concat(out, le32(1), le32(1<<1), ranges)
	}
	if len(formulas) > 0 {
		flags |= 1 << 2
		out = append(out, le32(int64(len(formulas)))...)
		for _, f := range formulas {
			out = append(out, le32(1<<1)...)
			out = append(out, f...)
		}
	}
	return slices.Concat(le32(flags), out)
}

// futureFormula returns a formula as the header holds it ([MS-XLSB]
// 2.5.98.9): its two lengths come first.
func futureFormula(rgce, rgcb []byte) []byte {
	return slices.Concat(le32(int64(len(rgce))), le32(int64(len(rgcb))), rgce, rgcb)
}

// formatTokens returns the tokens of a formula of a format, whose relative
// references count from its first cell.
func (w *binaryTwin) formatTokens(text string, at sheetFormats, class byte) (rgce, rgcb []byte, why string) {
	f := binaryFormula{book: &w.book, text: text, sheet: w.formulas.sheet, row: at.row, col: at.col, atRow: at.row, atCol: at.col, shared: true}
	return f.tokens(class)
}

// guid returns the sixteen bytes of a GUID in braces.
func guid(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(strings.Trim(strings.TrimSpace(s), "{}"), "-", ""))
	if err != nil || len(b) != 16 {
		return nil
	}
	slices.Reverse(b[0:4])
	slices.Reverse(b[4:6])
	slices.Reverse(b[6:8])
	return b
}

// conditionalFormats writes those of 2007 ([MS-XLSB] 2.4.34).
func (w *binaryTwin) conditionalFormats(r *recordWriter, root *xmlNode) {
	for _, cf := range root.all("conditionalFormatting") {
		ref, _ := cf.get("sqref")
		ranges, row, col, ok := sqrfx(ref)
		if !ok {
			w.without(root, cf, "a conditional format of no cells")
			continue
		}
		at := sheetFormats{row: row, col: col}
		rules := w.rules(cf, at)
		r.rec(461, uint32(len(cf.all("cfRule"))), bit(cf.yes("pivot", false), 0), ranges) //nolint:gosec // test data
		r.Write(rules)
		r.rec(462)
	}
}

// rules writes the rules of the format cf.
func (w *binaryTwin) rules(cf *xmlNode, at sheetFormats) []byte {
	var r recordWriter
	for _, rule := range cf.all("cfRule") {
		var one recordWriter
		if why := w.rule(&one, rule, at); why != "" {
			w.without(cf, rule, "a rule "+why)
			continue
		}
		r.Write(one.Bytes())
	}
	return r.Bytes()
}

// rule writes a rule ([MS-XLSB] 2.4.23 BrtBeginCFRule, 2.4.24
// BrtBeginCFRule14), or returns why no .xlsb says it.
func (w *binaryTwin) rule(r *recordWriter, n *xmlNode, at sheetFormats) string {
	kind, _ := n.get("type")
	condition, param, flags := ruleConditions[kind], uint32(0), uint32(0)
	text := any(null{})
	graphic := false
	iType := uint32(2)
	n.get("operator") // the type says it, but for a comparison
	switch kind {
	case "cellIs":
		operator, _ := n.get("operator")
		iType, param = 1, comparisons[operator]
		if param == 0 {
			return "of the comparison " + operator
		}
	case "containsText", "notContainsText", "beginsWith", "endsWith":
		param = uint32(slices.Index([]string{"containsText", "notContainsText", "beginsWith", "endsWith"}, kind)) //nolint:gosec // test data
		if _, ok := n.get("text"); !ok {
			return "on a text that it does not say"
		}
		text = n.orNull("text")
	case "timePeriod":
		period, _ := n.get("timePeriod")
		v, ok := periodNumbers[period]
		if !ok {
			return "of the period " + period
		}
		condition, param = v[0], v[1]
	case "aboveAverage":
		above, equal := n.yes("aboveAverage", true), n.yes("equalAverage", false)
		condition = map[[2]bool]uint32{{true, false}: 0x19, {false, false}: 0x1A, {true, true}: 0x1D, {false, true}: 0x1E}[[2]bool{above, equal}]
		if _, ok := n.get("stdDev"); ok {
			if param = uint32(n.whole("stdDev", 0)); param == 0 || equal { //nolint:gosec // test data
				return "of no deviation that names it"
			}
		}
		flags |= bit(above, 2)
	case "top10":
		iType, condition = 5, 5
		param = uint32(n.whole("rank", 10)) //nolint:gosec // test data
		flags |= bit(n.yes("bottom", false), 3) | bit(n.yes("percent", false), 4)
	case "colorScale", "dataBar", "iconSet":
		graphic = true
		iType = map[string]uint32{"colorScale": 3, "dataBar": 4, "iconSet": 6}[kind]
		condition = iType - 1
		if kind == "iconSet" {
			condition = 4
		}
	default:
		if condition == 0 {
			return "of the type " + kind
		}
	}
	flags |= bit(n.yes("stopIfTrue", false), 1)
	formulas, sizes, why := w.ruleFormulas(n, at, graphic)
	if why != "" {
		return why
	}
	format := noIndex
	if at.future {
		if d := n.child("dxf"); d != nil {
			format = uint32(len(w.formats)) //nolint:gosec // test data
			w.formats = append(w.formats, d)
		}
	} else if v := n.whole("dxfId", -1); v >= 0 && !graphic {
		format = uint32(v) //nolint:gosec // test data
	}
	head := []any{iType, condition, format, int32(n.whole("priority", -1)), param, uint32(0), uint32(0), uint16(flags), sizes} //nolint:gosec // test data
	var inside recordWriter
	if graphic {
		k := n.child(kind)
		if k == nil {
			return "without its " + kind
		}
		if why := w.graphic(&inside, k, at, n); why != "" {
			return why
		}
	}
	if at.future {
		id, has := n.get("id")
		b := guid(id)
		if b == nil {
			b = make([]byte, 16)
			has = false
		}
		r.rec(1048, futureHeader(nil, formulas), head, uint32(0), b, bit(has, 0), text)
		r.Write(inside.Bytes())
		r.rec(1049)
		return ""
	}
	if _, ok := n.get("priority"); !ok {
		return "without a priority"
	}
	r.rec(463, head, text, slices.Concat(formulas...))
	r.Write(inside.Bytes())
	for _, x := range n.child("extLst").all("ext") {
		if id := x.child("id"); id != nil {
			b := guid(id.data())
			if b == nil {
				return "that names no extension"
			}
			r.rec(35, uint32(0))
			r.rec(1146, uint32(0), b)
			r.rec(36)
		}
	}
	r.rec(464)
	return ""
}

// ruleFormulas returns the formulas of a rule as its record holds them, and
// the three sizes that say which there are: that of a color scale, a data bar
// or an icon set is the third.
func (w *binaryTwin) ruleFormulas(n *xmlNode, at sheetFormats, graphic bool) (formulas [][]byte, sizes [3]uint32, why string) {
	name := "formula"
	if at.future {
		name = "f"
	}
	for i, k := range n.all(name) {
		rgce, rgcb, why := w.formatTokens(k.data(), at, byValue)
		if why != "" {
			return nil, sizes, "whose formula has " + why
		}
		if i >= len(sizes) || graphic && i > 0 {
			return nil, sizes, "of too many formulas"
		}
		if graphic {
			i = 2
		}
		sizes[i] = uint32(len(rgce)) //nolint:gosec // test data
		if at.future {
			formulas = append(formulas, futureFormula(rgce, rgcb))
		} else {
			formulas = append(formulas, parsed(rgce, rgcb))
		}
	}
	return formulas, sizes, ""
}

// graphic writes the color scale, the data bar or the icon set n of rule.
func (w *binaryTwin) graphic(r *recordWriter, n *xmlNode, at sheetFormats, rule *xmlNode) string {
	future := at.future
	// The records of 2010 differ in their numbers and begin with a header.
	typ := func(old, later int) int {
		if future {
			return later
		}
		return old
	}
	var blank []byte
	if future {
		blank = le32(0)
	}
	var thresholds recordWriter
	for _, k := range n.all("cfvo") {
		if why := w.threshold(&thresholds, k, at, n.name == "iconSet"); why != "" {
			return why
		}
	}
	color := func(k *xmlNode) { r.rec(typ(564, 1055), blank, w.colorBytes(k, [8]byte{})) }
	switch n.name {
	case "colorScale":
		r.rec(typ(469, 1157), blank)
		r.Write(thresholds.Bytes())
		for _, k := range n.all("color") {
			color(k)
		}
		r.rec(typ(470, 1158))
	case "iconSet":
		set, ok := n.get("iconSet")
		if !ok {
			set = "3TrafficLights1"
		}
		number, ok := iconSetNumbers[set]
		if !ok || !future && number > 16 {
			return "of the icons " + set
		}
		icons := n.all("cfIcon")
		custom := n.yes("custom", false)
		if custom != (len(icons) > 0) {
			return "of chosen icons that it has none of"
		}
		n.get("percent")
		r.rec(typ(465, 1052), blank, number, uint16(bit(future && custom, 0)|bit(!n.yes("showValue", true), 1)|bit(n.yes("reverse", false), 2)))
		r.Write(thresholds.Bytes())
		for _, k := range icons {
			set, _ := k.get("iconSet")
			number, ok := iconSetNumbers[set]
			if !ok {
				return "of the icons " + set
			}
			icon := uint32(k.whole("iconId", 0)) //nolint:gosec // test data
			if number == noIndex {
				icon = noIndex
			}
			r.rec(1112, uint32(0), number, icon)
		}
		r.rec(typ(466, 1155))
	case "dataBar":
		shortest, longest := byte(n.whole("minLength", 10)), byte(n.whole("maxLength", 90)) //nolint:gosec // test data
		value := byte(bit(n.yes("showValue", true), 0))
		if !future {
			r.rec(467, shortest, longest, value)
			r.Write(thresholds.Bytes())
			color(n.child("color"))
			r.rec(468)
			return ""
		}
		direction, _ := n.get("direction")
		axis, _ := n.get("axisPosition")
		border := n.yes("border", false)
		own := !n.yes("negativeBarColorSameAsPositive", false) && n.child("negativeFillColor") != nil
		ownBorder := !n.yes("negativeBarBorderColorSameAsPositive", true)
		axes := map[string]byte{"middle": 1, "none": 2}[axis]
		_, alone := rule.get("priority")
		names := []string{}
		for _, c := range []struct {
			name string
			has  bool
		}{{"fillColor", alone}, {"borderColor", border}, {"negativeFillColor", own}, {"negativeBorderColor", border && ownBorder}, {"axisColor", axes != 2}} {
			switch {
			case !c.has:
			case n.child(c.name) == nil:
				return "of a data bar without its " + c.name
			default:
				names = append(names, c.name)
			}
		}
		r.rec(1051, blank, shortest, longest, value, map[string]byte{"leftToRight": 1, "rightToLeft": 2}[direction], axes,
			uint16(bit(border, 0)|bit(n.yes("gradient", true), 1)|bit(own, 2)|bit(ownBorder, 3)))
		r.Write(thresholds.Bytes())
		for _, name := range names {
			color(n.child(name))
		}
		r.rec(1156)
		for _, name := range []string{"fillColor", "borderColor", "negativeFillColor", "negativeBorderColor", "axisColor"} {
			if k := n.child(name); k != nil && !slices.Contains(names, name) {
				w.without(n, k, "a color of a data bar that draws nothing in it")
			}
		}
	}
	return ""
}

// threshold writes a value of a rule ([MS-XLSB] 2.4.334 BrtCFVO, 2.4.335
// BrtCFVO14).
func (w *binaryTwin) threshold(r *recordWriter, n *xmlNode, at sheetFormats, icon bool) string {
	kind, _ := n.get("type")
	number, ok := thresholdNumbers[kind]
	if !ok || !at.future && number > 7 {
		return "of the threshold " + kind
	}
	text, has := n.get("val")
	if at.future {
		if f := n.child("f"); f != nil {
			text, has = f.data(), true
		}
	}
	above := !n.yes("gte", true)
	if above && !icon {
		return "of a threshold that is no icon's and says gte"
	}
	var formulas [][]byte
	size, value := uint32(0), 0.0
	switch kind {
	case "min", "max", "autoMin", "autoMax":
	default:
		if !has {
			return "of a threshold without a value"
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if value = v; err == nil && kind != "formula" {
			break
		}
		rgce, rgcb, why := w.formatTokens(text, at, byValue)
		if why != "" {
			return "whose threshold has " + why
		}
		value, size = 0, uint32(len(rgce)) //nolint:gosec // test data
		if at.future {
			formulas = append(formulas, futureFormula(rgce, rgcb))
		} else {
			formulas = append(formulas, parsed(rgce, rgcb))
		}
	}
	rest := []any{number, value, bit(icon, 0), bit(!above, 0), size}
	if at.future {
		r.rec(1050, futureHeader(nil, formulas), rest)
	} else {
		r.rec(471, rest, slices.Concat(formulas...))
	}
	return ""
}

// extensions writes those of the sheet: its formats of 2010 and its
// sparklines. Its other ones, which no page shows, are written in neither
// form.
func (w *binaryTwin) extensions(r *recordWriter, root *xmlNode) {
	for _, x := range root.child("extLst").all("ext") {
		if k := x.child("conditionalFormattings"); k != nil && k.space == nsExcel2010 {
			r.rec(35, uint32(0))
			r.rec(1135)
			for _, cf := range k.all("conditionalFormatting") {
				ranges, row, col, ok := sqrfx(cf.child("sqref").data())
				if !ok {
					w.without(k, cf, "a conditional format of no cells")
					continue
				}
				rules := w.rules(cf, sheetFormats{row: row, col: col, future: true})
				r.rec(1046, futureHeader(ranges, nil), uint32(len(cf.all("cfRule"))), bit(cf.yes("pivot", false), 0)) //nolint:gosec // test data
				r.Write(rules)
				r.rec(1047)
			}
			r.rec(1136)
			r.rec(36)
		}
		if k := x.child("sparklineGroups"); k != nil && k.space == nsExcel2010 {
			r.rec(35, uint32(0))
			r.rec(1058)
			for _, g := range k.all("sparklineGroup") {
				w.sparklineGroup(r, g)
			}
			r.rec(1059)
			r.rec(36)
		}
	}
}

// reference returns the header of a sparkline or of a group of them, whose
// formula is a reference, and false for one with another formula.
func (w *binaryTwin) reference(n *xmlNode, ranges []byte) ([]byte, bool) {
	f := n.child("f")
	if f == nil {
		return futureHeader(ranges, nil), true
	}
	rgce, rgcb, why := w.formatTokens(f.data(), sheetFormats{}, byRef)
	if why != "" {
		return nil, false
	}
	return futureHeader(ranges, [][]byte{futureFormula(rgce, rgcb)}), true
}

// sparklineGroup writes a group of sparklines ([MS-XLSB] 2.4.228).
func (w *binaryTwin) sparklineGroup(r *recordWriter, n *xmlNode) {
	head, ok := w.reference(n, nil)
	if !ok {
		n.kids = slices.DeleteFunc(n.kids, func(k *xmlNode) bool { return k.name == "f" })
		w.leave("a sparkline group of dates that are no reference")
		head = futureHeader(nil, nil)
	}
	kind, _ := n.get("type")
	empty, ok := n.get("displayEmptyCellsAs")
	if !ok {
		// The schema says it is zero, and the reader of an .xlsx leaves a gap.
		w.leave("a sparkline group that does not say what it draws for an empty cell")
		empty = "gap"
	}
	highest, _ := n.get("maxAxisType")
	lowest, _ := n.get("minAxisType")
	flags := bit(n.yes("dateAxis", false), 0) | map[string]uint32{"zero": 0, "gap": 1, "span": 2}[empty]<<1 | bit(n.yes("markers", false), 3) |
		bit(n.yes("high", false), 4) | bit(n.yes("low", false), 5) | bit(n.yes("first", false), 6) | bit(n.yes("last", false), 7) |
		bit(n.yes("negative", false), 8) | bit(n.yes("displayXAxis", false), 9) | bit(n.yes("displayHidden", false), 10) |
		bit(highest == "" || highest == "individual", 11) | bit(lowest == "" || lowest == "individual", 12) |
		bit(highest == "group", 13) | bit(lowest == "group", 14) | bit(n.yes("rightToLeft", false), 15)
	fields := []any{head, uint16(flags)} //nolint:gosec // test data
	for _, name := range []string{"colorSeries", "colorNegative", "colorAxis", "colorMarkers", "colorFirst", "colorLast", "colorHigh", "colorLow"} {
		k := n.child(name)
		if k == nil {
			w.leave("a sparkline group without a color")
			k = &xmlNode{space: n.space, prefix: n.prefix, name: name, attrs: []xmlAttr{{name: "rgb", value: "FF376092"}}}
			n.kids = append([]*xmlNode{k}, n.kids...)
		}
		fields = append(fields, w.colorBytes(k, [8]byte{}))
	}
	r.rec(1041, append(fields, n.float("manualMax", 0), n.float("manualMin", 0), n.float("lineWeight", 0.75),
		map[string]uint32{"column": 1, "stacked": 2}[kind])...)
	r.rec(1056)
	lines := n.child("sparklines")
	for _, k := range lines.all("sparkline") {
		ranges, _, _, ok := sqrfx(k.child("sqref").data())
		head, good := w.reference(k, ranges)
		if !ok || !good {
			w.without(lines, k, "a sparkline of no reference")
			continue
		}
		r.rec(1043, head)
	}
	r.rec(1057)
	r.rec(1042)
}

// futureFormats writes the differential formats the rules of 2010 name
// ([MS-XLSB] 2.1.7.50 DXF14S).
func (w *binaryTwin) futureFormats(r *recordWriter) {
	if len(w.formats) == 0 {
		return
	}
	r.rec(35, uint32(0))
	r.rec(1172, uint32(0), uint32(len(w.formats))) //nolint:gosec // test data
	for _, n := range w.formats {
		r.rec(1171, append([]any{uint32(0)}, w.dxfFields(n)...)...)
	}
	r.rec(1173)
	r.rec(36)
}
