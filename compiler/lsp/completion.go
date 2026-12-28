package lsp

// textDocument/completion: zone-aware .gx completion (tags, slots, attributes,
// <style> keys/tokens/pseudos, directive snippets) plus gopls Go expressions.
// New code (gx tooling) over compiler.ClassifyCursor and Catalog queries.

import (
	"context"
	"fmt"
	"strings"

	"github.com/gradii/gx/compiler"
)

// directiveSnippets are the gx control-flow templates offered after `@`.
var directiveSnippets = []struct{ label, snippet, doc string }{
	{"@if", "@if ${1:cond} {\n\t$0\n}", "Conditional block"},
	{"@show", "@show ${1:cond} {\n\t$0\n}", "Retain branch controls; hide and suspend updates while false"},
	{"@else if", "@else if ${1:cond} {\n\t$0\n}", "Else-if branch"},
	{"@else", "@else {\n\t$0\n}", "Else branch"},
	{"@for", "@for (${1:item} of ${2:items}; track ${3:$1.ID}) {\n\t$0\n}", "Keyed repeater ($index, $count, $first, $last, $even, $odd)"},
	{"@empty", "@empty {\n\t$0\n}", "Rendered when the @for collection is empty"},
	{"@switch", "@switch ${1:expr} {\n\t@case ${2:value}:\n\t\t$0\n\t@default:\n}", "Switch block"},
	{"@case", "@case ${1:value}:\n\t$0", "Switch case"},
	{"@default", "@default:\n\t$0", "Switch default"},
	{"@key", "@key ${1:expr} {\n\t$0\n}", "Re-mount subtree when key changes"},
	{"@let", "@let ${1:name} = ${2:expr}", "Template-local derived value"},
}

// implicitVars are compiler-provided template variables.
var implicitVars = map[string]string{
	"$event": "event payload of the enclosing @Event handler",
	"$index": "int — current @for row index", "$count": "int — @for collection length",
	"$first": "bool — first @for row", "$last": "bool — last @for row",
	"$even": "bool — even @for row", "$odd": "bool — odd @for row",
}

func (s *server) completion(ctx context.Context, p CompletionParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return CompletionList{Items: []CompletionItem{}}, nil
	}
	off := offsetAt(d.text, p.Position)
	ast, _ := d.parse()
	cc := compiler.ClassifyCursor(d.text, ast, off)
	ps, _ := wordAt(d.text, off, ".:@$-&/")
	if ps > off {
		ps = off
	}
	prefix := string(d.text[ps:off])
	c := &completer{s: s, d: d, off: off, cc: cc, prefix: prefix, prefixStart: ps}
	c.run(ctx)
	if c.items == nil {
		c.items = []CompletionItem{}
	}
	return CompletionList{IsIncomplete: c.incomplete, Items: c.items}, nil
}

type completer struct {
	s           *server
	d           *document
	off         int
	cc          compiler.CursorContext
	prefix      string
	prefixStart int
	items       []CompletionItem
	incomplete  bool
}

// add appends an item whose text replaces the typed prefix (from replaceFrom).
func (c *completer) add(label string, kind int, detail, insert string, snippet bool, replaceFrom int) {
	if insert == "" {
		insert = label
	}
	it := CompletionItem{Label: label, Kind: kind, Detail: detail, FilterText: label,
		SortText: fmt.Sprintf("%04d", len(c.items))}
	if snippet {
		it.InsertTextFormat = insertFormatSnippet
	}
	it.TextEdit = &TextEdit{Range: rangeAt(c.d.text, replaceFrom, c.off), NewText: insert}
	c.items = append(c.items, it)
}

