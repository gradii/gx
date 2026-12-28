package compiler

import (
	"fmt"
	"strings"
)

// ParseStyle parses a `<style>` block interior `src[bodySpan.Start:bodySpan.End]`
// strictly, returning the first syntax error formatted as `<filename>:<line>: <msg>`.
func ParseStyle(filename string, src []byte, bodySpan Span, li *LineIndex) ([]StyleRuleDecl, error) {
	if li == nil {
		li = NewLineIndex(src)
	}
	rules, diags := ParseStyleRecover(filename, src, bodySpan, li)
	if len(diags) > 0 {
		d := diags[0]
		return nil, fmt.Errorf("%s:%d: %s", filename, d.Pos.Line, d.Message)
	}
	return rules, nil
}

// ParseStyleRecover parses a `<style>` block interior with single-pass rule- and
// declaration-level error recovery, preserving intact rules and properties alongside
// exact ParseDiagnostics.
func ParseStyleRecover(filename string, src []byte, bodySpan Span, li *LineIndex) ([]StyleRuleDecl, []ParseDiagnostic) {
	if li == nil {
		li = NewLineIndex(src)
	}
	sp := &styleParser{
		filename: filename,
		src:      src,
		li:       li,
		toks:     TokenizeStyle(src, bodySpan),
	}
	rules := sp.parseRules()
	return rules, sp.diags
}

type styleParser struct {
	filename string
	src      []byte
	li       *LineIndex
	toks     []StyleToken
	pos      int
	diags    []ParseDiagnostic
}

func (p *styleParser) peek() StyleToken {
	if p.pos >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.pos]
}

func (p *styleParser) next() StyleToken {
	tok := p.peek()
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return tok
}

func (p *styleParser) addDiag(sp Span, msg string) {
	start := sp.Start
	end := sp.End
	if end <= start {
		pos := p.li.PosAt(start)
		lineSpan := p.li.NonWSLineSpan(p.src, pos.Line)
		if lineSpan.End > lineSpan.Start {
			start, end = lineSpan.Start, lineSpan.End
		}
	}
	p.diags = append(p.diags, ParseDiagnostic{
		Pos:     p.li.PosAt(start),
		EndPos:  p.li.PosAt(end),
		Message: msg,
	})
}

func (p *styleParser) checkTrivia(tok StyleToken) {
	if tok.Kind == StyleTokComment && tok.Flags&TokenFlagUnterminated != 0 {
		p.addDiag(tok.Span, "unterminated block comment in <style>")
	}
}

func (p *styleParser) skipTriviaAndSeps() {
	for {
		tok := p.peek()
		if tok.Kind == StyleTokComment {
			p.checkTrivia(p.next())
			continue
		}
		if tok.Kind == StyleTokNewline || tok.Kind == StyleTokSemi {
			p.next()
			continue
		}
		break
	}
}

func (p *styleParser) skipCommentsAndNewlines() {
	for {
		tok := p.peek()
		if tok.Kind == StyleTokComment {
			p.checkTrivia(p.next())
			continue
		}
		if tok.Kind == StyleTokNewline {
			p.next()
			continue
		}
		break
	}
}

func (p *styleParser) skipInlineComments() {
	for p.peek().Kind == StyleTokComment {
		p.checkTrivia(p.next())
	}
}

func (p *styleParser) syncToNextTopRule() {
	depth := 0
	for {
		tok := p.peek()
		switch tok.Kind {
		case StyleTokEOF:
			return
		case StyleTokComment:
			p.checkTrivia(p.next())
		case StyleTokLBrace:
			depth++
			p.next()
		case StyleTokRBrace:
			p.next()
			if depth <= 1 {
				return
			}
			depth--
		case StyleTokClass:
			if depth == 0 {
				return
			}
			p.next()
		default:
			p.next()
		}
	}
}

func (p *styleParser) syncToDeclEnd() {
	depth := 0
	for {
		tok := p.peek()
		switch tok.Kind {
		case StyleTokEOF:
			return
		case StyleTokComment:
			p.checkTrivia(p.next())
		case StyleTokLBrace:
			depth++
			p.next()
		case StyleTokRBrace:
			if depth == 0 {
				return
			}
			depth--
			p.next()
			if depth == 0 {
				return
			}
		case StyleTokSemi, StyleTokNewline:
			if depth == 0 {
				p.next()
				return
			}
			p.next()
		default:
			p.next()
		}
	}
}

