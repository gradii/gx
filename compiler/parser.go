package compiler

import (
	"fmt"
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

func (p *parser) readIdent() string {
	start := p.idx
	for p.idx < len(p.src) && (isIdentChar(p.src[p.idx]) || p.src[p.idx] == '.' || p.src[p.idx] == '-') {
		p.advance(1)
	}
	return p.src[start:p.idx]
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
		p.skipWSAndComments()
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
			comp, err := p.parseComponent()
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
	if p.idx < len(p.src) && p.src[p.idx] != '"' {
		alias = p.readSimpleIdent()
		p.skipWSAndComments()
	}
	if p.idx >= len(p.src) || p.src[p.idx] != '"' {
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

func (p *parser) parseComponent() (ComponentDecl, error) {
	var comp ComponentDecl
	comp.Line = p.line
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
		comp.TypeParams = "[" + strings.TrimSpace(tp) + "]"
		comp.TypeArgs = extractTypeParamNames(tp)
		p.skipWSAndComments()
	}

	// Parameter signature `(...)`
	if p.idx < len(p.src) && p.src[p.idx] == '(' {
		sigRaw, err := p.readBalancedDelim('(', ')')
		if err != nil {
			return comp, err
		}
		params, err := parseComponentParams(sigRaw, comp.Line)
		if err != nil {
			return comp, fmt.Errorf("%s:%d (%s): %w", p.filename, comp.Line, comp.Name, err)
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

	nodes, styles, err := p.parseTemplateNodes(true, "")
	if err != nil {
		return comp, err
	}
	comp.Styles = styles
	comp.Body = nodes
	return comp, nil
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

func parseComponentParams(raw string, line int) ([]ParamDecl, error) {
	items := splitTopLevel(raw, ',')
	var out []ParamDecl
	for _, item := range items {
		s := strings.TrimSpace(stripLineComments(item))
		if s == "" {
			continue
		}
		switch {
		case strings.HasPrefix(s, "in "):
			rest := strings.TrimSpace(s[3:])
			pd, err := parseInOrModelParam(ParamIn, rest, line)
			if err != nil {
				return nil, err
			}
			out = append(out, pd)

		case strings.HasPrefix(s, "model "):
			rest := strings.TrimSpace(s[6:])
			pd, err := parseInOrModelParam(ParamModel, rest, line)
			if err != nil {
				return nil, err
			}
			out = append(out, pd)

		case strings.HasPrefix(s, "out "):
			rest := strings.TrimSpace(s[4:])
			pd, err := parseOutParam(rest, line)
			if err != nil {
				return nil, err
			}
			out = append(out, pd)

		case s == "slot" || strings.HasPrefix(s, "slot "):
			rest := strings.TrimSpace(strings.TrimPrefix(s, "slot"))
			pd, err := parseSlotParam(rest, line)
			if err != nil {
				return nil, err
			}
			out = append(out, pd)

		default:
			return nil, fmt.Errorf("unknown component parameter %q (expected in, model, out, or slot)", s)
		}
	}
	return out, nil
}

func stripLineComments(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if idx := strings.Index(l, "//"); idx >= 0 {
			lines[i] = l[:idx]
		}
	}
	return strings.Join(lines, " ")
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
	if n, t, ok := strings.Cut(argStr, ":"); ok {
		argName, argType = strings.TrimSpace(n), strings.TrimSpace(t)
	} else {
		idx := strings.IndexAny(argStr, " \t")
		if idx < 0 {
			argType = argStr
		} else {
			argName, argType = strings.TrimSpace(argStr[:idx]), strings.TrimSpace(argStr[idx+1:])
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
	if n, t, ok := strings.Cut(argStr, ":"); ok {
		argName, argType = strings.TrimSpace(n), strings.TrimSpace(t)
	} else {
		idx := strings.IndexAny(argStr, " \t")
		if idx >= 0 {
			argName, argType = strings.TrimSpace(argStr[:idx]), strings.TrimSpace(argStr[idx+1:])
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

func (p *parser) parseTemplateNodes(stopOnBrace bool, closeTag string) ([]Node, []StyleRuleDecl, error) {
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
				return nil, nil, fmt.Errorf("%s: %w", p.filename, err)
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
		elem.TypeArgs = "[" + strings.TrimSpace(ta) + "]"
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

	children, _, err := p.parseTemplateNodes(false, tag)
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

	var val string
	var isBrace bool
	var exprPos Pos
	if p.src[p.idx] == '{' {
		isBrace = true
		exprPos = p.pos()
		expr, err := p.readBalancedDelim('{', '}')
		if err != nil {
			return AttrDecl{}, err
		}
		val = strings.TrimSpace(expr)
	} else if p.src[p.idx] == '"' {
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
	case strings.HasPrefix(rawName, "@transition:"):
		return AttrDecl{Kind: AttrTransition, Name: strings.TrimPrefix(rawName, "@transition:"), Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "@"):
		return AttrDecl{Kind: AttrEvent, Name: rawName[1:], Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "model:"):
		return AttrDecl{Kind: AttrModel, Name: strings.TrimPrefix(rawName, "model:"), Value: val, Pos: pos}, nil
	case strings.HasPrefix(rawName, "class:"):
		return AttrDecl{Kind: AttrClassCond, Name: strings.TrimPrefix(rawName, "class:"), Value: val, Pos: pos}, nil
	case rawName == "ref":
		return AttrDecl{Kind: AttrRef, Name: "ref", Value: val, Pos: pos}, nil
	case isBrace:
		return AttrDecl{Kind: AttrExpr, Name: rawName, Value: val, Pos: pos}, nil
	default:
		// Classify static literal
		if p.src[pos.Offset] != '"' && (val == "true" || val == "false") {
			return AttrDecl{Kind: AttrStaticBool, Name: rawName, Value: val, Pos: pos}, nil
		}
		if _, err := strconv.Atoi(val); err == nil && !strings.Contains(p.src[start:p.idx], `"`) {
			return AttrDecl{Kind: AttrStaticInt, Name: rawName, Value: val, Pos: pos}, nil
		}
		if _, err := strconv.ParseFloat(val, 64); err == nil && !strings.Contains(p.src[start:p.idx], `"`) {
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
	case p.matchKeyword("@for"):
		return p.parseFor(pos)
	case p.matchKeyword("@switch"):
		return p.parseSwitch(pos)
	case p.matchKeyword("@key"):
		return p.parseKey(pos)
	default:
		return nil, fmt.Errorf("%s:%d: unknown directive near %q", p.filename, pos.Line, p.peekSnippet())
	}
}

func (p *parser) readConditionUntilBrace() (string, error) {
	p.skipWSAndComments()
	start := p.idx
	depthParen, depthBracket := 0, 0
	for p.idx < len(p.src) {
		ch := p.src[p.idx]
		if ch == '"' || ch == '\'' || ch == '`' {
			p.skipGoLiteral()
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
				// Disambiguate struct literal `Foo{}` vs opening block `{` by checking trailing whitespace/newline.
				cond := strings.TrimSpace(p.src[start:p.idx])
				p.advance(1) // consume '{'
				return cond, nil
			}
		}
		p.advance(1)
	}
	return "", fmt.Errorf("%s:%d: expected '{' after directive condition", p.filename, p.line)
}

func (p *parser) parseIf(pos Pos) (*IfNode, error) {
	cond, err := p.readConditionUntilBrace()
	if err != nil {
		return nil, err
	}
	body, _, err := p.parseTemplateNodes(true, "")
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
			eBody, _, err := p.parseTemplateNodes(true, "")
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
		elseBody, _, err := p.parseTemplateNodes(true, "")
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
	left, right, hasSemi := strings.Cut(header, ";")
	if !hasSemi {
		return nil, fmt.Errorf("%s:%d: @for requires `; track <keyExpr>` in `(%s)`", p.filename, pos.Line, header)
	}
	ofIdx := strings.Index(left, " of ")
	if ofIdx < 0 {
		return nil, fmt.Errorf("%s:%d: expected `<item> of <sliceExpr>` in @for", p.filename, pos.Line)
	}
	itemVar := strings.TrimSpace(left[:ofIdx])
	itemsExpr := strings.TrimSpace(left[ofIdx+4:])
	right = strings.TrimSpace(right)
	if !strings.HasPrefix(right, "track ") {
		return nil, fmt.Errorf("%s:%d: expected `track <keyExpr>` after `;` in @for", p.filename, pos.Line)
	}
	trackExpr := strings.TrimSpace(strings.TrimPrefix(right, "track "))

	p.skipWSAndComments()
	if p.idx >= len(p.src) || p.src[p.idx] != '{' {
		return nil, fmt.Errorf("%s:%d: expected '{' opening @for body", p.filename, p.line)
	}
	p.advance(1)
	body, _, err := p.parseTemplateNodes(true, "")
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
		emptyBody, _, err := p.parseTemplateNodes(true, "")
		if err != nil {
			return nil, err
		}
		fn.EmptyBody = emptyBody
	} else {
		p.idx, p.line, p.lineBase = savedIdx, savedLine, savedBase
	}
	return fn, nil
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
			cExpr, err := p.readConditionUntilBrace()
			if err != nil {
				return nil, err
			}
			cBody, _, err := p.parseTemplateNodes(true, "")
			if err != nil {
				return nil, err
			}
			sw.Cases = append(sw.Cases, SwitchCase{Expr: cExpr, Body: cBody, Pos: cPos})
			continue
		}
		if p.matchKeyword("@default") {
			p.skipWSAndComments()
			if p.idx >= len(p.src) || p.src[p.idx] != '{' {
				return nil, fmt.Errorf("%s:%d: expected '{' after @default", p.filename, p.line)
			}
			p.advance(1)
			dBody, _, err := p.parseTemplateNodes(true, "")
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
	body, _, err := p.parseTemplateNodes(true, "")
	if err != nil {
		return nil, err
	}
	return &KeyNode{KeyExpr: expr, Body: body, Pos: pos}, nil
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

func splitTopLevel(s string, sep byte) []string {
	var out []string
	start := 0
	dParen, dBrack, dBrace := 0, 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			dParen++
		case ')':
			dParen--
		case '[':
			dBrack++
		case ']':
			dBrack--
		case '{':
			dBrace++
		case '}':
			dBrace--
		case sep:
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func indexTopLevelByte(s string, target byte) int {
	dParen, dBrack, dBrace := 0, 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			dParen++
		case ')':
			dParen--
		case '[':
			dBrack++
		case ']':
			dBrack--
		case '{':
			dBrace++
		case '}':
			dBrace--
		case target:
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				return i
			}
		}
	}
	return -1
}
