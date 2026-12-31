package svg

import (
	"bytes"
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/internal/xmldom"
)

// Errors [Parse] and [FromNode] return.
var (
	// ErrNotSVG reports a source without an svg root element.
	ErrNotSVG = errors.New("svg: no svg root element")
)

// Picture is a picture an image element draws: a raster one, or a drawing.
type Picture struct {
	// Source is a raster picture, nil for a drawing.
	Source *typeset.ImageSource
	// Draw paints a drawing in r, in points, Source being nil.
	Draw func(ctx context.Context, r typeset.Rect) []typeset.Fragment
	// Viewport reports a drawing that fits itself in the rectangle it is
	// drawn in and cuts what falls outside, as [Document.Draw] does.
	Viewport bool
	// Width and Height are the size it takes when nothing else sizes it, in
	// CSS pixels.
	Width, Height float64
	// NoWidth and NoHeight report a drawing without a width or a height of
	// its own, and NoRatio one without a ratio (CSS Images 3, 4.1).
	NoWidth, NoHeight, NoRatio bool
}

// Context is what an SVG drawing inherits from the document that embeds
// it: the root element's inherited properties start from these values
// instead of the initial ones (SVG 1.1, 6.15).
type Context struct {
	// Color is the value of color, what currentColor paints. The zero
	// value means black.
	Color typeset.Color
	// Families is the font-family list, empty for the default sans-serif.
	Families []string
	// FontSize is the font size in CSS pixels, 16 when zero, and FontSizing
	// what it was derived from.
	FontSize   float64
	FontSizing css.FontSizing
	// Weight is the font weight, 400 when zero.
	Weight int
	// Italic asks for an italic face.
	Italic bool
	// Lang is the BCP 47 language of the text, "" for unknown.
	Lang string
	// Hidden reports a visibility other than visible, and RTL a direction of
	// rtl.
	Hidden, RTL bool
	// LetterSpacing and WordSpacing are the properties of these names. The
	// zero value adds nothing.
	LetterSpacing, WordSpacing css.Dimension
	// WritingMode and TextOrientation are the properties of these names.
	WritingMode     css.WritingMode
	TextOrientation css.TextOrientation
}

// Options parametrises [Parse] and [FromNode].
type Options struct {
	// Fonts shapes the text elements; nil leaves text out with a warning.
	Fonts *text.Fonts
	// Animation is the moment the animations of the drawing are taken at, those
	// of an inline drawing aside: [Animate] and the styles of its page take them.
	Animation css.AnimationTime
	// Fallback is the font fallback rule the text follows, fontconfig's
	// by default. Under [text.FallbackChromium] a generic family also
	// resolves in the language of the text ([text.BrowserFamilies]), as
	// Chromium draws it.
	Fallback text.Fallback
	// Image loads the picture an image element names by its href,
	// as written in the document: the caller resolves it against the
	// document's URL. nil leaves every image element out with a warning.
	// It is called at most once per distinct href, while parsing, or while
	// drawing for an element that shows at another size alone.
	Image func(ctx context.Context, href string) (*Picture, error)
	// ViewportAsDrawn reports a drawing whose media queries and viewport
	// units see the size [Document.Draw] places it at, as a browser shows an
	// image, instead of its own size. A drawing with a Page sees the page's.
	//
	// # Corpus evidence
	//
	//   - probe, odt: LibreOffice 26.8 draws an SVG picture whose media
	//     queries ask for its width, height and orientation, and one of
	//     lengths in vw, the same at five sizes: office documents leave it
	//     unset.
	ViewportAsDrawn bool
	// Use returns the document a use element names by its href, which
	// [ParseUsed] read, and the id of the element there, "" for its root: a
	// nil document is the drawing's own. It returns the same document for the
	// same file each time. nil leaves such a use element out with a warning.
	Use func(ctx context.Context, href string) (d *Document, id string, err error)
	// Context is the inherited state of the embedding document.
	Context Context
	// Page is the document an inline SVG sits in, which gives it its
	// context too. nil makes the drawing a document of its own, styled by
	// its own style elements.
	Page *Page
	// Logger receives diagnostics, nil for none.
	Logger *slog.Logger
	// Foreign lays out the content of the foreignObject element n in a
	// box of w by h points (SVG 2, 5.9): it returns the fragments that
	// paint it in points, the origin at the box's top left, nil for
	// nothing, their groups nested as deep as they are. The drawing places them
	// under the element's transform and clips them to the box unless the
	// element's overflow is visible. It is called while drawing, from
	// any goroutine, with the context of the drawing. nil leaves every
	// foreignObject out with a warning, and a switch then chooses the
	// element after it.
	// Its links are regions in the same points, their URI resolved, a
	// link to a fragment written "#name"; the drawing keeps them under the
	// same transform and clip when Link is set, and drops them otherwise.
	Foreign func(ctx context.Context, n *html.Node, w, h float64) ([]typeset.Fragment, []typeset.Link)
	// Link resolves the href of an a element as the document that shows
	// the drawing resolves its links, "" for none: the a element then
	// covers the bounding box of what it draws with a link to that target
	// ([Document.Links]). nil keeps no link: an a element draws as a
	// group.
	Link func(href string) string
}

