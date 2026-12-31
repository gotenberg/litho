package svg

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Page is the document the drawings of [FromNode] sit in: what styles them,
// and where their references lead. One Page serves every drawing of a
// document, and is safe for concurrent use.
type Page struct {
	// Styles cascades the document's style sheets.
	Styles *css.SVGStyles
	// Element returns the first element of the document whose id is id, nil
	// for none, for a drawing whose svg element is from. known is false
	// where the drawing resolves its references alone, in a shadow tree.
	Element func(from *html.Node, id string) (n *html.Node, known bool)
	// Context returns what the drawing of an svg element of the document
	// inherits.
	Context func(svg *html.Node) Context
	// Hidden reports an element display: none hides, itself or an ancestor.
	Hidden func(n *html.Node) bool
	// Units is what the font-relative and viewport units resolve against,
	// its FontSize aside.
	Units css.Units

	// whole is the page that counts what the drawings of this one visit, nil
	// for itself: a drawing styled for another size has a page of its own, as
	// a document that use elements name.
	whole *Page

	mu sync.Mutex
	// visited counts the elements the drawings visited, and paid is how
	// many the source pays for ([Page.visit]), 0 until it is asked for.
	visited, paid int64
	styles        map[*html.Node]*style
	// recent holds the values the elements met last share ([Page.shared]),
	// and around what the last drawings inherit.
	recent [recentValues]sharedValues
	around [recentInherited]inherited
}

// ownPage returns the page of a drawing that is a document of its own, styled
// by the style sheets texts alone in a viewport of w by h CSS pixels, and the
// sheets parsed.
func (d *Document) ownPage(ctx context.Context, texts []sheetText, w, h float64) (*Page, []css.Sheet, error) {
	var parsed []css.Sheet
	for _, s := range texts {
		src := s.text
		if s.media != "" {
			src = "@media " + s.media + "{" + src + "}"
		}
		sheet, err := css.Parse(ctx, []byte(src), css.ParseOptions{SVG: true, Fetch: func(context.Context, string) ([]byte, string, error) {
			d.warn(warn.ContentUnsupported, warn.Omitted, "an @import rule of an SVG drawing was left out: the style sheet it names is not loaded")
			return nil, "", nil
		}})
		if err != nil {
			return nil, nil, err
		}
		parsed = append(parsed, css.Sheet{Sheet: sheet, Origin: css.Author})
	}
	return &Page{Styles: d.stylesOn(mediaOf(w, h), parsed), Units: css.Units{RootFontSize: 16, ViewportWidth: w, ViewportHeight: h}}, parsed, nil
}

// stylesOn returns the styles sheets give the drawing on the medium m.
func (d *Document) stylesOn(m css.Media, sheets []css.Sheet) *css.SVGStyles {
	r := css.NewResolver(m, sheets)
	if len(r.FontFaces()) > 0 {
		d.warn(warn.ContentUnsupported, warn.Approximated, "an @font-face rule of an SVG drawing was left out: the font it names is not loaded")
	}
	return r.SVGStyles(d.mem, css.ComputeOptions{}, nil)
}

// sheetText is the text of a style element and its media attribute.
type sheetText struct{ text, media string }

