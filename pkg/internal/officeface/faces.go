package officeface

import (
	"cmp"
	"math"
	"strings"
)

// face is what Microsoft Office reads from a face it prints a family
// with, where the faces litho draws the family in record otherwise or not
// at all. family is the family's lower-case name.
//
// line and typo split PowerPoint's line: line is the share of the face's
// ascent in its ascent plus descent as DirectWrite reads them, the OS/2
// typographic ascender and descender for a face that sets
// USE_TYPO_METRICS, else its win ascent and descent; typo is the share of
// its typographic ascender in its ascender plus descender. Both are 0 for
// a face whose line was not measured. ascent is that ascent in ems,
// where PowerPoint puts the baseline of a line whose font alignment is
// not the baseline.
//
// ulTop and ulThick are the face's single underline, the post table's
// underlinePosition and underlineThickness (OpenType, post) in ems, and
// boldTop and boldThick its bold face's, where Word draws them: Word
// draws Calibri Light's bold in its regular face, and Courier New Bold's
// line higher than that face's post table puts it. ulThick is 0 for a
// face whose underline was not measured.
//
// stTop and stThick are the face's strikeout, the OS/2 table's
// yStrikeoutPosition and yStrikeoutSize in ems, and boldStTop and
// boldStThick its bold face's. stThick is 0 for a face whose strikeout
// was not measured.
type face struct {
	family                                 string
	ascent, line, typo                     float64
	ulTop, ulThick, boldTop, boldThick     float64
	stTop, stThick, boldStTop, boldStThick float64
}

