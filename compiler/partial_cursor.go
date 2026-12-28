// Token-stream-driven cursor-zone classifier for gx lsp completion & hover,
// built atop the decoupled TemplateTokenizer and StyleTokenizer (zero duplicate
// string/comment/delimiter byte scanners).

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

type lexCompRegion struct {
	kwIdx     int // index of TokKwComponent in toks
	bodyIdx   int // index of body opening TokLBrace (-1 if header incomplete)
	endIdx    int // exclusive token index bound
	kwStart   int // byte offset of `component`
	regionEnd int // exclusive byte offset (inclusive when last unclosed component at EOF)
	closed    bool
}

// ClassifyCursor classifies byteOffset in src (a possibly incomplete .gx buffer)
// by consuming TokenizeTemplate and TokenizeStyle directly.
// ast (optional, e.g. from ParseRecover) supplies CursorContext.Component.
func ClassifyCursor(src []byte, ast *FileAST, byteOffset int) CursorContext {
	if byteOffset < 0 {
		byteOffset = 0
	}
	if byteOffset > len(src) {
		byteOffset = len(src)
	}
	var ctx CursorContext
	li := NewLineIndex(src)
	toks := TokenizeTemplate(src)
	regions := locateComponentRegions(toks, len(src))

	var reg *lexCompRegion
	for i := range regions {
		r := &regions[i]
		if byteOffset < r.kwStart {
			break
		}
		if r.closed {
			if byteOffset < r.regionEnd {
				reg = r
				break
			}
		} else {
			isLast := i == len(regions)-1
			if byteOffset < r.regionEnd || (isLast && byteOffset <= r.regionEnd) {
				reg = r
				break
			}
		}
	}

	if reg == nil {
		ctx.Zone = ZoneTopLevel
		if !cursorInsideComment(src, toks, 0, len(toks), byteOffset) {
			ctx.Prefix = wordBeforeBytes(src, byteOffset, 0)
		}
		return ctx
	}

	kwLine, _ := li.LineCol(reg.kwStart)
	if ast != nil {
		for k := range ast.Components {
			if ast.Components[k].KeywordSpan.Start == reg.kwStart || ast.Components[k].Line == kwLine {
				ctx.Component = &ast.Components[k]
				break
			}
		}
	}

	// Cursor lies in the component signature header (before body `{`).
	if reg.bodyIdx < 0 || byteOffset <= toks[reg.bodyIdx].Span.Start {
		if cursorInsideComment(src, toks, reg.kwIdx, effectiveHeaderEndIdx(reg), byteOffset) {
			ctx.Zone = ZoneTopLevel
			return ctx
		}
		ctx.Zone = ZoneComponentParams
		ctx.Prefix = wordBeforeBytes(src, byteOffset, reg.kwStart)
		return ctx
	}

	cs := &tokenCursorClassifier{
		src:    src,
		li:     li,
		toks:   toks,
		pos:    reg.bodyIdx + 1,
		endIdx: reg.endIdx,
		cur:    byteOffset,
		frames: []cursorFrame{{}},
		ctx:    &ctx,
	}
	cs.classifyBody()
	return ctx
}

func effectiveHeaderEndIdx(r *lexCompRegion) int {
	if r.bodyIdx >= 0 {
		return r.bodyIdx
	}
	return r.endIdx
}

// locateComponentRegions partitions toks into top-level component regions.
func locateComponentRegions(toks []TemplateToken, srcLen int) []lexCompRegion {
	var out []lexCompRegion
	i := 0
	n := len(toks)
	for i < n {
		if toks[i].Kind != TokKwComponent {
			i++
			continue
		}
		reg := lexCompRegion{
			kwIdx:   i,
			bodyIdx: -1,
			kwStart: toks[i].Span.Start,
		}
		j := i + 1
		// Advance through header until body `{`, next `component`, or EOF.
		for j < n && toks[j].Kind != TokEOF && toks[j].Kind != TokKwComponent && toks[j].Kind != TokLBrace {
			j++
		}
		if j < n && toks[j].Kind == TokLBrace {
			reg.bodyIdx = j
			depth := 1
			j++
			for j < n && toks[j].Kind != TokEOF && toks[j].Kind != TokKwComponent {
				if toks[j].Kind == TokLBrace {
					depth++
				} else if toks[j].Kind == TokRBrace {
					depth--
					if depth == 0 {
						reg.closed = true
						reg.regionEnd = toks[j].Span.End
						j++
						break
					}
				}
				j++
			}
		}
		reg.endIdx = j
		if !reg.closed {
			if j < n && toks[j].Kind == TokKwComponent {
				reg.regionEnd = toks[j].Span.Start
			} else {
				reg.regionEnd = srcLen
			}
		}
		out = append(out, reg)
		i = j
	}
	return out
}

