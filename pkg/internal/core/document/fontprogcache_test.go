package document

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/plugins"
)

// minimalPDFForCache is the smallest document NewDocument accepts. The cache
// under test is keyed by object number and never reads the file, so the content
// only has to parse.
func minimalPDFForCache() []byte {
	return []byte("%PDF-1.7\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n" +
		"trailer\n<< /Root 1 0 R /Size 3 >>\n%%EOF\n")
}

func cacheTestDoc(t *testing.T) *Document {
	t.Helper()
	data := minimalPDFForCache()
	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// TestFontProgramCacheRoundTrip covers the store-then-load contract.
//
// The font rules re-read the same embedded program for every page that declares
// the font, so this cache is what keeps a validation from inflating one stream
// thousands of times. A miss reported as a hit would hand callers a nil program
// and silently drop every font check that depends on it.
func TestFontProgramCacheRoundTrip(t *testing.T) {
	t.Parallel()

	doc := cacheTestDoc(t)

	if _, ok := doc.CachedFontProgram(7); ok {
		t.Fatal("empty cache reported a hit")
	}

	want := []byte("a font program")
	doc.SetCachedFontProgram(7, want)

	got, ok := doc.CachedFontProgram(7)
	if !ok {
		t.Fatal("stored program reported as absent")
	}
	if !bytes.Equal(got, want) {
		t.Errorf("cached program = %q, want %q", got, want)
	}
	if _, ok = doc.CachedFontProgram(8); ok {
		t.Error("unrelated object number reported a hit")
	}
}

// TestFontProgramCacheFirstWins matches the behaviour of the neighbouring
// caches: an entry already held is never replaced, so concurrent decoders of
// the same stream agree on one buffer rather than swapping it underneath each
// other. Callers share that buffer and must not modify it.
func TestFontProgramCacheFirstWins(t *testing.T) {
	t.Parallel()

	doc := cacheTestDoc(t)
	first := []byte("first")
	doc.SetCachedFontProgram(3, first)
	doc.SetCachedFontProgram(3, []byte("second"))

	got, ok := doc.CachedFontProgram(3)
	if !ok {
		t.Fatal("program went missing after a second store")
	}
	if !bytes.Equal(got, first) {
		t.Errorf("cached program = %q, want the first store %q", got, first)
	}
}

// TestFontProgramCacheRejectsOversized asserts a single program larger than the
// whole budget is not cached. Admitting it would evict the map on every store
// and leave the cache thrashing without ever serving a hit.
func TestFontProgramCacheRejectsOversized(t *testing.T) {
	t.Parallel()

	doc := cacheTestDoc(t)
	doc.SetCachedFontProgram(1, make([]byte, limits.MaxFontProgCacheBytes(doc.Limits())+1))

	if _, ok := doc.CachedFontProgram(1); ok {
		t.Error("a program larger than the budget was cached")
	}
}

// TestFontProgramCacheEvictsOnOverflow asserts the byte budget is enforced and
// that the cache keeps working afterwards. Without the bound a crafted file
// declaring many large font programs would grow it without limit.
func TestFontProgramCacheEvictsOnOverflow(t *testing.T) {
	t.Parallel()

	doc := cacheTestDoc(t)

	// Two halves fit; the third forces an evict-all and is then stored alone.
	half := make([]byte, limits.MaxFontProgCacheBytes(doc.Limits())/2)
	doc.SetCachedFontProgram(1, half)
	doc.SetCachedFontProgram(2, half)
	if _, ok := doc.CachedFontProgram(1); !ok {
		t.Fatal("first program evicted before the budget was reached")
	}

	doc.SetCachedFontProgram(3, half)
	if _, ok := doc.CachedFontProgram(1); ok {
		t.Error("overflow did not evict the earlier entries")
	}
	if _, ok := doc.CachedFontProgram(3); !ok {
		t.Error("the program that triggered eviction was not stored")
	}
}

// TestClearCachesDropsFontPrograms asserts the font-program cache takes part in
// [Document.ClearCaches]. Authenticate clears the caches because objects parsed
// before decryption are ciphertext, and a font program left behind would be the
// one piece of that stale state still served to the font rules.
func TestClearCachesDropsFontPrograms(t *testing.T) {
	t.Parallel()

	doc := cacheTestDoc(t)
	doc.SetCachedFontProgram(5, []byte("stale"))
	doc.ClearCaches()

	if _, ok := doc.CachedFontProgram(5); ok {
		t.Error("ClearCaches left the font program behind")
	}
}

// countingFilter hands on its data and counts its runs.
type countingFilter struct {
	name string
	runs int
}

func (c *countingFilter) FilterName() string { return c.name }

func (c *countingFilter) Decode(data []byte, _ map[string]any) ([]byte, error) {
	c.runs++
	return bytes.Clone(data), nil
}

// TestDecodeFontProgram_DecodesAProgramOnce checks which programs a second
// reading takes without decoding: a sound one, whatever was read since, and a
// damaged one or one past the bound of the cache until the next of them. A
// damaged program never enters the cache, nor replaces the empty entry of one
// its reader refuses, and nothing outlives [Document.ClearCaches].
func TestDecodeFontProgram_DecodesAProgramOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	stream := func(filters, data string) string {
		return fmt.Sprintf("<< /Filter [/CountDecode %s] /Length %d >>\nstream\n%s\nendstream", filters, len(data), data)
	}
	const sound, sound2, cut, cut2, large, null = 2, 3, 4, 5, 6, 7
	bodies := []string{
		"<< /Type /Catalog >>",
		stream("", "sound"),
		stream("", "sound2"),
		stream("/ASCIIHexDecode", "4142!"),
		stream("/ASCIIHexDecode", "4344!"),
		stream("", "0123456789A"),
		"null",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	for i, body := range bodies {
		fmt.Fprintf(&data, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\n%%%%EOF\n", len(bodies)+1)
	doc, err := NewDocument(ctx, bytes.NewReader(data.Bytes()), int64(data.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	counter := &countingFilter{name: "CountDecode"}
	doc.Filters = filter.NewDecoder([]plugins.FilterDecoder{counter}, doc.Limits())
	doc.limits.MaxStreamBytes = 40 // the cache is bound to a quarter
	read := func(num int, want string, wantDecodes int) {
		t.Helper()
		counter.runs = 0
		got, err := doc.DecodeFontProgram(ctx, ast.PdfIndirectRef{ObjectNum: num})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want || counter.runs != wantDecodes {
			t.Errorf("object %d: %d decodes giving %q, want %d giving %q", num, counter.runs, got, wantDecodes, want)
		}
	}
	read(sound, "sound", 1)
	read(cut, "AB", 1)
	read(sound, "sound", 0)
	read(cut, "AB", 0)
	read(cut2, "CD", 1)
	read(cut, "AB", 1)
	if data, ok := doc.CachedFontProgram(cut); ok {
		t.Errorf("the damaged program is in the cache as %q", data)
	}
	read(sound2, "sound2", 1) // past the bound together with the first
	read(sound2, "sound2", 0)
	read(sound, "sound", 1)
	read(large, "0123456789A", 1)
	read(large, "0123456789A", 1)
	read(null, "", 0)

	doc.ClearCaches()
	read(sound, "sound", 1)
	read(cut, "AB", 1)
	doc.SetCachedFontProgram(sound2, nil) // refused by its reader
	read(sound2, "sound2", 1)
	read(sound2, "sound2", 0)
	if data, ok := doc.CachedFontProgram(sound2); !ok || data != nil {
		t.Errorf("the refused program became %q in the cache", data)
	}
	doc.SetCachedFontProgram(cut, []byte("AB"))
	read(cut, "AB", 0)
	if doc.lastFontProg.objNum == cut {
		t.Error("the last program is one the cache holds")
	}

	fork := doc.ForkStaged(map[int]ast.PdfObject{sound: ast.NewStream(ast.PdfDict{}, []byte("other"))})
	if got, err := fork.DecodeFontProgram(ctx, ast.PdfIndirectRef{ObjectNum: sound}); err != nil || string(got) != "other" {
		t.Errorf("the program staged in place of a read one is %q, %v", got, err)
	}

	direct := ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("CountDecode")}, []byte("direct"))
	counter.runs = 0
	for range 2 {
		if got, err := doc.DecodeFontProgram(ctx, direct); err != nil || string(got) != "direct" {
			t.Errorf("the stream without an object number decodes to %q, %v", got, err)
		}
	}
	if counter.runs != 2 {
		t.Errorf("the stream without an object number decoded %d times, want 2", counter.runs)
	}
}

// TestDecodeFontProgram_KeepsAPluginsOutOfTheCache checks that a program
// a plugin inflates never enters the cache, where the compliance checks take
// a program as sound: they read its deflate data themselves.
func TestDecodeFontProgram_KeepsAPluginsOutOfTheCache(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const program = 7
	doc := cacheTestDoc(t).ForkStaged(map[int]ast.PdfObject{
		program: ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}, []byte("inflated")),
	})
	counter := &countingFilter{name: "FlateDecode"}
	doc.Filters = filter.NewDecoder([]plugins.FilterDecoder{counter}, doc.Limits())
	for range 2 {
		got, err := doc.DecodeFontProgram(ctx, ast.PdfIndirectRef{ObjectNum: program})
		if err != nil || string(got) != "inflated" {
			t.Fatalf("the program is %q, %v", got, err)
		}
	}
	if counter.runs != 1 {
		t.Errorf("the program was inflated %d times over 2 readings, want once", counter.runs)
	}
	if data, ok := doc.CachedFontProgram(program); ok {
		t.Errorf("the cache holds %q", data)
	}
}