// faces holds the Microsoft faces Office prints: their metrics read from
// the programs the prints embed, in units of 2048, which the stand-ins
// record otherwise. Carlito records Calibri's win metrics as its hhea
// ones, the line a face takes in litho, but a real Calibri records others
// there, and its underline 103 and 194 units, where Calibri records 232
// and 134; Liberation Sans records Arial's underline 67 and 150 units,
// Liberation Serif Times New Roman's 123 and 100. Helvetica prints in
// Arial. Italic faces draw their upright face's underline: the measured
// ones record the same values but Georgia's, whose line lies within a
// hundredth of an em.
//
// # Corpus evidence
//
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: the
//     references embed Calibri and Calibri Light (win 1950 and 550, typo
//     1536 and -512 of 2048), Arial (1854, 434; 1491, -431), Times New
//     Roman (1825, 443; 1420, -442), Aptos (USE_TYPO_METRICS, typo 1923
//     and -577), Cambria (1946, 455; 1593, -455), Century Gothic (1989,
//     451; 1536, -426), Constantia (1950, 550; 1538, -510), Corbel (1950,
//     550; 1523, -525), Georgia (1878, 449; 1549, -444), Gill Sans MT
//     (1903, 472; 1415, -471), Trebuchet MS (1923, 455; 1510, -420), Tw
//     Cen MT (1753, 477; 1413, -387) and Verdana (2059, 430; 1566, -423);
//     libreoffice/pptx sd/slide-sections.pptx prints Helvetica in a
//     program of Arial's metrics. With these shares the first baselines
//     of single spaced boxes fall on PowerPoint's: Aptos 261 of 261 (with
//     its win metrics 252), Cambria 23 of 23, Century Gothic 9 of 9,
//     Constantia 23 of 23, Corbel 37 of 37, Georgia 13 of 13, Gill Sans MT
//     7 of 7, Trebuchet MS 30 of 30, Tw Cen MT 41 of 41, Verdana 36 of 36,
//     Times New Roman 26 of 26.
//   - libreoffice/pptx, openxmlsdk/pptx, poi/pptx: the references embed
//     the faces PowerPoint prints these families with, which litho draws
//     in Noto Sans: Arial Black (win 2254 and 634, typo 1466 and -434),
//     Courier New (1705, 615; 1255, -386), Lucida Sans Unicode (2246,
//     901; 1604, -419), Rockwell (1937, 468; 1419, -456), Segoe UI and
//     Segoe UI Light (2210, 514; 1491, -431), Tahoma (2049, 423; 1566,
//     -423), DengXian (1659, 475, typo the same) and Poppins
//     (USE_TYPO_METRICS, typo 1050 and -350 of 1000); they print Liberation
//     Sans in Arial (three decks) and DejaVu Sans Mono in Verdana
//     (sd/tdf119118.pptx). With these, the 23 single spaced boxes of
//     these families fall on PowerPoint's first baselines: Lucida Sans
//     Unicode 27 at 32 steps (8 boxes), Arial Black 24 at 31 (3), Tahoma
//     18 and 11 at 25 and 15, Segoe UI Light 55 at 74, Rockwell 32 at 43,
//     Courier New 18 at 22, DejaVu Sans Mono 28 at 39, Poppins 8 at 10,
//     DengXian 18 at 23, Liberation Sans 18 at 24; the faces litho draws
//     them in put 9 of them there, the size as the baseline 3.
//   - litho/docx, libreoffice/docx, openxmlsdk/docx, poi/docx: of 1,380
//     underlines of the 876 Word references that start at a glyph run
//     and end inside its line, 1,272 lie at exactly the face's underline
//     top and thickness rounded to a quarter point: Times New Roman 8 to
//     18, 987 of 1,010, Calibri 6.5 to 36, 126 of 159, Arial 6 to 12, 61
//     of 81, Georgia 11 and 14, 78 of 80, Palatino Linotype 12, 11 of 11,
//     Candara 9 and 16, 6 of 6, Trebuchet MS 10, 2 of 2, regular and bold.
//     The rest are table and paragraph borders under text, Word's thick
//     and double kinds, and lines under runs of several sizes.
//   - probe, docx: d59-docx-underline-metrics, single underlines of eight
//     faces at 8 to 28 points, regular and bold, printed by Word for the
//     web: Cambria (post 125 and 116, bold 105 and 156), Calibri Light
//     (261 and 104) and Courier New (477 and 84) lie at the face's values
//     rounded to a quarter point, 60 of 60 lines (Courier New 12 regular
//     0.03 off); Calibri Light bold prints in the regular face and its
//     line; Courier New Bold's line is as thick as its post table says
//     (205 units) but its top lies 418 units below the baseline, not 477
//     (9 of 10 sizes; 12 points 2.28 where 418 gives 2.5). Calibri,
//     Arial, Times New Roman, Georgia and Verdana fit their entries, 100
//     of 100.
//   - probe, docx: d59b-docx-underline-kinds, single and double strikes
//     in Calibri, Times New Roman and Arial at 8 to 28 points, regular
//     and bold, printed by Word for the web: the strike's top lies the
//     face's yStrikeoutPosition above the baseline and it is
//     yStrikeoutSize thick, each rounded to a quarter point, 42 of 42
//     lines (Calibri 512 and 134, bold 186 thick; Arial and Times New
//     Roman 530 and 102); a double strike draws two lines of that
//     thickness, one just above the single line's place and one just
//     below it, 42 of 42. Liberation Serif records 420 units, Carlito
//     Bold 134 thick.
//   - litho/pptx, libreoffice/pptx, openxmlsdk/pptx, poi/pptx: PowerPoint
//     rounds the same underlines to its 0.72-point grid: Calibri 6.5 to
//     44, Tahoma 10.8, Verdana bold 24, Arial bold 18 (litho/pptx
//     hyperlinks: Calibri 24 2.88 below the baseline, 1.44 thick).
//   - litho/xlsx, libreoffice/xlsx, openxmlsdk/xlsx, poi/xlsx: Excel
//     rounds them to its printer's 600 dots an inch: 165 of 194 cell
//     underlines, Calibri 8 to 18, Arial 7.5 to 11, Times New Roman 10,
//     Verdana 10, regular and bold (Calibri 8 0.96 below the baseline,
//     0.48 thick).
//   - probe, pptx: line-pitch-powerpoint, text boxes of five single
//     spaced paragraphs at 12, 18 and 24 points without insets, printed by
//     PowerPoint, which embeds Comic Sans MS (win 2257 and 597, typo 1638
//     and -564 of 2048), Century and Century Schoolbook (2019, 442; 1516,
//     -399), Bookman Old Style (1831, 473; 1467, -461), Arial Narrow
//     (1888, 431; 1491, -431), Lucida Sans Typewriter (1900, 420; 1579 and
//     a descender recorded as +420), Microsoft JhengHei (2203, 521; 1823,
//     -225), Yu Gothic (2017, 619; 1802, -246), MS Mincho and MS Gothic
//     (220 and 36 of 256, typo the same) and PMingLiU (820 and 204 of
//     1024, typo the same): with these shares the first baselines of the
//     33 boxes fall on PowerPoint's, where the faces litho draws them in
//     put 24 of them one to four 0.72-point steps off (Comic Relief, C059,
//     URW Bookman, Nimbus Sans Narrow, DejaVu Sans Mono, IPAMincho, Noto
//     Sans Mono CJK JP, and Noto Sans for Microsoft JhengHei, Yu Gothic
//     and PMingLiU). Each family is also listed by the name Windows gives it
//     in its own script.
//   - govdocs, libreoffice, litho, openxmlsdk, poi (docx, xlsx, pptx): the
//     references embed Aptos Narrow (USE_TYPO_METRICS, typo 1923 and -577),
//     Arial Unicode MS (win 2189 and 555, typo 1491 and -430), Candara (1950,
//     550; 1484, -564), Consolas (1884, 514; 1521, -527), Eras Light ITC
//     (1810, 496; 1395, -485), Franklin Gothic Book, Medium and Medium Cond
//     (1877, 445; 1434, -389), Garamond (1765, 539; 1339, -539), Goudy Old
//     Style (1792, 486; 1832, -486), Lucida Sans (1900, 432; 1579 and a
//     descender recorded as +420), Microsoft Sans Serif (1888, 430; 1491,
//     -431) and Perpetua (1679, 668; 1286, -621). With these the bold Garamond
//     of govdocs/pptx 288/288847.pptx lies 0.1 points off PowerPoint's
//     baselines, 2.1 with Liberation Serif's, and the Consolas of govdocs/pptx
//     037/037829.pptx on it, 1.4 off with DejaVu Sans Mono's.
//   - poi/docx integration/stress010.docx, litho/docx intl-rtl-arabic: the
//     references embed Traditional Arabic (win 2036 and 1025, typo the same)
//     and Sakkal Majalla (1810, 1050; 1395, -653).
//   - libreoffice/docx ooxmlexport/fdo72560.docx: the reference embeds David
//     (win 1505 and 510; typo 1505, -543).
var faces = [...]face{
	{family: "calibri", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1536.0 / 2048, ulTop: 232.0 / 2048, ulThick: 134.0 / 2048, boldTop: 232.0 / 2048, boldThick: 134.0 / 2048, stTop: 512.0 / 2048, stThick: 134.0 / 2048, boldStTop: 512.0 / 2048, boldStThick: 186.0 / 2048},
	{family: "calibri light", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1536.0 / 2048, ulTop: 261.0 / 2048, ulThick: 104.0 / 2048, boldTop: 261.0 / 2048, boldThick: 104.0 / 2048},
	{family: "arial", ascent: 1854.0 / 2048, line: 1854.0 / 2288, typo: 1491.0 / 1922, ulTop: 217.0 / 2048, ulThick: 150.0 / 2048, boldTop: 217.0 / 2048, boldThick: 215.0 / 2048, stTop: 530.0 / 2048, stThick: 102.0 / 2048, boldStTop: 530.0 / 2048, boldStThick: 102.0 / 2048},
	{family: "times new roman", ascent: 1825.0 / 2048, line: 1825.0 / 2268, typo: 1420.0 / 1862, ulTop: 223.0 / 2048, ulThick: 100.0 / 2048, boldTop: 223.0 / 2048, boldThick: 195.0 / 2048, stTop: 530.0 / 2048, stThick: 102.0 / 2048, boldStTop: 530.0 / 2048, boldStThick: 102.0 / 2048},
	{family: "aptos", ascent: 1923.0 / 2048, line: 1923.0 / 2500, typo: 1923.0 / 2500},
	{family: "aptos display", ascent: 1923.0 / 2048, line: 1923.0 / 2500, typo: 1923.0 / 2500},
	{family: "cambria", ascent: 1946.0 / 2048, line: 1946.0 / 2401, typo: 1593.0 / 2048, ulTop: 125.0 / 2048, ulThick: 116.0 / 2048, boldTop: 105.0 / 2048, boldThick: 156.0 / 2048},
	{family: "candara", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1484.0 / 2048, ulTop: 133.0 / 2048, ulThick: 20.0 / 2048, boldTop: 133.0 / 2048, boldThick: 20.0 / 2048},
	{family: "century gothic", ascent: 1989.0 / 2048, line: 1989.0 / 2440, typo: 1536.0 / 1962},
	{family: "constantia", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1538.0 / 2048},
	{family: "corbel", ascent: 1950.0 / 2048, line: 1950.0 / 2500, typo: 1523.0 / 2048},
	{family: "georgia", ascent: 1878.0 / 2048, line: 1878.0 / 2327, typo: 1549.0 / 1993, ulTop: 181.0 / 2048, ulThick: 101.0 / 2048, boldTop: 180.0 / 2048, boldThick: 122.0 / 2048},
	{family: "gill sans mt", ascent: 1903.0 / 2048, line: 1903.0 / 2375, typo: 1415.0 / 1886},
	{family: "palatino linotype", ulTop: 208.0 / 2048, ulThick: 120.0 / 2048, boldTop: 208.0 / 2048, boldThick: 120.0 / 2048},
	{family: "tahoma", ascent: 2049.0 / 2048, line: 2049.0 / 2472, typo: 1566.0 / 1989, ulTop: 170.0 / 2048, ulThick: 130.0 / 2048, boldTop: 144.0 / 2048, boldThick: 201.0 / 2048},
	{family: "trebuchet ms", ascent: 1923.0 / 2048, line: 1923.0 / 2378, typo: 1510.0 / 1930, ulTop: 261.0 / 2048, ulThick: 127.0 / 2048, boldTop: 261.0 / 2048, boldThick: 200.0 / 2048},
	{family: "tw cen mt", ascent: 1753.0 / 2048, line: 1753.0 / 2230, typo: 1413.0 / 1800},
	{family: "verdana", ascent: 2059.0 / 2048, line: 2059.0 / 2489, typo: 1566.0 / 1989, ulTop: 180.0 / 2048, ulThick: 120.0 / 2048, boldTop: 139.0 / 2048, boldThick: 211.0 / 2048},
	{family: "arial black", ascent: 2254.0 / 2048, line: 2254.0 / 2888, typo: 1466.0 / 1900},
	{family: "courier new", ascent: 1705.0 / 2048, line: 1705.0 / 2320, typo: 1255.0 / 1641, ulTop: 477.0 / 2048, ulThick: 84.0 / 2048, boldTop: 418.0 / 2048, boldThick: 205.0 / 2048},
	{family: "lucida sans unicode", ascent: 2246.0 / 2048, line: 2246.0 / 3147, typo: 1604.0 / 2023},
	{family: "rockwell", ascent: 1937.0 / 2048, line: 1937.0 / 2405, typo: 1419.0 / 1875},
	{family: "segoe ui", ascent: 2210.0 / 2048, line: 2210.0 / 2724, typo: 1491.0 / 1922},
	{family: "segoe ui light", ascent: 2210.0 / 2048, line: 2210.0 / 2724, typo: 1491.0 / 1922},
	{family: "dengxian", ascent: 1659.0 / 2048, line: 1659.0 / 2134, typo: 1659.0 / 2134},
	{family: "等线", ascent: 1659.0 / 2048, line: 1659.0 / 2134, typo: 1659.0 / 2134},
	{family: "poppins", ascent: 1050.0 / 1000, line: 1050.0 / 1400, typo: 1050.0 / 1400},
	{family: "liberation sans", ascent: 1854.0 / 2048, line: 1854.0 / 2288, typo: 1491.0 / 1922},
	{family: "dejavu sans mono", ascent: 2059.0 / 2048, line: 2059.0 / 2489, typo: 1566.0 / 1989},
	{family: "comic sans ms", ascent: 2257.0 / 2048, line: 2257.0 / 2854, typo: 1638.0 / 2202},
	{family: "century", ascent: 2019.0 / 2048, line: 2019.0 / 2461, typo: 1516.0 / 1915},
	{family: "century schoolbook", ascent: 2019.0 / 2048, line: 2019.0 / 2461, typo: 1516.0 / 1915},
	{family: "book antiqua", ascent: 1967.0 / 2048, line: 1967.0 / 2545, typo: 1489.0 / 2067},
	{family: "bookman old style", ascent: 1831.0 / 2048, line: 1831.0 / 2304, typo: 1467.0 / 1928},
	{family: "arial narrow", ascent: 1888.0 / 2048, line: 1888.0 / 2319, typo: 1491.0 / 1922},
	{family: "lucida sans typewriter", ascent: 1900.0 / 2048, line: 1900.0 / 2320, typo: 1579.0 / 1999},
	{family: "aptos narrow", ascent: 1923.0 / 2048, line: 1923.0 / 2500, typo: 1923.0 / 2500},
	{family: "arial unicode ms", ascent: 2189.0 / 2048, line: 2189.0 / 2744, typo: 1491.0 / 1921},
	{family: "consolas", ascent: 1884.0 / 2048, line: 1884.0 / 2398, typo: 1521.0 / 2048},
	{family: "eras light itc", ascent: 1810.0 / 2048, line: 1810.0 / 2306, typo: 1395.0 / 1880},
	{family: "franklin gothic book", ascent: 1877.0 / 2048, line: 1877.0 / 2322, typo: 1434.0 / 1823},
	{family: "franklin gothic medium", ascent: 1877.0 / 2048, line: 1877.0 / 2322, typo: 1434.0 / 1823},
	{family: "franklin gothic medium cond", ascent: 1877.0 / 2048, line: 1877.0 / 2322, typo: 1434.0 / 1823},
	{family: "garamond", ascent: 1765.0 / 2048, line: 1765.0 / 2304, typo: 1339.0 / 1878},
	{family: "goudy old style", ascent: 1792.0 / 2048, line: 1792.0 / 2278, typo: 1832.0 / 2318},
	{family: "lucida sans", ascent: 1900.0 / 2048, line: 1900.0 / 2332, typo: 1579.0 / 1999},
	{family: "microsoft sans serif", ascent: 1888.0 / 2048, line: 1888.0 / 2318, typo: 1491.0 / 1922},
	{family: "perpetua", ascent: 1679.0 / 2048, line: 1679.0 / 2347, typo: 1286.0 / 1907},
	{family: "microsoft jhenghei", ascent: 2203.0 / 2048, line: 2203.0 / 2724, typo: 1823.0 / 2048},
	{family: "微軟正黑體", ascent: 2203.0 / 2048, line: 2203.0 / 2724, typo: 1823.0 / 2048},
	{family: "yu gothic", ascent: 2017.0 / 2048, line: 2017.0 / 2636, typo: 1802.0 / 2048},
	{family: "游ゴシック", ascent: 2017.0 / 2048, line: 2017.0 / 2636, typo: 1802.0 / 2048},
	{family: "ms mincho", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "ｍｓ 明朝", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "ms gothic", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "ｍｓ ゴシック", ascent: 220.0 / 256, line: 220.0 / 256, typo: 220.0 / 256},
	{family: "pmingliu", ascent: 820.0 / 1024, line: 820.0 / 1024, typo: 820.0 / 1024},
	{family: "新細明體", ascent: 820.0 / 1024, line: 820.0 / 1024, typo: 820.0 / 1024},
	{family: "traditional arabic", ascent: 2036.0 / 2048, line: 2036.0 / 3061, typo: 2036.0 / 3061},
	{family: "sakkal majalla", ascent: 1810.0 / 2048, line: 1810.0 / 2860, typo: 1395.0 / 2048},
	{family: "david", ascent: 1505.0 / 2048, line: 1505.0 / 2015, typo: 1505.0 / 2048},
}

