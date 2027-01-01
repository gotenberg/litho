package slides

import (
	"crypto/sha256"
	"image"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestEffectBitmaps_DrawnOnce checks that a shape two slides hold paints one
// bitmap for both, written once, and that one that differs in anything its
// effects are drawn from paints its own.
func TestEffectBitmaps_DrawnOnce(t *testing.T) {
	t.Parallel()
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range src.Pix {
		src.Pix[i] = 255
	}
	one, two := source(t, src), source(t, src)
	// made returns a new shape with every effect a cached bitmap draws.
	made := func(change func(*Shape)) *Shape {
		s := &Shape{
			Box: typeset.Rect{X: 100, Y: 100, Width: 80, Height: 60}, Geometry: &shape.Geometry{Preset: "rect"},
			Fill:        Fill{Kind: FillSolid, Color: css.Color{B: 1, A: 0.8}},
			FillOverlay: &FillOverlay{Fill: Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{G: 1, A: 1}}}}}},
			Shadow:      &Shadow{Color: css.Color{A: 1}, Opacity: 0.5, OffsetX: 4, Blur: 6},
			Glow:        &Glow{Color: css.Color{R: 1, A: 1}, Opacity: 0.5, Radius: 5},
			InnerShadow: &Shadow{Color: css.Color{A: 1}, Opacity: 0.5, OffsetX: 2, Blur: 3},
		}
		if change != nil {
			change(s)
		}
		return s
	}
	bitmaps := func(change func(*Shape)) (first, second []*typeset.ImageSource) {
		d := deck(&Slide{Shapes: []*Shape{made(nil)}}, &Slide{Shapes: []*Shape{made(change)}})
		d.Effects = EffectsPowerPoint
		pages := convert(t, d, office.Options{}).Pages
		read := func(i int) (out []*typeset.ImageSource) {
			var ps []placed
			flatten(pages[i].Content, typeset.Identity, 1, &ps)
			for _, p := range ps {
				if p.img != nil {
					out = append(out, p.img.Source)
				}
			}
			return out
		}
		return read(0), read(1)
	}
	first, second := bitmaps(nil)
	if len(first) != 4 || !reflect.DeepEqual(first, second) || first[0] != second[0] {
		t.Fatalf("%d and %d bitmaps of one shape on two slides, want the same 4", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Errorf("bitmap %d drawn again for the second slide", i)
		}
	}
	for name, tc := range map[string]struct {
		change func(*Shape)
		kept   int
	}{
		"moved":          {func(s *Shape) { s.Box.X++ }, 0},
		"outline":        {func(s *Shape) { s.Geometry = &shape.Geometry{Preset: "ellipse"} }, 0},
		"fill colour":    {func(s *Shape) { s.Fill.Color.B = 0.5 }, 0},
		"overlay colour": {func(s *Shape) { s.FillOverlay.Fill.Gradient.Stops[1].Color.B = 1 }, 3},
		"overlay mode":   {func(s *Shape) { s.FillOverlay.Mode = css.OfficeMultiply }, 0},
		"shadow blur":    {func(s *Shape) { s.Shadow.Blur++ }, 0},
		"glow colour":    {func(s *Shape) { s.Glow.Color.G = 1 }, 0},
		"inner shadow":   {func(s *Shape) { s.InnerShadow.Opacity = 0.4 }, 0},
	} {
		first, second := bitmaps(tc.change)
		kept := 0
		for _, src := range second {
			for _, f := range first {
				if src == f {
					kept++
				}
			}
		}
		if len(second) != 4 || kept != tc.kept {
			t.Errorf("%s: %d of %d bitmaps kept, want %d of 4", name, kept, len(second), tc.kept)
		}
	}
	// Two pictures of the same size are two pictures.
	fill := func(src *typeset.ImageSource) func(*Shape) {
		return func(s *Shape) {
			s.Fill = Fill{Kind: FillPicture, Picture: &layout.Picture{Source: src, Width: 4, Height: 4}}
		}
	}
	d := deck(&Slide{Shapes: []*Shape{made(fill(one)), made(fill(two)), made(fill(one))}})
	d.Effects = EffectsPowerPoint
	var ps []placed
	flatten(convert(t, d, office.Options{}).Pages[0].Content, typeset.Identity, 1, &ps)
	seen := map[*typeset.ImageSource]int{}
	for _, p := range ps {
		if p.img != nil {
			seen[p.img.Source]++
		}
	}
	// The shadow, the glow and the shadow inside are of the shape alone.
	var contents int
	for _, n := range seen {
		if n < 3 {
			contents++
		}
	}
	if contents != 2 {
		t.Errorf("%d bitmaps of the shapes filled with two pictures, want 2", contents)
	}
}

