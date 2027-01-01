package xlsx_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/xlsb"
)

// schemaRule is what an element of SpreadsheetML may hold of what the records
// of an .xlsb say (ECMA-376 Part 1, sml.xsd), and in which order. A child is a
// name, with "*" for any number of them and "!" for one there must be. An
// attribute is a name and what it holds, with "!" for one there must be. "a|b"
// is a choice. An element whose name stands for several things is named with the
// element that holds it.
type schemaRule struct {
	attrs, kids, text string
}

// kidsOfFont are the children of a font in the order Excel writes, which its
// reader wants: the schema gives none.
const kidsOfFont = "b i strike u vertAlign sz color "

var (
	colorRule = schemaRule{attrs: "auto:bool indexed:uint rgb:argb theme:uint tint:double"}
	sideRule  = schemaRule{attrs: "style:line", kids: "color"}
	flagRule  = schemaRule{attrs: "val:bool"}
	wordRule  = schemaRule{attrs: "val!:string"}
	textRule  = schemaRule{text: "string"}
	brkRule   = schemaRule{kids: "brk*"}
	partRule  = schemaRule{attrs: "id!:string"}
)

var schemaRules = map[string]schemaRule{
	"workbook":           {kids: "fileVersion workbookPr sheets! externalReferences definedNames calcPr pivotCaches"},
	"fileVersion":        {attrs: "lastEdited:string"},
	"workbookPr":         {attrs: "date1904:bool"},
	"sheets":             {kids: "sheet*!"},
	"sheet":              {attrs: "name!:name sheetId!:count id!:string state:visible|hidden|veryHidden"},
	"calcPr":             {attrs: "fullCalcOnLoad:bool"},
	"externalReferences": {kids: "externalReference*!"},
	"externalReference":  partRule,
	"definedNames":       {kids: "definedName*!"},
	"definedName":        {attrs: "name!:string localSheetId:uint", text: "string"},
	"externalLink":       {kids: "externalBook"},
	"externalBook":       {attrs: "id!:string", kids: "sheetNames definedNames"},
	"sheetNames":         {kids: "sheetName*!"},
	"sheetName":          {attrs: "val:string"},
	"table":              {attrs: "id!:count name:string displayName!:string ref!:range headerRowCount:uint totalsRowCount:uint", kids: "autoFilter tableColumns! tableStyleInfo"},
	"autoFilter":         {attrs: "ref!:range", kids: "filterColumn*"},
	"filterColumn":       {attrs: "colId!:uint"},
	"tableStyleInfo":     {attrs: "name:string showFirstColumn:bool showLastColumn:bool showRowStripes:bool showColumnStripes:bool"},
	"tableColumns":       {kids: "tableColumn*!"},
	"tableColumn":        {attrs: "id!:count name!:string"},
	"pivotCaches":        {kids: "pivotCache*!"},
	"pivotCache":         {attrs: "cacheId!:uint id!:string"},

	"sst": {kids: "si*"},
	"si":  {kids: "t r*"},
	"is":  {kids: "t r*"},
	"r":   {kids: "rPr t!"},
	"t":   textRule,
	"rPr": {kids: "b i strike u vertAlign sz color rFont scheme"},

	"comments":    {kids: "authors! commentList!"},
	"authors":     {kids: "author*"},
	"author":      textRule,
	"commentList": {kids: "comment*"},
	"comment":     {attrs: "ref!:cell authorId!:uint", kids: "text!"},
	"text":        {kids: "t r*"},

	"metadata":        {kids: "metadataTypes metadataStrings mdxMetadata futureMetadata* cellMetadata valueMetadata"},
	"metadataTypes":   {kids: "metadataType*!"},
	"metadataType":    {attrs: "name!:string minSupportedVersion!:uint"},
	"metadataStrings": {kids: "s*!"},
	"s":               {attrs: "v!:string"},
	"mdxMetadata":     {kids: "mdx*!"},
	"mdx":             {attrs: "n!:uint f!:m|v|s|c|r|p|k", kids: "t ms p k"},
	"mdx/t":           {attrs: "ct:string"},
	"ms":              {attrs: "ns!:uint"},
	"p":               {attrs: "n!:uint np!:uint"},
	"k":               {attrs: "n!:uint np!:uint p!:v|g|s|t|w|m"},
	"futureMetadata":  {attrs: "name!:string", kids: "bk*!"},
	"cellMetadata":    {kids: "bk*!"},
	"valueMetadata":   {kids: "bk*!"},
	"bk":              {kids: "rc*"},
	"rc":              {attrs: "t!:uint v!:uint"},

	"pivotTableDefinition": {attrs: "name!:string cacheId!:uint dataCaption!:string rowGrandTotals:bool colGrandTotals:bool showDrill:bool", kids: "location! pivotFields rowFields rowItems colFields colItems pageFields dataFields pivotTableStyleInfo"},
	"location":             {attrs: "ref!:range firstHeaderRow!:uint firstDataRow!:uint firstDataCol!:uint rowPageCount:uint colPageCount:uint"},
	"pivotFields":          {kids: "pivotField*!"},
	"pivotField":           {attrs: "compact:bool outline:bool subtotalTop:bool multipleItemSelectionAllowed:bool showAll:bool insertBlankRow:bool sortType:ascending|descending defaultSubtotal:bool sumSubtotal:bool countASubtotal:bool avgSubtotal:bool maxSubtotal:bool minSubtotal:bool productSubtotal:bool countSubtotal:bool stdDevSubtotal:bool stdDevPSubtotal:bool varSubtotal:bool varPSubtotal:bool", kids: "items"},
	"items":                {kids: "item*!"},
	"item":                 {attrs: "h:bool x:uint t:" + pivotKinds},
	"rowFields":            {kids: "field*!"},
	"colFields":            {kids: "field*!"},
	"field":                {attrs: "x!:signed"},
	"rowItems":             {kids: "i*!"},
	"colItems":             {kids: "i*!"},
	"rowItems/i":           {attrs: "r:uint t:" + pivotKinds, kids: "x*"},
	"colItems/i":           {attrs: "r:uint t:" + pivotKinds, kids: "x*"},
	"x":                    {attrs: "v:uint"},
	"pageFields":           {kids: "pageField*!"},
	"pageField":            {attrs: "fld!:uint item:uint"},
	"dataFields":           {kids: "dataField*!"},
	"dataField":            {attrs: "name:string fld!:uint subtotal:count|average|max|min|product|countNums|stdDev|stdDevp|var|varp showDataAs:difference|percent|percentDiff|runTotal|percentOfRow|percentOfCol|percentOfTotal|index"},
	"pivotTableStyleInfo":  {attrs: "name:string showRowHeaders:bool showColHeaders:bool showRowStripes:bool showColStripes:bool showLastColumn:bool"},

	"pivotCacheDefinition": {kids: "cacheSource! cacheFields!"},
	"cacheSource":          {attrs: "type!:worksheet|external|consolidation|scenario", kids: "worksheetSource"},
	"worksheetSource":      {attrs: "ref:range name:string sheet:string id:string"},
	"cacheFields":          {kids: "cacheField*"},
	"cacheField":           {attrs: "name!:string databaseField:bool formula:string", kids: "sharedItems fieldGroup"},
	"sharedItems":          {kids: cacheValues},
	"fieldGroup":           {attrs: "par:uint base:uint", kids: "rangePr discretePr"},
	"rangePr":              {},
	"discretePr":           {kids: "x*!"},
	"pivotCacheRecords":    {kids: "r*"},
	"pivotCacheRecords/r":  {kids: cacheValues},
	"m":                    {},
	"n":                    {attrs: "v!:double"},
	"e":                    {attrs: "v!:string"},
	"d":                    {attrs: "v!:dateTime"},
	"sharedItems/b":        {attrs: "v!:bool"},
	"r/b":                  {attrs: "v!:bool"},

	"styleSheet":        {kids: "numFmts fonts fills borders cellStyleXfs cellXfs cellStyles dxfs tableStyles colors"},
	"numFmts":           {kids: "numFmt*"}, // the schema wants one, and Excel opens a workbook without any
	"numFmt":            {attrs: "numFmtId!:uint formatCode!:string"},
	"fonts":             {attrs: "knownFonts:bool", kids: "font*!"},
	"font":              {kids: kidsOfFont + "name scheme"},
	"b":                 flagRule,
	"i":                 flagRule,
	"strike":            flagRule,
	"u":                 {attrs: "val:single|double|singleAccounting|doubleAccounting|none"},
	"vertAlign":         {attrs: "val!:baseline|superscript|subscript"},
	"sz":                {attrs: "val!:size"},
	"color":             colorRule,
	"name":              wordRule,
	"rFont":             wordRule,
	"scheme":            {attrs: "val!:none|major|minor"},
	"fills":             {kids: "fill*!"},
	"fill":              {kids: "patternFill gradientFill"},
	"patternFill":       {attrs: "patternType:none|solid|mediumGray|darkGray|lightGray|darkHorizontal|darkVertical|darkDown|darkUp|darkGrid|darkTrellis|lightHorizontal|lightVertical|lightDown|lightUp|lightGrid|lightTrellis|gray125|gray0625", kids: "fgColor bgColor"},
	"fgColor":           colorRule,
	"bgColor":           colorRule,
	"gradientFill":      {attrs: "type:linear|path degree:double left:part right:part top:part bottom:part", kids: "stop*"},
	"stop":              {attrs: "position!:part", kids: "color!"},
	"borders":           {kids: "border*!"},
	"border":            {attrs: "diagonalUp:bool diagonalDown:bool", kids: "left right top bottom diagonal vertical horizontal"},
	"left":              sideRule,
	"right":             sideRule,
	"top":               sideRule,
	"bottom":            sideRule,
	"diagonal":          sideRule,
	"vertical":          sideRule,
	"horizontal":        sideRule,
	"cellStyleXfs":      {kids: "xf*!"},
	"cellXfs":           {kids: "xf*!"},
	"xf":                {attrs: "numFmtId:uint fontId:uint fillId:uint borderId:uint xfId:uint", kids: "alignment protection"},
	"protection":        {attrs: "hidden:bool"},
	"alignment":         {attrs: "horizontal:general|left|center|right|fill|justify|centerContinuous|distributed vertical:top|center|bottom|justify|distributed textRotation:angle wrapText:bool indent:uint shrinkToFit:bool readingOrder:uint"},
	"cellStyles":        {kids: "cellStyle*!"},
	"cellStyle":         {attrs: "name:string xfId!:uint builtinId:uint"},
	"dxfs":              {kids: "dxf*"},
	"dxf":               {kids: "font numFmt fill border"},
	"tableStyles":       {kids: "tableStyle*"},
	"tableStyle":        {attrs: "name!:string pivot:bool table:bool", kids: "tableStyleElement*"},
	"tableStyleElement": {attrs: "type!:string size:count dxfId:uint"},
	"colors":            {kids: "indexedColors"},
	"indexedColors":     {kids: "rgbColor*!"},
	"rgbColor":          {attrs: "rgb:argb"},

	"worksheet":       {kids: "sheetPr sheetViews sheetFormatPr cols* sheetData! sheetProtection autoFilter mergeCells conditionalFormatting* hyperlinks printOptions pageMargins pageSetup headerFooter rowBreaks colBreaks drawing legacyDrawing legacyDrawingHF picture tableParts extLst"},
	"tableParts":      {kids: "tablePart*"},
	"tablePart":       partRule,
	"chartsheet":      {kids: "sheetPr sheetViews! pageMargins pageSetup headerFooter drawing! legacyDrawing legacyDrawingHF picture"},
	"sheetPr":         {kids: "pageSetUpPr"},
	"pageSetUpPr":     {attrs: "fitToPage:bool"},
	"sheetViews":      {kids: "sheetView*!"},
	"sheetView":       {attrs: "showFormulas:bool showZeros:bool rightToLeft:bool workbookViewId!:uint"},
	"sheetFormatPr":   {attrs: "baseColWidth:uint defaultColWidth:width defaultRowHeight!:height customHeight:bool zeroHeight:bool"},
	"cols":            {kids: "col*!"},
	"col":             {attrs: "min!:column max!:column width:width style:uint hidden:bool"},
	"sheetData":       {kids: "row*"},
	"row":             {attrs: "r:rowNumber s:uint customFormat:bool ht:height hidden:bool customHeight:bool thickTop:bool thickBot:bool", kids: "c*"},
	"c":               {attrs: "r:cell s:uint t:b|n|e|s|str|inlineStr cm:uint vm:uint", kids: "f v is"},
	"f":               {attrs: "t:array|dataTable|shared ref:range si:uint dt2D:bool dtr:bool del1:bool del2:bool r1:cell r2:cell", text: "string"},
	"v":               textRule,
	"mergeCells":      {kids: "mergeCell*!"},
	"mergeCell":       {attrs: "ref!:range"},
	"hyperlinks":      {kids: "hyperlink*!"},
	"hyperlink":       {attrs: "ref!:range id:string location:string"},
	"sheetProtection": {attrs: "sheet:bool"},
	"printOptions":    {attrs: "horizontalCentered:bool verticalCentered:bool headings:bool gridLines:bool"},
	"pageMargins":     {attrs: "left!:margin right!:margin top!:margin bottom!:margin header!:margin footer!:margin"},
	"pageSetup":       {attrs: "paperSize:uint scale:scale firstPageNumber:uint fitToWidth:uint fitToHeight:uint pageOrder:downThenOver|overThenDown orientation:default|portrait|landscape blackAndWhite:bool draft:bool cellComments:none|asDisplayed|atEnd useFirstPageNumber:bool errors:displayed|blank|dash|NA"},
	"headerFooter":    {attrs: "differentOddEven:bool differentFirst:bool scaleWithDoc:bool alignWithMargins:bool", kids: "oddHeader oddFooter evenHeader evenFooter firstHeader firstFooter"},
	"oddHeader":       textRule,
	"oddFooter":       textRule,
	"evenHeader":      textRule,
	"evenFooter":      textRule,
	"firstHeader":     textRule,
	"firstFooter":     textRule,
	"rowBreaks":       brkRule,
	"colBreaks":       brkRule,
	"brk":             {attrs: "id:uint man:bool"},
	"drawing":         partRule,
	"legacyDrawing":   partRule,
	"legacyDrawingHF": partRule,
	"picture":         partRule,

	"conditionalFormatting": {attrs: "sqref!:ranges", kids: "cfRule*!"},
	"cfRule":                {attrs: ruleAttrs + "priority!:count dxfId:uint", kids: "formula* colorScale dataBar iconSet extLst"},
	"formula":               textRule,
	"colorScale":            {kids: "cfvo*! color*!"},
	"dataBar":               {attrs: barAttrs, kids: "cfvo*! color!"},
	"iconSet":               {attrs: "iconSet:" + iconSets2007 + " showValue:bool reverse:bool", kids: "cfvo*!"},
	"cfvo":                  {attrs: "type!:num|percent|max|min|formula|percentile val:string gte:bool"},
	"extLst":                {kids: "ext*"},
	// An extension may hold anything: these are what this one does.
	"ext": {attrs: "uri!:guid", kids: "x14:conditionalFormattings x14:sparklineGroups x14:id"},

	// The elements of Excel 2010 ([MS-XLSX] 2.6).
	"x14:id":                     {text: "guid"},
	"x14:conditionalFormattings": {kids: "x14:conditionalFormatting*"},
	"x14:conditionalFormatting":  {kids: "x14:cfRule* xm:sqref"},
	"x14:cfRule":                 {attrs: ruleAttrs + "priority:count id:guid", kids: "xm:f* x14:colorScale x14:dataBar x14:iconSet x14:dxf"},
	"x14:colorScale":             {kids: "x14:cfvo*! x14:color*!"},
	"x14:dataBar": {
		attrs: barAttrs + " border:bool gradient:bool direction:context|leftToRight|rightToLeft negativeBarColorSameAsPositive:bool negativeBarBorderColorSameAsPositive:bool axisPosition:automatic|middle|none",
		kids:  "x14:cfvo*! x14:fillColor x14:borderColor x14:negativeFillColor x14:negativeBorderColor x14:axisColor",
	},
	"x14:iconSet": {attrs: "iconSet:" + iconSets2007 + "|3Stars|3Triangles|5Boxes|NoIcons showValue:bool reverse:bool custom:bool", kids: "x14:cfvo*! x14:cfIcon*"},
	"x14:cfIcon":  {attrs: "iconSet!:" + iconSets2007 + "|3Stars|3Triangles|5Boxes|NoIcons iconId!:uint"},
	"x14:cfvo":    {attrs: "type!:num|percent|max|min|formula|percentile|autoMin|autoMax gte:bool", kids: "xm:f"},
	"x14:dxf":     {kids: "font numFmt fill border"},
	"x14:color":   colorRule, "x14:fillColor": colorRule, "x14:borderColor": colorRule, "x14:negativeFillColor": colorRule,
	"x14:negativeBorderColor": colorRule, "x14:axisColor": colorRule,
	"x14:sparklineGroups": {kids: "x14:sparklineGroup*!"},
	"x14:sparklineGroup": {
		attrs: "manualMax:double manualMin:double lineWeight:points type:line|column|stacked dateAxis:bool displayEmptyCellsAs:span|gap|zero markers:bool high:bool low:bool first:bool last:bool negative:bool displayXAxis:bool displayHidden:bool minAxisType:individual|group|custom maxAxisType:individual|group|custom rightToLeft:bool",
		kids:  "x14:colorSeries x14:colorNegative x14:colorAxis x14:colorMarkers x14:colorFirst x14:colorLast x14:colorHigh x14:colorLow xm:f x14:sparklines!",
	},
	"x14:colorSeries": colorRule, "x14:colorNegative": colorRule, "x14:colorAxis": colorRule, "x14:colorMarkers": colorRule,
	"x14:colorFirst": colorRule, "x14:colorLast": colorRule, "x14:colorHigh": colorRule, "x14:colorLow": colorRule,
	"x14:sparklines": {kids: "x14:sparkline*!"},
	"x14:sparkline":  {kids: "xm:f xm:sqref!"},
	"xm:f":           textRule,
	"xm:sqref":       {text: "ranges"},
}

