package svg

import (
	"bytes"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// elementCost is what one element of a parsed drawing costs the
// conversion's memory budget for as long as its [Document] lives: its node
// of the parsed tree, 112 bytes on a 64-bit platform, its slots in the
// document's indexes, its parsed declarations and its computed style once
// drawn. What a drawing's rendering holds is charged apart, by the page
// that holds it.
//
// # Corpus evidence
//
//   - probe, svg: 20,000 elements of each kind, parsed and drawn once at
//     the default size, hold 177 bytes of live heap an empty g, 577 a rect
//     of five attributes and 988 a circle of a style attribute, rendering
//     included (TestTreeCostCoversTheTree).
const elementCost = 384

// attrCost is what one attribute of a parsed drawing costs the
// conversion's memory budget: its three strings' headers, 48 bytes, twice
// over for the room a growing slice leaves, and the tokenizer's span of
// it while its element is read. Its name and value are charged by the
// byte.
//
// # Corpus evidence
//
//   - probe, svg: one element of 400,000 attributes peaks at 238 bytes of
//     live heap an attribute while it is parsed, the slices of its
//     attributes growing.
const attrCost = 128

// textNodeCost is what one text or comment node of a parsed drawing costs
// the conversion's memory budget: its node. Its characters are charged by
// the byte.
const textNodeCost = 128

// treeCost returns what the tree the HTML parser builds of the SVG text
// data holds ([elementCost], [attrCost], [textNodeCost] and the bytes of
// its text and attributes), read with the parser's tokenizer, which
// holds no token: the charge comes before the tree is built.
func treeCost(data []byte) int64 {
	z := html.NewTokenizer(bytes.NewReader(data))
	var cost int64
	for {
		switch z.Next() {
		case html.ErrorToken:
			return cost
		case html.StartTagToken, html.SelfClosingTagToken:
			cost += elementCost
			for more := true; more; {
				var k, v []byte
				k, v, more = z.TagAttr()
				if k == nil && !more {
					break
				}
				cost += attrCost + int64(len(k)+len(v))
			}
		case html.TextToken, html.CommentToken:
			cost += textNodeCost + int64(len(z.Raw()))
		case html.EndTagToken, html.DoctypeToken:
		}
	}
}

// What the rest of a drawing costs the conversion's memory budget, in
// bytes on a 64-bit platform with the room growing slices leave.
const (
	// styleCost is one computed style a [Document] keeps, and its map entry.
	styleCost = 960
	// styleEntryCost is the map entry of an element that has its parent's.
	styleEntryCost = 64
	// lengthCost is what a byte of a list of lengths costs at most: a length
	// takes two, "1 ".
	lengthCost = 16
	// pointsCost is what a byte of the points of a polyline costs at most:
	// a point takes four, "1 1 ", its two numbers and its path operator.
	pointsCost = 24
	// textCharCost is one character of a text element while its text is
	// laid out.
	textCharCost = 128
	// clusterCost is one [textCluster] while its text is drawn, glyphCost a
	// glyph a textLength moves, and textCellCost one [textCell], a run of its
	// own.
	clusterCost  = 96
	glyphCost    = 24
	textCellCost = 384
	// segmentCost is one straight segment of a path a text is set along.
	segmentCost = 96
	// markedCost is one operator of a path that carries markers: its
	// segment, its directions and its vertex.
	markedCost = 200
	// gradientCost is one gradient a rendering keeps, its attributes and map
	// entry, and gradientStopCost one of its stop elements with its color.
	gradientCost     = 1024
	gradientStopCost = 64
	// regionCost is one link region, its strings aside.
	regionCost = 96
	// clipRegionCost is one region of a clip path, its paths aside.
	clipRegionCost = 48
	// strokeBoxCost is one stroke bounding box a rendering keeps, and its map
	// entry.
	strokeBoxCost = 224
	// repeatCost is what the conversion is charged, until it ends, for each
	// element its drawings repeat past what the source pays for
	// ([Page.visit]). Uses of uses, and markers of markers, repeat a few
	// elements a number of times that grows as a power of the source's
	// length, in one drawing or from one to the next. An element written
	// out costs as much, its node and what it paints. The default budget
	// allows a million, a third of a second of drawing where they paint
	// nothing.
	repeatCost = 1024
)

// What a source pays for of the elements its drawings visit: 16 times each of
// its elements and each byte of its SVG texts, which are drawn more than once,
// at several sizes and for their bounding boxes, and one for each byte of their
// attributes, where the vertices that carry markers and the references are.
// freeVisits are those of any source, and of each drawing at another size.
//
// A character of a text that is measured, or that paints nothing, counts as an
// element visited: what a text paints is charged where it is kept.
//
// # Corpus evidence
//
//   - probe, html: laying out a character takes 270 nanoseconds, an element
//     that paints nothing 330.
const (
	elementVisits = 16
	freeVisits    = 1 << 16
)

// opsPerVisit is how many operators of an outline read and not painted count as
// an element visited: a use, or a marker at each vertex of a path, repeats a
// shape that paints nothing, and its operators, as it does an element.
//
// # Corpus evidence
//
//   - probe, html: reading an operator takes 20 nanoseconds, and 130 where it
//     carries markers; an element that paints nothing takes 330.
const opsPerVisit = 4

// visitsPerStep is how many elements visited a step of a CSS animation counts
// as, past the first [freeSteps] of an element, in each copy use elements draw
// of it.
//
// # Corpus evidence
//
//   - probe, svg: adding a color to the one below takes 6 microseconds, and 20
//     with the memory it lets go; an element that paints nothing takes 330
//     nanoseconds.
const (
	visitsPerStep = 16
	freeSteps     = 16
)

// sourceVisits returns how many elements the drawings of the document that
// holds root may visit before they are charged.
func sourceVisits(root *html.Node) int64 {
	for root.Parent != nil {
		root = root.Parent
	}
	n := int64(freeVisits)
	for d := range root.Descendants() {
		if d.Type == html.TextNode && d.Parent.Namespace == "svg" {
			n += elementVisits * int64(len(d.Data))
		}
		if d.Type != html.ElementNode {
			continue
		}
		n += elementVisits
		for i := range d.Attr {
			n += int64(len(d.Attr[i].Val))
		}
	}
	return n
}

// visit counts n elements more that the drawings of p visit, root being one's,
// and returns how many of them are charged [repeatCost].
func (p *Page) visit(root *html.Node, n int64) int64 {
	if p.whole != nil {
		p = p.whole
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.visited
	p.visited += n
	if p.visited <= freeVisits {
		return 0
	}
	if p.paid == 0 {
		p.paid = sourceVisits(root)
	}
	return max(p.visited, p.paid) - max(before, p.paid)
}

// chargeStep is how many operators, bytes or segments a rendering makes
// before it charges them on its own account: what holds fewer is charged as
// it is drawn.
const chargeStep = 4096

// svgName is what a refusal calls the memory of a drawing.
const svgName = "an SVG drawing"

// repeatsName is what a refusal calls the elements charged [repeatCost].
const repeatsName = "the elements SVG drawings repeat"

// hold charges n bytes the document keeps: a refusal ends the conversion.
func (d *Document) hold(n int64) {
	if d.mem.Take(1, n, svgName) {
		d.held.Add(n)
	}
}

// release gives back what [Document.hold] charged: nothing keeps d.
func (d *Document) release() { d.mem.Release(d.held.Swap(0)) }

// repeats counts n elements more that the drawing visits outside a rendering
// ([Page.visit]): a refusal ends the conversion.
func (d *Document) repeats(n int) {
	d.mem.Take(d.page.visit(d.root, int64(n)), repeatCost, repeatsName)
}

// hold charges count units of cost bytes that the drawing keeps, and
// reports whether drawing goes on.
func (r *renderer) hold(count int, cost int64) bool {
	if !r.charge(int64(count), cost, svgName) {
		return false
	}
	r.held += int64(max(count, 0)) * cost // fits int64: the budget took it, or there is none to give it back to
	return true
}

// discard gives back what the drawing was charged to keep: nothing keeps it.
func (r *renderer) discard() {
	r.d.mem.Release(r.held)
	r.held = 0
}

// charge is [renderer.hold] for what a refusal calls what.
func (r *renderer) charge(count, cost int64, what string) bool {
	if r.full {
		return false
	}
	if err := r.d.mem.ChargeUnits(count, cost, what); err != nil {
		r.err, r.full = err, true
		return false
	}
	return true
}

// pass charges count units of cost bytes that the rendering holds until it
// ends ([renderer.end]), and reports whether drawing goes on: the context's
// end stops it too.
func (r *renderer) pass(count int, cost int64) bool {
	if !r.charge(int64(count), cost, svgName) {
		return false
	}
	r.passing += int64(count) * cost
	r.full = r.ctx.Err() != nil
	return !r.full
}

// settleVisits charges the elements visited since the last call
// ([Page.visit]). A drawing drawn again, at another size, counts those past
// [freeVisits] alone, unless the size styles each of them anew.
func (r *renderer) settleVisits() bool {
	due := int64(r.count)
	if r.drawn.drawn && !r.drawn.resized {
		due -= freeVisits
	}
	if due -= r.settled; due <= 0 {
		return !r.full
	}
	r.settled += due
	return r.charge(r.drawn.page.visit(r.drawn.root, due), repeatCost, repeatsName)
}

// tick counts n operations that nothing charges, and reports whether
// drawing goes on: it looks at the context every [chargeStep] of them.
func (r *renderer) tick(n int) bool {
	if r.ticks += n; r.ticks >= chargeStep {
		r.ticks = 0
		r.full = r.full || r.ctx.Err() != nil
	}
	return !r.full
}

// end counts the last elements visited, and gives back what the rendering held
// for its own time.
func (r *renderer) end() {
	r.settleVisits()
	r.d.mem.Release(r.passing)
	r.passing = 0
}

// fail ends the drawing and the conversion with err.
func (r *renderer) fail(err error) {
	r.err, r.full = r.d.mem.Refuse(err), true
}

// enter goes one element deeper, and reports whether
// [models.Limits.MaxConvertDepth] allows it: past it the conversion ends.
// The elements a use, a marker, a mask, a pattern or a clip path draws count
// where they are drawn. The caller calls leave when it returns.
func (r *renderer) enter() bool {
	if limit := r.d.mem.Limits().MaxConvertDepth; r.depth >= limit {
		r.fail(limits.TooDeep(limit))
		return false
	}
	r.depth++
	return true
}

func (r *renderer) leave() { r.depth-- }

// groupHeld returns what a group clipped to clip holds, its content aside.
func groupHeld(clip *typeset.Path) int64 {
	return typeset.FragmentCost(&typeset.Group{Clip: clip})
}
