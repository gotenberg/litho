package xlsb

import "slices"

// metadataState is what the records of the metadata say of those after them. What
// it keeps of a type is not charged: it takes less than half of what its element
// is charged.
type metadataState struct {
	// strings and functions are how many of each there are, and future how
	// many records each type of future metadata has, by its name.
	strings, functions uint32
	// function is the last one.
	function string
	future   map[string]uint32
	// types are the names of the types of metadata.
	types []string
}

// cubeMetadata is the name of the type of metadata whose records are those of
// the cube functions ([MS-XLSB] 2.5.94 Mdir).
const cubeMetadata = "XLMDX"

// ofStrings fails the part when one of the strings a cube function names by
// its number is not in the list.
func (p *part) ofStrings(numbers ...uint32) bool {
	for _, n := range numbers {
		if !p.agrees(n < p.strings, "the strings of a cube function") {
			return false
		}
	}
	return true
}

// metadata reads a record of the metadata of the cells and of their values
// ([MS-XLSB] 2.1.7.34; ECMA-376 Part 1, 18.9). Of the blocks later versions of
// Excel add, such as that of a dynamic array or of a picture in a cell, only
// their place is read: the cell says it has one, and holds the value it shows.
func (p *part) metadata(typ recordType, f *fields) {
	switch typ {
	case brtBeginEsmdtinfo:
		p.list("metadataTypes", brtEndEsmdtinfo, f)
	case brtMdtinfo: // [MS-XLSB] 2.4.711
		f.skip(4)
		version := f.u32()
		name, _ := f.text()
		if p.in("metadataTypes") && p.holds(f, "a type of metadata") {
			p.begin("metadataType", noEnd)
			p.set("name", name)
			p.num("minSupportedVersion", version)
			p.end()
			p.types = append(p.types, name)
		}
	case brtBeginEsstr:
		p.list("metadataStrings", brtEndEsstr, f)
	case brtStr: // [MS-XLSB] 2.4.810
		if text, _ := f.text(); p.in("metadataStrings") && p.holds(f, "a string of the metadata") {
			p.begin("s", noEnd)
			p.set("v", text)
			p.end()
			p.strings++
		}
	case brtBeginEsmdx:
		p.list("mdxMetadata", brtEndEsmdx, f)
	case brtBeginMdx: // [MS-XLSB] 2.4.106
		connection, function := f.u32(), f.u32()
		if !p.in("mdxMetadata") || !p.holds(f, "a cube function") || !p.ofStrings(connection) {
			return
		}
		p.functions++
		p.begin("mdx", brtEndMdx)
		p.num("n", connection)
		p.function = named(mdxFunctions[:], function)
		p.set("f", p.function)
		p.count(1)
	case brtBeginMdxTuple, brtBeginMdxSet, brtBeginMdxMbrProp, brtBeginMdxKPI:
		if p.in("mdx") {
			p.mdx(typ, f)
		}
	case brtBeginEsfmd: // [MS-XLSB] 2.4.73
		n := f.u32()
		if name, _ := f.text(); p.holds(f, "a type of future metadata") {
			p.section("futureMetadata", brtEndEsfmd)
			p.set("name", name)
			p.count(n)
			if p.future == nil {
				p.future = map[string]uint32{}
			}
			p.future[name] = n
		}
	case brtBeginFmd:
		if p.in("futureMetadata") {
			p.begin("bk", noEnd)
			p.end()
		}
	case brtBeginEsmdb: // [MS-XLSB] 2.4.74
		n, of := f.u32(), f.u32()
		if p.holds(f, "a collection of metadata") {
			p.section(p.oneOf(metadataBlocks[:], of, "what a collection of metadata is of"), brtEndEsmdb)
			p.count(n)
		}
	case brtMdb:
		if p.in("cellMetadata") || p.in("valueMetadata") {
			p.metadataBlock(f)
		}
	}
}

// metadataBlocks are what a collection of metadata is of.
var metadataBlocks = [...]string{"valueMetadata", "cellMetadata"}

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
		if !p.holds(f, "a cube function") || !p.says("m", "v", "r") {
			return
		}
		p.begin("t", noEnd)
		if flags&hasFormat != 0 && flags&currency != 0 {
			if culture, ok := f.text(); p.holds(f, "the format of a cube function") && ok {
				p.set("ct", culture)
			}
		}
	case brtBeginMdxSet: // [MS-XLSB] 2.4.109
		set := f.u32()
		if !p.holds(f, "a cube function") || !p.says("s", "c") || !p.ofStrings(set) {
			return
		}
		p.begin("ms", noEnd)
		p.num("ns", set)
	case brtBeginMdxMbrProp: // [MS-XLSB] 2.4.108
		member, property := f.u32(), f.u32()
		if !p.holds(f, "a cube function") || !p.says("p") || !p.ofStrings(member, property) {
			return
		}
		p.begin("p", noEnd)
		p.num("n", member)
		p.num("np", property)
	case brtBeginMdxKPI: // [MS-XLSB] 2.4.107
		name, property, member := f.u32(), f.u32(), f.u32()
		if !p.holds(f, "a cube function") || !p.says("k") || !p.ofStrings(name, member) || !p.agrees(property > 0, "the property of an indicator") {
			return
		}
		p.begin("k", noEnd)
		p.num("n", name)
		p.num("np", member)
		p.set("p", p.oneOf(kpiProperties[:], property, "the property of an indicator"))
	}
	p.end()
}

// says fails the part when the last cube function is none of functions, which
// are those the record after it is of: one of no name has no record of its own.
func (p *part) says(functions ...string) bool {
	return p.agrees(slices.Contains(functions, p.function), "a cube function")
}

// metadataBlock reads what a cell or a value has ([MS-XLSB] 2.4.710 BrtMdb, 2.5.94 Mdir).
func (p *part) metadataBlock(f *fields) {
	p.begin("bk", noEnd)
	defer p.end()
	for range p.counted(f) {
		kind, record := f.u32(), f.u32()
		if !p.holds(f, "a block of metadata") || !p.ofType(kind, record) {
			return
		}
		p.begin("rc", noEnd)
		p.num("t", kind)
		p.num("v", record)
		p.end()
	}
}

// ofType fails the part when its types of metadata, the first of which has the
// number 1, have none numbered kind or that one has no record number record.
func (p *part) ofType(kind, record uint32) bool {
	if !p.agrees(kind > 0 && uint64(kind) <= uint64(len(p.types)), "a type of metadata") {
		return false
	}
	n := p.functions
	if name := p.types[kind-1]; name != cubeMetadata {
		n = p.future[name]
	}
	return p.agrees(record < n, "the records of a type of metadata")
}