const (
	pivotKinds  = "default|sum|countA|avg|max|min|product|count|stdDev|stdDevP|var|varP|grand|blank"
	cacheValues = "m|n|b|e|s|d|x*"
	ruleAttrs   = "type!:expression|cellIs|colorScale|dataBar|iconSet|top10|uniqueValues|duplicateValues|containsText|notContainsText|beginsWith|endsWith|containsBlanks|notContainsBlanks|containsErrors|notContainsErrors|timePeriod|aboveAverage " +
		"stopIfTrue:bool aboveAverage:bool percent:bool bottom:bool operator:lessThan|lessThanOrEqual|equal|notEqual|greaterThanOrEqual|greaterThan|between|notBetween|containsText|notContains|beginsWith|endsWith " +
		"text:string timePeriod:today|yesterday|tomorrow|last7Days|thisMonth|lastMonth|nextMonth|thisWeek|lastWeek|nextWeek rank:uint stdDev:uint equalAverage:bool "
	barAttrs     = "minLength:percent maxLength:percent showValue:bool"
	iconSets2007 = "3Arrows|3ArrowsGray|3Flags|3TrafficLights1|3TrafficLights2|3Signs|3Symbols|3Symbols2|4Arrows|4ArrowsGray|4RedToBlack|4Rating|4TrafficLights|5Arrows|5ArrowsGray|5Rating|5Quarters"
)

