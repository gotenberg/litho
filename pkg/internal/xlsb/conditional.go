package xlsb

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// The formats that depend on the values of the cells come in two forms: those
// of Excel 2007 among the records of the sheet, and those of Excel 2010 in an
// extension of it ([extension]), whose records say the same fields after a
// header that holds their ranges and their formulas.

// conditionalFormats reads a record of a conditional format.
func (p *part) conditionalFormats(typ recordType, f *fields) {
	switch typ {
	case brtBeginConditionalFormatting: // [MS-XLSB] 2.4.34
		n := f.u32()
		f.skip(4)
		ranges, first := f.ranges()
		if ranges == "" && !f.short {
			return
		}
		p.section("conditionalFormatting", brtEndConditionalFormatting)
		p.conditionalFormat(ooxml.NSSpreadsheet, n, f.short)
		p.set("sqref", cmp.Or(ranges, firstCell))
		p.formatAt = first
	case brtBeginCFRule: // [MS-XLSB] 2.4.23
		r := f.rule()
		r.text, _ = f.text()
		for i := range r.formulas {
			if r.formulas[i].given {
				r.formulas[i].tokens, r.formulas[i].extra = f.formula()
			}
		}
		p.rule(ooxml.NSSpreadsheet, &r, brtEndCFRule, f.short)
	case brtBeginColorScale: // [MS-XLSB] 2.4.28
		p.ofRule(ooxml.NSSpreadsheet, "colorScale", brtEndColorScale)
	case brtBeginDatabar: // [MS-XLSB] 2.4.43
		if p.ofRule(ooxml.NSSpreadsheet, "dataBar", brtEndDatabar) {
			p.barLengths(f)
		}
	case brtBeginIconSet: // [MS-XLSB] 2.4.91
		p.iconSet(ooxml.NSSpreadsheet, f, brtEndIconSet)
	case brtCFVO: // [MS-XLSB] 2.4.334
		t := f.threshold()
		if t.formula.given {
			t.formula.tokens, t.formula.extra = f.formula()
		}
		p.threshold(ooxml.NSSpreadsheet, &t, f.short)
	case brtColor: // [MS-XLSB] 2.4.337
		if c := f.color(); p.in("colorScale") || p.in("dataBar") {
			p.damagedRule = p.damagedRule || f.short
			p.color("color", c)
		}
	}
}

// conditionalFormats14 reads a record of a conditional format of the extension
// of Excel 2010 ([MS-XLSX] 2.6.30).
func (p *part) conditionalFormats14(typ recordType, f *fields) {
	switch typ {
	case brtBeginConditionalFormattings: // [MS-XLSB] 2.4.36
		if p.extension("{78C0D931-6437-407d-A8EE-F0AAD7539E65}") {
			p.beginNS(ooxml.NSX14, "conditionalFormattings", brtEndConditionalFormattings)
		}
	case brtBeginConditionalFormatting14: // [MS-XLSB] 2.4.35
		h := f.futureHeader()
		n := f.u32()
		if h.ranges == "" && !f.short || !p.in("conditionalFormattings") {
			return
		}
		p.beginNS(ooxml.NSX14, "conditionalFormatting", brtEndConditionalFormatting14)
		p.conditionalFormat(ooxml.NSX14, n, f.short)
		p.textLeaf(ooxml.NSXM, "sqref", cmp.Or(h.ranges, firstCell))
		p.atEnd(p.takeLast())
		p.formatAt = h.first
	case brtBeginCFRule14: // [MS-XLSB] 2.4.24
		h := f.futureHeader()
		r := f.rule()
		f.skip(4)
		id := f.guid()
		if f.u32() != 0 {
			r.id = id
		}
		r.text, _ = f.text()
		damaged := f.short
		for i := range r.formulas {
			damaged = damaged || r.formulas[i].given != h.formulas[i].given
		}
		r.formulas = h.formulas
		p.rule(ooxml.NSX14, &r, brtEndCFRule14, damaged)
	case brtBeginColorScale14: // [MS-XLSB] 2.4.29
		p.ofRule(ooxml.NSX14, "colorScale", brtEndColorScale14)
	case brtBeginDatabar14:
		p.dataBar14(f)
	case brtBeginIconSet14: // [MS-XLSB] 2.4.92
		f.skip(blankHeader)
		p.iconSet(ooxml.NSX14, f, brtEndIconSet14)
	case brtCFVO14: // [MS-XLSB] 2.4.335
		h := f.futureHeader()
		t := f.threshold()
		damaged := f.short || t.formula.given && !h.formulas[0].given
		if t.formula.given {
			t.formula = h.formulas[0]
		}
		p.threshold(ooxml.NSX14, &t, damaged)
	case brtColor14: // [MS-XLSB] 2.4.338
		f.skip(blankHeader)
		p.color14(f)
	case brtCFIcon: // [MS-XLSB] 2.4.332
		f.skip(blankHeader)
		p.icon(f)
	case brtCFRuleExt: // [MS-XLSB] 2.4.333
		f.skip(blankHeader)
		p.ruleExtension(f)
	}
}

