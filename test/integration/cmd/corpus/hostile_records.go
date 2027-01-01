package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"unicode/utf16"
)

// The records of an .xlsb the hostile workbooks change or add ([MS-XLSB]
// 2.3.2 lists them by number). unknownRecord is one the format does not have.
const (
	brtRowHdr                     = 0
	brtCellBlank                  = 1
	brtCellError                  = 3
	brtCellBool                   = 4
	brtCellReal                   = 5
	brtCellSt                     = 6
	brtCellIsst                   = 7
	brtFmlaNum                    = 9
	brtFRTBegin                   = 35
	brtACBegin                    = 37
	brtName                       = 39
	brtColInfo                    = 60
	brtEndSheet                   = 130
	brtEndBundleShs               = 144
	brtBeginSheetData             = 145
	brtEndSheetData               = 146
	brtWsDim                      = 148
	brtBundleSh                   = 156
	brtBeginSst                   = 159
	brtMergeCell                  = 176
	brtBeginMergeCells            = 177
	brtEndMergeCells              = 178
	brtBeginExternals             = 353
	brtEndExternals               = 354
	brtSupSelf                    = 357
	brtExternSheet                = 362
	brtBeginColInfos              = 390
	brtEndColInfos                = 391
	brtShrFmla                    = 427
	brtBeginConditionalFormatting = 461
	brtEndConditionalFormatting   = 462
	brtBeginCFRule                = 463
	brtEndCFRule                  = 464
	brtBeginDatabar               = 467
	brtEndDatabar                 = 468
	brtCFVO                       = 471
	brtMargins                    = 476
	brtPageSetup                  = 478
	brtWsFmtInfo                  = 485
	brtDrawing                    = 550
	brtColor                      = 564
	unknownRecord                 = 0x3FFF
)

// The tokens of a formula ([MS-XLSB] 2.5.98.16) the hostile workbooks hold.
const (
	ptgExp    = 0x01
	ptgAdd    = 0x03
	ptgParen  = 0x15
	ptgInt    = 0x1E
	ptgName   = 0x43
	ptgRef    = 0x44
	ptgArea3D = 0x3B
)

// noneRecord is a length or an index that says there is none.
const noneRecord = math.MaxUint32

// joined returns the bytes of fields, one after the other: integers and
// numbers of their own size, a string as an XLWideString ([MS-XLSB] 2.5.169).
func joined(fields ...any) []byte {
	var b []byte
	for _, f := range fields {
		if s, ok := f.(string); ok {
			u := utf16.Encode([]rune(s))
			f = append([]uint16{uint16(len(u)), uint16(len(u) >> 16)}, u...) //nolint:gosec // the halves of the length
		}
		var err error
		if b, err = binary.Append(b, binary.LittleEndian, f); err != nil {
			panic(err) // a field of no fixed size
		}
	}
	return b
}

// recordHead returns the type and the size of a record ([MS-XLSB] 2.1.4).
func recordHead(typ, size int) []byte {
	head := []byte{byte(typ)} //nolint:gosec // below 128, or replaced below
	if typ >= 0x80 {
		head = []byte{byte(typ&0x7F | 0x80), byte(typ >> 7)} //nolint:gosec // seven bits each
	}
	return binary.AppendUvarint(head, uint64(size)) //nolint:gosec // never negative
}

// record returns the record typ of fields (see [joined]).
func record(typ int, fields ...any) []byte {
	data := joined(fields...)
	return append(recordHead(typ, len(data)), data...)
}

// placedRecord is where a record of a part starts and ends.
type placedRecord struct{ typ, start, end int }

// recordsOf returns where the records of part are, up to one that is cut.
func recordsOf(part []byte) []placedRecord {
	var out []placedRecord
	for at := 0; at < len(part); {
		r := placedRecord{typ: int(part[at]), start: at, end: at + 1}
		if r.typ&0x80 != 0 && r.end < len(part) {
			r.typ = r.typ&0x7F | int(part[r.end])<<7
			r.end++
		}
		size, n := binary.Uvarint(part[r.end:])
		if n <= 0 || size > uint64(len(part)-r.end-n) { //nolint:gosec // never negative
			break
		}
		r.end += n + int(size) //nolint:gosec // within the part
		out = append(out, r)
		at = r.end
	}
	return out
}

