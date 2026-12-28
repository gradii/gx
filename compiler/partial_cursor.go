// New code (no direct C# counterpart): lexical cursor-zone classifier for gx lsp
// completion / hover, robust against incomplete buffers.

package compiler

import "strings"

// CursorZone classifies what kind of .gx syntax surrounds an editor cursor.
type CursorZone uint8

const (
	// ZoneTopLevel: outside any component (package/import header, between
	// components), inside a comment, or - when CursorContext.Component is non-nil -
	// the template body between nodes (EnclosingTag = innermost open tag).
	ZoneTopLevel CursorZone = iota
	// ZoneComponentParams: inside a `component (recv) Name[T](...) state` header.
	ZoneComponentParams
	// ZoneStyleSelector: `<style>` selector position (`.cla|`, Prefix without the
	// dot) or, with AttrName "&", a nested pseudo-state (`&:ho|`, Prefix "ho").
	ZoneStyleSelector
	// ZoneStylePropKey: `<style>` property key inside a rule (`pad|`).
	ZoneStylePropKey
	// ZoneStylePropValue: `<style>` property value; AttrName = key, Prefix = the
	// value token being typed (`$accent.pr`, `#FF`).
	ZoneStylePropValue
	// ZoneTagOpen: element tag name after `<` (`<tkit.|`, Prefix "tkit.").
	ZoneTagOpen
	// ZoneClosingTag: `</Na|`; EnclosingTag = the innermost open tag to close.
	ZoneClosingTag
	// ZoneNamedSlotTag: `<:Ba|`; Prefix = slot name typed after ':',
	// ParentCompTag = the component whose slot is being filled.
	ZoneNamedSlotTag
	// ZoneAttrName: attribute position inside a start tag (`<Button @Cl|`).
	ZoneAttrName
	// ZoneAttrValue: quoted / bare attribute value (`class="ba|"`); AttrName set.
	ZoneAttrValue
	// ZoneDirectiveHeader: a control-flow keyword being typed (`@fo|`, Prefix
	// includes '@'), or the variable name of `@let` (AttrName "@let").
	ZoneDirectiveHeader
	// ZoneGoExpr: inside an embedded Go expression: `{...}` attribute values
	// (AttrName = attribute) or directive headers (AttrName = "@if", "@else if",
	// "@for", "@switch", "@case", "@key", "@let"). Prefix = selector chain before
	// the cursor (`u.`, `u.Na`, `$ev`).
	ZoneGoExpr
)

// LocalBinding is a template-local variable visible at the cursor.
type LocalBinding struct {
	Name   string
	Detail string // type or origin, e.g. "int", "item of u.rows()", "payload of @KeyDown"
	Line   int    // 1-based declaration line
}

// CursorContext describes the syntax surrounding a cursor offset.
type CursorContext struct {
	Zone          CursorZone
	Component     *ComponentDecl
	EnclosingTag  string // tag whose attribute/children the cursor is in ("style" in <style>)
	ParentCompTag string // nearest enclosing non-named-slot element tag
	AttrName      string
	Prefix        string
	LocalVars     []LocalBinding // innermost first; `$event` first inside @Event handlers
}

// ClassifyCursor classifies byteOffset in src (a possibly incomplete .gx buffer).
// ast (optional, e.g. from ParseRecover) supplies CursorContext.Component.
func ClassifyCursor(src []byte, ast *FileAST, byteOffset int) CursorContext {
	if byteOffset < 0 {
		byteOffset = 0
	}
	if byteOffset > len(src) {
		byteOffset = len(src)
	}
	var ctx CursorContext
	spans := findComponentSpans(string(src))
	var sp *compSpan
	for k := range spans {
		last := k == len(spans)-1
		if byteOffset >= spans[k].kwStart && (byteOffset < spans[k].end || (last && byteOffset <= spans[k].end)) {
			sp = &spans[k]
			break
		}
	}
	if sp == nil {
		ctx.Zone = ZoneTopLevel
		ctx.Prefix = wordBefore(src, byteOffset, 0)
		return ctx
	}
	if ast != nil {
		for k := range ast.Components {
			if ast.Components[k].Line == sp.line {
				ctx.Component = &ast.Components[k]
				break
			}
		}
	}
	s := &cursorScanner{src: src, cur: byteOffset, end: sp.end, ctx: &ctx}
	s.scanComponent(sp.kwStart)
	return ctx
}

