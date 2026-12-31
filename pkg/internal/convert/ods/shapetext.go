package ods

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The text of a shape whose styles set no font: Liberation Serif at 12
// points.
//
// # Corpus evidence
//
//   - probe, ods: through gotenberg/gotenberg:9.4.1, the text of a custom
//     shape, a rectangle, an ellipse and a text box of a spreadsheet whose
//     styles set no font prints in Liberation Serif at 12 points.
const (
	shapeTextFamily = "Liberation Serif"
	shapeTextSize   = 12.0
)

// shapePara is one paragraph of a shape's text: its runs, and the share
// of a line's free room before it, 0 left, 0.5 centred, 1 right.
type shapePara struct {
	runs  []text.Run
	shift float64
	size  float64
}

// shapeText is the text of a drawing shape or a text box of a sheet's
// drawing layer: its paragraphs, the padding of its text area, top,
// right, bottom, left, and where the text sits in it.
type shapeText struct {
	paras []shapePara
	pad   [4]float64
	// vertical is the draw:textarea-vertical-align: "top", "middle" or
	// "bottom".
	vertical string
	// narrow makes the block of lines as wide as the widest, across the share
	// of the room this leaves in the area before it
	// (draw:textarea-horizontal-align left, center and right); the block spans
	// the area otherwise (justify).
	narrow bool
	across float64
	// runOn never wraps the lines: a block wider than the area runs past the
	// sides across leaves it, past the right one when the block is not narrow.
	// The share before of what passes the area then falls before it.
	runOn  bool
	before float64
	// mode turns the lines in the area ([sheet.TurnText]), pad staying on its
	// sides of the shape; vertical and across are those of the turned area.
	mode css.WritingMode
	// late takes the error of a paragraph that does not lay out.
	late *lateText
}