// ruleState is what is known of the conditional format and of the rule open.
type ruleState struct {
	// formatAt is the first cell of the format.
	formatAt cellPlace
	// barExtends says that the rule tells more of the data bar of another, and
	// barColors what the next colors of the bar are of.
	barExtends bool
	barColors  []string
	// damagedFormat and damagedRule say that what the records tell of the
	// format or of the rule does not hold together.
	damagedFormat, damagedRule bool
}

// The kinds of a rule ([MS-XLSB] 2.5.18 CFType).
const (
	ruleCellIs = 1 + iota
	ruleExpression
	ruleColorScale
	ruleDataBar
	ruleTop
	ruleIconSet
)

// The flags of a rule ([MS-XLSB] 2.4.23 BrtBeginCFRule).
const (
	ruleStop    = 1 << 1
	ruleAbove   = 1 << 2
	ruleBottom  = 1 << 3
	rulePercent = 1 << 4
)

// The conditions of a rule ([MS-XLSB] 2.5.16 CFTemp), those from [whenUnique] on
// and [whenFormula] of a [ruleExpression].
const (
	whenFormula           = 0x01
	whenScale             = 0x02
	whenBar               = 0x03
	whenIcon              = 0x04
	whenTop               = 0x05
	whenUnique            = 0x07
	whenText              = 0x08
	whenBlank             = 0x09
	whenNotBlank          = 0x0A
	whenError             = 0x0B
	whenNoError           = 0x0C
	whenToday             = 0x0F // the first of timePeriods
	whenAboveAverage      = 0x19
	whenBelowAverage      = 0x1A
	whenDuplicate         = 0x1B
	whenEqualAboveAverage = 0x1D
	whenEqualBelowAverage = 0x1E
)

// The values of a rule's attributes by their numbers.
var (
	// timePeriods are in the order of the conditions ([MS-XLSB] 2.5.16;
	// ECMA-376 Part 1, 18.18.82).
	timePeriods = [...]string{
		"today", "tomorrow", "yesterday", "last7Days", "lastMonth", "nextMonth", "thisWeek", "nextWeek", "lastWeek", "thisMonth",
	}
	// ruleOperators are those of a comparison with the value of the cell
	// ([MS-XLSB] 2.5.15 CFOper; ECMA-376 Part 1, 18.18.15).
	ruleOperators = [...]string{
		"", "between", "notBetween", "equal", "notEqual", "greaterThan", "lessThan", "greaterThanOrEqual", "lessThanOrEqual",
	}
	// textRules are the types of a rule on the text of the cell, and
	// textOperators their operators ([MS-XLSB] 2.5.17 CFTextOper; ECMA-376
	// Part 1, 18.18.12 and 18.18.15).
	textRules     = [...]string{"containsText", "notContainsText", "beginsWith", "endsWith"}
	textOperators = [...]string{"containsText", "notContains", "beginsWith", "endsWith"}
	// thresholds are the types of a threshold ([MS-XLSB] 2.5.20 CFVOType14,
	// 2.5.19 CFVOtype; ECMA-376 Part 1, 18.18.13; [MS-XLSX] 2.7.6).
	thresholds = [...]string{"", "num", "min", "max", "percent", "percentile", "", "formula", "autoMin", "autoMax"}
	// iconSets are the sets of icons ([MS-XLSB] 2.5.87 KPISets14, 2.5.86
	// KPISets; ECMA-376 Part 1, 18.18.42; [MS-XLSX] 2.7.10).
	iconSets = [...]string{
		"3Arrows", "3ArrowsGray", "3Flags", "3TrafficLights1", "3TrafficLights2", "3Signs", "3Symbols", "3Symbols2", "4Arrows", "4ArrowsGray",
		"4RedToBlack", "4Rating", "4TrafficLights", "5Arrows", "5ArrowsGray", "5Rating", "5Quarters", "3Stars", "3Triangles", "5Boxes",
	}
)

