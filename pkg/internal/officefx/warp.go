package officefx

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Warp says how a body's text is fitted to a text warp ([WarpText]).
type Warp struct {
	// Lanes are the warp's lanes fitted to the shape's box
	// ([shape.WarpLanes]), in the order the body's lines take them.
	Lanes []shape.WarpLane
	// Fit scales the lines that follow a path so that the widest of them
	// spans its path, as a body converted from WordArt asks (ECMA-376 Part
	// 1, 21.1.2.1.1 bodyPr fromWordArt); false keeps the text's size, but
	// shrinks lines wider than their path until the widest spans it.
	Fit bool
	// Block is the width the body's lines were laid out in, in the text's
	// own coordinates, from 0: a line that follows a path keeps its place
	// in it, its start, middle or end on the path's.
	Block float64
	// LinesOutside sets the lines that follow a path on its outer side,
	// as PowerPoint sets them: the line nearest the path's centre of
	// curvature follows the path, and each other line follows the path
	// moved by its distance from that line, its glyphs measured along its
	// own curve. False sets the first line on the path and the others at
	// their distance from it, at the places along the path their glyphs
	// take on the first line's.
	LinesOutside bool
}

// WarpNotes reports what [WarpText] left out.
type WarpNotes struct {
	// Effects reports effect bitmaps of the text, which a warp does not
	// bend, left out.
	Effects bool
	// Unwarped, when not empty, is the warning of a text that is drawn
	// unwarped because what it draws warped takes more than half of
	// [models.Limits.MaxConvertMemoryBytes].
	Unwarped string
}

const (
	// maxWarpPieces caps the pieces one segment of an outline is cut into
	// before it is mapped into an envelope. Anti-DoS guard, not
	// spec-mandated: a segment spanning up to a quarter of the envelope's
	// width stays under it, and a wider one takes longer pieces.
	maxWarpPieces = 16
	// warpStep is the share of an envelope's width a segment of an outline
	// takes one piece for, up to maxWarpPieces, so that a line bends with
	// the envelope.
	warpStep = 1.0 / 64
	// warpChargeEvery is how many path operations the warp of one outline
	// writes between two charges to the budget.
	warpChargeEvery = 1024
	// pathGlyphCost is what a glyph set on a path holds while its text is
	// warped, a [pathGlyph] and a [glyphCell], with slack.
	pathGlyphCost = 128
)

// pathOffset is how far a path a line follows lies above the line's
// baseline, in ems of the line's font size as the warp scales it.
//
// # Corpus evidence
//
//   - litho/pptx text-warp-wordart: the glyphs of "WordArt" in Calibri
//     Bold on textArchUp, textArchDown, textCircle and textButton fit
//     Calibri Bold's outlines turned and scaled within 0.02 point, each
//     upright on the path at its advance's middle, their baseline 0.152
//     to 0.153 em of the scaled size below the path on the arcs at 55.4
//     points; "Arch with adjust" in Calibri Bold at 111.5 points on a
//     textArchUp of 708.5 by 173.2 points lies 0.154 em below its path.
const pathOffset = 0.154