func (p *styleParser) parseRules() []StyleRuleDecl {
	var rules []StyleRuleDecl
	for {
		p.skipTriviaAndSeps()
		tok := p.peek()
		if tok.Kind == StyleTokEOF {
			break
		}
		if tok.Kind == StyleTokDot {
			dot := p.next()
			p.addDiag(dot.Span, "empty class name in <style>")
			p.syncToNextTopRule()
			continue
		}
		if tok.Kind != StyleTokClass {
			bad := p.next()
			ch := byte('?')
			if bad.Span.Start < len(p.src) {
				ch = p.src[bad.Span.Start]
			}
			p.addDiag(bad.Span, fmt.Sprintf("expected '.className' in <style>, found %q", ch))
			if bad.Kind == StyleTokLBrace {
				// Skip stray block `{ ... }`
				depth := 1
				for depth > 0 && p.peek().Kind != StyleTokEOF {
					t := p.next()
					p.checkTrivia(t)
					if t.Kind == StyleTokLBrace {
						depth++
					} else if t.Kind == StyleTokRBrace {
						depth--
					}
				}
			} else {
				p.syncToNextTopRule()
			}
			continue
		}

		clsTok := p.next()
		selSpan := clsTok.Span
		nameSpan := Span{Start: selSpan.Start + 1, End: selSpan.End}
		clsName := string(nameSpan.Slice(p.src))
		ruleLine, _ := p.li.LineCol(selSpan.Start)

		p.skipCommentsAndNewlines()
		if p.peek().Kind != StyleTokLBrace {
			errSpan := selSpan
			if p.peek().Kind != StyleTokEOF {
				errSpan = p.peek().Span
			}
			p.addDiag(errSpan, fmt.Sprintf("expected '{' after .%s", clsName))
			p.syncToNextTopRule()
			continue
		}
		openBrace := p.next()

		props, pseudos := p.parseRuleBody(true)

		if p.peek().Kind == StyleTokRBrace {
			closeBrace := p.next()
			rules = append(rules, StyleRuleDecl{
				ClassName:    clsName,
				Props:        props,
				Pseudos:      pseudos,
				Line:         ruleLine,
				SelectorSpan: selSpan,
				NameSpan:     nameSpan,
				BodySpan:     Span{Start: openBrace.Span.End, End: closeBrace.Span.Start},
				Span:         Span{Start: selSpan.Start, End: closeBrace.Span.End},
			})
			continue
		}

		// Unclosed rule `{`: report diagnostic, and keep the rule only if it already
		// contains at least one valid property or pseudo-state block.
		p.addDiag(selSpan, fmt.Sprintf(".%s: unclosed '{'", clsName))
		if len(props) > 0 || len(pseudos) > 0 {
			endOff := p.peek().Span.Start
			rules = append(rules, StyleRuleDecl{
				ClassName:    clsName,
				Props:        props,
				Pseudos:      pseudos,
				Line:         ruleLine,
				SelectorSpan: selSpan,
				NameSpan:     nameSpan,
				BodySpan:     Span{Start: openBrace.Span.End, End: endOff},
				Span:         Span{Start: selSpan.Start, End: endOff},
			})
		}
	}
	return rules
}

