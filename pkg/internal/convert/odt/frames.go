package odt

import (
	"context"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// picResult is one decoded picture or the reason it is not drawn.
type picResult struct {
	pic *layout.Picture
	// pdfErr, set when pic is nil, is why an embedded PDF file does not
	// draw: its frame then draws its replacement picture.
	pdfErr error
}

// pictureURL is the URL the layout's image loader resolves for a
// background picture in the package.
func pictureURL(href string) string { return "odf:" + href }

// loadPicture is the layout's image loader: a background picture of the
// package by its [pictureURL], or a fill by its [fillURL].
func (b *builder) loadPicture(_ context.Context, u string) (*layout.Picture, error) {
	if pic := b.fillPicture(u); pic != nil {
		return pic, nil
	}
	href, ok := strings.CutPrefix(u, "odf:")
	if !ok {
		return nil, fmt.Errorf("the picture %s is outside the package", warn.Shown(u))
	}
	if pic := b.picture(href, nil); pic != nil {
		return pic, nil
	}
	return nil, fmt.Errorf("the picture %s is not drawn", warn.Shown(href))
}

// picture decodes the picture of a draw:image: the package entry href,
// or the base64 office:binary-data bin when href is empty. nil, with a
// warning, for a picture it does not draw.
func (b *builder) picture(href string, bin *odf.Element) *layout.Picture {
	key := href
	if href == "" {
		key = fmt.Sprintf("binary:%p", bin)
	}
	if r, ok := b.pics[key]; ok {
		return r.pic
	}
	pic := b.decodePicture(href, bin)
	b.pics[key] = picResult{pic: pic, pdfErr: b.pdfErr}
	b.pdfErr = nil
	return pic
}

// pdfFailure returns why the draw:image of href or bin, an embedded PDF
// file, does not draw, nil for any other picture or one that draws.
func (b *builder) pdfFailure(href string, bin *odf.Element) error {
	key := href
	if href == "" {
		key = fmt.Sprintf("binary:%p", bin)
	}
	return b.pics[key].pdfErr
}

// decodePicture reads and decodes one picture: a bitmap is its pixels at
// the resolution it states, 96 pixels an inch when it states none.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/fillbitmap3.odt tiles its page with a
//     19-pixel PNG of 2835 pixels a metre (72 an inch); LibreOffice prints
//     the tiles 19 points apart. pagestyle_background_lo70.odt tiles one
//     that states no resolution 14.25 points apart.
func (b *builder) decodePicture(href string, bin *odf.Element) *layout.Picture {
	d := odf.PictureDecoder{Fonts: b.fonts, Warn: b.warn, Stop: b.stop}
	// The frame warns of a PDF that does not draw, drawing its replacement
	// picture if it has one (see [builder.frame]).
	pic, err := d.Picture(b.ctx, b.pkg, href, bin)
	b.pdfErr = err
	return pic
}

// frameGeom is a frame's size, offsets and anchoring as its attributes
// and graphic style give them (ODF 1.3, Part 3, 10.4 and 20.296 to 20.300).
type frameGeom struct {
	w, h, x, y float64
	hasW, hasH bool
	anchor     string
	wrap       string
	hpos, hrel string
	vpos, vrel string
	// page is the page a page-anchored frame sits on, counted from 1, 0
	// for the page its anchor falls on (ODF 1.3 Part 3, 19.758
	// text:anchor-page-number).
	page  int
	props odf.Props
	// bare marks a text frame Writer paints as a shape: see
	// [builder.bareFrame].
	bare bool
	// inCell marks a frame anchored in a table cell's content.
	inCell bool
	// minH is the fo:min-height of the frame's draw:text-box, 0 for
	// none: the least height of a frame that states no svg:height.
	minH float64
	// z is the draw:z-index, 0 to [maxZIndex].
	z int
}

// geometry reads a drawing element's geometry and graphic style.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shape-with-hyperlink.odt anchors a
//     linked custom shape to its paragraph on its draw:a alone, and
//     LibreOffice prints it 4.1 cm and 5 cm from the paragraph.
func (b *builder) geometry(c *odf.Element) frameGeom {
	g := frameGeom{anchor: c.A(odf.NSText, "anchor-type"), inCell: b.inCell}
	if g.anchor == "" {
		// LibreOffice writes the anchor of a drawing that is a link on
		// its draw:a, which ODF 1.3 Part 3, 10.4.12 gives no anchor, and
		// places the drawing by it.
		g.anchor = b.linkAnchors[c]
	}
	if n, err := intconv.Atoi(c.A(odf.NSText, "anchor-page-number")); err == nil && n > 0 && g.anchor == "page" {
		g.page = n
	}
	g.w, g.hasW = odf.Length(c.A(odf.NSSVG, "width"))
	g.h, g.hasH = odf.Length(c.A(odf.NSSVG, "height"))
	if !g.hasW {
		g.w, g.hasW = odf.Length(c.A(odf.NSFO, "min-width"))
	}
	if !g.hasH {
		g.h, g.hasH = odf.Length(c.A(odf.NSFO, "min-height"))
	}
	if tb := c.Child(odf.NSDraw, "text-box"); tb != nil {
		if h, ok := odf.Length(tb.A(odf.NSFO, "min-height")); ok && h > 0 {
			g.minH = h
		}
	}
	if z, err := intconv.Atoi(c.A(odf.NSDraw, "z-index")); err == nil {
		g.z = min(max(z, 0), maxZIndex)
	}
	g.x, _ = odf.Length(c.A(odf.NSSVG, "x"))
	g.y, _ = odf.Length(c.A(odf.NSSVG, "y"))
	g.props = b.graphicProps(c.A(odf.NSDraw, "style-name"))
	g.wrap = g.props.Get("style:wrap")
	g.hpos, g.hrel = g.props.Get("style:horizontal-pos"), g.props.Get("style:horizontal-rel")
	g.vpos, g.vrel = g.props.Get("style:vertical-pos"), g.props.Get("style:vertical-rel")
	if c.Is(odf.NSDraw, "line") {
		// A line states its ends, not its box (ODF 1.3 Part 3, 10.3.3,
		// svg:x1 to svg:y2): its box bounds what it draws, its stroke and
		// its markers, placed as a frame is.
		box := b.lineOf(c, g).box
		g.x, g.y, g.w, g.h, g.hasW, g.hasH = box.X, box.Y, box.Width, box.Height, true, true
	}
	if c.Is(odf.NSDraw, "g") {
		// A group states no box: its members' bounds are its box.
		if r := b.groupBounds(c); r.ok {
			g.x, g.y, g.w, g.h, g.hasW, g.hasH = r.x0, r.y0, r.x1-r.x0, r.y1-r.y0, true, true
		}
	}
	if c.Is(odf.NSDraw, "measure") {
		// A dimension line states its points, its box bounds what it
		// draws, placed as a frame is.
		if m, ok := b.measure(c, g); ok {
			box := m.Bounds
			g.x, g.y, g.w, g.h, g.hasW, g.hasH = box.X, box.Y, box.Width, box.Height, true, true
		}
	}
	box := odf.ShapeBox(c, typeset.Rect{X: g.x, Y: g.y, Width: g.w, Height: g.h})
	g.x, g.y, g.w, g.h = box.X, box.Y, box.Width, box.Height
	// LibreOffice writes a position against the page's top or bottom
	// margin area, which ODF 1.3 does not name, as loext:vertical-rel
	// beside a style:vertical-rel ODF 1.3 knows.
	if v := g.props.Get("loext:vertical-rel"); v == "page-content-top" || v == "page-content-bottom" {
		g.vrel = v
	}
	b.relativeSize(c, &g)
	return g
}

// relativeSize applies a frame's style:rel-width and style:rel-height
// (ODF 1.3, Part 3, 19.737 and 19.736): a percentage of the page when
// LibreOffice's rel-width-rel or rel-height-rel says page, else of the
// page's content area, which Writer resolves for a frame in the body
// (svg:width and svg:height hold the size it last computed, stale when
// the page changed). "scale" and "scale-min" keep the stored size.
func (b *builder) relativeSize(c *odf.Element, g *frameGeom) {
	rw, okW := odf.Percent(c.A(odf.NSStyle, "rel-width"))
	rh, okH := odf.Percent(c.A(odf.NSStyle, "rel-height"))
	if !okW && !okH || b.hf != nil {
		return
	}
	pg := b.currentGeom()
	rel := func(local string) string {
		if v, ok := g.props.Lookup("loext:" + local); ok {
			return v
		}
		return g.props.Get("style:" + local)
	}
	if okW && rw > 0 && rw <= 1 {
		w := pg.box.Width - pg.box.Margin[css.Left] - pg.box.Margin[css.Right]
		if rel("rel-width-rel") == "page" {
			w = pg.box.Width
		}
		g.w, g.hasW = rw*w, true
	}
	if okH && rh > 0 && rh <= 1 {
		h := pg.bottom - pg.top
		if rel("rel-height-rel") == "page" {
			h = pg.box.Height
		}
		g.h, g.hasH = rh*h, true
	}
}

// pageRelative reports a frame whose position Writer measures from the
// page: anchored to the page (ODF 1.3, Part 3, 19.756), or placed
// against the page, its content area or its top or bottom margin area
// vertically (20.387, style:vertical-rel page and page-content;
// LibreOffice's loext:vertical-rel page-content-top and
// page-content-bottom).
func (g frameGeom) pageRelative() bool {
	switch g.vrel {
	case "page", "page-content", "page-content-top", "page-content-bottom":
		return true
	}
	return g.anchor == "page"
}

// frameBox returns the style of a frame's box: its size, border,
// padding, background and margins.
func (b *builder) frameBox(g frameGeom) *css.Style {
	st := baseStyle()
	if g.hasW && g.w > 0 {
		st.Width = css.Pts(g.w)
	}
	if g.hasH && g.h > 0 {
		st.Height = css.Pts(g.h)
	}
	st.BoxSizing = css.BorderBox
	var pad [4]float64
	st.Border, pad = foldBox(st.Border, pad, g.props)
	strokeBorders(st)
	for i := range pad {
		st.Padding[i] = css.Pts(pad[i])
	}
	if v := g.props.Get("fo:background-color"); v != "" {
		if col, ok := odf.ParseColor(v); ok {
			st.BackgroundColor = col.CSS()
		}
	}
	switch g.props.Get("draw:fill") {
	case "solid", "gradient", "bitmap", "hatch":
		st.BackgroundColor = css.Color{}
		b.frameFill(st, g.props)
	}
	return st
}

// pageFill gives st, the box of a frame of geometry g holding a text box, the
// background of the page it is on, white when the page has none, when its
// graphic style fills it with nothing: Writer paints a text frame without a
// fill of its own, fo:background-color transparent and draw:fill none
// included, in the page's background. A picture's frame keeps no fill. ODF
// 1.3, Part 3, 20.175 and 20.106 leave such a frame transparent; the fill is
// Writer's. A gradient, hatch or bitmap fill keeps no page color under it,
// nor does a page filled with one, which the frame shows. A frame of no
// common style is a drawing shape, which shows what lies under it.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/tdf100033_1.odt fills its text frame,
//     whose style Frame sets no background, in white.
//   - libreoffice/odt: odfimport/PageBackground.odt shows its page's
//     bitmap through four frames without a fill.
//   - probe, odt: a text frame of the style Frame, of no fill, of a draw:fill
//     of none or of a transparent fo:background-color, shows the page's
//     gradient and its hatch, from the page layout or from the drawing-page
//     style, and is filled with the color of a drawing-page style over a
//     gradient of the page layout. On a page of #4040ff of a draw:opacity of
//     40% it paints that color once more, darker than the page, and its text of
//     the automatic color prints black. A frame of no common style and a
//     draw:fill of none paints nothing on such a page.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a text frame of the
//     style Frame prints filled in white, also with fo:background-color
//     transparent or draw:fill none, under the style Graphics or a
//     common style of its own, and in yellow on a page whose layout sets
//     fo:background-color #ffff00; a picture frame of the style Graphics
//     prints no fill.
func (b *builder) pageFill(st *css.Style, g frameGeom) {
	if g.bare || st.BackgroundColor.A > 0 {
		return
	}
	switch g.props.Get("draw:fill") {
	case "gradient", "hatch", "bitmap":
		return
	}
	pg := b.currentGeom()
	if pg.pictureFill {
		return
	}
	st.BackgroundColor = css.Color{R: 1, G: 1, B: 1, A: 1}
	if bg := pg.box.Background; bg != nil && bg.BackgroundColor.A > 0 {
		st.BackgroundColor = bg.BackgroundColor
	}
}

// linkOf returns the link the draw:a c makes of the drawings kids (ODF
// 1.3 Part 3, 10.4.12), placed as the one drawing it holds is
// ([builder.placedLink]).
func (b *builder) linkOf(c *odf.Element, kids []*layout.Node) *layout.Node {
	for _, k := range kids {
		office.LinkedBox(limits.BudgetFrom(b.ctx), k)
	}
	return b.placedLink(b.node(&layout.Node{Kind: layout.Element, Style: baseStyle(), Href: b.pkg.LinkTarget(c.A(odf.NSXLink, "href")), Role: "Link", Children: kids}))
}

// placedLink returns the link element link, whose one child is a drawing
// placed off the line (floated, positioned or set apart below the text),
// as that placement: the link takes the drawing's place in the flow and
// the drawing sits at the link's origin, so a paragraph that holds
// nothing but a linked drawing lays out as one holding the drawing alone
// (ODF 1.3 Part 3, 10.4.12 draw:a). Any other link is returned as is.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/shapes-hyperlink.odt links each of its
//     shapes of none wrap in an otherwise empty paragraph, which
//     LibreOffice prints below the shape, as it does without the link.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 a frame and a line of none
//     wrap, alone in their paragraphs, move those paragraphs' lines below
//     themselves with and without a draw:a around them.
func (b *builder) placedLink(link *layout.Node) *layout.Node {
	if len(link.Children) != 1 {
		return link
	}
	k := link.Children[0]
	ks := k.Style
	if ks == nil || ks.Float == css.FloatNone && ks.Position == css.Static && ks.Display != css.Block {
		return link
	}
	ws, kst := baseStyle(), *ks
	ws.Display, ws.Position, ws.Float, ws.Clear = ks.Display, ks.Position, ks.Float, ks.Clear
	ws.Left, ws.Top, ws.Right, ws.Bottom, ws.ZIndex, ws.Margin = ks.Left, ks.Top, ks.Right, ks.Bottom, ks.ZIndex, ks.Margin
	ws.PageAnchor, ws.AnchorPage, ws.PageClamp, ws.AreaClamp = ks.PageAnchor, ks.AnchorPage, ks.PageClamp, ks.AreaClamp
	ws.FrameWrap, ws.WrapGap, ws.WordAnchor, ws.WrapPolygon = ks.FrameWrap, ks.WrapGap, ks.WordAnchor, ks.WrapPolygon
	plain := baseStyle()
	kst.Position, kst.Float, kst.Clear = css.Static, css.FloatNone, plain.Clear
	kst.Left, kst.Top, kst.Right, kst.Bottom, kst.ZIndex, kst.Margin = plain.Left, plain.Top, plain.Right, plain.Bottom, plain.ZIndex, plain.Margin
	kst.PageAnchor, kst.AnchorPage, kst.PageClamp, kst.AreaClamp = false, 0, false, false
	kst.FrameWrap, kst.WrapGap, kst.WordAnchor, kst.WrapPolygon = plain.FrameWrap, plain.WrapGap, plain.WordAnchor, nil
	kst.Display = blockified(kst.Display)
	k.Style, link.Style = &kst, ws
	if g, ok := b.anchored[k]; ok {
		delete(b.anchored, k)
		b.anchored[link] = g
	}
	if g, ok := b.runThrough[k]; ok {
		delete(b.runThrough, k)
		b.runThrough[link] = g
	}
	if g, ok := b.floats[k]; ok {
		delete(b.floats, k)
		b.floats[link] = g
	}
	if b.topFrames[k] {
		delete(b.topFrames, k)
		b.topFrames[link] = true
	}
	if n := len(b.heightFrames) - 1; n >= 0 && b.heightFrames[n].n == k {
		// k was placed last, after the drawings it holds.
		b.heightFrames[n].n = link
	}
	return link
}

// inlineFrame appends a drawing element met in a paragraph's text (ODF
// 1.3, Part 3, 10): a frame anchored as a character is an atomic inline
// box on the line, its fo:margin room around it in the line; one anchored
// to the paragraph or a character floats beside the text as style:wrap
// says, or sits in the flow above the paragraph when nothing wraps around
// it; draw:a makes its frame a link.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/bnc800714.fodt sets a frame of Writer's
//     built-in Frame style, 0.201 cm margins, as a character alone on its
//     line; LibreOffice prints its border 0.2 cm in from the line's start
//     and top, and the next line 0.2 cm under its bottom edge.
func (b *builder) inlineFrame(c *odf.Element, out *[]*layout.Node, ws *wsState, depth int) {
	if c.Is(odf.NSDraw, "a") {
		var kids []*layout.Node
		anchor := c.A(odf.NSText, "anchor-type")
		for _, k := range c.Children {
			if b.err != nil {
				break
			}
			if anchor != "" && k.A(odf.NSText, "anchor-type") == "" {
				if b.linkAnchors == nil {
					b.linkAnchors = map[*odf.Element]string{}
				}
				b.linkAnchors[k] = anchor
			}
			b.inlineFrame(k, &kids, ws, depth+1)
		}
		*out = append(*out, b.linkOf(c, kids))
		return
	}
	if b.duplicateFrame(c) {
		return
	}
	n := b.drawing(c, depth)
	b.frameRead(c)
	if n == nil {
		return
	}
	ws.space = false
	g := b.geometry(c)
	switch g.anchor {
	case "as-char", "":
		if n.Style.Display == css.Block {
			st := *n.Style
			st.Display = css.InlineBlock
			n.Style = &st
		}
		n.Style.VerticalAlign = css.VerticalAlign{Kind: css.Baseline}
		m := frameMargins(g.props)
		if m != ([4]float64{}) {
			st := *n.Style
			for i := range m {
				st.Margin[i] = css.Pts(m[i])
			}
			n.Style = &st
		}
		if drop, ok := charDrop(g, m); ok {
			n.Style.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(-drop)}
		} else {
			switch g.vpos {
			case "middle", "center":
				n.Style.VerticalAlign = css.VerticalAlign{Kind: css.Middle}
			case "top":
				if g.vrel == "line" || g.vrel == "text" {
					n.Style.VerticalAlign = css.VerticalAlign{Kind: css.TextTop}
				}
			}
		}
		*out = append(*out, n)
	case "page":
		// A page-anchored frame nested in a paragraph prints as one among
		// the body's blocks does: on the page its text:anchor-page-number
		// names, else the page its paragraph lands on.
		b.place(n, g, true)
		*out = append(*out, n)
	default:
		// A header's or footer's paragraph-anchored frame stays where
		// its paragraph puts it: Writer keeps it off the body.
		b.place(n, g, g.pageRelative() && b.hf == nil)
		*out = append(*out, n)
	}
}

