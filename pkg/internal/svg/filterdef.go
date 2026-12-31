package svg

import (
	"golang.org/x/net/html"
)

// filterDef is what a filter element says whatever element it filters: its
// primitives and what they cost. A drawing reads it once ([Document.filterDef]),
// however many of its elements name the filter.
type filterDef struct {
	// steps are the primitives the renderer draws, and last what [stepsOf]
	// returns with them.
	steps []filterStep
	last  []int
	// pixelated reports a primitive of [pixelPrims], and sharp the smallest
	// deviations along x and y of the blurs, in primitiveUnits, 0 for none.
	pixelated bool
	sharp     [2]float64
	work      filterWork
}

// filterStepCost is what a [filterStep] holds with its place in the lists of a
// [filterDef], and weightCost what a weight of its kernel does.
const (
	filterStepCost = 256
	weightCost     = 8
)

// filterDef returns what the filter element fe says.
func (d *Document) filterDef(fe *html.Node) *filterDef {
	d.mu.Lock()
	def := d.filters[fe]
	d.mu.Unlock()
	if def != nil {
		return def
	}
	var prims []*html.Node
	for c := fe.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Namespace == "svg" {
			prims = append(prims, c)
		}
	}
	def = filterDefOf(prims)
	held := int64(0)
	for _, st := range def.steps {
		held += filterStepCost + int64(len(st.kernel.Weights))*weightCost
	}
	d.mem.Take(1, held, svgName)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.filters == nil {
		d.filters = map[*html.Node]*filterDef{}
	}
	d.filters[fe] = def
	return def
}

// filterDefOf reads the filter primitives prims.
func filterDefOf(prims []*html.Node) *filterDef {
	def := &filterDef{}
	def.steps, def.last = stepsOf(prims)
	for i := range def.steps {
		st := &def.steps[i]
		def.pixelated = def.pixelated || pixelPrims[st.name]
		if st.name != "feGaussianBlur" && st.name != "feDropShadow" {
			continue
		}
		dev := deviationOf(st.p)
		for a, v := range dev {
			if v > 0 && (def.sharp[a] == 0 || v < def.sharp[a]) {
				def.sharp[a] = v
			}
		}
	}
	def.work = workOf(def.steps)
	return def
}
