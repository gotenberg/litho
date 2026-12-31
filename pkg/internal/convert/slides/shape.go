package slides

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/go-text/typesetting/font"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// shape returns the fragments of s in its parent's coordinates, m mapping
// those to the slide's, recording its links
// and hanging its structure from parent. A picture's own fill paints under
// it and its line over it, as Impress draws a picture whose shape
// properties fill and stroke it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/tdf163803_image_with_fill.pptx prints its
//     picture's fill under it.
func (b *builder) shape(s *Shape, m typeset.Matrix, parent *typeset.StructElem) []typeset.Fragment {
	if s == nil {
		return nil
	}
	if !b.reached(s) {
		_, page := b.doc.nouns()
		b.warn(warn.ContentUnsupported, warn.Omitted, named("shape", s.Name)+" has no size or lies too far from its "+page+" and is left out")
		return nil
	}
	if s.Decorative && parent != nil {
		return b.decorative(s, m, parent)
	}
	if b.ctx.Err() != nil {
		return nil
	}
	if !b.mem.Take(1, shapeCost, "shapes") {
		// The refusal stops the conversion, which reports it.
		return nil
	}
	b.holder = s.Name
	sm := shapeMatrix(s, s.Box)
	var out []typeset.Fragment
	box := s.Box
	switch s.Kind {
	case KindGeometry:
		return b.geometry(s, m, parent)
	case KindPicture:
		if s.Picture == nil || (s.Picture.Source == nil && s.Picture.Vector == nil) {
			b.warn(warn.PictureMissing, warn.Omitted, named("picture", s.Name)+" has nothing to draw")
			return nil
		}
		fig := &typeset.StructElem{Role: "Figure", Alt: s.Alt}
		if s.Formula {
			fig.Role = "Formula"
		}
		// Everything the picture draws is the Figure's content: the image,
		// the clip that crops it, the paths and text of a vector picture
		// (ISO 32000-1, 14.8.4.5, Table 340; ISO 14289-1, 7.1 and 7.3), but
		// for a lettered one nothing describes.
		frags := b.picture(s.Picture, box)
		told := len(frags) > 0
		if s.Lettered && s.Alt == "" {
			fig.Role = "P"
			told = adopted(frags, fig)
		} else {
			adopt(frags, fig)
		}
		if told {
			parent.Kids = append(parent.Kids, fig)
		}
		// The picture's own fill paints under it and its line over it, the
		// light of its bevel between the two.
		ops := typeset.RectOps(box)
		b.fillPlace = sm
		frags = append(b.fill(&s.Fill, box, ops, shape.FillNorm), frags...)
		b.fillPlace = typeset.Matrix{}
		if bands := b.pictureBevel(s, box); len(bands) > 0 {
			out = b.onFront(s.Scene, b.contentEffects(s, frags, m), box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))
			out = append(out, bands...)
			out = append(out, b.onFront(s.Scene, b.stroke(&s.Line, ops), box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))...)
			break
		}
		frags = append(frags, b.stroke(&s.Line, ops)...)
		out = b.onFront(s.Scene, b.contentEffects(s, frags, m), box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))
	case KindChart:
		if s.Chart == nil {
			return nil
		}
		frags := chart.Render(b.ctx, b.fonts, s.Chart, box)
		if len(frags) > 0 && parent != nil {
			fig := b.chartFigure(s)
			adopt(frags, fig)
			parent.Kids = append(parent.Kids, fig)
		}
		out = group(sm, frags)
	case KindTable:
		out = group(sm, b.contentEffects(s, b.table(s, parent), m))
	case KindSphere:
		out = group(sm, b.sphere(s, box))
	case KindGroup:
		child, sx, sy := b.childSpace(s)
		inner := sm.Then(m)
		elem := parent
		if s.Alt != "" && parent != nil {
			elem = &typeset.StructElem{}
		}
		var frags []typeset.Fragment
		for _, k := range s.Kids {
			if k == nil {
				continue
			}
			// The kid's box mapped from the child space onto the group's
			// box; the kid keeps its own turn and flips.
			kk := *k
			kk.Box = kidBox(k, child, box, sx, sy)
			frags = append(frags, b.shape(&kk, inner, elem)...)
		}
		if elem != parent && len(frags) > 0 {
			describeGroup(s.Alt, frags, elem, parent)
		}
		out = group(sm, frags)
	}
	if over, ok := b.drawnBox(s); ok {
		b.link(s, sm.Then(m), over, parent)
	}
	return out
}

