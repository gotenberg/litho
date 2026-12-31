package surface

import (
	"slices"
	"sync"
)

// maxPooledBuffers bounds the buffers a [Pool] keeps between uses. Anti-DoS
// guard, not spec-mandated: each buffer may hold a whole page at the render
// pixel budget, so the bound caps the memory a pool keeps idle. 8 holds the
// rasters of a transparency group and of the soft mask it is composited
// through, four each, which are released together. Idle buffers do not raise the
// peak: those of one size were all in use at once before they were released.
const maxPooledBuffers = 8

// Pool keeps the pixel buffers of rasters a caller is done with, so the next
// rasters of the same size reuse them: a caller that draws page after page
// at one size allocates their rasters once, rather than asking the runtime
// for, and the garbage collector to reclaim, a page's memory for each. A
// buffer taken from the pool is zeroed, so a raster made on one is the
// raster made without it.
//
// A Pool is safe for concurrent use. The zero value is an empty pool.
type Pool struct {
	mu   sync.Mutex
	free [][]float32
}

// get returns a zeroed buffer of n values, reused when the pool holds one of
// that length. When it holds none, it lets go of the buffers it holds: the
// caller has moved on to rasters of another size, which they do not fit, and
// kept they would double what the caller holds.
func (p *Pool) get(n int) []float32 {
	if p != nil {
		p.mu.Lock()
		for i, b := range p.free {
			if len(b) == n {
				p.free = slices.Delete(p.free, i, i+1)
				p.mu.Unlock()
				clear(b)
				return b
			}
		}
		clear(p.free)
		p.free = p.free[:0]
		p.mu.Unlock()
	}
	return make([]float32, n)
}

// Release hands the pixels of rasters the caller no longer reads to the
// pool. Nothing may read or write them afterwards: the next raster made on
// the pool may hold them. The pool keeps at most maxPooledBuffers buffers: a
// further one takes the place of the one released longest ago. An empty buffer
// is not kept, and a nil pool keeps none.
func (p *Pool) Release(buffers ...[]float32) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, b := range buffers {
		if len(b) == 0 {
			continue
		}
		if len(p.free) >= maxPooledBuffers {
			// Delete clears the slot it frees; slicing the first buffer off
			// would keep it alive in the array under the slice.
			p.free = slices.Delete(p.free, 0, 1)
		}
		p.free = append(p.free, b)
	}
}

// Shrink lets go of the buffers released longest ago until those kept hold at
// most values values. A nil pool holds none.
func (p *Pool) Shrink(values int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var held int64
	first := len(p.free)
	for first > 0 && held+int64(len(p.free[first-1])) <= values {
		first--
		held += int64(len(p.free[first]))
	}
	p.free = slices.Delete(p.free, 0, first)
}

// NewMask returns the mask [NewMask] makes, its values taken from the pool as
// [Pool.NewPlane] takes a plane's.
func (p *Pool) NewMask(width, height int, maxPixels int64) (*Mask, error) {
	if err := checkSize(width, height, maxPixels); err != nil {
		return nil, err
	}
	return &Mask{Width: width, Height: height, A: p.get(width * height)}, nil // fits int: w*h <= maxPixels by checkSize; callers pass MaxRenderPixels (MaxInt/16)
}

// NewValues returns n zeros in a slice the caller owns, taken from the pool as
// [Pool.NewPlane] takes a plane's pixels.
func (p *Pool) NewValues(n int) []float32 { return p.get(n) }

// NewPlane returns the plane [NewPlane] makes, its pixels taken from the pool
// when it holds a buffer of their size. When it holds none, it allocates them
// and lets go of every buffer it holds. A nil pool allocates them.
func (p *Pool) NewPlane(width, height, channels int, maxPixels int64) (*Plane, error) {
	plane, err := newPlaneHeader(width, height, channels, maxPixels)
	if err != nil {
		return nil, err
	}
	plane.Pix = p.get((channels + 1) * width * height)
	return plane, nil
}
