package pdf

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestSceneDrawingsShareTheirRaster pins that the drawings one judgement of text
// compares are made on one raster, whose memory the pool counts and gets back:
// the page drawn whole, the page without the text, and the page without each
// layer of a pile of text. It is not parallel: it counts the bytes the process
// allocates.
func TestSceneDrawingsShareTheirRaster(t *testing.T) {
	const side = 1000
	content := "0.5 g "
	for i := range 3 {
		content += fmt.Sprintf("BT 0.%d g /F1 40 Tf 100 100 Td (PILE%d) Tj ET\n", i+3, i)
	}
	data := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>", side, side),
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	})
	pool := NewMemoryPool(1 << 30)
	ctx := ContextWithMemoryPool(t.Context(), pool)
	r := openLimited(t, data, models.Limits{})
	before := pool.Stats().Held
	var from, to runtime.MemStats
	runtime.ReadMemStats(&from)
	rep, err := r.CheckTextContrast(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&to)
	if rep.Judged+rep.Undetermined == 0 {
		t.Fatal("no text was judged")
	}
	// Two drawings at least: a raster, and for each its image and the mask of
	// the pixels compared.
	const raster = side * side * rasterPixelBytes
	if got := int64(to.TotalAlloc - from.TotalAlloc); got >= 2*raster {
		t.Errorf("the check allocated %d bytes, want less than two rasters of %d", got, raster)
	}
	if held := pool.Stats().Held; held != before {
		t.Errorf("%d bytes held after the check, %d before", held, before)
	}
}