func cursorInsideComment(src []byte, toks []TemplateToken, fromIdx, toIdx, cur int) bool {
	for i := fromIdx; i < toIdx && i < len(toks); i++ {
		t := toks[i]
		if t.Kind != TokComment {
			continue
		}
		if isCursorInCommentSpan(src, t.Span, t.Flags, cur) {
			return true
		}
	}
	return false
}

func isCursorInCommentSpan(src []byte, sp Span, flags TokenFlags, cur int) bool {
	if cur <= sp.Start {
		return false
	}
	raw := sp.Slice(src)
	isLine := len(raw) >= 2 && raw[0] == '/' && raw[1] == '/'
	if isLine || flags&TokenFlagUnterminated != 0 {
		return cur <= sp.End
	}
	return cur < sp.End
}

type cursorFrame struct {
	isTag    bool
	tag      string
	bindings []LocalBinding
}

type tokenCursorClassifier struct {
	src    []byte
	li     *LineIndex
	toks   []TemplateToken
	pos    int
	endIdx int
	cur    int
	frames []cursorFrame
	ctx    *CursorContext
}

func (c *tokenCursorClassifier) peekRaw() TemplateToken {
	if c.pos >= c.endIdx || c.pos >= len(c.toks) {
		return c.toks[len(c.toks)-1]
	}
	return c.toks[c.pos]
}

// advanceNonComment skips comments prior to the next token; if cur falls inside a
// skipped comment, it fills the comment zone and returns (_, true).
func (c *tokenCursorClassifier) peek() (TemplateToken, bool) {
	for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
		ct := c.toks[c.pos]
		if c.cur <= ct.Span.Start {
			c.bodyZone()
			return TemplateToken{}, true
		}
		if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
			c.commentZone()
			return TemplateToken{}, true
		}
		c.pos++
	}
	return c.peekRaw(), false
}

func (c *tokenCursorClassifier) innermostTag() string {
	for k := len(c.frames) - 1; k >= 0; k-- {
		if c.frames[k].isTag {
			return c.frames[k].tag
		}
	}
	return ""
}

func (c *tokenCursorClassifier) parentComp() string {
	for k := len(c.frames) - 1; k >= 0; k-- {
		if c.frames[k].isTag && !strings.HasPrefix(c.frames[k].tag, ":") {
			return c.frames[k].tag
		}
	}
	return ""
}

func (c *tokenCursorClassifier) locals() []LocalBinding {
	var out []LocalBinding
	seen := make(map[string]bool)
	for k := len(c.frames) - 1; k >= 0; k-- {
		b := c.frames[k].bindings
		for j := len(b) - 1; j >= 0; j-- {
			if !seen[b[j].Name] {
				seen[b[j].Name] = true
				out = append(out, b[j])
			}
		}
	}
	return out
}

func (c *tokenCursorClassifier) popBlock() bool {
	for len(c.frames) > 0 {
		f := c.frames[len(c.frames)-1]
		c.frames = c.frames[:len(c.frames)-1]
		if !f.isTag {
			return len(c.frames) == 0
		}
	}
	return true
}

func (c *tokenCursorClassifier) fill(zone CursorZone, enclosing, attr, prefix string) {
	c.ctx.Zone = zone
	c.ctx.EnclosingTag = enclosing
	c.ctx.ParentCompTag = c.parentComp()
	c.ctx.AttrName = attr
	c.ctx.Prefix = prefix
	c.ctx.LocalVars = c.locals()
}

func (c *tokenCursorClassifier) bodyZone() {
	c.fill(ZoneTopLevel, c.innermostTag(), "", wordBeforeBytes(c.src, c.cur, 0))
}

func (c *tokenCursorClassifier) commentZone() {
	c.fill(ZoneTopLevel, c.innermostTag(), "", "")
}

func (c *tokenCursorClassifier) goExprZone(enclosing, attr string, exprStart int, extra ...LocalBinding) {
	c.fill(ZoneGoExpr, enclosing, attr, goPrefixBeforeBytes(c.src, exprStart, c.cur))
	if len(extra) > 0 {
		c.ctx.LocalVars = append(append([]LocalBinding(nil), extra...), c.ctx.LocalVars...)
	}
}