type cursorFrame struct {
	isTag    bool
	tag      string
	bindings []LocalBinding
}

type cursorScanner struct {
	src    []byte
	cur    int
	end    int
	frames []cursorFrame
	ctx    *CursorContext
}

func (s *cursorScanner) lineOf(off int) int { return lineAtOffset(s.src, off) }

func (s *cursorScanner) hasPrefixAt(i int, p string) bool {
	return i+len(p) <= len(s.src) && string(s.src[i:i+len(p)]) == p
}

func (s *cursorScanner) scanComponent(kwStart int) {
	i := kwStart + len("component")
	depth := 0
	for i < s.cur {
		ch := s.src[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			j := skipLiteralBytes(s.src, i)
			if s.cur < j {
				break
			}
			i = j
			continue
		}
		if s.hasPrefixAt(i, "//") {
			j := lineEndAt(s.src, i)
			if s.cur <= j {
				s.ctx.Zone = ZoneTopLevel
				return
			}
			i = j
			continue
		}
		switch ch {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '{':
			if depth == 0 {
				s.frames = []cursorFrame{{}}
				s.scanTemplate(i + 1)
				return
			}
		}
		i++
	}
	s.ctx.Zone = ZoneComponentParams
	s.ctx.Prefix = wordBefore(s.src, s.cur, kwStart)
}

func (s *cursorScanner) scanTemplate(i int) {
	for {
		if i >= s.cur {
			s.bodyZone()
			return
		}
		ch := s.src[i]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n':
			i++
		case s.hasPrefixAt(i, "//"):
			j := lineEndAt(s.src, i)
			if s.cur <= j {
				s.commentZone()
				return
			}
			i = j
		case s.hasPrefixAt(i, "/*"):
			j := indexFrom(s.src, i+2, "*/")
			if j < 0 {
				j = len(s.src)
			} else {
				j += 2
			}
			if s.cur < j {
				s.commentZone()
				return
			}
			i = j
		case s.hasPrefixAt(i, "<!--"):
			j := indexFrom(s.src, i+4, "-->")
			if j < 0 {
				j = len(s.src)
			} else {
				j += 3
			}
			if s.cur < j {
				s.commentZone()
				return
			}
			i = j
		case s.hasPrefixAt(i, "<style>"):
			bodyStart := i + len("<style>")
			if s.cur < bodyStart {
				s.tagNameZone(ZoneTagOpen, string(s.src[i+1:s.cur]))
				return
			}
			end := indexFrom(s.src, bodyStart, "</style>")
			if end < 0 || s.cur <= end {
				s.styleZone(bodyStart)
				return
			}
			i = end + len("</style>")
		case s.hasPrefixAt(i, "</"):
			next, done := s.closingTag(i)
			if done {
				return
			}
			i = next
		case ch == '<':
			next, done := s.openTag(i)
			if done {
				return
			}
			i = next
		case ch == '@':
			next, done := s.directive(i)
			if done {
				return
			}
			i = next
		case ch == '}':
			if s.popBlock() {
				// component body closed before the cursor
				s.ctx.Zone = ZoneTopLevel
				s.ctx.Component = nil
				s.ctx.LocalVars = nil
				s.ctx.Prefix = wordBefore(s.src, s.cur, i+1)
				return
			}
			i++
		default:
			i++
		}
	}
}

