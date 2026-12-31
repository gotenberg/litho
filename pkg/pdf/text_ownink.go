package pdf

import (
	"context"
	"fmt"
	"image"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
	"github.com/gotenberg/litho/pkg/models"
)

// sceneOriginSlack is how far apart, in device pixels, the origin the
// renderer shows a glyph at and the one text extraction reads for it may lie
// and still name one glyph. Not spec-mandated: both carry the text position
// through the text rendering matrix and the CTM (ISO 32000-1, 9.4.4), and
// differ by the rounding of that arithmetic alone; at [sceneDPI] a hundredth
// of a pixel is a hundredth of a point, far below the advance of any glyph
// set apart from another.
const sceneOriginSlack = 0.01

// inkVerdict is what [textScene.judgeOwnInk] finds of one run.
type inkVerdict uint8

const (
	// inkUnseen is a run whose removal changes no pixel of its glyph boxes.
	inkUnseen inkVerdict = iota
	// inkSeen is a run whose own ink marks the page.
	inkSeen
	// inkUnjudged is a run the judgement cannot settle: one with no glyph
	// box, and one none of whose glyphs the renderer shows where text
	// extraction places them.
	inkUnjudged
)

// ownInkOptions is what a caller of [textScene.judgeOwnInk] sets beside the
// runs it judges.
type ownInkOptions struct {
	// omit is the content every drawing leaves out besides the runs judged:
	// none for the page as a viewer shows it, all but text for the runs
	// drawn with nothing else.
	omit models.RenderContent
	// under, when not nil, is told each pixel the own ink of seen run k
	// marks, with the colours, RGB in their three bytes, the page shows there
	// drawn whole, with, and without the run, without: what lies under the
	// run's glyphs, the page's other text included.
	under func(k int, with, without []byte)
	// omitClip leaves the runs judged out of the text clip too
	// ([page.Options.OmitGlyphClip]), so a glyph in a clipping mode, 4 to 7
	// (ISO 32000-1, 9.3.6, Table 106), shows by what its clip lets through
	// as well as by what it paints.
	omitClip bool
}

// glyphPlaces groups the glyphs of a scene by the place they are drawn at:
// glyphs whose origins lie within [sceneOriginSlack] of one another share a
// place, in the order the content shows them. A renderer's glyph is known by
// its origin alone ([page.Options.OmitGlyph]), which names a place, and
// several glyphs may be drawn at one, a symbol built of a dark shape and a
// white sign over it, or a hidden copy of a word under another; the k-th
// glyph the renderer shows at a place is the k-th glyph shown there, since
// both read the content in its order.
//
// # Corpus evidence
//
//   - All corpora: 142,185 places hold a judged glyph among several, 54 of
//     them with a count the renderer and extraction disagree on.
//   - pdfjs bug1146106.pdf: white weather signs over blue squares, at one
//     origin, read white on white; judged on their squares, all 14 pass.
//   - pdfjs issue9186.pdf: zero-width spaces at the origin of the letters
//     after them no longer show by the letters' ink.
//   - govdocs/pdf thread_000_000208.pdf: a heading filled and drawn again in mode
//     7 to clip an image; the fill copy, painted over by the image, shows no
//     ink of its own.
type glyphPlaces struct {
	at      *boxIndex
	of      []int
	members [][]int
}

// places returns the places of every glyph of s, at the geometry s draws at.
func (s *textScene) places() *glyphPlaces {
	origins := make([][4]float64, len(s.elements))
	for i, el := range s.elements {
		p := s.geo.Matrix.Apply(geom.Point{X: el.X, Y: el.Y})
		origins[i] = [4]float64{p.X, p.Y, p.X, p.Y}
	}
	g := &glyphPlaces{at: newBoxIndex(origins), of: make([]int, len(s.elements))}
	var counts []int
	for i, o := range origins {
		c, ok := g.place(geom.Point{X: o[0], Y: o[1]})
		if !ok {
			c = len(counts)
			counts = append(counts, 0)
		}
		g.of[i] = c
		counts[c]++
		g.at.addTo(i + 1)
	}
	// The glyphs of every place share one slice, each place the length of its
	// own.
	g.members = make([][]int, len(counts))
	all := make([]int, len(origins))
	for c, n := range counts {
		g.members[c], all = all[:0:n], all[n:]
	}
	for i, c := range g.of {
		g.members[c] = append(g.members[c], i)
	}
	return g
}