func (p *styleParser) parseRuleBody(allowPseudos bool) ([]StylePropDecl, []StylePseudoDecl) {
	var props []StylePropDecl
	var pseudos []StylePseudoDecl

	for {
		p.skipTriviaAndSeps()
		tok := p.peek()
		if tok.Kind == StyleTokRBrace || tok.Kind == StyleTokEOF {
			return props, pseudos
		}
		// Recovery: if the author forgot `}` before the next `.otherClass {` rule,
		// unwind cleanly so the outer loop parses `.otherClass` without losing it.
		if tok.Kind == StyleTokClass {
			return props, pseudos
		}

		// Pseudo-state block: `&:hover { ... }` or `:hover { ... }`
		if tok.Kind == StyleTokAmp || tok.Kind == StyleTokColon {
			psStart := tok.Span.Start
			var ampSpan Span
			if tok.Kind == StyleTokAmp {
				ampSpan = p.next().Span
				p.skipInlineComments()
			}
			if p.peek().Kind != StyleTokColon {
				p.addDiag(Span{Start: psStart, End: max(psStart+1, ampSpan.End)}, "expected ':state' after '&'")
				p.syncToDeclEnd()
				continue
			}
			colonTok := p.next()
			p.skipInlineComments()
			if p.peek().Kind != StyleTokIdent {
				p.addDiag(Span{Start: psStart, End: colonTok.Span.End}, "expected ':state' after '&'")
				p.syncToDeclEnd()
				continue
			}
			stateTok := p.next()
			stateName := string(stateTok.Span.Slice(p.src))

			p.skipCommentsAndNewlines()
			if p.peek().Kind != StyleTokLBrace {
				errSpan := stateTok.Span
				if p.peek().Kind != StyleTokEOF {
					errSpan = p.peek().Span
				}
				p.addDiag(errSpan, fmt.Sprintf("expected '{' after :%s", stateName))
				p.syncToDeclEnd()
				continue
			}
			subOpen := p.next()
			if !allowPseudos {
				p.addDiag(Span{Start: psStart, End: stateTok.Span.End}, fmt.Sprintf("nested pseudo-state :%s is not allowed", stateName))
			}
			subProps, _ := p.parseRuleBody(false)
			endOff := p.peek().Span.Start
			if p.peek().Kind == StyleTokRBrace {
				subClose := p.next()
				endOff = subClose.Span.End
				if allowPseudos {
					pseudos = append(pseudos, StylePseudoDecl{
						State:     stateName,
						Props:     subProps,
						AmpSpan:   ampSpan,
						StateSpan: stateTok.Span,
						BodySpan:  Span{Start: subOpen.Span.End, End: subClose.Span.Start},
						Span:      Span{Start: psStart, End: endOff},
					})
				}
				continue
			}
			p.addDiag(Span{Start: psStart, End: stateTok.Span.End}, fmt.Sprintf(":%s: unclosed '{'", stateName))
			if allowPseudos && len(subProps) > 0 {
				pseudos = append(pseudos, StylePseudoDecl{
					State:     stateName,
					Props:     subProps,
					AmpSpan:   ampSpan,
					StateSpan: stateTok.Span,
					BodySpan:  Span{Start: subOpen.Span.End, End: endOff},
					Span:      Span{Start: psStart, End: endOff},
				})
			}
			return props, pseudos
		}

		// Property declaration: `<key>: <value tokens...>;`
		if tok.Kind != StyleTokIdent {
			bad := p.next()
			p.addDiag(bad.Span, "expected ':' in style property")
			p.syncToDeclEnd()
			continue
		}
		keyTok := p.next()
		key := string(keyTok.Span.Slice(p.src))
		pLine, _ := p.li.LineCol(keyTok.Span.Start)

		p.skipInlineComments()
		if p.peek().Kind != StyleTokColon {
			p.addDiag(keyTok.Span, "expected ':' in style property")
			p.syncToDeclEnd()
			continue
		}
		colonTok := p.next()

		// Collect property value tokens up to `;`, `\n`, `}`, or EOF.
		firstIdx := -1
		lastIdx := -1
		hasMidComment := false
		hadError := false

		for {
			vt := p.peek()
			if vt.Kind == StyleTokSemi || vt.Kind == StyleTokNewline || vt.Kind == StyleTokRBrace || vt.Kind == StyleTokEOF {
				break
			}
			idx := p.pos
			p.next()
			if vt.Kind == StyleTokComment {
				p.checkTrivia(vt)
				if firstIdx >= 0 {
					hasMidComment = true
				}
				continue
			}
			if vt.Kind == StyleTokString && vt.Flags&TokenFlagUnterminated != 0 {
				p.addDiag(vt.Span, fmt.Sprintf("unterminated string literal in style property %q", key))
				hadError = true
			}
			if firstIdx < 0 {
				firstIdx = idx
			}
			lastIdx = idx
		}

		declEnd := colonTok.Span.End
		if p.peek().Kind == StyleTokSemi {
			declEnd = p.next().Span.End
		} else if p.peek().Kind == StyleTokNewline {
			p.next()
		}

		if firstIdx < 0 {
			p.addDiag(Span{Start: keyTok.Span.Start, End: colonTok.Span.End}, fmt.Sprintf("missing value for style property %q", key))
			continue
		}
		if hadError {
			continue
		}

		var valToks []StyleToken
		if !hasMidComment {
			// Zero-copy sub-slice into p.toks!
			valToks = p.toks[firstIdx : lastIdx+1]
		} else {
			valToks = make([]StyleToken, 0, lastIdx-firstIdx+1)
			for k := firstIdx; k <= lastIdx; k++ {
				if p.toks[k].Kind != StyleTokComment {
					valToks = append(valToks, p.toks[k])
				}
			}
		}

		valSpan := Span{Start: valToks[0].Span.Start, End: valToks[len(valToks)-1].Span.End}
		if declEnd < valSpan.End {
			declEnd = valSpan.End
		}
		valStr := normalizeStyleTokensValue(p.src, valToks)
		if key != "" && valStr != "" {
			props = append(props, StylePropDecl{
				Key:         key,
				Value:       valStr,
				Line:        pLine,
				KeySpan:     keyTok.Span,
				ValueSpan:   valSpan,
				ValueTokens: valToks,
				Span:        Span{Start: keyTok.Span.Start, End: declEnd},
			})
		}
	}
}

// normalizeStyleTokensValue reconstructs the canonical single-space-normalized
// property value string from valToks, preserving adjacency when tokens had no
// intervening whitespace/comment in src.
func normalizeStyleTokensValue(src []byte, valToks []StyleToken) string {
	if len(valToks) == 0 {
		return ""
	}
	if len(valToks) == 1 {
		return string(valToks[0].Span.Slice(src))
	}
	var b strings.Builder
	b.Grow(valToks[len(valToks)-1].Span.End - valToks[0].Span.Start)
	for i, vt := range valToks {
		if i > 0 && vt.Span.Start > valToks[i-1].Span.End {
			b.WriteByte(' ')
		}
		b.Write(vt.Span.Slice(src))
	}
	return b.String()
}
