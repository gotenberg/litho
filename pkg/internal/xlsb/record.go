package xlsb

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// recordType is the type of a record ([MS-XLSB] 2.3.2 lists them by number).
// It is an alias, as each part switches over the few it holds.
type recordType = uint16

// The records read, by the part that holds them.
const (
	brtFRTBegin recordType = 35
	brtFRTEnd   recordType = 36
	brtACBegin  recordType = 37
	brtACEnd    recordType = 38

	brtName               recordType = 39
	brtFileVersion        recordType = 128
	brtBeginBook          recordType = 131
	brtEndBook            recordType = 132
	brtBeginBundleShs     recordType = 143
	brtEndBundleShs       recordType = 144
	brtWbProp             recordType = 153
	brtBundleSh           recordType = 156
	brtCalcProp           recordType = 157
	brtSupBookSrc         recordType = 355
	brtSupSelf            recordType = 357
	brtSupSame            recordType = 358
	brtExternSheet        recordType = 362
	brtBeginPivotCacheIDs recordType = 384
	brtEndPivotCacheIDs   recordType = 385
	brtBeginPivotCacheID  recordType = 386
	brtSupAddin           recordType = 667

	brtSupTabs      recordType = 359
	brtBeginSupBook recordType = 360
	brtSupNameStart recordType = 577
	brtEndSupBook   recordType = 588

	brtBeginList        recordType = 343
	brtEndList          recordType = 344
	brtBeginListCols    recordType = 345
	brtEndListCols      recordType = 346
	brtBeginListCol     recordType = 347
	brtTableStyleClient recordType = 513

	brtBeginComments       recordType = 628
	brtEndComments         recordType = 629
	brtBeginCommentAuthors recordType = 630
	brtEndCommentAuthors   recordType = 631
	brtCommentAuthor       recordType = 632
	brtBeginCommentList    recordType = 633
	brtEndCommentList      recordType = 634
	brtBeginComment        recordType = 635
	brtEndComment          recordType = 636
	brtCommentText         recordType = 637

	brtMdb             recordType = 51
	brtBeginFmd        recordType = 52
	brtBeginMdx        recordType = 54
	brtEndMdx          recordType = 55
	brtBeginMdxTuple   recordType = 56
	brtStr             recordType = 59
	brtBeginMetadata   recordType = 332
	brtEndMetadata     recordType = 333
	brtBeginEsmdtinfo  recordType = 334
	brtMdtinfo         recordType = 335
	brtEndEsmdtinfo    recordType = 336
	brtBeginEsmdb      recordType = 337
	brtEndEsmdb        recordType = 338
	brtBeginEsfmd      recordType = 339
	brtEndEsfmd        recordType = 340
	brtBeginEsmdx      recordType = 372
	brtEndEsmdx        recordType = 373
	brtBeginMdxSet     recordType = 374
	brtBeginMdxMbrProp recordType = 376
	brtBeginMdxKPI     recordType = 378
	brtBeginEsstr      recordType = 380
	brtEndEsstr        recordType = 381

	brtPCDIMissing   recordType = 20
	brtPCDINumber    recordType = 21
	brtPCDIBoolean   recordType = 22
	brtPCDIError     recordType = 23
	brtPCDIString    recordType = 24
	brtPCDIDatetime  recordType = 25
	brtPCDIIndex     recordType = 26
	brtPCDIAMissing  recordType = 27
	brtPCDIADatetime recordType = 32
	brtPCRRecord     recordType = 33
	brtPCRRecordDt   recordType = 34

	brtBeginPivotCacheDef     recordType = 179
	brtEndPivotCacheDef       recordType = 180
	brtBeginPCDFields         recordType = 181
	brtEndPCDFields           recordType = 182
	brtBeginPCDField          recordType = 183
	brtEndPCDField            recordType = 184
	brtBeginPCDSource         recordType = 185
	brtEndPCDSource           recordType = 186
	brtBeginPCDSRange         recordType = 187
	brtBeginPCDFAtbl          recordType = 189
	brtEndPCDFAtbl            recordType = 190
	brtBeginPCDIRun           recordType = 191
	brtBeginPivotCacheRecords recordType = 193
	brtEndPivotCacheRecords   recordType = 194
	brtBeginPCDFGroup         recordType = 219
	brtEndPCDFGroup           recordType = 220
	brtBeginPCDFGRange        recordType = 223
	brtBeginPCDFGDiscrete     recordType = 225
	brtEndPCDFGDiscrete       recordType = 226

	brtBeginSXView     recordType = 280
	brtBeginSXVI       recordType = 282
	brtBeginSXVIs      recordType = 283
	brtEndSXVIs        recordType = 284
	brtBeginSXVD       recordType = 285
	brtEndSXVD         recordType = 286
	brtBeginSXVDs      recordType = 287
	brtEndSXVDs        recordType = 288
	brtBeginSXPI       recordType = 289
	brtBeginSXPIs      recordType = 291
	brtEndSXPIs        recordType = 292
	brtBeginSXDI       recordType = 293
	brtBeginSXDIs      recordType = 295
	brtEndSXDIs        recordType = 296
	brtBeginSXLI       recordType = 297
	brtEndSXLI         recordType = 298
	brtBeginSXLIRws    recordType = 299
	brtEndSXLIRws      recordType = 300
	brtBeginSXLICols   recordType = 301
	brtEndSXLICols     recordType = 302
	brtBeginISXVDRws   recordType = 309
	brtBeginISXVDCols  recordType = 311
	brtBeginSXLocation recordType = 314
	brtEndSXView       recordType = 315
	brtBeginISXVIs     recordType = 388

	brtSSTItem  recordType = 19
	brtBeginSst recordType = 159
	brtEndSst   recordType = 160

	brtFont               recordType = 43
	brtFmt                recordType = 44
	brtFill               recordType = 45
	brtBorder             recordType = 46
	brtXF                 recordType = 47
	brtStyle              recordType = 48
	brtBeginStyleSheet    recordType = 278
	brtEndStyleSheet      recordType = 279
	brtIndexedColor       recordType = 475
	brtBeginDXFs          recordType = 505
	brtEndDXFs            recordType = 506
	brtDXF                recordType = 507
	brtBeginTableStyles   recordType = 508
	brtEndTableStyles     recordType = 509
	brtBeginTableStyle    recordType = 510
	brtEndTableStyle      recordType = 511
	brtTableStyleElement  recordType = 512
	brtBeginIndexedColors recordType = 565
	brtEndIndexedColors   recordType = 566
	brtBeginFills         recordType = 603
	brtEndFills           recordType = 604
	brtBeginFonts         recordType = 611
	brtEndFonts           recordType = 612
	brtBeginBorders       recordType = 613
	brtEndBorders         recordType = 614
	brtBeginFmts          recordType = 615
	brtEndFmts            recordType = 616
	brtBeginCellXFs       recordType = 617
	brtEndCellXFs         recordType = 618
	brtBeginStyles        recordType = 619
	brtEndStyles          recordType = 620
	brtBeginCellStyleXFs  recordType = 626
	brtEndCellStyleXFs    recordType = 627
	brtKnownFonts         recordType = 1025

	brtRowHdr            recordType = 0
	brtCellBlank         recordType = 1
	brtCellRk            recordType = 2
	brtCellError         recordType = 3
	brtCellBool          recordType = 4
	brtCellReal          recordType = 5
	brtCellSt            recordType = 6
	brtCellIsst          recordType = 7
	brtFmlaString        recordType = 8
	brtFmlaNum           recordType = 9
	brtFmlaBool          recordType = 10
	brtFmlaError         recordType = 11
	brtCellMeta          recordType = 49
	brtValueMeta         recordType = 50
	brtColInfo           recordType = 60
	brtCellRString       recordType = 62
	brtBeginSheet        recordType = 129
	brtEndSheet          recordType = 130
	brtBeginWsViews      recordType = 133
	brtEndWsViews        recordType = 134
	brtBeginWsView       recordType = 137
	brtBeginCsViews      recordType = 139
	brtEndCsViews        recordType = 140
	brtBeginCsView       recordType = 141
	brtBeginSheetData    recordType = 145
	brtEndSheetData      recordType = 146
	brtWsProp            recordType = 147
	brtBeginAFilter      recordType = 161
	brtEndAFilter        recordType = 162
	brtBeginFilterColumn recordType = 163
	brtEndFilterColumn   recordType = 164
	brtMergeCell         recordType = 176
	brtBeginMergeCells   recordType = 177
	brtEndMergeCells     recordType = 178
	brtBeginColInfos     recordType = 390
	brtBeginRwBrk        recordType = 392
	brtEndRwBrk          recordType = 393
	brtBeginColBrk       recordType = 394
	brtEndColBrk         recordType = 395
	brtBrk               recordType = 396
	brtBeginUserShViews  recordType = 422
	brtEndUserShViews    recordType = 425
	brtArrFmla           recordType = 426
	brtShrFmla           recordType = 427
	brtTable             recordType = 428
	brtMargins           recordType = 476
	brtPrintOptions      recordType = 477
	brtPageSetup         recordType = 478
	brtBeginHeaderFooter recordType = 479
	brtWsFmtInfo         recordType = 485
	brtHLink             recordType = 494
	brtDrawing           recordType = 550
	brtLegacyDrawing     recordType = 551
	brtLegacyDrawingHF   recordType = 552
	brtBkHim             recordType = 562
	brtCsProp            recordType = 651
	brtCsPageSetup       recordType = 652
	brtBeginUserCsViews  recordType = 653
	brtEndUserCsViews    recordType = 654
	brtBeginListParts    recordType = 660
	brtListPart          recordType = 661
	brtEndListParts      recordType = 662
)

