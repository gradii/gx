package compiler

import (
	"fmt"
	"go/scanner"
	"go/token"
	"strings"
)

func (sb *subBlockBuilder) emitPortal(el *ElementNode) error {
	layer := "overlay"
	transExpr := "anim.Transition{}"
	sb.gc.needsAnim = true
	for _, a := range el.Attrs {
		if a.Name == "layer" {
			layer = a.Value
		} else if a.Kind == AttrTransition {
			te, err := sb.compileTransitionAttr(a)
			if err != nil {
				return err
			}
			transExpr = te
		} else {
			return fmt.Errorf("%s:%d: unknown attribute %q on <Portal>", sb.gc.file.Filename, a.Pos.Line, a.Name)
		}
	}
	if len(el.NamedSlots) > 0 {
		return fmt.Errorf("%s:%d: <Portal> does not accept named slot <:%s>", sb.gc.file.Filename, el.NamedSlots[0].Line, el.NamedSlots[0].Name)
	}
	childView, err := sb.gc.emitSubBlockView(el.Children, sb.loops, sb.childLetScope(""), true, sb.subDecls)
	if err != nil {
		return err
	}
	fmt.Fprintf(&sb.buf, "\tm.MountPortal(%q, %s, %s)\n", layer, childView, transExpr)
	return nil
}

func (sb *subBlockBuilder) recordBuiltInTypeImports(typeExpr string) {
	if typeExpr == "" {
		return
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(typeExpr))
	var sc scanner.Scanner
	sc.Init(file, []byte(typeExpr), func(_ token.Position, _ string) {}, 0)
	prevIdent := ""
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.PERIOD && prevIdent != "" {
			switch prevIdent {
			case "schema":
				sb.gc.needsSchema = true
			case "style":
				sb.gc.needsStyle = true
			case "richtext":
				sb.gc.needsRichText = true
			case "anim":
				sb.gc.needsAnim = true
			case "portal":
				sb.gc.needsPortal = true
			}
		}
		if tok == token.IDENT {
			prevIdent = lit
		} else {
			prevIdent = ""
		}
	}
}

func filterShadowedLoops(loops []forLoopCtx, shadowVar string) []forLoopCtx {
	if shadowVar == "" || len(loops) == 0 {
		return loops
	}
	hasMatch := false
	for _, lp := range loops {
		if lp.itemVar == shadowVar {
			hasMatch = true
			break
		}
	}
	if !hasMatch {
		return loops
	}
	out := make([]forLoopCtx, 0, len(loops)-1)
	for _, lp := range loops {
		if lp.itemVar != shadowVar {
			out = append(out, lp)
		}
	}
	return out
}