// charDrop returns how far below the baseline Writer sets the bottom
// margin edge of a frame of geometry g and margins m anchored as a
// character, placed against the baseline or the character (ODF 1.3 Part
// 3, 20.387 style:vertical-rel baseline and char): its top at the
// baseline for style:vertical-pos bottom, its middle there for middle,
// its top svg:y below it for from-top, which counts from the baseline
// against the line too. It returns false for any other placement, top
// setting the frame on the baseline, and for a frame of no stated
// height.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/tdf123898.odt sets text frames 0.48 cm
//     tall of vertical-pos bottom against the baseline as characters;
//     LibreOffice prints each frame's line below its paragraph's line.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a 3 by 1 cm text
//     frame of vertical-pos bottom against the baseline or the character
//     prints its top on its line's baseline, of middle its middle there,
//     of from-top and svg:y 0.3 cm its top 0.3 cm below it, against the
//     line too, whatever the size of the text around it; the line grows
//     to hold it. With 0.3 cm margins the same holds of the frame's
//     margin box.
func charDrop(g frameGeom, m [4]float64) (float64, bool) {
	if g.vrel != "baseline" && g.vrel != "char" && (g.vrel != "line" || g.vpos != "from-top") || !g.hasH || g.h <= 0 {
		return 0, false
	}
	h := m[css.Top] + g.h + m[css.Bottom]
	switch g.vpos {
	case "bottom":
		return h, true
	case "middle", "center":
		return h / 2, true
	case "from-top":
		return g.y + h, true
	}
	return 0, false
}

// blockFrame builds a drawing element among the body's blocks: a frame
// anchored to the page.
func (b *builder) blockFrame(c *odf.Element, ctx blockCtx) []*layout.Node {
	if b.duplicateFrame(c) {
		return nil
	}
	n := b.drawing(c, ctx.depth)
	b.frameRead(c)
	if n == nil {
		return nil
	}
	g := b.geometry(c)
	b.place(n, g, g.pageRelative() || g.hrel == "page")
	if g, ok := b.anchored[n]; ok {
		b.anchorFrame(n, g, nil)
	}
	if n.Style.Float == css.FloatNone && n.Style.Display != css.Block && (n.Kind != layout.Replaced || n.Style.Position == css.Absolute) {
		st := *n.Style
		st.Display = blockified(st.Display)
		n.Style = &st
	}
	return []*layout.Node{n}
}

// duplicateFrame reports a draw:frame of the body that Writer drops on
// import as a copy of the frame before it: one that repeats the draw:name
// of the frame read just before it, with no other element of a text body
// between them, when the first frame of that name has the same svg:x,
// svg:y, svg:width and svg:height. Its anchor, page, style, z-index and
// content are not compared. ODF 1.3, Part 3, 19.197 says nothing of
// repeated names: the rule is Writer's import (XMLTextImportHelper::
// IsDuplicateFrame). Shapes are never dropped, nor a frame of a header or
// footer, which litho builds once a page.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/tdf100033_1.odt repeats a page-anchored
//     text frame three times; the reference draws it once.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, three frames of one
//     name and place holding "AAA", "BBB" and "CCC" print "AAA" alone,
//     whatever their z-index or anchor page, anchored to the page, to one
//     paragraph or as characters in it; they print all three at three x,
//     y, widths or heights, under three names, in three paragraphs, or
//     when a frame of another name stands between the first and the
//     third; three pictures of one name and place print one picture;
//     three custom shapes or rectangles of one name and place print
//     three.
func (b *builder) duplicateFrame(c *odf.Element) bool {
	name := c.A(odf.NSDraw, "name")
	if b.hf != nil || !c.Is(odf.NSDraw, "frame") || name == "" {
		return false
	}
	var key [4]int64
	for i, attr := range []string{"x", "y", "width", "height"} {
		v, _ := odf.Length(c.A(odf.NSSVG, attr))
		// Writer compares the lengths in hundredths of a millimetre.
		key[i] = int64(math.Round(v * 2540 / 72))
	}
	first, seen := b.frameNames[name]
	if !seen {
		if b.frameNames == nil {
			b.frameNames = map[string][4]int64{}
		}
		b.frameNames[name] = key
		return false
	}
	return b.lastFrame == name && first == key
}

// frameRead records that c, a drawing element of the body whose content
// is built, was read last: the elements of a text box's body come before
// the frame's end, which Writer records the frame's name at.
func (b *builder) frameRead(c *odf.Element) {
	if b.hf == nil && c.Is(odf.NSDraw, "frame") {
		b.lastFrame = c.A(odf.NSDraw, "name")
	}
}

