package odf

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Behind is the fill behind the text of a shape or a page, which text of the
// automatic color (ODF 1.3, Part 3, 20.402 style:use-window-font-color)
// contrasts with ([DrawStyles.Behind]). The zero value is no fill. Two are
// equal when the same text prints alike on them.
type Behind struct {
	color css.Color
	// image is the draw:fill-image of a picture fill, nil for another.
	image   *Element
	opacity float64
}

// behindSamples is how many pixels of a picture, across and down, stand for
// it ([Behind.Color]).
const behindSamples = 8

// Behind returns the fill the graphic or drawing-page properties p state, def
// the draw:fill that holds where p states none, [ShapeFill] its color.
// One color stands for it: the mean of a gradient's outermost colors, or that
// of a hatch's lines and its background, white for none. An opacity gradient
// (20.153) does not count.
//
// # Corpus evidence
//
//   - probe, odg, odp, ods, odt: text of the automatic color prints white on a
//     gradient from black to #ffffff, #3c3c3c to #ffffff and #0000ff to
//     #ffff00, whichever comes first, and black on one from #787878 to
//     #ffffff. A gradient of four stops counts its first and its last alone.
//     It prints white on black lines without a background or over a white one,
//     and on white lines over black.
//   - probe, odp: it does so too on a page's own background and its master's.
func (d *DrawStyles) Behind(p Props, def string) Behind {
	kind, ok := p.Lookup("draw:fill")
	if !ok {
		kind = def
	}
	fill := ShapeFill.CSS()
	if c, ok := ParseColor(p.Get("draw:fill-color")); ok {
		fill = c.CSS()
	}
	opacity, _ := d.Opacity(p)
	b := Behind{color: fill, opacity: opacity}
	switch kind {
	case "solid":
	case "gradient":
		if g := d.Gradients[p.Get("draw:fill-gradient-name")]; g != nil {
			first, last := g.Start, g.End
			if n := len(g.Stops); n > 0 {
				first, last = g.Stops[0].Color, g.Stops[n-1].Color
			}
			b.color = blend(first.CSS(), last.CSS(), 0.5)
		}
	case "hatch":
		h := d.Hatch(p.Get("draw:fill-hatch-name"))
		if p.Get("draw:fill-hatch-solid") != "true" {
			fill = white
		}
		b.color = blend(h.Color.CSS(), fill, 0.5)
	case "bitmap":
		if b.image = d.FillImages[p.Get("draw:fill-image-name")]; b.image == nil {
			return Behind{}
		}
		b.color = css.Color{}
	default:
		return Behind{}
	}
	return b
}

// BehindFrame returns the fill the graphic properties p give a text frame of a
// text document, as [DrawStyles.Behind] reads it but for two: a picture counts
// as white, and an opacity gradient as the mean of its outermost opacities.
//
// # Corpus evidence
//
//   - probe, odt: in frames of a common style, text of the automatic color
//     prints black on every picture, black ones too. On black of an opacity
//     gradient it prints white from 60% to 20%, 0% to 80% and at 45%
//     throughout, and black from 20% to 0% and at 30% throughout.
func (d *DrawStyles) BehindFrame(p Props) Behind {
	b := d.Behind(p, "none")
	if b.image != nil {
		b.image, b.color = nil, white
	}
	if _, fade := d.Opacity(p); fade != nil && b.Paints() {
		b.opacity = float64((fade.Fades[0].Opacity + fade.Fades[len(fade.Fades)-1].Opacity) / 2)
	}
	return b
}

// Paints reports a fill that shows something.
func (b Behind) Paints() bool { return b.opacity > 0 }

// Color returns the color text of the automatic color contrasts with on b,
// white on a dark one and black on another ([office.LibreOfficeDark]), no
// color when b does not paint. A translucent fill counts as mixed with white,
// whatever lies under it. A picture counts as the mean of 64 of its pixels,
// evenly spread, its clear parts black, and as white when it is clear all
// over or pictures cannot read it, which pictures reports.
//
// # Corpus evidence
//
//   - probe, odg, odp, ods, odt: text of the automatic color prints black on
//     black of 10% opacity and white on black of 40%. It prints black on such
//     a shape of 20% over a black page.
//   - probe, odp, ods: it prints white on a picture half black and half white,
//     and on one of a gray of #787878, and black on one of #c8c8c8. On a
//     picture whose pixels are 143 on average and 159 at every other column
//     and row of its 16 it prints black. On a picture of white, 12 columns of
//     its 16 clear and the others black, it prints white, and so it does,
//     unseen on the page, on one clear all over, where litho prints it black.
func (b Behind) Color(ctx context.Context, pictures *PictureColors) css.Color {
	if !b.Paints() {
		return css.Color{}
	}
	c := b.color
	if b.image != nil {
		c = pictures.of(ctx, b.image)
	}
	return blend(c, white, b.opacity)
}