func (c *tokenCursorClassifier) lineEndFrom(off int) int {
	for off < len(c.src) && c.src[off] != '\n' {
		off++
	}
	return off
}

func (c *tokenCursorClassifier) classifyBody() {
	for {
		tok, done := c.peek()
		if done {
			return
		}
		if tok.Kind == TokEOF || c.cur < tok.Span.Start {
			c.bodyZone()
			return
		}

		switch tok.Kind {
		case TokStyleOpen:
			if c.cur == tok.Span.Start {
				c.bodyZone()
				return
			}
			if c.cur < tok.Span.End {
				c.fill(ZoneTagOpen, c.innermostTag(), "", string(c.src[tok.Span.Start+1:c.cur]))
				return
			}
			c.pos++
			if c.peekRaw().Kind == TokStyleBody {
				bodyTok := c.peekRaw()
				c.pos++
				hasClose := c.peekRaw().Kind == TokStyleClose
				if c.cur <= bodyTok.Span.End {
					c.classifyStyle(bodyTok.Span.Start)
					return
				}
				if hasClose {
					closeTok := c.peekRaw()
					if c.cur < closeTok.Span.End {
						if c.cur < closeTok.Span.Start+2 {
							c.fill(ZoneTagOpen, c.innermostTag(), "", "")
						} else {
							end := min(c.cur, closeTok.Span.End-1)
							c.fill(ZoneClosingTag, c.innermostTag(), "", string(c.src[closeTok.Span.Start+2:end]))
						}
						return
					}
					c.pos++
				}
			}

		case TokTagCloseOpen:
			if c.handleClosingTag() {
				return
			}

		case TokTagOpen:
			if c.handleOpeningTag() {
				return
			}

		case TokDirIf, TokDirShow, TokDirElseIf, TokDirSwitch, TokDirKey, TokDirCase:
			if c.handleCondDirective() {
				return
			}

		case TokDirElse, TokDirEmpty, TokDirDefault:
			if c.handleBareDirective() {
				return
			}

		case TokDirFor:
			if c.handleForDirective() {
				return
			}

		case TokDirLet:
			if c.handleLetDirective() {
				return
			}

		case TokDirUnknown:
			if c.cur == tok.Span.Start {
				c.bodyZone()
				return
			}
			if c.cur <= tok.Span.End {
				c.fill(ZoneDirectiveHeader, c.innermostTag(), "", string(c.src[tok.Span.Start:c.cur]))
				return
			}
			c.pos++

		case TokLBrace:
			if c.cur <= tok.Span.Start {
				c.bodyZone()
				return
			}
			c.pos++
			c.frames = append(c.frames, cursorFrame{})

		case TokRBrace:
			if c.cur <= tok.Span.Start {
				c.bodyZone()
				return
			}
			c.pos++
			if c.popBlock() {
				c.ctx.Zone = ZoneTopLevel
				c.ctx.Component = nil
				c.ctx.LocalVars = nil
				c.ctx.Prefix = wordBeforeBytes(c.src, c.cur, tok.Span.End)
				return
			}

		default:
			c.pos++
		}
	}
}

func (c *tokenCursorClassifier) handleClosingTag() bool {
	openTok := c.peekRaw()
	if c.cur == openTok.Span.Start {
		c.bodyZone()
		return true
	}
	if c.cur < openTok.Span.End { // between `<` and `/`
		c.fill(ZoneTagOpen, c.innermostTag(), "", "")
		return true
	}
	c.pos++

	name := ""
	nameEnd := openTok.Span.End
	if c.peekRaw().Kind == TokTagName {
		nt := c.peekRaw()
		c.pos++
		name = string(nt.Span.Slice(c.src))
		nameEnd = nt.Span.End
	}
	if c.cur <= nameEnd {
		c.fill(ZoneClosingTag, c.innermostTag(), "", string(c.src[openTok.Span.End:c.cur]))
		return true
	}

	if c.peekRaw().Kind == TokTagEnd {
		gt := c.peekRaw()
		if c.cur <= gt.Span.Start {
			c.fill(ZoneClosingTag, c.innermostTag(), "", name)
			return true
		}
		c.pos++
	} else {
		// Unclosed `</HB`: cursor stays in ZoneClosingTag until newline / `<`.
		k := nameEnd
		for k < len(c.src) && c.src[k] != '>' && c.src[k] != '\n' && c.src[k] != '<' {
			k++
		}
		if c.cur <= k {
			c.fill(ZoneClosingTag, c.innermostTag(), "", name)
			return true
		}
	}

	for f := len(c.frames) - 1; f >= 0 && c.frames[f].isTag; f-- {
		if c.frames[f].tag == name {
			c.frames = c.frames[:f]
			break
		}
	}
	return false
}