// Size is the natural size of a drawing (CSS Images 3, 4.1), from the
// width, height and viewBox of its root element (SVG 2, 8.2).
type Size struct {
	// Width and Height are the natural width and height in points, valid
	// when HasWidth and HasHeight are set. A percentage or a missing
	// attribute gives none.
	Width, Height       float64
	HasWidth, HasHeight bool
	// Ratio is the natural aspect ratio, width over height, from the
	// viewBox or from both dimensions; 0 for none.
	Ratio float64
}

// Document is a parsed SVG drawing, ready to be drawn at any size. It is
// safe for concurrent use.
type Document struct {
	root *html.Node
	opts Options
	// mem is the budget of the conversion that parsed the drawing, nil for
	// none: it is charged what the drawing holds.
	mem *limits.Budget
	ids map[string]*html.Node
	// page is [Options.Page], or the drawing's own.
	page *Page
	size Size
	// viewBox is the root's viewBox, ok false for none.
	viewBox viewBox
	par     aspect
	// rootStyle is the root's style: its transform applies in the viewport
	// after the viewBox mapping (SVG 2, 8.5), and its background colour
	// paints it. disabled marks a root that draws nothing.
	rootStyle *style
	disabled  bool
	// drawn is set once the drawing was drawn at its default size, or needs no
	// such drawing.
	drawn bool
	// sizing styles the drawing for the size it is drawn at, nil where that
	// changes nothing, and resized reports a drawing it styled.
	sizing  *sizing
	resized bool
	// held is what the budget holds for the styles of the drawing.
	held atomic.Int64

	*record
	cache map[[2]float64]rendering
}

// record is what the drawings of one source styled for different sizes share:
// the images loaded and the warnings met. Its mutex guards the cache of each
// of them too.
type record struct {
	mu     sync.Mutex
	images map[string]*Picture
	// filters holds what each filter element named says ([Document.filterDef]).
	filters map[*html.Node]*filterDef
	warns   []typeset.Warning
	warned  map[string]bool
}

// Parse parses a standalone SVG document. The text is read with the HTML
// parser's foreign content rules (HTML Standard, 13.2.6.5), which keep SVG
// element and attribute names in their case, honour self-closing tags and
// CDATA sections, and put xlink:href in the xlink namespace. An XML
// declaration is skipped. The entities an internal DTD subset declares
// are expanded first, as a browser reads the file as XML (see
// [expandEntities]); external entities are never fetched, and other
// references are read as HTML reads them. An undeclared reference, an
// HTML-only name and a subset that is not well-formed XML, which a
// browser refuses the file for, are drawn as HTML reads them: the drawing
// serves the reader better than nothing, and none of them expands.
//
// Parse charges the conversion's memory budget on ctx what the drawing's
// tree holds for as long as the Document lives ([treeCost]), before it
// builds the tree, and what its entities expand to while it does. It
// returns [ErrEntityNesting] for entity references that nest past what a
// browser expands or in a loop, [ErrNotSVG] when no svg element is found,
// the budget's error, and ctx's error.
func Parse(ctx context.Context, data []byte, opts Options) (*Document, error) {
	return parseFile(ctx, data, opts, nil)
}

