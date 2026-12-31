package page

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/graphics/function"
	"github.com/gotenberg/litho/pkg/internal/render/blend"
	"github.com/gotenberg/litho/pkg/internal/render/colorconv"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/glyph"
	"github.com/gotenberg/litho/pkg/internal/render/raster"
	"github.com/gotenberg/litho/pkg/internal/render/recent"
	"github.com/gotenberg/litho/pkg/internal/render/stroke"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
	"github.com/gotenberg/litho/pkg/models"
)

// renderer carries one render.
type renderer struct {
	ctx  context.Context // one call's: the renderer does not outlive the call
	doc  *document.Document
	page *document.Page
	// width and height are the device raster's size: the page's or its
	// window's, and in a renderer of [renderer.sub] that of a soft mask's or a
	// pattern's raster.
	width, height int
	// device maps the page's default user space to device pixels. In a pattern
	// cell's renderer it is the identity: the CTM maps to pixels alone.
	device geom.Matrix
	// origin is the pixel of the device grid the raster's (0, 0) is. On the
	// page's grid it is the corner of [Options.Window], (0, 0) without one. In
	// a soft mask's renderer it is the corner of the cells its raster spans
	// ([maskGrid]): the window's, a band's or, drawn coarse, those of the
	// coarse grid. A pattern cell's raster is a grid of its own, at (0, 0).
	// device is the grid's matrix moved by -origin ([renderer.pageDevice]).
	origin image.Point
	// pageRect is the whole page's pixels on the grid origin counts on, and in
	// a pattern cell's renderer those of its raster.
	pageRect  image.Rectangle
	budget    int64 // render pixel budget
	clipLimit int64 // pixels the live clip masks may hold
	report    *Report

	// within is [Options.Within], nil in the renderers of pattern cells and
	// soft masks, whose rasters are not the page's.
	within *surface.Mask
	// withinTiles summarises within ([renderer.anyWithin]), made on first
	// use.
	withinTiles []bool
	// shared is [Options.Shared], nil in the renderers of pattern cells and
	// soft masks.
	shared *Shared
	// imagePixels is [Options.ImagePixels].
	imagePixels int64
	// stopOver and stopCoarse are [Options.StopOverBudget] and
	// [Options.StopCoarseMasks].
	stopOver, stopCoarse bool

	m *graphics.Machine
	// clips is the clip of each graphics state of m.Stack, index for index.
	clips []*clip
	// work counts what the render has done ([maxRenderOperators]), shared with
	// the renderers of pattern cells and soft masks.
	work *work
	// chain holds the object numbers of the forms and tiling patterns being
	// painted, outermost first, so one that paints itself is caught.
	chain []int
	// depth is how many forms, pattern cells and Type 3 glyph descriptions
	// enclose the stream being run.
	depth int

	// groups is the stack of transparency groups being painted, at the bottom
	// the page group or the root of [renderer.sub]; every painting goes into
	// the top one.
	groups []frame
	// edition is the edition of ISO 32000 the blend modes follow.
	edition blend.Edition
	// offscreen counts the pixels of the rasters besides the page, shared
	// with the renderers of pattern cells and soft masks.
	offscreen *offscreen
	// masks keeps the soft masks rendered in this renderer's device space.
	masks *maskCache
	// normalForms keeps, per form, whether its content blends with Normal
	// only ([renderer.normalOnly]).
	normalForms map[int]bool
	// opaqueForms keeps, per form, whether its content paints with Normal
	// and no transparency at all ([renderer.paintsOpaque]).
	opaqueForms map[int]bool
	// lastMask keeps the bounds of the clip mask last asked about
	// ([renderer.clipMaskBounds]).
	lastMask maskBounds
	// spaces keeps the blending colour spaces of groups, and tints the tint
	// transforms of colours composited in them, by their definitions
	// ([renderer.groupSpace], [renderer.tintIn]), each within the limit of
	// colorCache.
	spaces *recent.Cache[string, *blend.Space]
	tints  *recent.Cache[string, *function.Function]
	// alike keeps whether a colour space reads alike under a rendering
	// intent and relative colorimetric ([renderer.readsAlike]), built on
	// first use.
	alike map[string]bool
	// mergedResources keeps, per form, its /Resources
	// with the page's names it lacks ([renderer.withPageNames]).
	mergedResources map[ast.PdfIndirectRef]ast.PdfDict

	// shadings keeps the shadings compiled so far.
	shadings *shadingCache
	// allPictures is [Options.Pictures].
	allPictures *Pictures
	// pictures keeps the images decoded for more than one painting.
	pictures *pictureCache
	// forms keeps the content of the form XObjects parsed so far
	// ([renderer.formContent]): the cache of [Options.Shared] when the render
	// has one.
	forms *formCache

	// outline is the memory of the device outline of the glyph being shown,
	// written over by the next one. A renderer made to paint within a glyph
	// ([renderer.sub]) has its own.
	outline geom.Path

	// colorCache keeps the colour converters of the render's page. It is a
	// pointer so the renderers a tiling pattern's cells run in share it, and
	// copying a renderer copies no lock.
	colorCache *colorconv.Cache
	// transfers keeps the transfer functions compiled so far, by the value
	// /TR or /TR2 states (maxTransferCache).
	transfers map[string]*transfer
	// fonts loads the fonts text is shown in; glyphs and type3 keep the
	// glyphs resolved and the Type 3 glyph descriptions parsed so far, and
	// type3Chain holds the glyphs whose descriptions are being run, outermost
	// first.
	fonts      *glyph.Cache
	glyphs     map[glyphKey]glyph.Glyph
	type3      map[glyphKey][]content.Operation
	type3Chain []glyphKey
	// tiling holds the render's tiling patterns and tiles, made on first use.
	tiling *tilingState
	// omit is the content left out ([Options.Omit]). It is cleared where a
	// kind's own content runs: a Type 3 glyph description, a pattern cell, a
	// soft mask's group, an annotation appearance.
	omit models.RenderContent
	// overprint simulates overprinting ([Options.Overprint]).
	overprint bool
	// deviceInks marks a page composited in a CMYK device's own inks,
	// drawn for the device ([Options.CMYK]) or to preview overprinting
	// ([renderer.nativeUnder]).
	deviceInks bool
	// nested marks a renderer of [renderer.sub], whose first group is not the
	// page's.
	nested bool
	// spots names the colorant of each spot colorant plane of the page
	// group, and spotTables gives its process inks ([renderer.spotPaint]).
	spots      []ast.PdfName
	spotTables []blend.SpotTable
	// releaseSpots gives back what those planes hold in the process's memory, nil
	// without them.
	releaseSpots func()
	// noTransfer leaves every transfer function out ([Options.NoTransfer]).
	noTransfer bool
	// defaultBPC reads every colour under /Default black point compensation
	// ([Options.DefaultBlackPoint]).
	defaultBPC bool
	// glyphShown is [Options.Glyph], nil in the renderers of pattern cells
	// and soft masks.
	glyphShown func(origin geom.Point, bounds geom.Rect)
	// omitGlyph is [Options.OmitGlyph], nil in the renderers of pattern
	// cells and soft masks, in a Type 3 glyph description and in the
	// annotations.
	omitGlyph func(origin geom.Point) bool
	// omitClip leaves the glyphs omitGlyph omits out of the text clip
	// ([Options.OmitGlyphClip]).
	omitClip bool
	// plain draws without transparency ([Options.NoTransparency]).
	plain bool
	// solid fills placeholder glyphs whole ([Options.SolidPlaceholders]).
	solid bool
	// ink, when not nil, gathers the pixels the elements may touch instead of
	// painting them ([renderer.bounded]).
	ink *image.Rectangle
	// unadjusted turns stroke adjustment off ([renderer.adjusts]): set in
	// the renderer a tiling pattern's cells run in.
	unadjusted bool
}