// shapeTextOf reads the paragraphs of container, a drawing shape or the
// draw:text-box of a frame, in the graphic style p and the text
// properties of the shape's graphic style styleName (ODF 1.3, Part 3,
// 10.3 and 10.4.3; 20.167 draw:textarea-vertical-align, 20.166
// draw:textarea-horizontal-align, 20.230 fo:padding); nil when they hold
// no text. The lines wrap in the shape's box less its padding, each
// paragraph aligned as its style's fo:text-align says, and sit at the
// top, the middle or the bottom of the area: at the top by default, the
// block of lines centred across a custom shape and wherever the style
// asks. fill is the draw:fill of a shape whose styles state none.
//
// The lines of a shape that is neither a custom shape, a caption nor a text
// box run on past its sides, whatever fo:wrap-option says, but where
// [odf.PlainTextWraps].
//
// The writing modes of the shape turn its lines ([odf.ShapeWritingMode]).
//
// # Corpus evidence
//
//   - probe, ods: through gotenberg/gotenberg:9.4.1, the text of a
//     rectangle, an ellipse and a text box whose styles set no text area
//     starts at the shape's top left corner, without padding; that of a
//     custom shape is centred across it, its lines starting at one edge;
//     textarea-vertical-align bottom and middle put it at the bottom and
//     in the middle.
//   - probe, ods: two centered lines stand centered on each other at the left
//     or the right of a rectangle, a custom shape and a text box under a
//     textarea-horizontal-align of left or right.
//   - probe, ods: a rectangle, an ellipse and a polygon print a line longer
//     than they are wide in one line, under a fo:wrap-option of wrap too,
//     from the left edge under a textarea-horizontal-align of left or
//     justify, centered under center and up to the right edge under right.
//   - probe, ods: a shape and a text box whose own style states tb-rl print
//     their lines downward from the right side, Chinese characters upright, a
//     line longer than a rectangle is high running past its bottom under a
//     textarea-vertical-align of top, and both its ends under none or
//     justify. A textarea-horizontal-align of center and left puts the lines
//     in the middle and against the left side, a textarea-vertical-align of
//     middle and bottom in the middle and down to the bottom.
//   - probe, ods: text of no color in a shape or a text box prints in the
//     automatic color, white on a dark fill ([odf.DrawStyles.Behind]).
func (r *reader) shapeTextOf(container *odf.Element, styleName string, p odf.Props, fill string) *shapeText {
	custom := container.Is(odf.NSDraw, "custom-shape")
	paras := paragraphsOf(r.ctx, container)
	if r.fonts == nil || len(paras) == 0 {
		return nil
	}
	if container.Child(odf.NSText, "list") != nil {
		r.warn("shape-list", warn.ContentUnsupported, warn.Approximated, "the bullets and numbers of a drawing's lists are not drawn")
	}
	own := r.styles.ShapeTextLayers(odf.ScopeContent, styleName, odf.TextProps)
	base := r.foldFont(newFont(), own)
	if len(base.Families) == 0 {
		base.Families = []string{shapeTextFamily}
	}
	if !hasSize(own) {
		base.Size = shapeTextSize
	}
	st := &shapeText{vertical: p.Get("draw:textarea-vertical-align"), narrow: custom, across: 0.5, late: r.late}
	st.runOn = !custom && !container.Is(odf.NSDraw, "caption") && !container.Is(odf.NSDraw, "text-box") && !odf.PlainTextWraps(p)
	align := ""
	for _, l := range r.styles.ShapeTextLayers(odf.ScopeContent, styleName, odf.ParagraphProps) {
		align = cmp.Or(l.Get("fo:text-align"), align)
	}
	for _, s := range r.styles.Chain(odf.ScopeContent, odf.FamilyParagraph, container.A(odf.NSDraw, "text-style-name")) {
		align = cmp.Or(s.Props(odf.ParagraphProps).Get("fo:text-align"), align)
	}
	st.before = odf.OverflowBefore(align, odf.AbsoluteStartEnd(r.pkg))
	switch p.Get("draw:textarea-horizontal-align") {
	case "left":
		st.narrow, st.across = true, 0
	case "center":
		st.narrow = true
	case "right":
		st.narrow, st.across = true, 1
	case "justify":
		st.narrow = false
	}
	st.mode = odf.ShapeWritingMode(r.styles.Chain(odf.ScopeContent, odf.FamilyGraphic, styleName), p, custom)
	if st.mode == css.VerticalRL {
		st.alignLines(p)
	}
	st.pad = odf.ShapePadding(p, st.pad)
	for _, c := range paras {
		name := c.A(odf.NSText, "style-name")
		f := r.foldFont(base, r.styles.Layers(odf.ScopeContent, odf.FamilyParagraph, name, odf.TextProps))
		para := shapePara{size: f.Size}
		switch r.styles.Resolve(odf.ScopeContent, odf.FamilyParagraph, name, odf.ParagraphProps).Get("fo:text-align") {
		case "center":
			para.shift = 0.5
		case "end", "right":
			para.shift = 1
		}
		r.shapeRuns(c, f, &para.runs, 0)
		if st.mode == css.VerticalRL {
			for i := range para.runs {
				para.runs[i].Style.Orientation = text.OrientMixed
			}
		}
		st.paras = append(st.paras, para)
	}
	r.paintAutomatic(st, r.drawStyles().Behind(p, fill))
	return st
}

// alignLines places the vertical lines of st, whose first one is at the right
// of the area. The alignments of the graphic properties p stay those of the
// page: draw:textarea-horizontal-align places the block of lines across the
// area, from its right side unless it says center or left, and
// draw:textarea-vertical-align along them.
func (st *shapeText) alignLines(p odf.Props) {
	st.narrow, st.across, st.before = true, 0, 0.5
	switch p.Get("draw:textarea-vertical-align") {
	case "top":
	case "middle":
		st.across = 0.5
	case "bottom":
		st.across = 1
	default:
		st.narrow = false
	}
	switch p.Get("draw:textarea-horizontal-align") {
	case "center":
		st.vertical = "middle"
	case "left":
		st.vertical = "bottom"
	default:
		st.vertical = "top"
	}
}

// paintAutomatic gives the runs of st without a color the automatic one: white
// on a dark fill b, black elsewhere.
func (r *reader) paintAutomatic(st *shapeText, b odf.Behind) {
	automatic := sync.OnceValue(func() typeset.Color {
		if office.LibreOfficeDark(b.Color(r.ctx, &r.pictureColors)) {
			return typeset.Color{R: 1, G: 1, B: 1, A: 1}
		}
		return typeset.Color{A: 1}
	})
	for _, p := range st.paras {
		for i := range p.runs {
			if p.runs[i].Style.Color.A == 0 {
				p.runs[i].Style.Color = automatic()
			}
		}
	}
}

