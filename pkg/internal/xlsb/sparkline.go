package xlsb

import (
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// sparklines reads a record of the sparklines of a sheet ([MS-XLSX] 2.6.89
// CT_SparklineGroups).
func (p *part) sparklines(typ recordType, f *fields) {
	switch typ {
	case brtBeginSparklineGroups: // [MS-XLSB] 2.4.229
		if p.extension("{05C60535-1F16-4fd2-B633-F4F36F0B64E0}") {
			p.beginNS(ooxml.NSX14, "sparklineGroups", brtEndSparklineGroups)
		}
	case brtBeginSparklineGroup:
		p.sparklineGroup(f)
	case brtBeginSparklines: // [MS-XLSB] 2.4.230
		if p.in("sparklineGroup") {
			p.beginNS(ooxml.NSX14, "sparklines", brtEndSparklines)
		}
	case brtSparkline: // [MS-XLSB] 2.4.808
		h := f.futureHeader()
		if !p.in("sparklines") {
			return
		}
		cell := h.ranges
		if f.short || cell == "" || strings.ContainsAny(cell, ": ") {
			h = futureHeader{formulas: [ruleFormulas]optionalFormula{{given: true}}}
			cell = firstCell
		} else if p.damagedGroup {
			h.formulas[0] = optionalFormula{given: true}
		}
		p.beginNS(ooxml.NSX14, "sparkline", noEnd)
		p.sparklineRange(h)
		p.textLeaf(ooxml.NSXM, "sqref", cell)
		p.end()
	}
}

// sparklineRange adds the range of the first formula of h, if it has one: an
// empty text for one that has none, which a reader tells from no range and
// reports. A sparkline whose own record or that of its group does not hold
// together has one of these.
func (p *part) sparklineRange(h futureHeader) {
	if !h.formulas[0].given {
		return
	}
	text, _ := p.formula(h.formulas[0].tokens, h.formulas[0].extra, place{row: h.first.row, col: h.first.col, scope: p.sheetIndex()})
	p.textLeaf(ooxml.NSXM, "f", text)
}

// sparklineTypes, emptyCells and sparklineColors are the types of a group of
// sparklines, "" for the default, the ways it draws an empty cell and what its
// colors are of, by their numbers or in the order of the record ([MS-XLSB]
// 2.4.228; [MS-XLSX] 2.6.90).
var (
	sparklineTypes  = [...]string{"", "column", "stacked"}
	emptyCells      = [...]string{"zero", "gap", "span"}
	sparklineColors = [...]string{
		"colorSeries", "colorNegative", "colorAxis", "colorMarkers", "colorFirst", "colorLast", "colorHigh", "colorLow",
	}
)

// sparklineGroup opens a group of sparklines ([MS-XLSB] 2.4.228
// BrtBeginSparklineGroup).
func (p *part) sparklineGroup(f *fields) {
	const (
		dateAxis      = 1 << 0
		emptyShift    = 1
		emptyMask     = 3
		markers       = 1 << 3
		high          = 1 << 4
		low           = 1 << 5
		first         = 1 << 6
		last          = 1 << 7
		negative      = 1 << 8
		axis          = 1 << 9
		hidden        = 1 << 10
		individualMax = 1 << 11
		individualMin = 1 << 12
		groupMax      = 1 << 13
		groupMin      = 1 << 14
		rightToLeft   = 1 << 15
	)
	h := f.futureHeader()
	flags := f.u16()
	var colors [len(sparklineColors)]color
	for i := range colors {
		colors[i] = f.color()
	}
	highest, lowest, weight, kind := f.xnum(), f.xnum(), f.xnum(), f.u32()
	if !p.in("sparklineGroups") {
		return
	}
	p.beginNS(ooxml.NSX14, "sparklineGroup", brtEndSparklineGroup)
	const widest = 1584 // points
	empty := uint32(flags >> emptyShift & emptyMask)
	p.damagedGroup = f.short || uint64(kind) >= uint64(len(sparklineTypes)) || uint64(empty) >= uint64(len(emptyCells)) || !(weight >= 0 && weight <= widest) ||
		flags&individualMax != 0 && flags&groupMax != 0 || flags&individualMin != 0 && flags&groupMin != 0 ||
		slices.ContainsFunc(colors[:], func(c color) bool { return c.kind == colorAuto || c.kind > colorTheme })
	if p.damagedGroup {
		return
	}
	if name := named(sparklineTypes[:], kind); name != "" {
		p.set("type", name)
	}
	p.real("lineWeight", weight)
	if name := named(emptyCells[:], empty); name != "" {
		p.set("displayEmptyCellsAs", name)
	}
	for _, a := range []struct {
		name string
		bit  uint16
	}{
		{"dateAxis", dateAxis},
		{"markers", markers},
		{"high", high},
		{"low", low},
		{"first", first},
		{"last", last},
		{"negative", negative},
		{"displayXAxis", axis},
		{"displayHidden", hidden},
		{"rightToLeft", rightToLeft},
	} {
		p.flag(a.name, flags&a.bit != 0)
	}
	p.sparklineAxis("maxAxisType", "manualMax", flags&individualMax != 0, flags&groupMax != 0, highest)
	p.sparklineAxis("minAxisType", "manualMin", flags&individualMin != 0, flags&groupMin != 0, lowest)
	for i, c := range colors {
		p.colorNS(ooxml.NSX14, sparklineColors[i], c)
	}
	p.sparklineRange(h)
}

// sparklineAxis sets the end of the vertical axis of a group that the
// attribute kind is of: that of each sparkline, which is the default, that of
// the group, or v, which the attribute manual holds.
func (p *part) sparklineAxis(kind, manual string, individual, group bool, v float64) {
	switch {
	case individual:
	case group:
		p.set(kind, "group")
	default:
		p.set(kind, "custom")
		p.real(manual, v)
	}
}