// noFormat is the differential format of a rule without one ([MS-XLSB] 2.5.38
// DXFId).
const noFormat = math.MaxUint32

// ruleFormulas is how many formulas a rule may hold (ECMA-376 Part 1,
// 18.3.1.10 cfRule).
const ruleFormulas = 3

// optionalFormula is a formula a record may hold, given when it does.
type optionalFormula struct {
	given         bool
	tokens, extra []byte
}

// cfRule is what the two forms of a rule say ([MS-XLSB] 2.4.23 and 2.4.24).
type cfRule struct {
	kind, condition, format, priority, param uint32
	flags                                    uint16
	id, text                                 string
	formulas                                 [ruleFormulas]optionalFormula
}

// rule reads the fields the two forms of a rule have alike, and which of its
// formulas are given.
func (f *fields) rule() cfRule {
	r := cfRule{kind: f.u32(), condition: f.u32(), format: f.u32(), priority: f.u32(), param: f.u32()}
	f.skip(2 * 4)
	r.flags = f.u16()
	for i := range r.formulas {
		r.formulas[i].given = f.u32() != 0
	}
	return r
}

// rule opens a rule (ECMA-376 Part 1, 18.3.1.10 cfRule; [MS-XLSX] 2.6.16
// CT_CfRule), which the record end closes. One with a formula that has no text
// has none of them, so that no reader takes it for one it can apply, and so has
// one that is damaged or whose fields do not hold together.
func (p *part) rule(ns string, r *cfRule, end recordType, damaged bool) {
	if !p.in("conditionalFormatting") {
		return
	}
	p.beginNS(ns, "cfRule", end)
	p.damagedRule = damaged || p.damagedFormat || !r.sound()
	p.open[len(p.open)-1].check = p.endRule
	p.set("type", r.typeName())
	// A rule that says more of the data bar of another has the priority -1.
	p.barExtends = int32(r.priority) < 0 //nolint:gosec // the bits of a signed field
	if !p.barExtends {
		p.num("priority", r.priority)
	}
	p.flag("stopIfTrue", r.flags&ruleStop != 0)
	switch r.kind {
	case ruleCellIs:
		p.set("operator", named(ruleOperators[:], r.param))
	case ruleTop:
		p.num("rank", r.param)
		p.flag("bottom", r.flags&ruleBottom != 0)
		p.flag("percent", r.flags&rulePercent != 0)
	case ruleExpression:
		p.expression(r)
	}
	if r.id != "" {
		p.set("id", r.id)
	}
	p.ruleFormat(ns, r)
	p.ruleFormulas(ns, r)
}

// firstCell is where a conditional format or a sparkline whose own cells are
// not known stands: what is left out of it has to be somewhere to be reported.
const firstCell = "A1"

// conditionalFormat says of the format open how many rules it has, in the
// namespace ns, and whether its own record is damaged.
func (p *part) conditionalFormat(ns string, rules uint32, damaged bool) {
	p.damagedFormat = damaged
	at := len(p.open) - 1
	p.open[at].check = func() {
		read := 0
		for _, el := range p.kids[p.open[at].first:] {
			if el.Local == "cfRule" {
				read++
			}
		}
		if damaged && read == 0 || !damaged && uint64(read) != uint64(rules) {
			p.beginNS(ns, "cfRule", noEnd)
			p.unread("1")
			p.end()
		}
	}
}

// unread makes the rule open an expression without a formula, which a reader
// reports as a rule it does not apply.
func (p *part) unread(priority string) {
	p.set("type", "expression")
	p.set("priority", priority)
}