func (c *completer) run(ctx context.Context) {
	cat := c.s.opts.Catalog
	switch c.cc.Zone {
	case compiler.ZoneTopLevel:
		if c.cc.Component != nil || c.cc.EnclosingTag == "style" {
			return // template body text / comments: nothing to complete.
		}
		c.add("component", KindSnippet, "component declaration",
			"component (${1:u} *${2:Name}) ${2:Name}(\n\t$3\n) {\n\t$0\n}", true, c.wordStart(""))
		c.add("import", KindKeyword, "import declaration", "import \"$1\"", true, c.wordStart(""))
	case compiler.ZoneComponentParams:
		for _, kw := range []string{"in", "model", "out", "slot"} {
			c.add(kw, KindKeyword, "parameter kind", kw+" ", false, c.wordStart(""))
		}
	case compiler.ZoneStyleSelector:
		if c.cc.AttrName == "&" {
			for _, st := range cat.PseudoStateNames() {
				c.add(st, KindKeyword, "pseudo-state", st, false, c.wordStart(""))
			}
			return
		}
		for _, st := range cat.PseudoStateNames() {
			c.add("&:"+st, KindKeyword, "pseudo-state", "&:"+st+" { $0 }", true, c.wordStart("&:"))
		}
		for _, cls := range localClasses(c.cc.Component) {
			c.add("."+cls, KindClass, "style class", "."+cls, false, c.wordStart("."))
		}
	case compiler.ZoneStylePropKey:
		c.stylePropKeys()
	case compiler.ZoneStylePropValue:
		c.styleValues()
	case compiler.ZoneTagOpen:
		c.tags()
	case compiler.ZoneClosingTag:
		if t := c.cc.EnclosingTag; t != "" {
			c.add("/"+t, KindClass, "close <"+t+">", "/"+t+">", false, c.wordStart("/."))
		}
	case compiler.ZoneNamedSlotTag:
		c.namedSlots()
	case compiler.ZoneAttrName:
		c.attrNames()
	case compiler.ZoneAttrValue:
		c.attrValues()
	case compiler.ZoneDirectiveHeader:
		if c.cc.AttrName == "@let" {
			return // naming a new @let variable.
		}
		from := c.off - len(c.cc.Prefix)
		if from < 0 || !strings.HasPrefix(c.cc.Prefix, "@") {
			from = c.prefixStart
		}
		for _, sn := range directiveSnippets {
			c.add(sn.label, KindSnippet, sn.doc, sn.snippet, true, from)
		}
	case compiler.ZoneGoExpr:
		c.goExpr(ctx)
	}
}

// wordStart returns the replace start for an identifier optionally including extra bytes.
func (c *completer) wordStart(extra string) int {
	s, _ := wordAt(c.d.text, c.off, extra)
	return min(s, c.off)
}

func (c *completer) tokens() {
	from := c.off
	if i := strings.LastIndexByte(c.prefix, '$'); i >= 0 {
		from = c.prefixStart + i
	} else {
		s, _ := wordAt(c.d.text, c.off, ".$")
		from = min(s, c.off)
	}
	for _, t := range c.s.opts.Catalog.ColorTokens() {
		it := CompletionItem{Label: t.Name, Kind: KindColor, Detail: hexOf(t.DarkRGBA),
			Documentation: &MarkupContent{Kind: "markdown", Value: tokenDoc(t)},
			TextEdit:      &TextEdit{Range: rangeAt(c.d.text, from, c.off), NewText: t.Name}}
		c.items = append(c.items, it)
	}
}

func (c *completer) tags() {
	cat := c.s.opts.Catalog
	from := c.wordStart(".")
	typed := string(c.d.text[from:c.off])
	if strings.Contains(typed, ".") {
		alias := typed[:strings.Index(typed, ".")]
		for _, name := range sortedKeys(c.s.ws.allComponents(c.d)) {
			if strings.HasPrefix(name, alias+".") {
				c.add(name, KindClass, "component ("+alias+")", name, false, from)
			}
		}
		return
	}
	for _, w := range cat.WidgetNames() {
		spec, _ := cat.LookupWidget(w)
		c.add(w, KindClass, "Godot "+godotClass(w, spec), w, false, from)
	}
	comps := c.s.ws.allComponents(c.d)
	for _, name := range sortedKeys(comps) {
		c.add(name, KindModule, componentDetail(comps[name]), name, false, from)
	}
	for _, st := range []string{"slot", "Portal", "PortalOutlet", "PortalTemplate"} {
		c.add(st, KindKeyword, "gx structural tag", st, false, from)
	}
	if t := c.cc.EnclosingTag; t != "" {
		c.add("/"+t, KindClass, "close <"+t+">", "/"+t+">", false, from)
	}
}

