package typeset

import (
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// cellUse is a cell of a [Tiling.Key] as the file holds it: a form XObject, or,
// with group set, one that is a transparency group too.
type cellUse struct {
	key   any
	group bool
}

// cellFill fills the path pa with the one cell its tiling draws: the form
// XObject of the cell (ISO 32000-1, 8.10), which the file holds once, under the
// path as a clip. Less than opaque, or under a blend mode, the form is an
// isolated transparency group (11.4), for the cell to fade or blend as a whole,
// as that of a pattern does (11.6.7). A cell drawn as a [Cell.Shading] fills
// the path as one.
func (p *pageWriter) cellFill(ctx context.Context, pa *Path, opacity float64) error {
	t := pa.Fill.Tiling
	use := cellUse{key: t.Key, group: round(opacity) != 1 || p.blend != BlendNormal}
	name, named := p.cells[use]
	if !named {
		ref, written := p.w.cells[use]
		if !written {
			cell := t.Draw(len(p.w.cells))
			if cell.Near != "" && !slices.Contains(p.w.near, cell.Near) {
				p.w.near = append(p.w.near, cell.Near)
			}
			if sh := cell.Shading; sh != nil {
				placed := *sh
				placed.Transform = sh.Transform.OrIdentity().Then(t.Transform.OrIdentity())
				fill := &Path{Ops: pa.Ops, Fill: &Fill{Rule: pa.Fill.Rule, Shading: &placed}, Parent: pa.Parent, Order: pa.Order}
				check := validator{version: p.w.version, untagged: true}
				if err := check.fragments(ctx, []Fragment{&Path{Ops: fill.Ops, Fill: fill.Fill}}, 1); err != nil {
					return fmt.Errorf("page %d: tiling: %w", p.index+1, err)
				}
				return p.shadingFill(ctx, fill, opacity)
			}
			var err error
			if ref, err = p.cellForm(ctx, t, cell.Content, use.group); err != nil {
				return err
			}
			if p.w.cells == nil {
				p.w.cells = make(map[cellUse]ast.PdfIndirectRef)
			}
			p.w.cells[use] = ref
		}
		p.forms++
		name = fmt.Sprintf("Fm%d", p.forms)
		p.xobjs = append(p.xobjs, xobjUse{name: name, ref: ref})
		if p.cells == nil {
			p.cells = make(map[cellUse]string)
		}
		p.cells[use] = name
	}
	p.mark(pa.Parent, pa.Order)
	a := p.currentAlpha()
	a.fill = opacity
	p.setAlpha(a)
	p.buf.WriteString("q\n")
	if err := p.clip(ctx, pa); err != nil {
		return err
	}
	m := t.Transform.OrIdentity().Then(Translate(p.off.X, p.off.Y))
	for _, v := range [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		p.buf.WriteString(writer.FormatReal(float64(fine(v))))
		p.buf.WriteByte(' ')
	}
	p.buf.WriteString("cm\n")
	p.named(name, "Do")
	p.buf.WriteString("Q\n")
	return nil
}

// cellForm writes content, that of the cell of t, as a form XObject, a
// transparency group for group, and returns its reference. The form costs the
// memory budget what one of a group does ([groupFormCost]), and its stream is
// charged, or goes to the spool, at once: one page can paint any number of
// cells.
func (p *pageWriter) cellForm(ctx context.Context, t *Tiling, content []Fragment, group bool) (ast.PdfIndirectRef, error) {
	check := validator{version: p.w.version, untagged: true, images: map[*ImageSource]bool{}}
	if err := check.fragments(ctx, content, 1); err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("page %d: tiling: %w", p.index+1, err)
	}
	if err := p.w.mem.ChargeUnits(1, groupFormCost, "drawn cells"); err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("writing page %d: %w", p.index+1, err)
	}
	p.w.charged += groupFormCost
	cw := newPageWriter(p.w, p.index, &Page{Width: t.Width, Height: t.Height})
	cw.steps, cw.bare = p.steps, true
	if err := cw.fragments(ctx, content, 1); err != nil {
		return ast.PdfIndirectRef{}, err
	}
	p.steps = cw.steps
	dict := ast.PdfDict{
		"Type":      ast.PdfName("XObject"),
		"Subtype":   ast.PdfName("Form"),
		"BBox":      ast.PdfArray{ast.PdfInt(0), ast.PdfInt(0), fine(t.Width), fine(t.Height)},
		"Resources": cw.resources(),
	}
	if group {
		dict["Group"] = ast.PdfDict{"Type": ast.PdfName("Group"), "S": ast.PdfName("Transparency"), "I": ast.PdfBool(true)}
	}
	data := cw.buf.Bytes()
	p.w.hashBytes(data)
	stream, err := p.w.flateStream(dict, data)
	if err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("writing page %d: %w", p.index+1, err)
	}
	ref := p.w.alloc.Alloc(stream)
	if err := p.w.spill(ctx); err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("writing page %d: %w", p.index+1, err)
	}
	return ref, nil
}
