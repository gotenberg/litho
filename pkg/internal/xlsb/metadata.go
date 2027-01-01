package xlsb

// metadata reads a record of the metadata of the cells and of their values
// ([MS-XLSB] 2.1.7.34; ECMA-376 Part 1, 18.9). Of the blocks later versions of
// Excel add, such as that of a dynamic array or of a picture in a cell, only
// their place is read: the cell says it has one, and holds the value it shows.
func (p *part) metadata(typ recordType, f *fields) {
	switch typ {
	case brtBeginEsmdtinfo:
		p.section("metadataTypes", brtEndEsmdtinfo)
	case brtMdtinfo: // [MS-XLSB] 2.4.711
		f.skip(4)
		version := f.u32()
		name, _ := f.text()
		if p.in("metadataTypes") && p.holds(f, "a type of metadata") {
			p.begin("metadataType", noEnd)
			p.set("name", name)
			p.num("minSupportedVersion", version)
			p.end()
		}
	case brtBeginEsstr:
		p.section("metadataStrings", brtEndEsstr)
	case brtStr: // [MS-XLSB] 2.4.810
		if text, _ := f.text(); p.in("metadataStrings") && p.holds(f, "a string of the metadata") {
			p.begin("s", noEnd)
			p.set("v", text)
			p.end()
		}
	case brtBeginEsmdx:
		p.section("mdxMetadata", brtEndEsmdx)
	case brtBeginMdx: // [MS-XLSB] 2.4.106
		connection, function := f.u32(), named(mdxFunctions[:], f.u32())
		if !p.in("mdxMetadata") {
			return
		}
		p.begin("mdx", brtEndMdx)
		if function != "" {
			p.num("n", connection)
			p.set("f", function)
		}
	case brtBeginMdxTuple, brtBeginMdxSet, brtBeginMdxMbrProp, brtBeginMdxKPI:
		if p.in("mdx") {
			p.mdx(typ, f)
		}
	case brtBeginEsfmd: // [MS-XLSB] 2.4.73
		f.skip(4)
		if name, _ := f.text(); p.holds(f, "a type of future metadata") {
			p.section("futureMetadata", brtEndEsfmd)
			p.set("name", name)
		}
	case brtBeginFmd:
		if p.in("futureMetadata") {
			p.begin("bk", noEnd)
			p.end()
		}
	case brtBeginEsmdb: // [MS-XLSB] 2.4.74
		f.skip(4)
		name := "valueMetadata"
		if f.u32() != 0 {
			name = "cellMetadata"
		}
		if p.holds(f, "a collection of metadata") {
			p.section(name, brtEndEsmdb)
		}
	case brtMdb:
		if p.in("cellMetadata") || p.in("valueMetadata") {
			p.metadataBlock(f)
		}
	}
}

// mdxFunctions and kpiProperties are the cube functions and the properties of
// a key performance indicator by their numbers ([MS-XLSB] 2.5.149 TagFnMdx and
// 2.5.85 KPIProp; ECMA-376 Part 1, 18.18.45 and 18.18.46).
var (
	mdxFunctions  = [...]string{"", "m", "v", "s", "c", "r", "p", "k"}
	kpiProperties = [...]string{"", "v", "g", "s", "t", "w", "m"}
)

// mdx reads what a cube function says of its value.
func (p *part) mdx(typ recordType, f *fields) {
	switch typ {
	case brtBeginMdxTuple: // [MS-XLSB] 2.4.110
		const (
			hasFormat = 1 << 0
			currency  = 1 << 1
			// The count of the members, and the two colors.
			beforeFlags = 3 * 4
		)
		f.skip(beforeFlags)
		flags := f.u16()
		p.begin("t", noEnd)
		if flags&hasFormat != 0 && flags&currency != 0 {
			if culture, ok := f.text(); ok {
				p.set("ct", culture)
			}
		}
	case brtBeginMdxSet: // [MS-XLSB] 2.4.109
		p.begin("ms", noEnd)
		p.num("ns", f.u32())
	case brtBeginMdxMbrProp: // [MS-XLSB] 2.4.108
		p.begin("p", noEnd)
		p.num("n", f.u32())
		p.num("np", f.u32())
	case brtBeginMdxKPI: // [MS-XLSB] 2.4.107
		name, property := f.u32(), f.u32()
		p.begin("k", noEnd)
		p.num("n", name)
		p.num("np", f.u32())
		p.set("p", named(kpiProperties[:], property))
	}
	p.end()
}

// metadataBlock reads what a cell or a value has ([MS-XLSB] 2.4.710 BrtMdb, 2.5.94 Mdir).
// A record that is too short keeps its place, which the cells count.
func (p *part) metadataBlock(f *fields) {
	p.begin("bk", noEnd)
	defer p.end()
	for range f.u32() {
		kind, record := f.u32(), f.u32()
		if f.short || p.err != nil {
			return
		}
		p.begin("rc", noEnd)
		p.num("t", kind)
		p.num("v", record)
		p.end()
	}
}