// substitutes are the PostScript faces Windows draws in other ones, at their
// own metrics: Office prints them so, where a face like them, which a free
// font set has, spaces lines wider.
//
// # Corpus evidence
//
//   - govdocs/rtf 180/180466.rtf, 751/751265.rtf: Word sets lines of Times 12
//     points 13.8 points apart, as it does Times New Roman; Nimbus Roman,
//     which stands for Times in Gotenberg's image, sets them 14.4 apart.
//   - govdocs/rtf 372/372528.rtf: Word draws the underlines of Times 12
//     points where it draws those of Times New Roman.
//   - govdocs/rtf 388/388484.rtf: the Helvetica Word embeds has the ascent,
//     the descent and the average width of the Arial it embeds beside it.
var substitutes = [...][2]string{{"times", "times new roman"}, {"helvetica", "arial"}, {"courier", "courier new"}}

// Substitute returns the family Windows draws family in, "" for one it draws
// as it is or does not have.
func Substitute(family string) string {
	for _, s := range substitutes {
		if strings.EqualFold(s[0], family) {
			return s[1]
		}
	}
	return ""
}

// standIns are the families that stand in for a family Office prints with a
// face no free font set has a clone of: of the same class, the one whose
// letters are closest in width, so that lines break where Office breaks
// them. An Arabic family takes a face of its writing style, Naskh or
// Nastaliq, and a Hebrew one a face with or without serifs, as its own. A
// family with no entry in [faces] keeps its stand-in's line.
//
// # Corpus evidence
//
//   - litho, libreoffice, openxmlsdk, poi, govdocs (docx, xlsx, pptx): the
//     references embed these faces. On the letters of English text, weighed
//     by how often they occur, the regular and bold stand-ins are wider by:
//     Calibri than Corbel -0.8% and -3.1%, than Candara -3.2% and -1.8%,
//     than Tw Cen MT 2.4% and 0.0%, than Gill Sans MT 0.2% (its bold is
//     11% wider), than Franklin Gothic Book -3.2%, Franklin Gothic Medium
//     -5.1%, Eras Light -1.7% and Aptos Narrow 3.6% and 2.3%; Arial than
//     Segoe UI 0.3% and 1.0%, Aptos 3.1% and 5.5%, Arial Unicode MS 0.0% and
//     Microsoft Sans Serif 0.3%; Arial Narrow than Franklin Gothic Medium
//     Cond 0.4%; Cambria than Constantia -1.5% and -3.0%; Times New Roman
//     than Garamond 3.8% and 1.2%, Goudy Old Style 1.7% and 5.4%, Perpetua
//     11.1% and 0.5%; DejaVu Serif Condensed than Rockwell 0.1% and 3.8%;
//     Century Gothic than Poppins Light -2.2%; Noto Sans than Lucida Sans
//     Unicode -3.4%; DejaVu Sans Mono than Consolas 9.5%, every other
//     fixed-pitch face 9.1% or more; Calibri than Calibri Light 1.3% and
//     Aptos Display 1.2% and -2.1%, which Arial passes by 7.8% and 11.1%;
//     DejaVu Sans than Verdana 1.0% and 0.7%; P052, which Palatino Linotype takes,
//     than Book Antiqua 0.0% in its four styles.
//   - govdocs/docx: 216/216688.docx sets code in Consolas, whose lines are
//     1.17 em tall: DejaVu Sans Mono's are 1.16, Noto Sans Mono's 1.36.
//   - No reference embeds a bold face of the seven families marked one, not
//     one of the eight in Lucida Sans Unicode: Office thickens the regular
//     face and keeps its widths. The titles of the theme Concourse, bold
//     Lucida Sans Unicode, print so in govdocs/pptx 242/242658.pptx, openxmlsdk/pptx
//     O12_templates/BrainstrmSess_TP10167123.potx and poi/pptx
//     slideshow/ae.ac.uaeu.faculty_nafaachbili_GeomLec1.pptx.
//   - poi/docx: Word prints integration/stress010.docx and stress011.docx,
//     Arabic text in Traditional Arabic, on 118 and 27 pages; Noto Naskh
//     Arabic, about a third wider, sets them on 157 and 37, DejaVu Sans, more
//     than half wider and of a sans-serif design, on 180 and 42.
//   - pdfjs issue5874.pdf: the Jameel Noori Nastaleeq it embeds has a line of
//     1.69 em (win 2570 and 900 of 2048), on which the taller words of Noto
//     Nastaliq Urdu touch those of the line above: the stand-in keeps its own
//     line, 2.5 em.
//   - No reference embeds the Hebrew letters of David, Miriam or FrankRuehl.
//     On running Hebrew text, Noto Serif Hebrew is wider than David Libre by
//     0.5% and than Frank Ruhl Libre by 12.1%, and Noto Sans Hebrew than
//     Miriam Libre by 3.8%; DejaVu Sans by 6.1%, 18.4% and 5.8%.
var standIns = [...]struct {
	family, by string
	// one is true for a family of a single weight.
	one bool
}{
	{"corbel", "calibri", false},
	{"candara", "calibri", false},
	{"tw cen mt", "calibri", false},
	{"gill sans mt", "calibri", false},
	{"franklin gothic book", "calibri", true},
	{"franklin gothic medium", "calibri", true},
	{"eras light itc", "calibri", true},
	{"aptos narrow", "calibri", false},
	{"segoe ui", "arial", false},
	{"aptos", "arial", false},
	{"aptos display", "calibri", false},
	{"calibri light", "calibri", true},
	{"verdana", "dejavu sans", false},
	{"arial unicode ms", "arial", true},
	{"microsoft sans serif", "arial", true},
	{"franklin gothic medium cond", "arial narrow", true},
	{"book antiqua", "palatino linotype", false},
	{"constantia", "cambria", false},
	{"garamond", "times new roman", false},
	{"goudy old style", "times new roman", false},
	{"perpetua", "times new roman", false},
	{"rockwell", "dejavu serif condensed", false},
	{"poppins", "century gothic", false},
	{"lucida sans unicode", "noto sans", true},
	{"lucida sans", "noto sans", false},
	{"consolas", "dejavu sans mono", false},
	{"traditional arabic", "noto naskh arabic", false},
	{"simplified arabic", "noto naskh arabic", false},
	{"arabic typesetting", "noto naskh arabic", false},
	{"sakkal majalla", "noto naskh arabic", false},
	{"urdu typesetting", "noto nastaliq urdu", false},
	{"jameel noori nastaleeq", "noto nastaliq urdu", false},
	{"david", "noto serif hebrew", false},
	{"frankruehl", "noto serif hebrew", false},
	{"miriam", "noto sans hebrew", false},
}

