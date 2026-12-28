package lsp

// textDocument/semanticTokens/full: disambiguates Catalog widgets vs user
// components, events, reactive attributes, <style> classes/keys/tokens, gx
// directives, and implicit $variables. New code (gx tooling).

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/gradii/gx/compiler"
)

type semTok struct{ start, end, typ, mods int }

var (
	reDirective   = regexp.MustCompile(`@(?:else if|if|show|else|for|empty|switch|case|default|key|let)\b`)
	reImplicitVar = regexp.MustCompile(`\$(?:event|index|count|first|last|even|odd)\b`)
	reCompHeader  = regexp.MustCompile(`(?m)^\s*(component)\b`)
	reParamKind   = regexp.MustCompile(`(?m)^\s*(in|model|out|slot)\s+[A-Za-z_]`)
	reStyleSel    = regexp.MustCompile(`\.([A-Za-z_][\w-]*)\s*\{`)
	reStyleKey    = regexp.MustCompile(`([A-Za-z][\w-]*)\s*:`)
	rePseudo      = regexp.MustCompile(`&:([a-z]+)`)
)

func (s *server) semanticTokensFull(_ context.Context, p struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	return SemanticTokens{Data: encodeSemTokens(d.text, s.collectSemTokens(d))}, nil
}

func (s *server) collectSemTokens(d *document) []semTok {
	cat := s.opts.Catalog
	ast := mustAST(d)
	comps := s.ws.allComponents(d)
	var toks []semTok
	add := func(st, en, typ, mods int) {
		if en > st {
			toks = append(toks, semTok{st, en, typ, mods})
		}
	}
	styles := styleBlocks(d.text)
	inStyle := func(off int) bool {
		for _, b := range styles {
			if off >= b[0] && off < b[1] {
				return true
			}
		}
		return false
	}
	for _, m := range reCompHeader.FindAllSubmatchIndex(d.text, -1) {
		add(m[2], m[3], stKeyword, 0)
	}
	for i := range ast.Components {
		c := &ast.Components[i]
		r := componentNameRange(d.text, c)
		add(offsetAt(d.text, r.Start), offsetAt(d.text, r.End), stClass, smDeclaration)
	}
	for _, m := range reParamKind.FindAllSubmatchIndex(d.text, -1) {
		if !inStyle(m[2]) && insideParams(ast, d.text, m[2]) {
			add(m[2], m[3], stKeyword, 0)
		}
	}
	walkElements(ast, func(_ *compiler.ComponentDecl, el *compiler.ElementNode) {
		ts, te := tagSpan(d.text, el)
		_, native := cat.LookupWidget(el.Tag)
		_, isComp := comps[el.Tag]
		switch {
		case native:
			add(ts, te, stClass, smDefaultLibrary)
		case isStructuralTag(el.Tag):
			add(ts, te, stKeyword, 0)
		case isComp || el.Tag != "":
			if i := strings.LastIndexByte(el.Tag, '.'); i >= 0 {
				add(ts, ts+i, stNamespace, 0)
				add(ts+i+1, te, stClass, 0)
			} else {
				add(ts, te, stClass, 0)
			}
		}
		for _, ns := range el.NamedSlots {
			ss, se := slotSpan(d.text, ns)
			add(ss, se, stParameter, 0)
		}
		for _, a := range el.Attrs {
			as, ae := attrSpan(d.text, a)
			switch a.Kind {
			case compiler.AttrEvent:
				add(as, ae, stEvent, 0)
			case compiler.AttrModel, compiler.AttrTween, compiler.AttrTransition, compiler.AttrRawProp, compiler.AttrClassCond:
				if ns, ne := attrNameOnlySpan(d.text, a); ns > as {
					add(as, ns, stMacro, 0)
					add(ns, ne, stProperty, 0)
				} else {
					add(as, ae, stProperty, 0)
				}
			default:
				add(as, ae, stProperty, 0)
				if a.Name == "class" && a.Kind == compiler.AttrStaticString {
					for _, cn := range strings.Fields(a.Value) {
						if cs, ce, ok := findClassInAttr(d.text, ae, cn); ok {
							add(cs, ce, stType, 0)
						}
					}
				}
			}
		}
	})
	for _, m := range reDirective.FindAllIndex(d.text, -1) {
		if !inStyle(m[0]) {
			add(m[0], m[1], stKeyword, 0)
		}
	}
	for _, m := range reImplicitVar.FindAllIndex(d.text, -1) {
		add(m[0], m[1], stVariable, smDefaultLibrary|smReadonly)
	}
	for _, b := range styles {
		body := maskStyleStrings(d.text[b[0]:b[1]])
		for _, m := range reStyleSel.FindAllSubmatchIndex(body, -1) {
			add(b[0]+m[2], b[0]+m[3], stType, smDeclaration)
		}
		for _, m := range rePseudo.FindAllSubmatchIndex(body, -1) {
			add(b[0]+m[2], b[0]+m[3], stKeyword, 0)
		}
		for _, m := range reStyleKey.FindAllSubmatchIndex(body, -1) {
			if isStylePropKnown(cat, string(body[m[2]:m[3]])) {
				add(b[0]+m[2], b[0]+m[3], stProperty, 0)
			}
		}
		for _, m := range reTokenRef.FindAllIndex(body, -1) {
			name := strings.TrimRight(string(body[m[0]:m[1]]), ".-")
			if _, ok := cat.LookupColorToken(name); ok {
				add(b[0]+m[0], b[0]+m[0]+len(name), stVariable, smReadonly)
			}
		}
		for _, m := range reHexColor.FindAllIndex(body, -1) {
			if _, ok := parseHexColor(string(body[m[0]:m[1]])); ok {
				add(b[0]+m[0], b[0]+m[1], stNumber, 0)
			}
		}
	}
	return toks
}

// insideParams reports whether off lies inside a component's `(...)` parameter list.
func insideParams(ast *compiler.FileAST, text []byte, off int) bool {
	line := posAt(text, off).Line + 1
	for i := range ast.Components {
		c := &ast.Components[i]
		last := c.Line
		for _, p := range c.Params {
			last = max(last, p.Line)
		}
		if line > c.Line && line <= last {
			return true
		}
	}
	return false
}

// encodeSemTokens sorts, de-overlaps, splits per line, and delta-encodes tokens.
func encodeSemTokens(text []byte, toks []semTok) []uint32 {
	sort.SliceStable(toks, func(i, j int) bool { return toks[i].start < toks[j].start })
	out := make([]uint32, 0, len(toks)*5)
	prevLine, prevChar, lastEnd := 0, 0, -1
	for _, t := range toks {
		if t.start < lastEnd || t.end > len(text) {
			continue
		}
		if i := indexByteFrom(text[:t.end], '\n', t.start); i >= 0 {
			t.end = i // single-line tokens only.
		}
		sp, ep := posAt(text, t.start), posAt(text, t.end)
		if ep.Character <= sp.Character {
			continue
		}
		dl := sp.Line - prevLine
		dc := sp.Character
		if dl == 0 {
			dc = sp.Character - prevChar
		}
		out = append(out, uint32(dl), uint32(dc), uint32(ep.Character-sp.Character), uint32(t.typ), uint32(t.mods))
		prevLine, prevChar, lastEnd = sp.Line, sp.Character, t.end
	}
	return out
}
