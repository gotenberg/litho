package cssfilter

import "math"

// chromiumScale is the pixels a point Chromium draws a blurred shadow's
// mask at: 300 pixels an inch.
const chromiumScale = 300.0 / 72

// boxFactor is 3 sqrt(2 pi) / 4, the width of a box blur a deviation
// spans in Filter Effects 1, 9.14.
const boxFactor = 1.8799712059732503

// Deviation returns the standard deviation in points of the three box
// blurs Chromium draws a Gaussian of deviation sigma points with: the
// width Filter Effects 1, 9.14 derives from sigma at 300 pixels an inch,
// whose deviation is a little smaller; 0 when the boxes are narrower than
// 2 pixels and blur nothing.
func Deviation(sigma float64) float64 {
	d := skiaBoxWidth(float64(sigma * chromiumScale))
	if d < 2 {
		return 0
	}
	return math.Sqrt(boxVariance(d)) / chromiumScale
}

// skiaBoxWidth returns the width of the three box blurs Filter Effects 1,
// 9.14 approximates a Gaussian of deviation sigma pixels with:
// floor(sigma 3 sqrt(2 pi) / 4 + 0.5).
func skiaBoxWidth(sigma float64) int {
	return int(math.Floor(float64(sigma*boxFactor) + 0.5)) // fits int: sigma is at most 2^20 points at chromiumScale
}

// boxVariance returns the variance in squared pixels of three box blurs
// of width d as Filter Effects 1, 9.14 runs them: three of width d for an
// odd d, two of width d and one of d+1 for an even one. A box of n
// pixels spreads by (n^2 - 1) / 12.
func boxVariance(d int) float64 {
	n := float64(d)
	if d%2 == 1 {
		return float64(3*float64(float64(n*n)-1)) / 12
	}
	return (float64(2*float64(float64(n*n)-1)) + float64((n+1)*(n+1)) - 1) / 12
}

// BoxWidth returns the width of three box blurs whose deviation is
// nearest sigma pixels: below 2 for one too small to blur. Three odd
// boxes of width d spread by (d^2 - 1) / 4, so d is near
// sqrt(4 sigma^2 + 1).
func BoxWidth(sigma float64) int {
	want := float64(sigma * sigma)
	near := int(math.Round(math.Sqrt(float64(4*want) + 1))) // fits int: sigma is at most 2^20 points at MaxScale
	best, gap := 0, math.Inf(1)
	for d := max(near-1, 2); d <= near+1; d++ {
		if g := math.Abs(boxVariance(d) - want); g < gap {
			best, gap = d, g
		}
	}
	return best
}