// StandIn returns the family that stands in for family, one of Office's
// that no free face has the widths of, "" for a family without one.
// regular is true when Office's has a single weight, whose bold it
// thickens: the stand-in's regular face then stands for it in bold too.
func StandIn(family string) (by string, regular bool) {
	for _, s := range standIns {
		if strings.EqualFold(s.family, family) {
			return s.by, s.one
		}
	}
	return "", false
}

// faceOf returns the entry of family in [faces], nil for none.
func faceOf(family string) *face {
	family = cmp.Or(Substitute(family), family)
	for i := range faces {
		if strings.EqualFold(faces[i].family, family) {
			return &faces[i]
		}
	}
	return nil
}

// LineShares returns how the Microsoft face PowerPoint prints family with
// splits a line: line, the share of its ascent in its ascent plus descent
// as DirectWrite reads them, and typo, the share of its typographic
// ascender in its ascender plus descender. ok is false for a family whose
// line was not measured.
func LineShares(family string) (line, typo float64, ok bool) {
	if f := faceOf(family); f != nil && f.line > 0 {
		return f.line, f.typo, true
	}
	return 0, 0, false
}

// Ascent returns the ascent, in ems, of the Microsoft face PowerPoint
// prints family with, as DirectWrite reads it (see [LineShares]). ok is
// false for a family whose line was not measured.
func Ascent(family string) (em float64, ok bool) {
	if f := faceOf(family); f != nil && f.ascent > 0 {
		return f.ascent, true
	}
	return 0, false
}

