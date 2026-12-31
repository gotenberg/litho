package page

import (
	"bytes"
	"image"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// largeSide is the side of an image [Pictures] keeps.
const largeSide = 300

// TestPictures_KeepsWhatIsDrawnAgain draws documents that hold the same image,
// or another, with one [Pictures]: an image drawn twice is not decoded a third
// time, whatever its object number, and no other image takes it for its own.
func TestPictures_KeepsWhatIsDrawnAgain(t *testing.T) {
	t.Parallel()
	const content = "100 0 0 100 0 0 cm /Im Do"
	soft := grey8(largeSide, "/ColorSpace /DeviceGray /SMask 6 0 R")
	light := stream("/Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", "\xc0")
	dark := stream("/Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", "\x40")
	docs := map[string]fixture{
		"image":             pictures(content, "", soft, light),
		"numbered as other": {page: "/Resources << /XObject << /Im 7 0 R >> >>", content: content, objs: []string{"null", light, soft}},
		"other mask":        pictures(content, "", soft, dark),
		"other intent":      pictures("/Perceptual ri "+content, "", soft, light),
		"other colors":      pictures(content, "/ColorSpace << /DefaultGray [/ICCBased 7 0 R] >>", soft, light, stream("/N 1", string(liftedGreyProfile()))),
		"small":             pictures(content, "", grey8(10, "/ColorSpace /DeviceGray")),
	}
	_, budget, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	ps := NewPictures(budget)
	draw := func(name string, ps *Pictures) []byte {
		t.Helper()
		doc, pg := open(t, docs[name].bytes(), models.Limits{})
		opts := docs[name].options()
		opts.Pictures = ps
		c, _, err := Render(t.Context(), doc, pg, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return c.Image().Pix
	}
	want := map[string][]byte{}
	for name := range docs {
		want[name] = draw(name, nil)
	}
	draw("image", ps)
	if budget.Held() != 0 {
		t.Errorf("%d bytes held for an image drawn once", budget.Held())
	}
	for range 2 {
		for name := range docs {
			if !bytes.Equal(draw(name, ps), want[name]) {
				t.Errorf("%s: a kept picture is drawn otherwise than one decoded again", name)
			}
		}
	}
	if ps.recent.Held() == 0 || budget.Held() != ps.recent.Held() || budget.Passing() != 0 {
		t.Fatalf("%d bytes kept, %d held, %d of them passing", ps.recent.Held(), budget.Held(), budget.Passing())
	}

	if len(ps.seen) != 3 {
		t.Errorf("%d images told apart, want 3 of those kept", len(ps.seen))
	}

	// Black in place of the pictures kept shows where they are drawn.
	for d := range ps.seen {
		if p := ps.get(d); p != nil {
			p.img = image.NewGray(p.img.Bounds())
		}
	}
	for name := range docs {
		kept := name != "other colors" && name != "small"
		if got := !bytes.Equal(draw(name, ps), want[name]); got != kept {
			t.Errorf("%s: drawn from a kept picture %v, want %v", name, got, kept)
		}
	}

	if err := budget.Charge(budget.Limits().MaxConvertMemoryBytes, "boxes"); err != nil {
		t.Errorf("a charge of the whole limit is refused while pictures are kept: %v", err)
	}
	if ps.recent.Held() != 0 || budget.Held() != budget.Limits().MaxConvertMemoryBytes {
		t.Errorf("%d bytes of pictures kept, %d held, want the charge alone", ps.recent.Held(), budget.Held())
	}
}