// popBlock pops tag frames down to and including the innermost block frame;
// it reports whether the component frame itself was closed.
func (s *cursorScanner) popBlock() bool {
	for len(s.frames) > 0 {
		f := s.frames[len(s.frames)-1]
		s.frames = s.frames[:len(s.frames)-1]
		if !f.isTag {
			return len(s.frames) == 0
		}
	}
	return true
}

func (s *cursorScanner) innermostTag() string {
	for k := len(s.frames) - 1; k >= 0; k-- {
		if s.frames[k].isTag {
			return s.frames[k].tag
		}
	}
	return ""
}

func (s *cursorScanner) parentComp() string {
	for k := len(s.frames) - 1; k >= 0; k-- {
		if s.frames[k].isTag && !strings.HasPrefix(s.frames[k].tag, ":") {
			return s.frames[k].tag
		}
	}
	return ""
}

func (s *cursorScanner) locals() []LocalBinding {
	var out []LocalBinding
	seen := make(map[string]bool)
	for k := len(s.frames) - 1; k >= 0; k-- {
		b := s.frames[k].bindings
		for j := len(b) - 1; j >= 0; j-- {
			if !seen[b[j].Name] {
				seen[b[j].Name] = true
				out = append(out, b[j])
			}
		}
	}
	return out
}

func (s *cursorScanner) fill(zone CursorZone, enclosing, attr, prefix string) {
	s.ctx.Zone = zone
	s.ctx.EnclosingTag = enclosing
	s.ctx.ParentCompTag = s.parentComp()
	s.ctx.AttrName = attr
	s.ctx.Prefix = prefix
	s.ctx.LocalVars = s.locals()
}

func (s *cursorScanner) bodyZone() {
	s.fill(ZoneTopLevel, s.innermostTag(), "", wordBefore(s.src, s.cur, 0))
}

func (s *cursorScanner) commentZone() {
	s.fill(ZoneTopLevel, s.innermostTag(), "", "")
}

func (s *cursorScanner) tagNameZone(zone CursorZone, prefix string) {
	s.fill(zone, s.innermostTag(), "", prefix)
}

func (s *cursorScanner) goExprZone(enclosing, attr string, exprStart int, extra ...LocalBinding) {
	s.fill(ZoneGoExpr, enclosing, attr, goPrefixBefore(s.src, exprStart, s.cur))
	if len(extra) > 0 {
		s.ctx.LocalVars = append(append([]LocalBinding(nil), extra...), s.ctx.LocalVars...)
	}
}

func (s *cursorScanner) closingTag(i int) (int, bool) {
	if s.cur < i+2 { // cursor between '<' and '/'
		s.tagNameZone(ZoneTagOpen, "")
		return 0, true
	}
	j := i + 2
	for j < len(s.src) && isTagNameChar(s.src[j]) {
		j++
	}
	name := string(s.src[i+2 : j])
	if s.cur <= j {
		s.fill(ZoneClosingTag, s.innermostTag(), "", string(s.src[i+2:s.cur]))
		return 0, true
	}
	k := j
	for k < len(s.src) && s.src[k] != '>' && s.src[k] != '\n' && s.src[k] != '<' {
		k++
	}
	if s.cur <= k {
		s.fill(ZoneClosingTag, s.innermostTag(), "", name)
		return 0, true
	}
	for f := len(s.frames) - 1; f >= 0 && s.frames[f].isTag; f-- {
		if s.frames[f].tag == name {
			s.frames = s.frames[:f]
			break
		}
	}
	if k < len(s.src) && s.src[k] == '>' {
		k++
	}
	return k, false
}

