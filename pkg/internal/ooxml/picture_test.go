package ooxml

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pngBytes returns a w by h PNG.
func pngBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodePicture(t *testing.T) {
	t.Parallel()
	pic, _, err := DecodePicture(context.Background(), pngBytes(t, 96, 48), nil, "p")
	if err != nil {
		t.Fatal(err)
	}
	if pic.Width != 72 || pic.Height != 36 || pic.Source == nil {
		t.Errorf("picture = %v x %v", pic.Width, pic.Height)
	}
	emfPic, _, err := DecodePicture(context.Background(), []byte(oneInchEMF), nil, "p")
	if err != nil || emfPic.Vector == nil || emfPic.Width != 72 || emfPic.Height != 72 {
		t.Errorf("EMF = %+v, %v; want a vector picture of 72 by 72", emfPic, err)
	}
	wmfPic, _, err := DecodePicture(context.Background(), []byte(oneInchWMF), nil, "p")
	if err != nil || wmfPic.Vector == nil || wmfPic.Width != 72 || wmfPic.Height != 72 {
		t.Errorf("WMF = %+v, %v; want a vector picture of 72 by 72", wmfPic, err)
	}
	cut := []byte(oneInchEMF)[:64]
	if _, _, err := DecodePicture(context.Background(), cut, nil, "p"); err == nil || errors.Is(err, ErrUnsupportedPicture) {
		t.Errorf("a cut EMF = %v, want a decoding error", err)
	}
	if _, _, err := DecodePicture(context.Background(), []byte("\x00\x01 not a picture"), nil, "p"); !errors.Is(err, ErrUnsupportedPicture) {
		t.Errorf("unknown = %v", err)
	}
	svgPic, _, err := DecodePicture(context.Background(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20"/></svg>`), nil, "p")
	if err != nil || svgPic.Vector == nil || svgPic.Width != 30 {
		t.Errorf("SVG = %+v, %v", svgPic, err)
	}
	still, _, err := DecodePicture(context.Background(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><set attributeName="width" to="80"/></svg>`), nil, "p")
	if err != nil || still.Width != 30 {
		t.Errorf("an animated SVG = %+v, %v, want it 30 wide, as it stands without its animation", still, err)
	}
}

func TestCropped(t *testing.T) {
	t.Parallel()
	pic, _, err := DecodePicture(context.Background(), pngBytes(t, 100, 100), nil, "p")
	if err != nil {
		t.Fatal(err)
	}
	var crop [4]float64
	crop[css.Left], crop[css.Right] = 0.25, 0.25
	c := Cropped(pic, crop)
	if c.Width != pic.Width/2 || c.Height != pic.Height || c.Vector == nil {
		t.Fatalf("cropped = %v x %v", c.Width, c.Height)
	}
	frags := c.Vector(context.Background(), typeset.Rect{X: 10, Y: 0, Width: 50, Height: 100})
	g, ok := frags[0].(*typeset.Group)
	if !ok || g.Clip == nil {
		t.Fatalf("not a clipped group: %#v", frags)
	}
	img := g.Content[0].(*typeset.Image)
	if img.Rect != (typeset.Rect{X: -15, Y: 0, Width: 100, Height: 100}) {
		t.Errorf("image rect = %+v", img.Rect)
	}
}

// TestFramed draws a picture over its shape's fill and under its outline,
// clipped to a geometry that is not its rectangle, and leaves a picture
// whose shape paints nothing as it is.
func TestFramed(t *testing.T) {
	t.Parallel()
	pic, _, err := DecodePicture(context.Background(), pngBytes(t, 100, 50), nil, "p")
	if err != nil {
		t.Fatal(err)
	}
	if Framed(pic, &shape.Geometry{Preset: "rect"}, ShapeStyle{}, 0) != pic {
		t.Error("a bare picture is wrapped")
	}
	ss := ShapeStyle{Fill: &css.Color{R: 1, A: 1}, Line: &css.Color{A: 1}, LineWidth: 2}
	box := typeset.Rect{Width: 100, Height: 50}
	frags := Framed(pic, nil, ss, 2).Vector(context.Background(), box)
	if len(frags) != 3 {
		t.Fatalf("%d fragments, want the fill, the picture and the outline", len(frags))
	}
	fill, okF := frags[0].(*typeset.Path)
	img, okI := frags[1].(*typeset.Image)
	line, okL := frags[2].(*typeset.Path)
	if !okF || !okI || !okL || fill.Fill == nil || fill.Stroke != nil || img.Rect != box || line.Stroke == nil || line.Fill != nil {
		t.Errorf("fragments %#v", frags)
	}
	if p := line.Ops[0].P[0]; p.X != -2 || p.Y != -2 {
		t.Errorf("the line starts at %v, want it 2 points outside the picture", p)
	}
	frags = Framed(pic, &shape.Geometry{Preset: "ellipse"}, ShapeStyle{}, 0).Vector(context.Background(), box)
	if g, ok := frags[0].(*typeset.Group); len(frags) != 1 || !ok || g.Clip == nil || len(g.Content) != 1 {
		t.Errorf("an oval picture draws %#v, want it clipped", frags)
	}
}

// oneInchEMF is an EMF whose frame is an inch square and that fills a
// rectangle with the default white brush and strokes it in black.
const oneInchEMF = "\x01\x00\x00\x00\x58\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x63\x00\x00\x00\x63\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xec\x09\x00\x00\xec\x09\x00\x00\x20\x45\x4d\x46\x00\x00\x01\x00\x6c\x00\x00\x00\x02\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00" +
	"\x64\x00\x00\x00\x64\x00\x00\x00\x1a\x00\x00\x00\x1a\x00\x00\x00\x2b\x00\x00\x00\x18\x00\x00\x00\x0a\x00\x00\x00\x0a\x00\x00\x00\x5a\x00\x00\x00\x5a\x00\x00\x00\x0e\x00\x00\x00\x14\x00\x00\x00\x00\x00\x00\x00\x10\x00\x00\x00\x14\x00\x00\x00"

// oneInchWMF is a placeable WMF of an inch square at 1440 units an inch
// holding one rectangle.
const oneInchWMF = "\xd7\xcd\xc6\x9a\x00\x00\x00\x00\x00\x00\xa0\x05\xa0\x05\xa0\x05\x00\x00\x00\x00\x00\x00\x01\x00\x09\x00\x00\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x07\x00\x00\x00\x1b\x04\xe8\x03\xe8\x03\x64\x00\x64\x00\x03\x00\x00\x00\x00\x00"

// TestDecodePicture_IconAndJPEG2000 checks that an ICO picture draws its
// largest image at 96 pixels an inch, that one past the pixel cap is an
// unsupported picture, and that a JPEG 2000 picture, which LibreOffice
// does not draw either, is one named as such.
// TestDecodePicture_KeepsACMYKTIFF checks that a CMYK TIFF is written in
// DeviceCMYK, as a CMYK JPEG is, and still decodes for a recolouring.
func TestDecodePicture_KeepsACMYKTIFF(t *testing.T) {
	t.Parallel()
	img := image.NewCMYK(image.Rect(0, 0, 2, 1))
	copy(img.Pix, []byte{0, 0xFF, 0xFF, 0, 0, 0, 0, 0x80})
	pic, _, err := DecodePicture(t.Context(), imagetest.TIFF([]imagetest.TIFFPage{{Image: img, Compression: imagetest.TIFFLZW}}, nil), nil, "p")
	if err != nil {
		t.Fatal(err)
	}
	if l := pic.Source.Layout; l == nil || l.Components != 4 || l.ICC != nil {
		t.Errorf("layout %+v, want DeviceCMYK samples", l)
	}
	got, err := pic.Source.Decode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for x, want := range []color.NRGBA{{R: 255, A: 255}, {R: 127, G: 127, B: 127, A: 255}} {
		if c := got.At(x, 0); c != want {
			t.Errorf("pixel %d decodes to %v, want %v", x, c, want)
		}
	}
}

func TestDecodePicture_IconAndJPEG2000(t *testing.T) {
	t.Parallel()
	ico := imagetest.ICO(imagetest.ICOImage{Width: 16, Height: 16, Bits: 32, Data: pngBytes(t, 16, 16)}, imagetest.ICOImage{Width: 48, Height: 48, Bits: 32, Data: pngBytes(t, 48, 48)})
	pic, _, err := DecodePicture(context.Background(), ico, nil, "p")
	if err != nil || pic.Source == nil || pic.Source.Width != 48 || pic.Width != 36 || pic.Height != 36 {
		t.Fatalf("ICO = %+v, %v; want the 48-pixel image at 36pt", pic, err)
	}
	if _, _, err := DecodePicture(context.Background(), imagetest.GIFBomb(), nil, "p"); errors.Is(err, ErrUnsupportedPicture) || limits.Field(err) != "MaxImagePixels" {
		t.Errorf("a GIF past the pixel cap: %v", err)
	}
	if _, _, err := DecodePicture(context.Background(), imagetest.ICOOutside(), nil, "p"); err == nil || errors.Is(err, ErrUnsupportedPicture) {
		t.Errorf("an icon whose image lies outside it: %v, want an unreadable picture", err)
	}
	jp2 := imagetest.JPX(image.NewGray(image.Rect(0, 0, 4, 4)), imagetest.JPXOptions{})
	if _, _, err := DecodePicture(context.Background(), jp2, nil, "p"); !errors.Is(err, ErrUnsupportedPicture) || !strings.Contains(err.Error(), "JPEG 2000") {
		t.Errorf("JPEG 2000: %v", err)
	}
}
