package svg

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxLinkText caps the characters of a link's description read from the
// text of its a element. Anti-DoS guard, not spec-mandated: ISO 14289-1,
// 7.18.5 asks for a description, which a label of a few words gives.
const maxLinkText = 256

// region is one link of a rendering: its target and description, and the
// bounding box of what it covers in the root's user space.
type region struct {
	uri, contents string
	box           bbox
}

// anchorOf returns the region an a element n starts, nil when the
// drawing keeps no links, n names no target, or n is drawn as part of a marker,
// a pattern, a mask or the image of a filter, whose content is painted, not
// placed (SVG 2, 13.7, 14.3, CSS Masking 1, 7 and Filter Effects 1, 9.16): no
// link of theirs leads anywhere.
func (r *renderer) anchorOf(n *html.Node) *region {
	if r.d.opts.Link == nil || len(r.marking) > 0 || len(r.patterning) > 0 || len(r.masking) > 0 || len(r.imaging) > 0 {
		return nil
	}
	uri := r.d.opts.Link(strings.TrimSpace(href(n)))
	if uri == "" {
		return nil
	}
	g := &region{uri: uri, contents: linkText(n)}
	r.hold(1, regionCost+int64(len(g.uri)+len(g.contents)))
	r.links = append(r.links, g)
	return g
}

// mark adds b, a box in the user space of the element s draws, to the
// regions of the a elements open around it and to extra, when not nil:
// a link covers the bounding box of what it draws (SVG 2, 5.4,
// the a element), its corners taken through the transform to the root.
func (r *renderer) mark(s sink, b bbox, extra *region) {
	if !b.ok || len(r.opened) == 0 && extra == nil {
		return
	}
	corners := [4]typeset.Point{{X: b.x0, Y: b.y0}, {X: b.x1, Y: b.y0}, {X: b.x0, Y: b.y1}, {X: b.x1, Y: b.y1}}
	for _, g := range r.opened {
		for _, c := range corners {
			g.box.add(s.ctm.Apply(c))
		}
	}
	if extra != nil {
		for _, c := range corners {
			extra.box.add(s.ctm.Apply(c))
		}
	}
}

// foreignLinks adds the links l of a foreign object's content, laid out
// in points from the top left of its box at x and y of w by h user units,
// as regions: each cut to the box unless the content may overflow it, as
// the content is (SVG 2, 5.9), and taken through the transform of s.
func (r *renderer) foreignLinks(s sink, l []typeset.Link, x, y, w, h float64, clip bool) {
	if r.d.opts.Link == nil {
		return
	}
	for _, k := range l {
		x0, y0 := x+float64(k.Rect.X/ptPerPx), y+float64(k.Rect.Y/ptPerPx)
		x1, y1 := x0+float64(k.Rect.Width/ptPerPx), y0+float64(k.Rect.Height/ptPerPx)
		if clip {
			x0, y0, x1, y1 = max(x0, x), max(y0, y), min(x1, x+w), min(y1, y+h)
		}
		if !(x1 > x0) || !(y1 > y0) || k.URI == "" {
			continue
		}
		if !r.hold(1, regionCost) {
			return
		}
		g := &region{uri: k.URI, contents: k.Contents}
		r.mark(sink{ctm: s.ctm}, bbox{x0: x0, y0: y0, x1: x1, y1: y1, ok: true}, g)
		r.links = append(r.links, g)
	}
}

// linkText returns the description of the a element n: the text of its
// title child, else its text content, white space collapsed.
func linkText(n *html.Node) string {
	if t := childText(n, "title", maxLinkText); t != "" {
		return t
	}
	return collapsedText(n, maxLinkText)
}

// childText returns the text of the first child element of n of the given
// name that holds any, as [collapsedText] does, "" for none.
func childText(n *html.Node, name string, limit int) string {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" && c.Data == name {
			if t := collapsedText(c, limit); t != "" {
				return t
			}
		}
	}
	return ""
}

// collapsedText returns the text under n, title and desc elements left
// out, its white space collapsed, at most limit characters.
func collapsedText(n *html.Node, limit int) string {
	var sb strings.Builder
	count, space := 0, false
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		for c := n.FirstChild; c != nil && count < limit && depth < maxDepth; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				for _, ch := range c.Data {
					if count >= limit {
						return
					}
					if unicode.IsSpace(ch) {
						space = sb.Len() > 0
						continue
					}
					if space {
						sb.WriteByte(' ')
						count++
						space = false
					}
					sb.WriteRune(ch)
					count++
				}
			case c.Type == html.ElementNode && c.Data != "title" && c.Data != "desc":
				walk(c, depth+1)
			}
		}
	}
	walk(n, 0)
	return sb.String()
}

// placeLinks returns the links of regions, boxes in the root's user space,
// mapped through m to the caller's coordinates in points and cut to the
// viewport vp there, as the drawing is.
func placeLinks(regions []*region, m typeset.Matrix, vp typeset.Rect) []typeset.Link {
	var out []typeset.Link
	for _, g := range regions {
		if !g.box.hasArea() {
			continue
		}
		var b bbox
		for _, c := range [4]typeset.Point{{X: g.box.x0, Y: g.box.y0}, {X: g.box.x1, Y: g.box.y0}, {X: g.box.x0, Y: g.box.y1}, {X: g.box.x1, Y: g.box.y1}} {
			b.add(m.Apply(c))
		}
		x0, y0 := max(b.x0, vp.X), max(b.y0, vp.Y)
		x1, y1 := min(b.x1, vp.X+vp.Width), min(b.y1, vp.Y+vp.Height)
		if !(x1 > x0) || !(y1 > y0) || !numeric.Finite(x1-x0) || !numeric.Finite(y1-y0) {
			continue
		}
		out = append(out, typeset.Link{Rect: typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}, URI: g.uri, Contents: g.contents})
	}
	return out
}