func (s *cursorScanner) openTag(i int) (int, bool) {
	nameStart := i + 1
	j := nameStart
	for j < len(s.src) && isTagNameChar(s.src[j]) {
		j++
	}
	name := string(s.src[nameStart:j])
	if s.cur <= j {
		typed := string(s.src[nameStart:s.cur])
		if strings.HasPrefix(typed, ":") {
			s.tagNameZone(ZoneNamedSlotTag, typed[1:])
		} else {
			s.tagNameZone(ZoneTagOpen, typed)
		}
		return 0, true
	}
	if j < len(s.src) && s.src[j] == '[' {
		close, _ := matchDelimBytes(s.src, j, '[', ']')
		if s.cur <= close {
			s.goExprZone(name, "", j+1)
			return 0, true
		}
		j = close + 1
	}
	frame := cursorFrame{isTag: true, tag: name}
	line := s.lineOf(i)
	for {
		for j < len(s.src) && isSpaceByte(s.src[j]) {
			j++
		}
		if s.cur <= j {
			s.fill(ZoneAttrName, name, "", "")
			return 0, true
		}
		if j >= len(s.src) {
			return j, false
		}
		c := s.src[j]
		switch {
		case s.hasPrefixAt(j, "/>"):
			return j + 2, false
		case c == '>':
			s.frames = append(s.frames, frame)
			return j + 1, false
		case c == '<' || c == '}':
			return j, false // unterminated start tag: abandon it
		case c == '@' && isDirectiveKeywordAt(s.src, j):
			return j, false
		case s.hasPrefixAt(j, "//"):
			e := lineEndAt(s.src, j)
			if s.cur <= e {
				s.commentZone()
				return 0, true
			}
			j = e
			continue
		}
		ns := j
		for j < len(s.src) && isAttrNameByte(s.src[j]) {
			j++
		}
		if j == ns {
			j++
			continue
		}
		aname := string(s.src[ns:j])
		if s.cur <= j {
			s.fill(ZoneAttrName, name, "", string(s.src[ns:s.cur]))
			return 0, true
		}
		k := j
		for k < len(s.src) && isSpaceByte(s.src[k]) {
			k++
		}
		if k < len(s.src) && s.src[k] == '=' {
			j = k + 1
			for j < len(s.src) && (s.src[j] == ' ' || s.src[j] == '\t') {
				j++
			}
			if s.cur <= j {
				s.fill(ZoneAttrValue, name, aname, "")
				return 0, true
			}
			if j < len(s.src) {
				switch v := s.src[j]; {
				case v == '"' || v == '`':
					e := j + 1
					for e < len(s.src) && s.src[e] != v && (v == '`' || s.src[e] != '\n') {
						if s.src[e] == '\\' && v == '"' {
							e++
						}
						e++
					}
					if e > len(s.src) {
						e = len(s.src)
					}
					if s.cur <= e {
						s.fill(ZoneAttrValue, name, aname, string(s.src[j+1:s.cur]))
						return 0, true
					}
					j = e + 1
				case v == '{':
					close, terminated := matchDelimBytes(s.src, j, '{', '}')
					if s.cur <= close {
						var extra []LocalBinding
						if strings.HasPrefix(aname, "@") && !strings.HasPrefix(aname, "@transition") && !strings.HasPrefix(aname, "@tween:") {
							extra = append(extra, LocalBinding{Name: "$event", Detail: "payload of " + aname, Line: s.lineOf(ns)})
						}
						s.goExprZone(name, aname, j+1, extra...)
						return 0, true
					}
					if terminated {
						j = close + 1
					} else {
						j = close
					}
				default:
					e := j
					for e < len(s.src) && !isSpaceByte(s.src[e]) && s.src[e] != '>' && !s.hasPrefixAt(e, "/>") {
						e++
					}
					if s.cur <= e {
						s.fill(ZoneAttrValue, name, aname, string(s.src[j:s.cur]))
						return 0, true
					}
					j = e
				}
			}
		}
		if strings.HasPrefix(aname, "let:") && len(aname) > 4 {
			frame.bindings = append(frame.bindings, LocalBinding{
				Name: aname[4:], Detail: "scoped slot context of <" + name + ">", Line: line,
			})
		}
	}
}