// drawnBox returns the box of s, or, of a group that reaches farther than one
// shape may, the box of those of its shapes that are drawn ([builder.reached]);
// ok is false for none.
func (b *builder) drawnBox(s *Shape) (box typeset.Rect, ok bool) {
	if s.Kind != KindGroup || b.inReach(s.Box) {
		return s.Box, true
	}
	for _, k := range s.Kids {
		if k == nil || !b.reached(k) {
			continue
		}
		kid, drawn := b.drawnBox(k)
		switch {
		case !drawn:
		case !ok:
			box, ok = kid, true
		default:
			box = box.Union(kid)
		}
	}
	return box, ok
}

// reached reports whether s is drawn where it lies ([builder.inReach]). The box
// of a group whose shapes are placed on the slide itself places nothing: each
// of them is drawn or left out by its own.
func (b *builder) reached(s *Shape) bool {
	return b.inReach(s.Box) || s.Kind == KindGroup && s.Child == s.Box && within(s.Box, math.MaxFloat64)
}

// childSpace returns the space the shapes of the group s are placed in and the
// scales that map it onto the group's box: the box itself for a group whose
// shapes are placed on the slide, as an OpenDocument one's.
func (b *builder) childSpace(s *Shape) (child typeset.Rect, sx, sy float64) {
	if s.Child == s.Box || !b.usable(s.Child) {
		return s.Box, 1, 1
	}
	return s.Child, s.Box.Width / s.Child.Width, s.Box.Height / s.Child.Height
}

// describeGroup hangs from parent a group described as alt, which draws
// frags and whose shapes hung their structure from elem. A group whose
// shapes hold no text and no description of their own is one Figure of all
// it draws, as a described shape is ([builder.geometry]). Any other is a Div
// of what its shapes hold, with alt as its title (ISO 32000-1, 14.7.2,
// Table 323 /T): as /Alt it would replace the text and the descriptions a
// reader walks. The Link elements of a Figure's shapes stay beside it (ISO
// 14289-1, 7.18.1).
func describeGroup(alt string, frags []typeset.Fragment, elem, parent *typeset.StructElem) {
	if slices.ContainsFunc(elem.Kids, tellsMore) {
		parent.Kids = append(parent.Kids, &typeset.StructElem{Role: "Div", Title: alt, Kids: elem.Kids})
		return
	}
	fig := &typeset.StructElem{Role: "Figure", Alt: alt}
	adopt(frags, fig)
	parent.Kids = append(append(parent.Kids, fig), links(elem, nil)...)
}

// tellsMore reports whether e, an element of a group's shape, tells a
// reader more than the group's description: text, a table, a description of
// its own. A Figure without one, and a Link, which stays beside the group's
// Figure, do not.
func tellsMore(e *typeset.StructElem) bool {
	switch {
	case e == nil || e.Role == "Link":
		return false
	case e.Role == "Figure":
		return e.Alt != "" || slices.ContainsFunc(e.Kids, tellsMore)
	}
	return true
}

// kidBox returns the box of k, a kid of a group whose child space child
// maps onto the group's box by the scales sx and sy (ECMA-376 Part 1,
// 20.1.7.6 chOff and chExt). The box's center maps through the scales;
// its extents scale with them, swapped for a kid turned nearer a quarter
// turn than a half one, whose width then runs along the group's height,
// so that the kid keeps its shape where a group stretches it, as
// PowerPoint draws it.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/tdf141463_GroupTransform.pptx's 226.8 by 113.4
//     point shape turned 80 degrees in a group that scales y by 2/3 prints
//     151.2 by 113.4 points.
func kidBox(k *Shape, child, box typeset.Rect, sx, sy float64) typeset.Rect {
	out := typeset.Rect{
		X: box.X + float64((k.Box.X-child.X)*sx), Y: box.Y + float64((k.Box.Y-child.Y)*sy),
		Width: float64(k.Box.Width * sx), Height: float64(k.Box.Height * sy),
	}
	if r := math.Mod(math.Mod(k.Rotation, 180)+180, 180); r < 45 || r >= 135 || sx == sy {
		return out
	}
	w, h := float64(k.Box.Width*sy), float64(k.Box.Height*sx)
	out.X += float64((out.Width - w) / 2)
	out.Y += float64((out.Height - h) / 2)
	out.Width, out.Height = w, h
	return out
}

