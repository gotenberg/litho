package writer

import (
	"bytes"
	"compress/zlib"
	"io"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/filter"
)

// TestDeflaterStateCoversACompressedStream measures what the compressor of a
// [Deflater] holds once it has compressed streams, and fails when that passes
// [DeflaterState]. It runs alone, not in parallel, so that the heap it reads
// grows by its compressors only.
//
// # Corpus evidence
//
//   - probe, zlib: a writer at the default level holds 1,075,940 bytes with
//     Go 1.27 once it has compressed a stream, of one byte or of 4 MiB. It
//     holds 748,266 before its first block, when it only buffers its input.
func TestDeflaterStateCoversACompressedStream(t *testing.T) {
	const builds = 16
	for _, size := range []int{1, 300_000} {
		data := bytes.Repeat([]byte{'a'}, size)
		var before, after runtime.MemStats
		// The second collection frees the compressors the pool keeps.
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&before)
		open := make([]*zlib.Writer, builds)
		for i := range open {
			z, release := filter.FlateWriter(io.Discard)
			defer release()
			open[i] = z
			// Twice: a writer reset must hold no more than a new one.
			for range 2 {
				z.Reset(io.Discard)
				if _, err := z.Write(data); err != nil {
					t.Fatal(err)
				}
				if err := z.Close(); err != nil {
					t.Fatal(err)
				}
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(open)
		if held := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) / builds; held > DeflaterState {
			t.Errorf("%d compressors of %d bytes hold %d bytes each, past %d", builds, size, held, DeflaterState)
		} else {
			t.Logf("%d bytes held a compressor, %d counted", held, DeflaterState)
		}
	}
}