// omits reports whether the render leaves out content of kind k.
func (r *renderer) omits(k models.RenderContent) bool {
	return r.omit&k != 0
}

// scope is one content stream being run: the page's, a form's, a pattern
// cell's or a Type 3 glyph description's.
type scope struct {
	resources ast.PdfDict
	// base maps the stream's default coordinate space to device space, the
	// space a pattern's matrix maps into (ISO 32000-1, 8.7.3.1).
	base geom.Matrix
	// depth is how many forms, pattern cells and Type 3 glyph descriptions
	// enclose the stream.
	depth int
	// floor is the depth of m.Stack when the stream began, below which a Q
	// does not restore: a form's Q cannot undo the state of its parent.
	floor int

	path     geom.Path // the current path, in device space
	start    geom.Point
	cur      geom.Point
	hasCur   bool
	clipRule raster.FillRule
	clipSet  bool

	// text is the text object being shown, which a Type 3 glyph
	// description, a stream of its own, does not share.
	text textObject
}

// run executes ops, the content of one stream.
func (r *renderer) run(ops []content.Operation, resources ast.PdfDict, base geom.Matrix, depth int) error {
	prevRes, prevOC := r.m.Resources, r.m.ActiveOCs
	r.m.Resources = resources
	r.m.ActiveOCs = document.PropertiesOCs(r.ctx, r.doc, resources)
	defer func() { r.m.Resources, r.m.ActiveOCs = prevRes, prevOC }()

	prevDepth := r.depth
	r.depth = depth
	defer func() { r.depth = prevDepth }()

	s := &scope{resources: resources, base: base, depth: depth, floor: len(r.m.Stack)}
	for _, op := range ops {
		if err := r.work.step(); err != nil {
			return err
		}
		if r.work.operators++; r.work.operators%opsPerContextCheck == 0 {
			if err := r.ctx.Err(); err != nil {
				return fmt.Errorf("rendering: %w", err)
			}
		}
		if err := r.exec(s, op); err != nil {
			return err
		}
	}
	// A text object the stream leaves open paints its knocked-out glyphs.
	return r.flushText(s)
}