// place positions an anchored frame n: run-through and page-anchored
// frames are positioned boxes at their offsets, the others float to the
// side style:wrap leaves them, or stand in the flow when no text wraps.
// Writer wraps no text of a header or a footer around a frame anchored
// in it, whatever its style:wrap (ODF 1.3 Part 3, 20.393), unless
// settings.xml sets LibreOffice's UseFormerTextWrapping: such a frame
// runs through, and the body's text wraps around it as its style:wrap
// says ([pageFlow.hfExclusions]). Writer numbers a first page of left usage 2, a left page
// being even, so a frame anchored to page n of such a document lands on
// the n-1th page printed.
//
// An object anchored to a paragraph or a character stays on the page of its
// anchor: moved down to the top edge of the page or up to its bottom edge, the
// top edge winning for a taller one, which the page cuts, or kept inside the
// margins the same way under style:flow-with-text (ODF 1.3 Part 3, 20.267). One
// in a text box or a note keeps the place its offsets give, and one in columns
// that does not wrap the text goes where the columns break it. One in a table
// cell that wraps the text keeps its place too, no higher than its paragraph's
// top, and the page cuts it.
//
// # Corpus evidence
//
//   - probe, odt: rectangles, custom shapes, frames and lines anchored to a
//     paragraph or a character of a page 20 cm high with margins of 2 cm, 5 cm
//     high from 14 cm down, 3 cm high from 6 cm above it and 30 cm high, print
//     one page each, under every style:wrap: from 15 cm, from 0 cm and from 0
//     cm to the bottom edge. Under style:flow-with-text true they print from 13
//     cm, from 2 cm and from 2 cm to the bottom edge. In a cell or a header
//     they print as in the text without it, whatever their style:wrap.
//   - libreoffice/odt: layout/stable-at-page-anchored-fly-position.odt
//     anchors frames to the pages of a document whose first page is a
//     left one.
//   - libreoffice/odt: odfexport/tdf104254_noHeaderWrapping.odt prints its
//     header line whole over a picture of dynamic wrap anchored to a
//     character of that line; odfexport/tdf143793_noBodyWrapping.odt,
//     which sets UseFormerTextWrapping, wraps its header line beside its
//     header's picture.
//   - probe, odt: on gotenberg/gotenberg:9.4.1 a 3 by 2 cm frame anchored
//     to a header paragraph, to the paragraph or to a character, of
//     dynamic or parallel wrap, 0.3 cm, 0 or -0.2 cm from the paragraph's
//     top, leaves the header's lines full width with UseFormerTextWrapping
//     false or absent; tdf143793_noBodyWrapping.odt with it set to false
//     prints its header line whole, and tdf104254_noHeaderWrapping.odt
//     with its picture moved 0.173 cm above the paragraph still does.
func (b *builder) place(n *layout.Node, g frameGeom, page bool) {
	st := *n.Style
	n.Style = &st
	if b.hf != nil && stackLevel(g) >= 0 {
		b.hf.front = append(b.hf.front, n)
	}
	if mode := frameWraps[g.wrap]; b.hf != nil && mode != css.FrameWrapThrough && !b.formerWrap && b.textBoxes == 0 {
		b.hf.wraps = append(b.hf.wraps, hfWrap{n: n, mode: mode, gap: frameMargins(g.props)})
	}
	positioned := page || g.wrap == "run-through" || b.hf != nil && !b.formerWrap
	if !page && b.textBoxes == 0 && (b.boxed == 0 || b.inCell) && (!positioned || !b.columned) {
		st.PageClamp = true
		st.AreaClamp = !b.inCell && g.props.Get("style:flow-with-text") == "true"
	}
	if positioned {
		st.Position = css.Absolute
		// An absolutely positioned box is block-level (CSS 2.1, 9.7): the
		// engine lays an inline-level one out in the line.
		st.Display = blockified(st.Display)
		st.Left, st.Top = css.Pts(g.x), css.Pts(g.y)
		switch {
		case page && b.hf != nil:
			// A header's or footer's frame stays in its margin box: Writer
			// keeps it off the body, which its offsets less the body's
			// origin match on the documents measured.
			st.Left, st.Top = css.Pts(g.x-b.pageOrigin[0]), css.Pts(g.y-b.pageOrigin[1])
		case page:
			st.PageAnchor = true
			st.AnchorPage = g.page
			if g.page > 1 && b.firstPageLeft() {
				st.AnchorPage = g.page - 1
			}
			applyFrameWrap(&st, g.wrap, frameMargins(g.props))
			x, y := b.pagePosition(g)
			st.Left, st.Top = css.Pts(x), css.Pts(y)
			if hf, ok := b.heightFrame(n, g); ok {
				b.heightFrames = append(b.heightFrames, hf)
			}
		case b.hf != nil && b.hf.pagePlace(&st, g):
		case paraRel(g.hrel):
			st.Left = css.Pts(alignX(g, b.contentWidth()))
			if b.hf == nil && g.hrel != "paragraph-content" && (g.hpos == "" || g.hpos == "from-left") {
				if b.runThrough == nil {
					b.runThrough = map[*layout.Node]frameGeom{}
				}
				b.runThrough[n] = g
			}
		}
		st.Right, st.Bottom = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
		if !page && paraRel(g.hrel) && g.hasW && b.hf == nil {
			alignInParagraph(&st, g.hpos)
		}
		st.ZIndex = css.ZIndex{Level: stackLevel(g)}
		return
	}
	if b.offsetAnchored(g) {
		st.Float, st.Display = css.FloatLeft, blockified(st.Display)
		st.Margin = [4]css.Dimension{css.Pts(0), css.Pts(0), css.Pts(0), css.Pts(0)}
		st.WordAnchor = css.WordAnchor{Set: true, Writer: true}
		applyFrameWrap(&st, g.wrap, frameMargins(g.props))
		// Writer keeps a frame inside its page, a frame taller than the
		// page at its top.
		st.PageClamp = true
		if b.anchored == nil {
			b.anchored = map[*layout.Node]frameGeom{}
		}
		b.anchored[n] = g
		return
	}
	side := css.FloatLeft
	switch g.wrap {
	case "left":
		side = css.FloatRight
	case "right":
		side = css.FloatLeft
	default:
		if g.hpos == "right" {
			side = css.FloatRight
		}
	}
	margins := frameMargins(g.props)
	for i := range margins {
		st.Margin[i] = css.Pts(margins[i])
	}
	if g.hpos == "from-left" || g.hpos == "" {
		st.Margin[css.Left] = css.Pts(margins[css.Left] + max(g.x, 0))
	}
	if g.hpos == "center" && g.wrap != "none" && g.hasW && paraRel(g.hrel) {
		// A float cannot be centred: it floats left, as far in as Writer
		// centres it, the text wrapping on its right.
		st.Margin[css.Left] = css.Pts(max(alignX(g, b.contentWidth()), 0))
	}
	if g.vpos == "from-top" || g.vpos == "" {
		y := g.y
		if !st.PageClamp || b.inCell {
			y = max(y, 0) // nothing would bring it back onto the page
		}
		st.Margin[css.Top] = css.Pts(margins[css.Top] + y)
	}
	st.FloatOverflows = overflowsCell(g)
	if g.wrap != "none" {
		if b.floats == nil {
			b.floats = map[*layout.Node]frameGeom{}
		}
		b.floats[n] = g
	}
	if g.wrap == "none" {
		st.Display = blockified(st.Display)
		st.Float = css.FloatNone
		st.Clear = css.ClearBoth
		if g.vpos == "top" && g.vrel == "paragraph" && b.hf == nil {
			if b.topFrames == nil {
				b.topFrames = map[*layout.Node]bool{}
			}
			b.topFrames[n] = true
		}
		switch g.hpos {
		case "center":
			st.Margin[css.Left], st.Margin[css.Right] = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
		case "right":
			st.Margin[css.Left] = css.Dimension{Kind: css.Auto}
		}
		return
	}
	st.Float = side
}

// offsetAnchored reports a frame of geometry g that Writer places at its
// offsets from the paragraph it is anchored to, whatever else is there,
// the text wrapping it as style:wrap says (ODF 1.3 Part 3, 20.393):
// anchored to a paragraph of the body (19.758 text:anchor-type), placed
// from the top of the paragraph's area or its content area (20.386
// style:vertical-pos from-top, or top for a frame text wraps beside;
// 20.387 style:vertical-rel paragraph and paragraph-content), and across
// the paragraph, its content area, the page or its content area (20.290,
// 20.291). A frame no text wraps placed at the top of its paragraph keeps
// [builder.frameFirst]; a run-through frame is positioned in its
// paragraph. In a text box of a stated width, outside a table cell or a
// note, a frame placed across the paragraph or its content area stands
// at its offsets the same way, from the box's content box, and the box's
// text wraps it.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/tdf122607.odt prints the text of a
//     page-anchored text box left of a frame of left wrap 8.5 cm into it,
//     wider than the room left, both above the page area.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, in a 16 cm text box
//     the text keeps left of a 6 cm frame of left wrap 8 cm in, right of
//     a 5 cm one of right wrap 2 cm in, both sides of one of parallel
//     wrap, and on its wider right of one of dynamic wrap 4 cm in;
//     horizontal-pos right or center, a 2 cm svg:y, the box's padding and
//     the frame's margins move frame and text as they would in the body.
func (b *builder) offsetAnchored(g frameGeom) bool {
	if b.hf != nil || b.boxed > b.textBoxes || g.anchor != "paragraph" {
		return false
	}
	if b.textBoxes > 0 && (b.boxW <= 0 || g.hrel == "page" || g.hrel == "page-content") {
		// A frame of a text box is placed across the box alone.
		return false
	}
	switch g.wrap {
	case "parallel", "left", "right", "dynamic", "biggest", "none":
	default:
		return false
	}
	switch g.vpos {
	case "", "from-top", "top":
	default:
		return false
	}
	switch g.vrel {
	case "", "paragraph", "paragraph-content":
	default:
		return false
	}
	switch g.hpos {
	case "", "from-left", "left", "inside", "center", "right", "outside":
	default:
		return false
	}
	switch g.hrel {
	case "", "paragraph", "paragraph-content", "page", "page-content":
		return true
	}
	return false
}

// anchorFrames sets the offsets of the frames among kids, a paragraph's
// inline content, that [builder.offsetAnchored] places, from the
// paragraph's style st, and moves the run-through drawings among them
// that [builder.place] places from the paragraph's area out of its left
// indent and border: across from the column (the page's content area),
// whatever the paragraph's indents, or from the paragraph's content area,
// its indents, borders and padding inside, for paragraph-content (ODF 1.3
// Part 3, 20.290, 20.291); down from the top of the paragraph's area, its
// top margin included and the bottom margin of the paragraph before it
// not, or from the top of its content area (20.386, 20.387). svg:x and
// svg:y place the frame's border box, its margins being the room the text
// keeps from it. Frames overlap one another freely.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/tdf100033_2.odt prints three frames of
//     one paragraph style at 0.333 cm below their paragraphs, overlapping,
//     the text beside them.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, in a paragraph of
//     2 cm left indent and 1 cm top margin after one of 0.5 cm bottom
//     margin, a frame at svg:x 3 cm and svg:y 0 prints 5 cm from the page
//     edge, its top 0.5 cm below the paragraph before; at svg:y 1 cm
//     against paragraph-content, 3 cm right of the indent and 1 cm below
//     the first line's top; svg:y -1.5 cm above the paragraph; two frames
//     of one paragraph overlap; a frame of none wrap at svg:y 1 cm moves
//     the paragraph's first line below it; a centred frame placed at the
//     top centres in the column.
//   - probe, odt: through gotenberg/gotenberg:9.10.3 run-through
//     rectangles at svg:x 3 cm from-left of a paragraph of 2 cm left
//     indent and of a list item 1.27 cm in print 3 cm right of the
//     column's edge, against paragraph-content 3 cm right of the indent.
//   - libreoffice/odt: odfimport/fdo56272.odt prints the dimension line
//     anchored to its list heading from the column's edge.
func (b *builder) anchorFrames(kids []*layout.Node, st *css.Style, depth int) {
	if len(b.anchored) == 0 && len(b.runThrough) == 0 || depth > odf.MaxDepth {
		return
	}
	for _, k := range kids {
		if _, ok := b.runThrough[k]; ok {
			delete(b.runThrough, k)
			if st != nil {
				left := st.Margin[css.Left].Value
				if st.Border[css.Left].Style != css.BorderNone && st.Border[css.Left].Style != css.BorderHidden {
					left += st.Border[css.Left].Width
				}
				fs := *k.Style
				fs.Left = css.Pts(fs.Left.Value - left)
				k.Style = &fs
			}
		} else if g, ok := b.anchored[k]; ok {
			b.anchorFrame(k, g, st)
		} else if k.Kind == layout.Element && k.Style.Float == css.FloatNone && k.Style.Position == css.Static {
			b.anchorFrames(k.Children, st, depth+1)
		}
	}
}

// anchorFrame sets the offsets of the frame n of geometry g, anchored to
// a paragraph of style st, nil for a frame of the body that stands before
// the paragraph it is anchored to, whose area starts where it stands.
func (b *builder) anchorFrame(n *layout.Node, g frameGeom, st *css.Style) {
	edge := func(s css.Side) float64 {
		if st == nil {
			return 0
		}
		w := st.Padding[s].Value + st.Margin[s].Value
		if st.Border[s].Style != css.BorderNone && st.Border[s].Style != css.BorderHidden {
			w += st.Border[s].Width
		}
		return w
	}
	pg := b.currentGeom()
	col := b.contentWidth()
	if b.textBoxes > 0 {
		col = b.boxW
	}
	x0, w := 0.0, col
	switch g.hrel {
	case "paragraph-content":
		x0, w = edge(css.Left), col-edge(css.Left)-edge(css.Right)
	case "page":
		x0, w = -pg.box.Margin[css.Left], pg.box.Width
	}
	a := css.WordAnchor{Set: true, Writer: true}
	switch {
	case g.hasW || g.hpos == "" || g.hpos == "from-left":
		a.X = x0 + alignX(g, w)
	case g.hpos == "center":
		a.X, a.AlignX = x0+float64(w/2), 0.5
	case g.hpos == "right" || g.hpos == "outside":
		a.X, a.AlignX = x0+w, 1
	default:
		a.X = x0
	}
	a.Y = g.y
	if g.vpos == "top" {
		// A frame placed at the top puts its margin box there.
		a.Y = frameMargins(g.props)[css.Top]
	}
	// The first line's top lies below the paragraph's area by its top
	// margin, border and padding.
	a.Rise = edge(css.Top)
	if g.vrel == "paragraph-content" {
		a.Y += a.Rise
	}
	fs := *n.Style
	fs.WordAnchor = a
	n.Style = &fs
}

