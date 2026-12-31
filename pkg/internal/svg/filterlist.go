package svg

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/cssfilter"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// filterList adds content, what the element n styled st draws in the user
// space of s, to s through the filter functions of st, or through the filter
// element it names alone (Filter Effects 1, 6 and 13.1), box returning n's
// bounding box: one image, then the text of content as invisible text, so that
// it still extracts. A length is one of the element's user space, and one of
// the viewport on the root, which is a box of CSS pixels. A url() that names no filter element is left out of
// the list, and filters past the pixels of a drawing leave the content
// unfiltered, with a warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints an element of an inline SVG with any
//     filter function as one RGB image with a soft mask at 300 pixels an
//     inch, and no text of it extracts. Under a viewBox that scales by 10,
//     blur(.2px) spreads as blur(2px) does under none; under scale(2 1) a
//     shadow lies and spreads twice as far across as down; under a rotation
//     it falls along the turned axes. The root of an SVG image of a viewBox
//     drawn at half its size drops a shadow of 3px by 3 CSS pixels.
//   - probe, html: Chromium draws url(#missing) drop-shadow(3px 3px red)
//     and url(other.svg#f) blur(1px) as the function alone, where it
//     ignores such a list on an HTML box.
func (r *renderer) filterList(n *html.Node, st *style, s sink, box func() bbox, content []typeset.Fragment) {
	add := func(frags []typeset.Fragment) {
		for _, f := range frags {
			r.emit(s, f)
		}
	}
	// The image depends on how large the viewport shows the element.
	r.hostUsed = true
	if r.draft {
		r.unfiltered = true
		add(content)
		return
	}
	toPage := s.ctm.Then(r.host)
	c, back, ok := r.filterSpace(n, toPage)
	if !ok {
		return
	}
	list := []css.Filter{{Kind: css.FilterURL, URL: "#" + st.filter}}
	if st.filters != nil {
		list = st.filters.List(r.lc(st).css(), css.Color(st.color))
	}
	c.Filters = cssfilter.Scaled(list, c.Zoom)
	c.Zoom, c.Fragments = 1, content
	c.Refs = r.filterRefs(c.Filters, c.Transform, s.ctm, box)
	drawn := false
	for i, f := range c.Filters {
		drawn = drawn || f.Kind != css.FilterURL || c.Refs[i] != nil
	}
	if !drawn {
		add(content)
		return
	}
	r.filterPixels.Bind(r.ctx)
	img, reduced, err := cssfilter.Render(r.ctx, c, &r.filterPixels)
	if err != nil {
		if r.filterFailed(err) {
			add(content)
		}
		return
	}
	if reduced {
		r.d.warn(warn.LimitReached, warn.Approximated, cssfilter.Lowered("a filtered element"))
	}
	if img != nil {
		placed := s
		placed.pending = back.Then(s.pending)
		r.emit(placed, img)
	}
	add(hiddenText(content))
}

// filterFailed reports whether the drawing goes on once a filter failed with
// err, its content drawn unfiltered, with a warning.
func (r *renderer) filterFailed(err error) bool {
	if limits.Stops(err) {
		r.err, r.full = err, true
		return false
	}
	code := warn.ContentUnsupported
	if errors.Is(err, cssfilter.ErrPixels) {
		code = warn.LimitReached
	}
	r.d.warn(code, warn.Approximated, fmt.Sprintf("a filter is not drawn: %v; the content is drawn unfiltered", err))
	return true
}

// filterSpace returns the space an element n is filtered in, its user space
// mapped to CSS pixels by toPage: as large as the page shows it, in points,
// so that a filter draws at the resolution of the page. Transform maps the
// user space there, Zoom is what a length of the filter is multiplied by,
// and Window what the viewport shows. back maps the space to the user space.
// It reports false for an element of no size on the page.
func (r *renderer) filterSpace(n *html.Node, toPage typeset.Matrix) (c cssfilter.Content, back typeset.Matrix, ok bool) {
	k := max(detmath.Hypot(toPage.A, toPage.B), detmath.Hypot(toPage.C, toPage.D))
	if !numeric.PositiveFinite(k) {
		return c, identity, false
	}
	c.Zoom, c.Transform = k, scale(k*ptPerPx, k*ptPerPx)
	if n == r.drawn.root {
		c.Zoom, c.Transform = 1, toPage.Then(scale(ptPerPx, ptPerPx))
	}
	if back, ok = invert(c.Transform); !ok {
		return c, identity, false
	}
	// A pattern, a mask and the content of an feImage are drawn apart from
	// where they show, and the root's own transform moves the drawing under the
	// viewport's clip.
	if inv, ok := invert(toPage); ok && r.view.Width > 0 && len(r.masking) == 0 && len(r.patterning) == 0 && len(r.imaging) == 0 && r.drawn.rootStyle.transforms == nil {
		w := c.Transform.Bounds(inv.Bounds(r.view))
		c.Window = &w
	}
	return c, back, true
}

// filterRefs resolves the url() entries of fs, a filter list in the space m
// maps the user space of the element to, box returning its bounding box and
// ctm mapping that space to the root's: nil for one that names no filter
// element.
func (r *renderer) filterRefs(fs []css.Filter, m, ctm typeset.Matrix, box func() bbox) []*cssfilter.Ref {
	refs := make([]*cssfilter.Ref, len(fs))
	for i, f := range fs {
		id, ok := strings.CutPrefix(f.URL, "#")
		if f.Kind != css.FilterURL || !ok {
			continue
		}
		g, found := r.filterGraph(id, box())
		if !found {
			continue
		}
		g.ctm = ctm
		if g.empty() {
			// No area draws nothing, as no primitive does.
			b := box()
			g.x, g.y, g.w, g.h, g.filterDef = b.x0, b.y0, 0, 0, &filterDef{}
		}
		refs[i] = &cssfilter.Ref{
			Region: m.Bounds(typeset.Rect{X: g.x, Y: g.y, Width: g.w, Height: g.h}),
			Sigma:  g.sigma() * m.A, Pixelated: g.pixelated,
			Passes: func(k float64) int64 { return g.passes(k * m.A) },
			Reads: func(area typeset.Rect, pixel float64) typeset.Rect {
				inv, _ := invert(m) // m scales by more than 0 ([renderer.filterSpace])
				return m.Bounds(g.readsRect(inv.Bounds(area), pixel/m.A))
			},
			Apply: func(ctx context.Context, s *effect.Surface) (*effect.Surface, error) {
				return g.run(ctx, s, s.Grid.Scale*m.A, (s.Grid.X-m.E)/m.A, (s.Grid.Y-m.F)/m.D)
			},
		}
	}
	return refs
}
