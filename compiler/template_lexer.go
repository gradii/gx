package compiler

import "bytes"

// TemplateTokenKind classifies lexical tokens of the .gx header and template shell.
// `<style>` interiors are isolated as a single TokStyleBody (handed to StyleTokenizer),
// and Go expressions/types are isolated as coarse TokGoExpr / TokGoType islands.
type TemplateTokenKind uint8

const (
	TokEOF TemplateTokenKind = iota
	TokIllegal
	TokComment // `//...`, `/*...*/`, `<!--...-->`

	// Top-level & component signature header
	TokKwPackage   // `package`
	TokKwImport    // `import`
	TokKwComponent // `component`
	TokKwState     // `state` modifier before component `{`
	TokIdent       // identifier
	TokDot         // `.`
	TokLParen      // `(`
	TokRParen      // `)`
	TokLBracket    // `[`
	TokRBracket    // `]`
	TokLBrace      // `{`
	TokRBrace      // `}`
	TokComma       // `,`
	TokSemi        // `;`
	TokColon       // `:`
	TokAssign      // `=`
	TokColonAssign // `:=`
	TokString      // `"..."` or `` `...` ``
	TokBlockParam  // Angular-style `,` / `;` separated parameter chunk in `component(...)` or `@for(...)`

	// `<style>...</style>` boundary
	TokStyleOpen  // `<style>`
	TokStyleBody  // raw `<style>` interior span (lexed independently by TokenizeStyle)
	TokStyleClose // `</style>`

	// Template markup (`<Tag ...>` / `</Tag>`)
	TokTagOpen      // `<`
	TokTagCloseOpen // `</`
	TokTagName      // `VBox`, `tkit.TCard`, `:Header`
	TokTagEnd       // `>`
	TokTagSelfClose // `/>`
	TokAttrName     // `gap`, `model:Value`, `@Click`, `@tween:value`, `@transition:fade`, `let:r`
	TokAttrBare     // unquoted attribute value (`6`, `0.5`, `true`, `150ms`, `h`)

	// Control-flow directives
	TokDirIf      // `@if`
	TokDirShow    // `@show`
	TokDirElseIf  // `@else if`
	TokDirElse    // `@else`
	TokDirFor     // `@for`
	TokDirEmpty   // `@empty`
	TokDirSwitch  // `@switch`
	TokDirCase    // `@case`
	TokDirDefault // `@default`
	TokDirKey     // `@key`
	TokDirLet     // `@let`
	TokDirUnknown // unknown or incomplete `@...` directive in template body

	// Embedded Go islands
	TokGoExpr // `{...}` attribute expression, directive condition, or `@let` initializer
	TokGoType // `[T any]` / `<Tag[Item]>` type args or `@let x Type = ...` explicit type
)

// TemplateToken is one lexical token of the .gx declaration & template grammar.
type TemplateToken struct {
	Kind  TemplateTokenKind
	Flags TokenFlags
	Span  Span
}

type tplLexMode uint8

const (
	tplModeTop tplLexMode = iota
	tplModeCompHeader
	tplModeTemplate
	tplModeTag
)

type templateLexer struct {
	src              []byte
	i                int
	mode             tplLexMode
	braceDepth       int
	compSawName      bool
	topAfterPackage  bool
	topInImport      bool
	topImportGrouped bool
	pendingFlags     TokenFlags
	toks             []TemplateToken
}

// TokenizeTemplate lexes a .gx source buffer into a flat slice of TemplateTokens.
// It is infallible (never panics or aborts on half-typed buffers) and does NOT
// lex `<style>` interiors or Go expression operator internals.
func TokenizeTemplate(src []byte) []TemplateToken {
	l := templateLexer{
		src:  src,
		mode: tplModeTop,
		toks: make([]TemplateToken, 0, len(src)/6+8),
	}
	l.run()
	l.toks = append(l.toks, TemplateToken{
		Kind:  TokEOF,
		Flags: l.pendingFlags,
		Span:  Span{Start: len(src), End: len(src)},
	})
	return l.toks
}

func (l *templateLexer) emit(kind TemplateTokenKind, extraFlags TokenFlags, start, end int) {
	l.toks = append(l.toks, TemplateToken{
		Kind:  kind,
		Flags: l.pendingFlags | extraFlags,
		Span:  Span{Start: start, End: end},
	})
	if kind != TokComment {
		l.pendingFlags = 0
	}
}

func (l *templateLexer) skipWSAndEmitComments() {
	n := len(l.src)
	for l.i < n {
		ch := l.src[l.i]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			l.i++
			continue
		}
		if ch == '\n' {
			l.pendingFlags |= TokenFlagNewlineBefore
			l.i++
			continue
		}
		if ch == '/' && l.i+1 < n && l.src[l.i+1] == '/' {
			end := scanLineCommentBytes(l.src, l.i, n)
			l.emit(TokComment, 0, l.i, end)
			l.i = end
			continue
		}
		if ch == '/' && l.i+1 < n && l.src[l.i+1] == '*' {
			end, ok := scanBlockCommentBytes(l.src, l.i, n)
			var fl TokenFlags
			if !ok {
				fl = TokenFlagUnterminated
			}
			l.emit(TokComment, fl, l.i, end)
			if bytes.IndexByte(l.src[l.i:end], '\n') >= 0 {
				l.pendingFlags |= TokenFlagNewlineBefore
			}
			l.i = end
			continue
		}
		if ch == '<' && l.i+3 < n && l.src[l.i+1] == '!' && l.src[l.i+2] == '-' && l.src[l.i+3] == '-' {
			end, ok := scanHTMLCommentBytes(l.src, l.i, n)
			var fl TokenFlags
			if !ok {
				fl = TokenFlagUnterminated
			}
			l.emit(TokComment, fl, l.i, end)
			if bytes.IndexByte(l.src[l.i:end], '\n') >= 0 {
				l.pendingFlags |= TokenFlagNewlineBefore
			}
			l.i = end
			continue
		}
		break
	}
}

