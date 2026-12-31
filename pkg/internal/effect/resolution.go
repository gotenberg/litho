package effect

import (
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// pixelsPerSigma is the pixels a blur's standard deviation spans at the
// resolution [Plan] chooses: 5, where the error stops falling. See the
// package documentation for the measurement.
const pixelsPerSigma = 5

// MinScale is the fewest pixels a point an effect is drawn at: 1, 72
// pixels an inch. A page shown at its size on a screen of 96 pixels an
// inch then spreads a pixel of the effect over at most 1.33 pixels of
// the screen, so the result does not depend on how the viewer
// interpolates an enlarged picture.
const MinScale = 1.0

// MaxScale is the most pixels a point an effect is drawn at: 300 pixels
// an inch, the resolution of print and the one Chromium draws its
// filters at. Content that is not blurred, a reflection or a filtered
// picture, takes it; a blur of deviation under 1.2 points reaches it
// first and is drawn at fewer than 5 pixels a deviation.
const MaxScale = 300.0 / 72

// MaxPagePixels caps the pixels of every surface of one page together.
// Anti-DoS guard, not spec-mandated: 67,108,864 pixels hold eight pages
// of effects at 300 pixels an inch, more than a page holds; past it an
// effect falls back to its vector approximation, with a warning.
const MaxPagePixels = 1 << 26

// MaxDocumentPixels caps the pixels of every surface of one conversion's
// effects together. Anti-DoS guard, not spec-mandated: a page's bound,
// [MaxPagePixels], holds one page, and a deck of hundreds of slides of
// blurs would take it on each, about two seconds of work a slide. 536,870,912
// pixels are eight pages at the page's bound, about seventeen seconds, and
// 29 times the effects of the document that paints the most among the
// decks and Word documents measured; past it an effect falls back to its
// vector approximation, with a warning.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx,
//     libreoffice/odp, litho/docx: 66 of 1,112 documents paint effects,
//     1.1 million pixels at the median, 7.6 million at the 90th
//     percentile; deck-photo-album paints the most, 18.4 million, and
//     hostile-effect-blurs reaches a page's bound in 2.1 seconds.
const MaxDocumentPixels = 1 << 29

// coarsePixels is the most pixels an effect takes once [MaxPagePixels] or
// [MaxDocumentPixels] is spent ([Page.Fit]): 64 by 64, which cost about what
// a few fragments of the page do.
const coarsePixels = 1 << 12

// Caps names the bounds an effect meets, for a warning.
func Caps() string {
	return fmt.Sprintf("%d pixels a bitmap, %d a page or %d a document", MaxPixels, MaxPagePixels, MaxDocumentPixels)
}

// RecolorsCut is the warning of a conversion that drew recoloured
// pictures in their own colours once their copies reached
// [MaxDocumentPixels].
func RecolorsCut() string {
	return fmt.Sprintf("pictures recoloured past %d pixels a document are drawn in their own colours", MaxDocumentPixels)
}

// RecolorsUnread is the warning of a conversion that drew a picture in its own
// colors because it did not decode or its copy did not encode.
const RecolorsUnread = "a picture that does not decode is drawn in its own colours, without its effects"

// Resolution is the pixel grid [Plan] chooses for one effect: Scale
// pixels a point, W by H pixels. Reduced reports that the surface cap
// lowered the scale under the rule's.
type Resolution struct {
	Scale   float64
	W, H    int
	Reduced bool
}

// Plan returns the grid of an effect over w by h points whose blur has
// standard deviation sigma points, the smaller of two when it has two;
// 0 for content not blurred. The scale is 5 pixels a deviation, within
// [MinScale, MaxScale]; each side is rounded up to a whole pixel
// ([PixelSide]). When the grid would pass [MaxPixels], or a side 65,536
// pixels, the scale is lowered until it holds, and Reduced is set: the
// caller warns that the effect is approximated.
// It returns false for a side that is not positive and finite.
//
// The arithmetic rounds every product on its own, so the grid is the
// same on every machine.
func Plan(sigma, w, h float64) (Resolution, bool) {
	k := MaxScale
	if numeric.PositiveFinite(sigma) {
		k = min(max(pixelsPerSigma/sigma, MinScale), MaxScale)
	}
	return PlanAt(k, w, h)
}

// PlanAt returns the grid of w by h points at k pixels a point, lowered as
// [Plan] says.
func PlanAt(k, w, h float64) (Resolution, bool) {
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) || w > maxPixelCoordinate || h > maxPixelCoordinate {
		return Resolution{}, false
	}
	r := Resolution{Scale: k}
	r.W, r.H = PixelSide(float64(w*k)), PixelSide(float64(h*k))
	return r.within(w, h, MaxPixels), true
}

// within returns r, the grid of w by h points, at a scale lowered until it
// holds no more than most pixels and no side longer than [Fill] covers.
func (r Resolution) within(w, h float64, most int64) Resolution {
	if fits(r.W, r.H, most) {
		return r
	}
	f := min(math.Sqrt(float64(most)/float64(float64(r.W)*float64(r.H))), maxSide/float64(r.W), maxSide/float64(r.H))
	r.Scale = float64(r.Scale * f)
	r.Reduced = true
	r.W, r.H = PixelSide(float64(w*r.Scale)), PixelSide(float64(h*r.Scale))
	for !fits(r.W, r.H, most) {
		r.Scale = float64(r.Scale * 0.99)
		r.W, r.H = PixelSide(float64(w*r.Scale)), PixelSide(float64(h*r.Scale))
	}
	return r
}

