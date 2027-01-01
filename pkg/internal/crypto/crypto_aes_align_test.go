package crypto

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/models"
)

// xmpFixture is the opening of a real XMP packet, the shape a producer stores in
// plaintext inside an encrypted file.
const xmpFixture = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/>`

// TestAESDecryptPassesThroughWhatCannotBeCiphertext pins the leniency [aesDecrypt]
// documents: bytes that ISO 32000-1, 7.6.2 could never have produced come back
// exactly as stored, with no error.
//
// # Corpus evidence
//
//   - pdfjs bug1826783.pdf: the file that needs it. It declares
//     /EncryptMetadata true with AESV2 and then stores its /Metadata packet as
//     plaintext, 1544 bytes, which leaves 8 bytes past the initialisation
//     vector.
func TestAESDecryptPassesThroughWhatCannotBeCiphertext(t *testing.T) {
	t.Parallel()

	key := make([]byte, 16)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{
			name: "a partial block after the IV",
			data: append(make([]byte, aes.BlockSize), xmpFixture...),
		},
		{
			name: "fewer bytes than one block",
			data: []byte("<?xpacket"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := bytes.Clone(tc.data)
			got, err := aesDecrypt(key, tc.data)
			if err != nil {
				t.Fatalf("aesDecrypt returned an error for bytes that are not ciphertext: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("aesDecrypt rewrote the stored bytes:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// TestAESDecryptRoundTripsRealCiphertext is the control: bytes the algorithm did
// produce are decrypted, so the passthrough above cannot be masking a decryption
// that simply never runs.
func TestAESDecryptRoundTripsRealCiphertext(t *testing.T) {
	t.Parallel()

	key := []byte("0123456789abcdef")
	plaintext := []byte(xmpFixture)

	encrypted, err := aesEncrypt(key, plaintext)
	if err != nil {
		t.Fatalf("aesEncrypt: %v", err)
	}
	if (len(encrypted)-aes.BlockSize)%aes.BlockSize != 0 {
		t.Fatalf("fixture is not aligned: %d bytes past the IV", len(encrypted)-aes.BlockSize)
	}

	got, err := aesDecrypt(key, encrypted)
	if err != nil {
		t.Fatalf("aesDecrypt: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Errorf("round trip = %q, want %q", got, plaintext)
	}
}

// aesHandlers returns an authenticated handler for each AES method.
func aesHandlers(t *testing.T) map[string]*Encryptor {
	t.Helper()
	handlers := map[string]*Encryptor{}
	for name, alg := range map[string]models.EncryptAlgorithm{"AES-128": models.EncryptAES128, "AES-256": models.EncryptAES256} {
		enc, _, err := NewEncryptor(models.EncryptConfig{OwnerPassword: "o", Algorithm: alg, Permissions: -1}, []byte("0123456789abcdef"))
		if err != nil {
			t.Fatalf("NewEncryptor: %v", err)
		}
		handlers[name] = enc
	}
	return handlers
}

// TestStreamDecryptDropsTheEndOfLine pins that an AES stream reads the same
// with an end-of-line marker after it as without (ISO 32000-1, 7.3.8.1),
// however its last block is padded, and that a ciphertext that itself ends in
// the bytes of a marker loses none of them.
func TestStreamDecryptDropsTheEndOfLine(t *testing.T) {
	t.Parallel()

	const text = "BT (whole blocks) Tj ET"
	pad := aes.BlockSize - len(text)%aes.BlockSize
	markers := []string{"\n", "\r", "\r\n", "\n\n"}
	for name, enc := range aesHandlers(t) {
		encrypt := enc.StreamEncryptFunc(7, 0, ast.PdfDict{})
		read := func(t *testing.T, stored string, n int) string {
			t.Helper()
			got, err := enc.handler.StreamDecryptFunc(7, 0, nil)([]byte(stored), n)
			if err != nil {
				t.Fatalf("StreamDecryptFunc: %v", err)
			}
			return string(got)
		}
		// blocks returns the initialization vector and the ciphertext of
		// data, whole blocks, without the block of padding encrypt adds. It
		// ends in end.
		blocks := func(t *testing.T, data, end string) string {
			t.Helper()
			for {
				b, err := encrypt([]byte(data))
				if err != nil {
					t.Fatalf("encrypting: %v", err)
				}
				if b = b[:len(b)-aes.BlockSize]; strings.HasSuffix(string(b), end) {
					return string(b)
				}
			}
		}

		for padding, last := range map[string]string{
			"PKCS#7":                      strings.Repeat(string(rune(pad)), pad),
			"other bytes then the length": strings.Repeat("x", pad-1) + string(rune(pad)),
			"zeros then the length":       strings.Repeat("\x00", pad-1) + string(rune(pad)),
			"zeros":                       strings.Repeat("\x00", pad),
		} {
			t.Run(name+"/"+padding, func(t *testing.T) {
				t.Parallel()
				for _, end := range []string{"", "\n", "\r"} {
					stored := blocks(t, text+last, end)
					want := read(t, stored, len(stored))
					if strings.TrimRight(want, "\x00") != text {
						t.Fatalf("without a marker: read %q, want %q", want, text)
					}
					for _, marker := range markers {
						whole := stored + marker
						for n := len(stored) - len(end); n <= len(whole); n++ {
							if got := read(t, whole, n); got != want {
								t.Errorf("ciphertext ending in %q, then %q, %d bytes past it measured: read %q, want %q", end, marker, n-len(stored), got, want)
							}
						}
					}
				}
			})
		}

		t.Run(name+"/no data", func(t *testing.T) {
			t.Parallel()
			iv := blocks(t, strings.Repeat("x", aes.BlockSize), "")[:aes.BlockSize]
			for _, stored := range []string{"", iv} {
				for _, marker := range append(markers, "") {
					if got := read(t, stored+marker, len(stored+marker)); got != "" {
						t.Errorf("%d bytes, then %q: read %q, want no data", len(stored), marker, got)
					}
				}
			}
		})
	}
}

// TestStreamDecryptRefusesWhatIsNoCiphertext pins that a stream of bytes no AES
// cipher wrote (ISO 32000-1, 7.6.2) is an error that says so, where a string of
// them comes back as stored: handed on, they would pass for the content.
func TestStreamDecryptRefusesWhatIsNoCiphertext(t *testing.T) {
	t.Parallel()

	for name, enc := range aesHandlers(t) {
		ciphertext, err := enc.StreamEncryptFunc(7, 0, nil)([]byte("BT (whole blocks) Tj ET"))
		if err != nil {
			t.Fatal(err)
		}
		for what, stored := range map[string]string{
			"a block cut short":          string(ciphertext[:len(ciphertext)-3]),
			"whole blocks, then a space": string(ciphertext) + " \n",
			"less than a block":          "q Q",
			"content in the clear":       "BT (stored in the clear) Tj ET",
		} {
			for _, typ := range []ast.PdfObject{nil, ast.PdfName("ObjStm"), ast.PdfName("EmbeddedFile")} {
				got, err := enc.handler.StreamDecryptFunc(7, 0, ast.PdfDict{"Type": typ})([]byte(stored), len(stored))
				if !errors.Is(err, ErrUndecryptable) || got != nil {
					t.Errorf("%s, %s, /Type %v: read %q, %v, want ErrUndecryptable", name, what, typ, got, err)
				}
			}
			if got, err := enc.handler.DecryptFunc(7, 0)([]byte(stored)); err != nil || string(got) != stored {
				t.Errorf("%s, %s, as a string: read %q, %v, want it as stored", name, what, got, err)
			}
		}
	}
}

// TestStreamDecryptMetadata pins which /Type /Metadata streams of an encrypted
// file are read as they are stored: those that open as an XMP packet does, or as
// zlib data under a filter. The others are decrypted like any stream, whatever
// their padding and whatever follows them, or are an error.
func TestStreamDecryptMetadata(t *testing.T) {
	t.Parallel()

	utf16 := func(order binary.AppendByteOrder, s string) string {
		b := order.AppendUint16(nil, 0xFEFF)
		for _, r := range s {
			b = order.AppendUint16(b, uint16(r))
		}
		return string(b)
	}
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	if _, err := z.Write([]byte(xmpFixture)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	plain := ast.PdfDict{"Type": ast.PdfName("Metadata")}
	flate := ast.PdfDict{"Type": ast.PdfName("Metadata"), "Filter": ast.PdfName("FlateDecode")}
	aligned := func(s string) string { return s + strings.Repeat(" ", aes.BlockSize-len(s)%aes.BlockSize) }

	for name, enc := range aesHandlers(t) {
		h := enc.handler
		for what, tc := range map[string]struct {
			dict   ast.PdfDict
			stored string
		}{
			"UTF-8":                     {plain, xmpFixture},
			"UTF-8, whole blocks":       {plain, aligned(xmpFixture)},
			"UTF-8, a byte order mark":  {plain, "\xEF\xBB\xBF" + xmpFixture},
			"after blank lines":         {plain, "\r\n\t " + xmpFixture},
			"UTF-16BE":                  {plain, utf16(binary.BigEndian, xmpFixture)},
			"UTF-16LE":                  {plain, utf16(binary.LittleEndian, xmpFixture)},
			"FlateDecode":               {flate, packed.String()},
			"shorter than a block":      {plain, "<x/>"},
			"UTF-8, then a line ending": {plain, aligned(xmpFixture) + "\r\n"},
		} {
			if got, err := h.StreamDecryptFunc(7, 0, tc.dict)([]byte(tc.stored), len(tc.stored)); err != nil || string(got) != tc.stored {
				t.Errorf("%s, in the clear, %s: read %q, %v, want it as stored", name, what, got, err)
			}
		}

		for what, last := range map[string]string{"PKCS#7": "\x03\x03\x03", "zeros then the length": "\x00\x00\x03", "zeros": "\x00\x00\x00"} {
			data := aligned(xmpFixture)
			data = data[:len(data)-len(last)] + last
			b, err := enc.StreamEncryptFunc(7, 0, nil)([]byte(data))
			if err != nil {
				t.Fatal(err)
			}
			b = b[:len(b)-aes.BlockSize] // the block of padding added after whole blocks
			for _, marker := range []string{"", "\n", "\r\n"} {
				stored := string(b) + marker
				got, err := h.StreamDecryptFunc(7, 0, plain)([]byte(stored), len(stored))
				if err != nil || !strings.HasPrefix(string(got), xmpFixture) {
					t.Errorf("%s, enciphered, padded with %s, then %q: read %q, %v", name, what, marker, got, err)
				}
			}
			stored := string(b[:len(b)-3])
			if got, err := h.StreamDecryptFunc(7, 0, plain)([]byte(stored), len(stored)); !errors.Is(err, ErrUndecryptable) {
				t.Errorf("%s, enciphered and cut short: read %q, %v, want ErrUndecryptable", name, got, err)
			}
		}
		for _, stored := range []string{"", "\n", strings.Repeat("\x00", aes.BlockSize)} {
			if got, err := h.StreamDecryptFunc(7, 0, plain)([]byte(stored), len(stored)); err != nil || len(got) != 0 {
				t.Errorf("%s, %q: read %q, %v, want no data", name, stored, got, err)
			}
		}
	}
}

// TestInTheClear_WhatADecipheringMakesOfIt pins that a packet in the clear is
// told from a ciphertext by how each opens, not by how its last block
// deciphers, which ends as a padding does for one packet in 256; and that a
// ciphertext is one whatever its initialization vector reads as.
func TestInTheClear_WhatADecipheringMakesOfIt(t *testing.T) {
	t.Parallel()

	key := []byte("0123456789abcdef0123456789abcdef")
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		head     string
		filtered bool
	}{
		"text":                   {"<?xpacket begin=", false},
		"zlib":                   {"\x78\x9C<?xpacket begi", true},
		"zlib of a small window": {"\x48\x89<?xpacket begi", true},
	} {
		padded := 0
		for i := range 2000 {
			data := []byte(tc.head + fmt.Sprintf("%016d%016d", 0, i))
			var last [aes.BlockSize]byte
			block.Decrypt(last[:], data[2*aes.BlockSize:])
			if last[aes.BlockSize-1]^data[2*aes.BlockSize-1] == 1 {
				padded++
			}
			if !inTheClear(key, data, tc.filtered) {
				t.Errorf("%s: %q is taken for a ciphertext", name, data)
			}
		}
		if padded == 0 {
			t.Errorf("%s: no packet deciphers to an end that reads as a padding", name)
		}
		for _, iv := range []string{"1234567890123456", "\x78\x9C34567890123456", "\x48\x8934567890123456"} {
			data := []byte(iv + tc.head)
			cipher.NewCBCEncrypter(block, data[:aes.BlockSize]).CryptBlocks(data[aes.BlockSize:], data[aes.BlockSize:])
			if inTheClear(key, data, tc.filtered) {
				t.Errorf("%s: a ciphertext whose initialization vector is %q is taken for a packet in the clear", name, iv)
			}
		}
	}
}

// TestStringDecryptCutsNothing pins that a string, whose length the file
// states exactly, comes back as stored when it is no ciphertext, an end of
// line after whole blocks included.
func TestStringDecryptCutsNothing(t *testing.T) {
	t.Parallel()

	for name, enc := range aesHandlers(t) {
		stored := strings.Repeat("stored in clear ", 3) + "\n"
		got, err := enc.handler.DecryptFunc(7, 0)([]byte(stored))
		if err != nil || string(got) != stored {
			t.Errorf("%s: read %q, %v, want %q", name, got, err, stored)
		}
	}
}