func (c *completer) namedSlots() {
	from := c.wordStart("")
	parent := c.cc.ParentCompTag
	if parent == "" {
		parent = c.cc.EnclosingTag
	}
	if spec, ok := c.s.opts.Catalog.LookupWidget(parent); ok {
		for _, n := range sortedKeys(spec.NamedSubSlot) {
			c.add(n, KindField, "named sub-slot of <"+parent+">", n+">$0</:"+n+">", true, from)
		}
		return
	}
	sig, ok := c.s.ws.allComponents(c.d)[parent]
	if !ok {
		return
	}
	for _, n := range paramsOfKind(sig, compiler.ParamSlot) {
		if n == "Children" {
			continue
		}
		p := sig.Params[n]
		if p.SlotArgType != "" {
			arg := p.SlotArgName
			if arg == "" {
				arg = "ctx"
			}
			c.add(n, KindField, "scoped slot ("+p.SlotArgType+")", n+" let:${1:"+arg+"}>$0</:"+n+">", true, from)
			continue
		}
		c.add(n, KindField, "slot of <"+parent+">", n+">$0</:"+n+">", true, from)
	}
}

func (c *completer) attrValues() {
	from := c.wordStart("-_:/.")
	name := c.cc.AttrName
	tag := c.cc.EnclosingTag
	switch {
	case tag == "Portal" && name == "layer":
		_, layers := c.s.harvestWorkspaceGXKeys(c.d)
		for _, l := range layers {
			detail := "custom portal layer"
			for _, b := range builtinPortalLayers {
				if l == b {
					detail = "built-in portal layer"
					break
				}
			}
			c.add(l, KindEnum, detail, l, false, from)
		}
	case tag == "slot" && name == "name":
		if c.cc.Component != nil {
			for _, p := range c.cc.Component.Params {
				if p.Kind == compiler.ParamSlot && p.Name != "Children" {
					c.add(p.Name, KindField, "declared slot parameter", p.Name, false, from)
				}
			}
		}
	case name == "texture" || name == "icon":
		textures, _ := c.s.harvestWorkspaceGXKeys(c.d)
		for _, k := range textures {
			c.add(k, KindValue, "workspace texture key", k, false, from)
		}
	case name == "class":
		for _, cls := range localClasses(c.cc.Component) {
			c.add(cls, KindClass, "<style> class", cls, false, from)
		}
	case name == "expand":
		for _, v := range []string{"both", "h", "v"} {
			c.add(v, KindEnum, "expand fill", v, false, from)
		}
	case name == "preset":
		for _, v := range []string{"full", "center", "top-left", "top-right", "bottom-left", "bottom-right", "top-wide", "bottom-wide", "left-wide", "right-wide"} {
			c.add(v, KindEnum, "anchor preset", v, false, from)
		}
	case name == "mouseFilter":
		for _, v := range []string{"stop", "pass", "ignore", "auto"} {
			c.add(v, KindEnum, "mouse filter", v, false, from)
		}
	case name == "focusMode":
		for _, v := range []string{"all", "click", "none"} {
			c.add(v, KindEnum, "focus mode", v, false, from)
		}
	case strings.HasPrefix(name, "@tween:"), strings.HasPrefix(name, "tween:"):
		for _, v := range []string{"180ms cubic", "200ms spring", "150ms linear", "300ms ease-out"} {
			c.add(v, KindValue, "tween duration + curve", v, false, c.prefixStart)
		}
	case strings.HasPrefix(name, "@transition"), strings.HasPrefix(name, "transition"):
		for _, v := range []string{"150ms", "200ms", "300ms"} {
			c.add(v, KindValue, "transition duration", v, false, from)
		}
	}
}

func (c *completer) goExpr(ctx context.Context) {
	if items, ok := c.s.goCompletion(ctx, c.d, c.off); ok {
		c.items = append(c.items, items...)
	} else {
		c.incomplete = true
	}
	from := c.off
	if i := strings.LastIndexByte(c.prefix, '$'); i >= 0 {
		from = c.prefixStart + i
	} else if !strings.HasSuffix(c.prefix, ".") {
		s, _ := wordAt(c.d.text, c.off, "")
		from = min(s, c.off)
	} else {
		return // member access: only gopls members apply.
	}
	seen := map[string]bool{}
	for _, lv := range c.cc.LocalVars {
		if seen[lv.Name] {
			continue
		}
		seen[lv.Name] = true
		detail := lv.Detail
		if detail == "" {
			detail = implicitVars[lv.Name]
		}
		c.add(lv.Name, KindVariable, detail, lv.Name, false, from)
	}
	if cmp := c.cc.Component; cmp != nil && cmp.Receiver != "" && !seen[cmp.Receiver] {
		c.add(cmp.Receiver, KindVariable, "*"+cmp.Name+" component receiver", cmp.Receiver, false, from)
	}
}
