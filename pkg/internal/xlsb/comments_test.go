package xlsb

import "testing"

// commentOf returns the record that begins a comment of author on a cell.
func commentOf(author, row, col uint32) []byte {
	return record(brtBeginComment, author, [4]uint32{row, row, col, col}, make([]byte, 16))
}

// TestComments reads the comments of a sheet ([MS-XLSB] 2.1.7.8).
func TestComments(t *testing.T) {
	t.Parallel()
	list := func(records ...[]byte) []byte {
		return slicesConcat(record(brtBeginCommentList), slicesConcat(records...), record(brtEndCommentList))
	}
	text := func(s string) []byte { return record(brtCommentText, uint8(0), s) }
	checkParts(t, brtBeginComments, brtEndComments, "comments", []partCase{
		{
			"authors and comments",
			[][]byte{
				record(brtBeginCommentAuthors), record(brtCommentAuthor, "Ann"), record(brtCommentAuthor, ""), record(brtEndCommentAuthors),
				list(commentOf(1, 2, 1), text("plain"), record(brtEndComment), commentOf(0, 0, 0), record(brtCommentText, uint8(1), "Ann:b", uint32(2), uint16(0), uint16(0), uint16(4), uint16(1)), record(brtEndComment)),
			},
			`<authors><author>Ann</author><author/></authors><commentList><comment ref="B3" authorId="1"><text><t>plain</t></text></comment>` +
				`<comment ref="A1" authorId="0"><text><r><t>Ann:</t></r><r><t>b</t></r></text></comment></commentList>`,
		},
		{"a comment without text", [][]byte{list(commentOf(0, 0, 0), record(brtEndComment))}, `<commentList><comment ref="A1" authorId="0"/></commentList>`},
		{"records out of their lists", [][]byte{record(brtCommentAuthor, "Ann"), commentOf(0, 0, 0), text("a"), record(brtEndComment), list(text("b"))}, `<commentList/>`},
	})
}
