package compiler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gradii/gx/anim"
)

func (sb *subBlockBuilder) emitIf(n *IfNode) error {
	rt := sb.gc.rtPkg
	if !n.Retain {
		sb.gc.needsAnim = true
	}
	preamble := sb.gc.emitInlineLoopCaptures(sb.loops)
	pLine := preambleLine(preamble)
	var clauses []string
	for _, br := range n.Branches {
		vCode, err := sb.gc.emitSubBlockView(br.Body, sb.loops, sb.childLetScope(""), true, sb.subDecls)
		if err != nil {
			return err
		}
		cond := sb.rewriteMountExpr(br.Cond)
		clauses = append(clauses, fmt.Sprintf("{\n\t\tCond: %s.Fn(func() bool {\n%s//line %s:%d\n\t\t\treturn %s\n\t\t}),\n\t\tRender: %s,\n\t}",
			rt, pLine, sb.gc.file.Filename, br.Pos.Line, cond, vCode))
	}
	elseCode := "nil"
	if len(n.ElseBody) > 0 {
		ev, err := sb.gc.emitSubBlockView(n.ElseBody, sb.loops, sb.childLetScope(""), true, sb.subDecls)
		if err != nil {
			return err
		}
		elseCode = ev
	}
	if n.Retain {
		fmt.Fprintf(&sb.buf, "\tm.MountShow([]%s.CondClause{%s}, %s)\n",
			rt, strings.Join(clauses, ", "), elseCode)
	} else {
		fmt.Fprintf(&sb.buf, "\tm.MountConditional([]%s.CondClause{%s}, %s, anim.Transition{})\n",
			rt, strings.Join(clauses, ", "), elseCode)
	}
	return nil
}

func (sb *subBlockBuilder) emitSwitch(n *SwitchNode) error {
	rt := sb.gc.rtPkg
	sb.gc.needsAnim = true
	preamble := sb.gc.emitInlineLoopCaptures(sb.loops)
	pLine := preambleLine(preamble)
	swExpr := sb.rewriteMountExpr(n.Expr)
	var clauses []string
	for _, cs := range n.Cases {
		vCode, err := sb.gc.emitSubBlockView(cs.Body, sb.loops, sb.childLetScope(""), true, sb.subDecls)
		if err != nil {
			return err
		}
		caseExpr := sb.rewriteMountExpr(cs.Expr)
		clauses = append(clauses, fmt.Sprintf("{\n\t\tCond: %s.Fn(func() bool {\n%s//line %s:%d\n\t\t\treturn (%s) == (%s)\n\t\t}),\n\t\tRender: %s,\n\t}",
			rt, pLine, sb.gc.file.Filename, cs.Pos.Line, swExpr, caseExpr, vCode))
	}
	defCode := "nil"
	if len(n.DefaultBody) > 0 {
		dv, err := sb.gc.emitSubBlockView(n.DefaultBody, sb.loops, sb.childLetScope(""), true, sb.subDecls)
		if err != nil {
			return err
		}
		defCode = dv
	}
	fmt.Fprintf(&sb.buf, "\tm.MountConditional([]%s.CondClause{%s}, %s, anim.Transition{})\n",
		rt, strings.Join(clauses, ", "), defCode)
	return nil
}

func (sb *subBlockBuilder) emitKey(n *KeyNode) error {
	rt := sb.gc.rtPkg
	sb.gc.needsAnim = true
	preamble := sb.gc.emitInlineLoopCaptures(sb.loops)
	keyExpr := sb.rewriteMountExpr(n.KeyExpr)
	bodyView, err := sb.gc.emitSubBlockView(n.Body, sb.loops, sb.childLetScope(""), true, sb.subDecls)
	if err != nil {
		return err
	}
	fmt.Fprintf(&sb.buf, "\t{\n\t\tvar _ks %s.KeyScope\n\t\t_ks.Init(m, anim.Transition{})\n\t\t_ks.Watch(func() {\n%s", rt, preambleLine(preamble))
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t\t\t_k := %s\n", sb.gc.file.Filename, n.Pos.Line, keyExpr)
	fmt.Fprintf(&sb.buf, "\t\t\t%s.SyncKey(&_ks, _k, func() %s.View { return %s })\n\t\t})\n\t}\n", rt, rt, bodyView)
	return nil
}