func (l *templateLexer) hasKeywordAt(pos int, kw string) bool {
	end := pos + len(kw)
	if end > len(l.src) || string(l.src[pos:end]) != kw {
		return false
	}
	return end == len(l.src) || !isIdentChar(l.src[end])
}

func (l *templateLexer) isCol1ComponentAt(pos int) bool {
	if (pos > 0 && l.src[pos-1] != '\n') || !l.hasKeywordAt(pos, "component") {
		return false
	}
	after := pos + len("component")
	if after < len(l.src) {
		c := l.src[after]
		if c != ' ' && c != '\t' && c != '(' && c != '\r' && c != '\n' {
			return false
		}
	}
	return true
}

func (l *templateLexer) run() {
	for {
		l.skipWSAndEmitComments()
		if l.i >= len(l.src) {
			return
		}
		switch l.mode {
		case tplModeTop:
			l.stepTop()
		case tplModeCompHeader:
			l.stepCompHeader()
		case tplModeTemplate:
			l.stepTemplate()
		case tplModeTag:
			l.stepTag()
		}
	}
}

func (l *templateLexer) stepTop() {
	ch := l.src[l.i]

	// In `package <name>`, `<name>` on the same line is always a package identifier (even `package component`).
	if l.topAfterPackage {
		l.topAfterPackage = false
		if l.pendingFlags&TokenFlagNewlineBefore == 0 && isIdentStartByte(ch) {
			start := l.i
			for l.i < len(l.src) && isIdentChar(l.src[l.i]) {
				l.i++
			}
			l.emit(TokIdent, 0, start, l.i)
			return
		}
	}

	// In `import <alias> "path"` or `import ( <alias> "path" )`, an identifier followed by a
	// quoted import path is an import alias (even `import component "fmt"`).
	if l.topInImport {
		if !l.topImportGrouped && l.pendingFlags&TokenFlagNewlineBefore != 0 && ch != '(' {
			// Ungrouped `import` cannot continue across a newline unless `(` opens a block.
			l.topInImport = false
		} else if isIdentStartByte(ch) && l.isFollowedByQuotedStringOnLine(l.scanIdentEnd(l.i)) {
			start := l.i
			l.i = l.scanIdentEnd(l.i)
			l.emit(TokIdent, 0, start, l.i)
			return
		} else if l.topImportGrouped && l.pendingFlags&TokenFlagNewlineBefore != 0 && l.isCol1ComponentAt(l.i) {
			// Unclosed `import (` block hit a column-1 `component` declaration.
			l.topInImport = false
			l.topImportGrouped = false
		}
	}

	switch {
	case l.hasKeywordAt(l.i, "package"):
		l.emit(TokKwPackage, 0, l.i, l.i+len("package"))
		l.i += len("package")
		l.topAfterPackage = true
		l.topInImport = false
		l.topImportGrouped = false
	case l.hasKeywordAt(l.i, "import"):
		l.emit(TokKwImport, 0, l.i, l.i+len("import"))
		l.i += len("import")
		l.topInImport = true
		l.topImportGrouped = false
	case !l.topInImport && l.hasKeywordAt(l.i, "component"):
		l.emit(TokKwComponent, 0, l.i, l.i+len("component"))
		l.i += len("component")
		l.mode = tplModeCompHeader
		l.compSawName = false
	case l.topInImport && !l.topImportGrouped && l.pendingFlags&TokenFlagNewlineBefore != 0 && l.isCol1ComponentAt(l.i):
		l.topInImport = false
		l.emit(TokKwComponent, 0, l.i, l.i+len("component"))
		l.i += len("component")
		l.mode = tplModeCompHeader
		l.compSawName = false
	case ch == '(':
		if l.topInImport {
			l.topImportGrouped = true
		}
		l.emit(TokLParen, 0, l.i, l.i+1)
		l.i++
	case ch == ')':
		l.topInImport = false
		l.topImportGrouped = false
		l.emit(TokRParen, 0, l.i, l.i+1)
		l.i++
	case ch == '.':
		l.emit(TokDot, 0, l.i, l.i+1)
		l.i++
	case ch == '"' || ch == '`':
		end, ok := scanQuotedBytes(l.src, l.i, len(l.src), false)
		var fl TokenFlags
		if !ok {
			fl = TokenFlagUnterminated
		}
		l.emit(TokString, fl, l.i, end)
		if !l.topImportGrouped {
			l.topInImport = false
		}
		l.i = end
	case isIdentStartByte(ch):
		start := l.i
		l.i = l.scanIdentEnd(l.i)
		l.emit(TokIdent, 0, start, l.i)
	default:
		l.emit(TokIllegal, 0, l.i, l.i+1)
		l.i++
	}
}

