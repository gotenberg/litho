package xlsb

import (
	"encoding/binary"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// extension opens an extension of the sheet (ECMA-376 Part 1, 18.2.7 ext)
// whose identifier is uri, and reports whether the sheet has a place for it.
// What an .xlsx holds in one, an .xlsb holds between a BrtFRTBegin and a
// BrtFRTEnd ([MS-XLSB] 2.1.6).
func (p *part) extension(uri string) bool {
	if len(p.open) > 1 && p.open[1].el.Local == "extLst" {
		p.endTo(2) // the sheet and its list, which has every extension
	} else {
		if !p.leafOfRoot() {
			return false
		}
		p.begin("extLst", noEnd)
	}
	p.begin("ext", noEnd)
	p.set("uri", uri)
	return true
}

// sheetExtension reads a record of an extension of a sheet.
func (p *part) sheetExtension(typ recordType, f *fields) {
	switch typ {
	case brtBeginSparklineGroups, brtBeginSparklineGroup, brtBeginSparklines, brtSparkline:
		p.sparklines(typ, f)
	default:
		p.conditionalFormats14(typ, f)
	}
}

// stylesExtension reads a record of an extension of the styles: the
// differential formats the rules of Excel 2010 name by their place, of which
// an .xlsx holds each in its rule.
func (p *part) stylesExtension(typ recordType, f *fields) {
	if typ == brtDXF14 { // [MS-XLSB] 2.4.360
		f.skip(blankHeader)
		p.differential(ooxml.NSX14, f)
		p.w.formats14 = append(p.w.formats14, p.takeLast())
	}
}

// blankHeader is the size of a header that says nothing ([MS-XLSB] 2.5.55
// FRTBlank).
const blankHeader = 4

// futureHeader is what the header of a record of an extension says: its
// ranges, as [fields.ranges] returns them, and its formulas.
type futureHeader struct {
	ranges   string
	first    cellPlace
	formulas [ruleFormulas]optionalFormula
}

// futureHeader reads the header of a record of an extension ([MS-XLSB] 2.5.61
// FRTHeader). The records this package reads have one list of ranges at most,
// and no relationship: a header that has one is taken for a short one.
func (f *fields) futureHeader() futureHeader {
	const (
		hasRefs     = 1 << 0
		hasRanges   = 1 << 1
		hasFormulas = 1 << 2
		hasRelation = 1 << 3
	)
	var h futureHeader
	flags := f.u32()
	if flags&(hasRefs|hasRelation) != 0 {
		f.take(-1)
		return h
	}
	if flags&hasRanges != 0 {
		n := f.u32()
		f.skip(4)
		if h.ranges, h.first = f.ranges(); n != 1 {
			f.take(-1)
		}
	}
	if flags&hasFormulas != 0 {
		n := f.u32()
		if n > uint32(len(h.formulas)) {
			f.take(-1)
			return h
		}
		for i := range n {
			f.skip(4)
			tokens, extra := f.u32(), f.u32() // [MS-XLSB] 2.5.98.9 FRTParsedFormula
			h.formulas[i] = optionalFormula{given: true, tokens: f.take(intconv.Clamp(tokens)), extra: f.take(intconv.Clamp(extra))}
		}
	}
	return h
}

// guid reads a GUID ([MS-DTYP] 2.3.4.2) as its text in braces.
func (f *fields) guid() string {
	const size = 16
	b := f.take(size)
	if b == nil {
		return ""
	}
	le := binary.LittleEndian
	return fmt.Sprintf("{%08X-%04X-%04X-%04X-%012X}", le.Uint32(b), le.Uint16(b[4:]), le.Uint16(b[6:]), b[8:10], b[10:])
}
