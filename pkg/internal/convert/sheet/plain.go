package sheet

import (
	"math"
	"slices"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// plainCell is a cell of one line of one font, set where the page builder
// places it without a pass through the layout engine: nearly every cell of
// a sheet of data.
type plainCell struct {
	at   [2]int
	clip typeset.Rect
	// whole is set when the line stands inside clip, which then cuts nothing.
	whole bool
	text  *typeset.Text
}

// plainLine is what [pageBuilder.plainCell] places: the text of a cell's
// box, its size, and the room above and under the line.
type plainLine struct {
	x, width            float64
	top, height         float64
	padTop, padBottom   float64
	pitch               float64
	align               css.TextAlign
	vertical            VAlign
	clipX, clipW, clipH float64
}

// plainCell sets the text of d in f in the box l of the cell u, nil when the
// text asks for more than one line of one face, left to the layout engine:
// runs, blanks, breaks and tabs, spaces at an end, decorations, scripts,
// links, a symbol font, right-to-left text, a missing glyph, a box past the
// layout's limit, which the engine cuts. The line stands where the engine puts
// it: in a column flex box of l's paddings, half the leading above it (CSS 2.1,
// 10.8.1), on the baseline of the face f matches, whatever face the text falls
// back to.
func (b *pageBuilder) plainCell(u *unit, d *display, f font, l plainLine) *plainCell {
	if d.wrap || len(d.runs) > 0 || len(d.blanks) > 0 || u.cell.Href != "" || f.under != NoUnderline || f.strike || f.script != Baseline ||
		l.align != css.AlignLeft && l.align != css.AlignRight && l.align != css.AlignCenter ||
		len(f.families) > 0 && symbolfont.Recodes(f.families[0]) || l.top+l.height > b.layoutLimit() || !plainText(d.text) {
		return nil
	}
	p, rep := b.m.para(f, d.text)
	if p == nil || len(rep.MissingGlyphs) > 0 || len(rep.MissingEmoji) > 0 || len(rep.DefaultInstances) > 0 {
		return nil
	}
	line := p.Line(0, p.Len(), false)
	if len(line.Spans) != 1 || line.Spans[0].RTL || line.Spans[0].Text == nil || line.Width > l.width {
		return nil
	}
	sp := &line.Spans[0]
	x := l.x
	switch l.align { //nolint:exhaustive // the others stand at l.x.
	case css.AlignRight:
		x += l.width - line.Width
	case css.AlignCenter:
		x += float64((l.width - line.Width) / 2)
	}
	y, room := l.top+l.padTop, max(l.height-l.padTop-l.padBottom, 0)-l.pitch
	switch l.vertical {
	case VMiddle:
		y += float64(room / 2)
	case VBottom:
		y += room
	case VTop, VJustify, VDistributed:
	}
	up := b.m.ascent(f)
	y += float64((l.pitch-(up+b.m.descent(f)))/2) + up
	t := sp.Text
	t.Origin = typeset.Point{X: x, Y: y}
	t.Color = typeset.Color{R: f.color.R, G: f.color.G, B: f.color.B, A: f.color.A}
	clip := typeset.Rect{X: l.clipX, Y: u.y, Width: math.Max(l.clipW, 0.01), Height: l.clipH}
	return &plainCell{
		at: [2]int{u.r, u.c}, text: t, clip: clip,
		// A slanted glyph leans out of its advance.
		whole: !f.italic && x >= clip.X && x+line.Width <= clip.X+clip.Width && y-sp.Ascent >= clip.Y && y+sp.Descent <= clip.Y+clip.Height,
	}
}

// plainText reports a text of one line that starts and ends with a
// character that is not a space, without a control or a character read from
// right to left.
func plainText(s string) bool {
	if s == "" || s[0] == ' ' || s[len(s)-1] == ' ' {
		return false
	}
	for i, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		if r >= 0x80 && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) && (i == 0 || i+len(string(r)) == len(s))) {
			return false
		}
	}
	return !startsRTL(s)
}

// plainGroup is the plain text of one region of a page: its clipped group,
// whose content holds a nil fragment for every cell the layout engine lays
// out in its turn; laid is a region without plain text.
type plainGroup struct {
	group *typeset.Group
	laid  bool
	// holes counts the nil fragments.
	holes int
}