// endRule takes what the rule open holds from it when it does not hold
// together: a color scale has a color for each of its two or three thresholds,
// a data bar two thresholds and the colors it says, and a set of icons a
// threshold for each icon.
func (p *part) endRule() {
	top := p.open[len(p.open)-1]
	kids := p.kids[top.first:]
	kind, _ := top.el.Attr("type")
	if !p.damagedRule && wholeRule(kind, top.el.Space, kids) {
		return
	}
	priority, ok := top.el.Attr("priority")
	if !ok {
		priority = "1"
	}
	top.el.Attrs, p.kids, p.open[len(p.open)-1].last = nil, p.kids[:top.first], nil
	p.unread(priority)
	p.keepAttrs()
}

// wholeRule reports whether a rule of the type kind, of the namespace ns, holds
// in kids what its type says.
func wholeRule(kind, ns string, kids []*ooxml.Element) bool {
	if kind != "colorScale" && kind != "dataBar" && kind != "iconSet" {
		return true
	}
	at := slices.IndexFunc(kids, func(el *ooxml.Element) bool { return el.Local == kind })
	if at < 0 {
		return false
	}
	held := kids[at]
	values, colors, icons := 0, 0, 0
	for _, el := range held.Children {
		switch el.Local {
		case "cfvo":
			values++
		case "cfIcon":
			icons++
		default:
			colors++
		}
	}
	switch kind {
	case "colorScale":
		return values == colors && (values == 2 || values == 3)
	case "dataBar":
		return values == 2 && (colors == 1 || ns == ooxml.NSX14)
	}
	if custom, ok := held.Attr("custom"); ok && custom == "1" {
		return icons == values && values >= 3 && values <= 5
	}
	set, _ := held.Attr("iconSet")
	return icons == 0 && values == int(set[0]-'0')
}

// periodParams are the parameters of the rules on a period, in the order of
// [timePeriods] ([MS-XLSB] 2.5.12 CFDateOper).
var periodParams = [...]uint32{0, 6, 1, 2, 5, 8, 3, 7, 4, 9}

// sound reports whether the fields of r hold together ([MS-XLSB] 2.4.23): its
// condition is one of its kind, its parameter one of the condition, and it has
// the formulas they need.
func (r *cfRule) sound() bool {
	formula, second := r.formulas[0].given, r.formulas[1].given
	switch r.kind {
	case ruleCellIs:
		operator := named(ruleOperators[:], r.param)
		return r.condition == 0 && operator != "" && formula && (second || operator != "between" && operator != "notBetween")
	case ruleColorScale:
		return r.condition == whenScale
	case ruleDataBar:
		return r.condition == whenBar
	case ruleIconSet:
		return r.condition == whenIcon
	case ruleTop:
		const most, whole = 1000, 100
		if r.flags&rulePercent != 0 {
			return r.condition == whenTop && r.param <= whole
		}
		return r.condition == whenTop && r.param > 0 && r.param <= most
	case ruleExpression:
	default:
		return false
	}
	switch r.condition {
	case whenFormula:
		return formula
	case whenText:
		return r.param < uint32(len(textRules))
	case whenUnique, whenDuplicate, whenBlank, whenNotBlank, whenError, whenNoError:
		return true
	case whenAboveAverage, whenBelowAverage:
		const most = 3
		return r.param <= most && (r.condition == whenAboveAverage) == (r.flags&ruleAbove != 0)
	case whenEqualAboveAverage, whenEqualBelowAverage:
		return r.param == 0 && (r.condition == whenEqualAboveAverage) == (r.flags&ruleAbove != 0)
	}
	return r.period() != "" && r.param == periodParams[r.condition-whenToday]
}

// typeName returns the type of r (ECMA-376 Part 1, 18.18.12 ST_CfType), ""
// for a kind the specification does not list.
func (r *cfRule) typeName() string {
	switch r.kind {
	case ruleCellIs:
		return "cellIs"
	case ruleColorScale:
		return "colorScale"
	case ruleDataBar:
		return "dataBar"
	case ruleTop:
		return "top10"
	case ruleIconSet:
		return "iconSet"
	case ruleExpression:
	default:
		return ""
	}
	switch r.condition {
	case whenUnique:
		return "uniqueValues"
	case whenDuplicate:
		return "duplicateValues"
	case whenText:
		return named(textRules[:], r.param)
	case whenBlank:
		return "containsBlanks"
	case whenNotBlank:
		return "notContainsBlanks"
	case whenError:
		return "containsErrors"
	case whenNoError:
		return "notContainsErrors"
	case whenAboveAverage, whenBelowAverage, whenEqualAboveAverage, whenEqualBelowAverage:
		return "aboveAverage"
	}
	if r.period() != "" {
		return "timePeriod"
	}
	return "expression"
}

