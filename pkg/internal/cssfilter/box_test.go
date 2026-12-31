package cssfilter

import (
	"math"
	"testing"
)

func TestBoxWidth_InvertsBoxVariance(t *testing.T) {
	for _, d := range []int{2, 3, 8, 9, 30} {
		if got := BoxWidth(math.Sqrt(boxVariance(d))); got != d {
			t.Errorf("BoxWidth of the deviation of %d boxes is %d", d, got)
		}
	}
}