// place returns the place of the glyph a renderer shows at origin p, or
// false when no glyph of the scene lies there.
func (g *glyphPlaces) place(p geom.Point) (int, bool) {
	e, ok := g.at.nearest(p, sceneOriginSlack)
	if !ok {
		return 0, false
	}
	return g.of[e], true
}

// counter returns a [page.Options.OmitGlyph] that leaves every glyph in and
// counts, in drawn, the glyphs the renderer shows at each place.
func (g *glyphPlaces) counter(drawn []int) func(geom.Point) bool {
	return func(p geom.Point) bool {
		if c, ok := g.place(p); ok {
			drawn[c]++
		}
		return false
	}
}

// glyphOmitter leaves out of a drawing the glyphs omit marks, each known by
// its place and its rank there ([glyphPlaces]). drawn counts the glyphs the
// renderer showed at each place in the drawing of the whole page: where it
// is the count of the scene's glyphs there, the k-th glyph shown is the k-th
// the scene holds, and only a glyph omit marks leaves; where the two counts
// differ, a glyph the renderer leaves undrawn (in an optional content group
// that is off, under a font that does not load) or shows that extraction
// does not place, the ranks do not line up, and every glyph shown at a place
// holding a marked glyph leaves. hits, when not nil, marks each glyph the
// drawing left out.
type glyphOmitter struct {
	places *glyphPlaces
	drawn  []int
	omit   []bool
	shown  []int
	hits   []bool
	// marked holds, for each place whose counts differ that a glyph was shown
	// at, whether it holds a marked glyph.
	marked map[int]bool
}

// newGlyphOmitter returns the omitter that leaves out the glyphs idx names.
func newGlyphOmitter(places *glyphPlaces, drawn []int, idx []int, hits []bool) *glyphOmitter {
	o := &glyphOmitter{places: places, drawn: drawn, omit: make([]bool, len(places.of)), shown: make([]int, len(drawn)), hits: hits}
	for _, i := range idx {
		o.omit[i] = true
	}
	return o
}

// omitGlyph is the [page.Options.OmitGlyph] of the drawing. The renderer
// calls it on one goroutine of its own, in content order.
func (o *glyphOmitter) omitGlyph(p geom.Point) bool {
	c, ok := o.places.place(p)
	if !ok {
		return false
	}
	k := o.shown[c]
	o.shown[c]++
	members := o.places.members[c]
	if o.drawn[c] == len(members) && k < len(members) {
		i := members[k]
		if o.omit[i] && o.hits != nil {
			o.hits[i] = true
		}
		return o.omit[i]
	}
	// Every glyph shown there is answered alike, so the glyphs of the place are
	// read once.
	found, known := o.marked[c]
	if known {
		return found
	}
	for _, i := range members {
		if o.omit[i] {
			found = true
			if o.hits != nil {
				o.hits[i] = true
			}
		}
	}
	if o.marked == nil {
		o.marked = make(map[int]bool)
	}
	o.marked[c] = found
	return found
}

// misranked reports, once the drawing is done, that glyph i lies at a place
// holding several glyphs whose ranks the drawing did not keep: the renderer
// showed a different count of glyphs there than in the drawing of the whole
// page, a form XObject a smaller [page.Options.Within] skips holding some of
// them, so what it left out there need not be glyph i's own ink.
func (o *glyphOmitter) misranked(i int) bool {
	c := o.places.of[i]
	n := len(o.places.members[c])
	return n > 1 && o.drawn[c] == n && o.shown[c] != n
}

// rasterPixelBytes is what a pixel of the raster a page is drawn on takes: a
// float32 for each channel and its alpha.
const rasterPixelBytes = 4 * 4

// glyphDrawing is what the drawings of one [textScene.judgeOwnInk] share: the
// places of the scene's glyphs, the count of glyphs the drawing of the whole
// page showed at each, the decoded resources, the raster they draw on one after
// another, the pixel budget, and the work of the drawings so far.
type glyphDrawing struct {
	places *glyphPlaces
	drawn  []int
	shared *page.Shared
	pool   *surface.Pool
	budget int64
	spent  *int64
}

// showsOwnInk reports, parallel to runs, whether each run of pg's glyphs
// shows by its own ink over the page as a viewer shows it
// ([textScene.judgeOwnInk]). A run the judgement cannot settle counts as
// unseen: redaction refuses over it and white text keeps its invisibility,
// the answers that leak and invent nothing.
func (s *textScene) showsOwnInk(ctx context.Context, r *Reader, pg *document.Page, region [4]float64, runs [][]int) ([]bool, error) {
	verdicts, err := s.judgeOwnInk(ctx, r, pg, region, runs, ownInkOptions{})
	if err != nil {
		return nil, err
	}
	seen := make([]bool, len(runs))
	for k, v := range verdicts {
		seen[k] = v == inkSeen
	}
	return seen, nil
}