func (sb *subBlockBuilder) emitFor(n *ForNode) error {
	rt := sb.gc.rtPkg
	sb.gc.needsAnim = true
	sb.gc.forCounter++
	fid := sb.gc.forCounter
	forVar := fmt.Sprintf("_for%d", fid)
	itemsVar := fmt.Sprintf("_items%d", fid)
	rowVar := fmt.Sprintf("_row%d", fid)
	trackIdx := usesDollarLoopVars(n.Body)

	emptyFn := "nil"
	if len(n.EmptyBody) > 0 {
		emptyBody, err := sb.gc.emitSubBlockBody(n.EmptyBody, sb.loops, sb.childLetScope(""), true, sb.subDecls)
		if err != nil {
			return err
		}
		emptyFn = fmt.Sprintf("func(m *%s.Assembler) {\n%s\t\t}", rt, emptyBody)
	}

	nextLoops := append([]forLoopCtx(nil), sb.loops...)
	nextLoops = append(nextLoops, forLoopCtx{
		rowVar:     rowVar,
		witnessVar: itemsVar + "[0]",
		itemVar:    n.ItemVar,
	})
	rowLetScope := sb.childLetScope(n.ItemVar)
	rowBody, err := sb.gc.emitSubBlockBody(n.Body, nextLoops, rowLetScope, true, sb.subDecls)
	if err != nil {
		return err
	}

	outerPreamble := sb.gc.emitInlineLoopCaptures(sb.loops)
	itemsExpr := sb.rewriteMountExpr(n.ItemsExpr)
	trackRewritten := rewriteLetIdents(n.TrackExpr, rowLetScope.repls)
	firstTrackExpr := rewriteTrackDollarVars(trackRewritten, "0", "len("+itemsVar+")")
	loopTrackExpr := rewriteTrackDollarVars(trackRewritten, "_i", "len("+itemsVar+")")

	fmt.Fprintf(&sb.buf, "\t{\n\t\tvar %s %s.ForScope\n", forVar, rt)
	fmt.Fprintf(&sb.buf, "\t\t%s.Init(m, %v, %s, anim.Transition{})\n", forVar, trackIdx, emptyFn)
	fmt.Fprintf(&sb.buf, "\t\t%s.Watch(func() {\n%s", forVar, preambleLine(outerPreamble))
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t\t\t%s := %s\n", sb.gc.file.Filename, n.Pos.Line, itemsVar, itemsExpr)
	fmt.Fprintf(&sb.buf, "\t\t\tif len(%s) == 0 {\n\t\t\t\t%s.ClearToEmpty()\n\t\t\t\treturn\n\t\t\t}\n", itemsVar, forVar)
	fmt.Fprintf(&sb.buf, "\t\t\t%s := %s[0]\n\t\t\t_ = %s\n", n.ItemVar, itemsVar, n.ItemVar)
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t\t\t_firstKey := %s\n", sb.gc.file.Filename, n.Pos.Line, firstTrackExpr)
	fmt.Fprintf(&sb.buf, "\t\t\t_keys := %s.AcquireKeyBuf(&%s, _firstKey, len(%s))\n", rt, forVar, itemsVar)
	fmt.Fprintf(&sb.buf, "\t\t\tfor _i := range %s {\n\t\t\t\t%s := %s[_i]\n\t\t\t\t_ = %s\n\t\t\t\t_keys[_i] = %s\n\t\t\t}\n",
		itemsVar, n.ItemVar, itemsVar, n.ItemVar, loopTrackExpr)
	fmt.Fprintf(&sb.buf, "\t\t\t%s.SyncFor(&%s, %s, _keys, func(m *%s.Assembler, %s *%s.ForRow) {\n%s\t\t\t})\n",
		rt, forVar, itemsVar, rt, rowVar, rt, rowBody)
	sb.buf.WriteString("\t\t})\n\t}\n")
	return nil
}

func rewriteTrackDollarVars(expr, idxExpr, countExpr string) string {
	if !strings.Contains(expr, "$") {
		return expr
	}
	return transformDollarTokens(expr, func(ident string) (string, bool) {
		switch ident {
		case "index":
			return idxExpr, true
		case "count":
			return countExpr, true
		default:
			return "", false
		}
	})
}

