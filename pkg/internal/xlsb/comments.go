package xlsb

// comments reads a record of the comments of a sheet ([MS-XLSB] 2.1.7.8;
// ECMA-376 Part 1, 18.7). The comments of a thread, and who wrote them, are of
// XML in both forms.
func (p *part) comments(typ recordType, f *fields) {
	switch typ {
	case brtBeginCommentAuthors:
		p.section("authors", brtEndCommentAuthors)
	case brtCommentAuthor: // [MS-XLSB] 2.4.340
		if name, _ := f.text(); p.in("authors") && p.holds(f, "the author of a comment") {
			p.begin("author", noEnd)
			p.text(name)
			p.end()
		}
	case brtBeginCommentList:
		p.section("commentList", brtEndCommentList)
	case brtBeginComment: // [MS-XLSB] 2.4.30
		author, cell := f.u32(), f.area()
		if p.in("commentList") && p.holds(f, "a comment") {
			p.begin("comment", brtEndComment)
			p.set("ref", cell)
			p.num("authorId", author)
		}
	case brtCommentText: // [MS-XLSB] 2.4.341
		if p.in("comment") {
			p.richString("text", f)
		}
	}
}