// parseFile is [Parse], or [ParseUsed] for the page by.
func parseFile(ctx context.Context, data []byte, opts Options, by *Page) (*Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mem := limits.BudgetFrom(ctx)
	data, held, err := expandEntities(ctx, decodeXML(data))
	if err != nil {
		return nil, err
	}
	defer mem.Release(held)
	data = unprefixSVG(data)
	if err := mem.Charge(treeCost(data), "the SVG tree"); err != nil {
		return nil, err
	}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		// A bytes.Reader never fails: the parser refuses elements nested
		// deeper than 512.
		if doc, err = parseDeep(ctx, data); err != nil {
			return nil, fmt.Errorf("parsing the SVG: %w", err)
		}
	}
	root := findSVG(doc, 0)
	if root == nil {
		return nil, ErrNotSVG
	}
	Animate(ctx, doc, opts.Animation, mem)
	d, err := newDocument(ctx, root, opts, asImage, by)
	if err != nil {
		return nil, err
	}
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		// The HTML parser reads a processing instruction as a comment
		// (HTML Standard, 13.2.5.6).
		if c.Type == html.CommentNode && strings.HasPrefix(c.Data, "?xml-stylesheet") {
			if m := pseudoHref.FindStringSubmatch(c.Data); m != nil && namesOutside(m[1]+m[2]) {
				d.warn(warn.ContentUnsupported, warn.Omitted, "an xml-stylesheet instruction of an SVG drawing was left out: the style sheet it names is not loaded")
			}
		}
	}
	return d, nil
}

// parseDeep parses data as XML into the tree the HTML parser would build of
// it, but for its bound of 512 nested elements:
// [models.Limits.MaxConvertDepth] is the only one.
func parseDeep(ctx context.Context, data []byte) (*html.Node, error) {
	budget := limits.BudgetFrom(ctx)
	limit := budget.Limits().MaxConvertDepth
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // decodeXML decoded it
	doc := &html.Node{Type: html.DocumentNode}
	for cur, depth := doc, 0; ; {
		tok, err := d.Token()
		// io.EOF alone ends the document: a failed read may wrap it.
		if err == io.EOF {
			return doc, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth++; depth > limit {
				return nil, budget.Refuse(limits.TooDeep(limit))
			}
			n := xmldom.Element(t, cur)
			cur.AppendChild(n)
			cur = n
		case xml.EndElement:
			cur, depth = cur.Parent, depth-1
		case xml.CharData:
			if cur != doc {
				cur.AppendChild(&html.Node{Type: html.TextNode, Data: string(t)})
			}
		case xml.ProcInst:
			cur.AppendChild(&html.Node{Type: html.CommentNode, Data: "?" + t.Target + " " + string(t.Inst)})
		}
	}
}