func (l *templateLexer) scanIdentEnd(pos int) int {
	for pos < len(l.src) && isIdentChar(l.src[pos]) {
		pos++
	}
	return pos
}

func (l *templateLexer) isFollowedByQuotedStringOnLine(pos int) bool {
	n := len(l.src)
	for pos < n {
		ch := l.src[pos]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			pos++
			continue
		}
		if ch == '/' && pos+1 < n && l.src[pos+1] == '*' {
			end, ok := scanBlockCommentBytes(l.src, pos, n)
			if ok && bytes.IndexByte(l.src[pos+2:end-2], '\n') < 0 {
				pos = end
				continue
			}
		}
		return ch == '"' || ch == '`'
	}
	return false
}

func (l *templateLexer) stepCompHeader() {
	ch := l.src[l.i]
	switch {
	case l.hasKeywordAt(l.i, "component") && l.pendingFlags&TokenFlagNewlineBefore != 0:
		// Previous component header forgot `{` before the next component declaration.
		l.emit(TokKwComponent, 0, l.i, l.i+len("component"))
		l.i += len("component")
		l.compSawName = false

	case ch == '{':
		l.emit(TokLBrace, 0, l.i, l.i+1)
		l.i++
		l.mode = tplModeTemplate
		l.braceDepth = 1

	case ch == '(' && !l.compSawName:
		// Receiver `(u *UserCard[T])`
		l.scanParenChunks(0)

	case ch == '(' && l.compSawName:
		// Parameter list `(in Title: string = "x", slot Children)`
		l.scanParenChunks(',')

	case ch == '[':
		l.scanBracketType()

	case l.compSawName && l.hasKeywordAt(l.i, "state"):
		l.emit(TokKwState, 0, l.i, l.i+len("state"))
		l.i += len("state")

	case isIdentStartByte(ch):
		start := l.i
		for l.i < len(l.src) && isIdentChar(l.src[l.i]) {
			l.i++
		}
		l.emit(TokIdent, 0, start, l.i)
		l.compSawName = true

	default:
		l.emit(TokIllegal, 0, l.i, l.i+1)
		l.i++
	}
}

func (l *templateLexer) stepTemplate() {
	// Fault recovery: a top-level `component` keyword inside an unclosed component body
	// begins the next component declaration cleanly.
	if l.pendingFlags&TokenFlagNewlineBefore != 0 && l.isCol1ComponentAt(l.i) {
		l.braceDepth = 0
		l.emit(TokKwComponent, 0, l.i, l.i+len("component"))
		l.i += len("component")
		l.mode = tplModeCompHeader
		l.compSawName = false
		return
	}

	ch := l.src[l.i]
	switch {
	case ch == '}':
		l.emit(TokRBrace, 0, l.i, l.i+1)
		l.i++
		if l.braceDepth > 0 {
			l.braceDepth--
		}
		if l.braceDepth == 0 {
			l.mode = tplModeTop
		}

	case ch == '{':
		l.emit(TokLBrace, 0, l.i, l.i+1)
		l.i++
		l.braceDepth++

	case ch == ':':
		l.emit(TokColon, 0, l.i, l.i+1)
		l.i++

	case l.matchStyleOpenTag():
		return

	case ch == '<' && l.i+1 < len(l.src) && l.src[l.i+1] == '/':
		l.scanClosingTag()

	case ch == '<':
		l.scanOpeningTagStart()

	case ch == '@':
		l.scanDirective()

	case isIdentStartByte(ch):
		start := l.i
		for l.i < len(l.src) && isIdentChar(l.src[l.i]) {
			l.i++
		}
		l.emit(TokIdent, 0, start, l.i)

	default:
		l.emit(TokIllegal, 0, l.i, l.i+1)
		l.i++
	}
}

// matchStyleOpenTag checks for `<style>` at l.i; if matched, emits TokStyleOpen,
// TokStyleBody (isolated for StyleTokenizer), and TokStyleClose.
func (l *templateLexer) matchStyleOpenTag() bool {
	const prefix = "<style"
	if l.i+len(prefix) >= len(l.src) || string(l.src[l.i:l.i+len(prefix)]) != prefix {
		return false
	}
	j := l.i + len(prefix)
	for j < len(l.src) && (l.src[j] == ' ' || l.src[j] == '\t' || l.src[j] == '\r' || l.src[j] == '\n') {
		j++
	}
	if j >= len(l.src) || l.src[j] != '>' {
		return false
	}
	openEnd := j + 1
	l.emit(TokStyleOpen, 0, l.i, openEnd)
	l.i = openEnd

	// Bound `<style>` scanning before any subsequent column-1 `component` declaration
	// so an unclosed `<style>` in Component A never steals Component B's `</style>`.
	compLimit := l.findNextCol1ComponentSafe(l.i)
	bodyEnd, closeEnd, found := scanStyleClosingTagBytes(l.src, l.i, compLimit)
	if !found {
		stop := l.scanUnclosedStyleStop(l.i, compLimit)
		l.emit(TokStyleBody, TokenFlagUnterminated, l.i, stop)
		if bytes.IndexByte(l.src[l.i:stop], '\n') >= 0 || (stop > 0 && stop <= len(l.src) && l.src[stop-1] == '\n') {
			l.pendingFlags |= TokenFlagNewlineBefore
		}
		l.i = stop
		return true
	}
	l.emit(TokStyleBody, 0, l.i, bodyEnd)
	l.emit(TokStyleClose, 0, bodyEnd, closeEnd)
	if bytes.IndexByte(l.src[l.i:closeEnd], '\n') >= 0 {
		l.pendingFlags |= TokenFlagNewlineBefore
	}
	l.i = closeEnd
	return true
}

