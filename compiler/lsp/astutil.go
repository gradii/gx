package lsp

// AST traversal and exact Span helpers shared by gx lsp features.
// Built directly over compiler.FileAST Spans (zero backwards string heuristics).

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

// tagSpan returns the exact byte span of el's tag name (after '<').
func tagSpan(_ []byte, el *compiler.ElementNode) (int, int) {
	return el.TagSpan.Start, el.TagSpan.End
}

// attrSpan returns the exact byte span of a raw attribute name (`@Click`, `model:Text`, `class:active`).
func attrSpan(_ []byte, a compiler.AttrDecl) (int, int) {
	return a.NameSpan.Start, a.NameSpan.End
}

// attrNameOnlySpan returns the exact span of a.Name inside the raw attribute (skipping prefixes).
func attrNameOnlySpan(_ []byte, a compiler.AttrDecl) (int, int) {
	if !a.KeySpan.IsEmpty() {
		return a.KeySpan.Start, a.KeySpan.End
	}
	return a.NameSpan.Start, a.NameSpan.End
}

// slotSpan returns the exact span of a `<:Name` slot fill's name.
func slotSpan(_ []byte, ns compiler.NamedSlotFill) (int, int) {
	return ns.NameSpan.Start, ns.NameSpan.End
}

// classValueSpan locates class token cn inside a `class="..."` static attribute's InnerValueSpan.
func classValueSpan(text []byte, a compiler.AttrDecl, cn string) (int, int, bool) {
	if a.InnerValueSpan.IsEmpty() || a.InnerValueSpan.End > len(text) {
		return 0, 0, false
	}
	val := string(a.InnerValueSpan.Slice(text))
	start := -1
	for i := 0; i <= len(val); i++ {
		if i == len(val) || val[i] == ' ' || val[i] == '\t' {
			if start >= 0 {
				if val[start:i] == cn {
					return a.InnerValueSpan.Start + start, a.InnerValueSpan.Start + i, true
				}
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	return 0, 0, false
}

// scanImplicitGoVars scans a Go expression span for `$event`, `$index`, `$count`,
// `$first`, `$last`, `$even`, `$odd`, skipping Go string/rune/raw literals and comments.
func scanImplicitGoVars(src []byte, sp compiler.Span, visit func(name string, start, end int)) {
	limit := min(sp.End, len(src))
	i := max(0, sp.Start)
	for i < limit {
		ch := src[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			q := ch
			i++
			if q == '`' {
				for i < limit && src[i] != '`' {
					i++
				}
				i++
				continue
			}
			for i < limit {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == q || src[i] == '\n' {
					i++
					break
				}
				i++
			}
			continue
		}
		if ch == '/' && i+1 < limit {
			if src[i+1] == '/' {
				i += 2
				for i < limit && src[i] != '\n' {
					i++
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < limit && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i += 2
				continue
			}
		}
		if ch == '$' && i+1 < limit && isIdentByte(src[i+1]) {
			j := i + 1
			for j < limit && isIdentByte(src[j]) {
				j++
			}
			name := string(src[i:j])
			switch name {
			case "$event", "$index", "$count", "$first", "$last", "$even", "$odd":
				visit(name, i, j)
			}
			i = j
			continue
		}
		i++
	}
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

// elementAtOffset returns the innermost element whose opening tag `<Tag ...>` contains off.
func elementAtOffset(_ []byte, ast *compiler.FileAST, off int) (*compiler.ComponentDecl, *compiler.ElementNode) {
	var bc *compiler.ComponentDecl
	var best *compiler.ElementNode
	bestStart := -1
	walkElements(ast, func(c *compiler.ComponentDecl, el *compiler.ElementNode) {
		if !el.OpenSpan.IsEmpty() && off >= el.OpenSpan.Start && off < el.OpenSpan.End && el.OpenSpan.Start > bestStart {
			best, bc, bestStart = el, c, el.OpenSpan.Start
		}
	})
	return bc, best
}

// namedSlotAtOffset returns the parent element and NamedSlotFill when off is on `<:Slot` or `</:Slot`.
func namedSlotAtOffset(text []byte, ast *compiler.FileAST, off int) (*compiler.ElementNode, *compiler.NamedSlotFill, compiler.Span) {
	var parent *compiler.ElementNode
	var hit *compiler.NamedSlotFill
	var hitSpan compiler.Span
	walkElements(ast, func(_ *compiler.ComponentDecl, el *compiler.ElementNode) {
		for i := range el.NamedSlots {
			ns := &el.NamedSlots[i]
			if !ns.NameSpan.IsEmpty() && off >= ns.NameSpan.Start && off <= ns.NameSpan.End {
				parent, hit, hitSpan = el, ns, ns.NameSpan
				return
			}
			if !ns.CloseTagSpan.IsEmpty() {
				cs := ns.CloseTagSpan
				if cs.Len() > 0 && cs.Start < len(text) && text[cs.Start] == ':' {
					cs.Start++
				}
				if off >= cs.Start && off <= cs.End {
					parent, hit, hitSpan = el, ns, cs
					return
				}
			}
		}
	})
	return parent, hit, hitSpan
}

// styleAtOffset locates the `.class` selector or style property key at off.
func styleAtOffset(ast *compiler.FileAST, off int) (*compiler.ComponentDecl, *compiler.StyleRuleDecl, *compiler.StylePropDecl) {
	for i := range ast.Components {
		c := &ast.Components[i]
		for ri := range c.Styles {
			r := &c.Styles[ri]
			if !r.SelectorSpan.IsEmpty() && off >= r.SelectorSpan.Start && off <= r.SelectorSpan.End {
				return c, r, nil
			}
			for pi := range r.Props {
				p := &r.Props[pi]
				if !p.KeySpan.IsEmpty() && off >= p.KeySpan.Start && off <= p.KeySpan.End {
					return c, r, p
				}
			}
			for psi := range r.Pseudos {
				ps := &r.Pseudos[psi]
				for pi := range ps.Props {
					p := &ps.Props[pi]
					if !p.KeySpan.IsEmpty() && off >= p.KeySpan.Start && off <= p.KeySpan.End {
						return c, r, p
					}
				}
			}
		}
	}
	return nil, nil, nil
}
