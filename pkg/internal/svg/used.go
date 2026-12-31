package svg

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ParseUsed parses data as [Parse] does, for the use elements of the drawings
// of the page by, or of a document they use, to draw elements of it
// ([Options.Use]). Nothing of it is drawn until one does. Its style elements
// style its own content alone, on a screen of no size, under what the use
// element hands down (SVG 2, 5.6); the units of CSS are those of the page; and
// what it draws is counted with what the page does.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws elements and symbols of another SVG
//     file, and its root for a URL without a fragment, with the gradients,
//     clip paths, patterns, masks, markers and custom properties of that file,
//     a fill, a color and a custom property of the use element inherited, a
//     gradient the use element names found in the page. No rule of the page
//     applies. Rules under @media screen, max-width: 0 and orientation:
//     portrait do, those under print and min-width: 1px do not. A length in vw
//     or rem is the page's. The files its own image and use elements name are
//     found from its URL and drawn, a foreignObject is not, and an a element
//     links nothing.
func ParseUsed(ctx context.Context, data []byte, opts Options, by *Page) (*Document, error) {
	return parseFile(ctx, data, opts, by)
}

// noViewport is the width and the height of the screen a used document is
// styled for: a media query sees one, of nothing.
const noViewport = 1e-9

// usedBy makes d, whose style elements are sheets, a document the drawings of
// the page by use.
func (d *Document) usedBy(ctx context.Context, by *Page, sheets []sheetText) error {
	p, _, err := d.ownPage(ctx, sheets, noViewport, noViewport)
	if err != nil {
		return err
	}
	p.Styles.DrawUnder(by.Styles)
	p.Units, p.whole = by.Units, by
	if by.whole != nil {
		p.whole = by.whole
	}
	d.page = p
	return nil
}

// used returns the element the use element n names and the document it is in,
// nil when there is none, with a warning for a document that is not loaded.
func (r *renderer) used(n *html.Node) (*Document, *html.Node) {
	ref := strings.TrimSpace(href(n))
	if id, ok := strings.CutPrefix(ref, "#"); ok {
		return r.d, r.d.byID(id)
	}
	if ref == "" || r.d.opts.Use == nil {
		r.hrefOutside(n, warn.Omitted, useOutside)
		return r.d, nil
	}
	d, id, err := r.d.opts.Use(r.ctx, ref)
	switch {
	case err != nil:
		r.d.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a use element was left out: %v", err))
		return r.d, nil
	case d == nil:
		return r.d, r.d.byID(id)
	case id == "":
		return d, d.root
	}
	return d, d.byID(id)
}

// within makes d, nil for the current one, the document of the elements drawn,
// and returns the function that ends it.
func (r *renderer) within(d *Document) func() {
	outer := r.d
	if d != nil {
		r.d = d
	}
	return func() { r.d = outer }
}

// handed returns st, the style of a use element, as the element of the document
// d it draws inherits from it: what st names by an id stays an element of its
// own document.
func (r *renderer) handed(st *style, d *Document) *style {
	if d == r.d {
		return st
	}
	out := *st
	if out.vars == nil && st.node != nil {
		out.vars = r.d.page.Styles.Vars(st.node)
	}
	own := func(p paint) bool { return p.kind == paintURL && p.doc == nil }
	marked := st.markerStart != "" || st.markerMid != "" || st.markerEnd != ""
	decorated := st.decorations != nil && (own(st.decorations.by.fill) || own(st.decorations.by.stroke))
	if !own(st.fill) && !own(st.stroke) && !marked && !decorated {
		return &out
	}
	vals := *st.values
	bind := func(v *values) {
		for _, p := range [2]*paint{&v.fill, &v.stroke} {
			if own(*p) {
				p.doc = r.d
			}
		}
	}
	bind(&vals)
	if decorated {
		lines, by := *st.decorations, *st.decorations.by
		bind(&by)
		lines.by = &by
		vals.decorations = &lines
	}
	for i := range vals.markerDocs {
		if vals.markerDocs[i] == nil {
			vals.markerDocs[i] = r.d
		}
	}
	out.values = &vals
	return &out
}