// WarpText returns the fragments of a body's laid-out text frags, mapped
// by m into the box the warp's lanes are fitted to, warped as w says. A
// line takes the lane of its rank, the lines past the last lane the last
// one. In an envelope lane the ink box of its lines, widened by the
// advances of their blank glyphs, is stretched between
// the lane's paths (ECMA-376 Part 1, 20.1.9.19): each outline point is
// moved, its segments cut and bent, the glyphs drawn as their outlines
// in their run's colour, artifacts, over the text kept invisible where it
// lay, so it is still copied, searched and tagged. In a lane of one path
// each glyph is turned upright on the path at its advance's middle and
// stays text; the other lines follow at their distances
// ([Warp.LinesOutside]).
// The paths of the text (decorations, outlines, gradient fills) are
// mapped with the glyphs they cover; effect bitmaps are left out.
//
// A text whose transform turns or flips it is returned mapped by m and
// unwarped, as is one with no glyphs, or with a nil w, one without lanes or a
// path without a length, and one too large ([WarpNotes.Unwarped]), which
// depends on the conversion's limits alone, never on what it holds. What the
// warp builds is charged to the budget of ctx while it runs; the caller
// charges what it keeps ([typeset.ContentCost]). The error is ctx's or the
// budget's.
//
// # Corpus evidence
//
//   - litho/pptx text-warp-wordart: PowerPoint stretches the ink of
//     "WordArt" between the paths of every two-path preset to the box's
//     edges, each glyph point within 0.4 point of the point the same
//     fractions of the paths' lengths give on textPlain, textChevron,
//     textInflate, the fades, slants and cascades, its segments' ends
//     moved, its lines drawn as cubic Béziers; it turns and scales the
//     glyphs whole on the presets of one path. The text stays in the page,
//     invisible, at its unwarped place.
//   - libreoffice/pptx oox/tdf139618_ThemeColorTransparency: PowerPoint
//     stretches "Happy " on textInflate with its trailing space: the ink
//     ends 27.5 points short of the box's right edge, the space's share of
//     the line, and starts at its left edge.
//   - libreoffice/pptx sd/tdf116350-texteffects: a body not from WordArt
//     follows textArchUp at its 18 point size from the path's start, each
//     glyph text with its own turned matrix; on the arcs shorter than its
//     line, at 18.94, 13.58, 9.76 and 8.37 points, the sizes at which the
//     line spans the arc; oox/tdf125582_TextOnCircle sets its second line
//     on the circle and its first 43.6 points outside it.
//   - libreoffice/pptx sd/tdf125573_FontWorkScaleX: a body from WordArt
//     of two lines on textArchDown prints both at 47.3 points, the scale
//     at which the longer one spans the path.
func WarpText(ctx context.Context, frags []typeset.Fragment, m typeset.Matrix, w *Warp, outlines *text.Outlines) ([]typeset.Fragment, WarpNotes, error) {
	unwarped := []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
	if w == nil || len(w.Lanes) == 0 || m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return unwarped, WarpNotes{}, nil
	}
	mem := limits.BudgetFrom(ctx)
	wp := &warper{w: w, outlines: outlines, mem: mem, most: mem.Limits().MaxConvertMemoryBytes / 2}
	if mem.Strict() {
		// The account refuses a warp it cannot hold ([limits.Budget.SetStrict]).
		wp.most = math.MaxInt64
	}
	defer func() { mem.Release(wp.held) }()
	out, err := wp.warp(ctx, frags, m)
	switch {
	case errors.Is(err, errWarpTooLarge):
		return unwarped, WarpNotes{Unwarped: fmt.Sprintf("warped text is drawn unwarped: warped, it takes more than half of MaxConvertMemoryBytes, %d bytes", mem.Limits().MaxConvertMemoryBytes)}, nil
	case err != nil:
		return nil, WarpNotes{}, err
	case out == nil:
		return unwarped, WarpNotes{}, nil
	}
	return out, WarpNotes{Effects: wp.effects}, nil
}

// errWarpTooLarge ends the warp of a text that would take more than its
// share of the budget.
var errWarpTooLarge = errors.New("officefx: the warped text is too large")

// warper holds one body's text being warped.
type warper struct {
	w        *Warp
	outlines *text.Outlines
	mem      *limits.Budget
	// held is what the warp is charged, at most most.
	held, most int64
	runs       []*warpRun
	// sorted holds the runs by baseline, from the top, and baselines the
	// baseline of the first run of each line.
	sorted    []*warpRun
	baselines []float64
	byText    map[*typeset.Text]*warpRun
	lanes     []laneText
	effects   bool
}

// hold charges n more bytes of what the warp builds.
func (wp *warper) hold(ctx context.Context, n int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if n > wp.most-wp.held {
		return errWarpTooLarge
	}
	if err := wp.mem.Charge(n, "warped text"); err != nil {
		return err
	}
	wp.held += n
	return nil
}

// warp returns frags warped, nil for a text the warp does not bend.
func (wp *warper) warp(ctx context.Context, frags []typeset.Fragment, m typeset.Matrix) ([]typeset.Fragment, error) {
	if err := wp.collect(ctx, frags, m); err != nil || len(wp.runs) == 0 {
		return nil, err
	}
	wp.lines(m)
	if slices.ContainsFunc(wp.runs, func(r *warpRun) bool { return wp.laneOf(r.line).flat() }) {
		return nil, nil
	}
	if err := wp.prepare(ctx); err != nil {
		return nil, err
	}
	out, err := wp.produce(ctx, frags, m)
	if err == nil && out == nil {
		out = []typeset.Fragment{}
	}
	return out, err
}

