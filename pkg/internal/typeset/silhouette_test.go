package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"regexp"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestImageSourceSilhouette checks that a silhouette keeps the alpha of every
// pixel in the one color, at any depth and wherever the picture's bytes are,
// and is full for a picture without transparency.
func TestImageSourceSilhouette(t *testing.T) {
	t.Parallel()
	const w, h = 90, 70
	rgb := [3]uint8{1, 2, 3}
	alphaAt := func(x, y int) uint8 { return uint8(x*3 + y*7) } // test values wrap on purpose
	rows := func(bytes int) func(int, func([]byte) error) error {
		return func(_ int, put func([]byte) error) error { return put(make([]byte, bytes)) }
	}
	layout := func(l typeset.ImageLayout, stride int) func(context.Context) (*typeset.ImageSource, error) {
		return func(ctx context.Context) (*typeset.ImageSource, error) {
			return typeset.EncodeLayout(ctx, w, h, l, rows(stride), func(y int, put func([]byte) error) error {
				var row []byte
				for x := range w {
					row = append(row, alphaAt(x, y))
					if l.AlphaBits == 16 {
						row = append(row, 0x80)
					}
				}
				return put(row)
			})
		}
	}
	plain := func(ctx context.Context) (*typeset.ImageSource, error) {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), A: alphaAt(x, y)})
			}
		}
		return typeset.EncodeImage(ctx, img)
	}
	for _, tc := range []struct {
		name   string
		hold   int64
		opaque bool
		source func(context.Context) (*typeset.ImageSource, error)
	}{
		{"in memory", -1, false, plain},
		{"in the store's file", 1, false, plain},
		{"indexed", -1, false, layout(typeset.ImageLayout{BitsPerComponent: 8, Components: 1, Palette: []byte{1, 2, 3}, AlphaBits: 8}, w)},
		{"alpha of 16 bits", -1, false, layout(typeset.ImageLayout{BitsPerComponent: 16, Components: 3, AlphaBits: 16}, 6*w)},
		{"gray", -1, true, func(ctx context.Context) (*typeset.ImageSource, error) {
			return typeset.EncodeImage(ctx, image.NewGray(image.Rect(0, 0, w, h)))
		}},
		{"jpeg", -1, true, func(ctx context.Context) (*typeset.ImageSource, error) {
			var b bytes.Buffer
			if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
				return nil, err
			}
			return typeset.JPEGImage(ctx, b.Bytes())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, store := typeset.WithPictureStore(context.Background(), t.TempDir(), tc.hold)
			defer store.Close()
			src, err := tc.source(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if src.Opaque() != tc.opaque {
				t.Errorf("Opaque is %v, want %v", src.Opaque(), tc.opaque)
			}
			got, err := src.Silhouette(ctx, rgb)
			if err != nil {
				t.Fatalf("Silhouette: %v", err)
			}
			if got == src {
				t.Error("the picture is its own silhouette, want one in the color")
			}
			if again, err := got.Silhouette(ctx, rgb); err != nil || again != got {
				t.Errorf("the silhouette's own, in its color, is %p (%v), want itself, %p", again, err, got)
			}
			pixels, err := got.Decode(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for y := range h {
				for x := range w {
					want := color.NRGBA{R: 1, G: 2, B: 3, A: 0xFF}
					if !tc.opaque {
						want.A = alphaAt(x, y)
					}
					if c := pixels.At(x, y); c != want {
						t.Fatalf("pixel %d, %d is %v, want %v", x, y, c, want)
					}
				}
			}
		})
	}
}

// TestImageSourceSilhouette_WideRow checks a row longer than the run handed to
// the compressor at a time.
func TestImageSourceSilhouette_WideRow(t *testing.T) {
	t.Parallel()
	src, err := typeset.EncodeImage(context.Background(), image.NewNRGBA(image.Rect(0, 0, 10001, 2)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := src.Silhouette(context.Background(), [3]uint8{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	pixels, err := got.Decode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c := pixels.At(10000, 1); c != (color.NRGBA{R: 1, G: 2, B: 3}) {
		t.Errorf("the last pixel is %v, want the color, transparent", c)
	}
}

// endsAfter is a context that ends once it was asked n times whether it has.
type endsAfter struct {
	context.Context //nolint:containedctx // a context of its own
	n               int
}

func (c *endsAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// TestImageSourceSilhouette_Limits checks that a silhouette is made under a
// memory budget its pixels would not fit, and what it fails with: the budget's
// error or the context's.
func TestImageSourceSilhouette_Limits(t *testing.T) {
	t.Parallel()
	const side = 2048
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	img.Pix[3] = 1
	src, err := typeset.EncodeImage(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	budget := func(n int64) context.Context {
		ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: n})
		t.Cleanup(done)
		return ctx
	}
	if _, err := src.Silhouette(budget(side*side), [3]uint8{1}); err != nil {
		t.Errorf("under a byte a pixel: %v", err)
	}
	if _, err := src.Silhouette(budget(1000), [3]uint8{1}); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("under 1000 bytes: %v, want the budget's error", err)
	}
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertOutputBytes: 10})
	t.Cleanup(done)
	if _, err := src.Silhouette(ctx, [3]uint8{1}); !errors.Is(err, limits.ErrOutputTooLarge) {
		t.Errorf("in a file of 10 bytes: %v, want ErrOutputTooLarge", err)
	}
	if _, err := src.Silhouette(&endsAfter{context.Background(), 5}, [3]uint8{1}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("on a context that ends: %v, want its error", err)
	}
}

// TestImageSourceSilhouette_OneMask checks that a file holds the alpha of a
// picture once for the picture and its silhouettes, those of a silhouette too,
// and that they take none of its bytes from the output bound.
func TestImageSourceSilhouette_OneMask(t *testing.T) {
	t.Parallel()
	for _, hold := range []int64{-1, 1} {
		ctx, store := typeset.WithPictureStore(context.Background(), t.TempDir(), hold)
		defer store.Close()
		noise := image.NewNRGBA(image.Rect(0, 0, 256, 256))
		for i := 3; i < len(noise.Pix); i += 4 {
			noise.Pix[i] = uint8(i * i >> 7) // test values wrap on purpose
		}
		rough, err := typeset.EncodeImage(ctx, noise)
		if err != nil {
			t.Fatal(err)
		}
		bounded, _, done := limits.WithBudget(ctx, models.Limits{MaxConvertOutputBytes: 4 << 10})
		defer done()
		sources := []*typeset.ImageSource{rough}
		for i := range uint8(8) {
			s, err := sources[i].Silhouette(bounded, [3]uint8{i, 1})
			if err != nil {
				t.Fatalf("hold %d, silhouette %d: %v", hold, i, err)
			}
			sources = append(sources, s)
		}
		var on []typeset.Fragment
		for _, s := range sources {
			on = append(on, &typeset.Image{Rect: typeset.Rect{Width: 50, Height: 50}, Source: s})
		}
		out := objects(t, write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 50, Height: 50, Content: on}}}))
		masks := regexp.MustCompile(`/SMask \d+ 0 R`).FindAllString(string(out), -1)
		if n := bytes.Count(out, []byte("/Subtype /Image")); n != len(sources)+1 || len(masks) != len(sources) || len(slices.Compact(masks)) != 1 {
			t.Errorf("hold %d: %d images under the masks %v, want %d and the one mask of each", hold, n, masks, len(sources))
		}
	}
}