// judgeOwnInk judges, parallel to runs, whether each run of pg's glyphs
// shows by its own ink: whether the page drawn without the run differs from
// the page drawn whole at a pixel inside the run's glyph boxes. A pixel is
// the run's when removing the run changes it, whatever other glyph's box
// also holds it, so a word shows where it marks the page even under the box
// of a larger glyph that leaves it uncovered. A run a later opaque fill, an
// image or other text paints over changes nothing removed, and does not show
// (ISO 32000-1, 8.2: later marks paint over earlier ones); nor does text
// drawn in the colour of what lies under it, white on a white rectangle among
// it.
//
// The page is drawn whole and without every run judged, both at [sceneDPI]
// over the runs' glyph boxes alone ([page.Options.Within]) and both leaving
// out what o omits; a run whose removal changes a pixel no other judged
// run's box holds shows. A run whose changed pixels all lie under another
// judged run's box is drawn without it and the runs that share no pixel
// with it alone, in as many such drawings as the runs take ([runGroups]). One
// none of whose glyphs the renderer shows where text extraction places them is
// left unjudged. A glyph leaves a drawing as itself, by its place and its rank
// there ([glyphPlaces]), so another glyph drawn at its origin, the dark
// shape under a white sign or a visible word over a hidden copy, stays in.
// region frames the drawing as [textScene.frame] frames it. It
// fails when the page cannot be drawn, or when its drawings together take more
// work than one render may ([page.Options.Spent]).
func (s *textScene) judgeOwnInk(ctx context.Context, r *Reader, pg *document.Page, region [4]float64, runs [][]int, o ownInkOptions) ([]inkVerdict, error) {
	verdicts := make([]inkVerdict, len(runs))
	judged := make([]bool, len(s.elements))
	var all []int
	for _, run := range runs {
		for _, i := range run {
			if s.elements[i].InkBox != [4]float64{} && !judged[i] {
				judged[i] = true
				all = append(all, i)
			}
		}
	}
	if len(all) == 0 {
		for k := range verdicts {
			verdicts[k] = inkUnjudged
		}
		return verdicts, nil
	}
	pg, box, err := s.frame(pg, region)
	if err != nil {
		return nil, err
	}
	s.rects = make([]image.Rectangle, len(s.elements))
	for _, i := range all {
		s.rects[i] = s.pixelRect(s.elements[i].InkBox)
	}
	budget := limits.WithDefaults(r.doc.Limits()).MaxRenderPixels
	within, err := s.inkMask(ctx, all, budget)
	if err != nil {
		return nil, err
	}
	shared, spent, pool := page.NewShared(budget), new(int64), &surface.Pool{}
	raster := int64(s.geo.Width) * int64(s.geo.Height) * rasterPixelBytes
	if err := limits.HoldMore(ctx, raster); err != nil {
		return nil, err
	}
	defer limits.GiveBack(ctx, raster)
	places := s.places()
	drawn := make([]int, len(places.members))
	if s.with, err = s.render(ctx, r, pg, box, page.Options{Omit: o.omit, Within: within, Shared: shared, Pool: pool, Spent: spent, OmitGlyph: places.counter(drawn)}); err != nil {
		return nil, fmt.Errorf("drawing the page: %w", err)
	}
	if b := s.with.Bounds(); b.Dx() != s.geo.Width || b.Dy() != s.geo.Height {
		return nil, fmt.Errorf("page drawn as %v, its geometry %dx%d", b, s.geo.Width, s.geo.Height)
	}
	// The render calls OmitGlyph on one goroutine of its own and is done
	// with it when it returns, so drawn and hits are read after it alone.
	hits := make([]bool, len(s.elements))
	omitter := newGlyphOmitter(places, drawn, all, hits)
	without, err := s.render(ctx, r, pg, box, page.Options{
		Omit: o.omit, Within: within, Shared: shared, Pool: pool, Spent: spent, OmitGlyphClip: o.omitClip,
		OmitGlyph: omitter.omitGlyph,
	})
	if err != nil {
		return nil, fmt.Errorf("drawing the page without the judged text: %w", err)
	}
	if without.Bounds() != s.with.Bounds() {
		return nil, fmt.Errorf("drawings of %v and %v", s.with.Bounds(), without.Bounds())
	}
	var compared []int
	for k, run := range runs {
		if !slices.ContainsFunc(run, func(i int) bool { return hits[i] }) || slices.ContainsFunc(run, omitter.misranked) {
			verdicts[k] = inkUnjudged
			continue
		}
		compared = append(compared, k)
	}
	if err := s.markSeen(ctx, all, runs, compared, without, o.under, verdicts); err != nil {
		return nil, err
	}
	// A run left whose boxes hold a pixel that changed shares it with others.
	pending := slices.DeleteFunc(compared, func(k int) bool { return verdicts[k] == inkSeen })
	if len(pending) > 0 {
		changed := s.changesOf(without)
		pending = slices.DeleteFunc(pending, func(k int) bool {
			return !slices.ContainsFunc(runs[k], func(i int) bool { return changed.in(s.rects[i]) })
		})
	}
	groups, err := s.newRunGroups(ctx, runs, pending)
	if err != nil {
		return nil, err
	}
	for len(groups.left) > 0 {
		group, err := groups.next(ctx)
		if err != nil {
			return nil, err
		}
		if err := s.groupDrawing(ctx, r, pg, box, runs, group, o, glyphDrawing{places, drawn, shared, pool, budget, spent}, verdicts); err != nil {
			return nil, err
		}
	}
	return verdicts, nil
}