// recordAt returns where the first record typ of part starts and ends.
func recordAt(part []byte, typ int) (start, end int, err error) {
	for _, r := range recordsOf(part) {
		if r.typ == typ {
			return r.start, r.end, nil
		}
	}
	return 0, 0, fmt.Errorf("no record %d", typ)
}

// insertRecords adds records to the part name before its first record typ.
func insertRecords(parts map[string][]byte, name string, typ int, records ...[]byte) error {
	at, _, err := recordAt(parts[name], typ)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	parts[name] = slices.Insert(slices.Clone(parts[name]), at, slices.Concat(records...)...)
	return nil
}

// replaceRecord puts records in the place of the first record typ of the part
// name.
func replaceRecord(parts map[string][]byte, name string, typ int, records ...[]byte) error {
	start, end, err := recordAt(parts[name], typ)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	parts[name] = slices.Replace(slices.Clone(parts[name]), start, end, slices.Concat(records...)...)
	return nil
}

// rowsOf returns where the rows of a sheet part start and end.
func rowsOf(part []byte) (start, end int, err error) {
	_, start, err = recordAt(part, brtBeginSheetData)
	if err != nil {
		return 0, 0, err
	}
	end, _, err = recordAt(part, brtEndSheetData)
	return start, end, err
}

// withRows returns the sheet part with rows in the place of those it has.
func withRows(part, rows []byte) ([]byte, error) {
	start, end, err := rowsOf(part)
	if err != nil {
		return nil, err
	}
	return slices.Concat(part[:start], rows, part[end:]), nil
}

// paddedRecords writes part with n bytes of records the format does not have
// after its first one, which says what the part is: still the same part, for a
// reader passes them over ([MS-XLSB] 2.1.4).
func paddedRecords(part []byte, n int64) func(w io.Writer) error {
	return func(w io.Writer) error {
		head, rest := part, []byte(nil)
		if records := recordsOf(part); len(records) > 0 {
			head, rest = part[:records[0].end], part[records[0].end:]
		}
		if _, err := w.Write(head); err != nil {
			return err
		}
		pad := record(unknownRecord, make([]byte, 1<<20))
		for ; n > 0; n -= int64(len(pad)) {
			if _, err := w.Write(pad); err != nil {
				return err
			}
		}
		_, err := w.Write(rest)
		return err
	}
}

// binaryRow returns the row at, of zero, and its cells ([MS-XLSB] 2.4.772).
func binaryRow(at uint32, cells ...[]byte) []byte {
	return append(record(brtRowHdr, at, uint32(0), uint16(300), [3]byte{}, uint32(0)), slices.Concat(cells...)...)
}

// textCell returns the cell of the column col that holds text.
func textCell(col uint32, text string) []byte { return record(brtCellSt, col, uint32(0), text) }

// formulaCell returns the cell of the column col that holds the tokens of a
// formula and the number it last made.
func formulaCell(col uint32, tokens []byte, extra ...any) []byte {
	return record(brtFmlaNum, col, uint32(0), 1.0, uint16(0), uint32(len(tokens)), tokens, joined(extra...)) //nolint:gosec // far below 4 GiB
}

// definedName returns a name of the sheet, noneRecord for the workbook, that
// stands for tokens.
func definedName(flags, sheet uint32, name string, tokens []byte) []byte {
	return record(brtName, flags, byte(0), sheet, name, uint32(len(tokens)), tokens, uint32(0), uint32(noneRecord)) //nolint:gosec // a few bytes
}

// maxRecord is the most bytes a record says it has: its size is of four bytes
// of seven bits ([MS-XLSB] 2.1.4).
const maxRecord = 1<<28 - 1