// decorative returns the fragments of s, a shape its source marks as
// carrying no meaning, as artifacts (ISO 32000-1, 14.8.2.2.2; ISO 14289-1,
// 7.1): drawn as any shape, with no structure element of its own. The Link
// elements of its links still hang from parent, since every link
// annotation needs one (ISO 14289-1, 7.18.1).
func (b *builder) decorative(s *Shape, m typeset.Matrix, parent *typeset.StructElem) []typeset.Fragment {
	kept := *s
	kept.Decorative = false
	scratch := &typeset.StructElem{}
	out := b.shape(&kept, m, scratch)
	adopt(out, nil)
	parent.Kids = append(parent.Kids, links(scratch, nil)...)
	return out
}

// links appends to out the Link elements under e, depth first.
func links(e *typeset.StructElem, out []*typeset.StructElem) []*typeset.StructElem {
	for _, k := range e.Kids {
		if k == nil {
			continue
		}
		if k.Role == "Link" {
			k.Kids = nil
			out = append(out, k)
			continue
		}
		out = links(k, out)
	}
	return out
}

// adopt hangs every fragment of frags, inside groups too, from parent; a
// nil parent makes them artifacts.
func adopt(frags []typeset.Fragment, parent *typeset.StructElem) {
	for _, fr := range frags {
		switch v := fr.(type) {
		case *typeset.Text:
			v.Parent = parent
		case *typeset.Image:
			v.Parent = parent
		case *typeset.Path:
			v.Parent = parent
		case *typeset.Group:
			adopt(v.Content, parent)
		}
	}
}

// chartFigure returns the Figure of the chart shape s: its description
// ([chartAlt]), or, with [office.Options.DerivedAltText] and none from
// the source, the description [chart.AltText] derives from its model, its
// title first, in English, which the Figure states when the
// presentation's language is another ([chart.AltTextLang]). A title alone
// names a chart and says nothing of what it shows; the derived sentence
// keeps it and adds the kind, the series, the categories and the axes.
func (b *builder) chartFigure(s *Shape) *typeset.StructElem {
	if b.opts.DerivedAltText && s.Alt == "" {
		return &typeset.StructElem{Role: "Figure", Alt: chart.AltText(s.Chart), Lang: chart.AltTextLang(b.lang)}
	}
	return &typeset.StructElem{Role: "Figure", Alt: chartAlt(s)}
}

// chartAlt returns what a chart's Figure says of it: the shape's
// description, else the chart's title (ISO 14289-1, 7.3), "" when the
// source gives neither.
func chartAlt(s *Shape) string {
	if s.Alt != "" || s.Chart == nil || s.Chart.Title == nil {
		return s.Alt
	}
	return strings.Join(strings.Fields(s.Chart.Title.Text), " ")
}

// link records the link of s over box, mapped by m to the slide: its
// hyperlink, else its jump to the page of the slide it names when that
// slide prints. The annotation hangs from a Link element of its own under
// parent, as ISO 14289-1, 7.18.1 and ISO 32000-1, 14.8.4.4.2 ask of every
// link annotation.
func (b *builder) link(s *Shape, m typeset.Matrix, box typeset.Rect, parent *typeset.StructElem) {
	if box.Width <= 0 || box.Height <= 0 {
		return
	}
	l := typeset.Link{Rect: m.Bounds(box)}
	switch {
	case s.Href != "":
		l.URI = s.Href
	case s.Jump > 0 && s.Jump <= len(b.doc.Slides):
		d := b.dest(b.doc.Slides[s.Jump-1])
		if d == nil {
			return
		}
		l.Dest = d
	default:
		return
	}
	if parent != nil {
		l.Parent = &typeset.StructElem{Role: "Link"}
		parent.Kids = append(parent.Kids, l.Parent)
	}
	b.links = append(b.links, l)
}