// plainRegion adds the cells of the region rg, nil for one the layout engine
// lays out, to the page's plain text, clipped to the region's box of height
// h, and an element for each.
func (b *pageBuilder) plainRegion(rg *region, h float64, cells []*plainCell) {
	content := make([]typeset.Fragment, len(cells))
	groups := make([]typeset.Group, len(cells))
	paths := make([]typeset.Path, len(cells))
	texts := make([][1]typeset.Fragment, len(cells))
	holes := 0
	for i, c := range cells {
		if c == nil {
			holes++
			continue
		}
		if !b.untagged {
			c.text.Parent = &typeset.StructElem{Role: "TD"}
			b.plainAt = append(b.plainAt, c.at)
			b.plainElems = append(b.plainElems, c.text.Parent)
		}
		if c.whole {
			content[i] = c.text
			continue
		}
		paths[i] = typeset.Path{Ops: rectOps(c.clip.X, c.clip.Y, c.clip.Width, c.clip.Height), Fill: &plainFill}
		texts[i][0] = c.text
		groups[i] = typeset.Group{Transform: typeset.Identity, Clip: &paths[i], Opacity: 1, Content: texts[i][:]}
		content[i] = &groups[i]
	}
	b.plain = append(b.plain, plainGroup{holes: holes, group: &typeset.Group{
		Transform: typeset.Identity, Clip: &typeset.Path{Ops: rectOps(rg.x0, rg.y0, max(rg.w, 0.01), h), Fill: &plainFill},
		Opacity: 1, Content: content,
	}})
}

// plainFill is the fill rule of a cell's clip.
var plainFill typeset.Fill

// plainText counts the regions that hold plain text.
func (b *pageBuilder) plainText() int {
	n := 0
	for _, p := range b.plain {
		if !p.laid {
			n++
		}
	}
	return n
}

// plainFragments returns the groups of the plain text.
func (b *pageBuilder) plainFragments() []typeset.Fragment {
	var out []typeset.Fragment
	for _, p := range b.plain {
		if p.laid {
			continue
		}
		for _, f := range p.group.Content {
			if f != nil {
				out = append(out, f)
			}
		}
	}
	return out
}

// plainPage returns the page's text, clipped to the page area of a layout
// height points tall: the regions' plain text, with the cells laid holds,
// the fragments of the layout of the others, each in its place: laid is one
// group, of a group for each region that has such cells and then the
// headings, a region's of a group for each cell. When laid is not of that
// shape, it stands under the plain text, whole.
func (b *pageBuilder) plainPage(height float64, laid []typeset.Fragment) []typeset.Fragment {
	page := &typeset.Group{
		Transform: typeset.Identity, Clip: &typeset.Path{Ops: rectOps(0, 0, max(b.dataW, 1), height), Fill: &plainFill},
		Opacity: 1,
	}
	regions, ok := b.laidRegions(laid)
	for _, p := range b.plain {
		var from *typeset.Group
		if ok && (p.laid || p.holes > 0) {
			from = regions[0].(*typeset.Group) //nolint:errcheck,forcetypeassert // checked by laidRegions.
			regions = regions[1:]
		}
		if p.laid {
			if from != nil {
				page.Content = append(page.Content, from)
			}
			continue
		}
		next := 0
		content := p.group.Content[:0]
		for _, f := range p.group.Content {
			if f == nil {
				if from == nil {
					continue
				}
				f = from.Content[next]
				next++
			}
			content = append(content, f)
		}
		p.group.Content = content
		page.Content = append(page.Content, p.group)
	}
	if ok {
		page.Content = append(page.Content, regions...)
		return []typeset.Fragment{page}
	}
	return append(slices.Clone(laid), page)
}

// laidRegions returns the content of the group laid holds when it has a
// group for each region with cells laid out, each of as many fragments as
// the region has such cells.
func (b *pageBuilder) laidRegions(laid []typeset.Fragment) ([]typeset.Fragment, bool) {
	if len(laid) != 1 {
		return nil, false
	}
	root, ok := laid[0].(*typeset.Group)
	if !ok {
		return nil, false
	}
	k := 0
	for _, p := range b.plain {
		if !p.laid && p.holes == 0 {
			continue
		}
		if k >= len(root.Content) {
			return nil, false
		}
		g, ok := root.Content[k].(*typeset.Group)
		if !ok || !p.laid && len(g.Content) != p.holes {
			return nil, false
		}
		k++
	}
	return root.Content, true
}

// para returns the text s shaped in the font f, the last one shaped when it
// is asked again: a cell's text is measured, then set. It is nil for a text
// that cannot be shaped.
func (m *measurer) para(f font, s string) (*text.Paragraph, text.Report) {
	k := measureKey{font: m.key(f), text: s}
	if m.last == nil || m.lastKey != k {
		p, rep, err := m.fonts.Shape(m.ctx, []text.ParagraphRun{{Text: s, Style: m.textStyle(f)}}, text.ParagraphOptions{Direction: text.LeftToRight})
		if err != nil {
			return nil, text.Report{}
		}
		p.Release()
		m.last, m.lastKey, m.lastReport = p, k, rep
	}
	return m.last, m.lastReport
}