// recordBomb builds the base with the first row of its main part holding head
// and then unit over and over, of n bytes or a little more.
func recordBomb(main string, head, unit []byte, n int64) func(map[string][]byte) ([]byte, error) {
	return func(base map[string][]byte) ([]byte, error) {
		entries, err := rawPackage(base)
		if err != nil {
			return nil, err
		}
		i, err := entryNamed(entries, main)
		if err != nil {
			return nil, err
		}
		const chunk = 1 << 20
		units := bytes.Repeat(unit, chunk/len(unit)+1)
		begin, end, err := rowsOf(base[main])
		if err != nil {
			return nil, err
		}
		entries[i].d, err = deflate(func(w io.Writer) error {
			if _, err := w.Write(slices.Concat(base[main][:begin], binaryRow(0), head)); err != nil {
				return err
			}
			for left := n; left > 0; left -= int64(len(units)) {
				if _, err := w.Write(units); err != nil {
					return err
				}
			}
			_, err := w.Write(base[main][end:])
			return err
		})
		if err != nil {
			return nil, err
		}
		return rawZip(nil, entries)
	}
}

// binaryHostile returns the hostile documents only an .xlsb has: those of
// SpreadsheetML that its records can hold, and those of the records.
func binaryHostile() []hostileDoc {
	const (
		workbook = "xl/workbook.bin"
		strs     = "xl/sharedStrings.bin"
		lastRow  = 1<<20 - 1
		lastCol  = 1<<14 - 1
		many     = math.MaxInt32
	)
	main := mainPart(binaryFormat)
	wholeGrid := [4]uint32{0, lastRow, 0, lastCol}
	rows := func(rows ...[]byte) func(map[string][]byte) ([]byte, error) {
		return withBodyContent(binaryFormat, func() string { return string(slices.Concat(rows...)) })
	}
	return []hostileDoc{
		{"max-dimensions", edited(func(parts map[string][]byte) error {
			if err := replaceRecord(parts, main, brtWsDim, record(brtWsDim, wholeGrid)); err != nil {
				return err
			}
			return setBody(parts, binaryFormat, string(binaryRow(0, textCell(0, "first")))+string(binaryRow(lastRow, textCell(lastCol, "last"))))
		})},
		{"formatted-sheet", edited(func(parts map[string][]byte) error {
			if err := insertRecords(parts, main, brtBeginSheetData, record(brtBeginColInfos),
				record(brtColInfo, uint32(0), uint32(lastCol), uint32(9*256), uint32(0), uint16(2)), record(brtEndColInfos)); err != nil {
				return err
			}
			return setBody(parts, binaryFormat, string(binaryRow(0, textCell(0, "one cell, every column styled")))+
				string(record(brtRowHdr, uint32(lastRow), uint32(0), uint16(300), [3]byte{0, 0x60, 0}, uint32(0)))+
				string(record(brtCellBlank, uint32(lastCol), uint32(0))))
		})},
		{"bad-indexes", rows(
			binaryRow(0, record(brtCellIsst, uint32(0), uint32(0), uint32(999_999)), record(brtCellIsst, uint32(1), uint32(0), uint32(noneRecord)),
				record(brtCellReal, uint32(2), uint32(99_999), 1.0), record(brtCellReal, uint32(3), uint32(0xFFFFFF), 2.0)),
			binaryRow(1, record(brtCellBool, uint32(1), uint32(0), byte(7)),
				record(brtCellReal, uint32(2), uint32(0), math.Inf(1)), record(brtCellReal, uint32(3), uint32(0), math.NaN())),
		)},
		{"bad-error", rows(binaryRow(0, textCell(0, "before"), record(brtCellError, uint32(1), uint32(0), byte(0x99))))},
		{"bad-refs", rows(
			binaryRow(2, textCell(0, "three")), binaryRow(0, textCell(0, "one")), binaryRow(2, textCell(0, "three again")),
			binaryRow(lastRow+1, textCell(0, "past the last row")), binaryRow(noneRecord, textCell(0, "negative row")),
			binaryRow(4, textCell(lastCol+1, "past the last column"), textCell(noneRecord, "negative column"), textCell(3, "D"), textCell(1, "before D"), textCell(3, "D again")),
		)},
		{"merge-flood", edited(func(parts map[string][]byte) error {
			if err := setBody(parts, binaryFormat, string(binaryRow(0, textCell(0, "merged")))); err != nil {
				return err
			}
			merges := [][]byte{record(brtBeginMergeCells, uint32(mergeFlood+1)), record(brtMergeCell, wholeGrid)}
			for i := range uint32(mergeFlood) {
				merges = append(merges, record(brtMergeCell, i%1000, 999+i%1000, uint32(0), uint32(25)))
			}
			return insertRecords(parts, main, brtEndSheet, append(merges, record(brtEndMergeCells))...)
		})},
		{"conditional-flood", edited(func(parts map[string][]byte) error {
			if err := setBody(parts, binaryFormat, string(binaryRow(0, record(brtCellReal, uint32(0), uint32(0), 1.0)))); err != nil {
				return err
			}
			// Each rule says its type, its condition, its format, its priority,
			// five fields it does not need, the sizes of its formulas and no
			// text ([MS-XLSB] 2.4.23).
			rule := func(kind, condition, format, priority uint32, size uint32, formula ...any) []byte {
				return record(brtBeginCFRule, kind, condition, format, priority, [3]uint32{}, uint16(0), [3]uint32{size}, uint32(noneRecord), joined(formula...))
			}
			threshold := func(kind uint32) []byte {
				return record(brtCFVO, kind, 0.0, uint32(0), uint32(1), uint32(0))
			}
			bar := slices.Concat(record(brtBeginDatabar, byte(10), byte(90), byte(1)), threshold(2), threshold(3),
				record(brtColor, [8]byte{5, 0, 0, 0, 0x63, 0x8E, 0xC6, 0xFF}), record(brtEndDatabar), record(brtEndCFRule))
			formats := make([][]byte, 0, condFlood)
			for i := range uint32(condFlood) {
				formats = append(formats, slices.Concat(record(brtBeginConditionalFormatting, uint32(2), uint32(0), uint32(1), wholeGrid),
					rule(2, 1, i, 2*i+1, 3, uint32(3), byte(ptgInt), uint16(1), uint32(0)), record(brtEndCFRule),
					rule(4, 3, noneRecord, 2*i+2, 0), bar, record(brtEndConditionalFormatting)))
			}
			return insertRecords(parts, main, brtEndSheet, formats...)
		})},
		{"huge-sizes", edited(func(parts map[string][]byte) error {
			col := func(first, last, width uint32) []byte {
				return record(brtColInfo, first, last, width, uint32(0), uint16(2))
			}
			if err := replaceRecord(parts, main, brtWsFmtInfo, record(brtWsFmtInfo, uint32(noneRecord-1), uint16(255), uint16(math.MaxUint16), [4]byte{}),
				record(brtBeginColInfos), col(0, 0, noneRecord), col(1, 1, many), col(4, 3, 9*256), col(noneRecord, noneRecord, 9*256), record(brtEndColInfos)); err != nil {
				return err
			}
			if err := replaceRecord(parts, main, brtMargins, record(brtMargins, 1e9, 1e9, -1e9, math.NaN(), 0.0, math.Inf(1)),
				record(brtPageSetup, uint32(9999), uint32(0), [3]uint32{}, int32(math.MinInt32), uint32(many), uint32(many), uint16(1<<7), uint32(noneRecord))); err != nil {
				return err
			}
			return setBody(parts, binaryFormat, string(record(brtRowHdr, uint32(0), uint32(0), uint16(math.MaxUint16), [3]byte{0, 0x20, 0}, uint32(0)))+
				string(textCell(0, "huge"))+string(textCell(1, "wide")))
		})},
		{"sheet-flood", edited(func(parts map[string][]byte) error {
			targets := make([]string, pageFlood)
			for i := range targets {
				targets[i] = relTarget(workbook, main)
			}
			sheets := make([][]byte, 0, pageFlood)
			for i, id := range addRelsBulk(parts, workbook, relWorksheet, targets) {
				sheets = append(sheets, record(brtBundleSh, uint32(0), uint32(100_000+i), id, fmt.Sprintf("H%d", i))) //nolint:gosec // small
			}
			return insertRecords(parts, workbook, brtEndBundleShs, sheets...)
		})},
		{"defined-name-cycle", edited(func(parts map[string][]byte) error {
			name := func(n uint32) []byte { return joined(byte(ptgName), n) }
			const builtin = 1 << 5
			if err := replaceRecord(parts, workbook, brtEndBundleShs, record(brtEndBundleShs),
				record(brtBeginExternals), record(brtSupSelf), record(brtExternSheet, uint32(1), [3]uint32{}), record(brtEndExternals),
				definedName(0, noneRecord, "a", name(2)), definedName(0, noneRecord, "b", name(1)),
				definedName(builtin, 0, "Print_Area", name(1)),
				definedName(builtin, 0, "Print_Titles", joined(byte(ptgArea3D), uint16(0), uint32(0), uint32(lastRow), uint16(0), uint16(lastCol)))); err != nil {
				return err
			}
			return setBody(parts, binaryFormat, string(binaryRow(0, formulaCell(0, name(1), uint32(0)))))
		})},
		{"formula-huge", edited(func(parts map[string][]byte) error {
			ref := func(row uint32, col uint16) []byte { return joined(byte(ptgRef), row, col) }
			one := joined(byte(ptgInt), uint16(1))
			nested := append(slices.Clone(one), bytes.Repeat([]byte{ptgParen}, formulaParens)...)
			sum := append(slices.Clone(one), bytes.Repeat(append(ref(0, 0), ptgAdd), 300_000)...)
			// A formula shared by the cells from E1, which is one of them.
			shared := record(brtShrFmla, uint32(0), uint32(9), uint32(4), uint32(4), uint32(5), joined(byte(ptgExp), uint32(0)), uint32(4), uint32(4))
			return setBody(parts, binaryFormat, string(binaryRow(0, formulaCell(0, nested, uint32(0)), formulaCell(1, sum, uint32(0)),
				formulaCell(2, ref(0, 2), uint32(0)), formulaCell(4, joined(byte(ptgExp), uint32(0)), uint32(4), uint32(4)), shared)))
		})},
		{"records-deep-nesting", edited(func(parts map[string][]byte) error {
			open := slices.Concat(record(brtACBegin, uint16(0)), record(brtFRTBegin, uint32(0)), record(brtBeginSheetData))
			return insertRecords(parts, main, brtBeginSheetData, bytes.Repeat(open, deepNesting))
		})},
		{"records-repeated", edited(func(parts map[string][]byte) error {
			parts[main] = bytes.Repeat(parts[main], structureNesting)
			return nil
		})},
		{"records-truncated", edited(func(parts map[string][]byte) error {
			parts[main] = parts[main][:len(parts[main])*2/3]
			return nil
		})},
		{"records-garbage", edited(func(parts map[string][]byte) error {
			first := recordsOf(parts[main])[0].end
			parts[main] = append(parts[main][:first:first], noise(4096)...)
			return nil
		})},
		{"record-bomb", recordBomb(main, append(recordHead(brtCellSt, maxRecord), joined(uint32(0), uint32(0), uint32((maxRecord-12)/2))...), []byte{'a', 0}, maxRecord)},
		{"cell-bomb", recordBomb(main, nil, record(brtCellReal, uint32(0), uint32(0), 1.0), bombBytes)},
		{"records-lying-size", edited(func(parts map[string][]byte) error {
			return insertRecords(parts, main, brtEndSheetData, recordHead(brtCellSt, maxRecord))
		})},
		{"counts-text", rows(binaryRow(0, record(brtCellSt, uint32(0), uint32(0), uint32(many), uint16('a'))))},
		{"counts-formula", rows(binaryRow(0, record(brtFmlaNum, uint32(0), uint32(0), 1.0, uint16(0), uint32(noneRecord), byte(ptgInt), uint16(1))))},
		{"counts-row", rows(record(brtRowHdr, uint32(0), uint32(0), uint16(300), [3]byte{}, uint32(noneRecord)), textCell(0, "one"))},
		{"counts-strings", edited(func(parts map[string][]byte) error {
			return replaceRecord(parts, strs, brtBeginSst, record(brtBeginSst, uint32(noneRecord), uint32(noneRecord)))
		})},
		{"counts-ranges", edited(func(parts map[string][]byte) error {
			return insertRecords(parts, main, brtEndSheet, record(brtBeginConditionalFormatting, uint32(noneRecord), uint32(0), uint32(noneRecord), wholeGrid),
				record(brtEndConditionalFormatting), record(brtBeginMergeCells, uint32(noneRecord)), record(brtEndMergeCells))
		})},
	}
}

// noise returns n bytes of no meaning, the same ones each time.
func noise(n int) []byte {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // deterministic noise, not a secret
	junk := make([]byte, n)
	for i := range junk {
		junk[i] = byte(r.UintN(256)) //nolint:gosec // below 256
	}
	return junk
}
