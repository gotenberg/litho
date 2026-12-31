package effect

import (
	"context"
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// Displace draws into dst the pixels of src moved by the colours of by: a
// pixel of dst reads src scaleX times its channel channelX less a half to the
// right, and scaleY times channelY less a half down, the channels being 0 to 3
// for red, green, blue and alpha, in [0, 1] and not premultiplied (Filter
// Effects 1, 9.11 feDisplacementMap). It reads the pixel nearest that place;
// one past src is transparent. The three are RGBA surfaces of one size, dst
// neither of the others. A scale that is not finite moves nothing.
func Displace(ctx context.Context, dst, src, by *Surface, scaleX, scaleY float64, channelX, channelY uint8) error {
	if err := want("displacement", src, RGBA); err != nil {
		return err
	}
	if err := same("displacement", dst, src); err != nil {
		return err
	}
	if err := same("displacement", by, src); err != nil {
		return err
	}
	dx, dy := shifts(scaleX), shifts(scaleY)
	cx, cy := int(channelX&3), int(channelY&3)
	stride := src.stride()
	for y := range dst.H {
		if y%64 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		for x := range dst.W {
			o := y*stride + 4*x
			m := by.Pix[o : o+4 : o+4]
			sx, sy := x+dx[channelOf(m, cx)], y+dy[channelOf(m, cy)]
			p := dst.Pix[o : o+4 : o+4]
			if sx < 0 || sy < 0 || sx >= src.W || sy >= src.H {
				clear(p)
				continue
			}
			copy(p, src.Pix[sy*stride+4*sx:sy*stride+4*sx+4]) // fits int: within src
		}
	}
	return nil
}

// channelOf returns the channel c of the premultiplied pixel p, a colour
// divided by its alpha.
func channelOf(p []uint8, c int) uint8 {
	if c == 3 {
		return p[3]
	}
	return unpremultiply(p[c], p[3])
}

// shifts returns how many whole pixels each value of a channel moves what is
// read, at scale pixels for the whole range of the channel.
func shifts(scale float64) (t [256]int) {
	if !numeric.Finite(scale) {
		return t
	}
	for v := range t {
		// From the centre of a pixel to the pixel that holds the place.
		d := math.Floor(float64(scale*(float64(v)/255-0.5)) + 0.5)
		t[v] = int(min(max(d, -maxSide), maxSide)) // fits int: clamped
	}
	return t
}
