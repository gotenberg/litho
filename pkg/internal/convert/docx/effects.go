package docx

import (
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// effectList returns the effects of a shape or a picture whose properties
// are spPr and whose style reference is style (ECMA-376 Part 1, 20.1.8.26
// effectLst, 20.1.4.2.7 effectRef), nil for none, and warns of the
// members litho does not draw.
func (d *document) effectList(spPr, style *ooxml.Element) *css.OfficeEffects {
	return ooxml.DrawnEffects(spPr, style, d.theme, d.warn)
}

// withEffects returns the picture pic with the effects fx drawn around
// it: the reflection, shadow and glow under it, its silhouette the paths
// it paints, or its box for a raster picture, then the vector copies of
// its preset shadow ([officefx.PresetUnder]); a blur, a fill overlay or a
// soft edge turn it into one bitmap ([officefx.Content]); an inner shadow
// paints over its fills and under its lines. fills returns the shape's fills
// in the box, which pic's content opens with, nil for a pic whose whole
// content the shadow falls in. withEffects returns pic itself when fx is nil.
func (d *document) withEffects(pic *layout.Picture, fx *css.OfficeEffects, fills func(context.Context, typeset.Rect) []typeset.Fragment) *layout.Picture {
	if fx == nil || pic == nil {
		return pic
	}
	out := &layout.Picture{Width: pic.Width, Height: pic.Height, NoNaturalWidth: pic.NoNaturalWidth, NoNaturalHeight: pic.NoNaturalHeight, NoRatio: pic.NoRatio}
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		content := pic.Paint(ctx, r)
		if len(content) == 0 {
			return nil
		}
		mem := limits.BudgetFrom(ctx)
		src := &officefx.Source{Paths: silhouette(mem, content, r, pic.Vector == nil), Bounds: r, Content: content}
		at := firstStroke(content)
		if src.Fills = src.Paths; fills != nil && fx.InnerShadow != nil {
			filled := fills(ctx, r)
			// A box drawn thinner than r may have lost some of them.
			at = min(len(filled), len(content))
			src.Fills = silhouette(mem, filled, r, false)
		}
		d.effectPixels.Bind(ctx)
		out, notes, err := officefx.Under(ctx, src, fx, &d.effectPixels)
		d.effectFailed(notes, err)
		if fx.Preset != nil {
			copies, _ := officefx.PresetUnder(src, fx.Preset)
			out = append(out, copies...)
		}
		inner, notes, err := officefx.Inner(ctx, src, fx, &d.effectPixels)
		d.effectFailed(notes, err)
		whole, notes, err := officefx.Content(ctx, src, fx, &d.effectPixels)
		d.effectFailed(notes, err)
		if whole != nil {
			content, at = []typeset.Fragment{whole}, 1
		}
		if inner != nil {
			content = slices.Insert(slices.Clip(content), at, inner)
		}
		return append(out, content...)
	}
	return out
}

// firstStroke returns the index in content of its first stroked path, the
// lines a shape paints after its fills, its length for none.
func firstStroke(content []typeset.Fragment) int {
	for i, c := range content {
		if p, ok := c.(*typeset.Path); ok && p.Stroke != nil {
			return i
		}
	}
	return len(content)
}

// effectFailed settles what drawing a drawing's effects noted and its
// error: an effect drawn coarser warns; an error that ends
// the conversion fails it, any other leaves the effect out with a
// warning.
func (d *document) effectFailed(notes officefx.Notes, err error) {
	if notes.Reduced {
		d.warn(warn.LimitReached, warn.Approximated, "drawing effects past "+effect.Caps()+" are drawn at a lower resolution")
	}
	switch {
	case err == nil:
	case limits.Stops(err):
		if d.err == nil {
			d.err = fmt.Errorf("drawing effects: %w", err)
		}
	default:
		d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a drawing's effects are not drawn: %v", err))
	}
}

// silhouette returns the outlines the fragments frags paint, in page
// points: each filled path by its rule, each stroked one at its width, a
// group's under its transform; a picture's box r when box is set, the
// silhouette of a raster picture.
func silhouette(mem *limits.Budget, frags []typeset.Fragment, r typeset.Rect, box bool) []effect.Path {
	if box {
		return []effect.Path{{Ops: typeset.RectOps(r)}}
	}
	var out []effect.Path
	var walk func(frags []typeset.Fragment, m typeset.Matrix, depth int)
	walk = func(frags []typeset.Fragment, m typeset.Matrix, depth int) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				for _, p := range officefx.Outlines(mem, v) {
					p.Ops = typeset.MapOps(p.Ops, m)
					out = append(out, p)
				}
			case *typeset.Image:
				out = append(out, effect.Path{Ops: typeset.MapOps(typeset.RectOps(v.Rect), m)})
			case *typeset.Group:
				if depth < layout.MaxVectorDepth {
					t := v.Transform.OrIdentity()
					walk(v.Content, t.Then(m), depth+1)
				}
			}
		}
	}
	walk(frags, typeset.Identity, 0)
	return out
}
