package odf

import (
	"image"
	imgcolor "image/color"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// gray returns the gray of level v.
func gray(v uint8) Color { return Color{R: v, G: v, B: v} }

// TestBehind_Color checks which fills text of the automatic color prints white
// on.
func TestBehind_Color(t *testing.T) {
	t.Parallel()
	pixels := func(at func(x, y int) imgcolor.NRGBA) *layout.Picture {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				img.SetNRGBA(x, y, at(x, y))
			}
		}
		return &layout.Picture{Source: source(t, img)}
	}
	black, gone := imgcolor.NRGBA{A: 255}, imgcolor.NRGBA{R: 255, G: 255, B: 255}
	pictures := map[string]*layout.Picture{
		"dark":  pixels(func(int, int) imgcolor.NRGBA { return black }),
		"light": pixels(func(int, int) imgcolor.NRGBA { return imgcolor.NRGBA{R: 200, G: 200, B: 200, A: 255} }),
		"clear": pixels(func(int, int) imgcolor.NRGBA { return imgcolor.NRGBA{} }),
		"cut out": pixels(func(x, _ int) imgcolor.NRGBA {
			if x < 12 {
				return gone
			}
			return black
		}),
		// Black at the odd columns, which no sample meets.
		"sampled": pixels(func(x, _ int) imgcolor.NRGBA {
			if x%2 == 1 {
				return black
			}
			return imgcolor.NRGBA{R: 255, G: 255, B: 255, A: 255}
		}),
		"vector": {},
	}
	d := &DrawStyles{
		Gradients: map[string]*Gradient{
			"down":  {Start: gray(0), End: gray(255)},
			"up":    {Start: gray(255), End: gray(0)},
			"light": {Start: gray(120), End: gray(255)},
			"stops": {Start: gray(0), End: gray(0), Stops: []GradientStop{{0, gray(230)}, {0.1, gray(0)}, {0.9, gray(0)}, {1, gray(230)}}},
		},
		Opacities:  map[string]*Gradient{"fade": {Fades: []FadeStop{{0, 0}, {1, 0.2}}}},
		hatches:    map[string]*Hatch{"black": {Color: gray(0)}, "white": {Color: gray(255)}},
		FillImages: map[string]*Element{},
	}
	for name := range pictures {
		d.FillImages[name] = &Element{Text: name}
	}
	fill := func(kind, name string, more ...string) map[string]string {
		p := map[string]string{"draw:fill": kind, "draw:fill-" + kind + "-name": name}
		for i := 0; i < len(more); i += 2 {
			p[more[i]] = more[i+1]
		}
		return p
	}
	picture := func(name string, more ...string) map[string]string {
		return fill("bitmap", name, append(more, "draw:fill-image-name", name)...)
	}
	var warned []string
	colors := PictureColors{
		Picture: func(el *Element) *layout.Picture { return pictures[el.Text] },
		Warn:    func(key string, _ warn.Code, _ warn.Effect, _ string) { warned = append(warned, key) },
	}
	for _, tt := range []struct {
		name         string
		p            map[string]string
		paints, dark bool
	}{
		{"default", nil, true, false},
		{"none", map[string]string{"draw:fill": "none"}, false, false},
		{"solid", map[string]string{"draw:fill-color": "#000000"}, true, true},
		{"translucent", map[string]string{"draw:fill-color": "#000000", "draw:opacity": "40%"}, true, true},
		{"faint", map[string]string{"draw:fill-color": "#000000", "draw:opacity": "10%"}, true, false},
		{"transparent", map[string]string{"draw:fill-color": "#000000", "draw:opacity": "0%"}, false, false},
		{"opacity gradient", map[string]string{"draw:fill-color": "#000000", "draw:opacity-name": "fade"}, true, true},
		{"gradient", fill("gradient", "down"), true, true},
		{"gradient reversed", fill("gradient", "up"), true, true},
		{"light gradient", fill("gradient", "light"), true, false},
		{"gradient of stops", fill("gradient", "stops"), true, false},
		{"unknown gradient", fill("gradient", "?", "draw:fill-color", "#000000"), true, true},
		{"hatch", fill("hatch", "black", "draw:fill-color", "#ffffff"), true, true},
		{"white hatch", fill("hatch", "white", "draw:fill-color", "#000000"), true, false},
		{"white hatch over black", fill("hatch", "white", "draw:fill-color", "#000000", "draw:fill-hatch-solid", "true"), true, true},
		{"unknown hatch", fill("hatch", "?"), true, false},
		{"dark picture", picture("dark"), true, true},
		{"faint picture", picture("dark", "draw:opacity", "10%"), true, false},
		{"light picture", picture("light"), true, false},
		{"clear picture", picture("clear"), true, false},
		{"cut out picture", picture("cut out"), true, true},
		{"sampled picture", picture("sampled"), true, false},
		{"drawing", picture("vector"), true, false},
		{"unknown picture", picture("?"), false, false},
	} {
		b := d.Behind(Props{attrs: tt.p}, "solid")
		dark := office.LibreOfficeDark(b.Color(t.Context(), &colors))
		if b.Paints() != tt.paints || dark != tt.dark {
			t.Errorf("%s: paints %v, dark %v; want %v, %v", tt.name, b.Paints(), dark, tt.paints, tt.dark)
		}
	}
	if !slices.Equal(warned, []string{"automatic-color-drawing"}) {
		t.Errorf("warnings %v, want one for the drawing", warned)
	}
	if n := len(colors.done); n != len(pictures)-1 {
		t.Errorf("%d pictures remembered, want %d", n, len(pictures)-1)
	}
}

