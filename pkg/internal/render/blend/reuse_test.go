package blend

import (
	"image"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// TestGroupOnReusedRastersIsNew starts groups on the rasters of painted ones,
// of the same size and of others, and compares each with a group on new
// rasters: every plane, the bounds, what is painted and the spot planes.
func TestGroupOnReusedRastersIsNew(t *testing.T) {
	t.Parallel()
	page, err := NewPage(8, 6, testBudget)
	if err != nil {
		t.Fatal(err)
	}
	page.Paint(2, 2, Normal, Components{1, 0.5}, 1, 0.5)
	cmyk := NewSpace(CMYK, "DeviceCMYK", nil)
	pool := &surface.Pool{}
	sizes := []image.Rectangle{image.Rect(0, 0, 8, 6), image.Rect(0, 0, 8, 6), image.Rect(1, 1, 5, 4), image.Rect(-2, -1, 6, 5), image.Rect(0, 0, 8, 6)}
	for _, attrs := range []Attributes{{}, {Isolated: true}, {Knockout: true}, {Isolated: true, Space: cmyk}} {
		for _, b := range sizes {
			for _, backdrop := range []Backdrop{page.Backdrop(), Opaque(Components{0.2, 0.4, 0.6}), {}} {
				want, err := NewGroup(b, backdrop, attrs, testBudget)
				if err != nil {
					t.Fatal(err)
				}
				got, err := NewGroupOn(pool, b, backdrop, attrs, testBudget)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("a group of %v, %+v on reused rasters is not a new one", b, attrs)
				}
				got.Paint(b.Min.X+1, b.Min.Y+1, Normal, Components{0.3, 0.3, 0.3}, 1, 0.7)
				if attrs.Isolated && attrs.Space != nil {
					if err := got.EnableSpots(testBudget); err != nil {
						t.Fatal(err)
					}
				}
				got.Release(pool)
			}
		}
	}
}
