package lsp

// AST traversal and source-span helpers shared by gx lsp features.
// New code (gx tooling) over compiler.FileAST.

import (
	"sort"
	"strings"

	"github.com/gradii/gx/compiler"
)

// walkNodes visits every template node depth-first. visit returns false to skip children.
func walkNodes(nodes []compiler.Node, visit func(n compiler.Node) bool) {
	for _, n := range nodes {
		if n == nil || !visit(n) {
			continue
		}
		switch t := n.(type) {
		case *compiler.ElementNode:
			walkNodes(t.Children, visit)
			for _, ns := range t.NamedSlots {
				walkNodes(ns.Content, visit)
			}
		case *compiler.IfNode:
			for _, b := range t.Branches {
				walkNodes(b.Body, visit)
			}
			walkNodes(t.ElseBody, visit)
		case *compiler.SwitchNode:
			for _, c := range t.Cases {
				walkNodes(c.Body, visit)
			}
			walkNodes(t.DefaultBody, visit)
		case *compiler.ForNode:
			walkNodes(t.Body, visit)
			walkNodes(t.EmptyBody, visit)
		case *compiler.KeyNode:
			walkNodes(t.Body, visit)
		}
	}
}

// walkElements visits every ElementNode in a file together with its component.
func walkElements(ast *compiler.FileAST, visit func(c *compiler.ComponentDecl, el *compiler.ElementNode)) {
	for i := range ast.Components {
		c := &ast.Components[i]
		walkNodes(c.Body, func(n compiler.Node) bool {
			if el, ok := n.(*compiler.ElementNode); ok {
				visit(c, el)
			}
			return true
		})
	}
}

// tagSpan returns the byte span of el's tag name (after '<').
func tagSpan(text []byte, el *compiler.ElementNode) (int, int) {
	s := compilerPosOffset(text, el.Pos)
	if s < len(text) && text[s] == '<' {
		s++
	}
	if s+len(el.Tag) <= len(text) && string(text[s:s+len(el.Tag)]) == el.Tag {
		return s, s + len(el.Tag)
	}
	ws, we := wordAt(text, s, ".:")
	return ws, we
}

// rawAttrName reconstructs the attribute as written (`@Click`, `model:Text`, ...).
func rawAttrName(a compiler.AttrDecl) string {
	switch a.Kind {
	case compiler.AttrEvent:
		return "@" + a.Name
	case compiler.AttrModel:
		return "model:" + a.Name
	case compiler.AttrClassCond:
		return "class:" + a.Name
	case compiler.AttrRawProp:
		return "raw:" + a.Name
	case compiler.AttrTween:
		return "@tween:" + a.Name
	case compiler.AttrTransition:
		if a.Name == "" {
			return "@transition"
		}
		return "@transition:" + a.Name
	case compiler.AttrRef:
		return "ref"
	}
	return a.Name
}

// attrSpan returns the byte span of a raw attribute name (`@Click`, `model:Text`, `class:active`).
// Expression attributes carry the `{` position, so the name is located just before `=`.
func attrSpan(text []byte, a compiler.AttrDecl) (int, int) {
	s := compilerPosOffset(text, a.Pos)
	raw := rawAttrName(a)
	if raw != "" && !(s+len(raw) <= len(text) && string(text[s:s+len(raw)]) == raw) {
		lo := max(0, s-len(raw)-64)
		seg := string(text[lo:s])
		if i := strings.LastIndex(seg, raw); i >= 0 && strings.TrimSpace(seg[i+len(raw):]) == "=" {
			return lo + i, lo + i + len(raw)
		}
	}
	e := s
	for e < len(text) && (isIdentByte(text[e]) || text[e] == '@' || text[e] == ':' || text[e] == '-') {
		e++
	}
	if e == s {
		e = min(s+len(a.Name), len(text))
	}
	return s, e
}

