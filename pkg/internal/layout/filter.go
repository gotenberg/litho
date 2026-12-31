package layout

import (
	"errors"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/cssfilter"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// errFilterUnsupported reports a filter list the layout cannot apply, and
// errNoFilter one that names no filter element, which applies no filter
// (Filter Effects 1, 6).
var (
	errFilterUnsupported = errors.New("filter not applied")
	errNoFilter          = errors.New("filter names no filter element")
)

// filterRefs resolves the url() entries of fs for an element whose border
// box is box, nil at the other entries. A url that names no filter
// element ignores the whole list, as Filter Effects 1, 6 says and
// Chromium prints: the error wraps errNoFilter.
//
// # Corpus evidence
//
//   - probe, html: Chromium prints a box of filter: url(#missing) as its
//     vector fill, no image.
func (e *engine) filterRefs(fs []css.Filter, box typeset.Rect) ([]*cssfilter.Ref, error) {
	refs := make([]*cssfilter.Ref, len(fs))
	for i, f := range fs {
		if f.Kind != css.FilterURL {
			continue
		}
		var ref *cssfilter.Ref
		found := false
		if e.opts.FilterSource != nil {
			ref, found = e.opts.FilterSource(e.ctx, f.URL, box)
		}
		if !found || ref == nil {
			return nil, errNoFilter
		}
		if ref.Skipped != nil {
			return nil, fmt.Errorf("%w: %w", errFilterUnsupported, ref.Skipped)
		}
		refs[i] = ref
	}
	return refs, nil
}

// filtered returns the content frags of the display list group it, whose
// box has a filter list, as Chromium prints a filtered element: one image
// of the content at the effect engine's resolution with every function
// of the list applied in order (Filter Effects 1, 6 and 13.1), an
// artifact; then the content's tagged fragments again, painting nothing,
// so the element's text extracts and its structure keeps its content
// (see [cssfilter.Hidden]). band, when
// not nil, is the part of the flow page shows: the image covers no more
// of it than the filter reaches past. A list holding a url() that
// names no filter element leaves the content unfiltered (see filterRefs);
// one naming a filter of a primitive the engine has not, or one the
// page's effect pixels cannot hold, too, with a warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium prints an element with any filter list, an
//     identity one such as invert(0) or blur(0) included, as one RGB
//     image with a soft mask at 300 pixels an inch, its content gone: no
//     text extracts and no link annotation is left.
func (e *engine) filtered(it *ditem, frags []typeset.Fragment, band *typeset.Rect, page int) []typeset.Fragment {
	if e.filterPixels == nil {
		e.filterPixels = map[int]*effect.Page{}
	}
	pixels := e.filterPixels[page]
	if pixels == nil {
		pixels = &effect.Page{}
		pixels.Bind(e.ctx)
		e.filterPixels[page] = pixels
	}
	fx := it.effects()
	img, err := e.filterImage(fx.filter, frags, fx.box, e.filterWindow(band, page), max(fx.zoom, 1.0/64), pixels)
	switch {
	case err == nil:
	case errors.Is(err, errNoFilter):
		return frags
	case limits.Stops(err):
		e.fail(fmt.Errorf("drawing a filter: %w", err))
		return frags
	case errors.Is(err, cssfilter.ErrPixels):
		e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("an element is drawn unfiltered: %v", err), -1)
		return frags
	case errors.Is(err, errFilterUnsupported):
		e.warnOnce(warn.CSSUnsupported, warn.Approximated, fmt.Sprintf("an element is drawn unfiltered: %v", err), -1)
		return frags
	default:
		e.warnOnce(warn.ContentUnsupported, warn.Approximated, fmt.Sprintf("an element is drawn unfiltered: %v", err), -1)
		return frags
	}
	var out []typeset.Fragment
	if img != nil {
		out = append(out, img)
	}
	out = append(out, cssfilter.Hidden(frags, tagged)...)
	return out
}

// filterWindow returns the part of a filtered element's content that page
// p can show, in the coordinates of that content, nil when it is not
// known. band, when not nil, is the slice of the flow the page shows, for
// content in flow coordinates. Otherwise the levels of the walk say how
// the groups around the element move its content onto the page: the page
// box, margins and bleed included, mapped back through them bounds what
// the page can show of it. A transform that enlarges content far past
// the page, as a child near the eye plane of a perspective does, then
// leaves the element's image no larger than the page needs, so its grid
// keeps whole pixels a CSS pixel and its edges land where the unfiltered
// element's would (see [cssfilter.Grid]).
func (e *engine) filterWindow(band *typeset.Rect, p int) *typeset.Rect {
	if band != nil || p < 0 || e.cols != nil || e.pageTurn(p) != css.HorizontalTB {
		return band
	}
	levels := e.backdropLevels
	if len(levels) == 0 || !levels[0].flow {
		return nil
	}
	onPage := typeset.Identity
	for i := range levels {
		onPage = levels[i].transform().Then(onPage)
	}
	fromPage, ok := invertMatrix(onPage)
	if !ok {
		return nil
	}
	pb := e.assembledBox(p, e.fitH)
	// The page's slice of the flow may move down by its note area and its
	// alignment; the window grows by both rather than follow them.
	slack := math.Abs(e.noteShift(p)) + math.Abs(e.pageAlignShift(p)) + pb.Bleed
	page := typeset.Rect{
		X: -pb.Margin[css.Left] - pb.Bleed, Y: e.pageTop(p) - pb.Margin[css.Top] - slack,
		Width: pb.Width + 2*pb.Bleed, Height: pb.Height + 2*slack,
	}
	w := fromPage.Bounds(page)
	if !numeric.Finite(w.X) || !numeric.Finite(w.Y) || !numeric.Finite(w.Width) || !numeric.Finite(w.Height) {
		return nil
	}
	return &w
}

// tagged reports a fragment that hangs from a structure element.
func tagged(f typeset.Fragment) bool {
	switch v := f.(type) {
	case *typeset.Text:
		return v.Parent != nil
	case *typeset.Image:
		return v.Parent != nil
	case *typeset.Path:
		return v.Parent != nil
	}
	return false
}

// filterImage draws frags filtered by fs as an image, nil when the
// filter leaves nothing to see. box is the element's border box. window,
// when not nil, is what the page can show of the content. zoom is how much
// the page enlarges the content. pixels counts the page's filter pixels.
func (e *engine) filterImage(fs []css.Filter, frags []typeset.Fragment, box typeset.Rect, window *typeset.Rect, zoom float64, pixels *effect.Page) (*typeset.Image, error) {
	refs, err := e.filterRefs(fs, box)
	if err != nil {
		return nil, err
	}
	img, reduced, err := cssfilter.Render(e.ctx, cssfilter.Content{
		Filters: fs, Refs: refs, Fragments: frags, Transform: typeset.Identity,
		At: typeset.Point{X: box.X, Y: box.Y}, Window: window, Zoom: zoom,
	}, pixels)
	if reduced {
		e.warnOnce(warn.LimitReached, warn.Approximated, fmt.Sprintf("a filtered element past %d pixels is drawn at a lower resolution", effect.MaxPixels), -1)
	}
	return img, err
}
