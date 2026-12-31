package effect

import (
	"context"
	"image"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

const benchSide = 1000

// benchSurface returns a 1,000 by 1,000 surface of format f holding a
// large antialiased disc, colour from a fixed sequence for RGBA.
func benchSurface(b *testing.B, f Format) *Surface {
	b.Helper()
	cov := filled(b, benchSide, benchSide, typeset.Identity, Path{Ops: ellipse(500, 500, 420, 350)})
	if f == Coverage {
		return cov
	}
	s, err := Tint(context.Background(), cov, Color{200, 120, 40, 230})
	if err != nil {
		b.Fatal(err)
	}
	return s
}

func benchRun(b *testing.B, f Format, op func(ctx context.Context, s *Surface) error) {
	ctx := context.Background()
	s := benchSurface(b, f)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := op(ctx, s); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFill(b *testing.B) {
	s := newSurface(b, Coverage, benchSide, benchSide)
	paths := []Path{{Ops: ellipse(500, 500, 420, 350)}, {Ops: star(500, 500, 480), Rule: EvenOdd}}
	b.ReportAllocs()
	for b.Loop() {
		if err := Fill(context.Background(), s, paths, typeset.Identity); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFillStroke(b *testing.B) {
	s := newSurface(b, Coverage, benchSide, benchSide)
	paths := []Path{{Ops: ellipse(500, 500, 420, 350), Width: 12}}
	b.ReportAllocs()
	for b.Loop() {
		if err := Fill(context.Background(), s, paths, typeset.Identity); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBlurGaussian5Coverage(b *testing.B) {
	k := GaussianKernel(5)
	benchRun(b, Coverage, func(ctx context.Context, s *Surface) error { return Blur(ctx, s, k, k, EdgeNone) })
}

func BenchmarkBlurGaussian5RGBA(b *testing.B) {
	k := GaussianKernel(5)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Blur(ctx, s, k, k, EdgeNone) })
}

func BenchmarkBlurGaussian20Coverage(b *testing.B) {
	k := GaussianKernel(20)
	benchRun(b, Coverage, func(ctx context.Context, s *Surface) error { return Blur(ctx, s, k, k, EdgeNone) })
}

func BenchmarkBlurBox3Coverage(b *testing.B) {
	k := BoxKernel(29, 3)
	benchRun(b, Coverage, func(ctx context.Context, s *Surface) error { return Blur(ctx, s, k, k, EdgeNone) })
}

func BenchmarkDilate(b *testing.B) {
	benchRun(b, Coverage, func(ctx context.Context, s *Surface) error { return Dilate(ctx, s, 8, 8) })
}

func BenchmarkDilateDisc(b *testing.B) {
	benchRun(b, Coverage, func(ctx context.Context, s *Surface) error { return DilateDisc(ctx, s, 8) })
}

func BenchmarkErodeRGBA(b *testing.B) {
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Erode(ctx, s, 8, 8) })
}

func BenchmarkOffset(b *testing.B) {
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Offset(ctx, s, 0.37, -0.61) })
}

func BenchmarkTransform(b *testing.B) {
	dst := newSurface(b, RGBA, benchSide, benchSide)
	m := typeset.Matrix{A: 0.8, B: 0.6, C: -0.6, D: 0.8, E: 300, F: -200}
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Transform(ctx, dst, s, m) })
}

func BenchmarkTile(b *testing.B) {
	dst := newSurface(b, RGBA, benchSide, benchSide)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Tile(ctx, dst, s, 100, 100, 230, 170) })
}

func BenchmarkColorMatrix(b *testing.B) {
	m := HueRotateMatrix(40)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return ColorMatrix(ctx, s, m) })
}

func BenchmarkTransfer(b *testing.B) {
	lut := TransferFunc{Kind: TransferGamma, Amplitude: 1, Exponent: 2.2}.Table()
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Transfer(ctx, s, &lut, &lut, &lut, &IdentityLUT) })
}

func BenchmarkFlood(b *testing.B) {
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Flood(ctx, s, Color{1, 2, 3, 4}) })
}

func BenchmarkTint(b *testing.B) {
	benchRun(b, Coverage, func(ctx context.Context, s *Surface) error {
		out, err := Tint(ctx, s, Color{10, 20, 30, 200})
		if err == nil {
			out.Release()
		}
		return err
	})
}