// schemaPrefixes are the prefixes schemaRules names the elements of an
// extension by, and treeBytes writes them with.
var schemaPrefixes = map[string]string{ooxml.NSSpreadsheet: "", ooxml.NSX14: "x14:", ooxml.NSXM: "xm:"}

// between returns a check of a number from low to high.
func between(low, high float64) func(string) bool {
	return func(s string) bool {
		v, err := strconv.ParseFloat(s, 64)
		return err == nil && v >= low && v <= high && !strings.ContainsAny(s, "xXpP_iI")
	}
}

// schemaValues check what an attribute holds, by the word schemaRules has for
// it: its type in the schema, with the limits of Excel where they are closer.
var schemaValues = map[string]func(string) bool{
	"string": func(string) bool { return true },
	"name": func(s string) bool {
		return s != "" && utf8.RuneCountInString(s) <= 31 && !strings.ContainsAny(s, `\/?*[]:`)
	},
	"bool":      func(s string) bool { return s == "1" || s == "0" },
	"double":    between(-1e308, 1e308),
	"signed":    regexp.MustCompile(`^-?\d{1,10}$`).MatchString,
	"dateTime":  regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d$`).MatchString,
	"uint":      regexp.MustCompile(`^\d{1,10}$`).MatchString,
	"count":     regexp.MustCompile(`^[1-9]\d{0,9}$`).MatchString,
	"argb":      regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString,
	"line":      regexp.MustCompile(`^(thin|medium|dashed|dotted|thick|double|hair|mediumDashed|dashDot|mediumDashDot|dashDotDot|mediumDashDotDot|slantDashDot)$`).MatchString,
	"size":      between(1, 409.55),
	"part":      between(0, 1),
	"width":     between(0, 255.99609375),
	"height":    between(0, 409.5),
	"margin":    between(0, 49),
	"scale":     between(10, 400),
	"column":    between(1, 16384),
	"angle":     func(s string) bool { return s == "255" || between(0, 180)(s) },
	"rowNumber": between(1, 1048576),
	"cell":      regexp.MustCompile(`^[A-Z]{1,3}[1-9]\d{0,6}$`).MatchString,
	"percent":   between(0, 100),
	"points":    between(0, 1584),
	"guid":      regexp.MustCompile(`^\{[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}\}$`).MatchString,
	"ranges":    regexp.MustCompile(`^[A-Z]{1,3}[1-9]\d{0,6}(:[A-Z]{1,3}[1-9]\d{0,6})?( [A-Z]{1,3}[1-9]\d{0,6}(:[A-Z]{1,3}[1-9]\d{0,6})?)*$`).MatchString,
	"range":     regexp.MustCompile(`^[A-Z]{1,3}[1-9]\d{0,6}(:[A-Z]{1,3}[1-9]\d{0,6})?$`).MatchString,
}

// validTree returns what is not valid in the tree of a part where it stands,
// nil for nothing.
func validTree(e *ooxml.Element) error { return validElement("", e) }

// validElement is validTree of an element of the one named holder.
func validElement(holder string, e *ooxml.Element) error {
	prefixed := func(e *ooxml.Element) string {
		prefix, ok := schemaPrefixes[e.Space]
		if !ok {
			return ""
		}
		return prefix + e.Local
	}
	rule, ok := schemaRules[holder+"/"+prefixed(e)]
	if !ok {
		rule, ok = schemaRules[prefixed(e)]
	}
	if !ok {
		return fmt.Errorf("no element %s:%s", e.Space, e.Local)
	}
	attrs := map[string]string{}
	for a := range strings.FieldsSeq(rule.attrs) {
		name, holds, _ := strings.Cut(a, ":")
		attrs[name] = holds
	}
	seen := map[string]bool{}
	for _, a := range e.Attrs {
		name := a.Name.Local
		holds, ok := attrs[name]
		if !ok {
			holds, ok = attrs[name+"!"]
		}
		space := ""
		switch name {
		case "id":
			if !slices.Contains([]string{"brk", "table", "tableColumn", "cfRule"}, e.Local) {
				space = ooxml.NSR
			}
		case "knownFonts":
			space = ooxml.NSX14ac
		}
		check := schemaValues[holds]
		if check == nil {
			words := strings.Split(holds, "|")
			check = func(s string) bool { return slices.Contains(words, s) }
		}
		if !ok || seen[name] || a.Name.Space != space || !check(a.Value) || !xmlText(a.Value) {
			return fmt.Errorf("%s@%s is %q", e.Local, name, a.Value)
		}
		seen[name] = true
	}
	for name := range attrs {
		if need, ok := strings.CutSuffix(name, "!"); ok && !seen[need] {
			return fmt.Errorf("%s has no %s", e.Local, need)
		}
	}
	if e.Text != "" && (rule.text == "" || !schemaValues[rule.text](e.Text) || !xmlText(e.Text)) {
		return fmt.Errorf("%s holds %q", e.Local, e.Text)
	}
	kids := e.Children
	for k := range strings.FieldsSeq(rule.kids) {
		name := strings.TrimRight(k, "*!")
		choice := strings.Split(name, "|")
		n := 0
		for n < len(kids) && slices.Contains(choice, prefixed(kids[n])) {
			n++
		}
		if n == 0 && strings.Contains(k, "!") || n > 1 && !strings.Contains(k, "*") {
			return fmt.Errorf("%s has %d %s", e.Local, n, name)
		}
		kids = kids[n:]
	}
	if len(kids) > 0 {
		return fmt.Errorf("%s has %s out of its place", e.Local, kids[0].Local)
	}
	for _, k := range e.Children {
		if err := validElement(prefixed(e), k); err != nil {
			return fmt.Errorf("%s: %w", e.Local, err)
		}
	}
	return nil
}

// xmlText reports whether XML can hold s.
func xmlText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return r < ' ' && r != '\t' && r != '\n' || r == 0xFFFE || r == 0xFFFF
	})
}

const (
	typeMain  = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	typeExcel = "application/vnd.ms-excel."
)

// treeBytes writes the tree of a part.
func treeBytes(root *ooxml.Element) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	var write func(e *ooxml.Element, more string)
	write = func(e *ooxml.Element, more string) {
		name := schemaPrefixes[e.Space] + e.Local
		b.WriteString("<" + name + more)
		for _, a := range e.Attrs {
			prefix := map[string]string{ooxml.NSR: "r:", ooxml.NSX14ac: "x14ac:"}[a.Name.Space]
			b.WriteString(" " + prefix + a.Name.Local + `="`)
			_ = xml.EscapeText(&b, []byte(a.Value))
			b.WriteString(`"`)
		}
		if strings.TrimSpace(e.Text) != e.Text {
			b.WriteString(` xml:space="preserve"`)
		}
		b.WriteString(">")
		_ = xml.EscapeText(&b, []byte(e.Text))
		for _, k := range e.Children {
			write(k, "")
		}
		b.WriteString("</" + name + ">")
	}
	write(root, ` xmlns="`+ooxml.NSSpreadsheet+`" xmlns:r="`+ooxml.NSR+`" xmlns:x14="`+ooxml.NSX14+`" xmlns:xm="`+ooxml.NSXM+`" xmlns:x14ac="`+ooxml.NSX14ac+
		`" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="x14ac"`)
	return b.Bytes()
}

