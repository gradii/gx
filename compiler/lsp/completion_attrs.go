package lsp

// Attribute-name completion and shared Catalog/ComponentSig documentation helpers.
// New code (gx tooling). Godot class names mirror godot/widgets.go RegisterWidgetFactory.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/style"
)

// godotClass returns the Godot 4.8 C++ node class instantiated for a native widget tag.
func godotClass(tag string, _ compiler.WidgetSpec) string {
	switch tag {
	case "VBox", "HBox", "Grid", "Margin", "Center", "Panel", "Scroll", "HSplit", "VSplit", "Foldable", "AspectRatio":
		return tag + "Container"
	case "Flow":
		return "HFlowContainer"
	case "RichText":
		return "RichTextLabel"
	}
	return tag
}

func componentDetail(sig compiler.ComponentSig) string {
	kind := "component"
	if sig.RootKind == compiler.RootMultiFragment {
		kind = "component (multi-root fragment)"
	}
	if sig.PkgQualifier != "" {
		kind += " from " + sig.PkgQualifier
	}
	return kind
}

func hexOf(c style.RGBA) string {
	if c.A == 0xFF {
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", c.R, c.G, c.B, c.A)
}

func tokenDoc(t compiler.TokenColorInfo) string {
	return fmt.Sprintf("**%s** → `%s`\n\n| Theme | Color |\n|---|---|\n| Dark | `%s` |\n| Light | `%s` |",
		t.Name, t.GoExpr, hexOf(t.DarkRGBA), hexOf(t.LightRGBA))
}

func (c *completer) attrNames() {
	cat := c.s.opts.Catalog
	from := c.wordStart(":@-")
	tag := c.cc.EnclosingTag
	have := map[string]bool{}
	if _, el := elementAtOffset(c.d.text, mustAST(c.d), c.off); el != nil {
		for _, a := range el.Attrs {
			have[a.Name] = true
		}
	}
	classes := localClasses(c.cc.Component)
	addClassAttrs := func() {
		c.add("class", KindProperty, "space-separated <style> classes", `class="$1"`, true, from)
		for _, cls := range classes {
			c.add("class:"+cls, KindProperty, "conditional class", "class:"+cls+"={$1}", true, from)
		}
	}
	addLayout := func() {
		for _, l := range layoutAttrNames {
			if have[l] {
				continue
			}
			switch l {
			case "expand":
				c.add(l, KindProperty, "layout fill (both|h|v)", `expand="${1|both,h,v|}"`, true, from)
			case "preset":
				c.add(l, KindProperty, "anchor preset", `preset="${1:full}"`, true, from)
			case "mouseFilter":
				c.add(l, KindProperty, "mouse filter", `mouseFilter="${1|stop,pass,ignore,auto|}"`, true, from)
			case "focusMode":
				c.add(l, KindProperty, "focus mode", `focusMode="${1|all,click,none|}"`, true, from)
			default:
				c.add(l, KindProperty, "layout shorthand", l+"={$1}", true, from)
			}
		}
	}
	if c.structuralTagAttrs(tag, from, have) {
		return
	}
	if _, ok := cat.LookupWidget(tag); ok {
		for _, name := range cat.PropNames() {
			if have[name] {
				continue
			}
			p, _ := cat.LookupProp(name)
			c.add(name, KindProperty, p.GoType, name+"={$1}", true, from)
		}
		for _, m := range cat.ModelNames() {
			goType, _ := cat.LookupModel(m)
			c.add("model:"+m, KindProperty, "two-way "+goType, "model:"+m+"={$1}", true, from)
		}
		for _, e := range cat.EventNames() {
			ev, _ := cat.LookupEvent(e)
			detail := "action event"
			if !ev.IsAction {
				detail = "$event: " + ev.PayloadType
			}
			c.add("@"+e, KindEvent, detail, "@"+e+"={$1}", true, from)
		}
		for _, t := range cat.TransitionNames() {
			c.add("@transition:"+t, KindProperty, "enter/leave transition", "@transition:"+t+"=${1:150ms}", true, from)
		}
		for _, p := range tweenableProps(cat) {
			c.add("@tween:"+p, KindProperty, "animate "+p+" changes", "@tween:"+p+`="${1:180ms cubic}"`, true, from)
		}
		for _, n := range []string{"hidden", "testID"} {
			c.add(n, KindProperty, "visibility / test hook", n+"={$1}", true, from)
		}
		c.add("ref", KindProperty, "capture node handle", "ref={&${1:u}.$2}", true, from)
		addClassAttrs()
		addLayout()
		return
	}
	sig, ok := c.s.ws.allComponents(c.d)[tag]
	if !ok {
		return
	}
	names := make([]string, 0, len(sig.Params))
	for n := range sig.Params {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := sig.Params[n]
		switch p.Kind {
		case compiler.ParamIn:
			c.add(n, KindProperty, "in "+p.TypeExpr+defaultSuffix(p), n+"={$1}", true, from)
		case compiler.ParamModel:
			c.add("model:"+n, KindProperty, "model "+p.TypeExpr, "model:"+n+"={$1}", true, from)
		case compiler.ParamOut:
			detail := "out " + n
			if p.OutArgType != "" {
				detail += "(" + p.OutArgType + ")"
			}
			c.add("@"+n, KindEvent, detail, "@"+n+"={$1}", true, from)
		case compiler.ParamRawField:
			c.add("raw:"+n, KindField, "field "+p.TypeExpr, "raw:"+n+"={$1}", true, from)
		}
	}
	c.add("hidden", KindProperty, "visibility", "hidden={$1}", true, from)
	c.add("testID", KindProperty, "test hook", `testID="$1"`, true, from)
	if sig.RootKind != compiler.RootMultiFragment {
		addClassAttrs()
		addLayout()
		c.add("tooltip", KindProperty, "root tooltip", "tooltip={$1}", true, from)
		for _, t := range cat.TransitionNames() {
			c.add("@transition:"+t, KindProperty, "enter/leave transition", "@transition:"+t+"=${1:150ms}", true, from)
		}
	}
}

func defaultSuffix(p compiler.ParamDecl) string {
	if p.DefaultExpr == "" {
		return ""
	}
	return " = " + p.DefaultExpr
}

func mustAST(d *document) *compiler.FileAST {
	ast, _ := d.parse()
	return ast
}

// componentSignatureMarkdown renders a component's in/model/out/slot table.
func componentSignatureMarkdown(name string, sig compiler.ComponentSig, decl *compiler.ComponentDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "```gx\ncomponent %s\n```\n", name)
	if decl != nil && len(decl.Comments) > 0 {
		for _, cmt := range decl.Comments {
			b.WriteString(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cmt), "//")) + "\n")
		}
		b.WriteString("\n")
	}
	root := "single-root (accepts class/layout Mods)"
	if sig.RootKind == compiler.RootMultiFragment {
		root = "multi-root fragment (no class/layout Mods)"
	}
	fmt.Fprintf(&b, "*%s*\n\n", root)
	names := make([]string, 0, len(sig.Params))
	for n := range sig.Params {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		pi, pj := sig.Params[names[i]], sig.Params[names[j]]
		if pi.Kind != pj.Kind {
			return pi.Kind < pj.Kind
		}
		return names[i] < names[j]
	})
	if len(names) > 0 {
		b.WriteString("| Kind | Name | Type | Default |\n|---|---|---|---|\n")
	}
	for _, n := range names {
		p := sig.Params[n]
		typ := p.TypeExpr
		switch p.Kind {
		case compiler.ParamOut:
			typ = p.OutArgType
		case compiler.ParamSlot:
			typ = p.SlotArgType
		}
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s |\n", paramKindName(p.Kind), n, typ, mdCode(p.DefaultExpr))
	}
	return b.String()
}

func paramKindName(k compiler.ParamKind) string {
	switch k {
	case compiler.ParamIn:
		return "in"
	case compiler.ParamModel:
		return "model"
	case compiler.ParamOut:
		return "out"
	case compiler.ParamSlot:
		return "slot"
	}
	return "field"
}

func mdCode(s string) string {
	if s == "" {
		return ""
	}
	return "`" + s + "`"
}
