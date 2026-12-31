package content

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// eachOperation returns the operations [EachOperation] visits, as
// [ParseStreamData] would return them.
func eachOperation(ctx context.Context, data []byte, opts ...Option) ([]Operation, error) {
	ops := []Operation{}
	read, err := EachOperation(ctx, data, func(op Operation) {
		op.Operands = slices.Clone(op.Operands)
		ops = append(ops, op)
	}, opts...)
	if !read {
		return nil, err
	}
	return ops, err
}

func FuzzEachOperationReadsTheSame(f *testing.F) {
	for _, s := range []string{
		"",
		"q 1 0 0 1 0 0 cm BT /F1 12 Tf [(a) -3 (b)] TJ ET Q",
		"1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 scn 1 g",
		"/Span <</Lang (en) /MCID 0>> BDC BI /W 1 /H 1 /BPC 8 /CS /G ID a EI EMC",
		"1 0 0 rg 5 EMC 3",
		"ID abc EI q",
		"BT (a) Tj <</A [1 2",
		"(open",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > maxFuzzInput {
			return
		}
		ctx := context.Background()
		for _, opts := range internReadings {
			want, wantErr := ParseStreamData(ctx, data, opts...)
			got, err := eachOperation(ctx, data, opts...)
			if (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
				t.Fatalf("options %d: visiting fails with %v, keeping with %v", len(opts), err, wantErr)
			}
			if err != nil {
				continue
			}
			if (got == nil) != (want == nil) || len(got) != len(want) {
				t.Fatalf("options %d: visits %d operations, a parse keeps %d", len(opts), len(got), len(want))
			}
			for i := range want {
				if got[i].Operator != want[i].Operator || len(got[i].Operands) != len(want[i].Operands) ||
					len(want[i].Operands) > 0 && !reflect.DeepEqual(got[i].Operands, want[i].Operands) {
					t.Fatalf("options %d: operation %d is visited as %v, kept as %v", len(opts), i, got[i], want[i])
				}
			}
		}
	})
}

// TestEachOperation_KeepsNoOperation reads a long stream whose operands are
// all repeats of a few: visiting it takes a small part of the memory the
// operations take when they are kept.
func TestEachOperation_KeepsNoOperation(t *testing.T) {
	ctx := context.Background()
	const lines = 20000
	data := []byte(strings.Repeat("1 0 0 1 0 0 cm (a) Tj\n", lines))
	allocated := func(read func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		read()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	visited := 0
	each := allocated(func() {
		if read, err := EachOperation(ctx, data, func(Operation) { visited++ }); !read || err != nil {
			t.Errorf("read %t, %v", read, err)
		}
	})
	if visited != 2*lines {
		t.Errorf("%d operations visited, want %d", visited, 2*lines)
	}
	kept := allocated(func() {
		if _, err := ParseStreamData(ctx, data); err != nil {
			t.Error(err)
		}
	})
	if each > kept/10 {
		t.Errorf("visiting the operations allocates %d bytes, keeping them %d", each, kept)
	}
}

func TestEachOperation_EndsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := eachOperation(ctx, bytes.Repeat([]byte("q Q\n"), 1000)); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want that of the context", err)
	}
}