// period returns the period of r, "" for a rule on something else.
func (r *cfRule) period() string {
	if r.condition < whenToday {
		return ""
	}
	return named(timePeriods[:], r.condition-whenToday)
}

// expression sets the attributes of a rule that holds when something other
// than a comparison does.
func (p *part) expression(r *cfRule) {
	switch r.condition {
	case whenText:
		p.set("operator", named(textOperators[:], r.param))
		p.set("text", r.text)
	case whenAboveAverage, whenBelowAverage:
		if r.condition == whenBelowAverage {
			p.set("aboveAverage", "0")
		}
		if r.param != 0 {
			p.num("stdDev", r.param)
		}
	case whenEqualAboveAverage:
		p.set("equalAverage", "1")
	case whenEqualBelowAverage:
		p.set("aboveAverage", "0")
		p.set("equalAverage", "1")
	default:
		if period := r.period(); period != "" {
			p.set("timePeriod", period)
		}
	}
}

// ruleFormat gives the rule open the format of r: by its number in the styles
// part, or the one itself, which the extension has no number for.
func (p *part) ruleFormat(ns string, r *cfRule) {
	switch {
	case r.format == noFormat, r.kind == ruleColorScale, r.kind == ruleDataBar, r.kind == ruleIconSet:
	case ns == ooxml.NSSpreadsheet:
		p.num("dxfId", r.format)
	case uint64(r.format) < uint64(len(p.w.formats14)):
		p.atEnd(p.w.formats14[r.format])
	}
}

// ruleFormulas gives the rule open the formulas of r.
func (p *part) ruleFormulas(ns string, r *cfRule) {
	var texts [ruleFormulas]string
	for i, f := range r.formulas {
		if f.given {
			var ok bool
			if texts[i], ok = p.formatFormula(f); !ok {
				return
			}
		}
	}
	for i, f := range r.formulas {
		switch {
		case !f.given:
		case ns == ooxml.NSSpreadsheet:
			p.textLeaf(ns, "formula", texts[i])
		default:
			p.textLeaf(ooxml.NSXM, "f", texts[i])
		}
	}
}

// formatFormula returns the text of a formula of the conditional format open.
// Its references count from the first cell of the format (ECMA-376 Part 1,
// 18.17.2.3).
func (p *part) formatFormula(f optionalFormula) (string, bool) {
	return p.formula(f.tokens, f.extra, place{row: p.formatAt.row, col: p.formatAt.col, scope: p.sheetIndex()})
}

// ofRule opens the element ns:name in the rule open, if there is one.
func (p *part) ofRule(ns, name string, end recordType) bool {
	if !p.in("cfRule") {
		return false
	}
	p.beginNS(ns, name, end)
	return true
}

// barLengths sets what the two forms of a data bar say alike: the lengths of
// the shortest and the longest bar in percent of the cell, and whether the
// cell shows its value.
func (p *part) barLengths(f *fields) {
	shortest, longest, value := f.u8(), f.u8(), f.u8()
	const whole = 100
	p.damagedRule = p.damagedRule || f.short || shortest > longest || longest > whole || value > 1
	p.num("minLength", uint32(shortest))
	p.num("maxLength", uint32(longest))
	if value == 0 {
		p.set("showValue", "0")
	}
}