// pseudoHref matches the href pseudo-attribute of an xml-stylesheet
// processing instruction (Associating Style Sheets with XML documents
// 1.0, 3).
var pseudoHref = regexp.MustCompile(`\shref\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// decodeXML returns data in UTF-8: as it is, unless its XML declaration
// names another encoding the WHATWG Encoding Standard knows (XML 1.0,
// 4.3.3), which decodes it. A byte order mark decides first, that of UTF-16,
// which every file in it opens with, among them. A declaration
// that reads as ASCII is not in UTF-16, whatever it says: programs that
// write XML into a string of theirs name UTF-16, and save it in UTF-8.
//
// # Corpus evidence
//
//   - probe, svg: Chromium 156 draws a file in UTF-8 whose declaration names
//     UTF-16.
func decodeXML(data []byte) []byte {
	if bytes.HasPrefix(data, []byte("\xff\xfe")) || bytes.HasPrefix(data, []byte("\xfe\xff")) {
		if out, err := unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM).NewDecoder().Bytes(data); err == nil {
			return out
		}
	}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || !bytes.HasPrefix(data, []byte("<?xml")) {
		return data
	}
	before, _, ok := bytes.Cut(data, []byte("?>"))
	if !ok {
		return data
	}
	m := xmlEncoding.FindSubmatch(before)
	if m == nil {
		return data
	}
	enc, name := charset.Lookup(string(m[1]))
	if enc == nil || name == "utf-8" || strings.HasPrefix(name, "utf-16") {
		return data
	}
	out, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		// A decoder replaces what it cannot map; it fails on nothing.
		return data
	}
	return out
}

// xmlEncoding matches the encoding declaration of an XML declaration.
var xmlEncoding = regexp.MustCompile(`encoding\s*=\s*["']([A-Za-z0-9._:-]+)["']`)

// svgPrefixDecl matches a namespace declaration binding a prefix to the
// SVG namespace (Namespaces in XML 1.0, 3).
var svgPrefixDecl = regexp.MustCompile(`xmlns:([A-Za-z_][A-Za-z0-9._-]*)\s*=\s*["']http://www\.w3\.org/2000/svg["']`)

// unprefixSVG returns data with the tags of the SVG elements written with
// a namespace prefix, such as svg:rect under xmlns:svg, written without
// it: the HTML parser reads a prefixed name as an unknown HTML element,
// where an XML parser reads the SVG element the prefix names (Namespaces
// in XML 1.0, 4). A document that declares no such prefix is returned as
// it is. Only the first declared prefix is honoured, as real documents
// declare one.
func unprefixSVG(data []byte) []byte {
	m := svgPrefixDecl.FindSubmatch(data)
	if m == nil {
		return data
	}
	p := m[1]
	out := bytes.ReplaceAll(data, append([]byte("</"), append(p, ':')...), []byte("</"))
	return bytes.ReplaceAll(out, append([]byte("<"), append(p, ':')...), []byte("<"))
}

// FromNode builds a drawing from an svg element of an already parsed
// HTML document: inline SVG (HTML Standard, 4.8.16). The tree is read,
// never modified, and must not change while the Document is used.
// Selectors match through the HTML ancestors too.
func FromNode(ctx context.Context, n *html.Node, opts Options) (*Document, error) {
	return fromNode(ctx, n, opts, asPlaced)
}

// Definitions returns the drawing of the svg element n as [FromNode] does,
// for the elements it defines alone, which an HTML document names by url()
// ([Document.Filter], [Document.MaskContent] and the like): the drawing is not
// drawn itself, so an element inside n can name what n defines.
func Definitions(ctx context.Context, n *html.Node, opts Options) (*Document, error) {
	return fromNode(ctx, n, opts, asDefinitions)
}

func fromNode(ctx context.Context, n *html.Node, opts Options, use documentUse) (*Document, error) {
	if n == nil || n.Type != html.ElementNode || n.Namespace != "svg" || n.Data != "svg" {
		return nil, ErrNotSVG
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return newDocument(ctx, n, opts, use, nil)
}

// documentUse is what a [Document] is made for.
type documentUse uint8

const (
	// asPlaced is an svg element where it stands.
	asPlaced documentUse = iota
	// asImage is an SVG file shown as an image.
	asImage
	// asDefinitions is an svg element for what it defines ([Definitions]).
	asDefinitions
)

// findSVG returns the first svg element of the SVG namespace in n's
// subtree, in document order.
func findSVG(n *html.Node, depth int) *html.Node {
	if depth > maxDepth {
		return nil
	}
	if n.Type == html.ElementNode && n.Namespace == "svg" && n.Data == "svg" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if r := findSVG(c, depth+1); r != nil {
			return r
		}
	}
	return nil
}

// newDocument indexes the drawing under root and draws it once at its
// default size, which loads its images and records its warnings. An image
// without a viewBox but with a natural width and height stretches its
// content over its viewport as if its viewBox were 0 0 width height with
// preserveAspectRatio none, as Chromium draws such an SVG image at another
// size; inline SVG keeps its user units, its viewport growing around them.
// A document whose elements the drawings of the page by use is not drawn
// itself ([ParseUsed]), nor is one made for its definitions.
func newDocument(ctx context.Context, root *html.Node, opts Options, use documentUse, by *Page) (*Document, error) {
	d := &Document{
		root: root, opts: opts, mem: limits.BudgetFrom(ctx), ids: map[string]*html.Node{}, page: opts.Page,
		cache: map[[2]float64]rendering{}, record: &record{images: map[string]*Picture{}, warned: map[string]bool{}},
	}
	var sheets []sheetText
	limit := d.mem.Limits().MaxConvertDepth
	tooDeep := false
	// walk indexes the descendants of n, the element depth levels deep.
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode || c.Namespace != "svg" {
				continue
			}
			if tooDeep = tooDeep || depth >= limit; tooDeep {
				return
			}
			if id := attrOf(c, "id"); id != "" {
				if _, ok := d.ids[id]; !ok {
					d.ids[id] = c
				}
			}
			if c.Data == "style" {
				if t := strings.ToLower(strings.TrimSpace(attrOf(c, "type"))); t == "" || t == "text/css" {
					sheets = append(sheets, sheetText{text: styleText(c), media: attrOf(c, "media")})
				}
				continue
			}
			walk(c, depth+1)
		}
	}
	if id := attrOf(root, "id"); id != "" {
		d.ids[id] = root
	}
	walk(root, 1)
	if tooDeep {
		return nil, d.mem.Refuse(limits.TooDeep(limit))
	}
	d.size, d.viewBox, d.par, d.disabled = rootGeometry(root)
	if by != nil {
		return d, d.usedBy(ctx, by, sheets)
	}
	if d.page == nil {
		var parsed []css.Sheet
		var err error
		vw, vh := viewportSize(d.defaultViewport())
		if d.page, parsed, err = d.ownPage(ctx, sheets, vw, vh); err != nil {
			return nil, err
		}
		if opts.ViewportAsDrawn {
			d.sizing = d.newSizing(parsed, sheets)
		}
	}
	d.rootStyle = d.styleOf(ctx, root)
	if opts.Page == nil {
		d.page.Units.RootFontSize = d.rootStyle.fontSize
		if d.rootStyle.backgroundImage {
			d.warn(warn.CSSUnsupported, warn.Omitted, "the background image of an SVG file is not drawn")
		}
	}
	if s := d.size; use == asImage && !d.viewBox.ok && s.HasWidth && s.HasHeight && s.Width > 0 && s.Height > 0 {
		d.viewBox = viewBox{w: s.Width / ptPerPx, h: s.Height / ptPerPx, ok: true}
		d.par = aspect{none: true}
	}
	if use != asDefinitions {
		w, h := d.defaultViewport()
		if _, err := d.render(ctx, w, h); err != nil {
			return nil, err
		}
	}
	d.drawn = true
	return d, nil
}

