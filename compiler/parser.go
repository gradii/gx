package compiler

import (
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"strconv"
	"strings"
)

type parser struct {
	filename string
	src      string
	idx      int
	line     int
	lineBase int
}

// Parse parses a .gx source string into a FileAST.
func Parse(filename, src string) (*FileAST, error) {
	p := &parser{
		filename: filename,
		src:      src,
		line:     1,
	}
	return p.parseFile()
}

func (p *parser) pos() Pos {
	return Pos{Offset: p.idx, Line: p.line, Col: p.idx - p.lineBase + 1}
}

func (p *parser) advance(n int) {
	for k := 0; k < n && p.idx < len(p.src); k++ {
		if p.src[p.idx] == '\n' {
			p.line++
			p.lineBase = p.idx + 1
		}
		p.idx++
	}
}

func (p *parser) skipWSAndComments() {
	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			p.advance(1)
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '/' {
			for p.idx < len(p.src) && p.src[p.idx] != '\n' {
				p.advance(1)
			}
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '*' {
			p.advance(2)
			for p.idx+1 < len(p.src) && !(p.src[p.idx] == '*' && p.src[p.idx+1] == '/') {
				p.advance(1)
			}
			p.advance(2)
			continue
		}
		if p.idx+3 < len(p.src) && p.src[p.idx:p.idx+4] == "<!--" {
			p.advance(4)
			for p.idx+2 < len(p.src) && p.src[p.idx:p.idx+3] != "-->" {
				p.advance(1)
			}
			p.advance(3)
			continue
		}
		break
	}
}

// skipTopLevelCollectingDoc skips whitespace and comments between top-level declarations,
// returning contiguous `//` doc comment lines immediately attached (no intervening blank line)
// to the next declaration.
func (p *parser) skipTopLevelCollectingDoc() []string {
	var doc []string
	newlinesSinceComment := 0
	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			p.advance(1)
			continue
		}
		if ch == '\n' {
			newlinesSinceComment++
			if newlinesSinceComment > 1 {
				doc = nil
			}
			p.advance(1)
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '/' {
			start := p.idx
			for p.idx < len(p.src) && p.src[p.idx] != '\n' {
				p.advance(1)
			}
			lineText := strings.TrimRight(p.src[start:p.idx], "\r \t")
			doc = append(doc, lineText)
			newlinesSinceComment = 0
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '*' {
			doc = nil
			p.advance(2)
			for p.idx+1 < len(p.src) && !(p.src[p.idx] == '*' && p.src[p.idx+1] == '/') {
				p.advance(1)
			}
			p.advance(2)
			continue
		}
		if p.idx+3 < len(p.src) && p.src[p.idx:p.idx+4] == "<!--" {
			doc = nil
			p.advance(4)
			for p.idx+2 < len(p.src) && p.src[p.idx:p.idx+3] != "-->" {
				p.advance(1)
			}
			p.advance(3)
			continue
		}
		break
	}
	return doc
}

func (p *parser) hasPrefix(s string) bool {
	return strings.HasPrefix(p.src[p.idx:], s)
}

func (p *parser) matchKeyword(kw string) bool {
	if !p.hasPrefix(kw) {
		return false
	}
	end := p.idx + len(kw)
	if end < len(p.src) && isIdentChar(p.src[end]) {
		return false
	}
	p.advance(len(kw))
	return true
}

func (p *parser) readSimpleIdent() string {
	start := p.idx
	for p.idx < len(p.src) && isIdentChar(p.src[p.idx]) {
		p.advance(1)
	}
	return p.src[start:p.idx]
}

func isIdentChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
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

func (p *parser) parseFile() (*FileAST, error) {
	file := &FileAST{Filename: p.filename}
	p.skipWSAndComments()
	if !p.matchKeyword("package") {
		return nil, fmt.Errorf("%s:%d: expected `package <name>`", p.filename, p.line)
	}
	p.skipWSAndComments()
	file.Package = p.readSimpleIdent()
	if file.Package == "" {
		return nil, fmt.Errorf("%s:%d: empty package name", p.filename, p.line)
	}

	for {
		doc := p.skipTopLevelCollectingDoc()
		if p.idx >= len(p.src) {
			break
		}
		if p.matchKeyword("import") {
			imps, err := p.parseImports()
			if err != nil {
				return nil, err
			}
			file.Imports = append(file.Imports, imps...)
			continue
		}
		if p.matchKeyword("component") {
			comp, err := p.parseComponent(doc)
			if err != nil {
				return nil, err
			}
			file.Components = append(file.Components, comp)
			continue
		}
		return nil, fmt.Errorf("%s:%d: unexpected token near %q", p.filename, p.line, p.peekSnippet())
	}
	return file, nil
}

func (p *parser) peekSnippet() string {
	rem := p.src[p.idx:]
	if len(rem) > 32 {
		rem = rem[:32]
	}
	return rem
}

func (p *parser) parseImports() ([]ImportDecl, error) {
	p.skipWSAndComments()
	if p.idx < len(p.src) && p.src[p.idx] == '(' {
		p.advance(1)
		var list []ImportDecl
		for {
			p.skipWSAndComments()
			if p.idx >= len(p.src) {
				return nil, fmt.Errorf("%s:%d: unclosed import block", p.filename, p.line)
			}
			if p.src[p.idx] == ')' {
				p.advance(1)
				return list, nil
			}
			imp, err := p.parseSingleImport()
			if err != nil {
				return nil, err
			}
			list = append(list, imp)
		}
	}
	imp, err := p.parseSingleImport()
	if err != nil {
		return nil, err
	}
	return []ImportDecl{imp}, nil
}

