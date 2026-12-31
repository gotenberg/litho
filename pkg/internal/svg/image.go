package svg

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// placedImage is the picture of an image element, nil when it cannot be
// drawn, and the box the element places it in, in its user space.
type placedImage struct {
	pic        *Picture
	x, y, w, h float64
}

// placeImage returns the picture the href of the image element n, styled st,
// names, through [Options.Image], and its box: a missing width or height is
// the picture's own (SVG 2, 5.4.6, auto), the other one keeping its ratio if
// it has one.
// It reports false for a box without area.
func (r *renderer) placeImage(n *html.Node, st *style) (placedImage, bool) {
	var pic *Picture
	if ref := strings.TrimSpace(href(n)); ref != "" {
		pic = r.picture(ref, "an image element")
	}
	wl, wok := parseCSSLength(geometryOf(n, st, "width"))
	hl, hok := parseCSSLength(geometryOf(n, st, "height"))
	var w, h float64
	switch {
	case wok && hok:
		w, h = wl.resolve(r.lc(st), axisX), hl.resolve(r.lc(st), axisY)
	case pic == nil:
	case wok:
		w, h = wl.resolve(r.lc(st), axisX), pic.Height
		if !pic.NoRatio {
			h = w * pic.Height / pic.Width
		}
	case hok:
		w, h = pic.Width, hl.resolve(r.lc(st), axisY)
		if !pic.NoRatio {
			w = h * pic.Width / pic.Height
		}
	default:
		w, h = pic.Width, pic.Height
	}
	pl := placedImage{pic: pic, x: r.length(n, "x", st, axisX, 0), y: r.length(n, "y", st, axisY, 0), w: w, h: h}
	return pl, numeric.Positive(w) && numeric.Positive(h)
}

// image draws an image element styled st (SVG 1.1, 5.7): its picture
// fitted into its box by preserveAspectRatio. A sliced picture is clipped to
// the box. A drawing with a viewport ([Picture.Viewport]) takes the box for it,
// or with none its own size, stretched to the box.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 draws an SVG file of 60 by 30 pixels and a
//     view box in an image element of 60 by 60 as its own
//     preserveAspectRatio fits it there, its background filling the box,
//     whatever alignment, meet or slice the element names, and stretches it
//     for none. A file without a view box is stretched either way. Its media
//     queries see the box in user units, whatever transform or view box is
//     around it.
func (r *renderer) image(n *html.Node, st *style, s sink) {
	if !st.visible {
		return
	}
	pl, ok := r.placeImage(n, st)
	if !ok || pl.pic == nil {
		return
	}
	pic, x, y, w, h := pl.pic, pl.x, pl.y, pl.w, pl.h
	par := parseAspect(attrOf(n, "preserveAspectRatio"))
	box := bbox{x0: x, y0: y, x1: x + w, y1: y + h, ok: true}
	r.mark(s, box, nil)
	inner, done := r.open(s, n, st, &box)
	defer done()
	if inner.alpha < 1 && pic.Draw == nil {
		// An image carries no alpha of its own: a translucent one needs a
		// group, which the nesting cap has run out of.
		r.d.warn(warn.LimitReached, warn.Approximated, "a translucent image nested too deep is drawn opaque")
	}
	r.placePicture(inner, pic, x, y, w, h, par)
}

// placePicture draws pic into s, fitted by par into the box of w by h at (x, y).
func (r *renderer) placePicture(s sink, pic *Picture, x, y, w, h float64, par aspect) {
	if pic.Draw != nil && pic.Viewport {
		r.drawing(s, pic, typeset.Rect{X: x, Y: y, Width: w, Height: h}, par)
		return
	}
	rect := fitRect(pic.Width, pic.Height, par, x, y, w, h)
	paint := func(s sink) {
		if pic.Draw != nil {
			r.drawing(s, pic, rect, par)
			return
		}
		r.emit(s, &typeset.Image{Rect: rect, Source: pic.Source})
	}
	if par.slice && !par.none {
		c := &container{}
		paint(sink{c: c, pending: identity, alpha: 1, ctm: s.ctm})
		g := &typeset.Group{Clip: &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: x, Y: y, Width: w, Height: h}), Fill: &typeset.Fill{}}, Opacity: 1, Content: c.out}
		r.emit(s, g)
		return
	}
	paint(s)
}

// drawing draws the drawing pic, whose element's preserveAspectRatio is par,
// over rect. What it holds is charged at each placement ([renderer.emitGroup]),
// whether or not the drawing is shared: images of images repeat it a number of
// times that grows as a power of their source.
func (r *renderer) drawing(s sink, pic *Picture, rect typeset.Rect, par aspect) {
	w, h := rect.Width, rect.Height
	if par.none {
		w, h = pic.concreteSize(w, h)
	}
	frags := pic.Draw(r.ctx, typeset.Rect{Width: w * ptPerPx, Height: h * ptPerPx})
	if len(frags) == 0 || s.alpha <= 0 {
		return
	}
	m := scale(rect.Width/(w*ptPerPx), rect.Height/(h*ptPerPx)).Then(typeset.Translate(rect.X, rect.Y)).Then(s.pending)
	placed := &typeset.Group{Transform: m, Opacity: s.alpha, Content: frags}
	if g, ok := frags[0].(*typeset.Group); ok && len(frags) == 1 && g.Opacity == 1 && g.Blend == typeset.BlendNormal && !g.OnPaper && g.Transparency == nil && g.Late == nil {
		// One group does for the drawing and its placement: a page nests few.
		placed.Transform, placed.Clip, placed.Content = g.Transform.Then(m), g.Clip, g.Content
	}
	r.emitGroup(s, placed)
}

// concreteSize returns the size of p in a box of w by h (CSS Images 3, 4.3.1).
func (p *Picture) concreteSize(w, h float64) (float64, float64) {
	switch {
	case p.NoWidth && p.NoHeight && p.NoRatio:
		return w, h
	case p.NoWidth && p.NoHeight:
		r := fitRect(p.Width, p.Height, aspect{}, 0, 0, w, h)
		return r.Width, r.Height
	case p.NoWidth && p.NoRatio:
		return w, p.Height
	case p.NoHeight && p.NoRatio:
		return p.Width, h
	}
	return p.Width, p.Height
}

// picture loads the picture ref names, once per reference, for what a warning
// calls who.
func (r *renderer) picture(ref, who string) *Picture {
	d := r.d
	d.mu.Lock()
	pic, done := d.images[ref]
	d.mu.Unlock()
	if done {
		return pic
	}
	if d.opts.Image == nil {
		d.warn(warn.PictureUnreadable, warn.Omitted, "image elements are not drawn: no image loader")
	} else {
		p, err := d.opts.Image(r.ctx, ref)
		switch {
		case err != nil:
			d.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("%s was left out: %v", who, err))
		case p == nil || p.Source == nil && p.Draw == nil || !numeric.Positive(p.Width) || !numeric.Positive(p.Height):
			d.warn(warn.PictureUnreadable, warn.Omitted, who+" was left out: the picture has no size")
		default:
			pic = p
		}
	}
	d.mu.Lock()
	d.images[ref] = pic
	d.mu.Unlock()
	return pic
}