// attrNameOnlySpan returns the span of a.Name inside the raw attribute (skipping prefixes).
func attrNameOnlySpan(text []byte, a compiler.AttrDecl) (int, int) {
	s, e := attrSpan(text, a)
	raw := string(text[s:e])
	if a.Name != "" {
		if i := strings.LastIndex(raw, a.Name); i >= 0 {
			return s + i, s + i + len(a.Name)
		}
	}
	return s, e
}

// componentAtLine returns the component declared at or before the 1-based line.
func componentAtLine(ast *compiler.FileAST, line int) *compiler.ComponentDecl {
	var best *compiler.ComponentDecl
	for i := range ast.Components {
		c := &ast.Components[i]
		if c.Line <= line && (best == nil || c.Line > best.Line) {
			best = c
		}
	}
	return best
}

// localClasses lists the `.className` rules declared in c's <style> block.
func localClasses(c *compiler.ComponentDecl) []string {
	if c == nil {
		return nil
	}
	var out []string
	for _, r := range c.Styles {
		out = append(out, r.ClassName)
	}
	return out
}

func hasClass(c *compiler.ComponentDecl, name string) bool {
	for _, n := range localClasses(c) {
		if n == name {
			return true
		}
	}
	return false
}

// componentModNames are external Mods applied to a component's single root widget.
var componentModNames = map[string]bool{
	"class": true, "tooltip": true, "expand": true, "flex": true, "clip": true,
	"minWidth": true, "minHeight": true, "focusMode": true, "preset": true, "mouseFilter": true,
}

// layoutAttrNames are layout shorthands accepted on every native widget and single-root component.
var layoutAttrNames = []string{"expand", "flex", "clip", "minWidth", "minHeight", "focusMode", "preset", "mouseFilter"}

// nativeSpecialAttrs are accepted on native widgets outside the Catalog prop table.
var nativeSpecialAttrs = map[string]bool{
	"class": true, "testID": true, "hidden": true, "ref": true, "expand": true, "flex": true,
	"clip": true, "minWidth": true, "minHeight": true, "focusMode": true, "preset": true, "mouseFilter": true,
}

// isStructuralTag reports gx built-in structural tags with no Catalog/ComponentSig.
func isStructuralTag(tag string) bool {
	switch tag {
	case "slot", "Portal", "PortalOutlet", "PortalTemplate":
		return true
	}
	return strings.HasPrefix(tag, ":")
}

// paramsOfKind returns sorted parameter names of the given kind.
func paramsOfKind(sig compiler.ComponentSig, kind compiler.ParamKind) []string {
	var out []string
	for name, p := range sig.Params {
		if p.Kind == kind {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// findComponentDecl locates a component's declaration among the given parsed files.
func findComponentDecl(ast *compiler.FileAST, name string) *compiler.ComponentDecl {
	for i := range ast.Components {
		if ast.Components[i].Name == name {
			return &ast.Components[i]
		}
	}
	return nil
}

// enclosingElementAt returns the innermost element whose open tag starts before off
// on or before the given line, preferring the deepest match.
func elementAtOffset(text []byte, ast *compiler.FileAST, off int) (*compiler.ComponentDecl, *compiler.ElementNode) {
	var bc *compiler.ComponentDecl
	var best *compiler.ElementNode
	bestStart := -1
	walkElements(ast, func(c *compiler.ComponentDecl, el *compiler.ElementNode) {
		s := compilerPosOffset(text, el.Pos)
		if s <= off && s > bestStart {
			// The open tag must still contain off: stop at the first unquoted '>'.
			if openTagEnd(text, s) >= off {
				best, bc, bestStart = el, c, s
			}
		}
	})
	return bc, best
}

// openTagEnd returns the offset of the '>' terminating the open tag starting at s.
func openTagEnd(text []byte, s int) int {
	depth := 0
	var quote byte
	for i := s + 1; i < len(text); i++ {
		ch := text[i]
		switch {
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '`':
			quote = ch
		case ch == '{':
			depth++
		case ch == '}':
			depth--
		case ch == '>' && depth <= 0:
			return i
		case ch == '<' && depth <= 0:
			return i - 1
		}
	}
	return len(text)
}
