package xlsx

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// diagram reads into d the SmartArt diagram of the graphic data of a frame
// of the drawing part (ECMA-376 Part 1, 21.4.2.5 relIds) as a picture of
// its shapes: those of the drawing Excel saved for it (MS-ODRAWXML, 2.4),
// else those the layout engine lays out from the data model, layout
// definition, quick style and colours. It reports false, with a warning,
// for a diagram with neither.
//
// Excel lays the shapes out in the box the anchor prints, not in the one
// it takes on the screen, which the anchor's cells scale by one factor
// across and another down: a saved drawing keeps its proportions, centred
// in that box over the data model's background.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf83671_SmartArt_import.xlsx and
//     sc/tdf151818_SmartartThemeFontColor.xlsx: Excel prints the circles
//     and the boxes of the saved drawings over their anchors' boxes.
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/Photo_Formats_-_CGM-O12-XL-Pictures.xlsx
//     saves empty drawings: Excel prints the diagrams laid out.
func (w *sheetReader) diagram(part string, data *ooxml.Element, d *sheet.Drawing) bool {
	r := w.r
	dg := ooxml.LoadDiagram(r.ctx, r.pkg, part, data, understood, func(msg string, err error) {
		if !r.stop(err) {
			r.warn(warn.PartMalformed, warn.Approximated, msg)
		}
	})
	pw, ph := w.printedSize(d)
	var leaves []leaf
	if pw > 0 && ph > 0 {
		f := &diagramFrame{w: w, part: dg.DataPart, width: pw, height: ph, scale: 1}
		if dg.Saved != nil {
			if bg := dg.Backdrop(nsXDR); bg != nil {
				box := typeset.Rect{Width: pw, Height: ph}
				f.shape(bg, box, 0, box, 0)
			}
			tree := asSheetDrawing(dg.Saved.Child(ooxml.NSDsp, "spTree"), ooxml.NSDsp, 0)
			f.part = dg.SavedPart
			f.fit(tree)
			f.tree(tree)
			if !slices.ContainsFunc(dg.Points, func(p *ooxml.DiagramPoint) bool { return p.CustomText }) {
				f.fitText()
			}
		} else if root := dg.LayOut(r.ctx, emuOf(pw), emuOf(ph), r.diagramTextFits); root != nil {
			f.laidOut(root, 0, 0)
		}
		leaves = f.leaves
	}
	if len(leaves) == 0 {
		r.warn(warn.ContentUnsupported, warn.Omitted, "a SmartArt diagram is left out: the workbook holds neither its layout nor a drawing of it")
		return false
	}
	d.Shape, d.Text = true, leavesText(limits.BudgetFrom(r.ctx), leaves)
	d.Picture = r.composite(leaves, d)
	return d.Picture != nil
}

// diagramFrame collects the leaves of a diagram in a frame that prints
// width by height points; the relationships of part name its pictures. A
// point of a saved drawing prints scale points from the frame's corner, after
// x and y.
type diagramFrame struct {
	w             *sheetReader
	part          string
	width, height float64
	scale, x, y   float64
	leaves        []leaf
}

// fit sets the scale and place of the shapes of a saved drawing's shape
// tree: the largest scale at which the frame they were saved in, the
// anchor's box on the screen, fits the printed one, centred there. A
// drawing that does not fit across that box was saved with wider columns:
// its frame then leaves as much room right of its shapes as left of them.
func (f *diagramFrame) fit(tree *ooxml.Element) {
	w, h := f.w.r.onScreen(f.width, f.height)
	b := newInk()
	for _, k := range tree.Kids() {
		if x := k.Child(nsXDR, "spPr").Child(ooxml.NSA, "xfrm"); x != nil {
			r := xfrmRect(x)
			b.box(typeset.Identity, r.X, r.Y, r.X+r.Width, r.Y+r.Height)
		}
	}
	if r, ok := b.rect(); ok {
		if right := r.X + r.Width; right > w {
			w = right + max(0, r.X)
		}
		if bottom := r.Y + r.Height; bottom > h {
			h = bottom + max(0, r.Y)
		}
	}
	f.scale = min(f.width/w, f.height/h)
	f.x, f.y = (f.width-float64(w*f.scale))/2, (f.height-float64(h*f.scale))/2
}

// leastDiagramText is the smallest size in points a diagram's text is
// fitted at, the smallest Office offers a diagram.
const leastDiagramText = 5

// fitText shrinks the text of the frame's shapes, all by one factor that
// makes the largest a whole number of points, until no word breaks across
// lines and no text runs past its shape's insets, as Excel sizes the text
// of the diagram it lays out: the shapes of a saved drawing print smaller
// than their text was sized for.
func (f *diagramFrame) fitText() {
	largest := 0.0
	for _, l := range f.leaves {
		if l.text != nil {
			for _, p := range l.text.paras {
				for _, r := range p.runs {
					largest = max(largest, r.Style.Size)
				}
			}
		}
	}
	if largest <= leastDiagramText {
		return
	}
	r, box := f.w.r, typeset.Rect{Width: f.width, Height: f.height}
	// The sizes tried are largest, then the whole points below it.
	size := func(i int) float64 {
		if i == 0 {
			return largest
		}
		return max(math.Ceil(largest)-float64(i), leastDiagramText)
	}
	i := sort.Search(int(math.Ceil(largest))-leastDiagramText, func(i int) bool {
		for _, l := range f.leaves {
			if l.text != nil && !r.textFits(l.text.scaled(size(i)/largest), l.outer(box)) {
				return false
			}
		}
		return true
	})
	if i == 0 {
		return
	}
	for j := range f.leaves {
		if l := &f.leaves[j]; l.text != nil {
			l.text = l.text.scaled(size(i) / largest)
		}
	}
}