// findNextCol1ComponentSafe locates the next column-1 `component` declaration
// (backing up across any attached `//` doc comments), ignoring occurrences inside
// strings or comments.
func (l *templateLexer) findNextCol1ComponentSafe(from int) int {
	n := len(l.src)
	var lineStarts []int
	for i := from; i < n; {
		ch := l.src[i]
		if ch == '"' || ch == '`' {
			i, _ = scanQuotedBytes(l.src, i, n, false)
			continue
		}
		if ch == '/' && i+1 < n {
			if l.src[i+1] == '/' {
				i = scanLineCommentBytes(l.src, i, n)
				continue
			}
			if l.src[i+1] == '*' {
				i, _ = scanBlockCommentBytes(l.src, i, n)
				continue
			}
		}
		if ch == '\n' {
			ls := i + 1
			if ls < n && l.isCol1ComponentAt(ls) && !l.isFollowedByQuotedStringOnLine(ls+len("component")) {
				// Back up over contiguous `//` doc comment lines attached to this component.
				stop := ls
				for k := len(lineStarts) - 1; k >= 0; k-- {
					prev := lineStarts[k]
					p := prev
					for p < stop && (l.src[p] == ' ' || l.src[p] == '\t') {
						p++
					}
					if p+1 < stop && l.src[p] == '/' && l.src[p+1] == '/' {
						stop = prev
					} else {
						break
					}
				}
				return stop
			}
			lineStarts = append(lineStarts, ls)
		}
		i++
	}
	return n
}

// scanUnclosedStyleStop finds the earliest recovery stop inside `[from, compLimit)`
// for an unclosed `<style>` block: an unmatched `}` at style brace depth 0 (closing
// the enclosing component), a template markup line (`<Tag` or `@directive`), or compLimit.
func (l *templateLexer) scanUnclosedStyleStop(from, compLimit int) int {
	depth := 0
	for i := from; i < compLimit; {
		ch := l.src[i]
		if ch == '"' || ch == '`' {
			i, _ = scanQuotedBytes(l.src, i, compLimit, false)
			continue
		}
		if ch == '/' && i+1 < compLimit {
			if l.src[i+1] == '/' {
				i = scanLineCommentBytes(l.src, i, compLimit)
				continue
			}
			if l.src[i+1] == '*' {
				i, _ = scanBlockCommentBytes(l.src, i, compLimit)
				continue
			}
		}
		switch ch {
		case '{':
			depth++
		case '}':
			if depth == 0 {
				return i
			}
			depth--
		case '<':
			if i+1 < compLimit && (l.src[i+1] == ':' || isIdentStartByte(l.src[i+1])) {
				return i
			}
		case '\n':
			if depth == 0 && l.isDirectiveOnLine(i+1, compLimit) {
				return i + 1
			}
		}
		i++
	}
	return compLimit
}

func (l *templateLexer) isDirectiveOnLine(pos, limit int) bool {
	for pos < limit && (l.src[pos] == ' ' || l.src[pos] == '\t' || l.src[pos] == '\r') {
		pos++
	}
	return pos < limit && l.isDirectiveAt(pos)
}

func (l *templateLexer) scanClosingTag() {
	l.emit(TokTagCloseOpen, 0, l.i, l.i+2)
	l.i += 2

	start := l.i
	if l.i < len(l.src) && l.src[l.i] == ':' {
		l.i++
	}
	for l.i < len(l.src) && (isIdentChar(l.src[l.i]) || l.src[l.i] == '.') {
		l.i++
	}
	if l.i > start {
		l.emit(TokTagName, 0, start, l.i)
	}
	// Allow horizontal/vertical whitespace before `>`, but stop on `<`, `}`, or newline-markup
	// so a half-typed `</HB\n</VBox>` never swallows `</VBox>`.
	k := l.i
	for k < len(l.src) && (l.src[k] == ' ' || l.src[k] == '\t' || l.src[k] == '\r') {
		k++
	}
	if k < len(l.src) && l.src[k] == '>' {
		l.i = k
		l.emit(TokTagEnd, 0, l.i, l.i+1)
		l.i++
		return
	}
	// Also tolerate multiline whitespace right before `>` when no `<` / `}` / `@` intervenes.
	m := k
	for m < len(l.src) && (l.src[m] == ' ' || l.src[m] == '\t' || l.src[m] == '\r' || l.src[m] == '\n') {
		m++
	}
	if m < len(l.src) && l.src[m] == '>' {
		if bytes.IndexByte(l.src[l.i:m], '\n') >= 0 {
			l.pendingFlags |= TokenFlagNewlineBefore
		}
		l.i = m
		l.emit(TokTagEnd, 0, l.i, l.i+1)
		l.i++
	}
}