// The records of the conditional formats of a sheet, and of its extensions.
const (
	brtBeginConditionalFormatting   recordType = 461
	brtEndConditionalFormatting     recordType = 462
	brtBeginCFRule                  recordType = 463
	brtEndCFRule                    recordType = 464
	brtBeginIconSet                 recordType = 465
	brtEndIconSet                   recordType = 466
	brtBeginDatabar                 recordType = 467
	brtEndDatabar                   recordType = 468
	brtBeginColorScale              recordType = 469
	brtEndColorScale                recordType = 470
	brtCFVO                         recordType = 471
	brtColor                        recordType = 564
	brtBeginSparklineGroup          recordType = 1041
	brtEndSparklineGroup            recordType = 1042
	brtSparkline                    recordType = 1043
	brtBeginConditionalFormatting14 recordType = 1046
	brtEndConditionalFormatting14   recordType = 1047
	brtBeginCFRule14                recordType = 1048
	brtEndCFRule14                  recordType = 1049
	brtCFVO14                       recordType = 1050
	brtBeginDatabar14               recordType = 1051
	brtBeginIconSet14               recordType = 1052
	brtColor14                      recordType = 1055
	brtBeginSparklines              recordType = 1056
	brtEndSparklines                recordType = 1057
	brtBeginSparklineGroups         recordType = 1058
	brtEndSparklineGroups           recordType = 1059
	brtCFIcon                       recordType = 1112
	brtBeginConditionalFormattings  recordType = 1135
	brtEndConditionalFormattings    recordType = 1136
	brtCFRuleExt                    recordType = 1146
	brtEndIconSet14                 recordType = 1155
	brtEndDatabar14                 recordType = 1156
	brtBeginColorScale14            recordType = 1157
	brtEndColorScale14              recordType = 1158
	brtDXF14                        recordType = 1171
)