// placed returns the box b of a saved drawing as the frame prints it.
func (f *diagramFrame) placed(b typeset.Rect) typeset.Rect {
	return typeset.Rect{X: f.x + float64(b.X*f.scale), Y: f.y + float64(b.Y*f.scale), Width: b.Width * f.scale, Height: b.Height * f.scale}
}

// tree adds the shapes of a saved drawing's shape tree or group, whose
// offsets are the frame's own.
func (f *diagramFrame) tree(tree *ooxml.Element) {
	for _, k := range tree.Kids() {
		switch {
		case k.Is(nsXDR, "grpSp"):
			f.tree(k)
		case k.Is(nsXDR, "sp"):
			xfrm := k.Child(nsXDR, "spPr").Child(ooxml.NSA, "xfrm")
			rot, _, _ := ooxml.Transform2D(xfrm)
			b, tb, trot := xfrmRect(xfrm), xfrmRect(xfrm), rot
			if tx := k.Child(nsXDR, "txXfrm"); tx != nil {
				tb = xfrmRect(tx)
				trot, _, _ = ooxml.Transform2D(tx)
			}
			f.shape(k, f.placed(b), rot, f.placed(tb), trot)
		}
	}
}

// laidOut adds a laid out shape and its kids, at ox, oy EMU in the frame:
// a group draws only its kids.
func (f *diagramFrame) laidOut(ds *ooxml.DiagramShape, ox, oy int64) {
	x, y := ox+ds.X, oy+ds.Y
	if !ds.Group {
		preset := ds.Preset()
		draws := preset != "" && shape.Known(&shape.Geometry{Preset: preset})
		b := typeset.Rect{X: float64(x) / emuPerPoint, Y: float64(y) / emuPerPoint, Width: float64(max(0, ds.W)) / emuPerPoint, Height: float64(max(0, ds.H)) / emuPerPoint}
		rot := float64(ds.Rot)/60000 + ds.DiagramRot
		f.shape(ds.Element(nsXDR, preset, draws), b, rot, b, rot+float64(ds.TextRot))
	}
	for _, k := range ds.Kids {
		f.laidOut(k, x, y)
	}
}

// shape adds the shape sp in the box b turned by rot degrees, then its
// text in the box tb turned by trot degrees.
func (f *diagramFrame) shape(sp *ooxml.Element, b typeset.Rect, rot float64, tb typeset.Rect, trot float64) {
	at := func(l *leaf, b typeset.Rect, rot float64) {
		l.x, l.y, l.w, l.h, l.rot = b.X/f.width, b.Y/f.height, b.Width/f.width, b.Height/f.height, rot
	}
	first := len(f.leaves)
	f.w.leaves(f.part, sp, 0, 0, 1, 1, &f.leaves)
	for i := first; i < len(f.leaves); i++ {
		at(&f.leaves[i], b, rot)
		if l := f.leaves[i]; l.text != nil {
			txt := leaf{text: l.text}
			at(&txt, tb, trot)
			f.leaves[i].text = nil
			f.leaves = append(f.leaves, txt)
			break
		}
	}
}

// diagramTextFits is the measurement a laid out diagram sizes its text
// with ([reader.textFits]).
func (r *reader) diagramTextFits(ds *ooxml.DiagramShape) bool {
	sp := ds.Element(nsXDR, ds.Preset(), false)
	st := r.shapeTextOf(sp.Child(nsXDR, "txBody"), sp.Child(nsXDR, "style"))
	return st == nil || r.textFits(st, typeset.Rect{Width: float64(ds.W) / emuPerPoint, Height: float64(ds.H) / emuPerPoint})
}

// textFits reports a text that fits the box of its shape: its lines are no
// taller than the box less its insets and its widest word no wider, so
// that no word breaks across lines.
func (r *reader) textFits(st *shapeText, box typeset.Rect) bool {
	lay, ins, _, _ := sheet.TurnText(st.vert, box, st.insets)
	across := ins[css.Left] + ins[css.Right]
	w, h := lay.Width-across, lay.Height-ins[css.Top]-ins[css.Bottom]
	if !(w > 0) || !(h > 0) {
		return false
	}
	size := func(st *shapeText) (typeset.Rect, bool) {
		at := typeset.Rect{Width: lay.Width, Height: lay.Height}
		_, idx, top := st.layout(limits.WithLayoutRuns(r.ctx), r.fonts, at, ins, sheet.NoLine)
		return extentOf(idx, at, ins, top, typeset.Identity, false)
	}
	lines, ok := size(st)
	if !ok {
		// Text that does not lay out is drawn at the size it has: nothing
		// measures it smaller.
		return true
	}
	// A line too narrow for a word breaks it, so the words are measured
	// unwrapped, each on a line of its own.
	words := st.scaled(1)
	words.wrap = false
	for _, p := range words.paras {
		for i := range p.runs {
			p.runs[i].Text = aWordALine(p.runs[i].Text)
		}
	}
	widest, _ := size(words)
	return lines.Height <= h+1e-6 && widest.Width <= w+1e-6
}