// warpRun is one run of the text with the transform into the box.
type warpRun struct {
	t        *typeset.Text
	m        typeset.Matrix
	baseline float64
	line     int
}

// laneText is what one lane holds: its lines and, for an envelope, the
// ink box they fill it with; for a path, the glyphs' places.
type laneText struct {
	lane *shape.WarpLane
	box  typeset.Rect
	ink  bool
	// cells are the places of a path's glyphs by line, from the top.
	cells []cellLine
	// blank holds the ends of the advances of an envelope's blank glyphs,
	// which widen its ink box.
	blank []float64
}

// cellLine is the places of the glyphs of one line, by where they start.
type cellLine struct {
	baseline float64
	cells    []glyphCell
}

// glyphCell is the place of one glyph of a lane of one path: its advance
// on its line in box coordinates and the transform that sets it on the
// path.
type glyphCell struct {
	x0, x1 float64
	// reach is the furthest x1 of the glyph and those before it.
	reach float64
	m     typeset.Matrix
}

// collect gathers the runs of frags, mapped by m.
func (wp *warper) collect(ctx context.Context, frags []typeset.Fragment, m typeset.Matrix) error {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			if v.Face == nil || len(v.Glyphs) == 0 {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			y := m.Apply(v.Origin)
			wp.runs = append(wp.runs, &warpRun{t: v, m: m, baseline: y.Y})
		case *typeset.Group:
			if err := wp.collect(ctx, v.Content, v.Transform.OrIdentity().Then(m)); err != nil {
				return err
			}
		}
	}
	return nil
}

// lines numbers the runs' lines from the top, runs whose baselines lie
// within a quarter of the larger size apart sharing one, and gives each
// line its lane.
func (wp *warper) lines(m typeset.Matrix) {
	wp.sorted = slices.Clone(wp.runs)
	sort.SliceStable(wp.sorted, func(i, j int) bool { return wp.sorted[i].baseline < wp.sorted[j].baseline })
	line, last, lastSize := -1, math.Inf(-1), 0.0
	for _, r := range wp.sorted {
		size := r.t.Size * m.D
		if line < 0 || r.baseline-last > max(size, lastSize)/4 {
			line++
			last, lastSize = r.baseline, size
		}
		r.line = line
	}
	wp.lanes = make([]laneText, len(wp.w.Lanes))
	for i := range wp.lanes {
		wp.lanes[i].lane = &wp.w.Lanes[i]
	}
	wp.byText = make(map[*typeset.Text]*warpRun, len(wp.runs))
	wp.baselines = make([]float64, line+1)
	for _, r := range slices.Backward(wp.runs) {
		wp.byText[r.t] = r
		wp.baselines[r.line] = r.baseline
	}
}

// laneOf returns the lane of line.
func (wp *warper) laneOf(line int) *laneText {
	return &wp.lanes[min(max(line, 0), len(wp.lanes)-1)]
}

// prepare measures each lane's text: the ink box of an envelope's lines,
// the glyph places of a path's.
func (wp *warper) prepare(ctx context.Context) error {
	var ops []typeset.PathOp
	for _, r := range wp.runs {
		lt := wp.laneOf(r.line)
		if !lt.lane.Envelope() {
			continue
		}
		for gi := range r.t.Glyphs {
			if err := ctx.Err(); err != nil {
				return err
			}
			ops = wp.outlines.Glyph(ops[:0], r.t, gi)
			if len(ops) == 0 {
				// A blank glyph has no ink, but its advance spans the line.
				x := r.m.Apply(typeset.Point{X: r.t.Origin.X + float64(r.t.Glyphs[gi].X*runHScale(r.t)), Y: r.t.Origin.Y})
				lt.blank = append(lt.blank, x.X, x.X+float64(wp.outlines.Advance(r.t, gi)*r.m.A))
				continue
			}
			for _, op := range ops {
				for _, p := range op.P[:op.Kind.Points()] {
					lt.addInk(r.m.Apply(p))
				}
			}
		}
	}
	for i := range wp.lanes {
		if lt := &wp.lanes[i]; lt.ink {
			for _, x := range lt.blank {
				lt.addInk(typeset.Point{X: x, Y: lt.box.Y})
			}
		}
	}
	for i := range wp.lanes {
		if lt := &wp.lanes[i]; !lt.lane.Envelope() {
			if err := wp.placeOnPath(ctx, lt); err != nil {
				return err
			}
		}
	}
	return nil
}

