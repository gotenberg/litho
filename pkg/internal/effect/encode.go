package effect

import (
	"context"
	"fmt"
	"image"
	"image/color"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Encode returns the RGBA surface s as a picture of the page model placed
// over its grid, nil when every pixel of s is transparent. The picture is
// DeviceRGB, 8 bits a channel, its colours straight, not premultiplied, as
// a soft mask expects; its alpha, when any pixel is not opaque, is a
// DeviceGray soft mask of 8 bits (ISO 32000-1, 11.6.5.3). Both streams are
// Flate-compressed (7.4.4) with no predictor ([typeset.EncodeDrawing]). A
// channel is unpremultiplied as c times 255 over the alpha, rounded half
// up, in integers: the same bytes on every machine. The picture has no
// structure parent, which the caller sets or leaves an artifact.
//
// A transparent pixel takes the color of a visible one near it: a viewer that
// scales the picture scales its colors and its soft mask apart, and a black
// under the transparent pixels would darken the edge of what shows.
//
// It charges the decoded picture to the conversion's budget while it is
// encoded, as [typeset.ChargeImage] does, and leaves s as it is. It
// returns an error wrapping [ErrFormat] for a coverage surface, and the
// errors of [typeset.EncodeDrawing].
func Encode(ctx context.Context, s *Surface) (*typeset.Image, error) {
	if s.F != RGBA {
		return nil, fmt.Errorf("encode: %w", ErrFormat)
	}
	if err := typeset.ChargeImage(ctx, s.W, s.H, color.NRGBAModel); err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, s.W, s.H))
	empty := true
	for i := 0; i < len(s.Pix); i += 4 {
		a := s.Pix[i+3]
		if a == 0 {
			continue
		}
		empty = false
		q := img.Pix[i : i+4 : i+4]
		for c := range 3 {
			q[c] = uint8(min((uint32(s.Pix[i+c])*255+uint32(a)/2)/uint32(a), 255)) //nolint:gosec // at most 255
		}
		q[3] = a
	}
	if empty {
		typeset.ReleaseImage(ctx, img)
		return nil, nil
	}
	bleed(img)
	src, err := typeset.EncodeDrawing(ctx, img)
	if err != nil {
		return nil, err
	}
	k := s.Grid.Scale
	return &typeset.Image{Rect: typeset.Rect{X: s.Grid.X, Y: s.Grid.Y, Width: float64(s.W) / k, Height: float64(s.H) / k}, Source: src}, nil
}

// bleed gives each transparent pixel of img, which has a visible one, the
// color of the nearest visible pixel of its row, and each row of transparent
// pixels the colors of a row that has a visible one beside it, the row before
// when there is one.
func bleed(img *image.NRGBA) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	filled := -1 // the last row with a visible pixel
	for y := range h {
		row := img.Pix[y*img.Stride : y*img.Stride+4*w]
		last := -1 // the last visible pixel
		for x := 0; x < w; x++ {
			if row[4*x+3] == 0 {
				continue
			}
			from := last + 1
			if last >= 0 {
				from = last + (x-last)/2 + 1
				spread(row, last+1, from, last)
			}
			spread(row, from, x, x)
			last = x
		}
		switch {
		case last >= 0:
			spread(row, last+1, w, last)
			if filled < 0 {
				for above := range y {
					copyColors(img.Pix[above*img.Stride:], row)
				}
			}
			filled = y
		case filled >= 0:
			copyColors(row, img.Pix[(y-1)*img.Stride:y*img.Stride])
		}
	}
}

// spread gives the pixels of row in [from, to) the color of its pixel at.
func spread(row []byte, from, to, at int) {
	for x := from; x < to; x++ {
		copy(row[4*x:4*x+3], row[4*at:4*at+3])
	}
}

// copyColors copies the colors of the pixels of src to dst, whose alphas stay.
func copyColors(dst, src []byte) {
	for i := 0; i+3 < len(src); i += 4 {
		copy(dst[i:i+3], src[i:i+3])
	}
}
