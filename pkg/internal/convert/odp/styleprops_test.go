package odp

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/odf"
)

// TestLayerOf_ReadOnce checks that the properties of a style, and of the
// default one, are read once, however many shapes ask for them.
func TestLayerOf_ReadOnce(t *testing.T) {
	pkg, err := odf.Open(t.Context(), flat{auto: `<style:style style:name="a" style:family="graphic"><style:graphic-properties draw:fill="none"/><style:text-properties fo:color="#ff0000"/></style:style>`}.bytes(), odf.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := newReader(t.Context(), pkg, nil, &impress)
	st := r.styles.Style(odf.ScopeContent, odf.FamilyGraphic, "a")
	if st == nil {
		t.Fatal("no style")
	}
	if l := r.layerOf(st); l.graphic.Get("draw:fill") != "none" || l.text.Get("fo:color") != "#ff0000" || !l.shapeAuto {
		t.Errorf("properties read as %+v", l)
	}
	r.baseLayer()
	if n := testing.AllocsPerRun(10, func() { r.layerOf(st); r.baseLayer() }); n != 0 {
		t.Errorf("%v allocations to ask again, want none", n)
	}
}
