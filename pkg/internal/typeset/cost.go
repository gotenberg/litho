package typeset

// The costs below are what the fragments of a page hold on the heap, which
// [ContentCost] adds up. Each counts the fragment's struct in its
// allocation size class and its slot in the slice that holds it; what a
// fragment points to that its page shares with others (a [Face], an
// [ImageSource], a [StructElem]) is charged where it is made.
//
// # Corpus evidence
//
//   - probe, html: 2,000 boxes of a gradient tiled every 10 px paint 16,000
//     shaded paths of five operators, 530 bytes each with their shading;
//     20,000 bordered paragraphs paint 20,000 rings of ten operators, 664
//     bytes each, and 20,000 runs of one word, 355 bytes each with their
//     glyphs.
const (
	// fragmentSlotCost is the interface value that holds a fragment in its
	// page's or its group's content.
	fragmentSlotCost = 16
	// pathCost is a [Path] and its [Fill], 56 bytes each on a 64-bit
	// platform in allocations of 64.
	pathCost = 128
	// pathOpCost is one [PathOp], 56 bytes, with the slack of its slice's
	// size class.
	pathOpCost = 64
	// strokeCost is a [Stroke], 88 bytes in an allocation of 96.
	strokeCost = 96
	// dashCost is one entry of a [Stroke]'s dash array.
	dashCost = 8
	// shadingCost is a [Shading], 128 bytes, copied for each placement of
	// a gradient.
	shadingCost = 128
	// stopCost is one [ColorStop], 40 bytes in a slice whose size class
	// rounds it up.
	stopCost = 48
	// colorCost is one entry of a [Text]'s palette.
	colorCost = 32
	// imageCost is an [Image], 56 bytes in an allocation of 64, with slack.
	imageCost = 72
	// groupCost is a [Group], 112 bytes on a 64-bit platform.
	groupCost = 112
	// transparencyCost is a [TransparencyGroup] and its [SoftMask], 16
	// and 32 bytes.
	transparencyCost = 48
	// tilingCost is a [Tiling], 128 bytes, its content aside.
	tilingCost = 128
)

// ContentCost returns what content holds on the heap, nested groups, soft
// masks and pattern cells included, as the costs above count it: a [Text]
// run counts its slot and its palette, the run and its glyphs being
// charged as glyph runs ([TextHeld]). A converter that keeps pages charges it to
// the conversion's budget while it holds them. Groups nested past
// [maxGroupDepth] are not counted: Validate refuses them.
func ContentCost(content []Fragment) int64 {
	type item struct {
		frags []Fragment
		depth int
	}
	var n int64
	stack := []item{{frags: content}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, f := range it.frags {
			n += fragmentSlotCost
			g, ok := f.(*Group)
			if !ok {
				n += leafHeld(f)
				if t := tilingOf(f); t != nil && it.depth < maxGroupDepth {
					stack = append(stack, item{frags: t.Content, depth: it.depth + 1})
				}
				continue
			}
			if g == nil {
				continue
			}
			n += groupCost + pathHeld(g.Clip)
			if it.depth >= maxGroupDepth {
				continue
			}
			stack = append(stack, item{frags: g.Content, depth: it.depth + 1})
			if tg := g.Transparency; tg != nil {
				n += transparencyCost
				if tg.Mask != nil {
					stack = append(stack, item{frags: tg.Mask.Content, depth: it.depth + 1})
				}
			}
		}
	}
	return n
}

// FragmentCost returns what the fragment f holds on the heap, its slot in
// the content that holds it included, as [ContentCost] counts it.
func FragmentCost(f Fragment) int64 {
	if g, ok := f.(*Group); ok && g != nil || tilingOf(f) != nil {
		return ContentCost([]Fragment{f})
	}
	return fragmentSlotCost + leafHeld(f)
}

// tilingOf returns the tiling pattern f fills with, nil for none.
func tilingOf(f Fragment) *Tiling {
	if p, ok := f.(*Path); ok && p != nil && p.Fill != nil {
		return p.Fill.Tiling
	}
	return nil
}

// leafHeld returns what the fragment f, not a group, holds besides its
// slot; 0 for a nil one.
func leafHeld(f Fragment) int64 {
	switch f := f.(type) {
	case *Text:
		if f != nil {
			return int64(len(f.Palette))*colorCost + strokeHeld(f.Outline)
		}
	case *Image:
		if f != nil {
			return imageCost
		}
	case *Path:
		return pathHeld(f)
	}
	return 0
}

// StopsCost returns what a list of n gradient stops holds on the heap.
func StopsCost(n int) int64 { return int64(n) * stopCost }

// PathOpsCost returns what n construction operators hold on the heap.
func PathOpsCost(n int) int64 { return int64(n) * pathOpCost }

// pathHeld returns what the path p holds, 0 for nil.
func pathHeld(p *Path) int64 {
	if p == nil {
		return 0
	}
	n := pathCost + int64(len(p.Ops))*pathOpCost
	if p.Fill != nil && p.Fill.Shading != nil {
		n += shadingCost + StopsCost(len(p.Fill.Shading.Stops))
	}
	if p.Fill != nil && p.Fill.Tiling != nil {
		n += tilingCost
	}
	return n + strokeHeld(p.Stroke)
}

// strokeHeld returns what the stroke s holds, 0 for nil.
func strokeHeld(s *Stroke) int64 {
	if s == nil {
		return 0
	}
	return strokeCost + int64(len(s.Dash))*dashCost
}