// hasSize reports text property layers that set a font size.
func hasSize(layers []odf.Props) bool {
	for _, l := range layers {
		if l.Has("fo:font-size") {
			return true
		}
	}
	return false
}

// shapeRuns appends the runs of the text of el in the font f to out: a
// text:span in its own font over f (6.1.7), a text:s as its spaces
// (6.1.3), a tab as a space, a line break as a new line.
func (r *reader) shapeRuns(el *odf.Element, f sheet.Font, out *[]text.Run, depth int) {
	if depth > odf.MaxDepth {
		return
	}
	if f.Underline != sheet.NoUnderline || f.Strike || f.Script != sheet.Baseline {
		r.warn("shape-text-lines", warn.ContentUnsupported, warn.Approximated, "the underlines, the struck text and the raised or lowered text of drawings are drawn plain")
	}
	style := runStyle(f)
	add := func(s string) {
		*out = append(*out, text.Run{Text: s, Style: style})
	}
	for _, c := range el.Children {
		switch {
		case c.IsText():
			add(c.Text)
		case c.Is(odf.NSText, "s"):
			add(r.spaces(c))
		case c.Is(odf.NSText, "tab"):
			add(" ")
		case c.Is(odf.NSText, "line-break"):
			add("\n")
		case c.Is(odf.NSText, "span"):
			sf := f
			if s := r.spanFont(f, nil, c.A(odf.NSText, "style-name")); s != nil {
				sf = *s
			}
			r.shapeRuns(c, sf, out, depth+1)
		default:
			r.shapeRuns(c, f, out, depth+1)
		}
	}
}

// runStyle returns the text style of the sheet font f, without a color where f
// has the automatic one.
func runStyle(f sheet.Font) text.Style {
	s := text.Style{Families: f.Families, Size: f.Size, Italic: f.Italic}
	if f.Bold {
		s.Weight = 700
	}
	if f.Color.A > 0 {
		s.Color = typeset.Color{R: f.Color.R, G: f.Color.G, B: f.Color.B, A: f.Color.A}
	}
	return s
}

// draw lays the text out in box, the shape's own box, and returns its
// glyph runs ([shapeText.lay]).
func (st *shapeText) draw(ctx context.Context, fonts *text.Fonts, box typeset.Rect) []typeset.Fragment {
	frags, _ := st.lay(ctx, fonts, box)
	return frags
}

// lay lays the text out in box, the shape's own box, and returns its glyph runs
// and the block its lines fill. A paragraph that does not lay out draws nothing
// and is reported to st.late.
func (st *shapeText) lay(ctx context.Context, fonts *text.Fonts, box typeset.Rect) ([]typeset.Fragment, typeset.Rect) {
	box, pad, turn, turned := sheet.TurnText(st.mode, box, st.pad)
	avail := box.Width - pad[1] - pad[3]
	w := avail
	if w <= 0 || st.runOn {
		// Nothing wraps, nor does it where padding leaves no room: the lines
		// lay out in a width far past a line's.
		w = 1 << 16
	}
	type placed struct {
		line  text.Line
		shift float64
	}
	var lines []placed
	height, widest := 0.0, 0.0
	for _, p := range st.paras {
		runs := p.runs
		if len(runs) == 0 {
			runs = []text.Run{{Text: " ", Style: text.Style{Size: p.size, Families: []string{shapeTextFamily}}}}
		}
		ls, _, err := fonts.Layout(ctx, runs, w, text.Options{Whitespace: text.Preserve})
		if err != nil {
			st.late.add(err)
			continue
		}
		for _, l := range ls {
			lines = append(lines, placed{l, p.shift})
			height += l.Ascent + l.Descent + l.LineGap
			widest = max(widest, l.Width)
		}
	}
	top := box.Y + pad[0]
	inner := box.Height - pad[0] - pad[2]
	switch st.vertical {
	case "middle":
		top += float64((inner - height) / 2)
	case "bottom":
		top += inner - height
	}
	left, span := box.X+pad[3], avail
	switch {
	case st.narrow && (widest < avail || st.runOn):
		left += float64((avail - widest) * st.across)
		span = widest
	case st.runOn:
		span = max(avail, widest)
		left += float64((avail - span) * st.before)
	}
	out := make([]typeset.Fragment, 0, len(lines))
	y := top
	for _, pl := range lines {
		l := pl.line
		y += l.Ascent
		x := left + float64((span-l.Width)*pl.shift)
		out = append(out, l.At(x, y)...)
		y += l.Descent + l.LineGap
	}
	block := typeset.Rect{X: left, Y: top, Width: span, Height: height}
	if !turned || len(out) == 0 {
		return out, block
	}
	return []typeset.Fragment{&typeset.Group{Transform: turn, Opacity: 1, Content: out}}, turn.Bounds(block)
}

