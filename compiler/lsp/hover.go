package lsp

// textDocument/hover: Catalog widgets (Godot 4.8 classes), component signatures,
// attributes/events ($event payload types), <style> classes and $tokens, plus
// gopls-backed Go expression hover. New code (gx tooling).

import (
	"context"
	"fmt"
	"strings"

	"github.com/gradii/gx/compiler"
)

func (s *server) hover(ctx context.Context, p TextDocumentPositionParams) (any, error) {
	if s.opts.hoverHook != nil {
		s.opts.hoverHook(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	off := offsetAt(d.text, p.Position)
	ast, _ := d.parse()
	cc := compiler.ClassifyCursor(d.text, ast, off)
	md, start, end := s.hoverMarkdown(d, ast, cc, off)
	if md == "" && isGoZone(cc.Zone) {
		if h, ok := s.goHover(ctx, d, off); ok {
			return h, nil
		}
	}
	if md == "" {
		return nil, nil
	}
	r := rangeAt(d.text, start, end)
	return &Hover{Contents: MarkupContent{Kind: "markdown", Value: md}, Range: &r}, nil
}

func (s *server) hoverMarkdown(d *document, ast *compiler.FileAST, cc compiler.CursorContext, off int) (string, int, int) {
	cat := s.opts.Catalog
	ws, we := wordAt(d.text, off, ".$-")
	word := string(d.text[ws:we])
	if strings.HasPrefix(word, "$") {
		if t, ok := cat.LookupColorToken(strings.TrimRight(word, ".-")); ok {
			return tokenDoc(t), ws, we
		}
		if doc, ok := implicitVars[word]; ok {
			for _, lv := range cc.LocalVars {
				if lv.Name == word && lv.Detail != "" {
					doc = lv.Detail
				}
			}
			return fmt.Sprintf("```go\n%s\n```\n%s", word, doc), ws, we
		}
	}
	comp, el := elementAtOffset(d.text, ast, off)
	if el != nil {
		if ts, te := tagSpan(d.text, el); off >= ts && off <= te {
			return s.tagHover(d, el.Tag), ts, te
		}
		for _, a := range el.Attrs {
			as, ae := attrSpan(d.text, a)
			if off >= as && off <= ae {
				return s.attrHover(d, comp, el, a), as, ae
			}
			if a.Name == "class" && a.Kind == compiler.AttrStaticString {
				for _, cn := range strings.Fields(a.Value) {
					if cs, ce, ok := findClassInAttr(d.text, ae, cn); ok && off >= cs && off <= ce {
						return styleRuleMarkdown(comp, cn), cs, ce
					}
				}
			}
		}
	}
	// `<:Slot` fills and `.class` selectors.
	if c := componentAtLine(ast, posAt(d.text, off).Line+1); c != nil {
		ls, le := wordAt(d.text, off, "")
		name := string(d.text[ls:le])
		if ls >= 2 && string(d.text[ls-2:ls]) == "<:" {
			if parent := cc.ParentCompTag; parent != "" {
				if sig, ok := s.ws.allComponents(d)[parent]; ok {
					if p, ok := sig.Params[name]; ok {
						return fmt.Sprintf("```gx\nslot %s%s\n```\nnamed slot of `<%s>`", name, slotArg(p), parent), ls, le
					}
				}
			}
		}
		if ls >= 1 && d.text[ls-1] == '.' && hasClass(c, name) && cc.Zone == compiler.ZoneStyleSelector {
			return styleRuleMarkdown(c, name), ls - 1, le
		}
		if cc.Zone == compiler.ZoneStylePropKey || cc.EnclosingTag == "style" {
			kn, ke := wordAt(d.text, off, "-")
			key := string(d.text[kn:ke])
			after := kn <= ke && ke < len(d.text) && (cc.Zone == compiler.ZoneStylePropKey || isFollowedByColon(d.text, ke))
			if after && isStylePropKnown(cat, key) {
				return stylePropDoc(key), kn, ke
			}
		}
	}
	return "", 0, 0
}

func slotArg(p compiler.ParamDecl) string {
	if p.SlotArgType == "" {
		return ""
	}
	return "(" + p.SlotArgName + ": " + p.SlotArgType + ")"
}

func (s *server) tagHover(d *document, tag string) string {
	cat := s.opts.Catalog
	if spec, ok := cat.LookupWidget(tag); ok {
		var b strings.Builder
		fmt.Fprintf(&b, "**<%s>** — native widget\n\nGodot 4.8 node: `%s`  \nSchema: `%s`\n", tag, godotClass(tag, spec), spec.SchemaExpr)
		if len(spec.NamedSubSlot) > 0 {
			fmt.Fprintf(&b, "\nNamed sub-slots: %s\n", strings.Join(prefixAll(sortedKeys(spec.NamedSubSlot), "<:"), ", "))
		}
		var models []string
		for _, m := range cat.ModelNames() {
			models = append(models, "`model:"+m+"`")
		}
		if len(models) > 0 {
			fmt.Fprintf(&b, "\nTwo-way bindings: %s\n", strings.Join(models, " "))
		}
		return b.String()
	}
	switch tag {
	case "slot":
		return "**<slot>** — renders the default (`Children`) or a named (`name=\"X\"`) slot parameter"
	case "Portal", "PortalOutlet", "PortalTemplate":
		return "**<" + tag + ">** — gx portal primitive (renders content into a remote outlet)"
	}
	sig, ok := s.ws.allComponents(d)[tag]
	if !ok {
		return ""
	}
	decl := s.findDecl(d, tag)
	var cd *compiler.ComponentDecl
	if decl != nil {
		cd = decl.decl
	}
	return componentSignatureMarkdown(tag, sig, cd)
}

func (s *server) attrHover(d *document, comp *compiler.ComponentDecl, el *compiler.ElementNode, a compiler.AttrDecl) string {
	cat := s.opts.Catalog
	_, native := cat.LookupWidget(el.Tag)
	switch a.Kind {
	case compiler.AttrEvent:
		if native {
			if ev, ok := cat.LookupEvent(a.Name); ok {
				if ev.IsAction {
					return fmt.Sprintf("**@%s** — action event (`%s`), no `$event` payload", a.Name, ev.SchemaExpr)
				}
				return fmt.Sprintf("**@%s** — event `%s`\n\n```go\n$event %s\n```", a.Name, ev.SchemaExpr, ev.PayloadType)
			}
		} else if sig, ok := s.ws.allComponents(d)[el.Tag]; ok {
			if p, ok := sig.Params[a.Name]; ok {
				return fmt.Sprintf("**@%s** — `out %s(%s %s)` of `<%s>`", a.Name, a.Name, p.OutArgName, p.OutArgType, el.Tag)
			}
		}
	case compiler.AttrModel:
		if native {
			if t, ok := cat.LookupModel(a.Name); ok {
				return fmt.Sprintf("**model:%s** — two-way binding (`%s`)\n\nBind a `runtime.Model[T]` / `signals.Signal[T]`.", a.Name, t)
			}
		}
	case compiler.AttrTween:
		if p, ok := cat.LookupProp(a.Name); ok && p.TweenEmitFmt != "" {
			return fmt.Sprintf("**@tween:%s** — animates `%s` changes via `%s`\n\nValue: `\"<duration> <curve>\"` e.g. `\"180ms cubic\"`", a.Name, a.Name, strings.ReplaceAll(p.TweenEmitFmt, "%s", "…"))
		}
	case compiler.AttrTransition:
		if t, ok := cat.LookupTransition(a.Name); ok {
			return fmt.Sprintf("**@transition:%s** — `%s`", a.Name, strings.ReplaceAll(t.EmitFmt, "%s", "duration"))
		}
	case compiler.AttrClassCond:
		return styleRuleMarkdown(comp, a.Name)
	}
	if native {
		if p, ok := cat.LookupProp(a.Name); ok {
			return fmt.Sprintf("**%s**: `%s`\n\nSchema: `%s`", a.Name, p.GoType, p.SchemaExpr)
		}
		if nativeSpecialAttrs[a.Name] {
			return fmt.Sprintf("**%s** — gx layout/visibility shorthand", a.Name)
		}
		return ""
	}
	if sig, ok := s.ws.allComponents(d)[el.Tag]; ok {
		if p, ok := sig.Params[a.Name]; ok {
			return fmt.Sprintf("```gx\n%s %s: %s%s\n```\nparameter of `<%s>`", paramKindName(p.Kind), a.Name, p.TypeExpr, defaultSuffix(p), el.Tag)
		}
	}
	return ""
}

// styleRuleMarkdown renders a local <style> rule (base props + pseudo-states).
func styleRuleMarkdown(c *compiler.ComponentDecl, class string) string {
	if c == nil {
		return ""
	}
	for _, r := range c.Styles {
		if r.ClassName != class {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "```css\n.%s {\n", class)
		for _, p := range r.Props {
			fmt.Fprintf(&b, "  %s: %s;\n", p.Key, p.Value)
		}
		for _, ps := range r.Pseudos {
			fmt.Fprintf(&b, "  &:%s {", ps.State)
			for _, p := range ps.Props {
				fmt.Fprintf(&b, " %s: %s;", p.Key, p.Value)
			}
			b.WriteString(" }\n")
		}
		b.WriteString("}\n```\n<style> class of `" + c.Name + "`")
		return b.String()
	}
	return ""
}

func isFollowedByColon(text []byte, i int) bool {
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i < len(text) && text[i] == ':'
}

func isStylePropKnown(cat *compiler.Catalog, key string) bool {
	if _, ok := cat.LookupStyleProp(key); ok {
		return true
	}
	_, ok := cat.LookupPseudoProp(key)
	return ok
}

var stylePropDocs = map[string]string{
	"nine-slice":         "`nine-slice: \"<key>\" [L T R B];` — native Godot `StyleBoxTexture` 9-slice skin (0, 1, 2, or 4 non-negative content margins; supported on base rules and `&:hover`/`&:pressed`/`&:focus`/`&:disabled`/`&:selected`)",
	"nine-slice-center":  "`nine-slice-center: true | false;` — whether the 9-slice center patch is drawn (`StyleBoxTexture.DrawCenter`)",
	"nine-slice-stretch": "`nine-slice-stretch: stretch | tile | tile-fit [vMode];` — horizontal (and optional vertical) 9-slice edge/center stretch mode",
	"nine-slice-tint":    "`nine-slice-tint: <color | $token>;` — `StyleBoxTexture.ModulateColor` tint (decoupled from `bg` fallback fill)",
	"tint":               "`tint: <color | $token>;` — alias for `nine-slice-tint` (`StyleBoxTexture.ModulateColor`)",
	"bg":                 "`bg: <color | $token>;` — `StyleBoxFlat` background fill (and headless/missing-texture fallback when paired with `nine-slice`)",
	"background":         "`background: <color | $token>;` — alias for `bg`",
	"color":              "`color: <color | $token>;` — font foreground color",
	"font-color":         "`font-color: <color | $token>;` — alias for `color`",
	"border":             "`border: <widthPx> <color | $token>;` — uniform border width and color",
	"border-color":       "`border-color: <color | $token>;` — pseudo-state border color override",
	"padding":            "`padding: <all> | <v> <h> | <L> <T> <R> <B>;` — content margin insets in px",
	"padding-x":          "`padding-x: <px>;` — horizontal content padding",
	"padding-y":          "`padding-y: <px>;` — vertical content padding",
	"radius":             "`radius: <all> | <TL> <TR> <BR> <BL>;` — corner radius in px",
	"font-size":          "`font-size: <px>;` — font size override",
	"bold":               "`bold: true;` — bold font weight",
	"gap":                "`gap: <px>;` — container child separation",
	"expand":             "`expand: h | v | both;` — container axis expand flags",
	"min-size":           "`min-size: <w> <h>;` — minimum control size in px",
}

func stylePropDoc(key string) string {
	if doc, ok := stylePropDocs[key]; ok {
		return "**" + key + "** — `<style>` property\n\n" + doc
	}
	return fmt.Sprintf("`<style>` property **%s**", key)
}

func prefixAll(in []string, p string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = "`" + p + s + ">`"
	}
	return out
}
