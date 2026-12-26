package typeset

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// TestAppendNum_MatchesAppendReal locks that a content-stream number is
// written as the shortest decimal of its rounded value, whichever way
// [appendNum] writes it.
func TestAppendNum_MatchesAppendReal(t *testing.T) {
	values := []float64{
		0, math.Copysign(0, -1), 1, -1, 0.5, -0.5, 0.1, 0.00004, 0.00005, -0.00005, 0.0001, 0.001, 10.0101, -10.01, 841.89, 14400,
		maxFixed / precision, -maxFixed / precision, maxFixed/precision - 0.0001, maxFixed, 1e15, -1e18, 1e19, math.MaxInt64, math.MaxFloat64 / 1e5,
		math.SmallestNonzeroFloat64,
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 20_000 {
		values = append(values, (rng.Float64()-0.5)*math.Pow(10, float64(rng.IntN(16)-3)), float64(rng.IntN(2e7)-1e7)/precision)
	}
	for _, v := range values {
		got, want := string(appendNum([]byte("x "), v)), string(writer.AppendReal([]byte("x "), round(v)))
		if got != want {
			t.Fatalf("%v is written %q, want %q", v, got, want)
		}
	}
}

// TestTJWriterCode locks the codes of a string, hexadecimal digits in pairs
// (ISO 32000-1, 7.3.4.3).
func TestTJWriterCode(t *testing.T) {
	var buf bytes.Buffer
	w := &tjWriter{buf: &buf}
	for _, c := range []uint16{0, 0x0A, 0xFF} {
		w.code(c, 1)
	}
	for _, c := range []uint16{0, 0x1F, 0xABC, 0xFFFF} {
		w.code(c, 2)
	}
	if got, want := buf.String(), "[<000AFF0000001F0ABCFFFF"; got != want {
		t.Errorf("codes written %q, want %q", got, want)
	}
}