// styleText returns the text of a style element: its text and CDATA
// children joined.
func styleText(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

// byID returns the SVG element of id a reference of the drawing names, nil for
// none: the document's first element of that id, in another drawing or not.
func (d *Document) byID(id string) *html.Node {
	if d.page.Element != nil {
		if n, known := d.page.Element(d.root, id); known {
			if n == nil || n.Namespace != "svg" {
				return nil
			}
			return n
		}
	}
	return d.ids[id]
}

// server returns the element of id a paint, a clip-path, a mask or a marker
// names. One in another drawing that is not displayed gives nothing.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 paints a gradient and a pattern of an svg of
//     display: none, or inside a div of display: none, as their fallback,
//     drops the clip path, the mask and the marker, and draws the filter,
//     the textPath and the use that name an element there; those of an svg
//     of no size all apply. A gradient named by the id of a div before it,
//     or of a gradient of display: none before it, paints nothing.
func (d *Document) server(id string) *html.Node {
	n := d.byID(id)
	if n == nil || d.page.Hidden == nil {
		return n
	}
	top := outermost(n)
	if top != d.root && d.page.Hidden(top) {
		return nil
	}
	return n
}

// outermost returns the svg element of the drawing the SVG element n is in.
func outermost(n *html.Node) *html.Node {
	for n.Parent != nil && n.Parent.Type == html.ElementNode && n.Parent.Namespace == "svg" {
		n = n.Parent
	}
	return n
}

// boxProperties are the properties of an svg element of an HTML document
// that apply to its box: its own style, and the layout, have them.
var boxProperties = map[string]bool{
	"all": true, "color": true, "background": true, "background-color": true, "background-image": true, "opacity": true, "visibility": true, "display": true,
	"clip-path": true, "mask": true, "mix-blend-mode": true, "isolation": true, "filter": true, "overflow": true,
	"font": true, "font-family": true, "font-size": true, "font-weight": true, "font-style": true,
	"transform": true, "transform-origin": true, "transform-box": true, "translate": true, "rotate": true, "scale": true,
}

// ownDeclarations returns the declarations an svg element of an HTML document
// applies inside its drawing: those of its box are left out, with the
// presentation attributes they override.
func ownDeclarations(list []css.SVGDeclaration) []css.SVGDeclaration {
	set := map[string]bool{}
	for _, dc := range list {
		if boxProperties[dc.Property] && !dc.Attribute {
			set[dc.Property] = true
		}
	}
	if len(set) == 0 {
		return list
	}
	var out []css.SVGDeclaration
	for _, dc := range list {
		if !set[dc.Property] && (!set["all"] || !dc.Attribute) {
			out = append(out, dc)
		}
	}
	return out
}

// computeStyle returns the computed style of the element n whose parent in
// the rendering tree has the computed style parent: for an element a use
// instantiates, the use element (SVG 2, 5.6), whose custom properties it
// takes too, and the selectors match it and what it holds as a tree of their
// own.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 gives a rect of a used g the fill of .g rect
//     and g > rect, and not those of defs rect, svg rect, body rect or .o rect,
//     o being around the g. The used element is the first and the last child,
//     whatever stands beside it, matches no + and no ~, and is no :root. A use
//     inside a used tree draws a tree of its own in turn, and a selector that
//     names a use reaches nothing it draws.
//
// held is what the budget holds for them, which the caller
// releases.
func (d *Document) computeStyle(ctx context.Context, n *html.Node, parent *style) (st *style, held int64) {
	var vars *css.SVGVars
	top := parent.top
	if parent.node != nil && d.page.Styles.Parent(n) != parent.node {
		top = n
	}
	if up := parent.vars; parent.node != nil && top != nil {
		if up == nil {
			up = d.page.Styles.Vars(parent.node)
		}
		vars = d.page.Styles.Under(n, top, up)
	}
	return d.styled(ctx, n, top, parent, vars, false)
}

// declarationBuffers hold the declarations of the elements being styled, 16
// at the most without another allocation: most have fewer.
var declarationBuffers = sync.Pool{New: func() any {
	b := make([]css.SVGDeclaration, 16)
	return &b
}}

// styled returns the style of n inheriting from parent, with the custom
// properties vars, nil for those of the document. top is the element a use
// element draws that n is, or is under, nil for none. root reports the svg
// element of a drawing of an HTML document.
func (d *Document) styled(ctx context.Context, n, top *html.Node, parent *style, vars *css.SVGVars, root bool) (*style, int64) {
	buf := declarationBuffers.Get().(*[]css.SVGDeclaration) //nolint:forcetypeassert,errcheck // the pool holds nothing else
	defer func() {
		clear(*buf)
		declarationBuffers.Put(buf)
	}()
	res := d.page.Styles.Declarations(ctx, n, top, vars, (*buf)[:0])
	list := res.Declarations
	if root {
		list = ownDeclarations(list)
	}
	st := &style{node: n, top: top, vars: vars}
	if res.Geometry {
		st.geometry = slices.DeleteFunc(slices.Clone(list), func(dc css.SVGDeclaration) bool { return !dc.Geometry && dc.Property != "all" })
	}
	key := d.page.shared(n, parent.values, list)
	st.values = key.values
	shared, plain := st.values != nil, true
	if !shared {
		st.values = parent.inherit()
		st.units = &d.page.Units
		if lang, ok := langAttr(n); ok {
			st.lang = lang
		}
	}
	warned := func(code warn.Code, effect warn.Effect, msg string) {
		plain = false
		d.warn(code, effect, msg)
	}
	for _, dc := range list {
		if shared && !ofElement(dc) {
			continue
		}
		if len(dc.Value) > chargeStep {
			// A list the style keeps, as a dash array's.
			d.hold(int64(len(dc.Value)) * lengthCost)
		}
		switch {
		case dc.Property == "font":
			warned(warn.CSSUnsupported, warn.Approximated, "the font shorthand is not read on an SVG element: its longhands are")
		case textProperties[dc.Property]:
			if textElements[n.Data] && !css.WideKeyword(dc.Value) && !plainText[strings.ToLower(strings.TrimSpace(dc.Value))] {
				warned(warn.CSSUnsupported, warn.Approximated, fmt.Sprintf("property %q is not drawn on an SVG element", dc.Property))
			}
		case st.apply(dc, parent):
		case dc.Substituted:
			warned(warn.CSSInvalid, warn.Approximated, fmt.Sprintf("a var() value for %q is invalid after substitution; the property computes as unset", dc.Property))
			st.apply(css.SVGDeclaration{Property: dc.Property, Value: "unset"}, parent)
		}
	}
	for _, w := range res.Warnings {
		d.warn(w.Code, w.Effect, w.Message)
	}
	if !shared {
		st.settle()
		if plain {
			d.page.share(key, st.values, list)
		}
	}
	return st, res.Held
}

// textProperties are the properties of text the renderer does not draw,
// plainText their values that ask for nothing, and textElements the elements
// it warns of them on.
var (
	textProperties = map[string]bool{
		"letter-spacing": true, "word-spacing": true, "text-decoration": true, "text-decoration-line": true,
		"dominant-baseline": true, "alignment-baseline": true, "baseline-shift": true, "writing-mode": true,
	}
	plainText = map[string]bool{
		"normal": true, "none": true, "0": true, "0px": true, "0em": true, "auto": true, "baseline": true,
		"alphabetic": true, "horizontal-tb": true, "lr": true, "lr-tb": true,
	}
	textElements = map[string]bool{"g": true, "text": true, "tspan": true, "textPath": true}
)

// langAttr returns the language the element n states: its xml:lang
// attribute, else its lang attribute, trimmed, and whether it states one
// (SVG 2, the lang and xml:lang attributes, the second taking precedence
// as HTML, 3.2.6.2 has it). An empty value states an unknown language.
func langAttr(n *html.Node) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "xml" && a.Key == "lang" {
			return strings.TrimSpace(a.Val), true
		}
	}
	if v, ok := attrOK(n, "lang"); ok {
		return strings.TrimSpace(v), true
	}
	return "", false
}