// The records from shortCells to shortCellsEnd are the cells of the types
// from [brtCellBlank] to [brtCellIsst], in their order, without their column,
// which is the one after the cell before. The specification does not list
// them, and SheetJS writes them.
//
// # Corpus evidence
//
//   - calamine/xlsb: short_cell_records.xlsb, saved by SheetJS, holds, after a
//     BrtCellIsst at column A of each of its rows, records 18, 16 and 15, or
//     13 and 15, whose bytes are the style and the value of a shared string, a
//     real, a boolean and an RK number, and states columns A to C as its
//     extent.
const (
	shortCells    recordType = 12
	shortCellsEnd recordType = 18
)

// recordsPerCheck is how many records are read between two checks of the
// context.
const recordsPerCheck = 4096

// keptRecord is the largest buffer a record leaves to those after it: past
// it, the budget is charged for the record alone ([office.TokenReader]).
const keptRecord = 1 << 20

// firstRead is how much of a record is read before its buffer grows with the
// bytes that arrive: its size is untrusted.
const firstRead = 4096

// records reads the records of a part ([MS-XLSB] 2.1.4).
type records struct {
	ctx context.Context //nolint:containedctx // lives for one reading of the part
	in  *office.TokenReader
	buf []byte
	n   int
}

// next returns the next record, whose fields are good until the next call. It
// fails with io.EOF at the end of the part, and with office.ErrMalformed for
// a part that ends within a record.
func (r *records) next() (recordType, *fields, error) {
	r.in.Mark()
	if r.n++; r.n%recordsPerCheck == 0 {
		if err := r.ctx.Err(); err != nil {
			return 0, nil, err
		}
	}
	first, err := r.in.ReadByte()
	if err != nil {
		return 0, nil, err // io.EOF ends the part and must stay unwrapped
	}
	typ := recordType(first)
	if first&moreBytes != 0 {
		second, err := r.in.ReadByte()
		if err != nil {
			return 0, nil, cut(err)
		}
		typ = longType(first, second)
	}
	size := 0
	for i := range sizeBytes {
		b, err := r.in.ReadByte()
		if err != nil {
			return 0, nil, cut(err)
		}
		size |= int(b&^moreBytes) << (i * bitsPerByte)
		if b&moreBytes == 0 {
			break
		}
	}
	if err := r.read(size); err != nil {
		return 0, nil, err
	}
	return typ, &fields{b: r.buf}, nil
}

