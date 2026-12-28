package lsp

// textDocument/semanticTokens/full: disambiguates Catalog widgets vs user
// components, events, reactive attributes, <style> classes/keys/tokens, gx
// directives, and implicit $variables using compiler.TokenizeTemplate and exact
// AST/StyleToken Spans (zero regexes).

import (
	"context"
	"sort"
	"strings"

	"github.com/gradii/gx/compiler"
)

type semTok struct{ start, end, typ, mods int }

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

	// 1. Template lexical tokens: `component` keyword, `@directives`, and Go-island `$variables`.
	for _, tk := range compiler.TokenizeTemplate(d.text) {
		switch tk.Kind {
		case compiler.TokKwComponent,
			compiler.TokDirIf, compiler.TokDirShow, compiler.TokDirElseIf, compiler.TokDirElse,
			compiler.TokDirFor, compiler.TokDirEmpty, compiler.TokDirSwitch, compiler.TokDirCase,
			compiler.TokDirDefault, compiler.TokDirKey, compiler.TokDirLet:
			add(tk.Span.Start, tk.Span.End, stKeyword, 0)

		case compiler.TokGoExpr, compiler.TokBlockParam:
			scanImplicitGoVars(d.text, tk.Span, func(_ string, start, end int) {
				add(start, end, stVariable, smDefaultLibrary|smReadonly)
			})
		}
	}

	// 2. Component declarations, parameter kind keywords, and `<style>` AST/tokens.
	emitStyleProps := func(props []compiler.StylePropDecl) {
		for _, prop := range props {
			if isStylePropKnown(cat, prop.Key) {
				add(prop.KeySpan.Start, prop.KeySpan.End, stProperty, 0)
			}
			for _, vt := range prop.ValueTokens {
				switch vt.Kind {
				case compiler.StyleTokDesignToken:
					name := strings.TrimRight(string(vt.Span.Slice(d.text)), ".-")
					if _, ok := cat.LookupColorToken(name); ok {
						add(vt.Span.Start, vt.Span.Start+len(name), stVariable, smReadonly)
					}
				case compiler.StyleTokHexColor:
					if _, ok := parseHexColor(string(vt.Span.Slice(d.text))); ok {
						add(vt.Span.Start, vt.Span.End, stNumber, 0)
					}
				}
			}
		}
	}

	for i := range ast.Components {
		c := &ast.Components[i]
		if !c.NameSpan.IsEmpty() {
			add(c.NameSpan.Start, c.NameSpan.End, stClass, smDeclaration)
		}
		for _, pd := range c.Params {
			add(pd.KindSpan.Start, pd.KindSpan.End, stKeyword, 0)
		}
		for _, rule := range c.Styles {
			add(rule.NameSpan.Start, rule.NameSpan.End, stType, smDeclaration)
			emitStyleProps(rule.Props)
			for _, ps := range rule.Pseudos {
				add(ps.StateSpan.Start, ps.StateSpan.End, stKeyword, 0)
				emitStyleProps(ps.Props)
			}
		}
	}

	// 3. Template element tags, named slots, and attributes.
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
						if cs, ce, ok := classValueSpan(d.text, a, cn); ok {
							add(cs, ce, stType, 0)
						}
					}
				}
			}
		}
	})

	return toks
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