func (c *tokenCursorClassifier) handleOpeningTag() bool {
	openTok := c.peekRaw()
	if c.cur == openTok.Span.Start {
		c.bodyZone()
		return true
	}
	c.pos++

	if c.peekRaw().Kind != TokTagName {
		if c.cur == openTok.Span.End {
			c.fill(ZoneTagOpen, c.innermostTag(), "", "")
			return true
		}
		return false
	}

	tagTok := c.peekRaw()
	c.pos++
	name := string(tagTok.Span.Slice(c.src))
	if c.cur <= tagTok.Span.End {
		typed := string(c.src[openTok.Span.End:c.cur])
		if strings.HasPrefix(typed, ":") {
			c.fill(ZoneNamedSlotTag, c.innermostTag(), "", typed[1:])
		} else {
			c.fill(ZoneTagOpen, c.innermostTag(), "", typed)
		}
		return true
	}

	// Optional `[TypeArgs]`
	if c.peekRaw().Kind == TokLBracket {
		lb := c.peekRaw()
		c.pos++
		closeEnd := lb.Span.End
		unterminated := true
		if c.peekRaw().Kind == TokGoType {
			gt := c.peekRaw()
			c.pos++
			closeEnd = gt.Span.End
			unterminated = gt.Flags&TokenFlagUnterminated != 0
		}
		if c.peekRaw().Kind == TokRBracket {
			rb := c.peekRaw()
			c.pos++
			closeEnd = rb.Span.Start
			unterminated = false
		}
		if c.cur <= closeEnd || (unterminated && c.cur <= c.lineEndFrom(closeEnd)) {
			c.goExprZone(name, "", lb.Span.End)
			return true
		}
	}

	tagLine, _ := c.li.LineCol(openTok.Span.Start)
	frame := cursorFrame{isTag: true, tag: name}
	lastTagOff := tagTok.Span.End

	for {
		// Check comments inside open tag first
		for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
			ct := c.toks[c.pos]
			if c.cur <= ct.Span.Start {
				c.fill(ZoneAttrName, name, "", "")
				return true
			}
			if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
				c.commentZone()
				return true
			}
			lastTagOff = ct.Span.End
			c.pos++
		}

		nxt := c.peekRaw()
		switch nxt.Kind {
		case TokTagSelfClose:
			if c.cur <= nxt.Span.Start {
				c.fill(ZoneAttrName, name, "", "")
				return true
			}
			c.pos++
			return false

		case TokTagEnd:
			if c.cur <= nxt.Span.Start {
				c.fill(ZoneAttrName, name, "", "")
				return true
			}
			c.pos++
			c.frames = append(c.frames, frame)
			return false

		case TokAttrName, TokIllegal:
			if c.cur < nxt.Span.Start {
				c.fill(ZoneAttrName, name, "", "")
				return true
			}
			c.pos++
			lastTagOff = nxt.Span.End
			if nxt.Kind == TokIllegal {
				if c.cur <= nxt.Span.End {
					c.fill(ZoneAttrName, name, "", "")
					return true
				}
				continue
			}

			aname := string(nxt.Span.Slice(c.src))
			if c.cur <= nxt.Span.End {
				c.fill(ZoneAttrName, name, "", string(c.src[nxt.Span.Start:c.cur]))
				return true
			}

			// Skip any inline comments before `=`
			for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
				ct := c.toks[c.pos]
				if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
					c.commentZone()
					return true
				}
				c.pos++
			}

			if c.peekRaw().Kind == TokAssign {
				eq := c.peekRaw()
				if c.cur < eq.Span.Start {
					c.fill(ZoneAttrName, name, "", "")
					return true
				}
				c.pos++
				lastTagOff = eq.Span.End

				valStartWS := eq.Span.End
				for valStartWS < len(c.src) && (c.src[valStartWS] == ' ' || c.src[valStartWS] == '\t') {
					valStartWS++
				}

				vt := c.peekRaw()
				switch vt.Kind {
				case TokString:
					if c.cur <= vt.Span.Start {
						c.fill(ZoneAttrValue, name, aname, "")
						return true
					}
					c.pos++
					lastTagOff = vt.Span.End
					inEnd := vt.Span.End - 1
					if vt.Flags&TokenFlagUnterminated != 0 {
						inEnd = vt.Span.End
					}
					if c.cur <= inEnd {
						c.fill(ZoneAttrValue, name, aname, string(c.src[vt.Span.Start+1:c.cur]))
						return true
					}

				case TokGoExpr:
					if c.cur <= vt.Span.Start {
						c.fill(ZoneAttrValue, name, aname, "")
						return true
					}
					c.pos++
					lastTagOff = vt.Span.End
					inEnd := vt.Span.End - 1
					if vt.Flags&TokenFlagUnterminated != 0 {
						inEnd = min(c.lineEndFrom(vt.Span.End), c.peekRaw().Span.Start)
					}
					if c.cur <= inEnd {
						var extra []LocalBinding
						if strings.HasPrefix(aname, "@") && !strings.HasPrefix(aname, "@transition") && !strings.HasPrefix(aname, "@tween:") {
							attrLine, _ := c.li.LineCol(nxt.Span.Start)
							extra = append(extra, LocalBinding{Name: "$event", Detail: "payload of " + aname, Line: attrLine})
						}
						c.goExprZone(name, aname, vt.Span.Start+1, extra...)
						return true
					}

				case TokAttrBare:
					if c.cur < vt.Span.Start {
						c.fill(ZoneAttrValue, name, aname, "")
						return true
					}
					c.pos++
					lastTagOff = vt.Span.End
					if c.cur <= vt.Span.End {
						c.fill(ZoneAttrValue, name, aname, string(c.src[vt.Span.Start:c.cur]))
						return true
					}

				default:
					if c.cur <= valStartWS {
						c.fill(ZoneAttrValue, name, aname, "")
						return true
					}
				}
			}

			if strings.HasPrefix(aname, "let:") && len(aname) > 4 {
				frame.bindings = append(frame.bindings, LocalBinding{
					Name:   aname[4:],
					Detail: "scoped slot context of <" + name + ">",
					Line:   tagLine,
				})
			}

		default:
			// Unterminated start tag hit `<`, `</`, `}`, `@directive`, `component`, or EOF!
			// If cursor still sits inside this open tag before that boundary token, it's ZoneAttrName.
			if c.cur <= nxt.Span.Start && c.cur >= lastTagOff {
				// Only stay in ZoneAttrName if no `<` or `}` lies between lastTagOff and c.cur.
				c.fill(ZoneAttrName, name, "", "")
				return true
			}
			return false
		}
	}
}

