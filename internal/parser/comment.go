package parser

func (b *documentBuilder) handleComment(no int, c commentText) {
	d, ok := b.readDirective(no, c)
	if !ok {
		return
	}
	switch {
	case b.mock != nil:
		b.mock.declare(b, d)
	case !b.redeclared(d) && b.routeDirective(d) == directiveApplied:
		b.markDeclared(d)
	}
	b.flushOpenLines()
}

func (b *documentBuilder) handleBlockComment(ln line) bool {
	opening := !b.inBlock
	if opening && !ln.isBlockCommentStart() {
		return false
	}

	if opening {
		b.blockStartLine = ln.no
	}

	c, closed := ln.blockComment(opening)
	if c.text != "" {
		b.handleComment(ln.no, c)
	}
	b.appendLine(ln.raw)
	b.inBlock = !closed
	return true
}

func (b *documentBuilder) handleCommentLine(ln line) bool {
	c, ok := ln.comment()
	if !ok {
		return false
	}
	b.handleComment(ln.no, c)
	b.appendLine(ln.raw)
	return true
}
