package xlsb

import (
	"encoding/binary"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// sharedString reads a record of the shared strings part ([MS-XLSB]
// 2.1.7.45), whose strings the cells name by their place.
func (p *part) sharedString(typ recordType, f *fields) {
	if typ == brtSSTItem { // [MS-XLSB] 2.4.809 BrtSSTItem
		p.richString("si", f)
	}
}

// richString reads a RichStr ([MS-XLSB] 2.5.122) into the element name, a
// CT_Rst (ECMA-376 Part 1, 18.4.8): its text, or the runs of its text. The
// text before the first run is in the font of the cell, so it is a run
// without properties, as Excel writes it. The phonetic runs that may follow
// are of no use to the caller, which prints none.
func (p *part) richString(name string, f *fields) {
	const (
		rich    = 1 << 0
		runSize = 4
	)
	flags := f.u8()
	text, _ := f.wide()
	runs := 0
	var formats []byte
	if flags&rich != 0 {
		n := f.u32()
		if uint64(n) > uint64(len(f.b)/runSize) {
			f.take(-1)
		} else {
			runs = int(n) // fits int: at most len(f.b)
			formats = f.take(runs * runSize)
		}
	}
	if !p.holds(f, "a string") {
		return
	}
	p.begin(name, noEnd)
	defer p.end()
	if runs == 0 {
		p.run(text)
		return
	}
	// A run starts at a character and lasts until the next one: one that
	// starts before the run ahead of it holds nothing.
	from, font := 0, -1
	for i := range runs + 1 {
		to, next := len(text)/2, -1
		if i < runs {
			// [MS-XLSB] 2.5.144 StrRun: the first character, the font.
			run := formats[i*runSize:]
			to = min(int(binary.LittleEndian.Uint16(run)), to)
			next = int(binary.LittleEndian.Uint16(run[2:]))
		}
		if to > from {
			p.begin("r", noEnd)
			if font >= 0 && font < len(p.w.runFonts) {
				p.keepAttrs()
				p.kids = append(p.kids, p.w.runFonts[font])
			}
			p.run(text[2*from : 2*to])
			p.end()
			from = to
		}
		font = next
		if p.err != nil {
			return
		}
	}
}

// run adds the text of a run, or of a string without any.
func (p *part) run(text []byte) {
	p.begin("t", noEnd)
	p.text(xstring(text))
	p.end()
}

// shareFonts keeps the fonts of the styles part root as the properties of a
// run (ECMA-376 Part 1, 18.4.7 rPr), which name their font rFont.
func (p *part) shareFonts(root *ooxml.Element) {
	fonts := root.Child(ooxml.NSSpreadsheet, "fonts").Kids()
	p.w.runFonts = make([]*ooxml.Element, 0, len(fonts))
	for _, font := range fonts {
		p.begin("rPr", noEnd)
		for _, c := range font.Children {
			if c.Local != "name" {
				p.kids = append(p.kids, c)
				continue
			}
			v, _ := c.Attr("val")
			p.leaf("rFont", v)
		}
		props := p.open[len(p.open)-1].el
		p.end()
		p.kids = p.kids[:0]
		p.w.runFonts = append(p.w.runFonts, props)
		if p.err != nil {
			return
		}
	}
}