// overflowsCell reports a frame of geometry g anchored in a table cell
// that does not follow the text flow (ODF 1.3 Part 3, 20.267
// style:flow-with-text, false when absent): Writer sizes the cell by its
// text alone, the frame reaching past its bottom.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/tdf116830.odt: a 5.8 cm square anchored in
//     a one-line cell, of a default style of flow-with-text false, leaves
//     the row one line tall.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a 3 cm rectangle or
//     text frame 0.5 cm below the top of a one-line cell's paragraph
//     leaves the row one line tall under flow-with-text false or none,
//     wrapped parallel, none or run-through, and grows it to the frame's
//     bottom under flow-with-text true, wrapped parallel or none.
func overflowsCell(g frameGeom) bool {
	return g.inCell && g.props.Get("style:flow-with-text") != "true"
}

// frameFirst moves the frames of kids, a paragraph's inline content, that
// stand at the top of the paragraph with no text beside them to its start,
// and returns kids and the count of those frames. Writer sets a frame
// anchored to a paragraph, wrapped by no text (ODF 1.3, Part 3, 20.393
// style:wrap none) and placed at the top of the paragraph's area (20.386
// style:vertical-pos top, 20.387 style:vertical-rel paragraph), its top
// margin below the paragraph's top, and the paragraph's text, the text
// before the frame and an empty paragraph's line included, below its
// bottom margin; the paragraph's own top margin is lost under the frame,
// and the frame's margins add to the spacing of the paragraphs around it.
// The paragraph's style st takes the first frame's top margin as its own,
// which [builder.spacing] adds to the bottom margin of the block before.
//
// # Corpus evidence
//
//   - litho/odt: captions sets a 3.6 cm caption frame, margins 0.201 cm,
//     at the top of an empty paragraph after one of a 0.2 cm bottom
//     margin: LibreOffice prints the picture 5.7 points below that
//     paragraph's top and the next paragraph a line and 0.2 cm below the
//     frame's bottom margin.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, the frame's margins
//     at 0 move the caption up 5.7 points and the next paragraph 11.4;
//     at 1 cm and 0.5 cm they move them down by 28.35 and 42.5 points; a
//     1 cm bottom margin before the anchor paragraph moves the frame down
//     by its difference from 0.2 cm; a 1 cm top margin of the anchor
//     paragraph moves nothing; text before or after the frame in its
//     paragraph prints below the frame, 5.7 points below its bottom.
func (b *builder) frameFirst(kids []*layout.Node, st *css.Style) ([]*layout.Node, int) {
	if len(b.topFrames) == 0 {
		return kids, 0
	}
	var top, rest []*layout.Node
	for _, k := range kids {
		if b.topFrames[k] {
			top = append(top, k)
		} else {
			rest = append(rest, k)
		}
	}
	if len(top) == 0 {
		return kids, 0
	}
	first := *top[0].Style
	st.Margin[css.Top] = first.Margin[css.Top]
	first.Margin[css.Top] = css.Pts(0)
	top[0].Style = &first
	return append(top, rest...), len(top)
}

// pagePosition returns the top-left corner of a page-relative frame in
// the page box of the master page the body is on (ODF 1.3, Part 3,
// 20.290 style:horizontal-pos, 20.291 style:horizontal-rel, 20.386
// style:vertical-pos and 20.387 style:vertical-rel): from-left and
// from-top offset svg:x and svg:y from the edge of the area the relation
// names, left, center, right, top, middle and bottom align the frame in
// it. The page relations are the page box (page, and the margins of
// page-start-margin and page-end-margin) and its content area
// (page-content, margins, border and padding inside, the header and
// footer included); a relation to the paragraph Writer measures from the
// page's content area too when the frame is placed against the page
// vertically. A text frame that states no height is placed at its text
// box's minimum height.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/PageBackground.odt places two text
//     frames of no svg:height and a 4 cm fo:min-height at the bottom of
//     the page's content area; LibreOffice prints them 4 cm tall, their
//     bottom edges on the content area's.
func (b *builder) pagePosition(g frameGeom) (float64, float64) {
	pg := b.currentGeom()
	pw, ph := pg.box.Width, pg.box.Height
	left, right := pg.box.Margin[css.Left], pw-pg.box.Margin[css.Right]
	w := 0.0
	if g.hasW {
		w = g.w
	}
	// A text frame of no stated height is at least its text box's
	// minimum height, which places it against the bottom.
	h := g.minH
	if g.hasH {
		h = g.h
	}
	var x0, x1 float64
	switch g.hrel {
	case "page", "page-start-margin", "page-end-margin":
		x0, x1 = 0, pw
		switch g.hrel {
		case "page-start-margin":
			x1 = left
		case "page-end-margin":
			x0 = right
		}
	default:
		if g.anchor == "page" && pageAnchorWholePage(g.hrel) {
			x0, x1 = 0, pw
		} else {
			x0, x1 = left, right
		}
	}
	x := x0 + g.x
	switch g.hpos {
	case "left", "inside":
		x = x0
	case "center":
		x = x0 + float64((x1-x0-w)/2)
	case "right", "outside":
		x = x1 - w
	}
	y0, y1 := 0.0, ph
	switch {
	case g.vrel == "page-content-top":
		y1 = pg.top
	case g.vrel == "page-content-bottom":
		y0 = pg.bottom
	case g.vrel == "page-content" || g.vrel != "page" && (g.vrel != "" || g.anchor != "page"):
		y0, y1 = pg.top, pg.bottom
	}
	y := y0 + g.y
	switch g.vpos {
	case "top":
		y = y0
	case "middle", "center":
		y = y0 + float64((y1-y0-h)/2)
	case "bottom":
		y = y1 - h
	}
	return x, y
}

// pagePlace sets on st the offsets of a header's or footer's drawing of
// geometry g that Writer places against the page box horizontally (ODF
// 1.3, Part 3, 20.291 style:horizontal-rel page, page-start-margin and
// page-end-margin) and against the page's top vertically (20.387
// style:vertical-rel page, from-top or top), in the coordinates of the
// part's box, and reports whether g places it so horizontally. A drawing
// it does not place keeps its offsets from the part's box.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/allow-overlap.odt anchors in its header
//     a shape of style:horizontal-rel page at svg:x 3.014 cm, on a page
//     of 3 cm left margin; LibreOffice prints its left edge 3.0 cm from
//     the page's.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, on a page of 3 cm
//     left and 2 cm top margins, a header's frame of relations page at
//     1 cm, 5 cm prints its text at 28.35, 142.26 pt, one of horizontal
//     relation page-content at 1 cm, 8 cm at 113.40, 227.26, and a
//     footer's of relations page at 1 cm, 20 cm at 28.35, 567.46.
func (h *hfFields) pagePlace(st *css.Style, g frameGeom) bool {
	hg := h.geom
	if hg == nil {
		return false
	}
	if g.vrel == "page" && (g.vpos == "" || g.vpos == "from-top" || g.vpos == "top") {
		y := g.y
		if g.vpos == "top" {
			y = 0
		}
		st.Top = css.Pts(y - h.top - usedWidth(hg.border[css.Top]))
	}
	var x0, x1 float64
	switch g.hrel {
	case "page":
		x0, x1 = 0, h.pageW
	case "page-start-margin":
		x0, x1 = 0, hg.x
	case "page-end-margin":
		x0, x1 = hg.x+hg.w, h.pageW
	default:
		return false
	}
	w := 0.0
	if g.hasW {
		w = g.w
	}
	x := x0 + g.x
	switch g.hpos {
	case "left", "inside":
		x = x0
	case "center":
		x = x0 + float64((x1-x0-w)/2)
	case "right", "outside":
		x = x1 - w
	}
	st.Left = css.Pts(x - hg.x - usedWidth(hg.border[css.Left]))
	return true
}

// maxZIndex bounds the draw:z-index read: the most Writer holds, a signed
// 32-bit integer. It keeps the stack levels of the background and of the
// foreground apart in an int.
const maxZIndex = math.MaxInt32

// stackLevel returns the stack level of a positioned frame or shape of
// geometry g: its draw:z-index (ODF 1.3, Part 3, 19.225), the later in
// Writer's drawing order the higher, below every level of the text, the
// backgrounds of the blocks and the cells it lies on included, for one
// the text runs through in the background (20.381 style:run-through
// background with style:wrap run-through), above it otherwise.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/MadeByLO7.odt anchors a red triangle of
//     style:run-through background, z-index 2, and a yellow rectangle and
//     a blue ellipse in the foreground, z-index 1 and 0, the ellipse last
//     in the text; LibreOffice prints the triangle under the text and
//     the rectangle over the ellipse.
func stackLevel(g frameGeom) int {
	if g.wrap == "run-through" && g.props.Get("style:run-through") == "background" {
		return g.z - maxZIndex - 1
	}
	return g.z
}

// pageAnchorWholePage reports a style:horizontal-rel that Writer
// measures from the page box for a frame anchored to the page (ODF 1.3,
// Part 3, 20.291): none, and the relations to the paragraph, the frame
// and the character, which such a frame has none of; their -content
// forms measure from the content area.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a frame anchored to
//     the page at svg:x 3 cm on a page of 2 cm margins prints at 3 cm
//     under no relation and under paragraph, frame, char and
//     paragraph-start-margin, and at 5 cm under paragraph-content,
//     frame-content and page-content.
//   - libreoffice/odt: layout/stable-at-page-anchored-fly-position.odt
//     prints its page-anchored frame of relation paragraph at svg:x 0.6
//     cm from the page's edge.
func pageAnchorWholePage(rel string) bool {
	switch rel {
	case "", "paragraph", "frame", "char", "paragraph-start-margin":
		return true
	}
	return false
}

// heightFrame is a frame positioned from the page at a height that
// depends on the page's: centred in the page or its content area, or at
// its bottom (ODF 1.3, Part 3, 20.386 style:vertical-pos). On a single
// page it is placed first on its master page's page, pageH tall, then
// moved by share times what the single page's height changes.
type heightFrame struct {
	n            *layout.Node
	share, pageH float64
}

// heightFrame returns the page-anchored frame n of geometry g as a
// [heightFrame] when the conversion lays a single page out and its
// position depends on the page's height.
func (b *builder) heightFrame(n *layout.Node, g frameGeom) (heightFrame, bool) {
	if !b.single {
		return heightFrame{}, false
	}
	var share float64
	switch g.vpos {
	case "middle", "center":
		share = 0.5
	case "bottom":
		share = 1
	default:
		return heightFrame{}, false
	}
	return heightFrame{n: n, share: share, pageH: b.currentGeom().box.Height}, true
}

// moveTo moves the frame to where it sits on a page h points tall. Its
// style is shared, so the node takes a moved copy. It reports whether the
// frame moved.
func (hf heightFrame) moveTo(b *builder, h float64) bool {
	dy := float64(hf.share * (h - hf.pageH))
	if dy == 0 {
		return false
	}
	st := *hf.n.Style
	st.Top = css.Pts(st.Top.Value + dy)
	hf.n.Style = b.share(&st)
	return true
}

// currentGeom returns the geometry of the master page the body being
// built is on: the right, non-first variant of the last master page use.
func (b *builder) currentGeom() *pageGeom {
	var mp *odf.MasterPage
	if n := len(b.pages.instances); n > 0 {
		mp = b.pages.instances[n-1].master
	} else {
		mp = b.pages.defaultMaster()
	}
	return b.pages.geom(mp, false, false)
}

// blockified returns the block-level display of a box (CSS Display 3,
// 2.7): a flex container stays one.
func blockified(d css.Display) css.Display {
	if d == css.InlineFlex || d == css.Flex {
		return css.Flex
	}
	return css.Block
}

// hasText reports inline content that draws a character other than white
// space, frames left out.
func hasText(kids []*layout.Node) bool {
	for _, k := range kids {
		switch {
		case k.Kind == layout.Text && strings.TrimSpace(k.Text) != "":
			return true
		case k.Kind == layout.Element && k.Style.Float == css.FloatNone && k.Style.Position == css.Static && hasText(k.Children):
			return true
		}
	}
	return false
}

// floatCount returns the floating frames among kids.
func (b *builder) floatCount(kids []*layout.Node) int {
	n := 0
	for _, k := range kids {
		if _, ok := b.floats[k]; ok {
			n++
		}
	}
	return n
}

// pinFloats places the floating frames among kids, the content of a
// paragraph p without text that anchors several, at their offsets from
// the paragraph's corner (ODF 1.3, Part 3, 20.290 and 20.386,
// style:horizontal-pos and style:vertical-pos against the paragraph):
// Writer puts each where its svg:x and svg:y say, beside or over its
// neighbours, where floats would stack below one another. A lone frame
// keeps floating: the text after it wraps around it as Writer wraps it.
func (b *builder) pinFloats(kids []*layout.Node, p paraState) {
	for _, k := range kids {
		g, ok := b.floats[k]
		if !ok {
			continue
		}
		st := *k.Style
		k.Style = &st
		st.Float = css.FloatNone
		st.Position = css.Absolute
		st.Display = blockified(st.Display)
		for i := range st.Margin {
			st.Margin[i] = css.Pts(0)
		}
		pg := b.currentGeom()
		area := pg.box.Width - pg.box.Margin[css.Left] - pg.box.Margin[css.Right] - p.margin[css.Left] - p.margin[css.Right]
		x := alignX(g, area)
		y := g.y
		if g.vpos == "top" {
			y = 0
		}
		st.Left, st.Top = css.Pts(x), css.Pts(y)
		st.Right, st.Bottom = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
	}
}

