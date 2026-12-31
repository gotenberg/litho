package xlsb

// link reads the record that begins the part of a link to another workbook
// ([MS-XLSB] 2.4.235 BrtBeginSupBook), or to what is none, whose tree is left
// empty.
func (p *part) link(f *fields) {
	const workbook = 0 // [MS-XLSB] 2.5.44 ExternalReferenceType
	kind := f.u16()
	rel, ok := f.text()
	if kind != workbook || !p.holds(f, "a link to a workbook") {
		return
	}
	p.begin("externalBook", noEnd)
	p.relation(rel, ok)
}

// linkName reads a record that names a sheet or a name of the linked workbook
// ([MS-XLSB] 2.1.7.25). The values it keeps of its cells are left out: a
// formula that reads them keeps its own.
func (p *part) linkName(typ recordType, f *fields) {
	if len(p.open) < 2 {
		return
	}
	switch typ {
	case brtSupTabs: // [MS-XLSB] 2.4.827
		p.endTo(2)
		p.begin("sheetNames", noEnd)
		for range f.u32() {
			name, _ := f.text()
			if !p.holds(f, "the sheets of a linked workbook") {
				return
			}
			p.leaf("sheetName", name)
		}
		p.end()
	case brtSupNameStart: // [MS-XLSB] 2.4.822
		name, _ := f.text()
		if !p.holds(f, "a name of a linked workbook") {
			return
		}
		if !p.in("definedNames") {
			p.endTo(2)
			p.begin("definedNames", noEnd)
		}
		p.begin("definedName", noEnd)
		p.set("name", name)
		p.end()
	}
}