func BenchmarkAlphaRamp(b *testing.B) {
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return AlphaRamp(ctx, s, 0, 100, 0, 900, 0.5, 0) })
}

func BenchmarkCompositeOver(b *testing.B) {
	src := benchSurface(b, RGBA)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Composite(ctx, s, src, Over) })
}

func BenchmarkArithmetic(b *testing.B) {
	src := benchSurface(b, RGBA)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Arithmetic(ctx, s, src, 0.5, 0.5, 0.5, 0) })
}

func BenchmarkBlendMultiply(b *testing.B) {
	src := benchSurface(b, RGBA)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Blend(ctx, s, src, Multiply) })
}

func BenchmarkBlendHue(b *testing.B) {
	src := benchSurface(b, RGBA)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Blend(ctx, s, src, Hue) })
}

// benchHeights returns a surface whose alpha has slopes, blurred from
// [benchSurface].
func benchHeights(b *testing.B) *Surface {
	s := benchSurface(b, RGBA)
	if err := Blur(context.Background(), s, GaussianKernel(20), GaussianKernel(20), EdgeNone); err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkNoise(b *testing.B) {
	for _, octaves := range []int{1, 5, 1e9} {
		b.Run(strconv.Itoa(octaves), func(b *testing.B) {
			n := Noise{Fractal: true, FX: 0.05, FY: 0.05, Octaves: octaves}
			benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return n.Draw(ctx, s, 0, 0, s.W, s.H) })
		})
	}
	b.Run("a cell a pixel", func(b *testing.B) {
		n := Noise{FX: 7.3, FY: 7.3, Octaves: 9}
		benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return n.Draw(ctx, s, 0, 0, s.W, s.H) })
	})
}

func BenchmarkRelight(b *testing.B) {
	lights := map[string]Light{
		"distant": {Kind: DistantLight, Azimuth: 235, Elevation: 40},
		"point":   {Kind: PointLight, X: 200, Y: 100, Z: 300},
		"spot":    {Kind: SpotLight, X: 200, Y: 100, Z: 300, AtX: 500, AtY: 500, Focus: 8.5, Cone: 40},
	}
	for name, l := range lights {
		for _, specular := range []bool{false, true} {
			b.Run(name+" specular "+strconv.FormatBool(specular), func(b *testing.B) {
				src := benchHeights(b)
				m := Reflection{Specular: specular, Height: 15, Constant: 1, Exponent: 20, Color: Color{255, 200, 100, 255}}
				benchRun(b, RGBA, func(ctx context.Context, s *Surface) error {
					return Relight(ctx, s, src, image.Rect(0, 0, s.W, s.H), l, m)
				})
			})
		}
	}
}

// BenchmarkConvolve weighs kernels of equal weights, of a column times a row
// and of neither.
func BenchmarkConvolve(b *testing.B) {
	src := benchHeights(b)
	for name, weight := range map[string]func(x, y int) float64{
		"box":   func(int, int) float64 { return 1 },
		"tent":  func(x, y int) float64 { return float64((1 + x) * (1 + y)) },
		"other": func(x, y int) float64 { return float64(1 + x + 3*y*y) },
	} {
		for _, n := range []int{3, 9, 16} {
			for _, keep := range []bool{false, true} {
				b.Run(name+"/"+strconv.Itoa(n)+"/keepalpha="+strconv.FormatBool(keep), func(b *testing.B) {
					k := Convolution{Columns: n, Rows: n, TargetX: n / 2, TargetY: n / 2, Divisor: float64(n * n), Edge: EdgeDuplicate, KeepAlpha: keep}
					for i := range n * n {
						k.Weights = append(k.Weights, weight(i%n, i/n))
					}
					benchRun(b, RGBA, func(ctx context.Context, s *Surface) error {
						return Convolve(ctx, s, src, image.Rect(0, 0, s.W, s.H), k)
					})
				})
			}
		}
	}
}

func BenchmarkDisplace(b *testing.B) {
	src, by := benchSurface(b, RGBA), benchHeights(b)
	benchRun(b, RGBA, func(ctx context.Context, s *Surface) error { return Displace(ctx, s, src, by, 40, 40, 0, 3) })
}
