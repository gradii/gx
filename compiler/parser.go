package compiler

import (
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// Parse parses a .gx source string strictly into a FileAST, returning the first
// syntax error formatted as `<filename>:<line>: <msg>`.
//
// Internally it orchestrates two decoupled pipelines:
//  1. TemplateTokenizer -> TemplateParser (file header, component signature, markup, directives)
//  2. StyleTokenizer    -> StyleParser    (each component's top-level `<style>` blocks)
func Parse(filename, src string) (*FileAST, error) {
	ast, diags := parseAndAssemble(filename, []byte(src))
	if len(diags) > 0 {
		d := diags[0]
		return nil, fmt.Errorf("%s:%d: %s", filename, d.Pos.Line, d.Message)
	}
	return ast, nil
}

func parseAndAssemble(filename string, src []byte) (*FileAST, []ParseDiagnostic) {
	li := NewLineIndex(src)
	tp := &templateParser{
		filename: filename,
		src:      src,
		li:       li,
		toks:     TokenizeTemplate(src),
	}
	fileAST := tp.parseFile()
	diags := tp.diags

	// Independently lex & parse each component's top-level `<style>` blocks.
	for ci := range fileAST.Components {
		comp := &fileAST.Components[ci]
		for _, sb := range comp.StyleBlocks {
			rules, sDiags := ParseStyleRecover(filename, src, sb.BodySpan, li)
			comp.Styles = append(comp.Styles, rules...)
			diags = append(diags, sDiags...)
		}
	}

	if len(diags) > 1 {
		sort.SliceStable(diags, func(i, j int) bool {
			return diags[i].Pos.Offset < diags[j].Pos.Offset
		})
		// Deduplicate identical (Line, Message) pairs on the same line.
		dedup := diags[:0]
		seen := make(map[string]bool, len(diags))
		for _, d := range diags {
			k := strconv.Itoa(d.Pos.Line) + "\x00" + d.Message
			if !seen[k] {
				seen[k] = true
				dedup = append(dedup, d)
			}
		}
		diags = dedup
	}
	return fileAST, diags
}

type templateParser struct {
	filename string
	src      []byte
	li       *LineIndex
	toks     []TemplateToken
	pos      int
	openTags []string
	diags    []ParseDiagnostic
}

func (p *templateParser) addDiag(sp Span, msg string) {
	start, end := sp.Start, sp.End
	if end <= start {
		pos := p.li.PosAt(start)
		ls := p.li.NonWSLineSpan(p.src, pos.Line)
		if ls.End > ls.Start {
			start, end = ls.Start, ls.End
		}
	}
	p.diags = append(p.diags, ParseDiagnostic{
		Pos:     p.li.PosAt(start),
		EndPos:  p.li.PosAt(end),
		Message: msg,
	})
}

func (p *templateParser) rawPeek() TemplateToken {
	if p.pos >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.pos]
}

func (p *templateParser) skipComments() {
	for p.pos < len(p.toks)-1 && p.toks[p.pos].Kind == TokComment {
		c := p.toks[p.pos]
		if c.Flags&TokenFlagUnterminated != 0 {
			p.addDiag(c.Span, "unterminated comment")
		}
		p.pos++
	}
}

func (p *templateParser) peek() TemplateToken {
	p.skipComments()
	return p.rawPeek()
}

func (p *templateParser) next() TemplateToken {
	tok := p.peek()
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return tok
}

// skipTopLevelCollectingDoc skips comments before a top-level declaration and
// returns contiguous `//` doc comment lines immediately attached (no blank line)
// to a following `component` keyword.
func (p *templateParser) skipTopLevelCollectingDoc() []string {
	var doc []string
	lastCommentLine := 0
	for p.pos < len(p.toks)-1 && p.toks[p.pos].Kind == TokComment {
		c := p.toks[p.pos]
		p.pos++
		if c.Flags&TokenFlagUnterminated != 0 {
			p.addDiag(c.Span, "unterminated comment")
		}
		raw := c.Span.Slice(p.src)
		if len(raw) >= 2 && raw[0] == '/' && raw[1] == '/' {
			ln, _ := p.li.LineCol(c.Span.Start)
			if lastCommentLine > 0 && ln > lastCommentLine+1 {
				doc = nil
			}
			lineText := strings.TrimRight(string(raw), "\r \t")
			doc = append(doc, lineText)
			lastCommentLine = ln
		} else {
			doc = nil
			lastCommentLine = 0
		}
	}
	nextTok := p.rawPeek()
	if len(doc) > 0 {
		nextLine, _ := p.li.LineCol(nextTok.Span.Start)
		if nextLine > lastCommentLine+1 {
			doc = nil
		}
	}
	return doc
}