func (p *parser) parseSingleImport() (ImportDecl, error) {
	p.skipWSAndComments()
	ln := p.line
	var alias string
	if p.idx < len(p.src) && p.src[p.idx] != '"' && p.src[p.idx] != '`' {
		if p.src[p.idx] == '.' {
			alias = "."
			p.advance(1)
		} else {
			alias = p.readSimpleIdent()
		}
		p.skipWSAndComments()
	}
	if p.idx >= len(p.src) || (p.src[p.idx] != '"' && p.src[p.idx] != '`') {
		return ImportDecl{}, fmt.Errorf("%s:%d: expected quoted import path", p.filename, ln)
	}
	lit, err := p.readQuotedString()
	if err != nil {
		return ImportDecl{}, err
	}
	return ImportDecl{Alias: alias, Path: lit, Line: ln}, nil
}

func (p *parser) readQuotedString() (string, error) {
	start := p.idx
	q := p.src[p.idx]
	p.advance(1)
	if q == '`' {
		for p.idx < len(p.src) {
			if p.src[p.idx] == '`' {
				p.advance(1)
				return strconv.Unquote(p.src[start:p.idx])
			}
			p.advance(1)
		}
		return "", fmt.Errorf("%s:%d: unterminated raw string literal", p.filename, p.line)
	}
	for p.idx < len(p.src) {
		if p.src[p.idx] == '\\' {
			p.advance(2)
			continue
		}
		if p.src[p.idx] == q {
			p.advance(1)
			return strconv.Unquote(p.src[start:p.idx])
		}
		p.advance(1)
	}
	return "", fmt.Errorf("%s:%d: unterminated string literal", p.filename, p.line)
}

