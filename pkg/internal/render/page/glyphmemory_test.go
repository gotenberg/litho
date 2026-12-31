package page

import (
	"bytes"
	"image"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// TestGlyphOutlineSurvivesPatternText fills and clips with one glyph through a
// tiling pattern whose cell shows white glyphs of its own. The clip is the glyph's
// outline, whatever the cell drew in between: what is painted after it is what
// the glyph shows when a plain fill comes first.
func TestGlyphOutlineSurvivesPatternText(t *testing.T) {
	t.Parallel()
	objs := trueTypeObjs()
	pattern := 5 + len(objs)
	cell := stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 100 100] /XStep 100 /YStep 100 /Resources << /Font << /F 5 0 R >> >>",
		"1 g BT /F 10 Tf 0 0 Td (AAAA) Tj ET")
	page := strings.Replace(textPage, "/Resources <<", "/Resources << /Pattern << /P "+strconv.Itoa(pattern)+" 0 R >>", 1)
	const after = " 7 Tr BT /F 200 Tf 0 40 Td (A) Tj ET 1 0 0 rg 0 0 100 100 re f"
	patterned, _ := draw(t, fixture{page: page, objs: append(objs, cell), content: "/Pattern cs /P scn BT /F 200 Tf 4 Tr 0 40 Td (A) Tj ET 1 0 0 rg 0 0 100 100 re f"})
	plain, _ := draw(t, fixture{page: page, objs: append(objs, cell), content: after})
	if !bytes.Equal(patterned.Pix, plain.Pix) {
		t.Error("the clip of a glyph filled with a pattern is not the glyph's outline")
	}
}

// TestGlyphInsideClipTestsNoPixel pins that a glyph inside a rectangular clip
// makes no table of the pixels the clip passes, and that one across its edge
// does.
func TestGlyphInsideClipTestsNoPixel(t *testing.T) {
	t.Parallel()
	c := &clip{rect: geom.Rect{Min: geom.Point{X: 10.5, Y: 10.5}, Max: geom.Point{X: 50.5, Y: 50.5}}}
	for _, tt := range []struct {
		box  image.Rectangle
		want bool
	}{
		{image.Rect(20, 20, 30, 30), false},
		{image.Rect(10, 10, 51, 51), false},
		{image.Rect(9, 20, 30, 30), true},
		{image.Rect(20, 20, 52, 30), true},
		{image.Rect(20, 9, 30, 30), true},
		{image.Rect(20, 20, 30, 52), true},
	} {
		got, err := c.binaryIn(t.Context(), tt.box, 100, 100)
		if err != nil {
			t.Fatal(err)
		}
		if (got != nil) != tt.want {
			t.Errorf("%v: %d tests, want some: %t", tt.box, len(got), tt.want)
		}
	}
}