// emitPortalTemplate lowers `<PortalTemplate ref={&u.p}>...</PortalTemplate>` and
// `<PortalTemplate[Ctx] ref={&u.p} let:data>...</PortalTemplate>` into zero-inline-node
// `*portal.TemplatePortal[C]` declarations (1:1 with Angular `<ng-template cdkPortal>`).
func (sb *subBlockBuilder) emitPortalTemplate(el *ElementNode) error {
	if len(el.NamedSlots) > 0 {
		return fmt.Errorf("%s:%d: <PortalTemplate> does not accept named slot <:%s>",
			sb.gc.file.Filename, el.NamedSlots[0].Line, el.NamedSlots[0].Name)
	}

	rt := sb.gc.rtPkg
	ptl := sb.gc.portalPkg
	sb.gc.needsPortal = true

	hasCtxType := false
	ctxType := "struct{}"
	if trimmedTA := strings.TrimSpace(el.TypeArgs); trimmedTA != "" {
		if len(trimmedTA) < 2 || trimmedTA[0] != '[' || trimmedTA[len(trimmedTA)-1] != ']' {
			return fmt.Errorf("%s:%d: invalid type argument %q on <PortalTemplate>",
				sb.gc.file.Filename, el.Pos.Line, el.TypeArgs)
		}
		parts := splitTopLevel(trimmedTA[1:len(trimmedTA)-1], ',')
		if len(parts) != 1 || strings.TrimSpace(parts[0]) == "" {
			return fmt.Errorf("%s:%d: <PortalTemplate[...]> expects exactly 1 context type argument",
				sb.gc.file.Filename, el.Pos.Line)
		}
		normType, ok := isValidGoLetTypeExpr(strings.TrimSpace(parts[0]))
		if !ok {
			return fmt.Errorf("%s:%d: invalid Go context type %q on <PortalTemplate>",
				sb.gc.file.Filename, el.Pos.Line, parts[0])
		}
		hasCtxType = true
		ctxType = normType
		sb.recordBuiltInTypeImports(ctxType)
	}

	var (
		refAttr     *AttrDecl
		ctxAttr     *AttrDecl
		injAttr     *AttrDecl
		transExprs  []string
		letVar      string
		letAttrLine int
	)

	for i := range el.Attrs {
		a := &el.Attrs[i]
		switch {
		case a.Kind == AttrRef:
			refAttr = a
		case strings.HasPrefix(a.Name, "let:"):
			if letVar != "" {
				return fmt.Errorf("%s:%d: duplicate let:* binding on <PortalTemplate>", sb.gc.file.Filename, a.Pos.Line)
			}
			if a.Kind != AttrStaticBool || a.Value != "true" {
				return fmt.Errorf("%s:%d: %s on <PortalTemplate> must not have a '=value'", sb.gc.file.Filename, a.Pos.Line, a.Name)
			}
			lv := strings.TrimPrefix(a.Name, "let:")
			if !isValidLetIdent(lv) {
				return fmt.Errorf("%s:%d: invalid context variable name %q in %s on <PortalTemplate>",
					sb.gc.file.Filename, a.Pos.Line, lv, a.Name)
			}
			if lv == sb.gc.comp.Receiver {
				return fmt.Errorf("%s:%d: <PortalTemplate> context variable %q conflicts with component receiver",
					sb.gc.file.Filename, a.Pos.Line, lv)
			}
			letVar = lv
			letAttrLine = a.Pos.Line
		case a.Name == "context":
			if a.Kind != AttrExpr {
				return fmt.Errorf("%s:%d: context on <PortalTemplate> must be a Go expression context={...}",
					sb.gc.file.Filename, a.Pos.Line)
			}
			ctxAttr = a
		case a.Name == "injector":
			if a.Kind != AttrExpr {
				return fmt.Errorf("%s:%d: injector on <PortalTemplate> must be a Go expression injector={...}",
					sb.gc.file.Filename, a.Pos.Line)
			}
			injAttr = a
		case a.Kind == AttrTransition:
			te, err := sb.compileTransitionAttr(*a)
			if err != nil {
				return err
			}
			transExprs = append(transExprs, te)
		default:
			return fmt.Errorf("%s:%d: unknown attribute %q on <PortalTemplate>",
				sb.gc.file.Filename, a.Pos.Line, a.Name)
		}
	}

	if refAttr == nil || strings.TrimSpace(refAttr.Value) == "" {
		return fmt.Errorf("%s:%d: <PortalTemplate> requires a ref={...} attribute to bind the *portal.TemplatePortal instance",
			sb.gc.file.Filename, el.Pos.Line)
	}
	if letVar != "" && !hasCtxType {
		return fmt.Errorf("%s:%d: <PortalTemplate> with let:%s requires a context type argument, e.g. <PortalTemplate[MyCtx] ref={...} let:%s>",
			sb.gc.file.Filename, letAttrLine, letVar, letVar)
	}
	if ctxAttr != nil && !hasCtxType {
		return fmt.Errorf("%s:%d: <PortalTemplate> with context={...} requires a context type argument, e.g. <PortalTemplate[MyCtx] ...>",
			sb.gc.file.Filename, ctxAttr.Pos.Line)
	}

	paramDecl := "_ " + ctxType
	if letVar != "" {
		paramDecl = letVar + " " + ctxType
	}

	innerLoops := filterShadowedLoops(sb.loops, letVar)
	childView, err := sb.gc.emitSubBlockView(el.Children, innerLoops, sb.childLetScope(letVar, ctxType), true, sb.subDecls)
	if err != nil {
		return err
	}

	var opts []string
	if injAttr != nil {
		opts = append(opts, fmt.Sprintf("\n//line %s:%d\n\t\t%s.WithInjector(%s)",
			sb.gc.file.Filename, injAttr.Pos.Line, ptl, sb.rewriteMountExpr(injAttr.Value)))
	}
	for _, te := range transExprs {
		opts = append(opts, fmt.Sprintf("%s.WithTransition(%s)", ptl, te))
	}
	optSuffix := ""
	if len(opts) > 0 {
		optSuffix = ", " + strings.Join(opts, ", ")
	}

	unusedGuard := ""
	if letVar != "" {
		unusedGuard = fmt.Sprintf("\t\t_ = %s\n", letVar)
	}
	renderFn := fmt.Sprintf("func(%s) %s.View {\n%s\t\treturn %s\n\t}",
		paramDecl, rt, unusedGuard, childView)

	var ctorExpr string
	if ctxAttr != nil {
		ctorExpr = fmt.Sprintf("%s.NewTemplatePortalWithContext(%s, m,\n//line %s:%d\n\t\t%s%s)",
			ptl, renderFn, sb.gc.file.Filename, ctxAttr.Pos.Line, sb.rewriteMountExpr(ctxAttr.Value), optSuffix)
	} else {
		ctorExpr = fmt.Sprintf("%s.NewTemplatePortal(%s, m%s)", ptl, renderFn, optSuffix)
	}

	fmt.Fprintf(&sb.buf, "%s.BindTemplateRef(m,\n//line %s:%d\n\t\t%s, %s)\n",
		ptl, sb.gc.file.Filename, refAttr.Pos.Line, sb.rewriteMountExpr(refAttr.Value), ctorExpr)
	return nil
}