// alignInParagraph aligns st, the style of an absolutely positioned
// frame of a stated width placed from its paragraph, the paragraph being
// its containing block, as style:horizontal-pos says (ODF 1.3, Part 3,
// 20.290): centred or at the right edge of the paragraph's own width, a
// table cell's when the paragraph is in one, by auto margins and a right
// offset (CSS 2.1, 10.3.7). Other positions keep their left offset.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/chained-boxes-in-min-height-cells.fodt
//     centres its 130 mm run-through frames in the paragraphs of 138.5 mm
//     cells of a 277 mm table: each frame starts 4.25 mm inside its cell.
func alignInParagraph(st *css.Style, hpos string) {
	switch hpos {
	case "center":
		st.Left, st.Right = css.Pts(0), css.Pts(0)
		st.Margin[css.Left], st.Margin[css.Right] = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
	case "right", "outside":
		st.Left, st.Right = css.Dimension{Kind: css.Auto}, css.Pts(0)
	}
}

// paraRel reports a style:horizontal-rel that measures from the
// paragraph (ODF 1.3, Part 3, 20.291), the default for a frame anchored
// to it.
func paraRel(rel string) bool {
	switch rel {
	case "", "paragraph", "paragraph-content", "char":
		return true
	}
	return false
}

// alignX returns the left edge of a frame of geometry g in an area of
// width area that style:horizontal-pos aligns it in (ODF 1.3, Part 3,
// 20.290): svg:x for from-left.
func alignX(g frameGeom, area float64) float64 {
	w := 0.0
	if g.hasW {
		w = g.w
	}
	switch g.hpos {
	case "left", "inside":
		return 0
	case "center":
		return (area - w) / 2
	case "right", "outside":
		return area - w
	}
	return g.x
}

// contentWidth returns the width of the content area of the master page
// the body being built is on.
func (b *builder) contentWidth() float64 {
	pg := b.currentGeom()
	return pg.box.Width - pg.box.Margin[css.Left] - pg.box.Margin[css.Right]
}

// frameMargins returns the fo:margin of a graphic style, the room the
// text keeps from a wrapped frame.
func frameMargins(p odf.Props) [4]float64 {
	var m [4]float64
	if v, ok := odf.Length(p.Get("fo:margin")); ok {
		m = [4]float64{v, v, v, v}
	}
	for i, s := range sideNames {
		if v, ok := odf.Length(p.Get("fo:margin-" + s)); ok {
			m[i] = v
		}
	}
	return m
}

// drawing builds the box of one drawing element (ODF 1.3, Part 3, 10):
// a frame with its picture, text box or object replacement, a form
// control as LibreOffice prints it, or a shape; nil for one it does not draw.
func (b *builder) drawing(c *odf.Element, depth int) *layout.Node {
	if depth > odf.MaxDepth {
		return nil
	}
	g := b.geometry(c)
	switch {
	case c.Is(odf.NSDraw, "frame"):
		return undescribed(b.frame(c, g, depth), g)
	case c.Is(odf.NSDraw, "control"):
		return b.formControl(c, g)
	case c.Is(odf.NSDraw, "g"):
		return b.group(c, g, depth)
	case c.Name.Space == odf.NSDraw:
		return undescribed(b.shape(c, g, depth), g)
	}
	return nil
}

// scene warns of a dr3d:scene (ODF 1.3, Part 3, 10.5.1), which is not
// drawn.
func (b *builder) scene() {
	b.warn("3d-scene", warn.ContentUnsupported, warn.Omitted, "3D scenes are not drawn")
}

// groupMember is a drawing of a draw:g and the draw:a that makes it a
// link, nil for none.
type groupMember struct{ el, link *odf.Element }

// groupMembers returns the drawings of the draw:g c (ODF 1.3, Part 3,
// 10.3.15), those a draw:a of the group holds among them: the link states
// no place of its own.
func groupMembers(c *odf.Element) []groupMember {
	var out []groupMember
	var walk func(el, link *odf.Element)
	walk = func(el, link *odf.Element) {
		for _, k := range el.Children {
			switch {
			case k.Is(odf.NSDraw, "a"):
				walk(k, k)
			case k.Is(odf.NSDraw, "glue-point"):
				// A point connectors end at, which draws nothing.
			case k.Name.Space == odf.NSDraw, k.Is(odf.NSDr3d, "scene"):
				out = append(out, groupMember{k, link})
			}
		}
	}
	walk(c, nil)
	return out
}

// group builds the box of the draw:g c of geometry g, the bounds of its
// members (ODF 1.3, Part 3, 10.3.15): each member at its offset from the
// box's corner, as its own svg:x and svg:y place it in the coordinates the
// group shares.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/fdo86963.odt sets a group of a toolbar
//     picture at 0, 0 and a red arrow from 12.14, 1.375 to 12.14,
//     0.635 cm as a character; LibreOffice prints the arrow under the
//     picture's right end.
func (b *builder) group(c *odf.Element, g frameGeom, depth int) *layout.Node {
	st := baseStyle()
	st.Display = css.InlineBlock
	st.Position = css.Relative
	st.Width, st.Height = css.Pts(max(g.w, 0)), css.Pts(max(g.h, 0))
	n := b.node(&layout.Node{Kind: layout.Element, Style: st})
	if alt := odf.Describe(c); alt != "" {
		n.Role, n.Alt = "Figure", alt
	}
	for _, m := range groupMembers(c) {
		if b.err != nil {
			break
		}
		k := m.el
		if k.Name.Space == odf.NSDr3d {
			b.scene()
			continue
		}
		kn := b.drawing(k, depth+1)
		if kn == nil {
			continue
		}
		kg := b.geometry(k)
		ks := *kn.Style
		ks.Position = css.Absolute
		ks.Display = blockified(ks.Display)
		ks.Left, ks.Top = css.Pts(kg.x-g.x), css.Pts(kg.y-g.y)
		ks.Right, ks.Bottom = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
		if k.Is(odf.NSDraw, "frame") && k.Child(odf.NSDraw, "text-box") == nil {
			// A picture grouped with shapes fills its frame: the padding
			// of its graphic style keeps a text area's text in, and a
			// picture has none.
			ks.Padding = [4]css.Dimension{css.Pts(0), css.Pts(0), css.Pts(0), css.Pts(0)}
		}
		kn.Style = &ks
		if m.link != nil {
			kn = b.linkOf(m.link, []*layout.Node{kn})
		}
		n.Children = append(n.Children, kn)
	}
	return n
}

// groupBox is the bounds of a draw:g, ok for one that holds a member.
type groupBox struct {
	x0, y0, x1, y1 float64
	ok             bool
}

// groupBounds returns the box that holds the members of the draw:g c, in
// the coordinates they state. A group is measured once, whatever the
// groups around it that ask.
func (b *builder) groupBounds(c *odf.Element) groupBox {
	if box, ok := b.groupBoxes[c]; ok {
		return box
	}
	var box groupBox
	for _, m := range groupMembers(c) {
		var kb groupBox
		switch {
		case m.el.Is(odf.NSDraw, "g"):
			if kb = b.groupBounds(m.el); !kb.ok {
				continue
			}
		case m.el.Name.Space == odf.NSDr3d:
			continue
		default:
			g := b.geometry(m.el)
			kb = groupBox{g.x, g.y, g.x + max(g.w, 0), g.y + max(g.h, 0), true}
		}
		if !box.ok {
			box = kb
			continue
		}
		box = groupBox{min(box.x0, kb.x0), min(box.y0, kb.y0), max(box.x1, kb.x1), max(box.y1, kb.y1), true}
	}
	if b.groupBoxes == nil {
		b.groupBoxes = map[*odf.Element]groupBox{}
	}
	b.groupBoxes[c] = box
	return box
}

// undescribed returns n, a drawing of geometry g, as an artifact when its
// graphic properties mark it decorative and it shows no text (ISO
// 32000-1, 14.8.2.2.2; ISO 14289-1, 7.1). A drawing that shows text keeps
// its Figure, which holds the text's paragraphs.
func undescribed(n *layout.Node, g frameGeom) *layout.Node {
	if n != nil && n.Kind == layout.Replaced && n.Role == "Figure" && odf.Decorative(g.props) {
		n.Role, n.Alt = "", ""
	}
	return n
}

// frameObject is a kind of content of a draw:frame that is drawn as the
// frame's replacement picture: what names it in the warnings of a
// document, and the words that name it to a reader.
type frameObject struct{ key, name string }

// frameObjects are the contents of a draw:frame drawn as its replacement
// picture (ODF 1.3, Part 3, 10.4.6 to 10.4.10), by their local name.
var frameObjects = map[string]*frameObject{
	"object":         {"object", "embedded objects"},
	"object-ole":     {"object", "embedded objects"},
	"plugin":         {"media", "audio and video"},
	"applet":         {"frame-applet", "Java applets"},
	"floating-frame": {"frame-floating-frame", "floating frames"},
}

// frame builds a draw:frame (10.4.2) from its first content it draws: a
// picture, a text box, or an object's replacement picture.
func (b *builder) frame(c *odf.Element, g frameGeom, depth int) *layout.Node {
	alt := odf.Describe(c)
	var object *odf.Element
	var pdfErr error
	// lacks is what the frame holds that is drawn as its replacement
	// picture alone, a draw:image after it.
	var lacks *frameObject
	for _, k := range c.Children {
		switch {
		case k.Is(odf.NSDraw, "image"):
			href, bin := k.A(odf.NSXLink, "href"), k.Child(odf.NSOffice, "binary-data")
			pic := b.picture(href, bin)
			if pic == nil {
				if err := b.pdfFailure(href, bin); err != nil && pdfErr == nil {
					pdfErr = err
				}
				continue
			}
			if pdfErr != nil {
				b.warn("picture-pdf", warn.PictureUnreadable, warn.Approximated, fmt.Sprintf("an embedded PDF page is drawn as its frame's replacement picture: the PDF does not read (%v)", pdfErr))
			}
			pic = odf.AdjustPicture(b.ctx, &b.adjusted, pic, g.props)
			if msg := b.adjusted.Cut(); msg != "" {
				b.warn("picture-adjust", warn.LimitReached, warn.Approximated, msg)
			}
			if msg := b.adjusted.Unread(); msg != "" {
				b.warn("picture-adjust-unread", warn.PictureUnreadable, warn.Approximated, msg)
			}
			if lacks != nil {
				b.warn(lacks.key, warn.ContentUnsupported, warn.Approximated, lacks.name+" are drawn as their replacement picture")
			}
			if alt == "" {
				alt = b.captions[c]
			}
			if alt == "" && object != nil && b.derivedAlt {
				if derived, lang := b.objectAlt(object); derived != "" {
					n := b.imageNode(pic, g, derived)
					// The node holds no text: its language is its
					// description's.
					n.Lang = lang
					return n
				}
			}
			return b.imageNode(pic, g, alt)
		case k.Is(odf.NSDraw, "text-box"):
			n := b.textBox(k, b.bareFrame(c, g), depth)
			if hasText(n.Children) {
				n.Role = "Div"
			}
			if l, ok := b.chains[c.A(odf.NSDraw, "name")]; ok {
				// Each link of a chain shows its share of the chain's
				// text, which the first link holds.
				applyChain(n.Style, l)
				n.Role = "Div"
			}
			return n
		case k.Is(odf.NSDraw, "object"):
			if n, ok := b.formula(k, g, alt); ok {
				if n == nil {
					continue
				}
				return n
			}
			if n := b.chartFrame(k, g, alt); n != nil {
				return n
			}
			// The replacement picture, a draw:image after the object, is
			// tried next.
			object, lacks = k, frameObjects["object"]
		case k.Name.Space == odf.NSDraw && frameObjects[k.Name.Local] != nil:
			lacks = frameObjects[k.Name.Local]
		}
	}
	if lacks != nil && b.err == nil {
		b.warn(lacks.key+"-empty", warn.ContentUnsupported, warn.Omitted, lacks.name+" without a replacement picture that draws are left out")
	}
	if pdfErr != nil {
		b.warn("picture-pdf", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an embedded PDF page is left out, its frame holding no replacement picture: the PDF does not read (%v)", pdfErr))
	}
	st := b.frameBox(g)
	st.Display = css.InlineBlock
	return b.node(&layout.Node{Kind: layout.Element, Style: st})
}

// chartFrame returns the box of the chart a draw:object embeds (ODF 1.3
// Part 3, 10.4.6), drawn from the chart document and the table it holds,
// as Writer prints it, at the frame's size; nil for an object that is no
// chart, one that does not parse (reported) or a frame of no size, whose
// replacement picture is tried next.
//
// # Corpus evidence
//
//   - litho/odt: charts-in-writer prints a bar chart and a pie drawn
//     from their own tables, where their replacement pictures are
//     StarView metafiles.
func (b *builder) chartFrame(obj *odf.Element, g frameGeom, alt string) *layout.Node {
	c, err := b.chartOf(obj)
	if c == nil && err == nil {
		return nil
	}
	if err != nil {
		if b.stop(err) {
			return nil
		}
		b.warn("chart-malformed", warn.PartMalformed, warn.Omitted, "a chart does not parse and is drawn as its replacement picture: "+err.Error())
		return nil
	}
	if !g.hasW || !g.hasH || !numeric.PositiveFinite(g.w) || !numeric.PositiveFinite(g.h) || b.fonts == nil {
		return nil
	}
	for _, w := range c.Warnings {
		b.warn("chart-"+w.Message, w.Code, w.Effect, w.Message)
	}
	st := b.frameBox(g)
	st.Display = css.Inline
	fonts := b.fonts
	pic := &layout.Picture{Width: g.w, Height: g.h, NoRatio: true, Vector: func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		return chart.Render(ctx, fonts, c, r)
	}}
	n := b.node(&layout.Node{Kind: layout.Replaced, Style: st, Picture: pic, Role: "Figure", Alt: alt})
	switch {
	case alt != "":
	case b.derivedAlt:
		// The node holds no text: its language is its description's.
		n.Alt, n.Lang = b.chartAlt(c)
	case c.Title != nil:
		n.Alt = strings.Join(strings.Fields(c.Title.Text), " ")
	}
	return n
}

