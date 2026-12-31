package content

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

// visited returns the operations [VisitWholeStream] gives of data, spelled.
func visited(ctx context.Context, data []byte) ([]string, error) {
	var got []string
	err := VisitWholeStream(ctx, data, func(op Operation) { got = append(got, fmt.Sprintf("%#v", op)) }, InlineImageData())
	return got, err
}

func FuzzVisitWholeStream(f *testing.F) {
	f.Add([]byte("q 1 0 0 1 10 20 cm /F1 12 Tf (a) Tj ] [1 2] 0 d Q 1 2"))
	f.Add([]byte("BI /W 1 /H 1 /BPC 8 /CS /G ID a EI q ID EI Q"))
	f.Add([]byte("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 scn << /A 1"))
	f.Fuzz(func(t *testing.T, data []byte) {
		ops, wantErr := ParseStreamData(t.Context(), data, WholeStream(), InlineImageData())
		got, err := visited(t.Context(), data)
		if fmt.Sprint(err) != fmt.Sprint(wantErr) {
			t.Fatalf("error %v, want %v", err, wantErr)
		}
		if err != nil {
			return
		}
		if len(got) != len(ops) {
			t.Fatalf("%d operations visited, want %d", len(got), len(ops))
		}
		for i, op := range ops {
			if want := fmt.Sprintf("%#v", op); got[i] != want {
				t.Errorf("operation %d is %s, want %s", i, got[i], want)
			}
		}
	})
}

// TestVisitWholeStream_KeepsNoOperation pins that a visited stream allocates
// nothing for the list of its operations and their operands, however many it
// holds.
func TestVisitWholeStream_KeepsNoOperation(t *testing.T) {
	const operations = 50_000
	data := bytes.Repeat([]byte("1 2 m\n"), operations)
	count := 0
	allocations := testing.AllocsPerRun(1, func() {
		count = 0
		if err := VisitWholeStream(t.Context(), data, func(Operation) { count++ }); err != nil {
			t.Fatal(err)
		}
	})
	if count != operations {
		t.Errorf("%d operations visited, want %d", count, operations)
	}
	if allocations > 200 {
		t.Errorf("%.0f allocations for %d operations of the same operands, want 200 at most", allocations, operations)
	}
}

func TestVisitWholeStream_EndsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := visited(ctx, bytes.Repeat([]byte("q Q\n"), 1000)); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want that of the context", err)
	}
}