func (s *cursorScanner) directive(i int) (int, bool) {
	j := i + 1
	for j < len(s.src) && isIdentChar(s.src[j]) {
		j++
	}
	kw := string(s.src[i+1 : j])
	if s.cur <= j {
		s.fill(ZoneDirectiveHeader, s.innermostTag(), "", string(s.src[i:s.cur]))
		return 0, true
	}
	switch kw {
	case "if", "show", "switch", "key":
		return s.headerBlock(j, "@"+kw, "{", nil)
	case "else":
		k := skipSpaces(s.src, j)
		if s.hasPrefixAt(k, "if") && (k+2 >= len(s.src) || !isIdentChar(s.src[k+2])) {
			if s.cur <= k+2 {
				s.fill(ZoneDirectiveHeader, s.innermostTag(), "", string(s.src[i:s.cur]))
				return 0, true
			}
			return s.headerBlock(k+2, "@else if", "{", nil)
		}
		return s.headerBlock(j, "@else", "{", nil)
	case "empty", "default":
		return s.headerBlock(j, "@"+kw, "{:", nil)
	case "case":
		return s.headerBlock(j, "@case", "{:", nil)
	case "for":
		return s.forDirective(i, j)
	case "let":
		return s.letDirective(i, j)
	}
	return j, false
}

// headerBlock scans a directive header from j up to a stop byte at depth 0;
// a '{' stop pushes a block frame carrying bindings.
func (s *cursorScanner) headerBlock(j int, label, stops string, bindings []LocalBinding) (int, bool) {
	stop, found := scanToStop(s.src, j, stops)
	if s.cur <= stop {
		if label == "@else" || label == "@empty" || label == "@default" {
			s.bodyZone()
		} else {
			s.goExprZone(s.innermostTag(), label, j)
		}
		return 0, true
	}
	if !found {
		return stop, false
	}
	if s.src[stop] == '{' {
		s.frames = append(s.frames, cursorFrame{bindings: bindings})
	}
	return stop + 1, false
}

func (s *cursorScanner) forDirective(at, j int) (int, bool) {
	k := skipSpaces(s.src, j)
	if k >= len(s.src) || s.src[k] != '(' {
		return s.headerBlock(j, "@for", "{", nil)
	}
	close, terminated := matchDelimBytes(s.src, k, '(', ')')
	header := string(s.src[k+1 : min(close, len(s.src))])
	line := s.lineOf(at)
	var bindings []LocalBinding
	itemVar, itemsExpr := "", ""
	left := header
	semi := indexTopLevelByte(header, ';')
	if semi >= 0 {
		left = header[:semi]
	}
	if v, e, ok := splitKeywordPair(strings.TrimSpace(left), "of"); ok {
		itemVar, itemsExpr = v, e
	}
	if itemVar != "" {
		bindings = append(bindings, LocalBinding{Name: itemVar, Detail: "item of " + itemsExpr, Line: line})
	}
	for _, iv := range [...][2]string{{"$index", "int"}, {"$count", "int"}, {"$first", "bool"}, {"$last", "bool"}, {"$even", "bool"}, {"$odd", "bool"}} {
		bindings = append(bindings, LocalBinding{Name: iv[0], Detail: iv[1], Line: line})
	}
	if s.cur <= close {
		var extra []LocalBinding
		if semi >= 0 && s.cur > k+1+semi {
			extra = bindings // the track clause sees the row variables
		}
		s.goExprZone(s.innermostTag(), "@for", k+1, extra...)
		return 0, true
	}
	next := close
	if terminated {
		next = close + 1
	}
	return s.headerBlock(next, "@for", "{", bindings)
}