// markSeen marks seen, in verdicts, each run which names whose removal changes
// a pixel its glyph boxes hold and those of no other glyph of judged do:
// without is the page drawn without the glyphs of judged, those of every run
// among them. under, when not nil, is told the colours at each such pixel, row
// by row.
func (s *textScene) markSeen(ctx context.Context, judged []int, runs [][]int, which []int, without *image.NRGBA, under func(k int, with, without []byte), verdicts []inkVerdict) error {
	rects := make([]image.Rectangle, len(judged))
	for n, i := range judged {
		rects[n] = s.rects[i]
	}
	owners := make([]int, len(judged))
	at := make([]int, len(s.elements)) // where each glyph is in judged, from 1
	for n, i := range judged {
		at[i] = n + 1
	}
	// Runs that share a glyph both own it, so each takes a turn.
	for len(which) > 0 {
		for n := range owners {
			owners[n] = len(runs) // no run of this turn
		}
		var later []int
		for _, k := range which {
			if slices.ContainsFunc(runs[k], func(i int) bool { return at[i] > 0 && owners[at[i]-1] < len(runs) }) {
				later = append(later, k)
				continue
			}
			for _, i := range runs[k] {
				if at[i] > 0 {
					owners[at[i]-1] = k
				}
			}
		}
		err := sweepBoxes(ctx, rects, owners, func(y, left, right, k int) {
			if k < 0 || k == len(runs) || under == nil && verdicts[k] == inkSeen {
				return
			}
			for p := 4 * (y*s.geo.Width + left); p < 4*(y*s.geo.Width+right); p += 4 { // fits int: a pixel of the raster drawn
				if a, b := s.with.Pix[p:p+3:p+3], without.Pix[p:p+3:p+3]; inkChanged(a, b) {
					verdicts[k] = inkSeen
					if under != nil {
						under(k, a, b)
					}
				}
			}
		})
		if err != nil {
			return err
		}
		which = later
	}
	return nil
}

// changes counts the pixels of a page that differ between two drawings of it.
type changes struct {
	width int
	// before holds, for each corner of the pixels, how many of those above it
	// and to its left differ.
	before []uint32
}

// changesOf compares the page drawn whole with without.
func (s *textScene) changesOf(without *image.NRGBA) changes {
	w, h := s.geo.Width, s.geo.Height
	c := changes{width: w + 1, before: make([]uint32, (w+1)*(h+1))} // fits int: about w*h <= MaxRenderPixels, inkMask's NewMask
	for y := range h {
		var row uint32
		for x := range w {
			p := 4 * (y*w + x)
			if inkChanged(s.with.Pix[p:p+3:p+3], without.Pix[p:p+3:p+3]) {
				row++
			}
			c.before[(y+1)*c.width+x+1] = c.before[y*c.width+x+1] + row
		}
	}
	return c
}

// in reports a pixel of r that differs.
func (c changes) in(r image.Rectangle) bool {
	top, bottom := c.before[r.Min.Y*c.width:], c.before[r.Max.Y*c.width:] // fits int: corners of the raster drawn
	return bottom[r.Max.X]-bottom[r.Min.X] != top[r.Max.X]-top[r.Min.X]
}