// recoverLeadingDocBeforeCurrent collects contiguous `//` doc comments immediately
// preceding p.toks[p.pos] when p.peek() inside an unclosed previous component
// already advanced past those TokComment tokens.
func (p *templateParser) recoverLeadingDocBeforeCurrent() []string {
	if p.pos <= 0 || p.pos >= len(p.toks) {
		return nil
	}
	expectLine, _ := p.li.LineCol(p.toks[p.pos].Span.Start)
	var rev []string
	for k := p.pos - 1; k >= 0 && p.toks[k].Kind == TokComment; k-- {
		raw := p.toks[k].Span.Slice(p.src)
		if len(raw) < 2 || raw[0] != '/' || raw[1] != '/' {
			break
		}
		ln, _ := p.li.LineCol(p.toks[k].Span.Start)
		if ln+1 != expectLine {
			break
		}
		rev = append(rev, strings.TrimRight(string(raw), "\r \t"))
		expectLine = ln
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev
}

func (p *templateParser) snippetAt(off int) string {
	if off < 0 {
		off = 0
	}
	if off > len(p.src) {
		off = len(p.src)
	}
	rem := string(p.src[off:])
	if len(rem) > 32 {
		rem = rem[:32]
	}
	return rem
}

func (p *templateParser) hasOpenAncestorTag(tag string) bool {
	for i := len(p.openTags) - 1; i >= 0; i-- {
		if p.openTags[i] == tag {
			return true
		}
	}
	return false
}

func (p *templateParser) parseFile() *FileAST {
	file := &FileAST{Filename: p.filename}
	p.skipComments()
	tok := p.peek()
	if tok.Kind != TokKwPackage {
		p.addDiag(tok.Span, "expected `package <name>`")
		// Recover: scan ahead to `import` or `component` if package clause is missing/corrupt.
		for p.peek().Kind != TokEOF && p.peek().Kind != TokKwPackage && p.peek().Kind != TokKwImport && p.peek().Kind != TokKwComponent {
			p.next()
		}
		if p.peek().Kind == TokKwPackage {
			p.parsePackageClause(file)
		}
	} else {
		p.parsePackageClause(file)
	}

	for {
		doc := p.skipTopLevelCollectingDoc()
		tok := p.rawPeek()
		if tok.Kind == TokEOF {
			break
		}
		switch tok.Kind {
		case TokKwImport:
			p.next()
			file.Imports = append(file.Imports, p.parseImports()...)
		case TokKwComponent:
			if len(doc) == 0 {
				doc = p.recoverLeadingDocBeforeCurrent()
			}
			kw := p.next()
			file.Components = append(file.Components, p.parseComponent(kw, doc))
		default:
			bad := p.next()
			p.addDiag(bad.Span, fmt.Sprintf("unexpected token near %q", p.snippetAt(bad.Span.Start)))
		}
	}
	return file
}

func (p *templateParser) parsePackageClause(file *FileAST) {
	kw := p.next() // `package`
	if p.peek().Kind != TokIdent {
		p.addDiag(kw.Span, "empty package name")
		return
	}
	id := p.next()
	file.Package = string(id.Span.Slice(p.src))
	file.PackageSpan = id.Span
}

func (p *templateParser) parseImports() []ImportDecl {
	if p.peek().Kind == TokLParen {
		openParen := p.next()
		var list []ImportDecl
		for {
			tok := p.peek()
			if tok.Kind == TokEOF || tok.Kind == TokKwComponent || tok.Kind == TokKwImport || tok.Kind == TokKwPackage {
				p.addDiag(openParen.Span, "unclosed import block")
				return list
			}
			if tok.Kind == TokRParen {
				p.next()
				return list
			}
			if imp, ok := p.parseSingleImport(); ok {
				list = append(list, imp)
			}
		}
	}
	if imp, ok := p.parseSingleImport(); ok {
		return []ImportDecl{imp}
	}
	return nil
}

func (p *templateParser) parseSingleImport() (ImportDecl, bool) {
	tok := p.peek()
	startOff := tok.Span.Start
	ln, _ := p.li.LineCol(startOff)
	var alias string
	var aliasSpan Span

	if tok.Kind == TokDot {
		alias = "."
		aliasSpan = p.next().Span
	} else if tok.Kind == TokIdent {
		id := p.next()
		alias = string(id.Span.Slice(p.src))
		aliasSpan = id.Span
	}

	strTok := p.peek()
	if strTok.Kind != TokString {
		errSpan := strTok.Span
		if alias != "" {
			errSpan = aliasSpan
		}
		p.addDiag(errSpan, "expected quoted import path")
		// Synchronize past the offending token unless it's a top-level boundary.
		if strTok.Kind != TokRParen && strTok.Kind != TokKwComponent && strTok.Kind != TokKwImport && strTok.Kind != TokEOF {
			p.next()
		}
		return ImportDecl{}, false
	}
	p.next()
	raw := string(strTok.Span.Slice(p.src))
	if strTok.Flags&TokenFlagUnterminated != 0 {
		if strings.HasPrefix(raw, "`") {
			p.addDiag(strTok.Span, "unterminated raw string literal")
		} else {
			p.addDiag(strTok.Span, "unterminated string literal")
		}
		return ImportDecl{}, false
	}
	lit, err := strconv.Unquote(raw)
	if err != nil {
		p.addDiag(strTok.Span, "invalid import string literal")
		return ImportDecl{}, false
	}
	return ImportDecl{
		Alias:     alias,
		Path:      lit,
		Line:      ln,
		AliasSpan: aliasSpan,
		PathSpan:  strTok.Span,
		Span:      Span{Start: startOff, End: strTok.Span.End},
	}, true
}

func (p *templateParser) parseComponent(kwTok TemplateToken, doc []string) ComponentDecl {
	compLine, _ := p.li.LineCol(kwTok.Span.Start)
	comp := ComponentDecl{
		Comments:    doc,
		Receiver:    "_c",
		Line:        compLine,
		KeywordSpan: kwTok.Span,
		Span:        kwTok.Span,
	}

	// Optional receiver `(u *UserCard[T])`
	if p.peek().Kind == TokLParen {
		lp := p.next()
		recvEnd := lp.Span.End
		if p.peek().Kind == TokBlockParam {
			chunk := p.next()
			recvEnd = chunk.Span.End
			clean := stripCommentsInSpan(p.src, chunk.Span)
			if fields := strings.Fields(clean); len(fields) >= 1 {
				comp.Receiver = fields[0]
			}
		}
		if p.peek().Kind == TokRParen {
			rp := p.next()
			recvEnd = rp.Span.End
		} else {
			p.addDiag(lp.Span, "unclosed '('")
		}
		comp.ReceiverSpan = Span{Start: lp.Span.Start, End: recvEnd}
	}

	// Component name
	if p.peek().Kind != TokIdent {
		p.addDiag(kwTok.Span, "expected component name")
		for p.peek().Kind != TokEOF && p.peek().Kind != TokKwComponent && p.peek().Kind != TokLBrace {
			p.next()
		}
		if p.peek().Kind == TokLBrace {
			openBrace := p.next()
			comp.Body, comp.StyleBlocks, _, comp.Span.End = p.parseTemplateBlock(true, false, "", openBrace.Span)
		}
		return comp
	}
	nameTok := p.next()
	comp.Name = string(nameTok.Span.Slice(p.src))
	comp.NameSpan = nameTok.Span
	comp.Span.End = nameTok.Span.End

	// Optional generic type parameters `[T any, K comparable]`
	if p.peek().Kind == TokLBracket {
		lb := p.next()
		tpEnd := lb.Span.End
		var rawTP string
		if p.peek().Kind == TokGoType {
			gt := p.next()
			tpEnd = gt.Span.End
			rawTP = string(gt.Span.Slice(p.src))
		}
		if p.peek().Kind == TokRBracket {
			rb := p.next()
			tpEnd = rb.Span.End
		} else {
			p.addDiag(lb.Span, "unclosed '['")
		}
		comp.TypeParams = normalizeTypeParamsDecl(rawTP)
		comp.TypeArgs = extractTypeParamNames(rawTP)
		comp.TypeParamsSpan = Span{Start: lb.Span.Start, End: tpEnd}
		comp.Span.End = tpEnd
	}

	// Optional parameter list `(in Title: string = "x", ...)`
	if p.peek().Kind == TokLParen {
		lp := p.next()
		pEnd := lp.Span.End
		for p.peek().Kind == TokBlockParam || p.peek().Kind == TokComma {
			t := p.next()
			pEnd = t.Span.End
			if t.Kind == TokComma {
				continue
			}
			if pd, ok := p.parseParamChunk(t.Span); ok {
				comp.Params = append(comp.Params, pd)
			}
		}
		if p.peek().Kind == TokRParen {
			rp := p.next()
			pEnd = rp.Span.End
		} else {
			p.addDiag(lp.Span, "unclosed '('")
		}
		comp.ParamsSpan = Span{Start: lp.Span.Start, End: pEnd}
		comp.Span.End = pEnd
	}

	// Optional `state` modifier
	if p.peek().Kind == TokKwState {
		st := p.next()
		comp.HasState = true
		comp.StateSpan = st.Span
		comp.Span.End = st.Span.End
	}

	if p.peek().Kind != TokLBrace {
		errSpan := comp.NameSpan
		if p.peek().Kind != TokEOF && p.peek().Kind != TokKwComponent {
			errSpan = p.peek().Span
		}
		p.addDiag(errSpan, fmt.Sprintf("expected '{' opening component %s", comp.Name))
		for p.peek().Kind != TokEOF && p.peek().Kind != TokKwComponent && p.peek().Kind != TokLBrace {
			p.next()
		}
		if p.peek().Kind != TokLBrace {
			return comp
		}
	}
	openBrace := p.next()
	nodes, styleBlocks, _, closeEnd := p.parseTemplateBlock(true, false, "", openBrace.Span)
	comp.Body = nodes
	comp.StyleBlocks = styleBlocks
	comp.BodySpan = Span{Start: openBrace.Span.Start, End: closeEnd}
	comp.Span.End = closeEnd
	return comp
}

func (p *templateParser) parseParamChunk(sp Span) (ParamDecl, bool) {
	i := skipWSAndCommentsInSpan(p.src, sp.Start, sp.End)
	if i >= sp.End {
		return ParamDecl{}, false
	}
	itemLine, _ := p.li.LineCol(i)
	kwStart := i
	for i < sp.End && isIdentChar(p.src[i]) {
		i++
	}
	kw := string(p.src[kwStart:i])
	kwSpan := Span{Start: kwStart, End: i}
	restStart := skipWSAndCommentsInSpan(p.src, i, sp.End)
	restSpan := trimCommentsAndSpaceInSpan(p.src, Span{Start: restStart, End: sp.End})

	switch kw {
	case "in":
		if i < sp.End && !isASCIISpace(p.src[i]) && p.src[i] != '/' {
			break
		}
		pd, err := p.parseInOrModelParamSpan(ParamIn, kwSpan, restSpan, itemLine)
		if err != nil {
			p.addDiag(sp, err.Error())
			return ParamDecl{}, false
		}
		pd.Span = sp
		return pd, true

	case "model":
		if i < sp.End && !isASCIISpace(p.src[i]) && p.src[i] != '/' {
			break
		}
		pd, err := p.parseInOrModelParamSpan(ParamModel, kwSpan, restSpan, itemLine)
		if err != nil {
			p.addDiag(sp, err.Error())
			return ParamDecl{}, false
		}
		pd.Span = sp
		return pd, true

	case "out":
		if i < sp.End && !isASCIISpace(p.src[i]) && p.src[i] != '/' {
			break
		}
		pd := p.parseOutParamSpan(kwSpan, restSpan, itemLine)
		pd.Span = sp
		return pd, true

	case "slot":
		if i < sp.End && !isASCIISpace(p.src[i]) && p.src[i] != '/' {
			break
		}
		pd := p.parseSlotParamSpan(kwSpan, restSpan, itemLine)
		pd.Span = sp
		return pd, true
	}

	clean := stripCommentsInSpan(p.src, sp)
	p.addDiag(sp, fmt.Sprintf("unknown component parameter %q (expected in, model, out, or slot)", clean))
	return ParamDecl{}, false
}

func (p *templateParser) parseInOrModelParamSpan(kind ParamKind, kwSpan, restSpan Span, line int) (ParamDecl, error) {
	lhsSpan := restSpan
	var defSpan Span
	var defExpr string
	if eqOff := indexTopLevelByteInSpan(p.src, restSpan, '='); eqOff >= 0 {
		defSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: eqOff + 1, End: restSpan.End})
		defExpr = stripCommentsInSpan(p.src, defSpan)
		lhsSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: restSpan.Start, End: eqOff})
	}

	var nameSpan, typeSpan Span
	if colonOff := indexTopLevelByteInSpan(p.src, lhsSpan, ':'); colonOff >= 0 {
		nameSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: lhsSpan.Start, End: colonOff})
		typeSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: colonOff + 1, End: lhsSpan.End})
	} else {
		j := lhsSpan.Start
		for j < lhsSpan.End && isIdentChar(p.src[j]) {
			j++
		}
		k := skipWSAndCommentsInSpan(p.src, j, lhsSpan.End)
		if j == lhsSpan.Start || k >= lhsSpan.End {
			return ParamDecl{}, fmt.Errorf("expected `Name: Type` in %q", stripCommentsInSpan(p.src, lhsSpan))
		}
		nameSpan = Span{Start: lhsSpan.Start, End: j}
		typeSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: k, End: lhsSpan.End})
	}
	name := stripCommentsInSpan(p.src, nameSpan)
	typ := stripCommentsInSpan(p.src, typeSpan)
	if name == "" || typ == "" {
		return ParamDecl{}, fmt.Errorf("expected `Name: Type` in %q", stripCommentsInSpan(p.src, lhsSpan))
	}
	return ParamDecl{
		Kind:        kind,
		Name:        name,
		TypeExpr:    typ,
		DefaultExpr: defExpr,
		Line:        line,
		KindSpan:    kwSpan,
		NameSpan:    nameSpan,
		TypeSpan:    typeSpan,
		DefaultSpan: defSpan,
	}, nil
}