// fits reports whether a grid of w by h pixels holds within most pixels and
// within the longest side [Fill] covers.
func fits(w, h int, most int64) bool {
	return w <= maxSide && h <= maxSide && int64(w)*int64(h) <= most
}

// pixelSlack is how far past a whole number of pixels a side may reach and
// still round down to it. The sides of a box a converter computes differ
// in their last bits from one machine to another, where Go fuses a product
// with the sum after it and where it does not; a side within a few of
// those bits of a whole number of pixels would then round up on one and
// not on the other. The bitmap falls short of such a box by under 1/4096
// of a pixel.
const pixelSlack = 1.0 / 4096

// PixelSide returns a side of v pixels rounded up to a whole pixel, at
// least 1; a side within 1/4096 of a pixel past a whole number rounds
// down to it, so that a box whose sides differ in their last bits between
// machines takes the same pixels on each. Plan rounds its sides so.
func PixelSide(v float64) int {
	return numeric.ClampInt(math.Ceil(v-pixelSlack), 1, math.MaxInt)
}

// Page counts the pixels of the surfaces one page's effects take, against
// [MaxPagePixels], and, once bound to a conversion ([Page.Bind]), against
// the conversion's [MaxDocumentPixels] too. Its zero value is an empty
// page bound to none. A Page is not safe for concurrent use.
type Page struct {
	used int64
	doc  *limits.Budget
}

// Bind counts the pixels p takes against the effects of the conversion
// whose budget ctx carries ([limits.Budget.TakeEffectPixels]) as well. A
// page already bound stays bound; a context of no budget binds nothing.
func (p *Page) Bind(ctx context.Context) {
	if p.doc == nil {
		p.doc = limits.BudgetFrom(ctx)
	}
}

// Take accounts the pixels of r and reports true, or reports false
// without accounting them when they would pass [MaxPagePixels] or the
// conversion's [MaxDocumentPixels]: the caller then draws the effect's
// vector approximation and warns, naming [Caps].
func (p *Page) Take(r Resolution) bool { return p.TakePasses(r, 0) }

// passesPerDrawing is how many passes over the pixels of an effect, those of
// the primitives of a filter, count as one drawing of it. A pass is about ten
// nanoseconds a pixel ([BlurPasses]). Anti-DoS guard, not spec-mandated.
//
// # Corpus evidence
//
//   - probe, html: a page filled with one primitive up to its bound takes 1.9
//     to 8 seconds: offsets by a part of a pixel between color matrices take 8,
//     kernels of 256 equal weights 6.7, small blurs 6.5, morphology 4.8, blurs
//     of deviation 50 pixels 4.4, noise of nine octaves 3.6 and lights under a
//     spot 2. A sheet of Letter paper under five octaves of noise, a light
//     and a composite takes a quarter of the bound, and one behind a shadow of
//     13 primitives and three blurs, of deviations 2, 4 and 8 CSS pixels, less
//     than half of it.
const passesPerDrawing = 8

// minPassPixels is how many pixels a pass counts for at least: it reads the
// attributes of its primitive and takes its surfaces however few it goes over,
// which takes 2 to 5 microseconds. Anti-DoS guard, not spec-mandated.
const minPassPixels = 1 << 9

// Holds reports whether p may hold passes passes over an image of any size: it
// accounts nothing, and tells a filter to refuse from its primitives alone.
func (p *Page) Holds(passes int64) bool {
	return max(passes, 0)/passesPerDrawing <= (MaxPagePixels+MaxPagePixels/2-p.used)/minPassPixels
}

// TakePasses is [Page.Take] for an effect that goes over the pixels of r passes
// times: each [passesPerDrawing] of them count its pixels once more.
func (p *Page) TakePasses(r Resolution, passes int64) bool { return p.take(r, passes, 0) }

// TakeCoarse is [Page.TakePasses] for an effect at the lowest scale it is
// legible at, which would otherwise be left out: it may take half of each bound
// past it.
func (p *Page) TakeCoarse(r Resolution, passes int64) bool {
	return p.take(r, passes, 1)
}

// take is [Page.TakePasses] up to extra halves of the bounds past them.
func (p *Page) take(r Resolution, passes, extra int64) bool {
	n := int64(r.W) * int64(r.H)
	again, each := max(passes, 0)/passesPerDrawing, max(n, minPassPixels)
	if n <= 0 || n > MaxPagePixels || again > MaxPagePixels/each {
		return false
	}
	n += again * each // fits int64: twice MaxPagePixels at most
	if p.used+n > MaxPagePixels+extra*(MaxPagePixels/2) {
		return false
	}
	if p.doc != nil && !p.doc.TakeEffectPixels(n, MaxDocumentPixels+extra*(MaxDocumentPixels/2)) {
		return false
	}
	p.used += n
	return true
}

// Fit accounts the pixels of r as [Page.Take] does and returns it. Where Take
// refuses, it returns r at a scale lowered to 4,096 pixels, Reduced set, which
// it does not account: an effect that says something, a text's glow, is drawn
// coarser rather than left out.
func (p *Page) Fit(r Resolution) Resolution {
	if p.Take(r) {
		return r
	}
	return r.within(float64(r.W)/r.Scale, float64(r.H)/r.Scale, coarsePixels)
}
