package typeset

import (
	"context"
	"fmt"
)

// silhouetteRun is how many pixels of a row [ImageSource.Silhouette] hands its
// compressor at a time.
const silhouetteRun = 4096

// Opaque reports whether s has no transparency at hand: each of its pixels is
// opaque, or it is a JPEG 2000 file or a page of a PDF file, which hold theirs
// inside.
func (s *ImageSource) Opaque() bool { return !s.hasAlpha() }

// Silhouette returns what s covers in the one color rgb: a picture of s's
// size whose every pixel is rgb at the alpha s has there. The two share that
// alpha, which a file holds once however many silhouettes of s it shows. An s
// that is [ImageSource.Opaque] covers its rectangle, and gives a picture of it.
// An s in the one color rgb, as a shadow drawn before is, is its own silhouette
// and is returned.
//
// It reads no pixel of s. It fails with the budget's error for a refused
// charge, and with ctx's when ctx ends first.
func (s *ImageSource) Silhouette(ctx context.Context, rgb [3]uint8) (*ImageSource, error) {
	if err := checkPixels(s.Width, s.Height); err != nil {
		return nil, err
	}
	run := make([]byte, 3*min(s.Width, silhouetteRun))
	for i := range run {
		run[i] = rgb[i%3]
	}
	samples, err := deflateRows(ctx, s.Height, func(_ int, put func([]byte) error) error {
		for left := 3 * s.Width; left > 0; left -= len(run) { // fits int: width is at most maxImagePixels (<= MaxInt/4), checkPixels above
			if err := put(run[:min(left, len(run))]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("encoding silhouette: %w", err)
	}
	out := &ImageSource{Width: s.Width, Height: s.Height}
	out.pack(samples, packed{})
	if s.Layout == nil && !s.Gray && !s.predicted {
		if same, err := sameBytes(s.samplesReader(), out.samplesReader()); err == nil && same {
			return s, nil
		}
	}
	if s.hasAlpha() {
		out.alphaOf = s.alphaHolder()
	}
	if err := keep(ctx, out); err != nil {
		return nil, fmt.Errorf("encoding silhouette: %w", err)
	}
	return out, nil
}