func (s *cursorScanner) letDirective(at, j int) (int, bool) {
	k := skipSpaces(s.src, j)
	ns := k
	for k < len(s.src) && isIdentChar(s.src[k]) {
		k++
	}
	name := string(s.src[ns:k])
	eq := k
	for eq < len(s.src) && s.src[eq] != '=' && s.src[eq] != '\n' {
		eq++
	}
	if s.cur <= eq {
		s.fill(ZoneDirectiveHeader, s.innermostTag(), "@let", string(s.src[ns:min(s.cur, k)]))
		return 0, true
	}
	if eq >= len(s.src) || s.src[eq] != '=' {
		return eq, false
	}
	typeExpr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(s.src[k:eq])), ":"))
	end, _ := scanToStop(s.src, eq+1, "\n;}")
	if s.cur <= end {
		s.goExprZone(s.innermostTag(), "@let", eq+1)
		return 0, true
	}
	detail := typeExpr
	if detail == "" {
		detail = "= " + strings.TrimSpace(string(s.src[eq+1:end]))
	}
	if name != "" && len(s.frames) > 0 {
		top := &s.frames[len(s.frames)-1]
		top.bindings = append(top.bindings, LocalBinding{Name: name, Detail: detail, Line: s.lineOf(at)})
	}
	if end < len(s.src) && s.src[end] == ';' {
		end++
	}
	return end, false
}

func (s *cursorScanner) styleZone(bodyStart int) {
	depth := 0
	stmtStart := bodyStart
	inValue := false
	key := ""
	valStart := 0
	for k := bodyStart; k < s.cur; k++ {
		c := s.src[k]
		if c == '"' || c == '`' {
			e := skipLiteralBytes(s.src, k)
			if s.cur < e {
				break
			}
			k = e - 1
			continue
		}
		if c == '/' && k+1 < len(s.src) && s.src[k+1] == '/' {
			e := lineEndAt(s.src, k)
			if s.cur <= e {
				s.fill(ZoneTopLevel, "style", "", "")
				return
			}
			k = e - 1
			continue
		}
		if c == '/' && k+1 < len(s.src) && s.src[k+1] == '*' {
			e := indexFrom(s.src, k+2, "*/")
			if e < 0 || s.cur < e+2 {
				s.fill(ZoneTopLevel, "style", "", "")
				return
			}
			k = e + 1
			continue
		}
		switch c {
		case '{':
			depth++
			stmtStart, inValue = k+1, false
		case '}':
			if depth > 0 {
				depth--
			}
			stmtStart, inValue = k+1, false
		case ';', '\n':
			stmtStart, inValue = k+1, false
		case ':':
			if depth >= 1 && !inValue {
				seg := strings.TrimSpace(string(s.src[stmtStart:k]))
				if !strings.HasPrefix(seg, "&") {
					inValue, key, valStart = true, seg, k+1
				}
			}
		}
	}
	seg := strings.TrimLeft(string(s.src[stmtStart:s.cur]), " \t\r\n")
	switch {
	case depth == 0:
		f := lastField(seg)
		s.fill(ZoneStyleSelector, "style", "", strings.TrimPrefix(f, "."))
	case strings.HasPrefix(seg, "&"):
		s.fill(ZoneStyleSelector, "style", "&", strings.TrimPrefix(strings.TrimPrefix(seg, "&"), ":"))
	case inValue:
		s.fill(ZoneStylePropValue, "style", key, lastField(string(s.src[valStart:s.cur])))
	default:
		attr := ""
		if depth >= 2 {
			attr = "pseudo"
		}
		s.fill(ZoneStylePropKey, "style", attr, strings.TrimSpace(seg))
	}
}

func lastField(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 || strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t") {
		return ""
	}
	return f[len(f)-1]
}

// scanToStop returns the index of the first stop byte at paren/bracket/brace
// depth 0 (Go literal aware) and true, or the index where an unterminated header
// should end (a newline followed by a tag/directive/closing brace, or EOF) and false.
func scanToStop(src []byte, j int, stops string) (int, bool) {
	depth := 0
	for i := j; i < len(src); {
		c := src[i]
		if c == '"' || c == '\'' || c == '`' {
			i = skipLiteralBytes(src, i)
			continue
		}
		if depth == 0 && strings.IndexByte(stops, c) >= 0 {
			return i, true
		}
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			} else {
				return i, false
			}
		case '\n':
			if startsMarkupLine(src, i+1) {
				return i, false
			}
		}
		i++
	}
	return len(src), false
}