// TestBitmapKey_DrawnCells checks that a fill of a cell drawn on demand is told
// from others by the key that names its cell, and that one without a key has no
// key of its own.
func TestBitmapKey_DrawnCells(t *testing.T) {
	t.Parallel()
	sum := func(cell any) (string, bool) {
		k := &bitmapKey{h: sha256.New(), bitmaps: &effectBitmaps{}}
		ok := k.drawnPath(&typeset.Path{Fill: &typeset.Fill{Tiling: &typeset.Tiling{Width: 1, Height: 1, Key: cell, Draw: func(int) typeset.Cell { return typeset.Cell{} }}}})
		return string(k.h.Sum(nil)), ok
	}
	one, ok := sum("one")
	if again, _ := sum("one"); !ok || again != one {
		t.Errorf("one cell has two keys, or none (%v)", ok)
	}
	if other, _ := sum("other"); other == one {
		t.Error("two cells have one key")
	}
	if _, ok := sum(nil); ok {
		t.Error("a cell that nothing names has a key")
	}
}

// TestBitmapKey_ValuesHoldNoPointer checks that what [bitmapKey.values] writes
// whole holds no pointer, whose address it would write in place of the value.
func TestBitmapKey_ValuesHoldNoPointer(t *testing.T) {
	t.Parallel()
	var check func(name string, ty reflect.Type)
	check = func(name string, ty reflect.Type) {
		switch ty.Kind() {
		case reflect.Struct:
			for f := range ty.Fields() {
				if ty == reflect.TypeFor[Shadow]() && f.Name == "camera" {
					continue // written apart
				}
				check(name+"."+f.Name, f.Type)
			}
		case reflect.Slice, reflect.Array:
			check(name+"[]", ty.Elem())
		case reflect.Pointer, reflect.Map, reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			t.Errorf("%s is a %s", name, ty.Kind())
		default:
		}
	}
	for _, v := range []any{Shadow{}, Glow{}, Blur{}, typeset.Stroke{}, typeset.Shading{}, typeset.Color{}} {
		check(reflect.TypeOf(v).Name(), reflect.TypeOf(v))
	}
}

// TestEffectPlan_KeyReadsCamera checks that the camera a shadow is seen
// through is part of the key, by its value and not its address.
func TestEffectPlan_KeyReadsCamera(t *testing.T) {
	t.Parallel()
	key := func(m *typeset.Matrix) [32]byte {
		sil := &silhouette{flat: true, filled: true, bounds: typeset.Rect{Width: 10, Height: 10}}
		p := &effectPlan{s: &Shape{Shadow: &Shadow{Opacity: 1, camera: m}}, sil: sil, shadowSil: sil, bitmaps: &effectBitmaps{}}
		k, ok := p.key("shadow", officefx.Grid{W: 1, H: 1}, typeset.Identity, nil, nil)
		if !ok {
			t.Fatal("no key")
		}
		return k
	}
	one, same, other := typeset.Identity, typeset.Identity, typeset.Matrix{A: 1, B: 0.5, D: 1}
	if key(&one) != key(&same) {
		t.Error("two cameras of the same matrix give two keys")
	}
	if key(&one) == key(&other) || key(&one) == key(nil) {
		t.Error("two different cameras give one key")
	}
}