func (l *templateLexer) scanOpeningTagStart() {
	l.emit(TokTagOpen, 0, l.i, l.i+1)
	l.i++

	start := l.i
	if l.i < len(l.src) && l.src[l.i] == ':' {
		l.i++
	}
	for l.i < len(l.src) && (isIdentChar(l.src[l.i]) || l.src[l.i] == '.') {
		l.i++
	}
	if l.i == start {
		// Bare `<` with no tag name: stay in ModeTemplate so next line recovers immediately.
		return
	}
	l.emit(TokTagName, 0, start, l.i)

	// Optional generic instantiation `<Grid[Item]` immediately attached to tag name.
	if l.i < len(l.src) && l.src[l.i] == '[' {
		l.scanBracketType()
	}
	l.mode = tplModeTag
}

func (l *templateLexer) stepTag() {
	ch := l.src[l.i]

	// Recovery exit from an unterminated start tag (`<tkit.\n</VBox>`, `<Button @\n}`, etc.)
	if ch == '<' || ch == '}' ||
		(l.pendingFlags&TokenFlagNewlineBefore != 0 && (l.isDirectiveAt(l.i) || l.isCol1ComponentAt(l.i))) {
		l.mode = tplModeTemplate
		return
	}

	if ch == '/' && l.i+1 < len(l.src) && l.src[l.i+1] == '>' {
		l.emit(TokTagSelfClose, 0, l.i, l.i+2)
		l.i += 2
		l.mode = tplModeTemplate
		return
	}
	if ch == '>' {
		l.emit(TokTagEnd, 0, l.i, l.i+1)
		l.i++
		l.mode = tplModeTemplate
		return
	}

	// Attribute name (`@Click`, `@tween:value`, `@transition:fade`, `model:Text`, `class:active`, `raw:X`, `let:r`, `gap`)
	attrStart := l.i
	if ch == '@' {
		l.i++
	}
	for l.i < len(l.src) && (isIdentChar(l.src[l.i]) || l.src[l.i] == ':' || l.src[l.i] == '-') {
		l.i++
	}
	if l.i == attrStart {
		// Unexpected stray character inside start tag
		l.emit(TokIllegal, 0, l.i, l.i+1)
		l.i++
		return
	}
	l.emit(TokAttrName, 0, attrStart, l.i)

	// Check for `= <attrValue>`
	l.skipWSAndEmitComments()
	if l.i >= len(l.src) || l.src[l.i] != '=' {
		return
	}
	l.emit(TokAssign, 0, l.i, l.i+1)
	l.i++

	l.skipWSAndEmitComments()
	if l.i >= len(l.src) {
		return
	}
	vch := l.src[l.i]
	switch {
	case vch == '{':
		l.scanAttrBraceExpr()
	case vch == '"' || vch == '`':
		end, ok := scanQuotedBytes(l.src, l.i, len(l.src), false)
		var fl TokenFlags
		if !ok {
			fl = TokenFlagUnterminated
		}
		l.emit(TokString, fl, l.i, end)
		if bytes.IndexByte(l.src[l.i:end], '\n') >= 0 {
			l.pendingFlags |= TokenFlagNewlineBefore
		}
		l.i = end
	case vch == '>' || vch == '<' || vch == '}' || (vch == '/' && l.i+1 < len(l.src) && l.src[l.i+1] == '>'):
		// Missing attribute value right before tag close (`<Button class=>`)
		return
	default:
		vStart := l.i
		for l.i < len(l.src) {
			c := l.src[l.i]
			if isASCIISpace(c) || c == '>' || c == '<' || c == '}' ||
				(c == '/' && l.i+1 < len(l.src) && l.src[l.i+1] == '>') {
				break
			}
			l.i++
		}
		if l.i > vStart {
			l.emit(TokAttrBare, 0, vStart, l.i)
		}
	}
}

// scanAttrBraceExpr scans `{ ... }` as a single TokGoExpr (Span includes outer `{` and `}`
// when closed, or stops at an unambiguous markup recovery boundary with TokenFlagUnterminated).
func (l *templateLexer) scanAttrBraceExpr() {
	start := l.i
	l.i++ // consume '{'
	depth := 1
	n := len(l.src)

	for l.i < n {
		ch := l.src[l.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			end, _ := scanQuotedBytes(l.src, l.i, n, false)
			l.i = end
			continue
		}
		if ch == '/' && l.i+1 < n {
			if l.src[l.i+1] == '/' {
				l.i = scanLineCommentBytes(l.src, l.i, n)
				continue
			}
			if l.src[l.i+1] == '*' {
				l.i, _ = scanBlockCommentBytes(l.src, l.i, n)
				continue
			}
			// `/>` is never a valid Go operator sequence outside strings/comments:
			// an unclosed `attr={ u. />` hit the tag's self-closing `/>`.
			if l.src[l.i+1] == '>' {
				l.emit(TokGoExpr, TokenFlagUnterminated, start, l.i)
				return
			}
		}
		switch ch {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				l.i++
				l.emit(TokGoExpr, 0, start, l.i)
				if bytes.IndexByte(l.src[start:l.i], '\n') >= 0 {
					l.pendingFlags |= TokenFlagNewlineBefore
				}
				return
			}
		case '\n':
			if l.startsRecoveryMarkupLine(l.i + 1) {
				l.emit(TokGoExpr, TokenFlagUnterminated, start, l.i)
				return
			}
		}
		l.i++
	}
	l.emit(TokGoExpr, TokenFlagUnterminated, start, l.i)
}