// imageNode returns the replaced node of a picture in a frame: the
// frame's size, its fo:clip crop and its style:mirror.
func (b *builder) imageNode(pic *layout.Picture, g frameGeom, alt string) *layout.Node {
	st := b.frameBox(g)
	st.Display = css.Inline
	pic = odf.CropPicture(pic, g.props.Get("fo:clip"))
	switch m := g.props.Get("style:mirror"); {
	case strings.Contains(m, "horizontal") && m != "none":
		st.Transform = []css.TransformFunc{{Kind: css.TransformScale, V: [6]float64{-1, 1}}}
	case m == "vertical":
		st.Transform = []css.TransformFunc{{Kind: css.TransformScale, V: [6]float64{1, -1}}}
	}
	return b.node(&layout.Node{Kind: layout.Replaced, Style: st, Picture: pic, Role: "Figure", Alt: alt})
}

// bareFrame returns g, the geometry of the text frame c, with the fill
// and outline Writer draws for a frame whose graphic style is an
// automatic style of no parent: such a frame is painted as a shape,
// filled with the default graphic style's draw:fill-color, else the
// application's #729fcf, whatever its fo:background-color and the
// default style's draw:fill say, unless its own style sets draw:fill
// none or another kind of fill, and outlined in the default style's
// svg:stroke-color, else #3465a4, unless draw:stroke is none
// ([bareOutline]), its fo:border never drawn. A frame
// whose style has a parent, even one the document does not define, or
// that names no style, keeps no fill and no outline of its own, and takes
// no draw:fill from the default style. ODF 1.3,
// Part 3, 20.142 and 20.148 give no default; the colours are Writer's.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/empty_line_in_text_box.fodt prints its
//     frame of the parentless style gr1 filled #729fcf and outlined
//     #3465a4.
//   - probe, odt: through gotenberg/gotenberg:9.4.1, 4 by 2 cm text
//     frames of parentless automatic styles print filled #729fcf and
//     outlined #3465a4, also with fo:background-color transparent or
//     #00ff00, a padding, a shadow or draw:fill solid; draw:fill none
//     leaves the page's colour and the outline, draw:stroke none the
//     fill alone, draw:fill-color #00ff00 fills green, svg:stroke-color
//     red outlines red; a default graphic style of draw:fill-color red
//     and svg:stroke-color green fills red and outlines green, one of
//     draw:fill none and draw:stroke none still fills #729fcf and draws
//     no outline, one of draw:fill solid and yellow fills yellow; frames
//     of styles whose parent is Frame, a common style of no parent or a
//     style the document does not define, and frames that name no
//     style, print neither, a default style of draw:fill solid and
//     yellow included; one of fo:border red under a default style
//     of draw:stroke none prints no line at all.
func (b *builder) bareFrame(c *odf.Element, g frameGeom) frameGeom {
	name := c.A(odf.NSDraw, "style-name")
	chain := b.styles.Chain(b.scope, odf.FamilyGraphic, name)
	g.bare = len(chain) == 1 && chain[0].Auto && chain[0].Parent == ""
	g.props = b.remembered(propsKey{scope: b.scope, family: odf.FamilyGraphic, name: name, kind: odf.GraphicProps, textFrame: true}, func() odf.Props {
		return textFrameProps(g.props, chain, g.bare)
	})
	return g
}

// textFrameProps returns props, those of a text frame whose graphic style
// has the chain chain, with the fill and the outline of [builder.bareFrame]
// laid over them when bare, else without the default graphic style's fill.
func textFrameProps(props odf.Props, chain []*odf.Style, bare bool) odf.Props {
	if !bare {
		stated := false
		for _, st := range chain {
			stated = stated || st.Props(odf.GraphicProps).Has("draw:fill")
		}
		if !stated && props.Get("draw:fill") != "" {
			// The default graphic style's draw:fill fills no text frame.
			return props.Over(odf.PropsOf(&odf.Element{Attr: []xml.Attr{{Name: xml.Name{Space: odf.NSDraw, Local: "fill"}, Value: ""}}}))
		}
		return props
	}
	var attrs []xml.Attr
	set := func(space, local, v string) {
		attrs = append(attrs, xml.Attr{Name: xml.Name{Space: space, Local: local}, Value: v})
	}
	switch chain[0].Props(odf.GraphicProps).Get("draw:fill") {
	case "none", "gradient", "bitmap", "hatch":
	default:
		set(odf.NSDraw, "fill", "solid")
		if _, ok := odf.ParseColor(props.Get("draw:fill-color")); !ok {
			set(odf.NSDraw, "fill-color", "#729fcf")
		}
	}
	for _, side := range []string{"border", "border-top", "border-bottom", "border-left", "border-right"} {
		set(odf.NSFO, side, "none")
	}
	return props.Over(odf.PropsOf(&odf.Element{Attr: attrs}))
}

// bareOutline gives st, the box of a frame of geometry g that Writer
// paints as a shape, the line it draws around it: centred on the frame's
// edge, taking no room from its text, in svg:stroke-color, else #3465a4,
// at svg:stroke-width, else a hairline; none under draw:stroke none.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfimport/empty_line_in_text_box.fodt prints the
//     first line of its outlined frame at the frame's top.
func bareOutline(st *css.Style, g frameGeom) {
	if g.props.Get("draw:stroke") == "none" {
		return
	}
	bd := css.Border{Width: css.MinBorderStroke, Style: css.Solid, Color: odf.ShapeStroke.CSS()}
	if col, ok := odf.ParseColor(g.props.Get("svg:stroke-color")); ok {
		bd.Color = col.CSS()
	}
	if w, ok := odf.Length(g.props.Get("svg:stroke-width")); ok && w > bd.Width {
		bd.Width = w
	}
	st.Border = [4]css.Border{}
	st.Outline, st.OutlineOffset = bd, -bd.Width/2
}

// textBox builds a draw:text-box (10.4.3): a block of its paragraphs in
// the frame's box, at least its minimum height. [builder.frame] tags one
// that shows text as a Div holding its paragraphs, lists and tables as
// they are tagged anywhere else, so that a reader walks them (ISO
// 32000-1, 14.8.4.2, Table 334): a frame is anchored in a paragraph,
// which ISO 32005, Table 5 does not let hold a Div, and the layout splits
// that paragraph around it, keeping the box's place in reading order. A
// box of text turned to read upwards is its least height tall: its lines
// run along it.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/btlr-frame.odt turns the text of a frame
//     of fo:min-height 4.426 cm bottom to top; LibreOffice starts its line
//     at the frame's bottom edge.
func (b *builder) textBox(k *odf.Element, g frameGeom, depth int) *layout.Node {
	st := b.frameBox(g)
	rounded := frameOutline(st, k, g)
	if g.bare {
		bareOutline(st, g)
	}
	b.pageFill(st, g)
	b.applyWritingMode(st, writingMode(g.props))
	st.Display = css.InlineBlock
	if h, ok := odf.Length(k.A(odf.NSFO, "min-height")); ok && h > 0 {
		st.MinHeight = css.Pts(h)
		if !g.hasH || g.props.Get("style:auto-grow-height") != "false" {
			st.Height = css.Dimension{Kind: css.Auto}
		}
	}
	if g.props.Get("draw:auto-grow-height") == "true" {
		st.MinHeight = st.Height
		st.Height = css.Dimension{Kind: css.Auto}
	}
	if st.Height.Kind == css.Points && k.A(odf.NSDraw, "chain-next-name") == "" && !rounded {
		// A text box of a fixed height clips the text it cannot hold, as
		// Writer draws it, and lays out none of it past the first line
		// that does not fit (css.Office.FrameLines); one linked to a next
		// box, whose text Writer continues there, shows it all, the chain
		// not being laid out.
		st.Overflow = css.OverflowHidden
		st.FrameLines = true
	}
	if st.WritingMode == css.SidewaysLR && st.Height.Kind == css.Auto && st.MinHeight.Kind == css.Points {
		// A text turned to read upwards runs along the frame's height:
		// its lines are as long as the frame's least height, which they
		// start from at the bottom; the frame grows across them, its text
		// not clipped.
		st.Height = st.MinHeight
	}
	n := b.node(&layout.Node{Kind: layout.Element, Style: st})
	if b.derivedAlt {
		if frame, caption := b.captionOf(k); frame != nil {
			if b.captions == nil {
				b.captions = map[*odf.Element]string{}
			}
			b.captions[frame] = caption
		}
	}
	if odf.TextColumns(g.props) {
		b.warn("text-columns", warn.ContentUnsupported, warn.Approximated, odf.ColumnsLost)
	}
	behind := b.behindFrame(st, g)
	if behind.A == 0 && b.backdrop.A == 0 && k.A(odf.NSDraw, "chain-next-name") != "" {
		// The text of linked frames is laid out apart from the pages it prints
		// on: that of the first frame gives its color.
		behind = css.Color{R: 1, G: 1, B: 1, A: 1}
		if b.currentGeom().box.Dark {
			behind = css.Color{A: 1}
		}
	}
	restore, uncover := b.comments.apart(), b.on(behind)
	b.boxed++
	b.textBoxes++
	cell, inCell, boxW := b.cellStyle, b.inCell, b.boxW
	b.cellStyle, b.inCell, b.boxW = "", false, contentBoxWidth(st)
	n.Children = b.wrapLists(b.blocks(k, blockCtx{depth: depth + 1}), 0)
	b.cellStyle, b.inCell, b.boxW = cell, inCell, boxW
	b.textBoxes--
	b.boxed--
	uncover()
	restore()
	b.textAreaAlign(n, g)
	return n
}

// contentBoxWidth returns the width of the content box of a frame of
// border-box style st, 0 when st states no width.
func contentBoxWidth(st *css.Style) float64 {
	if st.Width.Kind != css.Points {
		return 0
	}
	w := st.Width.Value - st.Padding[css.Left].Value - st.Padding[css.Right].Value
	for _, s := range [...]css.Side{css.Left, css.Right} {
		if st.Border[s].Style != css.BorderNone && st.Border[s].Style != css.BorderHidden {
			w -= st.Border[s].Width
		}
	}
	return max(w, 0)
}

// textAreaAlign sets the text of a text box n of geometry g at the middle
// or the bottom of its box as draw:textarea-vertical-align says (ODF 1.3,
// Part 3, 20.137), at the top when absent or top: the box becomes a
// column whose content, kept in one block, its free height pushes down.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/tdf111891_frameVertStyle.odt sets
//     draw:textarea-vertical-align bottom in its Frame style; LibreOffice
//     prints the one line of its 1.67 in text frame at the frame's
//     bottom, inside its padding.
func (b *builder) textAreaAlign(n *layout.Node, g frameGeom) {
	var justify css.BoxAlign
	switch g.props.Get("draw:textarea-vertical-align") {
	case "middle":
		justify = css.BoxCenter
	case "bottom":
		justify = css.BoxFlexEnd
	default:
		return
	}
	st := n.Style
	if st.Display == css.InlineBlock {
		st.Display = css.InlineFlex
	} else {
		st.Display = css.Flex
	}
	st.FlexDirection = css.FlexColumn
	st.JustifyContent = justify
	body := baseStyle()
	body.Display = css.Block
	n.Children = []*layout.Node{b.node(&layout.Node{Kind: layout.Element, Style: body, Children: n.Children})}
}