func (gc *genCtx) emitLoopPreamble(loops []forLoopCtx) string {
	if len(loops) == 0 {
		return ""
	}
	var b strings.Builder
	for _, lp := range loops {
		fmt.Fprintf(&b, "\t\t%s := %s.RowVal(%s, %s)\n\t\t_ = %s\n", lp.itemVar, gc.rtPkg, lp.rowVar, lp.witnessVar, lp.itemVar)
	}
	return b.String()
}

func preambleLine(preamble string) string {
	if preamble == "" {
		return ""
	}
	return "\t\t" + preamble + "\n"
}

func (gc *genCtx) emitInlineLoopCaptures(loops []forLoopCtx) string {
	if len(loops) == 0 {
		return ""
	}
	var b strings.Builder
	for _, lp := range loops {
		fmt.Fprintf(&b, "%s := %s.RowVal(%s, %s); _ = %s; ", lp.itemVar, gc.rtPkg, lp.rowVar, lp.witnessVar, lp.itemVar)
	}
	return b.String()
}

func rewriteDollarVars(expr string, loops []forLoopCtx) string {
	if len(loops) == 0 || !strings.Contains(expr, "$") {
		return expr
	}
	inner := loops[len(loops)-1].rowVar
	return transformDollarTokens(expr, func(ident string) (string, bool) {
		switch ident {
		case "index":
			return inner + ".Index()", true
		case "count":
			return inner + ".Count()", true
		case "first":
			return inner + ".First()", true
		case "last":
			return inner + ".Last()", true
		case "even":
			return inner + ".Even()", true
		case "odd":
			return inner + ".Odd()", true
		default:
			return "", false
		}
	})
}

func containsDollarLoopVar(s string) bool {
	if !strings.Contains(s, "$") {
		return false
	}
	found := false
	transformDollarTokens(s, func(ident string) (string, bool) {
		switch ident {
		case "index", "count", "first", "last", "even", "odd":
			found = true
		}
		return "", false
	})
	return found
}

func containsDollarEvent(s string) bool {
	if !strings.Contains(s, "$") {
		return false
	}
	found := false
	transformDollarTokens(s, func(ident string) (string, bool) {
		if ident == "event" {
			found = true
		}
		return "", false
	})
	return found
}

func replaceDollarEvent(expr, repl string) string {
	if !strings.Contains(expr, "$") {
		return expr
	}
	return transformDollarTokens(expr, func(ident string) (string, bool) {
		if ident == "event" {
			return repl, true
		}
		return "", false
	})
}