func (l *templateLexer) scanDirective() {
	start := l.i
	l.i++ // '@'
	kwStart := l.i
	for l.i < len(l.src) && isIdentChar(l.src[l.i]) {
		l.i++
	}
	kw := string(l.src[kwStart:l.i])

	switch kw {
	case "if":
		l.emit(TokDirIf, 0, start, l.i)
		l.scanConditionUntilBrace(false)
	case "show":
		l.emit(TokDirShow, 0, start, l.i)
		l.scanConditionUntilBrace(false)
	case "else":
		// Check for `@else if` across horizontal whitespace on the same line (or multiline WS)
		k := l.i
		for k < len(l.src) && (l.src[k] == ' ' || l.src[k] == '\t') {
			k++
		}
		if l.hasKeywordAt(k, "if") {
			l.i = k + 2
			l.emit(TokDirElseIf, 0, start, l.i)
			l.scanConditionUntilBrace(false)
			return
		}
		l.emit(TokDirElse, 0, start, l.i)
	case "switch":
		l.emit(TokDirSwitch, 0, start, l.i)
		l.scanConditionUntilBrace(false)
	case "key":
		l.emit(TokDirKey, 0, start, l.i)
		l.scanConditionUntilBrace(false)
	case "case":
		l.emit(TokDirCase, 0, start, l.i)
		l.scanConditionUntilBrace(true)
	case "default":
		l.emit(TokDirDefault, 0, start, l.i)
	case "empty":
		l.emit(TokDirEmpty, 0, start, l.i)
	case "for":
		l.emit(TokDirFor, 0, start, l.i)
		l.skipWSAndEmitComments()
		if l.i < len(l.src) && l.src[l.i] == '(' {
			l.scanParenChunks(';')
		}
	case "let":
		l.emit(TokDirLet, 0, start, l.i)
		l.scanLetTail()
	default:
		l.emit(TokDirUnknown, 0, start, l.i)
	}
}

// scanConditionUntilBrace scans a directive condition/expression up to top-level `{`
// (or `:` when allowColon is true) without consuming `{` or `:`, emitting TokGoExpr.
func (l *templateLexer) scanConditionUntilBrace(allowColon bool) {
	l.skipWSAndEmitComments()
	start := l.i
	dParen, dBrack := 0, 0
	n := len(l.src)

	for l.i < n {
		ch := l.src[l.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			l.i, _ = scanQuotedBytes(l.src, l.i, n, false)
			continue
		}
		if ch == '/' && l.i+1 < n {
			if l.src[l.i+1] == '/' {
				l.i = scanLineCommentBytes(l.src, l.i, n)
				continue
			}
			if l.src[l.i+1] == '*' {
				l.i, _ = scanBlockCommentBytes(l.src, l.i, n)
				continue
			}
		}
		switch ch {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			if dParen == 0 && dBrack == 0 {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoExpr, 0, trimmed.Start, trimmed.End)
				return
			}
		case ':':
			if allowColon && dParen == 0 && dBrack == 0 {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoExpr, 0, trimmed.Start, trimmed.End)
				return
			}
		case '}':
			if dParen == 0 && dBrack == 0 {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoExpr, TokenFlagUnterminated, trimmed.Start, trimmed.End)
				return
			}
		case '\n':
			if l.startsRecoveryMarkupLine(l.i + 1) {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoExpr, TokenFlagUnterminated, trimmed.Start, trimmed.End)
				return
			}
		}
		l.i++
	}
	trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
	l.emit(TokGoExpr, TokenFlagUnterminated, trimmed.Start, trimmed.End)
}

// scanParenChunks scans `(...)`, splitting top-level chunks by sep (when sep != 0)
// into Angular-style TokBlockParam tokens so a half-typed clause never corrupts siblings.
func (l *templateLexer) scanParenChunks(sep byte) {
	l.emit(TokLParen, 0, l.i, l.i+1)
	l.i++
	chunkStart := l.i
	dParen, dBrack, dBrace := 0, 0, 0
	n := len(l.src)

	emitChunk := func(end int, extra TokenFlags) {
		trimmed := Span{Start: chunkStart, End: end}.TrimSpace(l.src)
		if !trimmed.IsEmpty() || extra&TokenFlagUnterminated != 0 {
			l.emit(TokBlockParam, extra, trimmed.Start, trimmed.End)
		}
	}

	for l.i < n {
		ch := l.src[l.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			end, ok := scanQuotedBytes(l.src, l.i, n, false)
			l.i = end
			if !ok && l.i < n && l.src[l.i] == '\n' && l.startsRecoveryMarkupLine(l.i+1) {
				emitChunk(l.i, TokenFlagUnterminated)
				return
			}
			continue
		}
		if ch == '/' && l.i+1 < n {
			if l.src[l.i+1] == '/' {
				l.i = scanLineCommentBytes(l.src, l.i, n)
				continue
			}
			if l.src[l.i+1] == '*' {
				l.i, _ = scanBlockCommentBytes(l.src, l.i, n)
				continue
			}
		}
		if dParen == 0 && dBrack == 0 && dBrace == 0 {
			if ch == ')' {
				emitChunk(l.i, 0)
				if bytes.IndexByte(l.src[chunkStart:l.i], '\n') >= 0 {
					l.pendingFlags |= TokenFlagNewlineBefore
				}
				l.emit(TokRParen, 0, l.i, l.i+1)
				l.i++
				return
			}
			if sep != 0 && ch == sep {
				emitChunk(l.i, 0)
				if sep == ';' {
					l.emit(TokSemi, 0, l.i, l.i+1)
				} else if sep == ',' {
					l.emit(TokComma, 0, l.i, l.i+1)
				}
				l.i++
				chunkStart = l.i
				continue
			}
		}
		switch ch {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			dBrace++
		case '}':
			if dBrace > 0 {
				dBrace--
			} else if dParen == 0 && dBrack == 0 {
				// Unclosed `(` hit enclosing block's closing `}`
				emitChunk(l.i, TokenFlagUnterminated)
				return
			}
		case '\n':
			if l.startsRecoveryMarkupLine(l.i + 1) {
				emitChunk(l.i, TokenFlagUnterminated)
				return
			}
		}
		l.i++
	}
	emitChunk(l.i, TokenFlagUnterminated)
}

