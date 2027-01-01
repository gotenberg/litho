package xlsb

import "github.com/gotenberg/litho/pkg/internal/ooxml"

// workbook reads a record of the workbook part ([MS-XLSB] 2.1.7.61).
func (p *part) workbook(typ recordType, f *fields) {
	switch typ {
	case brtFileVersion:
		p.fileVersion(f)
	case brtWbProp:
		if p.leafOfRoot() {
			p.begin("workbookPr", noEnd)
			const date1904 = 1 << 0
			p.flag("date1904", f.u32()&date1904 != 0) // [MS-XLSB] 2.4.868 BrtWbProp, f1904
			p.end()
		}
	case brtBeginBundleShs:
		p.section("sheets", brtEndBundleShs)
	case brtBundleSh:
		p.bundleSheet(f)
	case brtCalcProp:
		p.calcProperties(f)
	case brtSupSelf:
		p.linkBook(thisBook, "")
	case brtSupSame:
		p.linkBook(activeSheet, "")
	case brtSupAddin:
		p.linkBook(unnamed, "")
	case brtSupBookSrc:
		p.externalBook(f)
	case brtExternSheet:
		p.externSheet(f)
	case brtName:
		p.definedName(f)
	case brtBeginPivotCacheIDs:
		p.section("pivotCaches", brtEndPivotCacheIDs)
	case brtBeginPivotCacheID:
		// [MS-XLSB] 2.4.169 BrtBeginPivotCacheID.
		id := f.u32()
		rel, ok := f.text()
		if !p.in("pivotCaches") || !p.holds(f, "a pivot cache") {
			return
		}
		p.begin("pivotCache", noEnd)
		p.num("cacheId", id)
		p.relation(rel, ok)
		p.end()
	}
}

// relation gives the last element open the relationship id, if ok.
func (p *part) relation(id string, ok bool) {
	if ok {
		p.setNS(ooxml.NSR, "id", id)
	}
}

// fileVersion reads the version of Excel that saved the workbook last
// ([MS-XLSB] 2.4.680 BrtFileVersion): its class identifier and the names of
// the application come before.
func (p *part) fileVersion(f *fields) {
	const classID = 16
	f.skip(classID)
	f.wide()
	last, ok := f.text()
	if !p.leafOfRoot() {
		return
	}
	p.begin("fileVersion", noEnd)
	if ok {
		p.set("lastEdited", last)
	}
	p.end()
}

// sheetStates are the states of a sheet by their numbers, "" for the default
// ([MS-XLSB] 2.4.316 BrtBundleSh, hsState; ECMA-376 Part 1, 18.18.68).
var sheetStates = [...]string{"", "hidden", "veryHidden"}

// bundleSheet reads a sheet of the workbook's list ([MS-XLSB] 2.4.316
// BrtBundleSh). One whose identifier is 0, which none should be, and that does
// not hold what the specification says and no more, is as a beta of Excel 2007
// wrote it: the identifier follows that 0.
//
// # Corpus evidence
//
//   - calamine/xlsb: unmatched_workbook_record_does_not_lose_sheet.xlsb and
//     unmatched_workbook_record_does_not_panic.xlsb hold a sheet of the
//     identifier 0, in a record as the specification has it.
//   - poi/xlsb: Simple.xlsb, of AppVersion 12.0000, holds twelve bytes ahead
//     of the relationship of each of its three sheets, the last four its
//     identifier, 1 to 3. The rest of its records are as the specification
//     has them, but for a BrtFileVersion without its strings.
func (p *part) bundleSheet(f *fields) {
	beta := fields{b: f.b}
	state, id := f.u32(), f.u32()
	rel, related := f.text()
	name, _ := f.text()
	if id == 0 && (f.short || len(f.b) > 0) {
		*f = beta
		f.skip(4 + 4)
		id = f.u32()
		rel, related = f.text()
		name, _ = f.text()
	}
	if !p.in("sheets") || !p.holds(f, "a sheet") {
		return
	}
	p.begin("sheet", noEnd)
	p.set("name", name)
	p.num("sheetId", id)
	if s := named(sheetStates[:], state); s != "" {
		p.set("state", s)
	}
	p.relation(rel, related)
	p.end()
	p.w.sheets, p.w.rels = append(p.w.sheets, p.sheetName(name)), append(p.w.rels, rel)
}

// named returns the name of v in names, "" past them.
func named[T ~uint8 | ~uint16 | ~uint32](names []string, v T) string {
	if uint64(v) >= uint64(len(names)) {
		return ""
	}
	return names[v]
}

// calcProperties reads how the workbook is calculated ([MS-XLSB] 2.4.318
// BrtCalcProp): the identifier of the engine, the mode, the iterations with
// their limit and the threads come before the flags.
func (p *part) calcProperties(f *fields) {
	const (
		beforeFlags    = 4 + 4 + 4 + 8 + 4
		fullCalcOnLoad = 1 << 0
	)
	f.skip(beforeFlags)
	flags := f.u16()
	if !p.leafOfRoot() {
		return
	}
	p.begin("calcPr", noEnd)
	p.flag("fullCalcOnLoad", flags&fullCalcOnLoad != 0)
	p.end()
}