func (p *templateParser) parseOutParamSpan(kwSpan, restSpan Span, line int) ParamDecl {
	pOff := indexTopLevelByteInSpan(p.src, restSpan, '(')
	if pOff < 0 || restSpan.End <= pOff || p.src[restSpan.End-1] != ')' {
		nameSpan := trimCommentsAndSpaceInSpan(p.src, restSpan)
		return ParamDecl{
			Kind:     ParamOut,
			Name:     stripCommentsInSpan(p.src, nameSpan),
			Line:     line,
			KindSpan: kwSpan,
			NameSpan: nameSpan,
		}
	}
	nameSpan := trimCommentsAndSpaceInSpan(p.src, Span{Start: restSpan.Start, End: pOff})
	name := stripCommentsInSpan(p.src, nameSpan)
	argSpan := trimCommentsAndSpaceInSpan(p.src, Span{Start: pOff + 1, End: restSpan.End - 1})
	if argSpan.IsEmpty() {
		return ParamDecl{
			Kind:     ParamOut,
			Name:     name,
			Line:     line,
			KindSpan: kwSpan,
			NameSpan: nameSpan,
		}
	}
	var argName, argType string
	typeSpan := argSpan
	if colonOff := indexTopLevelByteInSpan(p.src, argSpan, ':'); colonOff >= 0 {
		argName = stripCommentsInSpan(p.src, Span{Start: argSpan.Start, End: colonOff})
		typeSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: colonOff + 1, End: argSpan.End})
		argType = stripCommentsInSpan(p.src, typeSpan)
	} else {
		argStr := stripCommentsInSpan(p.src, argSpan)
		idx := strings.IndexAny(argStr, " \t")
		if idx > 0 && isValidParamIdent(strings.TrimSpace(argStr[:idx])) {
			argName = strings.TrimSpace(argStr[:idx])
			argType = strings.TrimSpace(argStr[idx+1:])
		} else {
			argType = argStr
		}
	}
	return ParamDecl{
		Kind:           ParamOut,
		Name:           name,
		OutArgName:     argName,
		OutArgType:     argType,
		Line:           line,
		KindSpan:       kwSpan,
		NameSpan:       nameSpan,
		OutArgTypeSpan: typeSpan,
	}
}

func (p *templateParser) parseSlotParamSpan(kwSpan, restSpan Span, line int) ParamDecl {
	if restSpan.IsEmpty() {
		return ParamDecl{
			Kind:     ParamSlot,
			Name:     "Children",
			Line:     line,
			KindSpan: kwSpan,
			NameSpan: kwSpan,
		}
	}
	pOff := indexTopLevelByteInSpan(p.src, restSpan, '(')
	if pOff < 0 {
		nameSpan := trimCommentsAndSpaceInSpan(p.src, restSpan)
		return ParamDecl{
			Kind:     ParamSlot,
			Name:     stripCommentsInSpan(p.src, nameSpan),
			Line:     line,
			KindSpan: kwSpan,
			NameSpan: nameSpan,
		}
	}
	nameSpan := trimCommentsAndSpaceInSpan(p.src, Span{Start: restSpan.Start, End: pOff})
	name := stripCommentsInSpan(p.src, nameSpan)
	end := restSpan.End
	if end > pOff && p.src[end-1] == ')' {
		end--
	}
	argSpan := trimCommentsAndSpaceInSpan(p.src, Span{Start: pOff + 1, End: end})
	var argName, argType string
	if colonOff := indexTopLevelByteInSpan(p.src, argSpan, ':'); colonOff >= 0 {
		argName = stripCommentsInSpan(p.src, Span{Start: argSpan.Start, End: colonOff})
		argType = stripCommentsInSpan(p.src, Span{Start: colonOff + 1, End: argSpan.End})
	} else {
		argStr := stripCommentsInSpan(p.src, argSpan)
		idx := strings.IndexAny(argStr, " \t")
		if idx > 0 && isValidParamIdent(strings.TrimSpace(argStr[:idx])) {
			argName = strings.TrimSpace(argStr[:idx])
			argType = strings.TrimSpace(argStr[idx+1:])
		} else {
			argType = argStr
		}
	}
	return ParamDecl{
		Kind:        ParamSlot,
		Name:        name,
		SlotArgName: argName,
		SlotArgType: argType,
		Line:        line,
		KindSpan:    kwSpan,
		NameSpan:    nameSpan,
		SlotArgSpan: argSpan,
	}
}