// losses reports what LibreOffice does to the text st of the shape or text box
// el, w by h points and of the graphic properties p, and the sheet does not
// ([odf.WrappedTextLosses], [odf.TextSizing]).
func (r *reader) losses(el *odf.Element, p odf.Props, st *shapeText, w, h float64) {
	if st == nil {
		return
	}
	lost := odf.WrappedTextLosses(el, p)
	if t := odf.TextSizingOf(el, p, st.mode.Vertical()); t != (odf.TextSizing{}) {
		_, block := st.lay(limits.WithLayoutRuns(r.ctx), r.fonts, typeset.Rect{Width: w, Height: h})
		need, room := block.Height, h-st.pad[0]-st.pad[2]
		if st.mode.Vertical() {
			need, room = block.Width, w-st.pad[1]-st.pad[3]
		}
		if msg := t.Loss(need, room); msg != "" {
			lost = append(lost, msg)
		}
	}
	for _, msg := range lost {
		r.warn(msg, warn.ContentUnsupported, warn.Approximated, msg)
	}
}

// shown returns the text st shows, charged against mem ([sheet.Drawing.Text]).
func (st *shapeText) shown(mem *limits.Budget) string {
	paras := make([]string, 0, len(st.paras))
	for _, p := range st.paras {
		var sb strings.Builder
		for _, r := range p.runs {
			sb.WriteString(r.Text)
		}
		paras = append(paras, sb.String())
	}
	return office.Caption(mem, paras...)
}

// withText returns art with the text st drawn over it in the shape's
// unturned box, turned with the shape.
func (r *reader) withText(art shapeArt, st *shapeText) shapeArt {
	lb := art.logic
	if st == nil || lb == nil {
		return art
	}
	fonts, shapeLocal := r.fonts, lb.local
	local := func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
		return append(shapeLocal(ctx, box), st.draw(ctx, fonts, box)...)
	}
	nb := *lb
	nb.local = local
	m := lb.lin
	m.E, m.F = lb.x, lb.y
	art.logic = &nb
	art.text = st.shown(limits.BudgetFrom(r.ctx))
	art.draw = func(ctx context.Context) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: local(ctx, typeset.Rect{Width: nb.w, Height: nb.h})}}
	}
	return art
}

// alongLine returns art, a draw:line or a draw:connector between (x1, y1) and
// (x2, y2), with the text st drawn over it: along a line, from its first point
// to its second, and level in the box of a connector.
//
// # Corpus evidence
//
//   - probe, ods: the text of a draw:line runs along it from its start to its
//     end, upside down where it goes left, under it, across it or over it as
//     draw:textarea-vertical-align says; that of a connector stands level in
//     its box. Text under the last line of a sheet prints whole, and that of
//     a line of draw:stroke none prints.
//   - probe, ods: under a fo:padding-top of 0.5 cm and no padding at the
//     bottom, the text of a line of draw:textarea-vertical-align top stands
//     where it does without padding, that of bottom 0.5 cm lower; a
//     fo:padding-bottom of 0.5 cm alone moves the first 0.5 cm up and not the
//     second.
func (r *reader) alongLine(art shapeArt, st *shapeText, connector bool, x1, y1, x2, y2 float64) shapeArt {
	if st == nil {
		return art
	}
	m, box := typeset.Translate(min(x1, x2), min(y1, y2)), typeset.Rect{Width: math.Abs(x2 - x1), Height: math.Abs(y2 - y1)}
	if l := detmath.Hypot(x2-x1, y2-y1); !connector && l > 0 {
		cos, sin := (x2-x1)/l, (y2-y1)/l
		m, box = typeset.Matrix{A: cos, B: sin, C: -sin, D: cos, E: x1, F: y1}, typeset.Rect{Width: l}
		// Without a height, the text area is what the padding spans.
		st.pad[0], st.pad[2] = -st.pad[2], -st.pad[0]
	}
	fonts, line := r.fonts, art.draw
	// The text widens the drawing, but not past the sheet's origin, which would
	// move it.
	_, block := st.lay(limits.WithLayoutRuns(r.ctx), fonts, box)
	b := m.Bounds(block)
	left, top := min(max(b.X, 0), art.bounds.X), min(max(b.Y, 0), art.bounds.Y)
	art.bounds = art.bounds.Union(typeset.Rect{X: left, Y: top, Width: max(b.X+b.Width-left, 0), Height: max(b.Y+b.Height-top, 0)})
	art.text = st.shown(limits.BudgetFrom(r.ctx))
	art.draw = func(ctx context.Context) []typeset.Fragment {
		return append(line(ctx), &typeset.Group{Transform: m, Opacity: 1, Content: st.draw(ctx, fonts, box)})
	}
	return art
}