// scanBracketType scans `[T any, K comparable]` or `<Grid[Item]>` as TokLBracket + TokGoType + TokRBracket.
func (l *templateLexer) scanBracketType() {
	l.emit(TokLBracket, 0, l.i, l.i+1)
	l.i++
	start := l.i
	depth := 1
	n := len(l.src)
	for l.i < n {
		ch := l.src[l.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			l.i, _ = scanQuotedBytes(l.src, l.i, n, false)
			continue
		}
		if ch == '/' && l.i+1 < n {
			if l.src[l.i+1] == '/' {
				l.i = scanLineCommentBytes(l.src, l.i, n)
				continue
			}
			if l.src[l.i+1] == '*' {
				l.i, _ = scanBlockCommentBytes(l.src, l.i, n)
				continue
			}
		}
		switch ch {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoType, 0, trimmed.Start, trimmed.End)
				l.emit(TokRBracket, 0, l.i, l.i+1)
				l.i++
				return
			}
		case '\n':
			if l.startsRecoveryMarkupLine(l.i + 1) {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoType, TokenFlagUnterminated, trimmed.Start, trimmed.End)
				return
			}
		}
		l.i++
	}
	trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
	l.emit(TokGoType, TokenFlagUnterminated, trimmed.Start, trimmed.End)
}

// scanLetTail lexes `<name> [[:] <GoType>] = <GoExpr> [;]` right after `@let`.
func (l *templateLexer) scanLetTail() {
	n := len(l.src)
	// Skip horizontal spaces/tabs and inline comments before variable name; stop if newline hits markup.
	l.skipHorizontalWSAndInlineComments()
	if l.i >= n || l.src[l.i] == '\n' {
		return
	}
	if isIdentChar(l.src[l.i]) {
		ns := l.i
		for l.i < n && isIdentChar(l.src[l.i]) {
			l.i++
		}
		l.emit(TokIdent, 0, ns, l.i)
	} else {
		return
	}

	l.skipHorizontalWSAndInlineComments()
	if l.i >= n || l.src[l.i] == '\n' || l.src[l.i] == ';' || l.src[l.i] == '}' {
		return
	}
	if l.i+1 < n && l.src[l.i] == ':' && l.src[l.i+1] == '=' {
		l.emit(TokColonAssign, 0, l.i, l.i+2)
		l.i += 2
		l.scanLetRHSExpr()
		return
	}
	if l.i+1 < n && l.src[l.i] == '=' && l.src[l.i+1] == '=' {
		return
	}

	// Optional explicit type annotation `[:] Type` before `=`
	if l.src[l.i] != '=' {
		if l.src[l.i] == ':' {
			l.emit(TokColon, 0, l.i, l.i+1)
			l.i++
			l.skipHorizontalWSAndInlineComments()
		}
		typeStart := l.i
		dParen, dBrack, dBrace := 0, 0, 0
		for l.i < n {
			ch := l.src[l.i]
			if ch == '"' || ch == '\'' || ch == '`' {
				l.i, _ = scanQuotedBytes(l.src, l.i, n, false)
				continue
			}
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				if l.i+1 < n && ch == ':' && l.src[l.i+1] == '=' {
					trimmed := Span{Start: typeStart, End: l.i}.TrimSpace(l.src)
					if !trimmed.IsEmpty() {
						l.emit(TokGoType, 0, trimmed.Start, trimmed.End)
					}
					l.emit(TokColonAssign, 0, l.i, l.i+2)
					l.i += 2
					l.scanLetRHSExpr()
					return
				}
				if ch == '=' {
					if l.i+1 < n && l.src[l.i+1] == '=' {
						break
					}
					trimmed := Span{Start: typeStart, End: l.i}.TrimSpace(l.src)
					if !trimmed.IsEmpty() {
						l.emit(TokGoType, 0, trimmed.Start, trimmed.End)
					}
					break
				}
				if ch == '\n' || ch == ';' || (ch == '<' && !(l.i+1 < n && l.src[l.i+1] == '-')) {
					trimmed := Span{Start: typeStart, End: l.i}.TrimSpace(l.src)
					if !trimmed.IsEmpty() {
						l.emit(TokGoType, 0, trimmed.Start, trimmed.End)
					}
					return
				}
			}
			switch ch {
			case '(':
				dParen++
			case ')':
				if dParen > 0 {
					dParen--
				}
			case '[':
				dBrack++
			case ']':
				if dBrack > 0 {
					dBrack--
				}
			case '{':
				dBrace++
			case '}':
				if dBrace == 0 {
					trimmed := Span{Start: typeStart, End: l.i}.TrimSpace(l.src)
					if !trimmed.IsEmpty() {
						l.emit(TokGoType, 0, trimmed.Start, trimmed.End)
					}
					return
				}
				dBrace--
			}
			l.i++
		}
	}

	if l.i >= n || l.src[l.i] != '=' || (l.i+1 < n && l.src[l.i+1] == '=') {
		return
	}
	l.emit(TokAssign, 0, l.i, l.i+1)
	l.i++
	l.scanLetRHSExpr()
}