// shape builds a drawing shape ([builder.shapeBody]), its text laid over it
// ([builder.withText]).
//
// A shape that shows text is a Div holding its paragraphs, as a text box
// is ([builder.textBox]), its drawing a Figure when its source describes
// it and an artifact when it does not. A shape without
// text is a Figure when its source describes it and an artifact when it
// does not: a line or a background shape with no text and no description
// decorates the page (ISO 32000-1, 14.8.2.2.2; ISO 14289-1, 7.1).
func (b *builder) shape(c *odf.Element, g frameGeom, depth int) *layout.Node {
	n := b.shapeBody(c, g)
	alt := odf.Describe(c)
	if c.Is(odf.NSDraw, "measure") {
		// A dimension line draws its paragraph as its value.
		if n != nil {
			n.Alt = alt
			if alt == "" {
				n.Role = ""
			}
		}
		return n
	}
	uncover := func() {}
	if strings.TrimSpace(c.TextContent()) != "" {
		uncover = b.on(b.behindShape(g.props))
	}
	text := b.shapeText(c, depth)
	uncover()
	if text != nil && n != nil {
		if n.Role, n.Alt = "Figure", alt; alt == "" {
			n.Role, n.Decorative = "", true
		}
		return b.withText(c, n, text, g)
	}
	if n != nil && n.Role == "Figure" {
		n.Alt = alt
		if alt == "" {
			n.Role = ""
		}
	}
	return n
}

// shapeText returns the text a drawing shape holds (ODF 1.3, Part 3,
// 10.3: its paragraphs, headings and lists, and the tables LibreOffice
// writes there as loext:table), nil when it holds none that draws.
func (b *builder) shapeText(c *odf.Element, depth int) *layout.Node {
	var kids []*layout.Node
	ctx := blockCtx{depth: depth + 1}
	for _, k := range c.Children {
		switch {
		case k.Name.Space == odf.NSText && (k.Name.Local == "p" || k.Name.Local == "h" || k.Name.Local == "list"):
			kids = append(kids, b.block(k, &ctx)...)
		case k.Is(odf.NSLOExt, "table"):
			b.boxed++
			kids = append(kids, b.block(loextTable(k, depth+1), &ctx)...)
			b.boxed--
		}
	}
	if !hasText(kids) {
		return nil
	}
	b.spacing(kids)
	kids = b.wrapLists(kids, 0)
	st := baseStyle()
	st.Display = css.Block
	return b.node(&layout.Node{Kind: layout.Element, Style: st, Children: kids})
}

// loextTables are the local names of the table elements LibreOffice
// writes in the loext namespace inside a shape's text, which mean what
// the table elements of ODF 1.3 Part 3, 9.1 of those names mean.
var loextTables = map[string]bool{
	"table": true, "table-column": true, "table-columns": true, "table-column-group": true,
	"table-header-columns": true, "table-row": true, "table-rows": true, "table-row-group": true,
	"table-header-rows": true, "table-cell": true, "covered-table-cell": true,
}

// loextTable returns a copy of el, a loext:table, whose table elements
// are in the table namespace, the rest shared; its descendants past
// odf.MaxDepth are left out.
//
// # Corpus evidence
//
//   - libreoffice/odt: odfexport/gerrit13858.odt holds a loext:table of
//     two rows between the paragraphs of a custom shape's text, which
//     LibreOffice prints there.
func loextTable(el *odf.Element, depth int) *odf.Element {
	out := *el
	if out.Name.Space == odf.NSLOExt && loextTables[out.Name.Local] {
		out.Name.Space = odf.NSTable
	}
	if depth > odf.MaxDepth {
		out.Children = nil
		return &out
	}
	out.Children = make([]*odf.Element, len(el.Children))
	for i, k := range el.Children {
		if k.Name.Space == odf.NSLOExt && loextTables[k.Name.Local] {
			k = loextTable(k, depth+1)
		}
		out.Children[i] = k
	}
	return &out
}

// withText lays the text of the shape c over its drawing n: a box of the
// shape's size, its padding the text area's insets (fo:padding), the drawing
// behind at its corner and the text placed in the text area as
// draw:textarea-vertical-align says (20.137), at the top when absent, and
// across it as draw:textarea-horizontal-align says (20.136): a block as wide as
// its longest line under left, center and right, as the area otherwise.
//
// The lines of a shape that is neither a custom shape nor a caption run on past
// its sides, whatever fo:wrap-option says, but where [odf.PlainTextWraps], and
// those of a line run along it. The writing modes of the shape turn its text
// ([builder.turnShapeText]).
//
// # Corpus evidence
//
//   - probe, odt: on gotenberg/gotenberg:9.4.1 a page-anchored draw:rect
//     of textarea-horizontal-align center and vertical-align middle
//     prints its one line centred both ways in the rectangle.
//   - probe, odt: two centered lines stand centered on each other at the left
//     of a rectangle and of a custom shape under a textarea-horizontal-align of
//     left.
//   - probe, odt: a rectangle, an ellipse and a polygon print a line longer
//     than they are wide in one line, under a fo:wrap-option of wrap too,
//     from the left edge under a textarea-horizontal-align of left or
//     justify, centered under center and up to the right edge under right.
//   - probe, odt: the text of a draw:line runs along it from its start to its
//     end, upside down where it goes left, under it, across it or over it as
//     draw:textarea-vertical-align says. Under a fo:padding-top of 0.5 cm and
//     no padding at the bottom it stands under the line where it does without
//     padding, and 0.5 cm lower over it; a fo:padding-bottom of 0.5 cm alone
//     moves it 0.5 cm up under the line and not over it.
func (b *builder) withText(c *odf.Element, n, text *layout.Node, g frameGeom) *layout.Node {
	st := baseStyle()
	st.Display = css.InlineBlock
	st.Position = css.Relative
	st.BoxSizing = css.BorderBox
	st.Width, st.Height = css.Pts(math.Max(g.w, 1)), css.Pts(math.Max(g.h, 1))
	pad := b.shapePadding(c, g.props)
	for i := range pad {
		st.Padding[i] = css.Pts(pad[i])
	}
	area := baseStyle()
	area.Display = css.Flex
	area.FlexDirection = css.FlexColumn
	area.Height = css.Dimension{Kind: css.Percent, Value: 1}
	// Positioned, the text paints over the drawing before it (CSS 2.1,
	// Appendix E).
	area.Position = css.Relative
	area.JustifyContent = css.BoxFlexStart
	switch g.props.Get("draw:textarea-vertical-align") {
	case "middle":
		area.JustifyContent = css.BoxCenter
	case "bottom":
		area.JustifyContent = css.BoxFlexEnd
	}
	switch g.props.Get("draw:textarea-horizontal-align") {
	case "left":
		area.AlignItems = css.BoxFlexStart
	case "center":
		area.AlignItems = css.BoxCenter
	case "right":
		area.AlignItems = css.BoxFlexEnd
	}
	runsOn := !c.Is(odf.NSDraw, "custom-shape") && !c.Is(odf.NSDraw, "caption") && !odf.PlainTextWraps(g.props)
	b.textLosses(c, text, g, pad)
	if runsOn {
		text.Style.Width = css.Dimension{Kind: css.MaxContent}
		if area.AlignItems == css.BoxNormal {
			// The block of lines fills the area, and stands about it once it is
			// wider.
			text.Style.MinWidth = css.Dimension{Kind: css.Percent, Value: 1}
			own := b.styles.Resolve(b.scope, odf.FamilyParagraph, c.A(odf.NSDraw, "text-style-name"), odf.ParagraphProps)
			switch odf.OverflowBefore(own.Get("fo:text-align"), b.absoluteAlign) {
			case 0.5:
				area.AlignItems = css.BoxCenter
			case 1:
				area.AlignItems = css.BoxFlexEnd
			}
		}
	}
	text = b.turnShapeText(c, g.props, area, text, runsOn, max(g.h-pad[css.Top]-pad[css.Bottom], 0))
	pic := *n.Style
	pic.Position = css.Absolute
	pic.Display = blockified(pic.Display)
	pic.Left, pic.Top = css.Pts(0), css.Pts(0)
	pic.Right, pic.Bottom = css.Dimension{Kind: css.Auto}, css.Dimension{Kind: css.Auto}
	n.Style = &pic
	if c.Is(odf.NSDraw, "line") {
		b.alongLine(c, g, area, pad)
	}
	inner := b.node(&layout.Node{Kind: layout.Element, Style: area, Children: []*layout.Node{text}})
	return b.node(&layout.Node{Kind: layout.Element, Style: st, Role: "Div", Children: []*layout.Node{n, inner}})
}

// textLosses reports what LibreOffice does to text, that of the shape c of
// geometry g with the insets pad, and the layout does not
// ([odf.WrappedTextLosses]), and notes the text for [builder.textFits].
func (b *builder) textLosses(c *odf.Element, text *layout.Node, g frameGeom, pad [4]float64) {
	for _, msg := range odf.WrappedTextLosses(c, g.props) {
		b.warn(msg, warn.ContentUnsupported, warn.Approximated, msg)
	}
	vertical := b.shapeMode(c, g.props).Vertical()
	s := sizedText{sizing: odf.TextSizingOf(c, g.props, vertical), vertical: vertical}
	if s.sizing == (odf.TextSizing{}) {
		return
	}
	s.room = g.h - pad[css.Top] - pad[css.Bottom]
	if s.vertical {
		s.room = g.w - pad[css.Left] - pad[css.Right]
	}
	text.ID = sizedTextID + strconv.Itoa(len(b.sized))
	b.sized = append(b.sized, s)
}

// sizedText is the text of a shape that LibreOffice sizes, or sizes the shape
// to: the room across its lines, in points, and whether they are vertical.
type sizedText struct {
	sizing   odf.TextSizing
	room     float64
	vertical bool
}

// sizedTextID starts the ID of the box of each of [builder.sized].
const sizedTextID = "odt-shape-text-"

// textFits reports the shapes that LibreOffice sizes to their text, or whose
// text it scales, where the lines a layout set in boxes, by their IDs, ask for
// it ([odf.TextSizing.Loss]), from the first-th noted on.
func (b *builder) textFits(boxes map[string]typeset.Rect, first int) {
	for i, s := range b.sized[first:] {
		r, ok := boxes[sizedTextID+strconv.Itoa(first+i)]
		if !ok {
			continue
		}
		need := r.Height
		if s.vertical {
			// The box of wrapped vertical lines may hold fewer than all.
			need = r.Width
		}
		if msg := s.sizing.Loss(need, s.room); msg != "" {
			b.warn(msg, warn.ContentUnsupported, warn.Approximated, msg)
		}
	}
}

// dropSized forgets the texts noted past the first n, those of a header or
// footer laid out on its own.
func (b *builder) dropSized(n int) { b.sized = b.sized[:n] }

// shapeMode returns the writing mode of the text of the shape c, of the graphic
// properties p ([odf.ShapeWritingMode]).
func (b *builder) shapeMode(c *odf.Element, p odf.Props) css.WritingMode {
	return odf.ShapeWritingMode(b.styles.Chain(b.scope, odf.FamilyGraphic, c.A(odf.NSDraw, "style-name")), p, c.Is(odf.NSDraw, "custom-shape"))
}

// shapePadding returns the insets of the text of the shape c, of the graphic
// properties p ([odf.ShapePadding]): fo:padding states them too for a custom
// shape whose style's parent is Frame, which Writer sets as a text frame.
//
// # Corpus evidence
//
//   - probe, odt: under a fo:padding of 0.5 cm in the parent style Frame, the
//     text of a custom shape stands 0.5 cm inside it, and that of a rectangle
//     and an ellipse at their sides; a parent of another name insets none.
//   - libreoffice/odt: odfexport/gerrit13858.odt prints the table of a custom
//     shape of the parent style Frame inside its fo:padding.
func (b *builder) shapePadding(c *odf.Element, p odf.Props) [4]float64 {
	chain := b.styles.Chain(b.scope, odf.FamilyGraphic, c.A(odf.NSDraw, "style-name"))
	if !c.Is(odf.NSDraw, "custom-shape") || len(chain) == 0 || chain[len(chain)-1].Parent != "Frame" {
		return odf.ShapePadding(p, [4]float64{})
	}
	_, pad := foldBox([4]css.Border{}, [4]float64{}, p)
	for i := range pad {
		pad[i] = max(pad[i], 0)
	}
	return pad
}