// exec runs one operator. It returns only an error that ends the render.
func (r *renderer) exec(s *scope, op content.Operation) error {
	if len(s.text.knock) > 0 {
		switch op.Operator {
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "Do", "BI", "sh", "BT":
			// What a text object holds back for its knockout paints before
			// anything painted after it (9.3.8).
			if err := r.flushText(s); err != nil {
				return err
			}
		}
	}
	switch op.Operator {
	case "m", "l", "c", "v", "y", "h", "re":
		r.construct(s, op)
		return nil
	case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "n":
		return r.paintPath(s, op.Operator)
	case "W":
		s.clipRule, s.clipSet = raster.NonZero, true
		return nil
	case "W*":
		s.clipRule, s.clipSet = raster.EvenOdd, true
		return nil
	case "Do":
		return r.do(s, op)
	case "BI":
		return r.inlineImage(s, op)
	case "sh":
		return r.shading(s, op)
	case "Tj", "TJ", "'", "\"":
		return r.showText(s, op)
	case "BT":
		s.beginText()
	case "ET":
		if err := r.endText(s); err != nil {
			return err
		}
	case "Q":
		if len(r.m.Stack) <= s.floor {
			return nil
		}
	case "cs", "CS":
		return r.selectSpace(op)
	case "sc", "SC", "scn", "SCN":
		if !r.fitsSpace(op) {
			return nil
		}
	}
	if err := r.m.ExecuteOne(r.ctx, op); err != nil {
		return fmt.Errorf("executing %s: %w", op.Operator, err)
	}
	r.syncClips()
	return nil
}

// selectSpace runs cs or CS, leaving the current colour space and colour as
// they were when the operand names a colour space the resources do not
// define.
//
// ISO 32000-1, 8.6.8, Table 74 requires the operand to name a colour space
// family or an entry of the /ColorSpace subdictionary of the resources, and
// says nothing of one that names neither. The graphics machine selects an
// unresolved space, which compliance judges as such, and which
// [renderer.colorFor] would paint black. Deliberate leniency toward that
// construct, as the renderers draw it: poppler 26.09.0
// (Gfx::opSetFillColorSpace reports "Bad color space" and changes nothing) and
// PDFium (pypdfium2 4.30.0) keep the space and colour in
// force, so a later sc or scn reads its components in it. PDF.js
// (ColorSpaceUtils.parse, "Unrecognized ColorSpace") selects DeviceGray
// instead, which agrees with them while DeviceGray is in force.
//
// # Corpus evidence
//
//   - litho/pdf resinherit_2b.pdf page 2: /CS4 cs, which the page's own
//     /Resources do not define (7.7.3.4), then 1 scn. poppler fills it white
//     in the initial DeviceGray.
//   - probe, pdf (TestUndefinedColourSpaceKeepsTheCurrentOne): red in
//     DeviceRGB, an undefined cs, then 0 0 1 sc fills blue in poppler and
//     PDFium, black in PDF.js.
func (r *renderer) selectSpace(op content.Operation) error {
	st := r.m.Current()
	fill, stroke := st.Fill, st.Stroke
	if err := r.m.ExecuteOne(r.ctx, op); err != nil {
		return fmt.Errorf("executing %s: %w", op.Operator, err)
	}
	st = r.m.Current()
	switch {
	case op.Operator == "cs" && st.Fill.Space.Family == "":
		r.skip("colour space", fmt.Errorf("cs names %q, which no resource defines", st.Fill.Space.Resource))
		st.Fill = fill
	case op.Operator == "CS" && st.Stroke.Space.Family == "":
		r.skip("colour space", fmt.Errorf("CS names %q, which no resource defines", st.Stroke.Space.Resource))
		st.Stroke = stroke
	}
	return nil
}

