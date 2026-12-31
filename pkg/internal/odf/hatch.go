package odf

import (
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Lines returns h as the lines that draw it, scale times draw:distance apart
// and alpha opaque.
func (h *Hatch) Lines(scale, alpha float64) office.Hatch {
	col := typeset.Color(h.Color.CSS())
	col.A = alpha
	return office.Hatch{Style: office.ParseHatchStyle(h.Style), Distance: float64(h.Distance * scale), Angle: h.Rotation, Color: col}
}