func (p *parser) parseComponent(doc []string) (ComponentDecl, error) {
	comp := ComponentDecl{
		Comments: doc,
		Line:     p.line,
	}
	p.skipWSAndComments()

	// Optional receiver: `(u *UserCard)` or `(u *TSelect[T])`
	if p.idx < len(p.src) && p.src[p.idx] == '(' {
		recvRaw, err := p.readBalancedDelim('(', ')')
		if err != nil {
			return comp, err
		}
		fields := strings.Fields(recvRaw)
		if len(fields) >= 1 {
			comp.Receiver = fields[0]
		}
		p.skipWSAndComments()
	}
	if comp.Receiver == "" {
		comp.Receiver = "_c"
	}

	comp.Name = p.readSimpleIdent()
	if comp.Name == "" {
		return comp, fmt.Errorf("%s:%d: expected component name", p.filename, p.line)
	}
	p.skipWSAndComments()

	// Optional generic type parameters: `[T any, K comparable]`
	if p.idx < len(p.src) && p.src[p.idx] == '[' {
		tp, err := p.readBalancedDelim('[', ']')
		if err != nil {
			return comp, err
		}
		comp.TypeParams = normalizeTypeParamsDecl(tp)
		comp.TypeArgs = extractTypeParamNames(tp)
		p.skipWSAndComments()
	}

	// Parameter signature `(...)`
	if p.idx < len(p.src) && p.src[p.idx] == '(' {
		sigStartLine := p.line
		sigRaw, err := p.readBalancedDelim('(', ')')
		if err != nil {
			return comp, err
		}
		params, err := parseComponentParams(sigRaw, sigStartLine)
		if err != nil {
			return comp, formatFileLineErr(p.filename, comp.Line, err)
		}
		comp.Params = params
		p.skipWSAndComments()
	}

	// Optional `state` modifier before `{`
	if p.matchKeyword("state") {
		comp.HasState = true
		p.skipWSAndComments()
	}

	if p.idx >= len(p.src) || p.src[p.idx] != '{' {
		return comp, fmt.Errorf("%s:%d: expected '{' opening component %s", p.filename, p.line, comp.Name)
	}
	p.advance(1) // consume '{'

	nodes, styles, err := p.parseTemplateNodes(true, false, "")
	if err != nil {
		return comp, err
	}
	comp.Styles = styles
	comp.Body = nodes
	return comp, nil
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

func parseComponentParams(raw string, startLine int) ([]ParamDecl, error) {
	items := splitTopLevel(raw, ',')
	var out []ParamDecl
	curLine := startLine
	for _, item := range items {
		itemLine := curLine + countLeadingDeclLineOffset(item)
		curLine += strings.Count(item, "\n")
		s := strings.TrimSpace(stripCommentsPreserveNewlines(item))
		if s == "" {
			continue
		}
		switch {
		case strings.HasPrefix(s, "in ") || strings.HasPrefix(s, "in\t"):
			rest := strings.TrimSpace(s[2:])
			pd, err := parseInOrModelParam(ParamIn, rest, itemLine)
			if err != nil {
				return nil, &lineError{Line: itemLine, Msg: err.Error()}
			}
			out = append(out, pd)

		case strings.HasPrefix(s, "model ") || strings.HasPrefix(s, "model\t"):
			rest := strings.TrimSpace(s[5:])
			pd, err := parseInOrModelParam(ParamModel, rest, itemLine)
			if err != nil {
				return nil, &lineError{Line: itemLine, Msg: err.Error()}
			}
			out = append(out, pd)

		case strings.HasPrefix(s, "out ") || strings.HasPrefix(s, "out\t"):
			rest := strings.TrimSpace(s[3:])
			pd, err := parseOutParam(rest, itemLine)
			if err != nil {
				return nil, &lineError{Line: itemLine, Msg: err.Error()}
			}
			out = append(out, pd)

		case s == "slot" || strings.HasPrefix(s, "slot ") || strings.HasPrefix(s, "slot\t"):
			rest := strings.TrimSpace(strings.TrimPrefix(s, "slot"))
			pd, err := parseSlotParam(rest, itemLine)
			if err != nil {
				return nil, &lineError{Line: itemLine, Msg: err.Error()}
			}
			out = append(out, pd)

		default:
			return nil, &lineError{Line: itemLine, Msg: fmt.Sprintf("unknown component parameter %q (expected in, model, out, or slot)", s)}
		}
	}
	return out, nil
}

// countLeadingDeclLineOffset counts how many newlines precede the first non-comment token in item.
func countLeadingDeclLineOffset(item string) int {
	lines := 0
	i := 0
	for i < len(item) {
		ch := item[i]
		if ch == '\n' {
			lines++
			i++
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' {
			i++
			continue
		}
		if i+1 < len(item) && ch == '/' && item[i+1] == '/' {
			for i < len(item) && item[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(item) && ch == '/' && item[i+1] == '*' {
			i += 2
			for i+1 < len(item) && !(item[i] == '*' && item[i+1] == '/') {
				if item[i] == '\n' {
					lines++
				}
				i++
			}
			i += 2
			continue
		}
		break
	}
	return lines
}

func stripCommentsPreserveNewlines(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			q := ch
			b.WriteByte(ch)
			i++
			if q == '`' {
				for i < len(s) {
					b.WriteByte(s[i])
					if s[i] == '`' {
						i++
						break
					}
					i++
				}
				continue
			}
			for i < len(s) {
				b.WriteByte(s[i])
				if s[i] == '\\' && i+1 < len(s) {
					i++
					b.WriteByte(s[i])
					i++
					continue
				}
				if s[i] == q {
					i++
					break
				}
				i++
			}
			continue
		}
		if i+1 < len(s) && ch == '/' && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(s) && ch == '/' && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				if s[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			if i+1 < len(s) {
				i += 2
			}
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func parseInOrModelParam(kind ParamKind, rest string, line int) (ParamDecl, error) {
	var def string
	if eqIdx := indexTopLevelByte(rest, '='); eqIdx >= 0 {
		def = strings.TrimSpace(rest[eqIdx+1:])
		rest = strings.TrimSpace(rest[:eqIdx])
	}
	name, typ, has := strings.Cut(rest, ":")
	if !has {
		// Also support Go-style `Name Type` without colon.
		idx := strings.IndexAny(rest, " \t")
		if idx < 0 {
			return ParamDecl{}, fmt.Errorf("expected `Name: Type` in %q", rest)
		}
		name, typ = rest[:idx], rest[idx+1:]
	}
	return ParamDecl{
		Kind:        kind,
		Name:        strings.TrimSpace(name),
		TypeExpr:    strings.TrimSpace(typ),
		DefaultExpr: def,
		Line:        line,
	}, nil
}

func parseOutParam(rest string, line int) (ParamDecl, error) {
	pIdx := strings.IndexByte(rest, '(')
	if pIdx < 0 || !strings.HasSuffix(rest, ")") {
		return ParamDecl{Kind: ParamOut, Name: strings.TrimSpace(rest), Line: line}, nil
	}
	name := strings.TrimSpace(rest[:pIdx])
	argStr := strings.TrimSpace(rest[pIdx+1 : len(rest)-1])
	if argStr == "" {
		return ParamDecl{Kind: ParamOut, Name: name, Line: line}, nil
	}
	var argName, argType string
	if colonIdx := indexTopLevelByte(argStr, ':'); colonIdx >= 0 {
		argName = strings.TrimSpace(argStr[:colonIdx])
		argType = strings.TrimSpace(argStr[colonIdx+1:])
	} else {
		idx := strings.IndexAny(argStr, " \t")
		if idx > 0 && isValidParamIdent(strings.TrimSpace(argStr[:idx])) {
			argName = strings.TrimSpace(argStr[:idx])
			argType = strings.TrimSpace(argStr[idx+1:])
		} else {
			argType = argStr
		}
	}
	return ParamDecl{
		Kind:       ParamOut,
		Name:       name,
		OutArgName: argName,
		OutArgType: argType,
		Line:       line,
	}, nil
}

func parseSlotParam(rest string, line int) (ParamDecl, error) {
	if rest == "" {
		return ParamDecl{Kind: ParamSlot, Name: "Children", Line: line}, nil
	}
	pIdx := strings.IndexByte(rest, '(')
	if pIdx < 0 {
		return ParamDecl{Kind: ParamSlot, Name: rest, Line: line}, nil
	}
	name := strings.TrimSpace(rest[:pIdx])
	argStr := strings.TrimSpace(strings.TrimSuffix(rest[pIdx+1:], ")"))
	var argName, argType string
	if colonIdx := indexTopLevelByte(argStr, ':'); colonIdx >= 0 {
		argName = strings.TrimSpace(argStr[:colonIdx])
		argType = strings.TrimSpace(argStr[colonIdx+1:])
	} else {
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
	}, nil
}

func (p *parser) parseTemplateNodes(stopOnBrace bool, stopOnSwitchClause bool, closeTag string) ([]Node, []StyleRuleDecl, error) {
	var nodes []Node
	var styles []StyleRuleDecl

	for {
		p.skipWSAndComments()
		if p.idx >= len(p.src) {
			if closeTag != "" {
				return nil, nil, fmt.Errorf("%s:%d: unclosed tag <%s>", p.filename, p.line, closeTag)
			}
			return nil, nil, fmt.Errorf("%s:%d: unexpected EOF expecting '}'", p.filename, p.line)
		}
		if stopOnSwitchClause {
			if p.src[p.idx] == '}' || p.peekKeyword("@case") || p.peekKeyword("@default") {
				return nodes, styles, nil
			}
		}
		if stopOnBrace && p.src[p.idx] == '}' {
			p.advance(1)
			return nodes, styles, nil
		}
		if closeTag != "" && p.hasPrefix("</") {
			p.advance(2)
			gotClose := p.readTagName()
			p.skipWSAndComments()
			if p.idx >= len(p.src) || p.src[p.idx] != '>' {
				return nil, nil, fmt.Errorf("%s:%d: expected '>' closing </%s>", p.filename, p.line, gotClose)
			}
			p.advance(1)
			if gotClose != closeTag {
				return nil, nil, fmt.Errorf("%s:%d: mismatched closing tag </%s> (expected </%s>)", p.filename, p.line, gotClose, closeTag)
			}
			return nodes, styles, nil
		}

		if p.hasPrefix("<style>") {
			styleLine := p.line
			p.advance(len("<style>"))
			endIdx := strings.Index(p.src[p.idx:], "</style>")
			if endIdx < 0 {
				return nil, nil, fmt.Errorf("%s:%d: unclosed <style> block", p.filename, styleLine)
			}
			rawStyle := p.src[p.idx : p.idx+endIdx]
			p.advance(endIdx + len("</style>"))
			parsedRules, err := parseStyleBlock(rawStyle, styleLine)
			if err != nil {
				return nil, nil, formatFileLineErr(p.filename, styleLine, err)
			}
			styles = append(styles, parsedRules...)
			continue
		}

		if p.src[p.idx] == '@' {
			ctrlNode, err := p.parseControlFlow()
			if err != nil {
				return nil, nil, err
			}
			nodes = append(nodes, ctrlNode)
			continue
		}

		if p.src[p.idx] == '<' {
			elem, err := p.parseElement()
			if err != nil {
				return nil, nil, err
			}
			nodes = append(nodes, elem)
			continue
		}

		return nil, nil, fmt.Errorf("%s:%d: unexpected template content near %q", p.filename, p.line, p.peekSnippet())
	}
}

func (p *parser) peekKeyword(kw string) bool {
	if !p.hasPrefix(kw) {
		return false
	}
	end := p.idx + len(kw)
	if end < len(p.src) && isIdentChar(p.src[end]) {
		return false
	}
	return true
}

func (p *parser) readTagName() string {
	start := p.idx
	if p.idx < len(p.src) && p.src[p.idx] == ':' {
		p.advance(1) // Named slot tag `<:Header>`
	}
	for p.idx < len(p.src) && (isIdentChar(p.src[p.idx]) || p.src[p.idx] == '.') {
		p.advance(1)
	}
	return p.src[start:p.idx]
}

func (p *parser) parseElement() (*ElementNode, error) {
	pos := p.pos()
	p.advance(1) // '<'
	tag := p.readTagName()
	if tag == "" {
		return nil, fmt.Errorf("%s:%d: expected tag name after '<'", p.filename, pos.Line)
	}
	elem := &ElementNode{Tag: tag, Pos: pos}

	if p.idx < len(p.src) && p.src[p.idx] == '[' {
		ta, err := p.readBalancedDelim('[', ']')
		if err != nil {
			return nil, err
		}
		elem.TypeArgs = normalizeTypeParamsDecl(ta)
	}

	// Parse attributes until `/>` or `>`
	for {
		p.skipWSAndComments()
		if p.idx >= len(p.src) {
			return nil, fmt.Errorf("%s:%d: unclosed element <%s", p.filename, pos.Line, tag)
		}
		if p.hasPrefix("/>") {
			p.advance(2)
			return elem, nil
		}
		if p.src[p.idx] == '>' {
			p.advance(1)
			break
		}
		attr, err := p.parseAttr()
		if err != nil {
			return nil, err
		}
		elem.Attrs = append(elem.Attrs, attr)
	}

	children, _, err := p.parseTemplateNodes(false, false, tag)
	if err != nil {
		return nil, err
	}
	// Partition `<:SlotName>` children into elem.NamedSlots vs default elem.Children!
	for _, ch := range children {
		if subEl, ok := ch.(*ElementNode); ok && strings.HasPrefix(subEl.Tag, ":") {
			slotName := subEl.Tag[1:]
			var letVar string
			for _, a := range subEl.Attrs {
				if strings.HasPrefix(a.Name, "let:") {
					letVar = strings.TrimPrefix(a.Name, "let:")
				}
			}
			elem.NamedSlots = append(elem.NamedSlots, NamedSlotFill{
				Name:    slotName,
				LetVar:  letVar,
				Content: subEl.Children,
				Line:    subEl.Pos.Line,
			})
			continue
		}
		elem.Children = append(elem.Children, ch)
	}
	return elem, nil
}

func (p *parser) parseAttr() (AttrDecl, error) {
	pos := p.pos()
	start := p.idx
	if p.src[p.idx] == '@' {
		p.advance(1)
	}
	for p.idx < len(p.src) && (isIdentChar(p.src[p.idx]) || p.src[p.idx] == ':' || p.src[p.idx] == '-') {
		p.advance(1)
	}
	rawName := p.src[start:p.idx]
	if rawName == "" {
		return AttrDecl{}, fmt.Errorf("%s:%d: expected attribute name near %q", p.filename, pos.Line, p.peekSnippet())
	}

	p.skipWSAndComments()
	// Valueless boolean attribute (e.g. `disabled`, `let:row`)
	if p.idx >= len(p.src) || p.src[p.idx] != '=' {
		return AttrDecl{Kind: AttrStaticBool, Name: rawName, Value: "true", Pos: pos}, nil
	}
	p.advance(1) // '='
	p.skipWSAndComments()
	if p.idx >= len(p.src) {
		return AttrDecl{}, fmt.Errorf("%s:%d: missing value for attribute %s", p.filename, pos.Line, rawName)
	}

	var (
		val      string
		isBrace  bool
		isQuoted bool
		exprPos  Pos
	)
	if p.src[p.idx] == '{' {
		isBrace = true
		exprPos = p.pos()
		expr, err := p.readBalancedDelim('{', '}')
		if err != nil {
			return AttrDecl{}, err
		}
		val = strings.TrimSpace(expr)
	} else if p.src[p.idx] == '"' || p.src[p.idx] == '`' {
		isQuoted = true
		s, err := p.readQuotedString()
		if err != nil {
			return AttrDecl{}, err
		}
		val = s
	} else {
		vStart := p.idx
		for p.idx < len(p.src) && p.src[p.idx] != ' ' && p.src[p.idx] != '\t' &&
			p.src[p.idx] != '\r' && p.src[p.idx] != '\n' && p.src[p.idx] != '>' && !p.hasPrefix("/>") {
			p.advance(1)
		}
		val = p.src[vStart:p.idx]
	}

	if isBrace {
		pos = exprPos
	}

	switch {
	case rawName == "@transition":
		if !isBrace {
			return AttrDecl{}, fmt.Errorf("%s:%d: @transition without preset requires a Go expression @transition={...}", p.filename, pos.Line)
		}
		return AttrDecl{Kind: AttrTransition, Name: "", Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "@transition:"):
		return AttrDecl{Kind: AttrTransition, Name: strings.TrimPrefix(rawName, "@transition:"), Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "@tween:"):
		propName := strings.TrimPrefix(rawName, "@tween:")
		if propName == "" {
			return AttrDecl{}, fmt.Errorf("%s:%d: @tween: requires a target property name (e.g. @tween:value=\"200ms spring\")", p.filename, pos.Line)
		}
		return AttrDecl{Kind: AttrTween, Name: propName, Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "@"):
		return AttrDecl{Kind: AttrEvent, Name: rawName[1:], Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "model:"):
		return AttrDecl{Kind: AttrModel, Name: strings.TrimPrefix(rawName, "model:"), Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "class:"):
		return AttrDecl{Kind: AttrClassCond, Name: strings.TrimPrefix(rawName, "class:"), Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "raw:"):
		return AttrDecl{Kind: AttrRawProp, Name: strings.TrimPrefix(rawName, "raw:"), Value: val, Pos: pos}, nil
	case rawName == "ref":
		return AttrDecl{Kind: AttrRef, Name: "ref", Value: val, Pos: pos}, nil
	case isBrace:
		return AttrDecl{Kind: AttrExpr, Name: rawName, Value: val, Pos: pos}, nil
	case isQuoted:
		return AttrDecl{Kind: AttrStaticString, Name: rawName, Value: val, Pos: pos}, nil
	default:
		if val == "true" || val == "false" {
			return AttrDecl{Kind: AttrStaticBool, Name: rawName, Value: val, Pos: pos}, nil
		}
		if _, err := strconv.Atoi(val); err == nil {
			return AttrDecl{Kind: AttrStaticInt, Name: rawName, Value: val, Pos: pos}, nil
		}
		if _, err := strconv.ParseFloat(val, 64); err == nil {
			return AttrDecl{Kind: AttrStaticFloat, Name: rawName, Value: val, Pos: pos}, nil
		}
		return AttrDecl{Kind: AttrStaticString, Name: rawName, Value: val, Pos: pos}, nil
	}
}

func (p *parser) parseControlFlow() (Node, error) {
	pos := p.pos()
	switch {
	case p.matchKeyword("@if"):
		return p.parseIf(pos)
	case p.matchKeyword("@show"):
		node, err := p.parseIf(pos)
		if node != nil {
			node.Retain = true
			for _, branch := range node.Branches {
				if strings.TrimSpace(branch.Cond) == "" {
					return nil, fmt.Errorf("%s:%d: expected boolean condition for @show branch", p.filename, branch.Pos.Line)
				}
			}
		}
		return node, err
	case p.matchKeyword("@for"):
		return p.parseFor(pos)
	case p.matchKeyword("@switch"):
		return p.parseSwitch(pos)
	case p.matchKeyword("@key"):
		return p.parseKey(pos)
	case p.matchKeyword("@let"):
		return p.parseLet(pos)
	default:
		return nil, fmt.Errorf("%s:%d: unknown directive near %q", p.filename, pos.Line, p.peekSnippet())
	}
}

func (p *parser) readConditionUntilBrace() (string, error) {
	cond, delim, err := p.readConditionUntilBraceOrColon(false)
	if err != nil {
		return "", err
	}
	_ = delim
	return cond, nil
}

func (p *parser) readConditionUntilBraceOrColon(allowColon bool) (string, byte, error) {
	p.skipWSAndComments()
	start := p.idx
	depthParen, depthBracket := 0, 0
	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == '"' || ch == '\'' || ch == '`' {
			p.skipGoLiteral()
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '/' {
			for p.idx < len(p.src) && p.src[p.idx] != '\n' {
				p.advance(1)
			}
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '*' {
			p.advance(2)
			for p.idx+1 < len(p.src) && !(p.src[p.idx] == '*' && p.src[p.idx+1] == '/') {
				p.advance(1)
			}
			p.advance(2)
			continue
		}
		switch ch {
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			if depthParen == 0 && depthBracket == 0 {
				cond := strings.TrimSpace(p.src[start:p.idx])
				p.advance(1) // consume '{'
				return cond, '{', nil
			}
		case ':':
			if allowColon && depthParen == 0 && depthBracket == 0 {
				cond := strings.TrimSpace(p.src[start:p.idx])
				p.advance(1) // consume ':'
				return cond, ':', nil
			}
		}
		p.advance(1)
	}
	return "", 0, fmt.Errorf("%s:%d: expected '{' after directive condition", p.filename, p.line)
}

func (p *parser) parseIf(pos Pos) (*IfNode, error) {
	cond, err := p.readConditionUntilBrace()
	if err != nil {
		return nil, err
	}
	body, _, err := p.parseTemplateNodes(true, false, "")
	if err != nil {
		return nil, err
	}
	node := &IfNode{
		Pos:      pos,
		Branches: []IfBranch{{Cond: cond, Body: body, Pos: pos}},
	}
	for {
		savedIdx, savedLine, savedBase := p.idx, p.line, p.lineBase
		p.skipWSAndComments()
		if !p.matchKeyword("@else") {
			p.idx, p.line, p.lineBase = savedIdx, savedLine, savedBase
			break
		}
		ePos := p.pos()
		p.skipWSAndComments()
		if p.matchKeyword("if") {
			eCond, err := p.readConditionUntilBrace()
			if err != nil {
				return nil, err
			}
			eBody, _, err := p.parseTemplateNodes(true, false, "")
			if err != nil {
				return nil, err
			}
			node.Branches = append(node.Branches, IfBranch{Cond: eCond, Body: eBody, Pos: ePos})
			continue
		}
		if p.idx >= len(p.src) || p.src[p.idx] != '{' {
			return nil, fmt.Errorf("%s:%d: expected '{' after @else", p.filename, p.line)
		}
		p.advance(1)
		elseBody, _, err := p.parseTemplateNodes(true, false, "")
		if err != nil {
			return nil, err
		}
		node.ElseBody = elseBody
		break
	}
	return node, nil
}

func (p *parser) parseFor(pos Pos) (*ForNode, error) {
	p.skipWSAndComments()
	if p.idx >= len(p.src) || p.src[p.idx] != '(' {
		return nil, fmt.Errorf("%s:%d: expected `(` after @for, e.g. `@for (item of items; track item.ID)`", p.filename, pos.Line)
	}
	header, err := p.readBalancedDelim('(', ')')
	if err != nil {
		return nil, err
	}
	clauses := splitTopLevel(header, ';')
	if len(clauses) != 2 {
		return nil, fmt.Errorf("%s:%d: @for requires `(<item> of <sliceExpr>; track <keyExpr>)`, got `(%s)`", p.filename, pos.Line, header)
	}
	left := strings.TrimSpace(clauses[0])
	right := strings.TrimSpace(clauses[1])

	itemVar, itemsExpr, ok := splitKeywordPair(left, "of")
	if !ok || itemVar == "" || itemsExpr == "" {
		return nil, fmt.Errorf("%s:%d: expected `<item> of <sliceExpr>` in @for", p.filename, pos.Line)
	}
	if !strings.HasPrefix(right, "track") || len(right) <= 5 || (right[5] != ' ' && right[5] != '\t' && right[5] != '\n' && right[5] != '\r') {
		return nil, fmt.Errorf("%s:%d: expected `track <keyExpr>` after `;` in @for", p.filename, pos.Line)
	}
	trackExpr := strings.TrimSpace(right[5:])
	if trackExpr == "" {
		return nil, fmt.Errorf("%s:%d: empty `track` key expression in @for", p.filename, pos.Line)
	}

	p.skipWSAndComments()
	if p.idx >= len(p.src) || p.src[p.idx] != '{' {
		return nil, fmt.Errorf("%s:%d: expected '{' opening @for body", p.filename, p.line)
	}
	p.advance(1)
	body, _, err := p.parseTemplateNodes(true, false, "")
	if err != nil {
		return nil, err
	}

	fn := &ForNode{
		ItemVar:   itemVar,
		ItemsExpr: itemsExpr,
		TrackExpr: trackExpr,
		Body:      body,
		Pos:       pos,
	}

	savedIdx, savedLine, savedBase := p.idx, p.line, p.lineBase
	p.skipWSAndComments()
	if p.matchKeyword("@empty") {
		p.skipWSAndComments()
		if p.idx >= len(p.src) || p.src[p.idx] != '{' {
			return nil, fmt.Errorf("%s:%d: expected '{' after @empty", p.filename, p.line)
		}
		p.advance(1)
		emptyBody, _, err := p.parseTemplateNodes(true, false, "")
		if err != nil {
			return nil, err
		}
		fn.EmptyBody = emptyBody
	} else {
		p.idx, p.line, p.lineBase = savedIdx, savedLine, savedBase
	}
	return fn, nil
}

func splitKeywordPair(s, kw string) (string, string, bool) {
	i := 0
	for i < len(s) && isIdentChar(s[i]) {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	lhs := s[:i]
	rest := strings.TrimLeft(s[i:], " \t\r\n")
	if !strings.HasPrefix(rest, kw) || len(rest) <= len(kw) {
		return "", "", false
	}
	after := rest[len(kw)]
	if after != ' ' && after != '\t' && after != '\r' && after != '\n' {
		return "", "", false
	}
	rhs := strings.TrimSpace(rest[len(kw):])
	return lhs, rhs, true
}

func (p *parser) parseSwitch(pos Pos) (*SwitchNode, error) {
	expr, err := p.readConditionUntilBrace()
	if err != nil {
		return nil, err
	}
	sw := &SwitchNode{Expr: expr, Pos: pos}
	for {
		p.skipWSAndComments()
		if p.idx >= len(p.src) {
			return nil, fmt.Errorf("%s:%d: unclosed @switch", p.filename, pos.Line)
		}
		if p.src[p.idx] == '}' {
			p.advance(1)
			return sw, nil
		}
		cPos := p.pos()
		if p.matchKeyword("@case") {
			cExpr, delim, err := p.readConditionUntilBraceOrColon(true)
			if err != nil {
				return nil, err
			}
			var cBody []Node
			if delim == ':' {
				cBody, _, err = p.parseTemplateNodes(false, true, "")
			} else {
				cBody, _, err = p.parseTemplateNodes(true, false, "")
			}
			if err != nil {
				return nil, err
			}
			sw.Cases = append(sw.Cases, SwitchCase{Expr: cExpr, Body: cBody, Pos: cPos})
			continue
		}
		if p.matchKeyword("@default") {
			p.skipWSAndComments()
			if p.idx >= len(p.src) || (p.src[p.idx] != '{' && p.src[p.idx] != ':') {
				return nil, fmt.Errorf("%s:%d: expected '{' or ':' after @default", p.filename, p.line)
			}
			delim := p.src[p.idx]
			p.advance(1)
			var dBody []Node
			var err error
			if delim == ':' {
				dBody, _, err = p.parseTemplateNodes(false, true, "")
			} else {
				dBody, _, err = p.parseTemplateNodes(true, false, "")
			}
			if err != nil {
				return nil, err
			}
			sw.DefaultBody = dBody
			continue
		}
		return nil, fmt.Errorf("%s:%d: expected @case or @default inside @switch", p.filename, p.line)
	}
}

func (p *parser) parseKey(pos Pos) (*KeyNode, error) {
	expr, err := p.readConditionUntilBrace()
	if err != nil {
		return nil, err
	}
	body, _, err := p.parseTemplateNodes(true, false, "")
	if err != nil {
		return nil, err
	}
	return &KeyNode{KeyExpr: expr, Body: body, Pos: pos}, nil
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

func isGoLineContinuationByte(ch byte) bool {
	switch ch {
	case ',', '.', '+', '-', '*', '/', '%', '&', '|', '^', '=', '!', '<', '>', ':':
		return true
	default:
		return false
	}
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

func (p *parser) skipHorizontalWSAndInlineComments() {
	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			p.advance(1)
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '*' {
			end := strings.Index(p.src[p.idx+2:], "*/")
			if end >= 0 && !strings.Contains(p.src[p.idx+2:p.idx+2+end], "\n") {
				p.advance(end + 4)
				continue
			}
		}
		break
	}
}

func (p *parser) parseLet(pos Pos) (*LetNode, error) {
	p.skipWSAndComments()
	name := p.readSimpleIdent()
	if !isValidLetIdent(name) {
		return nil, fmt.Errorf("%s:%d: invalid @let variable name %q", p.filename, pos.Line, name)
	}
	p.skipHorizontalWSAndInlineComments()
	if p.hasPrefix(":=") {
		return nil, fmt.Errorf("%s:%d: expected '=' in @let %s declaration (use '@let %s = expr', not ':=')",
			p.filename, p.line, name, name)
	}
	var typeExpr string
	if p.idx >= len(p.src) || p.src[p.idx] == '\n' || p.src[p.idx] == ';' || p.hasPrefix("==") {
		return nil, fmt.Errorf("%s:%d: expected '=' after @let %s", p.filename, pos.Line, name)
	}
	if p.src[p.idx] != '=' {
		hasColon := false
		if p.src[p.idx] == ':' {
			hasColon = true
			p.advance(1)
			p.skipHorizontalWSAndInlineComments()
		}
		typeStart := p.idx
		dParen, dBrack, dBrace := 0, 0, 0
		foundEq := false
		for p.idx < len(p.src) {
			ch := p.src[p.idx]
			if ch == '"' || ch == '\'' || ch == '`' {
				p.skipGoLiteral()
				continue
			}
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				if p.hasPrefix(":=") {
					return nil, fmt.Errorf("%s:%d: expected '=' in @let %s declaration (use '@let %s = expr', not ':=')",
						p.filename, pos.Line, name, name)
				}
				if ch == '=' {
					if p.hasPrefix("==") {
						return nil, fmt.Errorf("%s:%d: expected '=' after @let %s", p.filename, pos.Line, name)
					}
					foundEq = true
					break
				}
				if ch == '\n' || ch == ';' || (ch == '<' && !p.hasPrefix("<-")) {
					return nil, fmt.Errorf("%s:%d: expected '=' after @let %s", p.filename, pos.Line, name)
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
					return nil, fmt.Errorf("%s:%d: expected '=' after @let %s", p.filename, pos.Line, name)
				}
				dBrace--
			}
			p.advance(1)
		}
		if !foundEq {
			return nil, fmt.Errorf("%s:%d: expected '=' after @let %s", p.filename, pos.Line, name)
		}
		rawType := strings.TrimSpace(p.src[typeStart:p.idx])
		if rawType == "" && hasColon {
			return nil, fmt.Errorf("%s:%d: empty type annotation after ':' in @let %s", p.filename, pos.Line, name)
		}
		normType, ok := isValidGoLetTypeExpr(rawType)
		if !ok {
			return nil, fmt.Errorf("%s:%d: invalid type annotation %q in @let %s", p.filename, pos.Line, rawType, name)
		}
		typeExpr = normType
	}
	p.advance(1) // consume '='

	expr, err := p.readLetExpr(pos.Line, name)
	if err != nil {
		return nil, err
	}
	if expr == "" {
		return nil, fmt.Errorf("%s:%d: empty initializer expression in @let %s", p.filename, pos.Line, name)
	}
	return &LetNode{Name: name, TypeExpr: typeExpr, Expr: expr, Pos: pos}, nil
}

func (p *parser) readLetExpr(declLine int, varName string) (string, error) {
	// Skip leading horizontal spaces/tabs (and comments); allow multiline RHS after '='.
	p.skipWSAndComments()
	start := p.idx
	dParen, dBrack, dBrace := 0, 0, 0
	var lastSig byte
	var prevSig byte

	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == '"' || ch == '\'' || ch == '`' {
			endQuote := ch
			p.skipGoLiteral()
			prevSig = lastSig
			lastSig = endQuote
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '/' {
			for p.idx < len(p.src) && p.src[p.idx] != '\n' {
				p.advance(1)
			}
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '*' {
			p.advance(2)
			for p.idx+1 < len(p.src) && !(p.src[p.idx] == '*' && p.src[p.idx+1] == '/') {
				p.advance(1)
			}
			p.advance(2)
			continue
		}

		if dParen == 0 && dBrack == 0 && dBrace == 0 {
			if ch == ';' {
				expr := strings.TrimSpace(p.src[start:p.idx])
				p.advance(1) // consume optional ';'
				return expr, nil
			}
			if ch == '}' {
				// Closing '}' of an enclosing single-line control-flow block (do NOT consume).
				return strings.TrimSpace(p.src[start:p.idx]), nil
			}
			if ch == '\n' {
				isIncDec := (lastSig == '+' && prevSig == '+') || (lastSig == '-' && prevSig == '-')
				if lastSig != 0 && (isIncDec || !isGoLineContinuationByte(lastSig)) {
					expr := strings.TrimSpace(p.src[start:p.idx])
					p.advance(1)
					return expr, nil
				}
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
			}
		}
		if ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
			prevSig = lastSig
			lastSig = ch
		}
		p.advance(1)
	}
	if dParen != 0 || dBrack != 0 || dBrace != 0 {
		return "", fmt.Errorf("%s:%d: unclosed delimiter in @let %s expression", p.filename, declLine, varName)
	}
	return strings.TrimSpace(p.src[start:p.idx]), nil
}

func (p *parser) skipGoLiteral() {
	q := p.src[p.idx]
	p.advance(1)
	if q == '`' {
		for p.idx < len(p.src) {
			if p.src[p.idx] == '`' {
				p.advance(1)
				return
			}
			p.advance(1)
		}
		return
	}
	for p.idx < len(p.src) {
		if p.src[p.idx] == '\\' {
			p.advance(2)
			continue
		}
		if p.src[p.idx] == q {
			p.advance(1)
			return
		}
		p.advance(1)
	}
}

func (p *parser) readBalancedDelim(openCh, closeCh byte) (string, error) {
	startLine := p.line
	p.advance(1) // consume openCh
	contentStart := p.idx
	depth := 1
	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == '"' || ch == '\'' || ch == '`' {
			p.skipGoLiteral()
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '/' {
			for p.idx < len(p.src) && p.src[p.idx] != '\n' {
				p.advance(1)
			}
			continue
		}
		if p.idx+1 < len(p.src) && ch == '/' && p.src[p.idx+1] == '*' {
			p.advance(2)
			for p.idx+1 < len(p.src) && !(p.src[p.idx] == '*' && p.src[p.idx+1] == '/') {
				p.advance(1)
			}
			p.advance(2)
			continue
		}
		if ch == openCh {
			depth++
		} else if ch == closeCh {
			depth--
			if depth == 0 {
				content := p.src[contentStart:p.idx]
				p.advance(1)
				return content, nil
			}
		}
		p.advance(1)
	}
	return "", fmt.Errorf("%s:%d: unclosed '%c'", p.filename, startLine, openCh)
}

func readBalancedBraces(s string, openIdx int) (body string, lines int, nextIdx int, err error) {
	depth := 1
	i := openIdx + 1
	for i < len(s) {
		ch := s[i]
		if ch == '\n' {
			lines++
		}
		if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
			if depth == 0 {
				return s[openIdx+1 : i], lines, i + 1, nil
			}
		}
		i++
	}
	return "", lines, i, fmt.Errorf("unclosed '{'")
}

func skipStringOrCommentInSlice(s string, i int) int {
	ch := s[i]
	if ch == '"' || ch == '\'' || ch == '`' {
		q := ch
		i++
		if q == '`' {
			for i < len(s) {
				if s[i] == '`' {
					return i + 1
				}
				i++
			}
			return i
		}
		for i < len(s) {
			if s[i] == '\\' {
				i += 2
				continue
			}
			if s[i] == q {
				return i + 1
			}
			i++
		}
		return i
	}
	if i+1 < len(s) && ch == '/' && s[i+1] == '/' {
		for i < len(s) && s[i] != '\n' {
			i++
		}
		return i
	}
	if i+1 < len(s) && ch == '/' && s[i+1] == '*' {
		i += 2
		for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
			i++
		}
		if i+1 < len(s) {
			return i + 2
		}
		return len(s)
	}
	return -1
}

func splitTopLevel(s string, sep byte) []string {
	var out []string
	start := 0
	dParen, dBrack, dBrace := 0, 0, 0
	for i := 0; i < len(s); {
		if next := skipStringOrCommentInSlice(s, i); next >= 0 {
			i = next
			continue
		}
		switch s[i] {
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
		case sep:
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
		i++
	}
	out = append(out, s[start:])
	return out
}

func indexTopLevelByte(s string, target byte) int {
	dParen, dBrack, dBrace := 0, 0, 0
	for i := 0; i < len(s); {
		if next := skipStringOrCommentInSlice(s, i); next >= 0 {
			i = next
			continue
		}
		switch s[i] {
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
		case target:
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				return i
			}
		}
		i++
	}
	return -1
}