// fitsSpace reports whether the operands of sc, SC, scn or SCN are as many
// numbers as the colour space in force has components, or the space is a
// Pattern space or one the machine could not resolve, which the paint itself
// judges.
//
// ISO 32000-1, 8.6.8, Table 74 makes the number of operands depend on the
// current colour space, and says nothing of a colour with another count. The
// renderer leaves the colour in force then, as poppler 26.09.0 draws it
// (Gfx::opSetFillColor and its siblings report "Incorrect number of
// arguments" and change nothing). PDFium (pypdfium2 4.30.0) agrees on too few
// operands and reads the leading ones of too many.
//
// # Corpus evidence
//
//   - litho/pdf csnames_2b.pdf page 3: /CS2 names /CS0, which no reader takes as
//     a colour space, so DeviceGray stays in force, and 1 0 0 sc then fills
//     black in poppler.
func (r *renderer) fitsSpace(op content.Operation) bool {
	st := r.m.Current()
	space := st.Fill.Space
	if op.Operator == "SC" || op.Operator == "SCN" {
		space = st.Stroke.Space
	}
	if space.Family == "" || space.Family == graphics.FamilyPattern || space.Components == 0 {
		return true
	}
	n := 0
	for _, v := range op.Operands {
		if _, ok := document.Number(v); ok {
			n++
		}
	}
	if n == space.Components {
		return true
	}
	r.doc.Logger.Debug("render: colour operands do not fit the colour space; keeping the colour",
		slog.String("operator", op.Operator), slog.Int("operands", n), slog.Int("components", space.Components))
	return false
}

// syncClips keeps r.clips as long as the machine's stack: a q copies the
// clip of the state it saves, a Q drops the clip of the state it discards
// (ISO 32000-1, 8.4.2).
func (r *renderer) syncClips() {
	n := len(r.m.Stack)
	for len(r.clips) < n {
		r.clips = append(r.clips, r.clips[len(r.clips)-1])
	}
	if len(r.clips) > n {
		clear(r.clips[n:])
		r.clips = r.clips[:n]
	}
}

// clip returns the clip of the current graphics state.
func (r *renderer) clip() *clip {
	return r.clips[len(r.clips)-1]
}

// narrowed returns the current clip narrowed to the device-space path p filled
// with rule ([clip.withPath]).
func (r *renderer) narrowed(p geom.Path, rule raster.FillRule, snap bool) (*clip, error) {
	if n := r.clip().node; n != nil && len(n.tests) >= maxClipTests {
		// The paths under this one are rasterised over the page.
		r.countClip(image.Rect(0, 0, r.width, r.height))
	}
	return r.clip().withPath(r.ctx, p, rule, snap, r.width, r.height, r.budget)
}

// countClip counts what the paths of the current clip cost an element painted
// over box: each is rasterised there, or read from its coverage of the page.
func (r *renderer) countClip(box image.Rectangle) {
	n := r.clip().node
	if n == nil {
		return
	}
	box = box.Intersect(n.bounds)
	r.work.pixels(pixelsOf(box)*int64(len(n.tests)), costFill)
	r.work.pixels(n.crossed*int64(box.Dy()), costCrossing)
}

// setClip installs c as the clip of the current graphics state, refusing it
// when the masks the render keeps alive pass their budget.
func (r *renderer) setClip(c *clip) error {
	r.clips[len(r.clips)-1] = c
	live := 0
	for i, cl := range r.clips {
		var parent *clip
		if i > 0 {
			parent = r.clips[i-1]
		}
		live += cl.owns(parent)
	}
	if int64(live)*int64(r.width)*int64(r.height) > r.clipLimit {
		return pastRenderPixels(fmt.Errorf("%d live clip masks exceed %d times the render pixel budget", live, clipBudgetShare))
	}
	return nil
}