// A type takes one byte or two and a size one to four, seven bits each, the
// low ones first, moreBytes set in each but the last ([MS-XLSB] 2.1.4).
const (
	moreBytes   = 0x80
	bitsPerByte = 7
	sizeBytes   = 4
)

// longType returns the type of a record that takes two bytes.
func longType(first, second byte) recordType {
	return recordType(first&^moreBytes) | recordType(second&^moreBytes)<<bitsPerByte
}

// read reads the size bytes of a record into r.buf.
func (r *records) read(size int) error {
	if cap(r.buf) > keptRecord {
		r.buf = nil
	}
	r.buf = r.buf[:0]
	for len(r.buf) < size {
		if len(r.buf) == cap(r.buf) {
			r.buf = slices.Grow(r.buf, min(size-len(r.buf), max(len(r.buf), firstRead)))
		}
		n, err := r.in.Read(r.buf[len(r.buf):min(cap(r.buf), size)])
		r.buf = r.buf[:len(r.buf)+n]
		if err != nil && len(r.buf) < size {
			return cut(err)
		}
	}
	return nil
}

// cut returns the error of a part that ends within a record, err for another
// failure.
func cut(err error) error {
	if err == io.EOF { //nolint:errorlint // a failed read may wrap it
		return fmt.Errorf("%w: the part ends within a record", office.ErrMalformed)
	}
	return err
}

// fields reads the fields of a record in turn, little endian. A field past
// the end of the record reads as zero and sets short.
type fields struct {
	b     []byte
	short bool
}

// take returns the next n bytes, nil when the record holds fewer.
func (f *fields) take(n int) []byte {
	if n < 0 || n > len(f.b) {
		f.b, f.short = nil, true
		return nil
	}
	b := f.b[:n]
	f.b = f.b[n:]
	return b
}

// skip passes over n bytes.
func (f *fields) skip(n int) { f.take(n) }

func (f *fields) u8() uint8 {
	if b := f.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (f *fields) u16() uint16 {
	if b := f.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (f *fields) u32() uint32 {
	if b := f.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

// xnum reads an Xnum, a double ([MS-XLSB] 2.5.172).
func (f *fields) xnum() float64 {
	if b := f.take(8); b != nil {
		return math.Float64frombits(binary.LittleEndian.Uint64(b))
	}
	return 0
}

// nullString is the length of a string that is none ([MS-XLSB] 2.5.167).
const nullString = math.MaxUint32

// wide reads the characters of an XLWideString or an XLNullableWideString
// ([MS-XLSB] 2.5.169 and 2.5.167), nil and false for a NULL one.
func (f *fields) wide() ([]byte, bool) {
	n := f.u32()
	if n == nullString || f.short {
		return nil, false
	}
	return f.units(uint64(n)), !f.short
}

// units reads n UTF-16 code units.
func (f *fields) units(n uint64) []byte {
	if n > uint64(len(f.b)/2) {
		return f.take(-1)
	}
	return f.take(int(n) * 2) //nolint:gosec // fits int: at most len(f.b)
}

// text reads a string as [wide] does, as an .xlsx holds it ([xstring]).
func (f *fields) text() (string, bool) {
	b, ok := f.wide()
	return xstring(b), ok
}