// parseTemplateBlock parses template nodes inside a component body, control-flow block,
// switch clause, or element child list.
// `<style>` blocks are accepted ONLY when isCompTopLevel is true.
func (p *templateParser) parseTemplateBlock(isCompTopLevel, stopOnSwitchClause bool, closeTag string, openSpan Span) ([]Node, []StyleBlockSpan, Span, int) {
	var nodes []Node
	var styleBlocks []StyleBlockSpan

	for {
		tok := p.peek()

		if tok.Kind == TokEOF || tok.Kind == TokKwComponent {
			if closeTag != "" {
				p.addDiag(openSpan, fmt.Sprintf("unclosed tag <%s>", closeTag))
			} else if !stopOnSwitchClause {
				p.addDiag(openSpan, "unexpected EOF expecting '}'")
			}
			return nodes, styleBlocks, Span{}, tok.Span.Start
		}

		if stopOnSwitchClause {
			if tok.Kind == TokRBrace || tok.Kind == TokDirCase || tok.Kind == TokDirDefault {
				return nodes, styleBlocks, Span{}, tok.Span.Start
			}
		}

		if tok.Kind == TokRBrace {
			if closeTag != "" {
				// Element opened inside `{ ... }` forgot `</Tag>` before `}`!
				p.addDiag(openSpan, fmt.Sprintf("unclosed tag <%s>", closeTag))
				return nodes, styleBlocks, Span{}, tok.Span.Start
			}
			rb := p.next()
			return nodes, styleBlocks, Span{}, rb.Span.End
		}

		if tok.Kind == TokTagCloseOpen {
			savedPos := p.pos
			closeOpen := p.next() // `</`
			var gotClose string
			var closeNameSpan Span
			if p.peek().Kind == TokTagName {
				nt := p.next()
				gotClose = string(nt.Span.Slice(p.src))
				closeNameSpan = nt.Span
			}
			hasGT := false
			endOff := closeOpen.Span.End
			if closeNameSpan.End > endOff {
				endOff = closeNameSpan.End
			}
			if p.peek().Kind == TokTagEnd {
				gt := p.next()
				hasGT = true
				endOff = gt.Span.End
			} else {
				p.addDiag(Span{Start: closeOpen.Span.Start, End: endOff}, fmt.Sprintf("expected '>' closing </%s>", gotClose))
			}

			if closeTag == "" {
				p.addDiag(Span{Start: closeOpen.Span.Start, End: endOff}, fmt.Sprintf("unexpected closing tag </%s>", gotClose))
				continue
			}
			if gotClose == closeTag {
				var matchedSpan Span
				if hasGT {
					matchedSpan = closeNameSpan
				}
				return nodes, styleBlocks, matchedSpan, endOff
			}
			// Mismatched closing tag inside `<closeTag>`!
			if hasGT {
				p.addDiag(Span{Start: closeOpen.Span.Start, End: endOff},
					fmt.Sprintf("mismatched closing tag </%s> (expected </%s>)", gotClose, closeTag))
			}
			if hasGT && p.hasOpenAncestorTag(gotClose) {
				// Rewind so the ancestor element cleanly consumes its own closing tag.
				p.pos = savedPos
				return nodes, styleBlocks, Span{}, closeOpen.Span.Start
			}
			// Stray/dangling closing tag (like `</HB` inside `<VBox>`): discard and continue!
			continue
		}

		if tok.Kind == TokStyleOpen {
			openStyle := p.next()
			var bodySpan, closeSpan Span
			if p.peek().Kind == TokStyleBody {
				bodyTok := p.next()
				bodySpan = bodyTok.Span
				if bodyTok.Flags&TokenFlagUnterminated != 0 {
					p.addDiag(openStyle.Span, "unclosed <style> block")
				}
			}
			if p.peek().Kind == TokStyleClose {
				closeSpan = p.next().Span
			}
			if !isCompTopLevel {
				p.addDiag(openStyle.Span, "<style> block must appear at the top level of a component body")
				continue
			}
			styleBlocks = append(styleBlocks, StyleBlockSpan{
				OpenSpan:  openStyle.Span,
				BodySpan:  bodySpan,
				CloseSpan: closeSpan,
			})
			continue
		}

		if isDirectiveToken(tok.Kind) {
			if ctrl := p.parseControlFlow(); ctrl != nil {
				nodes = append(nodes, ctrl)
			}
			continue
		}

		if tok.Kind == TokTagOpen {
			if el := p.parseElement(); el != nil {
				nodes = append(nodes, el)
			}
			continue
		}

		bad := p.next()
		p.addDiag(bad.Span, fmt.Sprintf("unexpected template content near %q", p.snippetAt(bad.Span.Start)))
	}
}

func isDirectiveToken(k TemplateTokenKind) bool {
	switch k {
	case TokDirIf, TokDirShow, TokDirElse, TokDirElseIf, TokDirFor, TokDirEmpty,
		TokDirSwitch, TokDirCase, TokDirDefault, TokDirKey, TokDirLet, TokDirUnknown:
		return true
	default:
		return false
	}
}

func (p *templateParser) parseElement() *ElementNode {
	openTok := p.next() // `<`
	pos := p.li.PosAt(openTok.Span.Start)

	if p.peek().Kind != TokTagName {
		p.addDiag(openTok.Span, "expected tag name after '<'")
		return nil
	}
	tagTok := p.next()
	tag := string(tagTok.Span.Slice(p.src))
	elem := &ElementNode{
		Tag:     tag,
		Pos:     pos,
		TagSpan: tagTok.Span,
	}

	if p.peek().Kind == TokLBracket {
		lb := p.next()
		taEnd := lb.Span.End
		var rawTA string
		if p.peek().Kind == TokGoType {
			gt := p.next()
			taEnd = gt.Span.End
			rawTA = string(gt.Span.Slice(p.src))
		}
		if p.peek().Kind == TokRBracket {
			rb := p.next()
			taEnd = rb.Span.End
		} else {
			p.addDiag(lb.Span, "unclosed '['")
		}
		elem.TypeArgs = normalizeTypeParamsDecl(rawTA)
		elem.TypeArgsSpan = Span{Start: lb.Span.Start, End: taEnd}
	}

	diagsBeforeAttrs := len(p.diags)
	for {
		tok := p.peek()
		if tok.Kind == TokTagSelfClose {
			sc := p.next()
			elem.OpenSpan = Span{Start: openTok.Span.Start, End: sc.Span.End}
			elem.Span = elem.OpenSpan
			return elem
		}
		if tok.Kind == TokTagEnd {
			gt := p.next()
			elem.OpenSpan = Span{Start: openTok.Span.Start, End: gt.Span.End}
			break
		}
		if tok.Kind != TokAttrName {
			if tok.Kind == TokIllegal {
				bad := p.next()
				p.addDiag(bad.Span, fmt.Sprintf("expected attribute name near %q", p.snippetAt(bad.Span.Start)))
				continue
			}
			// Hit recovery boundary (`<`, `</`, `}`, `@dir`, `component`, `EOF`) before closing `>` or `/>`.
			if len(p.diags) == diagsBeforeAttrs {
				p.addDiag(Span{Start: openTok.Span.Start, End: tagTok.Span.End}, fmt.Sprintf("unclosed element <%s", tag))
			}
			return nil
		}
		if attr, ok := p.parseAttr(); ok {
			elem.Attrs = append(elem.Attrs, attr)
		}
	}

	p.openTags = append(p.openTags, tag)
	children, _, closeTagSpan, closeEnd := p.parseTemplateBlock(false, false, tag, elem.TagSpan)
	p.openTags = p.openTags[:len(p.openTags)-1]

	elem.CloseTagSpan = closeTagSpan
	elem.Span = Span{Start: openTok.Span.Start, End: closeEnd}

	// Partition `<:SlotName>` children into elem.NamedSlots vs default elem.Children.
	for _, ch := range children {
		if subEl, ok := ch.(*ElementNode); ok && strings.HasPrefix(subEl.Tag, ":") {
			slotName := subEl.Tag[1:]
			nameSpan := subEl.TagSpan
			if nameSpan.Len() > 0 && p.src[nameSpan.Start] == ':' {
				nameSpan.Start++
			}
			var letVar string
			var letAttrSpan, letVarSpan Span
			for _, a := range subEl.Attrs {
				if strings.HasPrefix(a.Name, "let:") {
					letVar = strings.TrimPrefix(a.Name, "let:")
					letAttrSpan = a.NameSpan
					if letAttrSpan.Len() >= 4 {
						letVarSpan = Span{Start: letAttrSpan.Start + 4, End: letAttrSpan.End}
					}
				}
			}
			elem.NamedSlots = append(elem.NamedSlots, NamedSlotFill{
				Name:         slotName,
				LetVar:       letVar,
				Content:      subEl.Children,
				Line:         subEl.Pos.Line,
				OpenSpan:     subEl.OpenSpan,
				NameSpan:     nameSpan,
				LetAttrSpan:  letAttrSpan,
				LetVarSpan:   letVarSpan,
				CloseTagSpan: subEl.CloseTagSpan,
				Span:         subEl.Span,
			})
			continue
		}
		elem.Children = append(elem.Children, ch)
	}
	return elem
}