// matchDelimBytes returns the index of the delimiter closing src[open] and true;
// for an unterminated delimiter it returns the newline before the next markup
// line (or EOF) and false.
func matchDelimBytes(src []byte, open int, oc, cc byte) (int, bool) {
	depth := 0
	for i := open; i < len(src); {
		c := src[i]
		if c == '"' || c == '\'' || c == '`' {
			i = skipLiteralBytes(src, i)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			i = lineEndAt(src, i)
			continue
		}
		switch c {
		case oc:
			depth++
		case cc:
			depth--
			if depth == 0 {
				return i, true
			}
		case '\n':
			if startsMarkupLine(src, i+1) {
				return i, false
			}
		}
		i++
	}
	return len(src), false
}

// startsMarkupLine reports whether the line starting at i begins (after
// indentation) with a tag `<X`, `</`, `<:`, or a control-flow directive.
func startsMarkupLine(src []byte, i int) bool {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r') {
		i++
	}
	if i >= len(src) {
		return false
	}
	if src[i] == '<' && i+1 < len(src) {
		n := src[i+1]
		return n == '/' || n == ':' || (n >= 'A' && n <= 'Z') || (n >= 'a' && n <= 'z')
	}
	return src[i] == '@' && isDirectiveKeywordAt(src, i)
}

func isDirectiveKeywordAt(src []byte, i int) bool {
	for _, kw := range [...]string{"@if", "@show", "@else", "@for", "@empty", "@switch", "@case", "@default", "@key", "@let"} {
		if i+len(kw) <= len(src) && string(src[i:i+len(kw)]) == kw && (i+len(kw) == len(src) || !isIdentChar(src[i+len(kw)])) {
			return true
		}
	}
	return false
}

func skipLiteralBytes(src []byte, i int) int {
	q := src[i]
	i++
	for i < len(src) {
		c := src[i]
		if q != '`' && c == '\\' {
			i += 2
			continue
		}
		if c == q {
			return i + 1
		}
		if q != '`' && c == '\n' {
			return i // unterminated interpreted literal ends at newline
		}
		i++
	}
	return len(src)
}

func lineEndAt(src []byte, i int) int {
	for i < len(src) && src[i] != '\n' {
		i++
	}
	return i
}

func indexFrom(src []byte, from int, sub string) int {
	if from > len(src) {
		return -1
	}
	k := strings.Index(string(src[from:]), sub)
	if k < 0 {
		return -1
	}
	return from + k
}

func skipSpaces(src []byte, i int) int {
	for i < len(src) && isSpaceByte(src[i]) {
		i++
	}
	return i
}

func isSpaceByte(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func isTagNameChar(c byte) bool { return isIdentChar(c) || c == '.' || c == ':' }

func isAttrNameByte(c byte) bool {
	return isIdentChar(c) || c == ':' || c == '-' || c == '@' || c == '.' || c == '$'
}

// wordBefore returns the run of identifier-ish bytes ([A-Za-z0-9_.$@:-])
// immediately before off (not crossing min).
func wordBefore(src []byte, off, min int) string {
	j := off
	for j > min && (isIdentChar(src[j-1]) || strings.IndexByte(".$@:-", src[j-1]) >= 0) {
		j--
	}
	return string(src[j:off])
}

// goPrefixBefore returns the Go selector chain ([A-Za-z0-9_.$]) before off.
func goPrefixBefore(src []byte, min, off int) string {
	j := off
	for j > min && (isIdentChar(src[j-1]) || src[j-1] == '.' || src[j-1] == '$') {
		j--
	}
	return string(src[j:off])
}
