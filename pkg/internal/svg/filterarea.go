package svg

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// intersect returns what b and c share, ok false for nothing.
func (b bbox) intersect(c bbox) bbox {
	out := bbox{x0: max(b.x0, c.x0), y0: max(b.y0, c.y0), x1: min(b.x1, c.x1), y1: min(b.y1, c.y1), ok: true}
	out.ok = b.hasArea() && c.hasArea() && out.hasArea()
	return out
}

// union returns the bounding box of b and c.
func (b bbox) union(c bbox) bbox {
	switch {
	case !b.ok:
		return c
	case !c.ok:
		return b
	}
	return bbox{x0: min(b.x0, c.x0), y0: min(b.y0, c.y0), x1: max(b.x1, c.x1), y1: max(b.y1, c.y1), ok: true}
}

// spread returns b with x more on its left and right sides and y more above and
// below it.
func (b bbox) spread(x, y float64) bbox {
	b.x0, b.y0, b.x1, b.y1 = b.x0-x, b.y0-y, b.x1+x, b.y1+y
	return b
}

// moved returns b moved by dx and dy.
func (b bbox) moved(dx, dy float64) bbox {
	b.x0, b.y0, b.x1, b.y1 = b.x0+dx, b.y0+dy, b.x1+dx, b.y1+dy
	return b
}

// readsRect is [filterGraph.reads] for the rectangle area.
func (g *filterGraph) readsRect(area typeset.Rect, pixel float64) typeset.Rect {
	b := g.reads(bbox{x0: area.X, y0: area.Y, x1: area.X + area.Width, y1: area.Y + area.Height, ok: true}, pixel)
	return typeset.Rect{X: b.x0, Y: b.y0, Width: b.x1 - b.x0, Height: b.y1 - b.y0}
}

// reads returns what the graph has to draw for its result to be right in area,
// at pixels of at most pixel user units a side: the box of area and of
// everything its primitives read for it, each from as far as it reaches. It is
// finite when area is: the numbers of a drawing are ([clampCoord]).
func (g *filterGraph) reads(area bbox, pixel float64) bbox {
	region := bbox{x0: g.x, y0: g.y, x1: g.x + g.w, y1: g.y + g.h, ok: true}
	// Where each result is not transparent: its subregion.
	in := func(rects []bbox, n int) bbox {
		if n < 0 {
			return region
		}
		return rects[n]
	}
	rects := make([]bbox, firstResult+len(g.steps))
	rects[readsSource], rects[readsAlpha] = region, region
	for i := range g.steps {
		st := &g.steps[i]
		var def bbox
		switch st.name {
		case "feTile", "feImage", "feFlood", "feTurbulence":
			def = region
		default:
			for _, n := range st.in {
				def = def.union(in(rects, n))
			}
			if !def.hasArea() {
				def = region
			}
		}
		x, y, w, h := g.place(st.p, def.x0, def.y0, def.x1-def.x0, def.y1-def.y0)
		rects[firstResult+i] = bbox{x0: x, y0: y, x1: x + w, y1: y + h, ok: true}.intersect(region)
	}
	// Backward from the last: what is read of each result.
	need := make([]bbox, len(rects))
	need[len(need)-1] = area
	all := area
	for i := len(g.steps) - 1; i >= 0; i-- {
		st := &g.steps[i]
		out := need[firstResult+i].intersect(rects[firstResult+i])
		if !out.ok {
			continue // no step reads it, or nothing of it
		}
		all = all.union(out)
		for j, from := range st.in {
			if from >= 0 {
				need[from] = need[from].union(g.reach(st, j, out, in(rects, from), pixel))
			}
		}
	}
	return all.union(need[readsSource]).union(need[readsAlpha])
}

// reach returns what the step st reads of its input j, whose subregion is rect,
// to draw out at pixels of at most pixel user units. A length is rounded to whole
// pixels, so each reaches one farther than it says.
func (g *filterGraph) reach(st *filterStep, j int, out, rect bbox, pixel float64) bbox {
	p := st.p
	num := func(key string, def float64) float64 { return attrNumber(p, key, def) }
	switch st.name {
	case "feGaussianBlur":
		if blurEdge(p) == effect.EdgeWrap {
			return rect
		}
		x, y := g.deviation(p)
		return out.spread(float64(3*max(x, 0))+pixel, float64(3*max(y, 0))+pixel)
	case "feDropShadow":
		x, y := g.deviation(p)
		shadow := out.moved(-g.length(num("dx", 2), axisX), -g.length(num("dy", 2), axisY))
		return out.union(shadow.spread(float64(3*max(x, 0))+pixel, float64(3*max(y, 0))+pixel))
	case "feOffset":
		return out.moved(-g.length(num("dx", 0), axisX), -g.length(num("dy", 0), axisY)).spread(pixel, pixel)
	case "feMorphology":
		x, y := g.radius(p)
		return out.spread(x+pixel, y+pixel)
	case "feDisplacementMap":
		if j == 0 {
			// A channel moves what is read by half of the scale at most.
			scale := math.Abs(num("scale", 0)) / 2
			return out.spread(math.Abs(g.length(scale, axisX))+pixel, math.Abs(g.length(scale, axisY))+pixel)
		}
	case "feConvolveMatrix":
		if st.kind == kernelDraws && st.kernel.Edge == effect.EdgeWrap {
			return rect
		}
		return out.spread(float64(float64(st.kernel.Columns)*pixel), float64(float64(st.kernel.Rows)*pixel))
	case "feDiffuseLighting", "feSpecularLighting":
		return out.spread(pixel, pixel)
	case "feTile":
		return rect
	}
	return out
}