// flat reports a lane of one path without a length, which has no room for
// a glyph.
func (lt *laneText) flat() bool {
	return !lt.lane.Envelope() && !numeric.Positive(lt.lane.Top.Length())
}

// addInk grows the lane's ink box to hold p.
func (lt *laneText) addInk(p typeset.Point) {
	if !lt.ink {
		lt.box, lt.ink = typeset.Rect{X: p.X, Y: p.Y}, true
		return
	}
	x0, y0 := min(lt.box.X, p.X), min(lt.box.Y, p.Y)
	x1, y1 := max(lt.box.X+lt.box.Width, p.X), max(lt.box.Y+lt.box.Height, p.Y)
	lt.box = typeset.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// pathLine is one line of a lane of one path being placed.
type pathLine struct {
	x0, x1, size float64
	baseline     float64
	glyphs       []pathGlyph
}

// pathGlyph is one glyph of a line being placed: its run, index and
// advance in box coordinates.
type pathGlyph struct {
	r      *warpRun
	x, adv float64
}

// placeOnPath sets the glyphs of the lane lt on its path: the line scaled by
// k (the path's length over the widest line's advance when the warp
// fits or the line is longer than the path, 1 otherwise), each glyph
// upright at its advance's middle, which lies at its place along the
// line times k from where the line starts on the path, the line's start,
// middle or end on the path's as it lies in the block; the baseline of
// the line on the path pathOffset ems below it, the others at their
// distance from it ([Warp.LinesOutside]).
func (wp *warper) placeOnPath(ctx context.Context, lt *laneText) error {
	curve := &lt.lane.Top
	length := curve.Length()
	var lines []*pathLine
	byLine := map[int]*pathLine{}
	for _, r := range wp.runs {
		if wp.laneOf(r.line) != lt {
			continue
		}
		if err := wp.hold(ctx, int64(len(r.t.Glyphs))*pathGlyphCost); err != nil {
			return err
		}
		pl := byLine[r.line]
		if pl == nil {
			pl = &pathLine{x0: math.Inf(1), x1: math.Inf(-1), baseline: r.baseline}
			byLine[r.line] = pl
			lines = append(lines, pl)
		}
		pl.size = max(pl.size, r.t.Size*r.m.D)
		pl.glyphs = slices.Grow(pl.glyphs, len(r.t.Glyphs))
		for gi := range r.t.Glyphs {
			x := r.m.Apply(typeset.Point{X: r.t.Origin.X + float64(r.t.Glyphs[gi].X*runHScale(r.t)), Y: r.t.Origin.Y})
			adv := float64(wp.outlines.Advance(r.t, gi) * r.m.A)
			pl.glyphs = append(pl.glyphs, pathGlyph{r: r, x: x.X, adv: adv})
			pl.x0, pl.x1 = min(pl.x0, x.X), max(pl.x1, x.X+adv)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	sort.SliceStable(lines, func(a, b int) bool { return lines[a].baseline < lines[b].baseline })
	widest := 0.0
	for _, pl := range lines {
		widest = max(widest, pl.x1-pl.x0)
	}
	k := 1.0
	if numeric.Positive(widest) && (wp.w.Fit || widest > length) {
		k = length / widest
	}
	anchor := lines[0]
	if wp.w.LinesOutside && curve.Turning() > 0 {
		// The lines after the first stand on the side the path bends
		// towards, inside it: the last line takes the path instead.
		anchor = lines[len(lines)-1]
	}
	off := float64(pathOffset*k) * anchor.size
	left, block := wp.blockSpan()
	lt.cells = make([]cellLine, 0, len(lines))
	for _, pl := range lines {
		if err := ctx.Err(); err != nil {
			return err
		}
		width := pl.x1 - pl.x0
		share := 0.0
		if room := block - width; room > 0.01 {
			share = min(max((pl.x0-left)/room, 0), 1)
		}
		on, base, span := curve, anchor.baseline, length
		if wp.w.LinesOutside && pl != anchor {
			moved := curve.Offset(float64(k * (pl.baseline - anchor.baseline)))
			if l := moved.Length(); numeric.Positive(l) {
				on, base, span = &moved, pl.baseline, l
			}
		}
		start := float64((span - float64(k*width)) * share)
		cells := make([]glyphCell, 0, len(pl.glyphs))
		for _, g := range pl.glyphs {
			mid := g.x + float64(g.adv/2)
			s := start + float64(k*(mid-pl.x0))
			p, dir := on.At(s / span)
			n := typeset.Point{X: -dir.Y, Y: dir.X}
			// The glyph's point (x, y) of the box goes to p + k·(x − mid)·dir +
			// (k·(y − base) + off)·n, base the baseline of the line whose
			// curve p lies on.
			m := typeset.Matrix{A: k * dir.X, B: k * dir.Y, C: k * n.X, D: k * n.Y}
			ox, oy := p.X+float64(n.X*off), p.Y+float64(n.Y*off)
			m.E = ox - float64(m.A*mid) - float64(m.C*base)
			m.F = oy - float64(m.B*mid) - float64(m.D*base)
			cells = append(cells, glyphCell{x0: g.x, x1: g.x + g.adv, m: m})
		}
		slices.SortStableFunc(cells, func(a, b glyphCell) int { return cmp.Compare(a.x0, b.x0) })
		reach := math.Inf(-1)
		for i := range cells {
			reach = max(reach, cells[i].x1)
			cells[i].reach = reach
		}
		lt.cells = append(lt.cells, cellLine{baseline: pl.baseline, cells: cells})
	}
	return nil
}

// blockSpan returns where the block the lines were laid out in starts
// and how wide it is, in box coordinates.
func (wp *warper) blockSpan() (float64, float64) {
	if len(wp.runs) == 0 {
		return 0, 0
	}
	m := wp.runs[0].m
	return m.E, wp.w.Block * m.A
}

// produce returns frags warped, in box coordinates.
func (wp *warper) produce(ctx context.Context, frags []typeset.Fragment, m typeset.Matrix) ([]typeset.Fragment, error) {
	var out []typeset.Fragment
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			r := wp.byText[v]
			if r == nil {
				continue
			}
			warped, err := wp.text(ctx, r)
			if err != nil {
				return nil, err
			}
			out = append(out, warped...)
		case *typeset.Path:
			p, err := wp.path(ctx, v, m)
			if err != nil {
				return nil, err
			}
			if p != nil {
				out = append(out, p)
			}
		case *typeset.Image:
			wp.effects = true
		case *typeset.Group:
			content, err := wp.produce(ctx, v.Content, v.Transform.OrIdentity().Then(m))
			if err != nil {
				return nil, err
			}
			if len(content) == 0 {
				continue
			}
			// The group keeps its opacity and blending; its clip, which
			// cuts the text where it lay, is left out with its transform.
			g := *v
			g.Transform, g.Clip, g.Content = typeset.Identity, nil, content
			out = append(out, &g)
		}
	}
	return out, nil
}

// text returns the run r warped.
func (wp *warper) text(ctx context.Context, r *warpRun) ([]typeset.Fragment, error) {
	lt := wp.laneOf(r.line)
	if !lt.lane.Envelope() {
		return wp.textOnPath(ctx, r, lt)
	}
	var out []typeset.Fragment
	t := r.t
	if !t.Invisible && t.Color.A > 0 && lt.ink {
		// One glyph at a time: a run's outlines together could hold far more
		// than the warp may.
		var ops, glyph []typeset.PathOp
		for gi := range t.Glyphs {
			glyph = wp.outlines.Glyph(glyph[:0], t, gi)
			var err error
			if ops, err = wp.mapEnvelope(ctx, ops, glyph, r.m, lt); err != nil {
				return nil, err
			}
		}
		if len(ops) > 0 {
			p := &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: t.Color, Rule: typeset.NonZero}}
			if t.Stroke > 0 {
				p.Stroke = &typeset.Stroke{Color: t.Color, Width: float64(t.Stroke * r.m.A), Join: typeset.RoundJoin}
			}
			out = append(out, p)
		}
	}
	hidden := *t
	hidden.Invisible, hidden.Stroke = true, 0
	return append(out, &typeset.Group{Transform: r.m, Opacity: 1, Content: []typeset.Fragment{&hidden}}), nil
}