// geometry returns the fragments of the geometry shape s: its paths
// filled and stroked, then its text, turned about its box's center. A
// shape with a 3-D scene is drawn through its camera, its front lit by
// the scene's rig, the walls of its extrusion behind it; under a
// wireframe material only the edges of its faces are stroked.
func (b *builder) geometry(s *Shape, m typeset.Matrix, parent *typeset.StructElem) []typeset.Fragment {
	box := s.Box
	var txt *textResult
	level, upright := uprightRect(s, box)
	switch {
	case upright:
		txt = b.shapeText(s.Text, nil, level)
	case s.Text != nil && len(s.Text.Paragraphs) > 0:
		txt = b.shapeText(s.Text, s.Geometry, box)
		if txt.box != box {
			txt.move(sizedTurn(s, txt.box))
		}
		box = txt.box
	}
	if !shape.Known(s.Geometry) {
		b.warn(warn.ContentUnsupported, warn.Approximated, "the geometry "+quote(s.Geometry.Preset)+" is drawn as its bounding rectangle")
	}
	sm := shapeMatrix(s, box)
	paths := shape.Paths(s.Geometry, box)
	sol := b.charged(solid(s, paths, box))
	bands, faceClip, rim := b.bevel(s, paths, box)
	front := lit(s, box)
	b.fillPlace, b.fillPaths = sm, paths
	if s.Scene.Wireframe() {
		paths = nil
	}
	frags, paths, inner := b.effects(front, paths, box, m, txt)
	// The effects drawn under the shape stay outside a bevel's knockout
	// group ([shape.OverFace]).
	under := len(frags)
	var lines []typeset.Fragment
	if len(inner) > 0 || len(bands) > 0 {
		// An inner shadow, then a bevel's bands, paint over every fill and
		// under every line.
		for _, p := range paths {
			if p.Fill {
				frags = append(frags, b.fill(&front.Fill, box, p.Ops, p.Mode)...)
			}
		}
		frags = append(frags, inner...)
		for _, p := range paths {
			if p.Stroke {
				lines = append(lines, b.stroke(&front.Line, p.Ops)...)
			}
		}
	} else {
		for _, p := range paths {
			if p.Fill {
				frags = append(frags, b.fill(&front.Fill, box, p.Ops, p.Mode)...)
			}
			if p.Stroke {
				frags = append(frags, b.stroke(&front.Line, p.Ops)...)
			}
		}
	}
	// A picture drawn as a geometry is a Figure as any picture is: its fill
	// paints the picture, its line edges it. So is a shape its author
	// describes and that holds no text to read: the description is what a
	// reader hears of it (ISO 32000-1, 14.8.4.5; ISO 14289-1, 7.1 and
	// 7.3). The effects under it stay artifacts, as a picture's do.
	described := s.Alt != "" && (txt == nil || len(txt.structure) == 0)
	if (s.Figure || described) && parent != nil {
		fig := &typeset.StructElem{Role: "Figure", Alt: s.Alt}
		adopt(frags[under:], fig)
		adopt(lines, fig)
		if len(frags) > under || len(lines) > 0 {
			parent.Kids = append(parent.Kids, fig)
		}
	}
	if len(bands) == 0 {
		frags, lines = append(frags, lines...), nil
	}
	var out []typeset.Fragment
	if len(bands) > 0 {
		out = b.onFront(s.Scene, frags[:under], box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))
		face := b.onFront(s.Scene, frags[under:], box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))
		edge := b.onFront(s.Scene, lines, box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))
		if rim.Width > 0 {
			// The bands raise the line: what of it they do not cover lies
			// under them, in the face.
			if !s.Scene.Covers(rim) {
				face = append(face, edge...)
			}
			edge = nil
		}
		if len(faceClip) > 0 {
			face = []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: faceClip, Fill: &typeset.Fill{Rule: shape.FillRule}}, Opacity: 1, Content: face}}
		}
		out = append(out, shape.OverFace(face, bands, translucent(&front.Fill))...)
		out = append(out, edge...)
	} else {
		out = b.onFront(s.Scene, frags, box, s.Rotation, s.FlipH, s.FlipV, sm, flatMatrix(s, box))
	}
	b.fillPlace, b.fillPaths, b.fillPaints = typeset.Matrix{}, nil, nil
	if len(sol.Under) > 0 {
		out = slices.Concat(sol.Under, out)
	}
	out = append(out, b.stroke(wireLine(s), sol.Edges)...)
	if txt != nil {
		tm := textMatrix(s, box, txt.block)
		if upright {
			// The level text moves with its rectangle's center alone.
			cx, cy := level.X+float64(level.Width/2), level.Y+float64(level.Height/2)
			x, y := sm.ApplyXY(cx, cy)
			tm = typeset.Translate(x-cx, y-cy)
		}
		if (s.Text.AnchoredOverflow || s.Text.SizeAlong || s.Text.SizeAcross) && b.pastEdge(txt.frags, tm.Then(m), nil) {
			b.warn(warn.ContentUnsupported, warn.Omitted, "the text of a shape falls off the page")
		}
		ts := b.charged(b.textSolid(s, txt, box))
		tb, faceClip := b.textBevel(s, txt, box)
		out = append(out, ts.Under...)
		glyphs := b.textOnFront(s, txt, box, tm)
		if len(faceClip) > 0 {
			glyphs = []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: faceClip, Fill: &typeset.Fill{Rule: typeset.NonZero}}, Opacity: 1, Content: glyphs}}
		}
		out = append(out, glyphs...)
		out = append(out, tb...)
		out = append(out, ts.Over...)
		for _, l := range txt.links {
			l.Rect = tm.Then(m).Bounds(l.Rect)
			b.links = append(b.links, l)
		}
		parent.Kids = append(parent.Kids, txt.structure...)
	}
	out = append(out, sol.Over...)
	b.link(s, sm.Then(m), box, parent)
	return out
}

