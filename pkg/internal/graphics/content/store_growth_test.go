package content

import (
	"bytes"
	"runtime"
	"slices"
	"testing"
)

// TestParse_LongStreamGrowsItsOperationsOnce pins what a stream of more
// operations than the parse reserves allocates for them: the list grows to
// what the rest of the stream holds, and is not copied each time it takes a
// quarter more.
func TestParse_LongStreamGrowsItsOperationsOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector allocates more")
	}
	const operations = 8 * maxReservedOperations
	data := bytes.Repeat([]byte("h\n"), operations)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ops, ranges, err := ParseStreamDataWithOffsets(t.Context(), data)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != operations || len(ranges) != operations {
		t.Fatalf("got %d operations over %d ranges, want %d", len(ops), len(ranges), operations)
	}
	// An operation takes 40 bytes and a range 16 where a word takes 8.
	const held = operations * (40 + 16)
	if got := after.TotalAlloc - before.TotalAlloc; got > 5*held/2 {
		t.Errorf("a parse allocates %d bytes for %d of operations and ranges, want 2.5 times at most", got, held)
	}
}

// TestOperationList_Reserve pins how a full list grows: by what the density
// of the bytes read says the rest of the stream holds, within a quarter of
// the list and its length.
func TestOperationList_Reserve(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		size, read int64
		least      int
		most       int
	}{
		"half read":             {size: 200_000, read: 100_000, least: 20_000, most: 23_000},
		"dense at its start":    {size: 1 << 40, read: 10_000, least: 20_000, most: 23_000},
		"nearly read":           {size: 100_100, read: 100_000, least: 12_500, most: 14_000},
		"read past its end":     {size: 0, read: 100_000, least: 12_500, most: 14_000},
		"nothing read":          {size: 100_000, read: 0, least: 20_000, most: 23_000},
		"a third left to read":  {size: 150_000, read: 100_000, least: 15_000, most: 17_000},
		"less than a byte each": {size: 6_000, read: 5_000, least: 12_500, most: 14_000},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := operationList{ops: make([]Operation, 10_000), size: tc.size}
			l.ops = slices.Clip(l.ops)
			l.reserve(tc.read)
			if got := cap(l.ops); got < tc.least || got > tc.most {
				t.Errorf("reserve(%d) of %d bytes gives room for %d operations, want %d to %d", tc.read, tc.size, got, tc.least, tc.most)
			}
			l.ops = l.ops[:cap(l.ops)-1]
			room := cap(l.ops)
			l.reserve(tc.read)
			if cap(l.ops) != room {
				t.Errorf("a list with room left grew from %d to %d", room, cap(l.ops))
			}
		})
	}
}