// textOnPath returns the glyphs of r each set on its lane's path, text
// under its own transform.
func (wp *warper) textOnPath(ctx context.Context, r *warpRun, lt *laneText) ([]typeset.Fragment, error) {
	if err := wp.hold(ctx, int64(len(r.t.Glyphs))*(limits.RunCost+typeset.FragmentCost(&typeset.Group{Content: []typeset.Fragment{r.t}}))); err != nil {
		return nil, err
	}
	out := make([]typeset.Fragment, 0, len(r.t.Glyphs))
	for gi := range r.t.Glyphs {
		x := r.m.Apply(typeset.Point{X: r.t.Origin.X + float64(r.t.Glyphs[gi].X*runHScale(r.t)), Y: r.t.Origin.Y})
		c := lt.cell(x.X+float64(wp.outlines.Advance(r.t, gi)*r.m.A/2), r.baseline)
		if c == nil {
			continue
		}
		one := *r.t
		one.SliceGlyphs(gi, gi+1)
		out = append(out, &typeset.Group{Transform: r.m.Then(c.m), Opacity: 1, Content: []typeset.Fragment{&one}})
	}
	return out, nil
}

// cell returns the glyph place of the lane at x on the line of baseline
// y: the one whose advance holds x, else the nearest; nil for none.
func (lt *laneText) cell(x, y float64) *glyphCell {
	var best *glyphCell
	bestD := math.Inf(1)
	// The lines are looked at from the nearest, until the next is further
	// than the glyph found.
	under := sort.Search(len(lt.cells), func(i int) bool { return lt.cells[i].baseline >= y })
	over := under - 1
	for over >= 0 || under < len(lt.cells) {
		i := over
		if over < 0 || under < len(lt.cells) && lt.cells[under].baseline-y < y-lt.cells[over].baseline {
			i = under
			under++
		} else {
			over--
		}
		dy := y - lt.cells[i].baseline
		if float64(dy*dy) >= bestD {
			break
		}
		c, dx := lt.cells[i].nearest(x)
		if d := float64(dx*dx) + float64(dy*dy); c != nil && d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

// nearest returns the glyph of the line whose advance holds x, the first of
// several, else the nearest, and how far from it x lies.
func (l *cellLine) nearest(x float64) (*glyphCell, float64) {
	reaching := func(x float64) int {
		return sort.Search(len(l.cells), func(i int) bool { return l.cells[i].reach >= x })
	}
	var best *glyphCell
	d := math.Inf(1)
	i := reaching(x)
	if i > 0 {
		c := &l.cells[reaching(l.cells[i-1].reach)]
		best, d = c, x-c.x1
	}
	if i < len(l.cells) {
		if c := &l.cells[i]; c.x0-x < d {
			best, d = c, max(c.x0-x, 0)
		}
	}
	return best, d
}

// path returns the path p, mapped by m, warped: in an envelope its points
// moved, on a path each subpath set with the glyph it covers. Nil when it
// draws nothing.
func (wp *warper) path(ctx context.Context, p *typeset.Path, m typeset.Matrix) (*typeset.Path, error) {
	if len(p.Ops) == 0 {
		return nil, nil
	}
	_, cy := opsCentre(p.Ops, m)
	lt := wp.laneOf(wp.lineAt(cy))
	q := *p
	var err error
	switch {
	case !lt.lane.Envelope():
		q.Ops, err = wp.mapOnPath(ctx, p.Ops, m, lt)
	case lt.ink:
		q.Ops, err = wp.mapEnvelope(ctx, nil, p.Ops, m, lt)
	default:
		return nil, nil
	}
	if err != nil || len(q.Ops) == 0 {
		return nil, err
	}
	return &q, nil
}

// lineAt returns the line of a mark at y, over or under its text: the one
// with the nearest baseline, the distance to a baseline above y counted
// twice.
func (wp *warper) lineAt(y float64) int {
	i := sort.Search(len(wp.sorted), func(i int) bool { return wp.sorted[i].baseline >= y })
	// A mark under the baseline belongs to that line, nearer than one far
	// below.
	if i == len(wp.sorted) || i > 0 && 2*(y-wp.sorted[i-1].baseline) <= wp.sorted[i].baseline-y {
		i--
	}
	if i < 0 {
		return 0
	}
	return wp.sorted[i].line
}

// mapOnPath returns ops, mapped by m, each subpath set with the glyph
// whose advance holds its middle.
func (wp *warper) mapOnPath(ctx context.Context, ops []typeset.PathOp, m typeset.Matrix, lt *laneText) ([]typeset.PathOp, error) {
	if err := wp.hold(ctx, typeset.PathOpsCost(len(ops))); err != nil {
		return nil, err
	}
	out := make([]typeset.PathOp, 0, len(ops))
	for start := 0; start < len(ops); {
		end := start + 1
		for end < len(ops) && ops[end].Kind != typeset.MoveTo {
			end++
		}
		sub := ops[start:end]
		cx, cy := opsCentre(sub, m)
		c := lt.cell(cx, wp.baselines[wp.lineAt(cy)])
		if c != nil {
			full := m.Then(c.m)
			for _, op := range sub {
				o := op
				for j := range op.Kind.Points() {
					o.P[j] = full.Apply(op.P[j])
				}
				out = append(out, o)
			}
		}
		start = end
	}
	return out, nil
}

// mapEnvelope appends to out ops, mapped by m, moved into the lane's envelope:
// each segment cut into one piece for each warpStep of the ink box's width
// it spans, at most maxWarpPieces, and drawn as cubic Béziers whose ends
// and control points are moved.
func (wp *warper) mapEnvelope(ctx context.Context, out, ops []typeset.PathOp, m typeset.Matrix, lt *laneText) ([]typeset.PathOp, error) {
	box := lt.box
	toUV := func(p typeset.Point) (float64, float64) {
		u, v := 0.5, 0.5
		if box.Width > 0 {
			u = (p.X - box.X) / box.Width
		}
		if box.Height > 0 {
			v = (p.Y - box.Y) / box.Height
		}
		return u, v
	}
	move := func(p typeset.Point) typeset.Point { return lt.lane.Map(toUV(p)) }
	charged := len(out)
	var cur, start typeset.Point
	curve := func(p0, p1, p2, p3 typeset.Point) {
		u0, _ := toUV(p0)
		u3, _ := toUV(p3)
		lo, hi := min(u0, u3), max(u0, u3)
		for _, p := range [2]typeset.Point{p1, p2} {
			u, _ := toUV(p)
			lo, hi = min(lo, u), max(hi, u)
		}
		n := numeric.ClampInt(math.Ceil((hi-lo)/warpStep), 1, maxWarpPieces)
		for i := range n {
			_, b, c, d := typeset.CubicPiece(p0, p1, p2, p3, float64(i)/float64(n), float64(i+1)/float64(n))
			out = append(out, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{move(b), move(c), move(d)}})
		}
	}
	line := func(a, b typeset.Point) {
		curve(a, typeset.Lerp(a, b, 1.0/3), typeset.Lerp(a, b, 2.0/3), b)
	}
	for _, op := range ops {
		var p [3]typeset.Point
		for j := range op.Kind.Points() {
			p[j] = m.Apply(op.P[j])
		}
		switch op.Kind {
		case typeset.MoveTo:
			cur, start = p[0], p[0]
			out = append(out, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{move(cur)}})
		case typeset.LineTo:
			line(cur, p[0])
			cur = p[0]
		case typeset.CurveTo:
			curve(cur, p[0], p[1], p[2])
			cur = p[2]
		case typeset.ClosePath:
			if cur != start {
				line(cur, start)
			}
			out = append(out, typeset.PathOp{Kind: typeset.ClosePath})
			cur = start
		}
		if len(out)-charged >= warpChargeEvery {
			if err := wp.hold(ctx, typeset.PathOpsCost(len(out)-charged)); err != nil {
				return nil, err
			}
			charged = len(out)
		}
	}
	return out, wp.hold(ctx, typeset.PathOpsCost(len(out)-charged))
}

// opsCentre returns the middle of the box of the points of ops mapped by
// m.
func opsCentre(ops []typeset.PathOp, m typeset.Matrix) (float64, float64) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range ops {
		for _, p := range op.P[:op.Kind.Points()] {
			q := m.Apply(p)
			x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
		}
	}
	if x0 > x1 {
		return 0, 0
	}
	return float64((x0 + x1) / 2), float64((y0 + y1) / 2)
}

// runHScale returns the horizontal scale t draws at, 1 for none.
func runHScale(t *typeset.Text) float64 {
	if t.HScale <= 0 {
		return 1
	}
	return t.HScale
}