func directiveLabel(k TemplateTokenKind) string {
	switch k {
	case TokDirIf:
		return "@if"
	case TokDirShow:
		return "@show"
	case TokDirElseIf:
		return "@else if"
	case TokDirElse:
		return "@else"
	case TokDirFor:
		return "@for"
	case TokDirEmpty:
		return "@empty"
	case TokDirSwitch:
		return "@switch"
	case TokDirCase:
		return "@case"
	case TokDirDefault:
		return "@default"
	case TokDirKey:
		return "@key"
	case TokDirLet:
		return "@let"
	default:
		return ""
	}
}

func (c *tokenCursorClassifier) handleCondDirective() bool {
	dirTok := c.peekRaw()
	if c.cur == dirTok.Span.Start {
		c.bodyZone()
		return true
	}
	if c.cur <= dirTok.Span.End {
		c.fill(ZoneDirectiveHeader, c.innermostTag(), "", string(c.src[dirTok.Span.Start:c.cur]))
		return true
	}
	c.pos++
	label := directiveLabel(dirTok.Kind)

	exprEnd := dirTok.Span.End
	unterminated := false
	if c.peekRaw().Kind == TokGoExpr {
		et := c.peekRaw()
		c.pos++
		exprEnd = et.Span.End
		unterminated = et.Flags&TokenFlagUnterminated != 0
	}

	// Check comments between condition and `{` / `:`
	for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
		ct := c.toks[c.pos]
		if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
			c.commentZone()
			return true
		}
		if c.cur < ct.Span.Start {
			c.goExprZone(c.innermostTag(), label, dirTok.Span.End)
			return true
		}
		c.pos++
	}

	nxt := c.peekRaw()
	if nxt.Kind == TokLBrace || (dirTok.Kind == TokDirCase && nxt.Kind == TokColon) {
		if c.cur <= nxt.Span.Start {
			c.goExprZone(c.innermostTag(), label, dirTok.Span.End)
			return true
		}
		c.pos++
		if nxt.Kind == TokLBrace {
			c.frames = append(c.frames, cursorFrame{})
		}
		return false
	}

	stop := c.lineEndFrom(exprEnd)
	if nxt.Span.Start < stop {
		stop = nxt.Span.Start
	}
	if unterminated && exprEnd > stop {
		stop = exprEnd
	}
	if c.cur <= stop {
		c.goExprZone(c.innermostTag(), label, dirTok.Span.End)
		return true
	}
	return false
}

