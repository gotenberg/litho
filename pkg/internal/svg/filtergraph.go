package svg

import (
	"context"
	"image"
	"math"
	"slices"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/effect"
)

// The results the steps of a graph read, by number: nothing, a transparent
// image, the source graphic, its alpha, and from firstResult what each step
// draws.
const (
	readsNothing = iota - 1
	readsSource
	readsAlpha
	firstResult
)

// filterStep is a primitive a graph draws.
type filterStep struct {
	p    *html.Node
	name string
	// in are the numbers of the results it reads: its in and in2, or the in of
	// each of its feMergeNode children.
	in []int
	// drawn reports a primitive the last one shows something of.
	drawn bool
	// kernel is that of an feConvolveMatrix, and kind what it does.
	kernel effect.Convolution
	kind   kernelKind
}

// stepsOf returns the primitives of prims, each with what it reads, and the
// number of the last step drawn that reads each result, -1 for none.
func stepsOf(prims []*html.Node) (steps []filterStep, last []int) {
	names := map[string]int{}
	previous := readsSource
	for _, p := range prims {
		name := primName(p)
		if !filterPrims[name] {
			continue
		}
		st := filterStep{p: p, name: name}
		read := func(n *html.Node, key string) {
			st.in = append(st.in, inputOf(attrOf(n, key), names, previous))
		}
		if name == "feConvolveMatrix" {
			st.kernel, st.kind = kernelOf(p)
		}
		switch name {
		case "feFlood", "feTurbulence", "feImage":
		case "feMerge":
			for c := p.FirstChild; c != nil; c = c.NextSibling {
				if isMergeNode(c) {
					read(c, "in")
				}
			}
		case "feComposite", "feBlend", "feDisplacementMap":
			read(p, "in")
			read(p, "in2")
		default:
			read(p, "in")
		}
		steps = append(steps, st)
		previous = firstResult + len(steps) - 1
		if result := attrOf(p, "result"); result != "" {
			names[result] = previous
		}
	}
	// From the last: a step is drawn when one drawn after it reads it.
	last = slices.Repeat([]int{-1}, firstResult+len(steps))
	for i := len(steps) - 1; i >= 0; i-- {
		st := &steps[i]
		st.drawn = i == len(steps)-1 || last[firstResult+i] >= 0
		if !st.drawn {
			continue
		}
		for _, n := range st.in {
			if n != readsNothing && last[n] < 0 {
				last[n] = i
			}
		}
	}
	return steps, last
}

// inputOf returns the number of the result an input names (Filter Effects 1,
// 8.3): with none, or the name of no earlier primitive, the previous result, the
// source for the first.
func inputOf(name string, names map[string]int, previous int) int {
	switch name {
	case "SourceGraphic":
		return readsSource
	case "SourceAlpha":
		return readsAlpha
	case "BackgroundImage", "BackgroundAlpha", "FillPaint", "StrokePaint":
		return readsNothing
	}
	if n, ok := names[name]; ok {
		return n
	}
	return previous
}

// fresult is the result of one primitive: a surface over the whole
// filter region, its subregion in pixels, outside which it is
// transparent, and the colour space of its colours.
type fresult struct {
	s      *effect.Surface
	rect   image.Rectangle
	linear bool
}

// filterPass is one run of a graph, as its primitives see it. It holds a
// surface no longer than a later primitive reads it, and draws the next one
// into it.
type filterPass struct {
	// k is the pixels of a user unit, (ox, oy) the corner of the first one,
	// and region the filter region in pixels.
	k, ox, oy float64
	region    image.Rectangle
	// src is the source graphic, whose grid the results share. The caller of
	// the run releases it.
	src *effect.Surface
	// results are what is read by number, nil before it is drawn and after its
	// last use, and last the last step to read each.
	results []*fresult
	last    []int
	// at is the step being drawn, and step its number.
	at   *filterStep
	step int
	// own are the surfaces of the step being drawn, its result among them, and
	// spare one that no step holds.
	own   []*effect.Surface
	spare *effect.Surface
}

// px returns the pixels a rectangle of user units touches.
func (pass *filterPass) px(x, y, w, h float64) image.Rectangle {
	src, k := pass.src, pass.k
	x0 := int(math.Floor(min(max(float64((x-pass.ox)*k), -1), float64(src.W+1))))         // fits int: clamped to the surface
	y0 := int(math.Floor(min(max(float64((y-pass.oy)*k), -1), float64(src.H+1))))         // fits int: clamped to the surface
	x1 := int(math.Ceil(min(max(float64(float64(x+w-pass.ox)*k), -1), float64(src.W+1)))) // fits int: clamped to the surface
	y1 := int(math.Ceil(min(max(float64(float64(y+h-pass.oy)*k), -1), float64(src.H+1)))) // fits int: clamped to the surface
	return image.Rect(x0, y0, x1, y1).Intersect(image.Rect(0, 0, src.W, src.H))
}

// take returns a surface that holds the pixels of the last one given back.
func (pass *filterPass) take(ctx context.Context) (*effect.Surface, error) {
	if s := pass.spare; s != nil {
		pass.spare = nil
		return s, nil
	}
	return effect.New(ctx, effect.RGBA, pass.src.W, pass.src.H, pass.src.Grid)
}

