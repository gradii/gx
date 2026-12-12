package lsp

// Layer 2 diagnostics: Catalog widget and ComponentSig contract checks.
// New code (gx tooling): re-states compiler codegen_elem.go validation rules
// (unknown prop/event/model/slot, multi-root Mods, @tween tweenability) so that
// every violation in a buffer is reported at once with exact attribute ranges,
// instead of the compiler's fail-fast first error.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gradii/gx/compiler"
)

func (s *server) contractDiagnostics(d *document) []Diagnostic {
	ast, _ := d.parse()
	cat := s.opts.Catalog
	comps := s.ws.allComponents(d)
	var out []Diagnostic
	add := func(start, end int, sev int, msg string, data *diagData) {
		dg := Diagnostic{Range: rangeAt(d.text, start, end), Severity: sev, Source: srcContract, Message: msg}
		if data != nil {
			dg = withData(dg, *data)
		}
		out = append(out, dg)
	}
	attrErr := func(a compiler.AttrDecl, msg string, candidates []string) {
		s0, e0 := attrSpan(d.text, a)
		var data *diagData
		if len(candidates) > 0 {
			if sug := closestName(a.Name, candidates); sug != "" {
				msg += fmt.Sprintf("; did you mean %q?", sug)
				ns, ne := attrNameOnlySpan(d.text, a)
				s0, e0 = ns, ne
				data = &diagData{Fix: "replace", Replacement: sug}
			}
		}
		add(s0, e0, SeverityError, msg, data)
	}

	walkElements(ast, func(c *compiler.ComponentDecl, el *compiler.ElementNode) {
		if isStructuralTag(el.Tag) {
			return
		}
		classCheck := func(a compiler.AttrDecl) {
			switch {
			case a.Kind == compiler.AttrClassCond && !hasClass(c, a.Name):
				attrErr(a, fmt.Sprintf("undefined <style> class %q in class:%s", a.Name, a.Name), localClasses(c))
			case a.Name == "class" && a.Kind == compiler.AttrStaticString:
				for _, cn := range strings.Fields(a.Value) {
					if hasClass(c, cn) {
						continue
					}
					as, ae := attrSpan(d.text, a)
					vs, ve, ok := findClassInAttr(d.text, ae, cn)
					if !ok {
						vs, ve = as, ae
					}
					msg := fmt.Sprintf("undefined <style> class %q", cn)
					var data *diagData
					if sug := closestName(cn, localClasses(c)); sug != "" {
						msg += fmt.Sprintf("; did you mean %q?", sug)
						data = &diagData{Fix: "replace", Replacement: sug}
					}
					add(vs, ve, SeverityError, msg, data)
				}
			}
		}
		if spec, ok := cat.LookupWidget(el.Tag); ok {
			for _, a := range el.Attrs {
				classCheck(a)
				switch a.Kind {
				case compiler.AttrModel:
					if _, ok := cat.LookupModel(a.Name); !ok {
						attrErr(a, fmt.Sprintf("unknown two-way model:%s on <%s>", a.Name, el.Tag), cat.ModelNames())
					}
				case compiler.AttrEvent:
					if _, ok := cat.LookupEvent(a.Name); !ok {
						attrErr(a, fmt.Sprintf("unknown event @%s on <%s>", a.Name, el.Tag), cat.EventNames())
					}
				case compiler.AttrTween:
					if p, ok := cat.LookupProp(a.Name); a.Name != "minWidth" && a.Name != "minHeight" && (!ok || p.TweenEmitFmt == "") {
						attrErr(a, fmt.Sprintf("@tween:%s: property %q is not tweenable on <%s>", a.Name, a.Name, el.Tag), tweenableProps(cat))
					}
				case compiler.AttrTransition:
					if a.Name != "" {
						if _, ok := cat.LookupTransition(a.Name); !ok {
							attrErr(a, fmt.Sprintf("unknown @transition preset %q", a.Name), cat.TransitionNames())
						}
					}
				case compiler.AttrRawProp:
					attrErr(a, fmt.Sprintf("raw:%s is only valid on Go component struct fields, not native widget <%s>", a.Name, el.Tag), nil)
				case compiler.AttrClassCond, compiler.AttrRef:
				default:
					if nativeSpecialAttrs[a.Name] || strings.HasPrefix(a.Name, "let:") {
						continue
					}
					if _, ok := cat.LookupProp(a.Name); !ok {
						attrErr(a, fmt.Sprintf("unknown attribute %q on native <%s>", a.Name, el.Tag), append(cat.PropNames(), layoutAttrNames...))
					}
				}
			}
			for _, ns := range el.NamedSlots {
				if _, ok := spec.NamedSubSlot[ns.Name]; !ok {
					s0, e0 := slotSpan(d.text, ns)
					add(s0, e0, SeverityError, fmt.Sprintf("native widget <%s> has no named sub-slot <:%s>", el.Tag, ns.Name), nil)
				}
			}
			return
		}
		sig, ok := comps[el.Tag]
		if !ok {
			if strings.Contains(el.Tag, ".") {
				alias := el.Tag[:strings.Index(el.Tag, ".")]
				if !s.importResolved(d, alias) {
					return // unresolved external package: leave it to go/types.
				}
			}
			ts, te := tagSpan(d.text, el)
			msg := fmt.Sprintf("unknown widget or component <%s>", el.Tag)
			var data *diagData
			if sug := closestName(el.Tag, append(cat.WidgetNames(), sortedKeys(comps)...)); sug != "" {
				msg += fmt.Sprintf("; did you mean <%s>?", sug)
				data = &diagData{Fix: "replace", Replacement: sug}
			}
			add(ts, te, SeverityWarning, msg, data)
			return
		}
		lenient := sig.HasEmbeddedFields
		for _, a := range el.Attrs {
			classCheck(a)
			isMod := componentModNames[a.Name] || a.Kind == compiler.AttrClassCond
			if isMod && sig.RootKind == compiler.RootMultiFragment {
				name := a.Name
				if a.Kind == compiler.AttrClassCond {
					name = "class:" + a.Name
				}
				attrErr(a, fmt.Sprintf("cannot pass modifier %q to multi-root fragment component <%s>; wrap it in a container widget or declare explicit component inputs", name, el.Tag), nil)
				continue
			}
			if isMod || a.Name == "testID" || a.Name == "hidden" || a.Kind == compiler.AttrTransition || a.Kind == compiler.AttrRef {
				continue
			}
			p, has := sig.Params[a.Name]
			switch a.Kind {
			case compiler.AttrTween:
				attrErr(a, fmt.Sprintf("@tween:%s is only valid on native host widgets, not component <%s>", a.Name, el.Tag), nil)
			case compiler.AttrModel:
				if !lenient && (!has || p.Kind != compiler.ParamModel) {
					attrErr(a, fmt.Sprintf("component <%s> has no 'model %s' two-way parameter", el.Tag, a.Name), paramsOfKind(sig, compiler.ParamModel))
				}
			case compiler.AttrEvent:
				if !has || p.Kind != compiler.ParamOut {
					attrErr(a, fmt.Sprintf("component <%s> has no 'out %s' event", el.Tag, a.Name), paramsOfKind(sig, compiler.ParamOut))
				}
			case compiler.AttrRawProp:
			default:
				if strings.HasPrefix(a.Name, "let:") {
					continue
				}
				if !lenient && !has {
					attrErr(a, fmt.Sprintf("component <%s> has no input or field %q", el.Tag, a.Name),
						append(paramsOfKind(sig, compiler.ParamIn), paramsOfKind(sig, compiler.ParamRawField)...))
				}
			}
		}
		if len(el.Children) > 0 {
			if p, ok := sig.Params["Children"]; !ok || p.Kind != compiler.ParamSlot {
				ts, te := tagSpan(d.text, el)
				add(ts, te, SeverityError, fmt.Sprintf("component <%s> does not declare default 'slot Children'", el.Tag), nil)
			}
		}
		for _, ns := range el.NamedSlots {
			p, ok := sig.Params[ns.Name]
			s0, e0 := slotSpan(d.text, ns)
			if !ok || p.Kind != compiler.ParamSlot {
				msg := fmt.Sprintf("component <%s> has no named slot <:%s>", el.Tag, ns.Name)
				var data *diagData
				if sug := closestName(ns.Name, paramsOfKind(sig, compiler.ParamSlot)); sug != "" {
					msg += fmt.Sprintf("; did you mean <:%s>?", sug)
					data = &diagData{Fix: "replace", Replacement: sug}
				}
				add(s0, e0, SeverityError, msg, data)
			} else if ns.LetVar != "" && p.SlotArgType == "" {
				add(s0, e0, SeverityError, fmt.Sprintf("named slot <:%s> on <%s> is not a scoped slot (takes no parameter)", ns.Name, el.Tag), nil)
			}
		}
	})
	return out
}