// pastEdge reports whether a glyph of frags, mapped to the slide by m, paints
// past the edges that cut the slide ([builder.edges]). clip bounds what the
// groups around frags let paint on the slide, each by the bounds of its clip;
// nil is all of it.
//
// # Corpus evidence
//
//   - probe, odg: LibreOffice prints the text of a connector longer than its
//     page past the page's edges, which cut it.
func (b *builder) pastEdge(frags []typeset.Fragment, m typeset.Matrix, clip *typeset.Rect) bool {
	const tol = 0.01
	past := func(ops []typeset.PathOp) bool {
		if len(ops) == 0 {
			return false
		}
		r, e := pathBounds(ops, m), b.edges
		if clip != nil {
			var ok bool
			if r, ok = r.Intersect(*clip); !ok {
				return false
			}
		}
		return r.X < e.X-tol || r.Y < e.Y-tol || r.X+r.Width > e.X+e.Width+tol || r.Y+r.Height > e.Y+e.Height+tol
	}
	var ops []typeset.PathOp
	for _, f := range frags {
		switch f := f.(type) {
		case *typeset.Group:
			gm, inner := f.Transform.OrIdentity().Then(m), clip
			if f.Clip != nil {
				r := pathBounds(f.Clip.Ops, gm)
				if clip != nil {
					r, _ = r.Intersect(*clip)
				}
				inner = &r
			}
			if b.pastEdge(f.Content, gm, inner) {
				return true
			}
		case *typeset.Text:
			if !past(typeset.RectOps(b.runReach(f))) {
				continue
			}
			for i := range f.Glyphs {
				if ops = b.glyphInk(ops[:0], f, i); past(ops) {
					return true
				}
			}
		}
	}
	return false
}

// runReach returns a rectangle that holds what the run t paints, without
// reading an outline: the advances of its glyphs, and twice its size around
// them, past what a letter reaches over its line or its neighbors.
func (b *builder) runReach(t *typeset.Text) typeset.Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	hs := cmp.Or(t.HScale, 1)
	for i, g := range t.Glyphs {
		x, y := t.Origin.X+float64(g.X*hs), t.Origin.Y+t.GlyphY(i)
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+b.outlines.Advance(t, i)), max(y1, y)
	}
	pad := float64(2 * t.Size * max(hs, 1))
	return typeset.Rect{X: x0 - pad, Y: y0 - pad, Width: x1 - x0 + pad + pad, Height: y1 - y0 + pad + pad}
}