// dataBar14 reads a data bar of the extension ([MS-XLSB] 2.4.44
// BrtBeginDatabar14; [MS-XLSX] 2.6.29 CT_DataBar). The colors that follow say
// nothing of what they color, which the flags tell.
func (p *part) dataBar14(f *fields) {
	const (
		border         = 1 << 0
		gradient       = 1 << 1
		negative       = 1 << 2
		negativeBorder = 1 << 3
		noAxis         = 2
	)
	f.skip(blankHeader)
	if !p.ofRule(ooxml.NSX14, "dataBar", brtEndDatabar14) {
		return
	}
	p.barLengths(f)
	direction, axis, flags := f.u8(), f.u8(), f.u16()
	p.barColors = p.barColors[:0]
	p.damagedRule = p.damagedRule || f.short || int(direction) >= len(barDirections) || int(axis) >= len(barAxes)
	if name := named(barDirections[:], uint32(direction)); name != "" {
		p.set("direction", name)
	}
	if name := named(barAxes[:], uint32(axis)); name != "" {
		p.set("axisPosition", name)
	}
	p.flag("border", flags&border != 0)
	if flags&gradient == 0 {
		p.set("gradient", "0")
	}
	p.flag("negativeBarColorSameAsPositive", flags&negative == 0)
	if flags&negativeBorder != 0 {
		p.set("negativeBarBorderColorSameAsPositive", "0")
	}
	for _, c := range []struct {
		name  string
		given bool
	}{
		{"fillColor", !p.barExtends},
		{"borderColor", flags&border != 0},
		{"negativeFillColor", flags&negative != 0},
		{"negativeBorderColor", flags&border != 0 && flags&negativeBorder != 0},
		{"axisColor", axis != noAxis},
	} {
		if c.given {
			p.barColors = append(p.barColors, c.name)
		}
	}
	p.open[len(p.open)-1].check = func() { p.damagedRule = p.damagedRule || len(p.barColors) > 0 }
}

// barDirections and barAxes are the directions and the places of the axis of
// a data bar by their numbers, "" for the defaults ([MS-XLSX] 2.7.7 and
// 2.7.8).
var (
	barDirections = [...]string{"", "leftToRight", "rightToLeft"}
	barAxes       = [...]string{"", "middle", "none"}
)

// color14 reads a color of a color scale or of a data bar of the extension.
func (p *part) color14(f *fields) {
	c := f.color()
	switch {
	case p.in("colorScale"):
		p.damagedRule = p.damagedRule || f.short
		p.colorNS(ooxml.NSX14, "color", c)
	case p.in("dataBar"):
		if p.damagedRule = p.damagedRule || f.short || len(p.barColors) == 0; !p.damagedRule {
			p.colorNS(ooxml.NSX14, p.barColors[0], c)
			p.barColors = p.barColors[1:]
		}
	}
}

// iconSet reads the fields the two forms of an icon set have alike. Excel
// 2007 has no set past the seventeenth, nor one of icons chosen one by one.
//
// The specification says of fReverse that it "specifies whether the icons are
// shown in reverse order", then gives 0 for the reverse order in the table of
// its values. Its name and the sentence are followed, as the same bit of an
// .xls has no such table: it "specifies whether the order of the icons in the
// set is reversed" ([MS-XLS] 2.5.36 CFMultistate).
func (p *part) iconSet(ns string, f *fields, end recordType) {
	const (
		custom   = 1 << 0
		iconOnly = 1 << 1
		reverse  = 1 << 2
	)
	set, flags := f.u32(), f.u16()
	name := iconSetName(set)
	// A set without a name would be read as the default one: the rule is left
	// without it, and so unread.
	if f.short || name == "" || !p.ofRule(ns, "iconSet", end) {
		return
	}
	p.set("iconSet", name)
	if flags&iconOnly != 0 {
		p.set("showValue", "0")
	}
	p.flag("reverse", flags&reverse != 0)
	p.flag("custom", ns == ooxml.NSX14 && flags&custom != 0)
}

// noIconSet is the set that has no icon.
const noIconSet = "NoIcons"

// iconSetName returns the name of an icon set, "" for none this package
// knows.
func iconSetName(set uint32) string {
	const noIcons = math.MaxUint32
	if set == noIcons {
		return noIconSet
	}
	return named(iconSets[:], set)
}