func (s *server) importResolved(d *document, alias string) bool {
	ast, _ := d.parse()
	for _, imp := range ast.Imports {
		if importAlias(imp) == alias {
			_, ok := s.ws.resolveImport(d.dir(), imp.Path)
			return ok
		}
	}
	return false
}

// slotSpan returns the span of a `<:Name` slot fill's name on its line.
func slotSpan(text []byte, ns compiler.NamedSlotFill) (int, int) {
	if s, e, ok := findInLine(text, ns.Line, "<:"+ns.Name); ok {
		return s + 2, e
	}
	r := lineRange(text, ns.Line)
	return offsetAt(text, r.Start), offsetAt(text, r.End)
}

// findClassInAttr finds class name cn within the quoted value following attrEnd.
func findClassInAttr(text []byte, attrEnd int, cn string) (int, int, bool) {
	i := attrEnd
	for i < len(text) && (text[i] == ' ' || text[i] == '=') {
		i++
	}
	if i >= len(text) || (text[i] != '"' && text[i] != '`') {
		return 0, 0, false
	}
	q := text[i]
	end := indexByteFrom(text, q, i+1)
	if end < 0 {
		return 0, 0, false
	}
	val := string(text[i+1 : end])
	for _, f := range classFieldSpans(val) {
		if val[f[0]:f[1]] == cn {
			return i + 1 + f[0], i + 1 + f[1], true
		}
	}
	return 0, 0, false
}

func classFieldSpans(val string) [][2]int {
	var out [][2]int
	start := -1
	for i := 0; i <= len(val); i++ {
		if i == len(val) || val[i] == ' ' || val[i] == '\t' {
			if start >= 0 {
				out = append(out, [2]int{start, i})
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	return out
}

// tweenableProps lists @tween targets: Catalog props with TweenEmitFmt plus the
// layout tweens special-cased in compiler codegen.go compileTweenAttr.
func tweenableProps(cat *compiler.Catalog) []string {
	out := []string{"minWidth", "minHeight"}
	for _, n := range cat.PropNames() {
		if p, ok := cat.LookupProp(n); ok && p.TweenEmitFmt != "" {
			out = append(out, n)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