func (c *tokenCursorClassifier) handleBareDirective() bool {
	dirTok := c.peekRaw()
	if c.cur == dirTok.Span.Start {
		c.bodyZone()
		return true
	}
	if c.cur <= dirTok.Span.End {
		c.fill(ZoneDirectiveHeader, c.innermostTag(), "", string(c.src[dirTok.Span.Start:c.cur]))
		return true
	}
	c.pos++

	for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
		ct := c.toks[c.pos]
		if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
			c.commentZone()
			return true
		}
		c.pos++
	}

	nxt := c.peekRaw()
	if nxt.Kind == TokLBrace || (dirTok.Kind == TokDirDefault && nxt.Kind == TokColon) {
		if c.cur <= nxt.Span.Start {
			c.bodyZone()
			return true
		}
		c.pos++
		if nxt.Kind == TokLBrace {
			c.frames = append(c.frames, cursorFrame{})
		}
	}
	return false
}

func (c *tokenCursorClassifier) handleForDirective() bool {
	dirTok := c.peekRaw()
	if c.cur == dirTok.Span.Start {
		c.bodyZone()
		return true
	}
	if c.cur <= dirTok.Span.End {
		c.fill(ZoneDirectiveHeader, c.innermostTag(), "", string(c.src[dirTok.Span.Start:c.cur]))
		return true
	}
	c.pos++

	for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
		ct := c.toks[c.pos]
		if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
			c.commentZone()
			return true
		}
		c.pos++
	}

	if c.peekRaw().Kind != TokLParen {
		stop := c.lineEndFrom(dirTok.Span.End)
		if c.peekRaw().Span.Start < stop {
			stop = c.peekRaw().Span.Start
		}
		if c.cur <= stop {
			c.goExprZone(c.innermostTag(), "@for", dirTok.Span.End)
			return true
		}
		return false
	}

	lp := c.peekRaw()
	if c.cur <= lp.Span.Start {
		c.goExprZone(c.innermostTag(), "@for", dirTok.Span.End)
		return true
	}
	c.pos++

	var firstClause Span
	hasFirst := false
	semiOff := -1
	lastOff := lp.Span.End

	for c.peekRaw().Kind == TokBlockParam || c.peekRaw().Kind == TokSemi {
		t := c.peekRaw()
		c.pos++
		lastOff = t.Span.End
		if t.Kind == TokSemi {
			if semiOff < 0 {
				semiOff = t.Span.Start
			}
			continue
		}
		if !hasFirst {
			firstClause = t.Span
			hasFirst = true
		}
	}

	line, _ := c.li.LineCol(dirTok.Span.Start)
	var bindings []LocalBinding
	if hasFirst {
		if v, e, ok := splitKeywordPair(strings.TrimSpace(string(firstClause.Slice(c.src))), "of"); ok && v != "" {
			bindings = append(bindings, LocalBinding{Name: v, Detail: "item of " + e, Line: line})
		}
	}
	for _, iv := range [...][2]string{
		{"$index", "int"}, {"$count", "int"}, {"$first", "bool"},
		{"$last", "bool"}, {"$even", "bool"}, {"$odd", "bool"},
	} {
		bindings = append(bindings, LocalBinding{Name: iv[0], Detail: iv[1], Line: line})
	}

	hasCloseParen := false
	closeParenStart := c.lineEndFrom(lastOff)
	if c.peekRaw().Kind == TokRParen {
		rp := c.peekRaw()
		c.pos++
		hasCloseParen = true
		closeParenStart = rp.Span.Start
		lastOff = rp.Span.End
	} else if c.peekRaw().Span.Start < closeParenStart {
		closeParenStart = c.peekRaw().Span.Start
	}

	if c.cur <= closeParenStart {
		var extra []LocalBinding
		if semiOff >= 0 && c.cur > semiOff {
			extra = bindings
		}
		c.goExprZone(c.innermostTag(), "@for", lp.Span.End, extra...)
		return true
	}
	if !hasCloseParen {
		return false
	}

	for c.pos < c.endIdx && c.toks[c.pos].Kind == TokComment {
		ct := c.toks[c.pos]
		if isCursorInCommentSpan(c.src, ct.Span, ct.Flags, c.cur) {
			c.commentZone()
			return true
		}
		c.pos++
	}
	if c.peekRaw().Kind == TokLBrace {
		lb := c.peekRaw()
		if c.cur <= lb.Span.Start {
			c.goExprZone(c.innermostTag(), "@for", lastOff)
			return true
		}
		c.pos++
		c.frames = append(c.frames, cursorFrame{bindings: bindings})
	}
	return false
}