// transformDollarTokens scans Go expression s (skipping string/char/raw literals
// and comments) and invokes mapFn for each whole `$<ident>` token on identifier boundaries.
func transformDollarTokens(s string, mapFn func(ident string) (string, bool)) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if next := skipStringOrCommentInSlice(s, i); next >= 0 {
			b.WriteString(s[i:next])
			i = next
			continue
		}
		if s[i] == '$' && i+1 < len(s) && isIdentChar(s[i+1]) && !(s[i+1] >= '0' && s[i+1] <= '9') {
			j := i + 1
			for j < len(s) && isIdentChar(s[j]) {
				j++
			}
			ident := s[i+1 : j]
			if repl, ok := mapFn(ident); ok {
				b.WriteString(repl)
			} else {
				b.WriteString(s[i:j])
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func usesDollarLoopVars(nodes []Node) bool {
	for _, n := range nodes {
		switch tn := n.(type) {
		case *ElementNode:
			for _, a := range tn.Attrs {
				if a.Kind != AttrStaticString && containsDollarLoopVar(a.Value) {
					return true
				}
			}
			for _, ns := range tn.NamedSlots {
				if usesDollarLoopVars(ns.Content) {
					return true
				}
			}
			if usesDollarLoopVars(tn.Children) {
				return true
			}
		case *IfNode:
			for _, br := range tn.Branches {
				if containsDollarLoopVar(br.Cond) || usesDollarLoopVars(br.Body) {
					return true
				}
			}
			if usesDollarLoopVars(tn.ElseBody) {
				return true
			}
		case *SwitchNode:
			if containsDollarLoopVar(tn.Expr) || usesDollarLoopVars(tn.DefaultBody) {
				return true
			}
			for _, cs := range tn.Cases {
				if containsDollarLoopVar(cs.Expr) || usesDollarLoopVars(cs.Body) {
					return true
				}
			}
		case *KeyNode:
			if containsDollarLoopVar(tn.KeyExpr) || usesDollarLoopVars(tn.Body) {
				return true
			}
		case *LetNode:
			if containsDollarLoopVar(tn.Expr) {
				return true
			}
		case *ForNode:
			// Nested @for: only its ItemsExpr and EmptyBody run in the outer @for scope;
			// its inner Body binds $index/$count/... to the inner @for row.
			if containsDollarLoopVar(tn.ItemsExpr) || usesDollarLoopVars(tn.EmptyBody) {
				return true
			}
		}
	}
	return false
}

func (gc *genCtx) wrapModelArg(expr string) string {
	trimmed := strings.TrimSpace(expr)
	for _, p := range gc.comp.Params {
		if p.Kind == ParamModel && trimmed == gc.comp.Receiver+"."+p.Name {
			return trimmed
		}
	}
	rt := gc.rtPkg
	for _, pfx := range []string{
		rt + ".Bind(", rt + ".Controlled(", rt + ".ToModel(",
		"runtime.Bind(", "runtime.Controlled(", "runtime.ToModel(",
	} {
		if strings.HasPrefix(trimmed, pfx) {
			return gc.qualifyRuntimeExpr(trimmed)
		}
	}
	return fmt.Sprintf("%s.ToModel(%s)", rt, trimmed)
}

func (gc *genCtx) isAlreadyInExpr(trimmed string) bool {
	rt := gc.rtPkg
	for _, pfx := range []string{
		rt + ".V(", rt + ".S(", rt + ".Fn(", rt + ".Map(", rt + ".LazyProp(",
		"runtime.V(", "runtime.S(", "runtime.Fn(", "runtime.Map(", "runtime.LazyProp(",
	} {
		if strings.HasPrefix(trimmed, pfx) {
			return true
		}
	}
	for _, p := range gc.comp.Params {
		if (p.Kind == ParamIn || p.Kind == ParamSlot) && trimmed == gc.comp.Receiver+"."+p.Name {
			return true
		}
	}
	return false
}

func isFuncLiteralExpr(trimmed string) bool {
	return strings.HasPrefix(trimmed, "func(") || strings.HasPrefix(trimmed, "func ")
}

func isCallOrStmtExpr(trimmed string) bool {
	if isFuncLiteralExpr(trimmed) {
		return false
	}
	return strings.HasSuffix(trimmed, ")") ||
		strings.HasSuffix(trimmed, "++") ||
		strings.HasSuffix(trimmed, "--") ||
		strings.Contains(trimmed, ";") ||
		strings.Contains(trimmed, "=")
}

func injectPreambleIntoFuncLit(funcLit, preamble string) string {
	idx := indexTopLevelFuncBodyBrace(funcLit)
	if idx < 0 {
		return funcLit
	}
	return funcLit[:idx+1] + " " + preamble + funcLit[idx+1:]
}

func indexTopLevelFuncBodyBrace(s string) int {
	dParen, dBrack := 0, 0
	for i := 0; i < len(s); {
		if next := skipStringOrCommentInSlice(s, i); next >= 0 {
			i = next
			continue
		}
		switch s[i] {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			if dParen == 0 && dBrack == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// substituteTypeParams substitutes generic type parameter identifiers in typeExpr
// when instantiating a generic peer component `<Comp[ConcreteType]>`.
func substituteTypeParams(typeExpr string, paramNames []string, callTypeArgs string) string {
	if len(paramNames) == 0 || callTypeArgs == "" {
		return typeExpr
	}
	concreteArgs := parseTypeArgIdentList(callTypeArgs)
	if len(concreteArgs) != len(paramNames) {
		return typeExpr
	}
	mapping := make(map[string]string, len(paramNames))
	for i, name := range paramNames {
		mapping[name] = concreteArgs[i]
	}
	var out strings.Builder
	i := 0
	for i < len(typeExpr) {
		if isIdentChar(typeExpr[i]) && !(typeExpr[i] >= '0' && typeExpr[i] <= '9') {
			start := i
			for i < len(typeExpr) && isIdentChar(typeExpr[i]) {
				i++
			}
			ident := typeExpr[start:i]
			// Avoid substituting field/selector names preceded by '.'
			if start == 0 || typeExpr[start-1] != '.' {
				if repl, ok := mapping[ident]; ok {
					out.WriteString(repl)
					continue
				}
			}
			out.WriteString(ident)
			continue
		}
		out.WriteByte(typeExpr[i])
		i++
	}
	return out.String()
}

func formatDurationGoExpr(d time.Duration) string {
	if d > 0 && d%time.Millisecond == 0 {
		return fmt.Sprintf("%d * 1_000_000", d.Milliseconds())
	}
	return fmt.Sprintf("%d", d.Nanoseconds())
}

func animTransConstExpr(tr anim.TransType) string {
	switch tr {
	case anim.TransLinear:
		return "anim.TransLinear"
	case anim.TransSine:
		return "anim.TransSine"
	case anim.TransQuint:
		return "anim.TransQuint"
	case anim.TransQuart:
		return "anim.TransQuart"
	case anim.TransQuad:
		return "anim.TransQuad"
	case anim.TransExpo:
		return "anim.TransExpo"
	case anim.TransElastic:
		return "anim.TransElastic"
	case anim.TransCubic:
		return "anim.TransCubic"
	case anim.TransCirc:
		return "anim.TransCirc"
	case anim.TransBounce:
		return "anim.TransBounce"
	case anim.TransBack:
		return "anim.TransBack"
	case anim.TransSpring:
		return "anim.TransSpring"
	default:
		return "anim.TransCubic"
	}
}

func animEaseConstExpr(ea anim.EaseType) string {
	switch ea {
	case anim.EaseIn:
		return "anim.EaseIn"
	case anim.EaseOut:
		return "anim.EaseOut"
	case anim.EaseInOut:
		return "anim.EaseInOut"
	case anim.EaseOutIn:
		return "anim.EaseOutIn"
	default:
		return "anim.EaseOut"
	}
}

func parseTimingModifiers(raw, directive string, file string, line int) (durExpr string, suffixMods string, err error) {
	dur, tr, ea, hasTr, hasEa, parseErr := anim.ParseSpec(raw)
	if parseErr != nil {
		return "", "", fmt.Errorf("%s:%d: invalid %s spec %q: %w", file, line, directive, raw, parseErr)
	}
	durExpr = formatDurationGoExpr(dur)
	if hasTr {
		suffixMods += ".Trans(" + animTransConstExpr(tr) + ")"
	}
	if hasEa {
		suffixMods += ".Ease(" + animEaseConstExpr(ea) + ")"
	}
	return durExpr, suffixMods, nil
}

func (sb *subBlockBuilder) compileTransitionAttr(a AttrDecl) (string, error) {
	if a.Name == "" {
		sb.gc.needsAnim = true
		return sb.rewriteMountExpr(a.Value), nil
	}
	return sb.gc.compileTransitionAttr(a)
}

func (gc *genCtx) compileTransitionAttr(a AttrDecl) (string, error) {
	if a.Name == "" {
		gc.needsAnim = true
		return a.Value, nil
	}
	preset, ok := gc.cat.LookupTransition(a.Name)
	if !ok {
		return "", fmt.Errorf("%s:%d: unknown @transition:%s", gc.file.Filename, a.Pos.Line, a.Name)
	}
	durExpr, mods, err := parseTimingModifiers(a.Value, "@transition:"+a.Name, gc.file.Filename, a.Pos.Line)
	if err != nil {
		return "", err
	}
	if preset.NeedsPkg != "" {
		gc.recordPkgImport(preset.NeedsPkg)
	} else {
		gc.needsAnim = true
	}
	return fmt.Sprintf(preset.EmitFmt, durExpr) + mods, nil
}

func formatStaticLiteral(a AttrDecl, goType string) string {
	switch goType {
	case "string":
		return strconv.Quote(a.Value)
	default:
		return a.Value
	}
}

func formatUntypedStaticLiteral(a AttrDecl) string {
	switch a.Kind {
	case AttrStaticInt, AttrStaticFloat, AttrStaticBool:
		return a.Value
	default:
		return strconv.Quote(a.Value)
	}
}

func sanitizeIdent(s string) string {
	return strings.ReplaceAll(s, "-", "_")
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}
