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
	// blurs are those of four channels, and shadows those of the one channel of
	// an feDropShadow.
	blurs, shadows []blurWork
}

// blurWork is a Gaussian blur: its deviations in user units, and its edge.
type blurWork struct {
	sx, sy float64
	edge   effect.Edge
}

// passes returns the passes over an image of k pixels a user unit.
func (w filterWork) passes(k float64) int64 {
	n := w.fixed
	for _, d := range w.blurs {
		n += effect.BlurPasses(d.sx*k, d.sy*k, d.edge)
	}
	for _, d := range w.shadows {
		n += effect.BlurPasses(d.sx*k, d.sy*k, d.edge) / 4
	}
	return n
}

// readsPerPass is how many pixels a kernel reads for each it makes in the time
// of a pass ([effect.Convolution.Reads]).
const readsPerPass = 7

// work returns what the primitives of the graph cost: a pass each, and more for
// those that are slower than one.
//
// # Corpus evidence
//
//   - probe, svg: over a million pixels most primitives take 1 to 12
//     nanoseconds a pixel, an feMorphology 26 to 50, a blend of hue, saturation,
//     color or luminosity 23 to 48, an octave of noise 7 to 19, a kernel 11
//     and 1 to 1.5 for each pixel it reads, a surface 7 under a distant light and 37 under a spot, and 13 to
//     19 more for its highlights.
func (g *filterGraph) work() filterWork {
	var w filterWork
	for _, st := range g.steps {
		if !st.drawn {
			continue
		}
		p, name := st.p, st.name
		w.fixed++
		switch name {
		case "feGaussianBlur":
			x, y := g.deviation(p)
			w.blurs = append(w.blurs, blurWork{x, y, blurEdge(p)})
		case "feDropShadow":
			x, y := g.deviation(p)
			w.fixed++
			w.shadows = append(w.shadows, blurWork{x, y, effect.EdgeNone})
		case "feMerge":
			w.fixed += int64(len(st.in))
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
			if k, ok := kernelOf(p); ok {
				w.fixed += int64(k.Reads() / readsPerPass)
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