// icon reads an icon chosen on its own ([MS-XLSX] 2.6.15 CT_CfIcon). No icon
// has the number -1, which the type of the attribute does not hold.
func (p *part) icon(f *fields) {
	set, index := f.u32(), f.u32()
	name := iconSetName(set)
	if !p.in("iconSet") {
		return
	}
	// The first character of the name of a set is how many icons it has.
	none := index == math.MaxUint32
	if f.short || name == "" || none != (name == noIconSet) || !none && index >= uint32(name[0]-'0') {
		p.damagedRule = true
		return
	}
	p.beginNS(ooxml.NSX14, "cfIcon", noEnd)
	p.set("iconSet", name)
	if none {
		index = 0
	}
	p.num("iconId", index)
	p.end()
}

// threshold is a value of a color scale, a data bar or an icon set.
type threshold struct {
	kind    string
	value   float64
	above   bool
	size    uint32 // of the tokens of its formula
	formula optionalFormula
}

// threshold reads the fields the two forms of a threshold have alike.
func (f *fields) threshold() threshold {
	t := threshold{kind: named(thresholds[:], f.u32()), value: f.xnum()}
	f.skip(4) // whether the next one counts, which it does for the icons
	t.above = f.u32() == 0
	t.size = f.u32()
	t.formula.given = t.size != 0 && !t.bare()
	return t
}

// bare reports whether t is the least or the most of the cells, of which its
// record says nothing else.
func (t *threshold) bare() bool {
	return slices.Contains([]string{"min", "max", "autoMin", "autoMax"}, t.kind)
}

// sound reports whether the fields of t hold together: its formula, which one
// of the formula kind has, is as long as it says, and it is no percentage past
// the whole.
func (t *threshold) sound() bool {
	switch {
	case t.formula.given:
		return uint64(t.size) == uint64(len(t.formula.tokens))
	case t.kind == "percent", t.kind == "percentile":
		const whole = 100
		return t.value >= 0 && t.value <= whole
	}
	return t.kind != "" && t.kind != "formula"
}

// threshold adds t to what is open (ECMA-376 Part 1, 18.3.1.11 cfvo; [MS-XLSX]
// 2.6.17 CT_Cfvo). One whose formula has no text is a number that is missing,
// as no reader takes it for one it can apply, and so is the rule of one that is
// damaged.
func (p *part) threshold(ns string, t *threshold, damaged bool) {
	icons := p.in("iconSet")
	if !icons && !p.in("colorScale") && !p.in("dataBar") {
		return
	}
	if damaged || !t.sound() {
		p.damagedRule = true
		return
	}
	kind, value, ok := t.kind, "", false
	switch {
	case t.bare():
	case t.formula.given:
		if value, ok = p.formatFormula(t.formula); !ok {
			kind = "num"
		}
	default:
		if ok = finite(t.value); ok {
			value = double(t.value)
		}
	}
	p.beginNS(ns, "cfvo", noEnd)
	p.set("type", kind)
	if icons && t.above {
		p.set("gte", "0")
	}
	switch {
	case !ok:
	case ns == ooxml.NSSpreadsheet:
		p.set("val", value)
	default:
		p.textLeaf(ooxml.NSXM, "f", value)
	}
	p.end()
}

// ruleExtension adds to the rule open the identifier of the one of the
// extension that says more of its data bar.
func (p *part) ruleExtension(f *fields) {
	id := f.guid()
	if f.short || !p.in("cfRule") || p.open[len(p.open)-1].el.Space != ooxml.NSSpreadsheet {
		return
	}
	p.begin("extLst", noEnd)
	p.begin("ext", noEnd)
	p.set("uri", "{B025F937-C7B1-47D3-B67F-A62EFF666E3E}")
	p.textLeaf(ooxml.NSX14, "id", id)
	p.end()
	p.end()
}

// ranges reads an UncheckedSqRfX ([MS-XLSB] 2.5.156) as the ranges of an .xlsx
// (ECMA-376 Part 1, 18.18.76 ST_Sqref), "" for none, and the first cell of the
// first one. The count of none is 0 or one no record has room for.
func (f *fields) ranges() (string, cellPlace) {
	n := f.u32()
	first := fields{b: f.b}
	at := cellPlace{row: first.u32()}
	first.skip(4)
	at.col = first.u32()
	var out strings.Builder
	for i := range n {
		area := f.area()
		if f.short {
			return "", cellPlace{}
		}
		if i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(area)
	}
	return out.String(), at
}