// runGroups parts runs into groups no two runs of which hold one pixel, so
// that one drawing without a group judges each of its runs
// ([textScene.groupDrawing]). It finds a group at a time: a page whose runs
// are piled on one another takes as many as the pile is high, and no more of
// them are found than are drawn.
type runGroups struct {
	left  []runBoxes // the runs in no group yet
	index *boxIndex  // the boxes of those runs, of which it holds the group's
}

// runBoxes is a run, and where its glyph boxes are among those of the index.
type runBoxes struct{ run, from, to int }

// newRunGroups returns the groups of the runs pending names, none found yet.
func (s *textScene) newRunGroups(ctx context.Context, runs [][]int, pending []int) (*runGroups, error) {
	g := &runGroups{}
	// Two boxes of whole pixels share one when they share area.
	var boxes [][4]float64
	for _, k := range pending {
		from := len(boxes)
		for _, i := range runs[k] {
			if r := s.rects[i]; !r.Empty() {
				boxes = append(boxes, [4]float64{float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)})
			}
		}
		g.left = append(g.left, runBoxes{k, from, len(boxes)})
	}
	if err := limits.HoldMore(ctx, int64(len(boxes))*boxIndexBytes); err != nil {
		return nil, err
	}
	g.index = newBoxIndex(boxes)
	return g, nil
}

// next returns the next group: each run left that holds no pixel of those
// before it in the group.
func (g *runGroups) next(ctx context.Context) ([]int, error) {
	g.index.empty()
	var group []int
	later := g.left[:0]
	for n, r := range g.left {
		if n%100 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if slices.ContainsFunc(g.index.boxes[r.from:r.to], func(box [4]float64) bool {
			return g.index.any(func(b [4]float64) bool { return boxesMeet(box, b) })
		}) {
			later = append(later, r)
			continue
		}
		group = append(group, r.run)
		for i := r.from; i < r.to; i++ {
			g.index.add(i)
		}
	}
	g.left = later
	return group, nil
}

// groupDrawing draws the page without the runs group names over their glyph
// boxes, as o sets, and marks seen in verdicts each of them the drawing
// differs from the page drawn whole at one of its pixels. No two runs of the
// group hold one pixel, so what differs inside one run's boxes is its own
// ink alone.
func (s *textScene) groupDrawing(ctx context.Context, r *Reader, pg *document.Page, box models.RenderBox, runs [][]int, group []int, o ownInkOptions, d glyphDrawing, verdicts []inkVerdict) error {
	var idx []int
	for _, k := range group {
		idx = append(idx, runs[k]...)
	}
	within, err := s.inkMask(ctx, idx, d.budget)
	if err != nil {
		return err
	}
	var inked []int
	for _, i := range idx {
		if s.elements[i].InkBox != [4]float64{} {
			inked = append(inked, i)
		}
	}
	omitter := newGlyphOmitter(d.places, d.drawn, inked, nil)
	without, err := s.render(ctx, r, pg, box, page.Options{
		Omit: o.omit, Within: within, Shared: d.shared, Pool: d.pool, Spent: d.spent, OmitGlyphClip: o.omitClip,
		OmitGlyph: omitter.omitGlyph,
	})
	if err != nil {
		return fmt.Errorf("drawing the page without judged runs: %w", err)
	}
	if without.Bounds() != s.with.Bounds() {
		return fmt.Errorf("drawings of %v and %v", s.with.Bounds(), without.Bounds())
	}
	var compared []int
	for _, k := range group {
		if slices.ContainsFunc(runs[k], omitter.misranked) {
			verdicts[k] = inkUnjudged
			continue
		}
		compared = append(compared, k)
	}
	return s.markSeen(ctx, inked, runs, compared, without, o.under, verdicts)
}

// inkMask marks the pixels of the glyph boxes of the glyphs idx names, for
// [page.Options.Within].
func (s *textScene) inkMask(ctx context.Context, idx []int, budget int64) (*surface.Mask, error) {
	m, err := surface.NewMask(s.geo.Width, s.geo.Height, budget)
	if err != nil {
		return nil, limits.Raisable("MaxRenderPixels", fmt.Errorf("%w: %w", page.ErrTooLarge, err))
	}
	rects := make([]image.Rectangle, len(idx))
	for n, i := range idx {
		rects[n] = s.rects[i]
	}
	err = sweepBoxes(ctx, rects, make([]int, len(idx)), func(y, left, right, _ int) {
		row := m.A[y*m.Width+left : y*m.Width+right] // fits int: a row of the mask made
		for x := range row {
			row[x] = 1
		}
	})
	return m, err
}