// OverWhite returns the color that stands for the translucent color c behind
// text of the automatic color, as [Behind.Color] does; none for none.
func OverWhite(c css.Color) css.Color {
	if c.A == 0 {
		return c
	}
	return blend(c, white, c.A)
}

// white is the color a translucent fill is mixed with.
var white = css.Color{R: 1, G: 1, B: 1, A: 1}

// blend returns share of a over the rest of b.
func blend(a, b css.Color, share float64) css.Color {
	mix := func(x, y float64) float64 { return float64(x*share) + float64(y*(1-share)) }
	return css.Color{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 1}
}

// PictureColors gives the color that stands for a picture fill
// ([Behind.Color]) and remembers it, for one decoding of each picture beside
// the page's own. It serves one goroutine.
type PictureColors struct {
	// Picture returns the picture of a draw:fill-image, nil for one that is not
	// drawn.
	Picture func(*Element) *layout.Picture
	// Warn reports a picture that counts as white unread, as
	// [PictureDecoder.Warn] does.
	Warn func(construct string, code warn.Code, effect warn.Effect, msg string)

	done map[*typeset.ImageSource]css.Color
}

// of returns the color that stands for the draw:fill-image img.
func (p *PictureColors) of(ctx context.Context, img *Element) css.Color {
	pic := p.Picture(img)
	if pic == nil {
		return white
	}
	if pic.Source == nil {
		p.Warn("automatic-color-drawing", warn.ContentUnsupported, warn.Approximated, "text of the automatic color over a vector picture is black, however dark the picture")
		return white
	}
	if c, ok := p.done[pic.Source]; ok {
		return c
	}
	// A charge refused by the conversion's own budget would stop it for the
	// color of a text.
	budget := limits.BudgetFrom(ctx)
	part, mem, end := budget.Part(ctx, max(budget.Left(), 1))
	defer end()
	c, err := sampledColor(part, pic.Source)
	if err != nil {
		c = white
		switch {
		case ctx.Err() != nil:
			// The conversion ends with ctx's error.
		case mem.Err() != nil:
			p.Warn("automatic-color-memory", warn.LimitReached, warn.Approximated, "text of the automatic color over a picture is black, however dark the picture: decoding it takes more memory than MaxConvertMemoryBytes leaves")
		default:
			p.Warn("automatic-color-unread", warn.PictureUnreadable, warn.Approximated, "text of the automatic color over a picture that does not decode is black")
		}
	}
	if p.done == nil {
		p.done = map[*typeset.ImageSource]css.Color{}
	}
	p.done[pic.Source] = c
	return c
}

// sampledColor returns the mean of [behindSamples] by behindSamples pixels of
// src over black, white when they are all clear.
func sampledColor(ctx context.Context, src *typeset.ImageSource) (css.Color, error) {
	img, err := src.Decode(ctx)
	if err != nil {
		return css.Color{}, fmt.Errorf("reading the color of a picture: %w", err)
	}
	defer typeset.ReleaseImage(ctx, img)
	r := img.Bounds()
	stepX, stepY := max(r.Dx()/behindSamples, 1), max(r.Dy()/behindSamples, 1)
	var sum [3]float64
	n, painted := 0, false
	for y := r.Min.Y; y < r.Max.Y; y += stepY {
		for x := r.Min.X; x < r.Max.X; x += stepX {
			c := typeset.NRGBAAt(img, x, y)
			painted = painted || c.A > 0
			a := float64(c.A) / 255
			for i, v := range [3]uint8{c.R, c.G, c.B} {
				sum[i] += float64(float64(v) / 255 * a)
			}
			n++
		}
	}
	if !painted {
		return white, nil
	}
	return css.Color{R: sum[0] / float64(n), G: sum[1] / float64(n), B: sum[2] / float64(n), A: 1}, nil
}