// styleOf returns the computed style of n in the document tree, its
// ancestors' styles inherited: what a gradient stop or a clipPath child
// is styled with, since they are not drawn where they sit (SVG 1.1, 13.2.4
// and 14.3.5). An element around a drawing has the properties of SVG alone,
// which the drawing inherits.
func (d *Document) styleOf(ctx context.Context, n *html.Node) *style {
	// The nesting is bounded by the conversion's limit on the depth of a
	// document.
	p := d.page
	p.mu.Lock()
	st := p.styles[n]
	p.mu.Unlock()
	if st != nil {
		return st
	}
	inline := p.Context != nil
	var up *html.Node
	if inline || n != d.root {
		up = p.Styles.Parent(n)
	}
	var held int64
	cost := int64(styleCost)
	switch {
	case n.Namespace == "svg" && up != nil && up.Namespace == "svg":
		st, held = d.styled(ctx, n, nil, d.styleOf(ctx, up), nil, false)
	case n.Namespace == "svg" && inline:
		var around *values
		if up != nil {
			around = d.styleOf(ctx, up).values
		}
		st, held = d.styled(ctx, n, nil, &style{values: p.inheritedBy(around, p.Context(n))}, nil, true)
	case n.Namespace == "svg":
		st, held = d.styled(ctx, n, nil, initialStyle(d.opts.Context), nil, false)
	default:
		if up != nil {
			st = d.styleOf(ctx, up)
		} else {
			st = initialStyle(Context{})
		}
		if !p.Styles.Declares(n) {
			cost = styleEntryCost
			break
		}
		values := *st.values
		around := style{values: &values, transforms: st.transforms, node: st.node, vars: st.vars}
		if inline {
			around.fontSize = p.Context(n).FontSize
		}
		st, held = d.styled(ctx, n, nil, &around, nil, false)
	}
	d.mem.Release(held)
	d.hold(cost)
	p.mu.Lock()
	if p.styles == nil {
		p.styles = map[*html.Node]*style{}
	}
	p.styles[n] = st
	p.mu.Unlock()
	return st
}