// turnShapeText turns the lines text holds in area as the writing modes of the
// shape c, of the graphic properties p, ask ([odf.ShapeWritingMode]). The
// alignments of lines of tb-rl stay those of the page; text turned a quarter
// turn takes its own along. runsOn lets the lines run past the area,
// room high. It returns the block to set in the area.
//
// # Corpus evidence
//
//   - probe, odt: a shape whose own style states tb-rl prints its lines
//     downward from the right side, Chinese characters upright, a line longer
//     than a rectangle is high running past its bottom under a
//     textarea-vertical-align of top, and both its ends under none or
//     justify. A textarea-horizontal-align of center and left puts the lines
//     in the middle and against the left side, a textarea-vertical-align of
//     middle and bottom in the middle and down to the bottom.
func (b *builder) turnShapeText(c *odf.Element, p odf.Props, area *css.Style, text *layout.Node, runsOn bool, room float64) *layout.Node {
	mode := b.shapeMode(c, p)
	if !mode.Vertical() {
		return text
	}
	// align returns the placement the value of property names, the sides start
	// and end bound; start is that of no value.
	align := func(property, first, last string, start, end css.BoxAlign) css.BoxAlign {
		switch p.Get(property) {
		case first:
			return start
		case "center", "middle":
			return css.BoxCenter
		case last:
			return end
		}
		return start
	}
	const down, across = "draw:textarea-vertical-align", "draw:textarea-horizontal-align"
	start, end := css.BoxFlexStart, css.BoxFlexEnd
	switch mode {
	case css.SidewaysLR:
		area.JustifyContent, area.AlignItems = align(across, "left", "right", end, start), align(down, "top", "bottom", start, end)
	case css.SidewaysRL:
		area.JustifyContent, area.AlignItems = align(across, "left", "right", start, end), align(down, "top", "bottom", end, start)
	case css.VerticalRL, css.VerticalLR, css.HorizontalTB:
		area.AlignItems = align(across, "right", "left", end, start)
	}
	st := text.Style
	st.WritingMode = mode
	st.Width, st.MinWidth = css.Dimension{}, css.Dimension{}
	if runsOn {
		b.restyle(text.Children, func(st *css.Style) { st.WhiteSpace = css.Pre })
		switch p.Get(down) {
		case "top", "middle", "bottom":
		default:
			if mode == css.VerticalRL {
				// The lines fill the area, and stand about it once they are
				// longer.
				fill := baseStyle()
				fill.Display, fill.MinHeight = css.Flex, css.Pts(room)
				area.JustifyContent = css.BoxCenter
				return b.node(&layout.Node{Kind: layout.Element, Style: fill, Children: []*layout.Node{text}})
			}
		}
	} else {
		st.MaxHeight = css.Dimension{Kind: css.Percent, Value: 1}
	}
	return text
}

// alongLine places area, the area of the text of the draw:line c with the
// insets pad, along it: as long as the line and without a height, from its
// first point to its second.
func (b *builder) alongLine(c *odf.Element, g frameGeom, area *css.Style, pad [4]float64) {
	at := func(name string) float64 {
		v, _ := odf.Length(c.A(odf.NSSVG, name))
		return v
	}
	x1, y1, x2, y2 := at("x1"), at("y1"), at("x2"), at("y2")
	box := b.lineOf(c, g).box
	area.Position = css.Absolute
	area.Left, area.Top = css.Pts(x1-box.X), css.Pts(y1-box.Y)
	area.Width, area.Height = css.Pts(max(detmath.Hypot(x2-x1, y2-y1)-pad[css.Left]-pad[css.Right], 0)), css.Pts(0)
	// Without a height, the text area is what the padding spans.
	down := -pad[css.Bottom]
	switch g.props.Get("draw:textarea-vertical-align") {
	case "middle":
		down = (pad[css.Top] - pad[css.Bottom]) / 2
	case "bottom":
		down = pad[css.Top]
	}
	area.Transform = []css.TransformFunc{
		{Kind: css.TransformRotate, V: [6]float64{detmath.Atan2(y2-y1, x2-x1)}},
		{Kind: css.TransformTranslate, X: css.Pts(pad[css.Left]), Y: css.Pts(down)},
	}
	area.TransformOrigin = [2]css.Dimension{css.Pts(0), css.Pts(0)}
}

// customGeometry returns the enhanced geometry of a draw:custom-shape (ODF
// 1.3, Part 3, 10.6.1), nil for one the shape engine draws as its box.
func (b *builder) customGeometry(c *odf.Element) *shape.Geometry {
	geom := odf.ParseGeometry(limits.BudgetFrom(b.ctx), c)
	if geom == nil || !shape.Known(geom) {
		return nil
	}
	if err := shape.Check(geom); err != nil {
		b.warn("shape-custom-shape", warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("a custom shape's geometry is drawn in part: %v", err))
	}
	return geom
}

// geometryOf returns the geometry of a drawing shape w by h points (ODF 1.3,
// Part 3, 10.3): a rectangle, an ellipse or its part, a path, a polygon, a
// polyline or a custom shape; nil for any other, and for one whose outline does
// not parse. The engine strokes its outline on the edge of its box, half the
// line outside it, as LibreOffice draws it.
//
// # Corpus evidence
//
//   - probe, odt: on gotenberg/gotenberg:9.4.1 a page-anchored draw:rect
//     of a red 0.75 point line prints the line whole on its four sides,
//     centred on the edge of its box.
//   - litho/odt: tracked-changes-bars-ref draws its change bars as
//     draw:rect of no width, which LibreOffice prints as lines.
func (b *builder) geometryOf(c *odf.Element, w, h float64) *shape.Geometry {
	switch c.Name.Local {
	case "custom-shape":
		return b.customGeometry(c)
	case "rect":
		if g := odf.RoundRect(c, w, h); g != nil {
			return g
		}
		return &shape.Geometry{Preset: "rect"}
	case "ellipse", "circle":
		return odf.Ellipse(c)
	case "path", "polygon", "polyline", "regular-polygon":
		return odf.Outline(limits.BudgetFrom(b.ctx), c)
	}
	return nil
}

// shapeFill is what fills a drawing shape: a paint, nil for none, under the
// lines of a hatch, nil for none, alpha opaque or as opaque as fade.
type shapeFill struct {
	paint *shape.Paint
	hatch *odf.Hatch
	alpha float64
	fade  *shape.Paint
}

// draw returns the fill of the outline p within box.
func (f *shapeFill) draw(ctx context.Context, p shape.Path, box typeset.Rect) []typeset.Fragment {
	var out []typeset.Fragment
	if f.paint != nil {
		out = shape.Fill(p.Ops, box, f.paint.Shaded(p.Mode))
	}
	if f.hatch != nil {
		lines := f.hatch.Lines(writerHatchScale, f.alpha).Draw(ctx, p.Ops, box, typeset.Identity)
		if f.fade != nil {
			lines = shape.Faded(p.Ops, box, *f.fade, lines)
		}
		out = append(out, lines...)
	}
	return out
}

// geometryFill returns the fill (draw:fill and the properties it selects) of a
// shape of the graphic properties p, as opaque as they make it, LibreOffice's
// default blue where the style says none.
//
// # Corpus evidence
//
//   - probe, odt: rectangles, ellipses, custom shapes and paths of a
//     draw:opacity of 30% print their color and their gradient that opaque, and
//     their hatches in lines as far apart as those of a page
//     ([writerHatchScale]), over the draw:fill-color of a solid one.
func (b *builder) geometryFill(p odf.Props) shapeFill {
	alpha, fade := b.fillAlpha(p)
	out := shapeFill{alpha: alpha}
	if fade != nil {
		out.fade = new(b.gradient(fade.Fade(limits.BudgetFrom(b.ctx), typeset.Color{A: 1})))
	}
	switch p.Get("draw:fill") {
	case "none":
		return out
	case "gradient":
		if g := b.draws().Gradients[p.Get("draw:fill-gradient-name")]; g != nil {
			out.paint = new(b.gradient(g.Paint(limits.BudgetFrom(b.ctx), alpha)))
			out.paint.Fade = out.fade
			return out
		}
	case "hatch":
		out.hatch = b.draws().Hatch(p.Get("draw:fill-hatch-name"))
		if p.Get("draw:fill-hatch-solid") != "true" {
			return out
		}
	}
	col := typeset.Color(odf.ShapeFill.CSS())
	if c, ok := odf.ParseColor(p.Get("draw:fill-color")); ok {
		col = typeset.Color(c.CSS())
	}
	if fade != nil {
		out.paint = new(b.gradient(fade.Fade(limits.BudgetFrom(b.ctx), col)))
		return out
	}
	col.A = alpha
	out.paint = &shape.Paint{Kind: shape.PaintSolid, Color: col}
	return out
}

// geometryPicture returns the picture of the geometry geom drawn with fill
// and the stroke (draw:stroke, svg:stroke-color, svg:stroke-width) of g with
// its line ends, LibreOffice's darker blue line where the style says none.
func (b *builder) geometryPicture(geom *shape.Geometry, fill shapeFill, g frameGeom) *layout.Picture {
	line := shape.Line{Width: 0.75, Color: typeset.Color(odf.ShapeStroke.CSS()), Join: typeset.RoundJoin}
	if g.props.Get("draw:stroke") == "none" {
		line.Width = 0
	} else {
		if col, ok := odf.ParseColor(g.props.Get("svg:stroke-color")); ok {
			line.Color = typeset.Color(col.CSS())
		}
		if sw, ok := odf.Length(g.props.Get("svg:stroke-width")); ok && sw > 0 {
			line.Width = sw
		}
		line.Head.Outline = b.draws().LineEnd(b.ctx, g.props, "start", odf.WriterMarkerWidth, b.warn)
		line.Tail.Outline = b.draws().LineEnd(b.ctx, g.props, "end", odf.WriterMarkerWidth, b.warn)
	}
	w, h := math.Max(g.w, 1), math.Max(g.h, 1)
	pic := &layout.Picture{Width: w, Height: h}
	pic.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		// A shape narrower or shorter than a point keeps a point of room
		// in the layout and draws at its own size: a rectangle of no
		// width is the line of its outline.
		r.Width = float64(r.Width * math.Max(g.w, 0) / w)
		r.Height = float64(r.Height * math.Max(g.h, 0) / h)
		var out, strokes []typeset.Fragment
		paths := shape.Paths(ctx, geom, r)
		fill := fill
		if fill.paint != nil {
			fill.paint = new(fill.paint.Placed(ctx, typeset.Identity, paths))
		}
		if fill.fade != nil {
			fill.fade = new(fill.fade.Placed(ctx, typeset.Identity, paths))
		}
		for _, p := range paths {
			if ctx.Err() != nil {
				return nil
			}
			if p.Fill {
				out = append(out, fill.draw(ctx, p, r)...)
			}
			if p.Stroke {
				strokes = append(strokes, shape.Stroke(ctx, p.Ops, line)...)
			}
		}
		return append(out, strokes...)
	}
	return pic
}

// shapeBody builds the drawing of a shape without its text.
func (b *builder) shapeBody(c *odf.Element, g frameGeom) *layout.Node {
	if geom := b.geometryOf(c, g.w, g.h); geom != nil {
		fill := b.geometryFill(g.props)
		if c.Is(odf.NSDraw, "polyline") {
			fill = shapeFill{}
			b.warnShapePaint(g.props, nil)
		} else {
			b.warnShapePaint(g.props, &fill)
		}
		return b.shapeNode(c, b.geometryPicture(geom, fill, g))
	}
	b.warnShapePaint(g.props, nil)
	if c.Is(odf.NSDraw, "line") {
		return b.shapeNode(c, b.lineOf(c, g).picture())
	}
	if c.Is(odf.NSDraw, "measure") {
		m, ok := b.measure(c, g)
		if !ok {
			return nil
		}
		return b.shapeNode(c, measurePicture(m))
	}
	b.warnEach("shape-box", c.Name.Local, warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("the shape %s is drawn as its empty box", warn.Shown(c.Name.Local)))
	st := b.frameBox(g)
	st.Display = css.InlineBlock
	return b.node(&layout.Node{Kind: layout.Element, Style: st})
}

// warnShapePaint reports what the graphic properties p ask of the drawing of a
// shape and its picture leaves out; fill is what the picture fills it with, nil
// for a line and for a shape drawn as its box, which is filled as a frame's is
// ([builder.frameFill]).
func (b *builder) warnShapePaint(p odf.Props, fill *shapeFill) {
	if p.Get("draw:stroke") == "dash" {
		b.warn("shape-dash", warn.ContentUnsupported, warn.Approximated, "a dashed line is drawn solid")
	}
	if p.Get("draw:shadow") == "visible" {
		b.warn("shape-shadow", warn.ContentUnsupported, warn.Omitted, "the shadow of a shape is not drawn")
	}
	switch p.Get("draw:fill") {
	case "gradient", "bitmap":
		if fill != nil && (fill.paint == nil || fill.paint.Kind != shape.PaintGradient) {
			b.warn("shape-fill", warn.ContentUnsupported, warn.Approximated, "a shape's gradient or picture is drawn as a plain color")
		}
	}
}

// shapeNode returns the replaced node drawing a shape's picture.
func (b *builder) shapeNode(c *odf.Element, pic *layout.Picture) *layout.Node {
	st := baseStyle()
	st.Display = css.Inline
	st.Width, st.Height = css.Pts(pic.Width), css.Pts(pic.Height)
	if c.A(odf.NSDraw, "transform") != "" {
		b.warn("shape-transform", warn.ContentUnsupported, warn.Approximated, "a shape's draw:transform is not applied")
	}
	return b.node(&layout.Node{Kind: layout.Replaced, Style: st, Picture: pic, Role: "Figure"})
}