func (l *templateLexer) scanLetRHSExpr() {
	// Skip horizontal spaces/tabs and inline comments first; only cross '\n' if the
	// following line is a multiline Go expression (NOT a `<Tag` / `@directive` / `component` line).
	l.skipHorizontalWSAndInlineComments()
	if l.i < len(l.src) && l.src[l.i] == '\n' && l.startsRecoveryMarkupLine(l.i+1) {
		l.emit(TokGoExpr, 0, l.i, l.i)
		return
	}
	l.skipWSAndEmitComments()
	start := l.i
	n := len(l.src)
	dParen, dBrack, dBrace := 0, 0, 0
	var lastSig, prevSig byte

	for l.i < n {
		ch := l.src[l.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			endQuote := ch
			l.i, _ = scanQuotedBytes(l.src, l.i, n, false)
			prevSig = lastSig
			lastSig = endQuote
			continue
		}
		if ch == '/' && l.i+1 < n {
			if l.src[l.i+1] == '/' {
				l.i = scanLineCommentBytes(l.src, l.i, n)
				continue
			}
			if l.src[l.i+1] == '*' {
				l.i, _ = scanBlockCommentBytes(l.src, l.i, n)
				continue
			}
		}

		if dParen == 0 && dBrack == 0 && dBrace == 0 {
			if ch == ';' {
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoExpr, 0, trimmed.Start, trimmed.End)
				l.emit(TokSemi, 0, l.i, l.i+1)
				l.i++
				return
			}
			if ch == '}' {
				// Closing `}` of an enclosing single-line control-flow block (do NOT consume).
				trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
				l.emit(TokGoExpr, 0, trimmed.Start, trimmed.End)
				return
			}
			if ch == '\n' {
				isIncDec := (lastSig == '+' && prevSig == '+') || (lastSig == '-' && prevSig == '-')
				if (lastSig != 0 && (isIncDec || !isGoLineContinuationByte(lastSig))) || l.startsRecoveryMarkupLine(l.i+1) {
					trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
					l.emit(TokGoExpr, 0, trimmed.Start, trimmed.End)
					return
				}
			}
		} else if ch == '\n' && l.startsRecoveryMarkupLine(l.i+1) {
			trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
			l.emit(TokGoExpr, TokenFlagUnterminated, trimmed.Start, trimmed.End)
			return
		}

		switch ch {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			dBrace++
		case '}':
			if dBrace > 0 {
				dBrace--
			}
		}
		if !isASCIISpace(ch) {
			prevSig = lastSig
			lastSig = ch
		}
		l.i++
	}

	trimmed := Span{Start: start, End: l.i}.TrimSpace(l.src)
	var fl TokenFlags
	if dParen != 0 || dBrack != 0 || dBrace != 0 {
		fl = TokenFlagUnterminated
	}
	l.emit(TokGoExpr, fl, trimmed.Start, trimmed.End)
}

func (l *templateLexer) skipHorizontalWSAndInlineComments() {
	n := len(l.src)
	for l.i < n {
		ch := l.src[l.i]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			l.i++
			continue
		}
		if ch == '/' && l.i+1 < n && l.src[l.i+1] == '*' {
			end, ok := scanBlockCommentBytes(l.src, l.i, n)
			if ok && bytes.IndexByte(l.src[l.i+2:end-2], '\n') < 0 {
				l.emit(TokComment, 0, l.i, end)
				l.i = end
				continue
			}
		}
		break
	}
}

func (l *templateLexer) startsRecoveryMarkupLine(i int) bool {
	if i < len(l.src) && l.isCol1ComponentAt(i) {
		return true
	}
	for i < len(l.src) && (l.src[i] == ' ' || l.src[i] == '\t' || l.src[i] == '\r') {
		i++
	}
	if i >= len(l.src) {
		return false
	}
	if l.src[i] == '<' && i+1 < len(l.src) {
		c := l.src[i+1]
		return c == '/' || c == ':' || isIdentStartByte(c)
	}
	return l.isDirectiveAt(i)
}

func (l *templateLexer) isDirectiveAt(i int) bool {
	if i >= len(l.src) || l.src[i] != '@' {
		return false
	}
	for _, kw := range [...]string{"@if", "@show", "@else", "@for", "@empty", "@switch", "@case", "@default", "@key", "@let"} {
		if l.hasKeywordAt(i, kw) {
			return true
		}
	}
	return false
}

func isIdentStartByte(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_'
}

func isGoLineContinuationByte(ch byte) bool {
	switch ch {
	case ',', '.', '+', '-', '*', '/', '%', '&', '|', '^', '=', '!', '<', '>', ':':
		return true
	default:
		return false
	}
}