// digits are the advances, in 2048ths of an em, the unit of these faces, of the
// widest digit and of the space of the regular faces others stand in for: what
// Excel counts the width of a column and an indent in.
//
// # Corpus evidence
//
//   - govdocs, libreoffice, litho, openxmlsdk, poi (docx, xlsx, pptx): the
//     advances of the faces the references embed. The digits are all alike but
//     in Candara, Constantia and Corbel, whose old style digits vary, the "1"
//     the narrowest.
//   - openxmlsdk/xlsx O12_templates/ExpenseBudget_TP10089940.xltx, Normal font
//     Franklin Gothic Book: Excel prints its table 1.157 times as wide as
//     Carlito's digits of 1038 units make it, 1201 over 1038.
//   - openxmlsdk/xlsx O12_templates/TrainingSchedule_TP10193844.xltx, Normal
//     font Corbel 10: Excel counts digits of 44 printer pixels, what 1074 units
//     make of an em of 83 pixels; 524 thousandths would make 43.
var digits = [...]struct {
	family       string
	digit, space float64
}{
	{"aptos", 1094, 416},
	{"aptos display", 1071, 395},
	{"aptos narrow", 1038, 383},
	{"arial unicode ms", 1139, 569},
	{"book antiqua", 1024, 512},
	{"calibri light", 1038, 463},
	{"candara", 1130, 444},
	{"consolas", 1126, 1126},
	{"constantia", 1119, 514},
	{"corbel", 1074, 410},
	{"eras light itc", 1098, 512},
	{"franklin gothic book", 1201, 512},
	{"garamond", 960, 512},
	{"gill sans mt", 1024, 569},
	{"goudy old style", 1024, 512},
	{"lucida sans unicode", 1295, 648},
	{"microsoft sans serif", 1139, 544},
	{"perpetua", 938, 461},
	{"rockwell", 1110, 512},
	{"segoe ui", 1104, 561},
	{"tw cen mt", 1130, 565},
	{"verdana", 1302, 720},
}