// glyphInk appends to ops the outline of glyph i of the run t, or, for one
// drawn from a picture or from color layers, its box: its advance, from its
// face's ascent to its descent. A blank appends nothing.
func (b *builder) glyphInk(ops []typeset.PathOp, t *typeset.Text, i int) []typeset.PathOp {
	if ops = b.outlines.Glyph(ops, t, i); len(ops) > 0 {
		return ops
	}
	face, g := b.outlines.Face(t.Face), t.Glyphs[i]
	if face == nil {
		return ops
	}
	switch face.GlyphData(font.GID(g.GID)).(type) {
	case nil, font.GlyphOutline:
		return ops
	}
	ext, _ := face.FontHExtents()
	k := t.Size / float64(face.Upem())
	return append(ops, typeset.RectOps(typeset.Rect{
		X: t.Origin.X + float64(g.X*cmp.Or(t.HScale, 1)), Y: t.Origin.Y + t.GlyphY(i) - float64(float64(ext.Ascender)*k),
		Width: b.outlines.Advance(t, i), Height: float64(float64(ext.Ascender-ext.Descender) * k),
	})...)
}

// sizedTurn returns how far the box of the turned shape s that its text sized,
// drawn turned about its own center, stands from where it goes: the text sizes
// the box in the shape's own axes, before its turn about the center it had.
//
// # Corpus evidence
//
//   - probe, odg, odp: custom shapes and text frames 3 by 1 cm turned by 0.5
//     radian grow under their three lines from their top left corner, which
//     stays, and to both ends of a line that does not wrap, along it.
func sizedTurn(s *Shape, box typeset.Rect) (dx, dy float64) {
	x, y := box.X+float64(box.Width/2), box.Y+float64(box.Height/2)
	tx, ty := skewedAboutCentre(s.Box, s.Rotation, s.SkewX, false, false).ApplyXY(x, y)
	return tx - x, ty - y
}

// wireLine returns the line the edges of s's solid are stroked with: its
// own, or, under a wireframe material, a black line of 0.75 point when it
// has none, as PowerPoint draws the wireframe of a shape without a line.
//
// # Corpus evidence
//
//   - litho/pptx: effects-3d's legacyWireframe ellipse, filled and without
//     a line, prints its front, back and every wall edge as black lines one
//     pixel wide in PowerPoint's 100 ppi bitmap.
func wireLine(s *Shape) *Line {
	if s.Line.Color.A > 0 && (s.Line.Hairline || numeric.PositiveFinite(s.Line.Width)) || !s.Scene.Wireframe() {
		return &s.Line
	}
	return &Line{Width: wireframeWidth, Color: css.Color{A: 1}}
}

// wireframeWidth is the width in points of the edges PowerPoint strokes
// for the wireframe of a shape without a line, its default line's.
const wireframeWidth = 0.75

// uprightRect returns the rectangle the text of s, a geometry shape fitted
// to box, is laid out in when it stays level (ECMA-376 Part 1, 21.1.2.1.1
// bodyPr upright: "whether text should remain upright, regardless of the
// transform applied to it and the accompanying shape transform"): the
// shape's text rectangle, turned a quarter turn when the shape is turned
// nearer a quarter turn than a half one, as [kidBox] turns a box, about
// its own center; the text is then drawn unturned with that center where
// the shape's transform puts it. It reports false for a shape that is not
// turned, a body that is not upright, and text in a 3-D scene or warped.
//
// # Corpus evidence
//
//   - libreoffice/pptx: oox/tdf149538_upright.pptx's 161.25 by 168 point
//     right arrow callout turned 289.4 degrees prints its 8-point Courier
//     New text level in lines 168 points long, the length of its text
//     rectangle's side of 168 points, its first line at the top of that
//     rectangle turned a quarter turn about its center, within 1.3 points.
//   - litho/pptx: text-body-properties's 196.85 by 94.49 point rectangle
//     turned 45 degrees prints "upright=1 in rotated shape" level on two
//     lines, as a box 94.49 points wide would wrap it.
func uprightRect(s *Shape, box typeset.Rect) (typeset.Rect, bool) {
	if s.Text == nil || !s.Text.Upright || len(s.Text.Paragraphs) == 0 || s.Scene != nil || s.Text.Scene != nil || s.Text.Warp != nil {
		return typeset.Rect{}, false
	}
	turn := math.Mod(math.Mod(s.Rotation, 360)+360, 360)
	if !(turn > 0) {
		return typeset.Rect{}, false
	}
	r := shape.TextRect(s.Geometry, box)
	if q := math.Mod(turn, 180); q >= 45 && q < 135 {
		r = typeset.Rect{
			X: r.X + float64((r.Width-r.Height)/2), Y: r.Y + float64((r.Height-r.Width)/2),
			Width: r.Height, Height: r.Width,
		}
	}
	return r, true
}