// keptBinary are the relationships to a part an .xlsx holds in bytes too, and
// its content type.
var keptBinary = map[string]string{
	"printerSettings": typeMain + "printerSettings", "vbaProject": "application/vnd.ms-office.vbaProject",
	"oleObject": "application/vnd.openxmlformats-officedocument.oleObject", "activeXControlBinary": "application/vnd.ms-office.activeX",
}

// deriveBook writes the workbook of files, an .xlsb, as an .xlsx whose parts
// are the trees its records make, and returns what it leaves out: the parts
// of records that make none. It fails on a tree no .xlsx may hold. With letter,
// a sheet that names no page setup gets one of Letter.
func deriveBook(files map[string][]byte, data []byte, letter bool) (map[string][]byte, []string, error) {
	ctx := context.Background()
	pkg, err := ooxml.Open(ctx, data)
	if err != nil {
		return nil, nil, err
	}
	reader := xlsb.NewWorkbook(pkg).Reader()
	pkg.ReadBinary(reader)

	// The workbook comes first, as the formulas name what it lists, then the
	// styles, as the runs of the strings name their fonts.
	names := slices.SortedFunc(maps.Keys(files), func(a, b string) int {
		first := func(s string) string {
			lower := strings.ToLower(s)
			return strconv.FormatBool(!strings.HasSuffix(lower, "workbook.bin")) + strconv.FormatBool(!strings.HasSuffix(lower, "styles.bin")) + s
		}
		return strings.Compare(first(a), first(b))
	})
	trees := map[string]*ooxml.Element{}
	for _, name := range names {
		if head := files[name]; len(head) < ooxml.BinaryHead || !reader.Begins(head) {
			continue
		}
		if trees[name], err = pkg.ParseXML(ctx, name, nil); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
	}

	out := map[string][]byte{}
	types := map[string]string{}
	dropped := map[string]bool{}
	xmlName := func(part string) string { return strings.TrimSuffix(part, path.Ext(part)) + ".xml" }
	find := func(target string) string {
		for name := range files {
			if strings.EqualFold(name, target) {
				return name
			}
		}
		return target
	}
	macros, metadata := false, false
	for name, rels := range files {
		if !strings.HasSuffix(name, ".rels") {
			continue
		}
		owner := path.Join(path.Dir(path.Dir(name)), strings.TrimSuffix(path.Base(name), ".rels"))
		root, err := parseNode(rels)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		root.kids = slices.DeleteFunc(root.kids, func(k *xmlNode) bool {
			typ, _ := k.get("Type")
			target, _ := k.get("Target")
			if mode, _ := k.get("TargetMode"); mode == "External" || k.name != "Relationship" {
				return false
			}
			kind, part := path.Base(typ), find(resolvePart(owner, target))
			tree := trees[part]
			metadata = metadata || kind == "sheetMetadata" && (tree != nil || !strings.HasSuffix(part, ".bin"))
			switch {
			case tree != nil:
				k.put("Target", "/"+xmlName(part))
				switch kind {
				case "officeDocument":
					types[part] = typeMain + "sheet.main+xml"
				case "xlMacrosheet":
					types[part] = typeExcel + "macrosheet+xml"
				case "xlIntlMacrosheet":
					types[part] = typeExcel + "intlmacrosheet+xml"
				default:
					types[part] = typeMain + kind + "+xml"
				}
			case keptBinary[kind] != "":
				types[part] = keptBinary[kind]
				macros = macros || kind == "vbaProject"
			case strings.HasSuffix(part, ".bin"):
				dropped[part] = true
				return true
			}
			return false
		})
		if owner := find(owner); trees[owner] != nil {
			name = relsName(xmlName(owner))
		}
		out[name] = root.bytes()
	}
	for name, body := range files {
		tree := trees[name]
		switch {
		case strings.HasSuffix(name, ".rels") || name == "[Content_Types].xml":
			continue
		case tree == nil:
			if !dropped[name] {
				out[name] = body
			}
			continue
		}
		if err := validTree(tree); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		out[xmlName(name)] = treeBytes(derivedTree(tree, types[name], metadata, letter))
	}
	if macros {
		for name := range types {
			types[name] = strings.Replace(types[name], typeMain+"sheet.main+xml", typeExcel+"sheet.macroEnabled.main+xml", 1)
		}
	}
	if out["[Content_Types].xml"], err = derivedTypes(files["[Content_Types].xml"], types, out, xmlName); err != nil {
		return nil, nil, err
	}
	return out, slices.Sorted(maps.Keys(dropped)), nil
}