func (c *tokenCursorClassifier) handleLetDirective() bool {
	dirTok := c.peekRaw()
	if c.cur == dirTok.Span.Start {
		c.bodyZone()
		return true
	}
	if c.cur <= dirTok.Span.End {
		c.fill(ZoneDirectiveHeader, c.innermostTag(), "", string(c.src[dirTok.Span.Start:c.cur]))
		return true
	}
	c.pos++

	letLine, _ := c.li.LineCol(dirTok.Span.Start)
	var name string
	nameSpan := Span{Start: dirTok.Span.End, End: dirTok.Span.End}
	if c.peekRaw().Kind == TokIdent && c.peekRaw().Flags&TokenFlagNewlineBefore == 0 {
		nt := c.peekRaw()
		c.pos++
		name = string(nt.Span.Slice(c.src))
		nameSpan = nt.Span
	}

	var typeStr string
	if c.peekRaw().Kind == TokColon && c.peekRaw().Flags&TokenFlagNewlineBefore == 0 {
		c.pos++
	}
	if c.peekRaw().Kind == TokGoType && c.peekRaw().Flags&TokenFlagNewlineBefore == 0 {
		gt := c.peekRaw()
		c.pos++
		typeStr = strings.TrimSpace(string(gt.Span.Slice(c.src)))
	}

	var eqSpan Span
	hasEq := false
	if (c.peekRaw().Kind == TokAssign || c.peekRaw().Kind == TokColonAssign) && c.peekRaw().Flags&TokenFlagNewlineBefore == 0 {
		eqSpan = c.peekRaw().Span
		hasEq = true
		c.pos++
	}

	if !hasEq {
		lineEnd := c.lineEndFrom(max(dirTok.Span.End, nameSpan.End))
		if c.cur <= lineEnd {
			pref := ""
			if name != "" && c.cur >= nameSpan.Start {
				pref = string(c.src[nameSpan.Start:min(c.cur, nameSpan.End)])
			}
			c.fill(ZoneDirectiveHeader, c.innermostTag(), "@let", pref)
			return true
		}
		return false
	}

	if c.cur < eqSpan.End {
		pref := ""
		if name != "" && c.cur >= nameSpan.Start {
			pref = string(c.src[nameSpan.Start:min(c.cur, nameSpan.End)])
		}
		c.fill(ZoneDirectiveHeader, c.innermostTag(), "@let", pref)
		return true
	}

	var exprSpan Span
	exprStop := c.lineEndFrom(eqSpan.End)
	if c.peekRaw().Kind == TokGoExpr {
		et := c.peekRaw()
		c.pos++
		exprSpan = et.Span
		if et.Span.End > exprStop {
			exprStop = et.Span.End
		}
	}
	if c.peekRaw().Kind == TokSemi {
		st := c.peekRaw()
		exprStop = st.Span.Start
		c.pos++
	} else if c.peekRaw().Span.Start < exprStop {
		exprStop = c.peekRaw().Span.Start
	}

	if c.cur <= exprStop {
		c.goExprZone(c.innermostTag(), "@let", eqSpan.End)
		return true
	}

	detail := typeStr
	if detail == "" {
		detail = "= " + strings.TrimSpace(string(exprSpan.Slice(c.src)))
	}
	if name != "" && len(c.frames) > 0 {
		top := &c.frames[len(c.frames)-1]
		top.bindings = append(top.bindings, LocalBinding{Name: name, Detail: detail, Line: letLine})
	}
	return false
}