// emitPortalOutlet lowers `<PortalOutlet [ref={...}] [portal={...}] [@Attached={...}] />`
// into a declarative `portal.OutletView` (1:1 with Angular `<ng-template [cdkPortalOutlet]>`).
func (sb *subBlockBuilder) emitPortalOutlet(el *ElementNode) error {
	if el.TypeArgs != "" {
		return fmt.Errorf("%s:%d: <PortalOutlet> does not take type arguments", sb.gc.file.Filename, el.Pos.Line)
	}
	if len(el.Children) > 0 || len(el.NamedSlots) > 0 {
		return fmt.Errorf("%s:%d: <PortalOutlet> is an empty projection anchor and cannot have child nodes",
			sb.gc.file.Filename, el.Pos.Line)
	}

	rt := sb.gc.rtPkg
	ptl := sb.gc.portalPkg
	sb.gc.needsPortal = true

	preamble := sb.gc.emitInlineLoopCaptures(sb.loops)
	pLine := preambleLine(preamble)

	var (
		refAttr   *AttrDecl
		fields    []string
		hasPortal bool
		hasEvent  bool
	)

	for i := range el.Attrs {
		a := &el.Attrs[i]
		switch {
		case a.Kind == AttrRef:
			refAttr = a

		case a.Name == "portal":
			if hasPortal {
				return fmt.Errorf("%s:%d: duplicate portal attribute on <PortalOutlet>", sb.gc.file.Filename, a.Pos.Line)
			}
			hasPortal = true
			if a.Kind != AttrExpr {
				return fmt.Errorf("%s:%d: portal on <PortalOutlet> must be a Go expression portal={...}",
					sb.gc.file.Filename, a.Pos.Line)
			}
			trimmed := strings.TrimSpace(a.Value)
			expr := sb.rewriteMountExpr(trimmed)
			if sb.gc.isAlreadyInExpr(trimmed) {
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\tPortal: %s",
					sb.gc.file.Filename, a.Pos.Line, expr))
			} else {
				fields = append(fields, fmt.Sprintf("Portal: %s.Fn(func() %s.Any {\n%s//line %s:%d\n\t\t\treturn %s\n\t\t})",
					rt, ptl, pLine, sb.gc.file.Filename, a.Pos.Line, expr))
			}

		case a.Kind == AttrEvent:
			if a.Name != "Attached" && a.Name != "attached" {
				return fmt.Errorf("%s:%d: unknown event @%s on <PortalOutlet> (supported: @Attached)",
					sb.gc.file.Filename, a.Pos.Line, a.Name)
			}
			if hasEvent {
				return fmt.Errorf("%s:%d: duplicate @Attached event on <PortalOutlet>", sb.gc.file.Filename, a.Pos.Line)
			}
			hasEvent = true
			trimmed := strings.TrimSpace(a.Value)
			expr := sb.rewriteMountExpr(trimmed)
			hasDollarEvent := containsDollarEvent(trimmed)
			argType := ptl + ".AttachedRef"
			if isFuncLiteralExpr(expr) {
				if preamble != "" {
					expr = injectPreambleIntoFuncLit(expr, preamble)
				}
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\tOnAttached: %s",
					sb.gc.file.Filename, a.Pos.Line, expr))
			} else if hasDollarEvent || isCallOrStmtExpr(expr) {
				body := replaceDollarEvent(expr, "_ev")
				fields = append(fields, fmt.Sprintf("OnAttached: func(_ev %s) {\n\t\t\t_ = _ev\n%s//line %s:%d\n\t\t\t%s\n\t\t}",
					argType, pLine, sb.gc.file.Filename, a.Pos.Line, body))
			} else {
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\tOnAttached: %s",
					sb.gc.file.Filename, a.Pos.Line, expr))
			}

		default:
			return fmt.Errorf("%s:%d: unknown attribute %q on <PortalOutlet>",
				sb.gc.file.Filename, a.Pos.Line, a.Name)
		}
	}

	outletExpr := fmt.Sprintf("%s.OutletView{%s}", ptl, strings.Join(fields, ", "))
	if refAttr != nil {
		outletExpr = fmt.Sprintf("%s.BindOutletRef(%s,\n//line %s:%d\n\t\t%s)",
			ptl, outletExpr, sb.gc.file.Filename, refAttr.Pos.Line, sb.rewriteMountExpr(refAttr.Value))
	}
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t(%s).Mount(m)\n", sb.gc.file.Filename, el.Pos.Line, outletExpr)
	return nil
}