// derivedTree returns tree without what names a part that is left out, the
// metadata of cells unless it is there, and with the page setup of Letter if it
// is one to have it.
func derivedTree(tree *ooxml.Element, contentType string, metadata, letter bool) *ooxml.Element {
	root := *tree
	root.Children = slices.Clone(tree.Children)
	if root.Local != "worksheet" && root.Local != "chartsheet" {
		return &root
	}
	var bare func(e *ooxml.Element)
	bare = func(e *ooxml.Element) {
		for _, k := range e.Children {
			k.Attrs = slices.DeleteFunc(k.Attrs, func(a xml.Attr) bool { return k.Local == "c" && (a.Name.Local == "cm" || a.Name.Local == "vm") })
			bare(k)
		}
	}
	if !metadata {
		bare(&root)
	}
	if letter && !slices.ContainsFunc(root.Children, func(k *ooxml.Element) bool { return k.Local == "pageSetup" }) {
		before, _, _ := strings.Cut(schemaRules[root.Local].kids, "pageSetup")
		at := slices.IndexFunc(root.Children, func(k *ooxml.Element) bool {
			return !slices.ContainsFunc(strings.Fields(before), func(s string) bool { return strings.TrimRight(s, "*!") == k.Local })
		})
		if at < 0 {
			at = len(root.Children)
		}
		setup := &ooxml.Element{Space: ooxml.NSSpreadsheet, Local: "pageSetup", Attrs: []xml.Attr{{Name: xml.Name{Local: "paperSize"}, Value: "1"}}}
		root.Children = slices.Insert(root.Children, at, setup)
	}
	if strings.Contains(contentType, "macrosheet") {
		root.Space, root.Local = ooxml.NSXM, "macrosheet"
	}
	return &root
}

// derivedTypes returns the content types of the parts of out, from those of
// the .xlsb and those the parts of types have now.
func derivedTypes(data []byte, types map[string]string, out map[string][]byte, xmlName func(string) string) ([]byte, error) {
	root, err := parseNode(data)
	if err != nil {
		return nil, err
	}
	if len(types) == 0 {
		return nil, errors.New("no part is of records")
	}
	root.kids = slices.DeleteFunc(root.kids, func(k *xmlNode) bool {
		if ext, _ := k.get("Extension"); strings.EqualFold(ext, "bin") {
			return true
		}
		part, _ := k.get("PartName")
		part = strings.TrimPrefix(part, "/")
		return k.name == "Override" && (out[part] == nil || strings.EqualFold(path.Ext(part), ".bin"))
	})
	for _, part := range slices.Sorted(maps.Keys(types)) {
		name := part
		if strings.HasSuffix(types[part], "+xml") {
			name = xmlName(part)
		}
		if out[name] == nil {
			continue
		}
		root.kids = append(root.kids, &xmlNode{space: root.space, prefix: root.prefix, name: "Override", attrs: []xmlAttr{
			{name: "PartName", value: "/" + name}, {name: "ContentType", value: types[part]},
		}})
	}
	return root.bytes(), nil
}