// aWordALine returns s with a line break at each place a line may wrap: at
// its spaces, and after each ideograph or kana.
func aWordALine(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			sb.WriteByte('\n')
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana):
			sb.WriteRune(r)
			sb.WriteByte('\n')
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// printedSize returns the size in points the box of the drawing d prints
// at, before the sheet's scale: a two-cell anchor's from the cells it
// spans, a hidden column or row taking none.
func (w *sheetReader) printedSize(d *sheet.Drawing) (width, height float64) {
	if d.To == nil {
		return d.Width, d.Height
	}
	sh, from, to := w.sh, d.From, *d.To
	width = float64(float64(to.Column-from.Column)*sh.DefaultColumnWidth) + to.DX - from.DX
	for _, c := range sh.Columns {
		n := min(c.Last, to.Column-1) - max(c.First, from.Column) + 1
		if n <= 0 {
			continue
		}
		cw := c.Width
		switch {
		case c.Hidden:
			cw = 0
		case cw == 0:
			cw = sh.DefaultColumnWidth
		}
		width += float64(float64(n) * (cw - sh.DefaultColumnWidth))
	}
	if sh.ShowFormulas {
		// Its columns print twice as wide.
		width += width - (to.DX - from.DX)
	}
	unlisted := sh.DefaultRowHeight
	if sh.UnlistedRowsHidden {
		unlisted = 0
	}
	return width, float64(float64(to.Row-from.Row)*unlisted) + to.DY - from.DY + w.rowsPast(from.Row, to.Row, unlisted)
}

// rowBlock is how many rows [sheetReader.rowsPast] adds up at once.
const rowBlock = 1024

// blockKey is what the sums of the blocks of a sheet's rows are of: the
// count of rows, and the height they are measured against.
type blockKey struct {
	rows   int
	height float64
}

// rowsPast returns how much taller than height each, a row the sheet does
// not list, its rows from first to before end print together. The sums of
// whole blocks of rows are kept, so that a sheet of a million rows costs each
// of its diagrams no more than a few thousand steps.
func (w *sheetReader) rowsPast(first, end int, height float64) float64 {
	rows := w.sh.Rows
	past := func(rows []sheet.Row) float64 {
		sum := 0.0
		for i := range rows {
			h := rows[i].Height
			switch {
			case rows[i].Hidden:
				h = 0
			case h == 0:
				h = w.sh.DefaultRowHeight
			}
			sum += h - height
		}
		return sum
	}
	if of := (blockKey{len(rows), height}); w.blocksOf != of {
		w.blocksOf, w.blocks = of, w.blocks[:0]
		for i := rowBlock; i <= len(rows); i += rowBlock {
			w.blocks = append(w.blocks, past(rows[i-rowBlock:i]))
		}
	}
	at := func(index int) int {
		return sort.Search(len(rows), func(i int) bool { return rows[i].Index >= index })
	}
	i, j := at(first), at(end)
	sum := 0.0
	for i < j {
		if i%rowBlock == 0 && j-i >= rowBlock {
			sum += w.blocks[i/rowBlock]
			i += rowBlock
			continue
		}
		next := min(j, i-i%rowBlock+rowBlock)
		sum += past(rows[i:next])
		i = next
	}
	return sum
}

// onScreen returns the size on the screen, in points, of a box of cells
// that prints width by height points ([reader.anchorOf]).
func (r *reader) onScreen(width, height float64) (float64, float64) {
	return width * max(r.screenDigit, 1) / (r.digitWidth * screenPixelsPerPoint), height * max(r.standardScreen, 1) / (r.standardPrinted * printerPixel * screenPixelsPerPoint)
}

// emuPerPoint is the number of EMU in a point (ECMA-376 Part 1, 20.1.2.1).
const emuPerPoint = 12700

// emuOf returns pt points in EMU.
func emuOf(pt float64) int64 { return int64(math.Round(pt * emuPerPoint)) }

// xfrmRect returns the offset and size of a DrawingML transform in points
// (20.1.7.6 xfrm: off, ext).
func xfrmRect(xfrm *ooxml.Element) typeset.Rect {
	off, ext := xfrm.Child(ooxml.NSA, "off"), xfrm.Child(ooxml.NSA, "ext")
	return typeset.Rect{X: emuAttr(off, "x"), Y: emuAttr(off, "y"), Width: max(0, emuAttr(ext, "cx")), Height: max(0, emuAttr(ext, "cy"))}
}