func (p *templateParser) parseAttr() (AttrDecl, bool) {
	nameTok := p.next()
	nameSpan := nameTok.Span
	rawName := string(nameSpan.Slice(p.src))
	pos := p.li.PosAt(nameSpan.Start)

	if rawName == "" || rawName == "@" {
		p.addDiag(nameSpan, fmt.Sprintf("expected attribute name near %q", p.snippetAt(nameSpan.Start)))
		// Consume optional `= val` if present to avoid cascading errors
		if p.peek().Kind == TokAssign {
			p.next()
			if vt := p.peek(); vt.Kind == TokGoExpr || vt.Kind == TokString || vt.Kind == TokAttrBare {
				p.next()
			}
		}
		return AttrDecl{}, false
	}

	prefixSpan, keySpan := splitAttrPrefixAndKeySpan(rawName, nameSpan)

	// Valueless boolean attribute (`disabled`, `flat`, `let:row`)
	if p.peek().Kind != TokAssign {
		if rawName == "@transition" {
			p.addDiag(nameSpan, "@transition without preset requires a Go expression @transition={...}")
			return AttrDecl{}, false
		}
		if strings.HasPrefix(rawName, "@tween:") && strings.TrimPrefix(rawName, "@tween:") == "" {
			p.addDiag(nameSpan, "@tween: requires a target property name (e.g. @tween:value=\"200ms spring\")")
			return AttrDecl{}, false
		}
		return AttrDecl{
			Kind:       AttrStaticBool,
			Name:       rawName,
			Value:      "true",
			Pos:        pos,
			NameSpan:   nameSpan,
			PrefixSpan: prefixSpan,
			KeySpan:    keySpan,
			Span:       nameSpan,
		}, true
	}

	eqTok := p.next() // `=`
	valTok := p.peek()

	var (
		val            string
		isBrace        bool
		isQuoted       bool
		exprPos        Pos
		valueSpan      Span
		innerValueSpan Span
	)

	switch valTok.Kind {
	case TokGoExpr:
		p.next()
		isBrace = true
		valueSpan = valTok.Span
		exprPos = p.li.PosAt(valTok.Span.Start)
		innerEnd := valTok.Span.End
		if valTok.Flags&TokenFlagUnterminated != 0 {
			p.addDiag(Span{Start: valTok.Span.Start, End: min(valTok.Span.Start+1, len(p.src))}, "unclosed '{'")
			return AttrDecl{}, false
		} else if innerEnd > valTok.Span.Start+1 && p.src[innerEnd-1] == '}' {
			innerEnd--
		}
		innerValueSpan = Span{Start: min(valTok.Span.Start+1, innerEnd), End: innerEnd}.TrimSpace(p.src)
		val = string(innerValueSpan.Slice(p.src))

	case TokString:
		p.next()
		isQuoted = true
		valueSpan = valTok.Span
		raw := string(valTok.Span.Slice(p.src))
		if valTok.Flags&TokenFlagUnterminated != 0 {
			if strings.HasPrefix(raw, "`") {
				p.addDiag(valTok.Span, "unterminated raw string literal")
			} else {
				p.addDiag(valTok.Span, "unterminated string literal")
			}
			return AttrDecl{}, false
		}
		unq, err := strconv.Unquote(raw)
		if err != nil {
			p.addDiag(valTok.Span, "invalid quoted attribute string")
			return AttrDecl{}, false
		}
		val = unq
		if valTok.Span.End >= valTok.Span.Start+2 {
			innerValueSpan = Span{Start: valTok.Span.Start + 1, End: valTok.Span.End - 1}
		} else {
			innerValueSpan = valTok.Span
		}

	case TokAttrBare:
		p.next()
		valueSpan = valTok.Span
		innerValueSpan = valTok.Span
		val = string(valTok.Span.Slice(p.src))

	default:
		p.addDiag(Span{Start: nameSpan.Start, End: eqTok.Span.End}, fmt.Sprintf("missing value for attribute %s", rawName))
		return AttrDecl{}, false
	}

	if isBrace {
		pos = exprPos
	}
	fullSpan := Span{Start: nameSpan.Start, End: valueSpan.End}

	switch {
	case rawName == "@transition":
		if !isBrace {
			p.addDiag(fullSpan, "@transition without preset requires a Go expression @transition={...}")
			return AttrDecl{}, false
		}
		return AttrDecl{
			Kind: AttrTransition, Name: "", Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: nameSpan, KeySpan: Span{Start: nameSpan.End, End: nameSpan.End},
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case strings.HasPrefix(rawName, "@transition:"):
		return AttrDecl{
			Kind: AttrTransition, Name: strings.TrimPrefix(rawName, "@transition:"), Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case strings.HasPrefix(rawName, "@tween:"):
		propName := strings.TrimPrefix(rawName, "@tween:")
		if propName == "" {
			p.addDiag(nameSpan, "@tween: requires a target property name (e.g. @tween:value=\"200ms spring\")")
			return AttrDecl{}, false
		}
		return AttrDecl{
			Kind: AttrTween, Name: propName, Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case strings.HasPrefix(rawName, "@"):
		return AttrDecl{
			Kind: AttrEvent, Name: rawName[1:], Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case strings.HasPrefix(rawName, "model:"):
		return AttrDecl{
			Kind: AttrModel, Name: strings.TrimPrefix(rawName, "model:"), Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case strings.HasPrefix(rawName, "class:"):
		return AttrDecl{
			Kind: AttrClassCond, Name: strings.TrimPrefix(rawName, "class:"), Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case strings.HasPrefix(rawName, "raw:"):
		return AttrDecl{
			Kind: AttrRawProp, Name: strings.TrimPrefix(rawName, "raw:"), Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case rawName == "ref":
		return AttrDecl{
			Kind: AttrRef, Name: "ref", Value: val, Pos: pos,
			NameSpan: nameSpan, KeySpan: nameSpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case isBrace:
		return AttrDecl{
			Kind: AttrExpr, Name: rawName, Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	case isQuoted:
		return AttrDecl{
			Kind: AttrStaticString, Name: rawName, Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true

	default:
		kind := AttrStaticString
		if val == "true" || val == "false" {
			kind = AttrStaticBool
		} else if _, err := strconv.Atoi(val); err == nil {
			kind = AttrStaticInt
		} else if _, err := strconv.ParseFloat(val, 64); err == nil {
			kind = AttrStaticFloat
		}
		return AttrDecl{
			Kind: kind, Name: rawName, Value: val, Pos: pos,
			NameSpan: nameSpan, PrefixSpan: prefixSpan, KeySpan: keySpan,
			ValueSpan: valueSpan, InnerValueSpan: innerValueSpan, Span: fullSpan,
		}, true
	}
}

func splitAttrPrefixAndKeySpan(rawName string, nameSpan Span) (prefixSpan, keySpan Span) {
	for _, pfx := range [...]string{"@transition:", "@tween:", "model:", "class:", "raw:", "let:"} {
		if strings.HasPrefix(rawName, pfx) {
			cut := nameSpan.Start + len(pfx)
			return Span{Start: nameSpan.Start, End: cut}, Span{Start: cut, End: nameSpan.End}
		}
	}
	if strings.HasPrefix(rawName, "@") && rawName != "@transition" {
		return Span{Start: nameSpan.Start, End: nameSpan.Start + 1}, Span{Start: nameSpan.Start + 1, End: nameSpan.End}
	}
	return Span{}, nameSpan
}

func (p *templateParser) parseControlFlow() Node {
	dirTok := p.next()
	pos := p.li.PosAt(dirTok.Span.Start)

	switch dirTok.Kind {
	case TokDirIf:
		if n := p.parseIf(dirTok, pos, false); n != nil {
			return n
		}
	case TokDirShow:
		if n := p.parseIf(dirTok, pos, true); n != nil {
			return n
		}
	case TokDirFor:
		if n := p.parseFor(dirTok, pos); n != nil {
			return n
		}
	case TokDirSwitch:
		if n := p.parseSwitch(dirTok, pos); n != nil {
			return n
		}
	case TokDirKey:
		if n := p.parseKey(dirTok, pos); n != nil {
			return n
		}
	case TokDirLet:
		if n := p.parseLet(dirTok, pos); n != nil {
			return n
		}
	default:
		p.addDiag(dirTok.Span, fmt.Sprintf("unknown directive near %q", p.snippetAt(dirTok.Span.Start)))
	}
	return nil
}

func (p *templateParser) readDirectiveCondAndOpenBrace(dirSpan Span) (cond string, condSpan Span, openBrace TemplateToken, ok bool) {
	if p.peek().Kind == TokGoExpr {
		exprTok := p.next()
		condSpan = exprTok.Span
		cond = strings.TrimSpace(string(condSpan.Slice(p.src)))
		if exprTok.Flags&TokenFlagUnterminated != 0 || p.peek().Kind != TokLBrace {
			errSpan := exprTok.Span
			if errSpan.IsEmpty() {
				errSpan = dirSpan
			}
			p.addDiag(errSpan, "expected '{' after directive condition")
			return cond, condSpan, TemplateToken{}, false
		}
	} else if p.peek().Kind != TokLBrace {
		p.addDiag(dirSpan, "expected '{' after directive condition")
		return "", Span{}, TemplateToken{}, false
	}
	openBrace = p.next()
	return cond, condSpan, openBrace, true
}

func (p *templateParser) parseIf(dirTok TemplateToken, pos Pos, retain bool) *IfNode {
	cond, condSpan, openBrace, ok := p.readDirectiveCondAndOpenBrace(dirTok.Span)
	if !ok {
		return nil
	}
	if retain && cond == "" {
		p.addDiag(dirTok.Span, "expected boolean condition for @show branch")
	}
	body, _, _, closeEnd := p.parseTemplateBlock(false, false, "", openBrace.Span)
	node := &IfNode{
		Pos:    pos,
		Retain: retain,
		Branches: []IfBranch{{
			Cond:        cond,
			Body:        body,
			Pos:         pos,
			KeywordSpan: dirTok.Span,
			CondSpan:    condSpan,
			BodySpan:    Span{Start: openBrace.Span.Start, End: closeEnd},
		}},
		Span: Span{Start: dirTok.Span.Start, End: closeEnd},
	}

	for {
		nxt := p.peek()
		if nxt.Kind == TokDirElseIf {
			eiTok := p.next()
			// Note: legacy Pos on @else if branch pointed just after `@else`
			ePos := p.li.PosAt(min(eiTok.Span.Start+len("@else"), eiTok.Span.End))
			eCond, eCondSpan, eOpen, eOk := p.readDirectiveCondAndOpenBrace(eiTok.Span)
			if !eOk {
				break
			}
			if retain && eCond == "" {
				p.addDiag(eiTok.Span, "expected boolean condition for @show branch")
			}
			eBody, _, _, eClose := p.parseTemplateBlock(false, false, "", eOpen.Span)
			node.Branches = append(node.Branches, IfBranch{
				Cond:        eCond,
				Body:        eBody,
				Pos:         ePos,
				KeywordSpan: eiTok.Span,
				CondSpan:    eCondSpan,
				BodySpan:    Span{Start: eOpen.Span.Start, End: eClose},
			})
			node.Span.End = eClose
			continue
		}
		if nxt.Kind == TokDirElse {
			elseTok := p.next()
			// Handle multiline `@else\nif` where lexer emitted TokDirElse + TokIdent("if")
			if p.peek().Kind == TokIdent && string(p.peek().Span.Slice(p.src)) == "if" {
				ifTok := p.next()
				kwSpan := Span{Start: elseTok.Span.Start, End: ifTok.Span.End}
				ePos := p.li.PosAt(elseTok.Span.End)
				eCond, eCondSpan, eOpen, eOk := p.readDirectiveCondAndOpenBrace(kwSpan)
				if !eOk {
					break
				}
				if retain && eCond == "" {
					p.addDiag(kwSpan, "expected boolean condition for @show branch")
				}
				eBody, _, _, eClose := p.parseTemplateBlock(false, false, "", eOpen.Span)
				node.Branches = append(node.Branches, IfBranch{
					Cond:        eCond,
					Body:        eBody,
					Pos:         ePos,
					KeywordSpan: kwSpan,
					CondSpan:    eCondSpan,
					BodySpan:    Span{Start: eOpen.Span.Start, End: eClose},
				})
				node.Span.End = eClose
				continue
			}
			if p.peek().Kind != TokLBrace {
				errSpan := elseTok.Span
				if p.peek().Kind != TokEOF {
					errSpan = p.peek().Span
				}
				p.addDiag(errSpan, "expected '{' after @else")
				break
			}
			elseOpen := p.next()
			elseBody, _, _, elseClose := p.parseTemplateBlock(false, false, "", elseOpen.Span)
			node.ElseBody = elseBody
			node.ElseKeywordSpan = elseTok.Span
			node.ElseBodySpan = Span{Start: elseOpen.Span.Start, End: elseClose}
			node.Span.End = elseClose
			break
		}
		break
	}
	return node
}

func (p *templateParser) parseFor(dirTok TemplateToken, pos Pos) *ForNode {
	if p.peek().Kind != TokLParen {
		p.addDiag(dirTok.Span, "expected `(` after @for, e.g. `@for (item of items; track item.ID)`")
		return nil
	}
	lp := p.next()
	var clauses []Span
	semis := 0
	for p.peek().Kind == TokBlockParam || p.peek().Kind == TokSemi {
		t := p.next()
		if t.Kind == TokSemi {
			semis++
			continue
		}
		clauses = append(clauses, t.Span)
	}
	headerEnd := lp.Span.End
	if p.peek().Kind == TokRParen {
		rp := p.next()
		headerEnd = rp.Span.End
	} else {
		p.addDiag(lp.Span, "unclosed '('")
		return nil
	}

	headerInner := Span{Start: lp.Span.End, End: max(lp.Span.End, headerEnd-1)}
	if semis != 1 || len(clauses) != 2 {
		p.addDiag(Span{Start: lp.Span.Start, End: headerEnd},
			fmt.Sprintf("@for requires `(<item> of <sliceExpr>; track <keyExpr>)`, got `(%s)`", string(headerInner.Slice(p.src))))
		// Consume following `{ ... }` block if present so siblings aren't broken
		if p.peek().Kind == TokLBrace {
			ob := p.next()
			p.parseTemplateBlock(false, false, "", ob.Span)
		}
		return nil
	}

	leftSpan := clauses[0]
	rightSpan := clauses[1]
	itemVar, itemSpan, ofSpan, itemsExprSpan, okLeft := p.splitForOfClause(leftSpan)
	if !okLeft {
		p.addDiag(leftSpan, "expected `<item> of <sliceExpr>` in @for")
		if p.peek().Kind == TokLBrace {
			ob := p.next()
			p.parseTemplateBlock(false, false, "", ob.Span)
		}
		return nil
	}
	trackKwSpan, trackExprSpan, okRight := p.splitForTrackClause(rightSpan)
	if !okRight {
		if trackKwSpan.IsEmpty() {
			p.addDiag(rightSpan, "expected `track <keyExpr>` after `;` in @for")
		} else {
			p.addDiag(rightSpan, "empty `track` key expression in @for")
		}
		if p.peek().Kind == TokLBrace {
			ob := p.next()
			p.parseTemplateBlock(false, false, "", ob.Span)
		}
		return nil
	}

	if p.peek().Kind != TokLBrace {
		p.addDiag(Span{Start: dirTok.Span.Start, End: headerEnd}, "expected '{' opening @for body")
		return nil
	}
	openBrace := p.next()
	body, _, _, closeEnd := p.parseTemplateBlock(false, false, "", openBrace.Span)

	fn := &ForNode{
		ItemVar:          itemVar,
		ItemsExpr:        strings.TrimSpace(string(itemsExprSpan.Slice(p.src))),
		TrackExpr:        strings.TrimSpace(string(trackExprSpan.Slice(p.src))),
		Body:             body,
		Pos:              pos,
		KeywordSpan:      dirTok.Span,
		HeaderSpan:       Span{Start: lp.Span.Start, End: headerEnd},
		ItemSpan:         itemSpan,
		OfSpan:           ofSpan,
		ItemsExprSpan:    itemsExprSpan,
		TrackKeywordSpan: trackKwSpan,
		TrackExprSpan:    trackExprSpan,
		BodySpan:         Span{Start: openBrace.Span.Start, End: closeEnd},
		Span:             Span{Start: dirTok.Span.Start, End: closeEnd},
	}

	if p.peek().Kind == TokDirEmpty {
		empTok := p.next()
		if p.peek().Kind != TokLBrace {
			p.addDiag(empTok.Span, "expected '{' after @empty")
			return fn
		}
		empOpen := p.next()
		empBody, _, _, empClose := p.parseTemplateBlock(false, false, "", empOpen.Span)
		fn.EmptyBody = empBody
		fn.EmptyKeywordSpan = empTok.Span
		fn.EmptyBodySpan = Span{Start: empOpen.Span.Start, End: empClose}
		fn.Span.End = empClose
	}
	return fn
}

func (p *templateParser) splitForOfClause(sp Span) (itemVar string, itemSpan, ofSpan, itemsSpan Span, ok bool) {
	sp = trimCommentsAndSpaceInSpan(p.src, sp)
	i := sp.Start
	for i < sp.End && isIdentChar(p.src[i]) {
		i++
	}
	if i == sp.Start {
		return "", Span{}, Span{}, Span{}, false
	}
	itemSpan = Span{Start: sp.Start, End: i}
	itemVar = string(itemSpan.Slice(p.src))

	j := skipWSAndCommentsInSpan(p.src, i, sp.End)
	if j == i || j+2 >= sp.End || string(p.src[j:j+2]) != "of" || (!isASCIISpace(p.src[j+2]) && p.src[j+2] != '/') {
		return "", Span{}, Span{}, Span{}, false
	}
	ofSpan = Span{Start: j, End: j + 2}
	itemsSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: j + 2, End: sp.End})
	if itemsSpan.IsEmpty() {
		return "", Span{}, Span{}, Span{}, false
	}
	return itemVar, itemSpan, ofSpan, itemsSpan, true
}

func (p *templateParser) splitForTrackClause(sp Span) (trackKwSpan, trackExprSpan Span, ok bool) {
	sp = trimCommentsAndSpaceInSpan(p.src, sp)
	if sp.Len() < 5 || string(p.src[sp.Start:sp.Start+5]) != "track" {
		return Span{}, Span{}, false
	}
	if sp.Len() == 5 {
		return Span{Start: sp.Start, End: sp.Start + 5}, Span{}, false
	}
	if !isASCIISpace(p.src[sp.Start+5]) && p.src[sp.Start+5] != '/' {
		return Span{}, Span{}, false
	}
	trackKwSpan = Span{Start: sp.Start, End: sp.Start + 5}
	trackExprSpan = trimCommentsAndSpaceInSpan(p.src, Span{Start: sp.Start + 5, End: sp.End})
	if trackExprSpan.IsEmpty() {
		return trackKwSpan, Span{}, false
	}
	return trackKwSpan, trackExprSpan, true
}

func (p *templateParser) parseSwitch(dirTok TemplateToken, pos Pos) *SwitchNode {
	expr, exprSpan, openBrace, ok := p.readDirectiveCondAndOpenBrace(dirTok.Span)
	if !ok {
		return nil
	}
	sw := &SwitchNode{
		Expr:        expr,
		Pos:         pos,
		KeywordSpan: dirTok.Span,
		ExprSpan:    exprSpan,
		Span:        Span{Start: dirTok.Span.Start, End: openBrace.Span.End},
	}

	for {
		tok := p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokKwComponent {
			p.addDiag(dirTok.Span, "unclosed @switch")
			return sw
		}
		if tok.Kind == TokRBrace {
			rb := p.next()
			sw.Span.End = rb.Span.End
			return sw
		}
		if tok.Kind == TokDirCase {
			cTok := p.next()
			cPos := p.li.PosAt(cTok.Span.Start)
			var cExpr string
			var cExprSpan Span
			if p.peek().Kind == TokGoExpr {
				et := p.next()
				cExprSpan = et.Span
				cExpr = strings.TrimSpace(string(et.Span.Slice(p.src)))
				if et.Flags&TokenFlagUnterminated != 0 {
					p.addDiag(et.Span, "expected '{' after directive condition")
					continue
				}
			}
			delimTok := p.peek()
			if delimTok.Kind != TokColon && delimTok.Kind != TokLBrace {
				p.addDiag(cTok.Span, "expected '{' after directive condition")
				continue
			}
			p.next()
			var cBody []Node
			var cEnd int
			if delimTok.Kind == TokColon {
				cBody, _, _, cEnd = p.parseTemplateBlock(false, true, "", delimTok.Span)
			} else {
				cBody, _, _, cEnd = p.parseTemplateBlock(false, false, "", delimTok.Span)
			}
			sw.Cases = append(sw.Cases, SwitchCase{
				Expr:        cExpr,
				Body:        cBody,
				Pos:         cPos,
				KeywordSpan: cTok.Span,
				ExprSpan:    cExprSpan,
				BodySpan:    Span{Start: delimTok.Span.Start, End: cEnd},
			})
			sw.Span.End = cEnd
			continue
		}
		if tok.Kind == TokDirDefault {
			dTok := p.next()
			delimTok := p.peek()
			if delimTok.Kind != TokColon && delimTok.Kind != TokLBrace {
				p.addDiag(dTok.Span, "expected '{' or ':' after @default")
				continue
			}
			p.next()
			var dBody []Node
			var dEnd int
			if delimTok.Kind == TokColon {
				dBody, _, _, dEnd = p.parseTemplateBlock(false, true, "", delimTok.Span)
			} else {
				dBody, _, _, dEnd = p.parseTemplateBlock(false, false, "", delimTok.Span)
			}
			sw.DefaultBody = dBody
			sw.DefaultKeywordSpan = dTok.Span
			sw.DefaultBodySpan = Span{Start: delimTok.Span.Start, End: dEnd}
			sw.Span.End = dEnd
			continue
		}
		bad := p.next()
		p.addDiag(bad.Span, "expected @case or @default inside @switch")
	}
}

func (p *templateParser) parseKey(dirTok TemplateToken, pos Pos) *KeyNode {
	expr, exprSpan, openBrace, ok := p.readDirectiveCondAndOpenBrace(dirTok.Span)
	if !ok {
		return nil
	}
	body, _, _, closeEnd := p.parseTemplateBlock(false, false, "", openBrace.Span)
	return &KeyNode{
		KeyExpr:     expr,
		Body:        body,
		Pos:         pos,
		KeywordSpan: dirTok.Span,
		KeyExprSpan: exprSpan,
		BodySpan:    Span{Start: openBrace.Span.Start, End: closeEnd},
		Span:        Span{Start: dirTok.Span.Start, End: closeEnd},
	}
}

func (p *templateParser) consumeRestOfLet() {
	for {
		k := p.peek().Kind
		if k == TokColonAssign || k == TokColon || k == TokGoType || k == TokAssign || k == TokGoExpr || k == TokSemi {
			// Only consume if it sits on the current @let declaration (before a newline boundary).
			if p.peek().Flags&TokenFlagNewlineBefore != 0 {
				return
			}
			p.next()
			continue
		}
		return
	}
}

func (p *templateParser) parseLet(dirTok TemplateToken, pos Pos) *LetNode {
	if p.peek().Kind != TokIdent || p.peek().Flags&TokenFlagNewlineBefore != 0 {
		p.addDiag(dirTok.Span, fmt.Sprintf("invalid @let variable name %q", ""))
		p.consumeRestOfLet()
		return nil
	}
	nameTok := p.next()
	name := string(nameTok.Span.Slice(p.src))
	if !isValidLetIdent(name) {
		p.addDiag(nameTok.Span, fmt.Sprintf("invalid @let variable name %q", name))
		p.consumeRestOfLet()
		return nil
	}

	if p.peek().Kind == TokColonAssign {
		ca := p.next()
		p.addDiag(ca.Span, fmt.Sprintf("expected '=' in @let %s declaration (use '@let %s = expr', not ':=')", name, name))
		p.consumeRestOfLet()
		return nil
	}

	var typeExpr string
	var typeSpan Span
	hasColon := false
	var colonSpan Span

	if p.peek().Kind == TokColon && p.peek().Flags&TokenFlagNewlineBefore == 0 {
		hasColon = true
		colonSpan = p.next().Span
	}
	if p.peek().Kind == TokGoType && p.peek().Flags&TokenFlagNewlineBefore == 0 {
		gt := p.next()
		typeSpan = gt.Span
		rawType := strings.TrimSpace(string(gt.Span.Slice(p.src)))
		if p.peek().Kind == TokColonAssign {
			ca := p.next()
			p.addDiag(ca.Span, fmt.Sprintf("expected '=' in @let %s declaration (use '@let %s = expr', not ':=')", name, name))
			p.consumeRestOfLet()
			return nil
		}
		if p.peek().Kind != TokAssign {
			p.addDiag(Span{Start: dirTok.Span.Start, End: gt.Span.End}, fmt.Sprintf("expected '=' after @let %s", name))
			p.consumeRestOfLet()
			return nil
		}
		normType, ok := isValidGoLetTypeExpr(rawType)
		if !ok {
			p.addDiag(gt.Span, fmt.Sprintf("invalid type annotation %q in @let %s", rawType, name))
			p.consumeRestOfLet()
			return nil
		}
		typeExpr = normType
	} else if hasColon {
		p.addDiag(colonSpan, fmt.Sprintf("empty type annotation after ':' in @let %s", name))
		p.consumeRestOfLet()
		return nil
	}

	if p.peek().Kind != TokAssign || p.peek().Flags&TokenFlagNewlineBefore != 0 {
		p.addDiag(Span{Start: dirTok.Span.Start, End: nameTok.Span.End}, fmt.Sprintf("expected '=' after @let %s", name))
		p.consumeRestOfLet()
		return nil
	}
	eqTok := p.next()

	if p.peek().Kind != TokGoExpr {
		p.addDiag(eqTok.Span, fmt.Sprintf("empty initializer expression in @let %s", name))
		return nil
	}
	exprTok := p.next()
	endOff := exprTok.Span.End
	if p.peek().Kind == TokSemi {
		endOff = p.next().Span.End
	}
	if exprTok.Flags&TokenFlagUnterminated != 0 {
		p.addDiag(exprTok.Span, fmt.Sprintf("unclosed delimiter in @let %s expression", name))
		return nil
	}
	expr := strings.TrimSpace(string(exprTok.Span.Slice(p.src)))
	if expr == "" {
		p.addDiag(eqTok.Span, fmt.Sprintf("empty initializer expression in @let %s", name))
		return nil
	}
	return &LetNode{
		Name:        name,
		TypeExpr:    typeExpr,
		Expr:        expr,
		Pos:         pos,
		KeywordSpan: dirTok.Span,
		NameSpan:    nameTok.Span,
		TypeSpan:    typeSpan,
		ExprSpan:    exprTok.Span,
		Span:        Span{Start: dirTok.Span.Start, End: endOff},
	}
}

func normalizeTypeParamsDecl(tp string) string {
	parts := splitTopLevel(tp, ',')
	var clean []string
	for _, part := range parts {
		s := strings.Join(strings.Fields(part), " ")
		if s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	return "[" + strings.Join(clean, ", ") + "]"
}

func extractTypeParamNames(tp string) string {
	parts := splitTopLevel(tp, ',')
	var names []string
	for _, part := range parts {
		f := strings.Fields(strings.TrimSpace(part))
		if len(f) > 0 {
			names = append(names, f[0])
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "[" + strings.Join(names, ", ") + "]"
}

func isValidParamIdent(s string) bool {
	if s == "" {
		return false
	}
	switch s {
	case "func", "map", "chan", "struct", "interface", "type":
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if i == 0 && ch >= '0' && ch <= '9' {
			return false
		}
		if !isIdentChar(ch) {
			return false
		}
	}
	return true
}

func isValidLetIdent(s string) bool {
	if s == "" || s == "_" {
		return false
	}
	switch s {
	case "break", "case", "chan", "const", "continue", "default", "defer",
		"else", "fallthrough", "for", "func", "go", "goto", "if", "import",
		"interface", "map", "package", "range", "return", "select", "struct",
		"switch", "type", "var":
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if i == 0 && ch >= '0' && ch <= '9' {
			return false
		}
		if !isIdentChar(ch) {
			return false
		}
	}
	return true
}

func isValidGoLetTypeExpr(typeSrc string) (string, bool) {
	if typeSrc == "" {
		return "", false
	}
	fset := token.NewFileSet()
	af, err := goparser.ParseFile(fset, "", "package p\nvar _ "+typeSrc+"\n", 0)
	if err != nil || len(af.Decls) != 1 {
		return "", false
	}
	gd, ok := af.Decls[0].(*ast.GenDecl)
	if !ok || len(gd.Specs) != 1 {
		return "", false
	}
	vs, ok := gd.Specs[0].(*ast.ValueSpec)
	if !ok || vs.Type == nil || len(vs.Values) != 0 {
		return "", false
	}
	return formatGoTypeAST(fset, vs.Type), true
}