// classifyStyle classifies a cursor inside `<style>...</style>` using TokenizeStyle
// over `[bodyStart, c.cur)`.
func (c *tokenCursorClassifier) classifyStyle(bodyStart int) {
	stoks := TokenizeStyle(c.src, Span{Start: bodyStart, End: c.cur})
	if len(stoks) == 0 {
		c.fill(ZoneStyleSelector, "style", "", "")
		return
	}
	// Trailing EOF is always stoks[len(stoks)-1].
	nonEOF := stoks[:len(stoks)-1]
	if len(nonEOF) > 0 {
		last := nonEOF[len(nonEOF)-1]
		if last.Kind == StyleTokComment && isCursorInCommentSpan(c.src, last.Span, last.Flags, c.cur) {
			c.fill(ZoneTopLevel, "style", "", "")
			return
		}
	}

	depth := 0
	stmtStart := 0
	colonIdx := -1
	for i, t := range nonEOF {
		if t.Kind == StyleTokComment {
			continue
		}
		switch t.Kind {
		case StyleTokLBrace:
			depth++
			stmtStart = i + 1
			colonIdx = -1
		case StyleTokRBrace:
			if depth > 0 {
				depth--
			}
			stmtStart = i + 1
			colonIdx = -1
		case StyleTokSemi, StyleTokNewline:
			stmtStart = i + 1
			colonIdx = -1
		case StyleTokColon:
			if depth >= 1 && colonIdx < 0 {
				// First non-comment token of statement must not be `&` (`&:hover`)
				firstKind := StyleTokEOF
				for k := stmtStart; k < i; k++ {
					if nonEOF[k].Kind != StyleTokComment {
						firstKind = nonEOF[k].Kind
						break
					}
				}
				if firstKind != StyleTokAmp {
					colonIdx = i
				}
			}
		}
	}

	// Collect non-comment tokens of the active statement up to c.cur.
	var stmt []StyleToken
	for k := stmtStart; k < len(nonEOF); k++ {
		if nonEOF[k].Kind != StyleTokComment {
			stmt = append(stmt, nonEOF[k])
		}
	}

	var trailing StyleToken
	hasTrailing := false
	if len(stmt) > 0 && stmt[len(stmt)-1].Span.End == c.cur {
		trailing = stmt[len(stmt)-1]
		hasTrailing = true
	}

	switch {
	case depth == 0:
		pref := ""
		if hasTrailing {
			switch trailing.Kind {
			case StyleTokClass:
				pref = strings.TrimPrefix(string(trailing.Span.Slice(c.src)), ".")
			case StyleTokDot:
				pref = ""
			default:
				pref = string(trailing.Span.Slice(c.src))
			}
		}
		c.fill(ZoneStyleSelector, "style", "", pref)

	case len(stmt) > 0 && stmt[0].Kind == StyleTokAmp:
		pref := ""
		if hasTrailing && trailing.Kind == StyleTokIdent {
			pref = string(trailing.Span.Slice(c.src))
		}
		c.fill(ZoneStyleSelector, "style", "&", pref)

	case colonIdx >= 0:
		key := ""
		for k := stmtStart; k < colonIdx; k++ {
			if nonEOF[k].Kind != StyleTokComment {
				key += string(nonEOF[k].Span.Slice(c.src))
			}
		}
		key = strings.TrimSpace(key)
		pref := ""
		if hasTrailing && trailing.Span.Start > nonEOF[colonIdx].Span.End-1 && trailing.Kind != StyleTokColon {
			pref = string(trailing.Span.Slice(c.src))
		}
		c.fill(ZoneStylePropValue, "style", key, pref)

	default:
		attr := ""
		if depth >= 2 {
			attr = "pseudo"
		}
		pref := ""
		if hasTrailing {
			pref = string(trailing.Span.Slice(c.src))
		}
		c.fill(ZoneStylePropKey, "style", attr, pref)
	}
}

func wordBeforeBytes(src []byte, cur, minOff int) string {
	j := cur
	for j > minOff && (isIdentChar(src[j-1]) || strings.IndexByte(".$@:-", src[j-1]) >= 0) {
		j--
	}
	return string(src[j:cur])
}

func goPrefixBeforeBytes(src []byte, minOff, cur int) string {
	if minOff > cur {
		minOff = cur
	}
	j := cur
	for j > minOff && (isIdentChar(src[j-1]) || src[j-1] == '.' || src[j-1] == '$') {
		j--
	}
	return string(src[j:cur])
}
