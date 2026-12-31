package svg

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/effect"
)

// filterWork is what the primitives of a graph cost: passes over the pixels of
// its image ([effect.Page.TakePasses]), and those of its Gaussian blurs, which
// depend on how large a user unit is drawn.
type filterWork struct {
	fixed int64
	// blurs and shadows hold the deviations in user units along x and y of the
	// blurs of four channels, and of the one channel of an feDropShadow.
	blurs, shadows [][2]float64
}

// passes returns the passes over an image of k pixels a user unit.
func (w filterWork) passes(k float64) int64 {
	n := w.fixed
	for _, d := range w.blurs {
		n += effect.BlurPasses(d[0]*k, d[1]*k)
	}
	for _, d := range w.shadows {
		n += effect.BlurPasses(d[0]*k, d[1]*k) / 4
	}
	return n
}

// weightsPerPass is how many weights of a kernel take as long as a pass.
const weightsPerPass = 5

// work returns what the primitives of the graph cost: a pass each, and more for
// those that are slower than one.
//
// # Corpus evidence
//
//   - probe, svg: over a million pixels most primitives take 1 to 12
//     nanoseconds a pixel, an feMorphology 26 to 50, a blend of hue, saturation,
//     color or luminosity 23 to 48, an octave of noise 7 to 19, a weight of a
//     kernel 2, a surface 7 under a distant light and 37 under a spot, and 13 to
//     19 more for its highlights.
func (g *filterGraph) work() filterWork {
	var w filterWork
	for _, p := range g.prims {
		name := primName(p)
		if !filterPrims[name] {
			continue
		}
		w.fixed++
		switch name {
		case "feGaussianBlur":
			x, y := g.deviation(p)
			w.blurs = append(w.blurs, [2]float64{x, y})
		case "feDropShadow":
			x, y := g.deviation(p)
			w.fixed++
			w.shadows = append(w.shadows, [2]float64{x, y})
		case "feMerge":
			for c := p.FirstChild; c != nil; c = c.NextSibling {
				if isMergeNode(c) {
					w.fixed++
				}
			}
		case "feBlend":
			switch strings.ToLower(attrOf(p, "mode")) {
			case "hue", "saturation", "color", "luminosity":
				w.fixed += 3
			}
		case "feMorphology":
			w.fixed += 2
		case "feTurbulence":
			w.fixed += 2 * int64(octavesOf(p))
		case "feConvolveMatrix":
			if c, r := orderOf(p); c*r <= maxKernelWeights {
				w.fixed += int64(c * r / weightsPerPass)
			}
		case "feSpecularLighting", "feDiffuseLighting":
			if name == "feSpecularLighting" {
				w.fixed += 2
			}
			if n := lightSource(p); n != nil && strings.EqualFold(n.Data, "feSpotLight") {
				w.fixed += 3
			}
		case "feImage":
			w.fixed++
		}
	}
	return w
}