// Size returns the drawing's natural size.
func (d *Document) Size() Size { return d.size }

// ViewBox returns the width and height of the root's view box in CSS
// pixels, false for a root without one.
func (d *Document) ViewBox() (w, h float64, ok bool) {
	return d.viewBox.w, d.viewBox.h, d.viewBox.ok
}

// maxDescription bounds the characters of a title or a description read.
// Anti-DoS guard, not spec-mandated: a description is read by people, a
// few hundred characters.
const maxDescription = 4096

// Title returns the title of the drawing, the root's title child (SVG 2,
// 5.9), its white space collapsed, "" for none.
func (d *Document) Title() string { return childText(d.root, "title", maxDescription) }

// Description returns the description of the drawing, the root's desc
// child (SVG 2, 5.9), its white space collapsed, "" for none.
func (d *Document) Description() string { return childText(d.root, "desc", maxDescription) }

// Warnings returns what the drawing holds that is not drawn as the source
// means it, in the order met. The slice is a copy.
func (d *Document) Warnings() []typeset.Warning {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]typeset.Warning(nil), d.warns...)
}

// defaultViewport returns the viewport, in CSS pixels, the drawing takes
// when nothing sizes it: its natural size, the missing dimension from the
// ratio, else 300 by 150 (CSS Images 3, 4.3, the default object size).
func (d *Document) defaultViewport() (float64, float64) {
	s := d.size
	w, h := 300.0, 150.0
	switch {
	case s.HasWidth && s.HasHeight:
		w, h = s.Width/ptPerPx, s.Height/ptPerPx
	case s.HasWidth:
		w = s.Width / ptPerPx
		if s.Ratio > 0 {
			h = w / s.Ratio
		}
	case s.HasHeight:
		h = s.Height / ptPerPx
		if s.Ratio > 0 {
			w = h * s.Ratio
		}
	case s.Ratio > 0:
		h = w / s.Ratio
	}
	return w, h
}

