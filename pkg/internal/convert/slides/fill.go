package slides

import (
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// fill returns what paints the area ops encloses, box being the shape's box
// the fill is fitted to (ECMA-376 Part 1, 20.1.8: solidFill, gradFill,
// blipFill, pattFill): a solid colour, tinted by the path's fill mode
// (shape.Shade), and a gradient through the shape engine's fill; a picture or
// a pattern through the builder's own, which draw a vector picture and a
// pattern's pixel cell the engine does not. A shape may have many outlines,
// each filled by a call: once the context has ended they draw nothing.
func (b *builder) fill(f *Fill, box typeset.Rect, ops []typeset.PathOp, mode shape.FillMode) []typeset.Fragment {
	if f == nil || len(ops) == 0 || !b.inReach(box) || b.ctx.Err() != nil {
		return nil
	}
	if f.Fade != nil {
		plain := *f
		plain.Fade = nil
		return shape.Faded(ops, box, b.gradientPaint(f.Fade), b.fill(&plain, box, ops, mode))
	}
	switch f.Kind {
	case FillSolid:
		if f.Color.A <= 0 {
			return nil
		}
		return shape.Fill(ops, box, shape.Paint{Kind: shape.PaintSolid, Color: shape.Shade(typeset.Color(f.Color), mode)})
	case FillGradient:
		if f.Gradient == nil || len(f.Gradient.Stops) < 2 {
			return nil
		}
		return shape.Fill(ops, box, b.gradientPaint(f.Gradient).Shaded(mode))
	case FillPicture:
		content := b.pictureFill(f.Picture, f, box)
		if len(content) == 0 {
			return nil
		}
		return []typeset.Fragment{&typeset.Group{Transform: typeset.Identity, Opacity: 1, Clip: &typeset.Path{Ops: ops, Fill: &typeset.Fill{}}, Content: content}}
	case FillPattern:
		return b.patternFill(f, box, ops)
	case FillNone:
	}
	return nil
}

// gradientPaint returns the shape engine's paint of the gradient g, its stops
// fitted to what a shading holds, with a warning when that samples them.
func (b *builder) gradientPaint(g *Gradient) shape.Paint {
	if p, ok := b.fillPaints[g]; ok {
		return p
	}
	p := shape.Paint{
		Kind: shape.PaintGradient, Angle: g.Angle, Scaled: g.Scaled, Upright: g.Upright, Radial: g.Radial, Circle: g.Circle, Tile: g.Tile,
		Rings: g.Rings, Page: g.Page, Rect: g.Rect, Off: [2]float64{2*g.CenterX - 1, 2*g.CenterY - 1},
	}
	stops := g.Stops
	if g.Blend != nil {
		stops = g.Blend
	}
	for _, st := range stops {
		p.Stops = append(p.Stops, typeset.ColorStop{Offset: st.Position, Color: typeset.Color(st.Color)})
	}
	var sampled bool
	if p.Stops, sampled = typeset.FitStops(p.Stops); sampled {
		b.warn(warn.LimitReached, warn.Approximated, typeset.SampledStops)
	}
	p = p.Placed(b.ctx, b.fillPlace.OrIdentity(), b.fillPaths)
	if len(b.fillPaths) > 0 {
		// Placing a paint may read every outline of the shape.
		if b.fillPaints == nil {
			b.fillPaints = map[*Gradient]shape.Paint{}
		}
		b.fillPaints[g] = p
	}
	return p
}

// pictureFill returns the fragments of the picture pic over box:
// stretched to it, or, for a tiled fill, a tiling pattern of one cell
// (ISO 32000-1, 8.7.3.1) the reader repeats over the box: the picture at
// its natural size times the rule's scales, the first tile aligned in
// the box and moved by the rule's offsets (ECMA-376 Part 1, 20.1.8.58
// tile). A fill whose cells over the box pass [shape.MaxTileCells] repeats a
// larger tile ([shape.TileSize]), with a warning.
//
// # Corpus evidence
//
//   - openxmlsdk/pptx: O12_templates/FamilyTree_TP10107970.potx prints in
//     PowerPoint its theme's tiled background, a 6-point texture under sx
//     35% and sy 40%, as a tiling pattern of one 2.16-point cell.
func (b *builder) pictureFill(pic *layout.Picture, f *Fill, box typeset.Rect) []typeset.Fragment {
	if pic == nil || (pic.Source == nil && pic.Vector == nil) {
		b.warn(warn.PictureMissing, warn.Omitted, "a picture fill has no picture and paints nothing")
		return nil
	}
	if f.Stretched != nil {
		if stretched, larger := f.Stretched(box); stretched {
			b.warn(warn.ContentUnsupported, warn.Approximated, stretchedTileMessage)
		} else if larger {
			b.warn(warn.LimitReached, warn.Approximated, shape.LargerTiles)
		}
	}
	if !f.Tile {
		return b.picture(pic, box)
	}
	rule := TileRule{ScaleX: 1, ScaleY: 1}
	if f.TileRule != nil {
		rule = *f.TileRule
	}
	w, h := float64(pic.Width*rule.ScaleX), float64(pic.Height*rule.ScaleY)
	if !numeric.PositiveFinite(w) || !numeric.PositiveFinite(h) {
		b.warn(warn.ContentUnsupported, warn.Approximated, stretchedTileMessage)
		return b.picture(pic, box)
	}
	w, h, grown := shape.TileSize(box, w, h)
	if grown {
		b.warn(warn.LimitReached, warn.Approximated, shape.LargerTiles)
	}
	content := b.picture(pic, typeset.Rect{Width: w, Height: h})
	if f := b.tiling(box, rule, w, h, content); f != nil {
		return f
	}
	return b.picture(pic, box)
}

// stretchedTileMessage warns of a tiled picture fill drawn as one picture.
const stretchedTileMessage = "a tiled picture fill whose tile has no size is stretched instead"

// tiling returns the path filling box with a tiling pattern of one cell
// of w by h drawn by content, its first tile placed by rule's alignment
// and offsets; nil when the placement is not finite.
func (b *builder) tiling(box typeset.Rect, rule TileRule, w, h float64, content []typeset.Fragment) []typeset.Fragment {
	x := box.X + float64(rule.AlignX*(box.Width-w)) + rule.OffsetX
	y := box.Y + float64(rule.AlignY*(box.Height-h)) + rule.OffsetY
	if !numeric.Finite(x) || !numeric.Finite(y) {
		return nil
	}
	return []typeset.Fragment{shape.Tiled(box, typeset.Rect{X: x, Y: y, Width: w, Height: h}, content)}
}

// picture returns the fragments that paint pic into r.
func (b *builder) picture(pic *layout.Picture, r typeset.Rect) []typeset.Fragment {
	if pic == nil || r.Width <= 0 || r.Height <= 0 {
		return nil
	}
	return pic.Paint(b.ctx, r)
}

// patternFill returns the pattern fill f of the area ops encloses within
// box: the lines of its hatch over its background color, or its preset's 8 by
// 8 tile at 96 pixels to the inch, through the shape engine (ECMA-376 Part 1,
// 20.1.8.47 pattFill, 20.1.10.51 ST_PresetPatternVal).
//
// # Corpus evidence
//
//   - litho/pptx: background-pattern's dkDnDiag slide prints in PowerPoint's
//     reference as diagonal bands 3 points apart, the preset's 4-pixel
//     pitch at 96 pixels to the inch.
func (b *builder) patternFill(f *Fill, box typeset.Rect, ops []typeset.PathOp) []typeset.Fragment {
	if f.Hatch == nil {
		if f.Color.A > 0 && shape.PatternBlended(f.Pattern, box) {
			b.warn(warn.LimitReached, warn.Approximated, "the pattern "+quote(f.Pattern)+" takes too many lines and is drawn as a blend of its colors")
		}
		return shape.Fill(ops, box, shape.Paint{Kind: shape.PaintPattern, Pattern: f.Pattern, Color: typeset.Color(f.Color), Background: typeset.Color(f.Background)})
	}
	var out []typeset.Fragment
	if f.Background.A > 0 {
		out = append(out, &typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: typeset.Color(f.Background), Rule: shape.FillRule}})
	}
	h := *f.Hatch
	h.Color = typeset.Color(f.Color)
	return append(out, h.Draw(b.ctx, ops, box, b.fillPlace.OrIdentity())...)
}
