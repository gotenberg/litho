package svg

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/effect"
)

// filterWork is what the primitives of a graph cost: passes over the pixels of
// its image ([effect.Page.TakePasses]), and those of its Gaussian blurs, which
// depend on how large a unit is drawn.
type filterWork struct {
	fixed int64
	// blurs counts those of four channels, and shadows those of the one channel
	// of an feDropShadow, equal ones together.
	blurs, shadows map[blurWork]int64
}

// blurWork is a Gaussian blur: its deviations in primitiveUnits, and its edge.
type blurWork struct {
	sx, sy float64
	edge   effect.Edge
}

// passes returns the passes over an image of kx by ky pixels a unit of
// primitiveUnits.
func (w filterWork) passes(kx, ky float64) int64 {
	n := w.fixed
	for b, count := range w.blurs {
		n += count * effect.BlurPasses(b.sx*kx, b.sy*ky, b.edge)
	}
	for b, count := range w.shadows {
		n += count * (effect.BlurPasses(b.sx*kx, b.sy*ky, b.edge) / 4)
	}
	return n
}

// readsPerPass is how many pixels a kernel reads for each it makes in the time
// of a pass ([effect.Convolution.Reads]).
const readsPerPass = 7

// workOf returns what the steps of a graph cost: a pass each, and more for
// those that are slower than one.
//
// # Corpus evidence
//
//   - probe, svg: over a million pixels most primitives take 1 to 12
//     nanoseconds a pixel, an feMorphology 26 to 50, a blend of hue, saturation,
//     color or luminosity 23 to 48, an octave of noise 7 to 19, a kernel 11
//     and 1 to 1.5 for each pixel it reads, a surface 7 under a distant light and 37 under a spot, and 13 to
//     19 more for its highlights.
func workOf(steps []filterStep) filterWork {
	w := filterWork{blurs: map[blurWork]int64{}, shadows: map[blurWork]int64{}}
	for i := range steps {
		st := &steps[i]
		if !st.drawn {
			continue
		}
		p, name := st.p, st.name
		w.fixed++
		switch name {
		case "feGaussianBlur":
			d := deviationOf(p)
			w.blurs[blurWork{d[0], d[1], blurEdge(p)}]++
		case "feDropShadow":
			d := deviationOf(p)
			w.fixed++
			w.shadows[blurWork{d[0], d[1], effect.EdgeNone}]++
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
			if st.kind == kernelDraws {
				w.fixed += int64(st.kernel.Reads() / readsPerPass)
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