// ptPerPx is the size of a CSS pixel in points (CSS Values 3, 6.2).
const ptPerPx = 0.75

// Draw returns the drawing placed in the viewport r, in the caller's
// coordinates in points: the root's viewBox maps onto r as its
// preserveAspectRatio asks (SVG 1.1, 7.8), and what falls outside r is
// clipped. With [Options.ViewportAsDrawn] the drawing is styled for the size
// of r. The result is one group whose nesting is at most [MaxGroupDepth]. The
// fragments may be shared between calls: the caller copies one before changing
// it. An empty viewport, or one whose content cannot be drawn, yields nil.
func (d *Document) Draw(ctx context.Context, r typeset.Rect) []typeset.Fragment {
	d, done := d.sizedFor(ctx, r.Width/ptPerPx, r.Height/ptPerPx)
	defer done()
	rd, m, w, h, ok := d.placed(ctx, r)
	if !ok || len(rd.content) == 0 && d.rootStyle.background.A <= 0 {
		return nil
	}
	// The clip and the background are in the group's coordinates, the
	// root's user space: the viewport maps back through the inverse.
	inv, ok := invert(m)
	if !ok {
		return nil
	}
	content := rd.content
	clip := typeset.MapOps(typeset.RectOps(typeset.Rect{X: 0, Y: 0, Width: w, Height: h}), inv)
	if bg := d.rootStyle.background; bg.A > 0 {
		content = append([]typeset.Fragment{&typeset.Path{Ops: clip, Fill: &typeset.Fill{Color: bg}}}, content...)
	}
	return []typeset.Fragment{&typeset.Group{
		Transform: m.Then(scale(ptPerPx, ptPerPx).Then(typeset.Translate(r.X, r.Y))),
		Clip:      &typeset.Path{Ops: clip, Fill: &typeset.Fill{}},
		Opacity:   1,
		Content:   content,
	}}
}

// Links returns the links of the drawing placed in the viewport r as
// [Document.Draw] places it, in the same coordinates: one for each a
// element whose href [Options.Link] resolves, over the bounding box of
// what it draws, and one for each link of a foreign object's content,
// over its region, each through the transforms around it and cut to r.
// A region under a rotation or a skew is the box around its turned
// corners. Nothing is kept without [Options.Link], nor inside markers,
// patterns and masks. A link's Parent is nil.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 writes a link for an a element around a
//     rectangle, a circle, a text and a rotated square, each over the
//     box of what it draws (the rotated square's 45 degrees give a box
//     1.41 times its side), and for links inside foreign objects under
//     translate, scale and rotate, over the box of their turned corners;
//     a link a foreign object's hidden overflow cuts away gets none.
func (d *Document) Links(ctx context.Context, r typeset.Rect) []typeset.Link {
	if d.opts.Link == nil {
		return nil
	}
	d, done := d.sizedFor(ctx, r.Width/ptPerPx, r.Height/ptPerPx)
	defer done()
	rd, m, w, h, ok := d.placed(ctx, r)
	if !ok || len(rd.links) == 0 || !numeric.Positive(w) || !numeric.Positive(h) {
		return nil
	}
	return placeLinks(rd.links, m.Then(scale(ptPerPx, ptPerPx).Then(typeset.Translate(r.X, r.Y))), r)
}