// fresh returns a transparent surface of the step.
func (pass *filterPass) fresh(ctx context.Context) (*effect.Surface, error) {
	s, err := pass.take(ctx)
	if err != nil {
		return nil, err
	}
	clear(s.Pix)
	pass.own = append(pass.own, s)
	return s, nil
}

// give gives s back, which no step reads any more.
func (pass *filterPass) give(s *effect.Surface) {
	if pass.spare == nil {
		pass.spare = s
		return
	}
	s.Release()
}

// input returns the input i of the step, whose surface the step only reads.
func (pass *filterPass) input(ctx context.Context, i int) (*fresult, error) {
	n := pass.at.in[i]
	if n == readsNothing {
		s, err := pass.fresh(ctx)
		return &fresult{s: s, rect: pass.region}, err
	}
	if n == readsAlpha && pass.results[n] == nil {
		a, err := pass.take(ctx)
		if err != nil {
			return nil, err
		}
		pass.results[n] = &fresult{s: a, rect: pass.region}
		for i := 0; i < len(a.Pix); i += 4 {
			a.Pix[i], a.Pix[i+1], a.Pix[i+2], a.Pix[i+3] = 0, 0, 0, pass.src.Pix[i+3]
		}
	}
	return pass.results[n], nil
}

// in returns the surface of the input i of the step in the color space linear
// asks, and its subregion. The step only reads the surface when read says so,
// and draws into it otherwise: a copy, unless no one else reads it.
func (pass *filterPass) in(ctx context.Context, i int, linear, read bool) (*effect.Surface, image.Rectangle, error) {
	res, err := pass.input(ctx, i)
	if err != nil {
		return nil, image.Rectangle{}, err
	}
	n := pass.at.in[i]
	if n == readsNothing || read && res.linear == linear {
		// Transparent is the same in both color spaces.
		return res.s, res.rect, nil
	}
	s := res.s
	if n != readsSource && pass.last[n] == pass.step && !slices.Contains(pass.at.in[i+1:], n) && !slices.Contains(pass.at.in[:i], n) {
		pass.results[n] = nil
	} else {
		if s, err = pass.take(ctx); err != nil {
			return nil, image.Rectangle{}, err
		}
		copy(s.Pix, res.s.Pix)
	}
	pass.own = append(pass.own, s)
	return s, res.rect, convertSpace(ctx, s, res.linear, linear)
}

// done gives back the surface s of the step before its end, which keeps one it
// only reads.
func (pass *filterPass) done(s *effect.Surface) {
	if i := slices.Index(pass.own, s); i >= 0 {
		pass.own = slices.Delete(pass.own, i, i+1)
		pass.give(s)
	}
}

// end keeps res as the result of the step, and gives back every surface no later
// step reads.
func (pass *filterPass) end(res *fresult) {
	for _, s := range pass.own {
		if s != res.s {
			pass.give(s)
		}
	}
	pass.own = pass.own[:0]
	pass.results[firstResult+pass.step] = res
	for _, n := range pass.at.in {
		if n > readsSource && pass.last[n] == pass.step && pass.results[n] != nil {
			pass.give(pass.results[n].s)
			pass.results[n] = nil
		}
	}
}

// release gives back every surface the run holds.
func (pass *filterPass) release() {
	for _, res := range pass.results[readsAlpha:] {
		if res != nil {
			res.s.Release()
		}
	}
	for _, s := range pass.own {
		s.Release()
	}
	if pass.spare != nil {
		pass.spare.Release()
	}
}

// run applies the graph to the source graphic src, an RGBA surface of k
// pixels a user unit whose pixel (0, 0) has its corner at (ox, oy) in
// user units, and returns the result in sRGB (Filter Effects 1, 8 and 9).
// The caller releases src; the result is new.
func (g *filterGraph) run(ctx context.Context, src *effect.Surface, k, ox, oy float64) (*effect.Surface, error) {
	if len(g.steps) == 0 {
		// A filter of no primitive draws nothing (Filter Effects 1, 8.3).
		return effect.New(ctx, effect.RGBA, src.W, src.H, src.Grid)
	}
	pass := &filterPass{k: k, ox: ox, oy: oy, src: src, results: make([]*fresult, firstResult+len(g.steps)), last: g.last}
	defer pass.release()
	pass.region = pass.px(g.x, g.y, g.w, g.h)
	pass.results[readsSource] = &fresult{s: src, rect: pass.region}
	for i := range g.steps {
		pass.at, pass.step = &g.steps[i], i
		if !pass.at.drawn {
			continue
		}
		p, name := pass.at.p, pass.at.name
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ps := g.r.styleOf(p)
		res := &fresult{linear: !ps.sRGBFilters}
		var err error
		if pixelPrims[name] {
			res, err = g.pixelPrimitive(ctx, p, name, ps, res.linear, pass)
		} else {
			res.s, res.rect, err = g.primitive(ctx, p, name, ps, res.linear, pass)
		}
		if err != nil {
			return nil, err
		}
		res.rect = g.subregion(p, res.rect, pass)
		clearOutside(res.s, res.rect)
		pass.end(res)
	}
	at := len(pass.results) - 1
	out := pass.results[at]
	if err := convertSpace(ctx, out.s, out.linear, false); err != nil {
		return nil, err
	}
	pass.results[at] = nil // the caller's: not released with the others
	return out.s, nil
}