// toDevice returns the matrix from the current user space to device space.
func (r *renderer) toDevice() geom.Matrix {
	return geom.Matrix(r.m.Current().CTM).Mul(r.device)
}

// pageDevice returns the device matrix of the whole page's grid, of which
// the raster holds the pixels from [renderer.origin]: what decides a pixel
// on that grid, such as which image sample its centre falls in, is then
// computed as the whole page computes it, whatever window draws it, but for
// the rounding of the matrix moved by the origin and back.
func (r *renderer) pageDevice() geom.Matrix {
	d := r.device
	d[4] += float64(r.origin.X)
	d[5] += float64(r.origin.Y)
	return d
}

// numbers reads n numeric operands, false when op holds another count or a
// value that is no number. A viewer skips such an operator (poppler's Gfx
// reports "wrong number of args" and goes on).
func numbers(op content.Operation, n int) ([]float64, bool) {
	if len(op.Operands) != n {
		return nil, false
	}
	out := make([]float64, n)
	for i, v := range op.Operands {
		f, ok := document.Number(v)
		if !ok {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

// construct runs a path construction operator (ISO 32000-1, 8.5.2.1, Table
// 59), building the path in device space through the CTM, which cannot change
// inside a path object (8.2, Figure 9).
func (r *renderer) construct(s *scope, op content.Operation) {
	m := r.toDevice()
	pt := func(v []float64, i int) geom.Point { return m.Apply(geom.Point{X: v[i], Y: v[i+1]}) }
	switch op.Operator {
	case "m":
		if v, ok := numbers(op, 2); ok {
			p := pt(v, 0)
			// Room for this point and the next: a path of one line, the
			// commonest, then grows its points once.
			s.path.Pts = slices.Grow(s.path.Pts, 2)
			s.path.MoveTo(p)
			s.start, s.cur, s.hasCur = p, p, true
		}
	case "l":
		if v, ok := numbers(op, 2); ok && s.hasCur {
			s.cur = pt(v, 0)
			s.path.LineTo(s.cur)
		}
	case "c":
		if v, ok := numbers(op, 6); ok && s.hasCur {
			s.cur = pt(v, 4)
			s.path.CubicTo(pt(v, 0), pt(v, 2), s.cur)
		}
	case "v":
		// The first control point is the current point.
		if v, ok := numbers(op, 4); ok && s.hasCur {
			c0 := s.cur
			s.cur = pt(v, 2)
			s.path.CubicTo(c0, pt(v, 0), s.cur)
		}
	case "y":
		// The second control point is the end point.
		if v, ok := numbers(op, 4); ok && s.hasCur {
			s.cur = pt(v, 2)
			s.path.CubicTo(pt(v, 0), s.cur, s.cur)
		}
	case "h":
		if s.hasCur {
			s.path.Close()
			s.cur = s.start
		}
	case "re":
		// Table 59: x y m, x+w y l, x+w y+h l, x y+h l, h.
		if v, ok := numbers(op, 4); ok {
			x, y, w, h := v[0], v[1], v[2], v[3]
			p := m.Apply(geom.Point{X: x, Y: y})
			s.path.Pts = slices.Grow(s.path.Pts, 4) // the four corners, at once
			s.path.MoveTo(p)
			s.path.LineTo(m.Apply(geom.Point{X: x + w, Y: y}))
			s.path.LineTo(m.Apply(geom.Point{X: x + w, Y: y + h}))
			s.path.LineTo(m.Apply(geom.Point{X: x, Y: y + h}))
			s.path.Close()
			s.start, s.cur, s.hasCur = p, p, true
		}
	}
}

// paintPath runs a path-painting operator (ISO 32000-1, 8.5.3.1, Table 60),
// then applies a pending W or W*, which takes effect after the painting
// (8.5.4), and ends the path object.
func (r *renderer) paintPath(s *scope, operator string) error {
	defer func() {
		s.path = geom.Path{}
		s.hasCur, s.clipSet = false, false
	}()
	switch operator {
	case "s", "b", "b*":
		if s.hasCur {
			s.path.Close()
		}
	}
	st := r.m.Current()
	if !st.SkipExtraction && !s.path.Empty() && !r.omits(models.RenderPaths) {
		var err error
		switch operator {
		case "f", "F", "B", "b":
			err = r.fill(s, raster.NonZero, st)
		case "f*", "B*", "b*":
			err = r.fill(s, raster.EvenOdd, st)
		}
		if err != nil {
			return err
		}
		switch operator {
		case "S", "s", "B", "B*", "b", "b*":
			if err := r.stroke(s, st); err != nil {
				return err
			}
		}
	}
	if !s.clipSet || !s.hasCur {
		// A W with no path built leaves the clip as it was, as poppler and
		// PDF.js have it, and as [graphics.Machine] tracks it.
		return nil
	}
	c, err := r.narrowed(s.path, s.clipRule, true)
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("clipping path", err)
		return nil
	}
	return r.setClip(c)
}

// fill fills the current path with rule in the fill colour (ISO 32000-1,
// 8.5.3.3).
func (r *renderer) fill(s *scope, rule raster.FillRule, st *graphics.State) error {
	path := s.path
	if r.adjusts() {
		if adj, ok := adjustedRect(path); ok {
			path = adj
		}
	}
	cov, err := r.coverage(path, rule)
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("fill", err)
		return nil
	}
	return r.paintCoverage(s, cov, st.Fill, st.FillAlpha, false)
}

// coverage rasterises the device path p under the current clip.
func (r *renderer) coverage(p geom.Path, rule raster.FillRule) (*raster.Coverage, error) {
	return r.pathCoverage(p, rule, false, false)
}

// glyphFill rasterises the device outline of a glyph as [renderer.coverage]
// does, its coverage before the clip taken from [Options.Shared] when the
// render shares one. With whole, the clip lets each pixel through whole or
// not at all ([clip.binaryIn]), as poppler draws a glyph's bitmap: Splash
// paints it pixel by pixel where SplashClip::test passes
// (Splash::fillGlyph2). Otherwise the clip cuts the glyph at its exact edge.
func (r *renderer) glyphFill(p geom.Path, whole bool) (*raster.Coverage, error) {
	return r.pathCoverage(p, raster.NonZero, true, whole)
}

// pathCoverage is [renderer.coverage], glyph marking a glyph outline and
// whole testing the clip pixel by pixel.
func (r *renderer) pathCoverage(p geom.Path, rule raster.FillRule, glyph, whole bool) (*raster.Coverage, error) {
	b, ok := p.Bounds()
	if !ok {
		return &raster.Coverage{}, nil
	}
	return r.clippedCoverage(b, whole, func(made *surface.Mask) (*raster.Coverage, error) {
		r.work.pixels(crossings(p, r.height), costCrossing)
		if !glyph || rule != raster.NonZero || r.shared == nil {
			return raster.Fill(r.ctx, p, rule, r.width, r.height, made)
		}
		shared, err := r.shared.fill(r.ctx, p, r.width, r.height)
		if err != nil {
			return nil, err
		}
		// The shared coverage is the path's alone; the mask multiplies a
		// copy as [raster.Fill] multiplies its values.
		cov := &raster.Coverage{X: shared.X, Y: shared.Y, Width: shared.Width, Height: shared.Height, A: slices.Clone(shared.A)}
		if made != nil {
			for y := range cov.Height {
				row := cov.A[y*cov.Width : (y+1)*cov.Width]
				in := made.A[(cov.Y+y)*made.Width+cov.X:]
				for x := range row {
					row[x] *= in[x]
				}
			}
		}
		return cov, nil
	})
}

// clippedCoverage returns the coverage fill computes of a shape within b, in
// device space, under the current clip. fill multiplies it by the mask it is
// given, as [raster.Fill] does, unless that is nil. whole tests the clip pixel by
// pixel.
func (r *renderer) clippedCoverage(b geom.Rect, whole bool, fill func(made *surface.Mask) (*raster.Coverage, error)) (*raster.Coverage, error) {
	c := r.clip()
	if c.empty() {
		return &raster.Coverage{}, nil
	}
	rect := c.rect
	if whole {
		rect = pixelRect(rect)
	}
	if b.Max.X <= rect.Min.X || b.Min.X >= rect.Max.X || b.Max.Y <= rect.Min.Y || b.Min.Y >= rect.Max.Y {
		return &raster.Coverage{}, nil
	}
	if !r.anyWithin(r.pixelRect(b)) {
		return &raster.Coverage{}, nil
	}
	// Tested pixel by pixel, the clip's paths do not multiply the coverage.
	var made *surface.Mask
	if c.node != nil && c.node.values != nil && !whole {
		made = c.node.values
	}
	cov, err := fill(made)
	if err != nil {
		return nil, fmt.Errorf("rasterising: %w", err)
	}
	box := image.Rect(cov.X, cov.Y, cov.X+cov.Width, cov.Y+cov.Height)
	r.work.pixels(pixelsOf(box), costFill)
	r.countClip(box)
	switch {
	case cov.Empty():
	case whole:
		tests, err := c.binaryIn(r.ctx, box, r.width, r.height)
		if err != nil {
			return nil, err
		}
		for i, v := range tests {
			cov.A[i] *= v
		}
	case c.node != nil && made == nil:
		// The clip's coverage over the pixels the path covers multiplies
		// the path's, as [raster.Fill] multiplies by a mask.
		values, err := c.node.in(r.ctx, box)
		if err != nil {
			return nil, err
		}
		for i, v := range values {
			cov.A[i] *= v
		}
		c.applyRect(cov)
	default:
		c.applyRect(cov)
	}
	r.keepWithin(cov.A, box)
	return cov, nil
}

// withinTile is the side, in device pixels, of the tiles [renderer.anyWithin]
// summarises [Options.Within] in: a tile is marked when it holds a marked
// pixel. 32 makes the summary a thousandth of the mask, and an element
// whose bounds miss every marked tile costs the reading of its tiles.
const withinTile = 32

// anyWithin reports whether the device pixels b may hold a pixel
// [Options.Within] marks, always true without it. An element that paints
// within b alone paints nothing a caller reads when it reports false, and is
// skipped.
func (r *renderer) anyWithin(b image.Rectangle) bool {
	if r.within == nil {
		return true
	}
	b = b.Intersect(image.Rect(0, 0, r.width, r.height))
	if b.Empty() {
		return false
	}
	tw := (r.width + withinTile - 1) / withinTile
	if r.withinTiles == nil {
		r.withinTiles = make([]bool, tw*((r.height+withinTile-1)/withinTile)) // fits int: ceil(w/32)*ceil(h/32) <= w*h <= MaxRenderPixels (page group)
		for y := range r.height {
			row := r.within.A[y*r.width : (y+1)*r.width]
			for x, v := range row {
				if v != 0 {
					r.withinTiles[(y/withinTile)*tw+x/withinTile] = true
				}
			}
		}
	}
	for ty := b.Min.Y / withinTile; ty <= (b.Max.Y-1)/withinTile; ty++ {
		for tx := b.Min.X / withinTile; tx <= (b.Max.X-1)/withinTile; tx++ {
			if r.withinTiles[ty*tw+tx] {
				return true
			}
		}
	}
	return false
}

// keepWithin zeroes the values, row by row over box, of the pixels
// [Options.Within] leaves out, so nothing is painted there. The pixels it
// keeps keep their values, so they paint as they would without it.
func (r *renderer) keepWithin(values []float32, box image.Rectangle) {
	if r.within == nil {
		return
	}
	w := box.Dx()
	for y := box.Min.Y; y < box.Max.Y; y++ {
		row := values[(y-box.Min.Y)*w : (y-box.Min.Y+1)*w]
		in := r.within.A[y*r.width+box.Min.X : y*r.width+box.Max.X]
		for x, keep := range in {
			if keep == 0 {
				row[x] = 0
			}
		}
	}
}

// stroke strokes the current path in the stroke colour (ISO 32000-1,
// 8.5.3.2). The path is mapped back to user space so the pen is the line
// width in user space; a CTM that cannot be inverted strokes nothing.
func (r *renderer) stroke(s *scope, st *graphics.State) error {
	m := r.toDevice()
	inv, ok := m.Invert()
	if !ok {
		return nil
	}
	style := stroke.Style{
		Width:      st.LineWidth,
		Cap:        stroke.Cap(st.LineCap),
		Join:       stroke.Join(st.LineJoin),
		MiterLimit: st.MiterLimit,
		Dash:       st.Dash.Array,
		DashPhase:  st.Dash.Phase,
	}
	var adjust func(geom.Point) geom.Point
	if r.adjusts() {
		adjust = strokeAdjustment(s.path, style, m)
	}
	cov, _, _, err := r.strokeCoverage(s.path.Transform(inv), style, m, adjust)
	if err != nil {
		if fatal(err) {
			return err
		}
		r.skip("stroke", err)
		return nil
	}
	return r.paintCoverage(s, cov, st.Stroke, st.StrokeAlpha, true)
}

// maxStrokePoints is the most points the outline of a stroke is held with; a
// stroke of more is read as a stream, a strip of the page at a time
// ([stroke.Stream]). It bounds memory, not what is drawn, as the segments a fill
// is held flattened with do.
const maxStrokePoints = 1 << 17

// strokeCoverage rasterises under the current clip the stroke of the user-space
// path p with style under the matrix m to device space, each point of its outline
// moved by adjust unless that is nil. It returns the bounds of the outline too,
// false when it has none.
func (r *renderer) strokeCoverage(p geom.Path, style stroke.Style, m geom.Matrix, adjust func(geom.Point) geom.Point) (*raster.Coverage, geom.Rect, bool, error) {
	outline, err := stroke.OutlineWithin(p, style, m, 0, maxStrokePoints)
	if err == nil {
		if adjust != nil {
			for i, pt := range outline.Pts {
				outline.Pts[i] = adjust(pt)
			}
		}
		bounds, ok := outline.Bounds()
		cov, err := r.coverage(outline, raster.NonZero)
		return cov, bounds, ok, err
	}
	if !errors.Is(err, stroke.ErrTooComplex) {
		return nil, geom.Rect{}, false, fmt.Errorf("stroking: %w", err)
	}
	page := geom.Rect{Max: geom.Point{X: float64(r.width), Y: float64(r.height)}}
	st, err := stroke.NewStream(r.ctx, p, style, m, 0, page)
	if err != nil {
		return nil, geom.Rect{}, false, fmt.Errorf("stroking: %w", err)
	}
	read := st.Read
	if adjust != nil {
		read = func(ctx context.Context, view geom.Rect, emit func([]geom.Point)) error {
			return st.Read(ctx, view, func(pts []geom.Point) {
				for i, pt := range pts {
					pts[i] = adjust(pt)
				}
				emit(pts)
			})
		}
	}
	bounds, ok := st.Bounds()
	if !ok {
		return &raster.Coverage{}, bounds, false, nil
	}
	cov, err := r.clippedCoverage(bounds.Grow(1), false, func(made *surface.Mask) (*raster.Coverage, error) {
		// An outline on each side of the path, and a dash a pixel along it.
		across := m.Mul(geom.Matrix{0, 1, 1, 0, 0, 0})
		r.work.pixels(4*(crossings(p.Transform(m), r.height)+crossings(p.Transform(across), r.width)), costCrossing)
		return raster.FillStream(r.ctx, raster.Stream{Steps: st.Steps(), Read: read}, raster.NonZero, r.width, r.height, made)
	})
	return cov, bounds, true, err
}

// paintCoverage paints cov in colour c at constant alpha a: a solid colour,
// or a pattern (ISO 32000-1, 8.7.3.1), through the current group with the
// effects of the graphics state. stroke says c is the stroking colour, whose
// overprint parameter is /OP rather than /op (8.6.7).
func (r *renderer) paintCoverage(s *scope, cov *raster.Coverage, c graphics.Color, a float64, stroke bool) error {
	if cov == nil || cov.Empty() || r.bounded(coverageRect(cov)) {
		return nil
	}
	if c.Space.Family == graphics.FamilyPattern {
		return r.patternFill(s, cov, c, a)
	}
	conv, paints := r.colorFor(s, c.Space)
	if !paints {
		return nil
	}
	cr, cg, cb := conv.RGB(c.Components)
	st := r.m.Current()
	fx := r.effectsOf(st, a)
	sol := r.solidOf(s, c, [3]float32{cr, cg, cb})
	fx.keep, fx.spots = r.overprintPaint(s, st, c, stroke, &sol, true)
	return r.paintSolid(cov, sol, fx)
}

// components resolves the component count of a shading's colour space.
func (r *renderer) components(ctx context.Context, cs ast.PdfObject) (int, error) {
	space, err := graphics.DescribeColorSpace(ctx, r.doc, cs)
	if err != nil {
		return 0, err
	}
	if space.Components < 1 {
		return 0, fmt.Errorf("colour space %s has no components", space.Family)
	}
	return space.Components, nil
}