// StandInDigit returns the advances, in ems, of the widest digit and of the
// space of the regular face of family, one that another family stands in for
// ([StandIn]). ok is false for a family whose digits were not measured.
func StandInDigit(family string) (digit, space float64, ok bool) {
	for _, d := range digits {
		if strings.EqualFold(d.family, family) {
			return d.digit / 2048, d.space / 2048, true
		}
	}
	return 0, 0, false
}

// StandInLine returns the ascent and the descent, in ems, of the line Office
// sets text of family on, where family is one that another stands in for
// ([StandIn]), whose own line is another: the ascent and descent DirectWrite
// reads from Office's face (see [LineShares]). ok is false for a family no
// other stands in for, and for one whose stand-in keeps its own line.
//
// # Corpus evidence
//
//   - govdocs, poi, openxmlsdk, libreoffice (docx): the single spaced lines
//     of these faces lie as many ems apart in Word's prints as their ascent
//     and descent make: Candara 1.22, Consolas 1.17, Franklin Gothic Medium
//     1.14, Garamond Bold 1.125, Lucida Sans Unicode 1.535, Segoe UI 1.33,
//     Tw Cen MT 1.09, and at 1.15 lines Perpetua 1.32, Corbel 1.40.
func StandInLine(family string) (ascent, descent float64, ok bool) {
	if by, _ := StandIn(family); by == "" {
		return 0, 0, false
	}
	f := faceOf(family)
	if f == nil || f.line <= 0 {
		return 0, 0, false
	}
	return f.ascent, f.ascent/f.line - f.ascent, true
}