// placed returns the rendering of the drawing for the viewport r, the
// transform from the root's user space to the viewport's CSS pixels, and
// the viewport's size in CSS pixels; false when r is empty or the drawing
// draws nothing there.
func (d *Document) placed(ctx context.Context, r typeset.Rect) (rendering, typeset.Matrix, float64, float64, bool) {
	if d.disabled || !numeric.PositiveFinite(r.Width) || !numeric.PositiveFinite(r.Height) || !numeric.Finite(r.X) || !numeric.Finite(r.Y) {
		return rendering{}, identity, 0, 0, false
	}
	w, h := r.Width/ptPerPx, r.Height/ptPerPx
	rd, err := d.render(ctx, w, h)
	if err != nil {
		return rendering{}, identity, 0, 0, false
	}
	// The root's transform turns about the centre of its viewport, the
	// initial transform-origin of an element with a CSS layout box (CSS
	// Transforms 1, 6).
	m := identity
	if d.rootStyle.transforms != nil {
		m = d.place(d.rootStyle, bbox{x1: w, y1: h}, 0.5)
	}
	if d.viewBox.ok {
		vbm, ok := viewBoxTransform(d.viewBox, d.par, w, h)
		if !ok {
			return rendering{}, identity, 0, 0, false
		}
		m = vbm.Then(m)
	}
	return rd, m, w, h, true
}

// MaxGroupDepth is the deepest group nesting [Document.Draw] returns, its
// outer group included and the content of [Options.Foreign] and [Picture.Draw]
// aside: a caller nesting the drawing under its own groups keeps the total
// within the typeset model's bound.
const MaxGroupDepth = maxGroupNesting + 2

// rendering is what the drawing draws for one viewport size, in user
// units: its content and the regions of its links.
type rendering struct {
	content []typeset.Fragment
	links   []*region
}

// render returns the drawing's rendering for a viewport of w by h CSS
// pixels, in user units, from the cache when the content does not depend
// on the viewport's size.
func (d *Document) render(ctx context.Context, w, h float64) (rendering, error) {
	key, shared := [2]float64{w, h}, [2]float64{-1, -1}
	vb := d.viewBox
	d.mu.Lock()
	c, ok := d.cache[key]
	if !ok && vb.ok {
		c, ok = d.cache[shared]
	}
	d.mu.Unlock()
	if ok {
		return c, nil
	}
	vw, vh := w, h
	host := identity
	if vb.ok {
		vw, vh = vb.w, vb.h
		if m, ok := viewBoxTransform(vb, d.par, w, h); ok {
			host = m
		}
	}
	r := newRenderer(ctx, d, vw, vh, host)
	r.view, r.draft = typeset.Rect{Width: w, Height: h}, !d.drawn
	defer r.end()
	rd := rendering{content: r.root(), links: r.links}
	if err := cmp.Or(r.err, ctx.Err()); err != nil {
		return rendering{}, err
	}
	if r.unfiltered {
		r.discard()
		return rd, nil
	}
	if vb.ok && !r.hostUsed {
		// The user space does not depend on the viewport's size, and no
		// stroke was drawn in the viewport's own pixels.
		key = shared
	}
	d.mu.Lock()
	if len(d.cache) < maxDrawCache {
		d.cache[key] = rd
	}
	d.mu.Unlock()
	return rd, nil
}

// warn records a warning once per effect and message.
func (d *Document) warn(code warn.Code, effect warn.Effect, msg string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	k := effect.String() + "\x00" + msg
	if d.warned[k] || len(d.warns) >= maxWarnings && code != warn.LimitReached {
		return
	}
	d.warned[k] = true
	d.warns = append(d.warns, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// attrOf returns the value of n's attribute key with no namespace.
func attrOf(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

// attrOK returns the value of n's attribute key with no namespace and
// whether it is present: the one an animation gives it, which comes after its
// own ([Animate]), if any.
func attrOK(n *html.Node, key string) (string, bool) {
	for i := range slices.Backward(n.Attr) {
		if a := &n.Attr[i]; a.Key == key && (a.Namespace == "" || a.Namespace == css.SVGAnimatedSpace) {
			return a.Val, true
		}
	}
	return "", false
}

// href returns n's reference: href, or xlink:href when href is absent
// (SVG 2, 16.1.5).
func href(n *html.Node) string {
	if v, ok := attrOK(n, "href"); ok {
		return v
	}
	for _, a := range n.Attr {
		if a.Namespace == "xlink" && a.Key == "href" {
			return a.Val
		}
	}
	return ""
}