// TestBehind_ColorUnread checks that a picture the memory left does not hold,
// or that does not decode, counts as white with a warning and does not stop the
// conversion.
func TestBehind_ColorUnread(t *testing.T) {
	t.Parallel()
	b := (&DrawStyles{FillImages: map[string]*Element{"i": {}}}).Behind(Props{attrs: map[string]string{"draw:fill": "bitmap", "draw:fill-image-name": "i"}}, "none")
	black := source(t, image.NewGray(image.Rect(0, 0, 1024, 1024)))
	for _, tt := range []struct {
		name  string
		src   *typeset.ImageSource
		limit int64
		want  []warn.Code
	}{
		{"held", black, 64 << 20, nil},
		{"too large", black, 1 << 19, []warn.Code{warn.LimitReached}},
		{"no data", &typeset.ImageSource{Width: 16, Height: 16, Gray: true, Samples: []byte("x")}, 64 << 20, []warn.Code{warn.PictureUnreadable}},
	} {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: tt.limit})
		var warned []warn.Code
		colors := PictureColors{
			Picture: func(*Element) *layout.Picture { return &layout.Picture{Source: tt.src} },
			Warn:    func(_ string, c warn.Code, _ warn.Effect, _ string) { warned = append(warned, c) },
		}
		for range 2 {
			if dark := office.LibreOfficeDark(b.Color(ctx, &colors)); dark != (tt.want == nil) {
				t.Errorf("%s: dark %v", tt.name, dark)
			}
		}
		if err := mem.Err(); err != nil || mem.Held() != 0 || !slices.Equal(warned, tt.want) {
			t.Errorf("%s: %d bytes held, error %v, warnings %v; want 0, none, %v", tt.name, mem.Held(), err, warned, tt.want)
		}
		done()
	}
}

// TestDrawStyles_BehindFrame checks what a Writer text frame counts apart: a
// picture as white, an opacity gradient as the mean of its ends.
func TestDrawStyles_BehindFrame(t *testing.T) {
	t.Parallel()
	d := &DrawStyles{
		Opacities:  map[string]*Gradient{"strong": {Fades: []FadeStop{{0, 1}, {0.5, 0}, {1, 0}}}, "weak": {Fades: []FadeStop{{0, 0.2}, {0.5, 1}, {1, 0.4}}}},
		FillImages: map[string]*Element{"i": {}},
	}
	for _, tt := range []struct {
		name         string
		p            map[string]string
		paints, dark bool
	}{
		{"none stated", map[string]string{"draw:fill-color": "#000000"}, false, false},
		{"solid", map[string]string{"draw:fill": "solid", "draw:fill-color": "#000000"}, true, true},
		{"strong", map[string]string{"draw:fill": "solid", "draw:fill-color": "#000000", "draw:opacity-name": "strong"}, true, true},
		{"weak", map[string]string{"draw:fill": "solid", "draw:fill-color": "#000000", "draw:opacity-name": "weak"}, true, false},
		{"picture", map[string]string{"draw:fill": "bitmap", "draw:fill-image-name": "i"}, true, false},
	} {
		b := d.BehindFrame(Props{attrs: tt.p})
		if dark := office.LibreOfficeDark(b.Color(t.Context(), nil)); b.Paints() != tt.paints || dark != tt.dark {
			t.Errorf("%s: paints %v, dark %v; want %v, %v", tt.name, b.Paints(), dark, tt.paints, tt.dark)
		}
	}
}