// Underline returns where Microsoft Office draws the single underline of
// text in family at size points, bold or not: the top of the line below
// the baseline and its thickness, in points, each rounded to grid points
// and at least one grid step thick. The application sets the grid: a
// quarter point for Word, 0.72 point for PowerPoint, a 600th of an inch
// for Excel. ok is false for a family whose underline was not measured,
// which keeps its face's own metrics, and for a size or grid that is not
// positive and finite.
func Underline(family string, bold bool, size, grid float64) (top, thick float64, ok bool) {
	if !(size > 0) || !(grid > 0) || math.IsInf(size, 0) || math.IsInf(grid, 0) {
		return 0, 0, false
	}
	f := faceOf(family)
	if f == nil || f.ulThick <= 0 {
		return 0, 0, false
	}
	t, k := f.ulTop, f.ulThick
	if bold {
		t, k = f.boldTop, f.boldThick
	}
	snap := func(v float64) float64 { return math.Round(v/grid) * grid }
	return snap(t * size), max(snap(k*size), grid), true
}

// Strike returns where Word draws the strikeout of text in family at size
// points, bold or not: the top of the line above the baseline and its
// thickness, in points, each rounded to grid points and at least one grid
// step thick. ok is false for a family whose strikeout was not measured,
// which keeps its face's own metrics, and for a size or grid that is not
// positive and finite.
func Strike(family string, bold bool, size, grid float64) (top, thick float64, ok bool) {
	if !(size > 0) || !(grid > 0) || math.IsInf(size, 0) || math.IsInf(grid, 0) {
		return 0, 0, false
	}
	f := faceOf(family)
	if f == nil || f.stThick <= 0 {
		return 0, 0, false
	}
	t, k := f.stTop, f.stThick
	if bold {
		t, k = f.boldStTop, f.boldStThick
	}
	snap := func(v float64) float64 { return math.Round(v/grid) * grid }
	return snap(t * size), max(snap(k*size), grid), true
}
