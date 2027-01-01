// Package xlsb reads the parts of a binary Excel workbook ([MS-XLSB]), each a
// stream of records, into the element trees of their XML forms (ECMA-376
// Part 1, 18), so that the reader of .xlsx workbooks reads both. The package
// around the parts, its relationships, drawings, charts and theme are those
// of an .xlsx workbook, and never pass here.
//
// [Workbook.Reader] is what an [ooxml.Package] takes to read them.
//
// # The tree
//
// A tree is one a valid .xlsx could hold, in the order of its schema, and
// reads as the .xlsx Excel saves of the same workbook:
//
//   - It holds what the conversion of a spreadsheet reads. What the records
//     say besides, such as the panes and the selection of a view, the outline
//     of the rows, the criteria of a filter, whose rows are hidden, the
//     formulas of the columns of a table, which its cells hold, the formats
//     of a pivot table or the resolution of a printer, it leaves out. A field
//     a pivot cache computes has the formula 0, which says that there is one.
//   - A record always stores what Excel leaves out of an .xlsx when it is the
//     default, and the reader of a workbook tells a value that is absent from
//     one that says the default. The code that leaves one out says so.
//   - A formula is the text Excel would show, which is made from its tokens
//     (2.2.2): what it names by a number, a sheet, a name, a table or another
//     workbook, it has by its name. One this package has no text for, such as
//     one that calls an add-in or reads the table of another workbook, is a
//     formula without text: the cell keeps the result it stores, and the
//     reader of a workbook reports the rule of a conditional format it does
//     not apply and the sparkline it does not draw.
//   - What a newer Excel adds, an .xlsx holds in extensions and an .xlsb in
//     groups of future records (2.1.6): those of a sheet that hold
//     conditional formats and sparklines become the extensions of it, and the
//     formats such a rule finds by a number in the styles go into the rule.
//   - A string escapes, as an ST_Xstring does (22.9.2.19), the characters XML
//     does not hold.
//
// # Damaged parts
//
// A part whose last record is missing or cut, or whose record is longer than
// the part, is malformed (office.ErrMalformed), as XML left open is. An
// unknown record is passed over, and so is one that ends a group no record
// began: a newer Excel writes records this package does not know.
//
// A record too short for its fields says less than XML can: no reader of it
// knows which of them it holds. One that carries content, a cell, a string or
// a sheet, makes its part malformed, since a default in its place would lose
// that content without a word. One that carries properties makes an element
// without any, which stand at their defaults and keep the place that other
// records count, or none where XML has no such element: a run of columns or a
// page break says nothing without its place.
//
// The records of a pivot cache stand one after the other without their types,
// which the definition of the cache gives: without it they are malformed.
//
// # Safety
//
// A part is untrusted. It is read as it inflates, one record at a time, and a
// long record is charged to the memory budget as a long XML token is
// ([office.TokenReader]). The elements and strings of the tree are charged as
// those of XML ([ooxml.TreeCharge]), so no count a record states makes room
// for anything: only the bytes that arrive do. A formula names in a few bytes
// what takes many characters, so its text stops where the reader of a workbook
// takes no more (sheet.MaxFormulaLen). Nothing here recurses, but for the part
// of a table or of a link, which is read when a formula of another part first
// names it, and holds none that is read.
package xlsb