// textBox adds the text box tb of the frame el (ODF 1.3, Part 3, 10.4.3)
// as a drawing of its text in the frame's box, with the fill and the line
// its graphic style sets: a frame fills and strokes nothing unless its
// style asks, where a drawing shape takes LibreOffice's pool colours.
func (r *reader) textBox(ts *tableState, el, tb *odf.Element, at *sheet.Anchor) {
	if at != nil && (ts.rowHidden || ts.colHidden(at.Column)) {
		return
	}
	styleName := el.A(odf.NSDraw, "style-name")
	p := r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, styleName, odf.GraphicProps)
	st := r.shapeTextOf(tb, styleName, p, "none")
	if st == nil {
		return
	}
	paint, hatch, line := r.shapePaint(p), r.shapeHatch(p), r.shapeLine(p)
	if v, _ := p.Lookup("draw:fill"); v == "" || v == "none" {
		paint = nil
	}
	if v, _ := p.Lookup("draw:stroke"); v == "" || v == "none" {
		line = nil
	}
	dx, dy := 0.0, 0.0
	if at != nil {
		dx, dy = ts.colLeft(at.Column), ts.rowY
	}
	art, ok := r.geometryArt(el, paint, hatch, line, dx, dy)
	if !ok {
		return
	}
	if art.logic != nil {
		r.losses(tb, p, st, art.logic.w, art.logic.h)
	}
	r.place(ts, el, at, r.withText(art, st))
}

// paragraphsOf returns the paragraphs of the text of el ([allParagraphs]),
// none when all are empty.
func paragraphsOf(ctx context.Context, el *odf.Element) []*odf.Element {
	out := allParagraphs(ctx, el)
	if !slices.ContainsFunc(out, func(p *odf.Element) bool { return strings.TrimSpace(p.TextContent()) != "" }) {
		return nil
	}
	return out
}

// allParagraphs returns the paragraphs of the text of el (ODF 1.3, Part 3,
// 5.1), those of its lists and sections included, in order; those walked so
// far once ctx ends.
func allParagraphs(ctx context.Context, el *odf.Element) []*odf.Element {
	var out []*odf.Element
	treewalk.Walk(ctx, func(s *treewalk.Stack[*odf.Element], e *odf.Element) bool {
		switch {
		case e.Is(odf.NSText, "p") || e.Is(odf.NSText, "h"):
			out = append(out, e)
		case e == el || e.Name.Space == odf.NSText && textHolders[e.Name.Local]:
			s.Push(e.Children...)
		}
		return true
	}, el)
	return out
}

// textHolders are the elements of a shape's text that hold paragraphs of it:
// a list with its items and headers, a numbered paragraph, a section (ODF
// 1.3, Part 3, 5.3 and 5.4).
var textHolders = map[string]bool{"list": true, "list-item": true, "list-header": true, "numbered-paragraph": true, "section": true}

// lateText holds the error of a text that did not lay out as the pages were
// drawn, once the reader's warnings are given.
type lateText struct {
	mu  sync.Mutex
	err error
}

// add keeps err when it is the first; a nil l drops it.
func (l *lateText) add(err error) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		l.err = err
	}
}

// warnings returns the warning for the text that did not lay out, none when
// every one did.
func (l *lateText) warnings() []typeset.Warning {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		return nil
	}
	return []typeset.Warning{{Code: warn.TextNotLaidOut, Effect: warn.Omitted, Message: "a drawing's text could not be laid out: " + l.err.Error()}}
}
