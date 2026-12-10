package compiler

import (
	"fmt"
	"sort"
	"strings"
)

func (sb *subBlockBuilder) emitNode(n Node) error {
	switch tn := n.(type) {
	case *ElementNode:
		return sb.emitElement(tn)
	case *IfNode:
		return sb.emitIf(tn)
	case *SwitchNode:
		return sb.emitSwitch(tn)
	case *ForNode:
		return sb.emitFor(tn)
	case *KeyNode:
		return sb.emitKey(tn)
	default:
		return fmt.Errorf("unsupported AST node %T", n)
	}
}

func (sb *subBlockBuilder) emitElement(el *ElementNode) error {
	if el.Tag == "slot" {
		return sb.emitSlotOutlet(el)
	}

	if el.Tag == "Portal" {
		layer := "overlay"
		transExpr := "anim.Transition{}"
		sb.gc.needsAnim = true
		for _, a := range el.Attrs {
			if a.Name == "layer" {
				layer = a.Value
			} else if a.Kind == AttrTransition {
				te, err := sb.gc.compileTransitionAttr(a)
				if err != nil {
					return err
				}
				transExpr = te
			}
		}
		childView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb.buf, "\tm.MountPortal(%q, %s, %s)\n", layer, childView, transExpr)
		return nil
	}

	if wSpec, isNative := sb.gc.cat.LookupWidget(el.Tag); isNative {
		return sb.emitNativeElement(el, wSpec)
	}
	return sb.emitCustomComponent(el)
}

func (sb *subBlockBuilder) emitSlotOutlet(el *ElementNode) error {
	slotName := "Children"
	var argAttr *AttrDecl
	for i := range el.Attrs {
		a := &el.Attrs[i]
		if a.Name == "name" {
			slotName = a.Value
		} else {
			argAttr = a
		}
	}
	pDecl, declared := sb.gc.slotParams[slotName]
	if !declared {
		return fmt.Errorf("%s:%d: <slot name=%q> used in component %s, but no 'slot %s' parameter is declared",
			sb.gc.file.Filename, el.Pos.Line, slotName, sb.gc.comp.Name, slotName)
	}

	recv := sb.gc.comp.Receiver
	if pDecl.SlotArgType != "" {
		if argAttr == nil {
			return fmt.Errorf("%s:%d: scoped <slot name=%q> requires passing its context argument attribute",
				sb.gc.file.Filename, el.Pos.Line, slotName)
		}
		var argExpr string
		if argAttr.Kind == AttrExpr {
			argExpr = rewriteDollarVars(argAttr.Value, sb.loops)
		} else {
			argExpr = formatUntypedStaticLiteral(*argAttr)
		}
		if len(el.Children) == 0 {
			fmt.Fprintf(&sb.buf, "\tif %s.%s != nil {\n", recv, slotName)
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, argAttr.Pos.Line)
			fmt.Fprintf(&sb.buf, "\t\tm.Project(%s.%s(%s))\n\t}\n", recv, slotName, argExpr)
			return nil
		}
		fbView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb.buf, "\tif %s.%s != nil {\n", recv, slotName)
		fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, argAttr.Pos.Line)
		fmt.Fprintf(&sb.buf, "\t\tm.Project(%s.%s(%s))\n\t} else {\n\t\tm.Project(%s)\n\t}\n",
			recv, slotName, argExpr, fbView)
		return nil
	}

	if len(el.Children) == 0 {
		fmt.Fprintf(&sb.buf, "\tm.Project(%s.%s)\n", recv, slotName)
		return nil
	}
	fbView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
	if err != nil {
		return err
	}
	fmt.Fprintf(&sb.buf, "\tm.ProjectOr(%s.%s, %s)\n", recv, slotName, fbView)
	return nil
}

func (sb *subBlockBuilder) emitNativeElement(el *ElementNode, wSpec WidgetSpec) error {
	rt := sb.gc.rtPkg
	if strings.HasPrefix(wSpec.SchemaExpr, "schema.") {
		sb.gc.needsSchema = true
	}
	sb.gc.recordPkgImport(wSpec.NeedsPkg)

	nodeIdx := sb.nodeCount
	sb.nodeCount++
	nField := fmt.Sprintf("%s.n%d", sb.blockVar, nodeIdx)

	fmt.Fprintf(&sb.buf, "\t%s = m.ElemBegin(%s)\n", nField, wSpec.SchemaExpr)
	if len(wSpec.DefaultProps) > 0 {
		keys := make([]string, 0, len(wSpec.DefaultProps))
		for k := range wSpec.DefaultProps {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, propExpr := range keys {
			if strings.HasPrefix(propExpr, "schema.") {
				sb.gc.needsSchema = true
			}
			fmt.Fprintf(&sb.buf, "\t%s.SetStatic(m, %s, %s, %s)\n", rt, nField, propExpr, wSpec.DefaultProps[propExpr])
		}
	}

	var (
		baseClasses  []string
		condClasses  []string
		layoutParts  []string
		modsFields   []string
		hiddenInExpr string
	)
	hasChildContent := len(el.Children) > 0 || len(el.NamedSlots) > 0
	preamble := sb.gc.emitInlineLoopCaptures(sb.loops)

	for _, a := range el.Attrs {
		switch a.Kind {
		case AttrRef:
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, a.Pos.Line)
			fmt.Fprintf(&sb.buf, "\tm.BindControlRef(%s, %s)\n", a.Value, nField)

		case AttrTransition:
			te, err := sb.gc.compileTransitionAttr(a)
			if err != nil {
				return err
			}
			modsFields = append(modsFields, "Transition: "+te)

		case AttrClassCond:
			clsVar, ok := sb.gc.styleVars[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: undefined <style> class %q in class:%s", sb.gc.file.Filename, a.Pos.Line, a.Name, a.Name)
			}
			expr := rewriteDollarVars(a.Value, sb.loops)
			condClasses = append(condClasses, fmt.Sprintf("%s.CondClass{Class: %s, When: %s.Fn(func() bool {\n\t\t%s\n//line %s:%d\n\t\treturn %s\n\t})}",
				rt, clsVar, rt, preamble, sb.gc.file.Filename, a.Pos.Line, expr))

		case AttrModel:
			mpVar, ok := sb.gc.cat.LookupWidgetModel(a.Name)
			if !ok {
				return fmt.Errorf("%s:%d: unknown two-way model:%s on <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			if strings.HasPrefix(mpVar, "schema.") {
				sb.gc.needsSchema = true
			}
			sb.gc.recordPkgImport(sb.gc.cat.LookupModelImport(a.Name))
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, a.Pos.Line)
			fmt.Fprintf(&sb.buf, "\t%s.BindModel(m, %s, %s, %s)\n", rt, nField, mpVar, sb.gc.wrapModelArg(a.Value))

		case AttrEvent:
			evSpec, ok := sb.gc.cat.LookupWidgetEvent(a.Name)
			if !ok {
				return fmt.Errorf("%s:%d: unknown event @%s on <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			if strings.HasPrefix(evSpec.SchemaExpr, "schema.") || strings.HasPrefix(evSpec.PayloadType, "schema.") {
				sb.gc.needsSchema = true
			}
			sb.gc.recordPkgImport(evSpec.NeedsPkg)
			expr := rewriteDollarVars(a.Value, sb.loops)
			if evSpec.IsAction {
				fmt.Fprintf(&sb.buf, "\t%s.OnAction(m, %s, %s, func() {\n\t\t%s\n//line %s:%d\n\t\t%s\n\t})\n",
					rt, nField, evSpec.SchemaExpr, preamble, sb.gc.file.Filename, a.Pos.Line, expr)
			} else {
				body := replaceDollarEvent(expr, "_ev")
				fmt.Fprintf(&sb.buf, "\t%s.On(m, %s, %s, func(_ev %s) {\n\t\t_ = _ev\n\t\t%s\n//line %s:%d\n\t\t%s\n\t})\n",
					rt, nField, evSpec.SchemaExpr, evSpec.PayloadType, preamble, sb.gc.file.Filename, a.Pos.Line, body)
			}

		case AttrRawProp:
			return fmt.Errorf("%s:%d: raw:%s is only valid on Go component struct fields, not native widget <%s>",
				sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)

		default:
			switch a.Name {
			case "class":
				for _, cn := range strings.Fields(a.Value) {
					clsVar, ok := sb.gc.styleVars[cn]
					if !ok {
						return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, cn)
					}
					baseClasses = append(baseClasses, clsVar)
				}
			case "testID":
				modsFields = append(modsFields, fmt.Sprintf("TestID: %q", a.Value))
			case "hidden":
				var hExpr string
				if a.Kind == AttrExpr {
					expr := rewriteDollarVars(a.Value, sb.loops)
					hExpr = fmt.Sprintf("%s.Fn(func() bool {\n\t\t%s\n//line %s:%d\n\t\treturn %s\n\t})",
						rt, preamble, sb.gc.file.Filename, a.Pos.Line, expr)
				} else {
					hExpr = fmt.Sprintf("%s.V(%s)", rt, a.Value)
				}
				if hasChildContent {
					hiddenInExpr = hExpr
				} else {
					modsFields = append(modsFields, "Hidden: "+hExpr)
				}
			case "expand":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, compileExpandSpec(a.Value))
			case "flex":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasStretchRatio, StretchRatio: %s}", a.Value))
			case "clip":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasClip, ClipContents: %s}", a.Value))
			case "minWidth":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.V2(%s, 0)}", a.Value))
			case "minHeight":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.V2(0, %s)}", a.Value))
			default:
				pSpec, ok := sb.gc.cat.LookupWidgetProp(a.Name)
				if !ok {
					return fmt.Errorf("%s:%d: unknown attribute %q on native <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
				}
				if strings.HasPrefix(pSpec.SchemaExpr, "schema.") {
					sb.gc.needsSchema = true
				}
				sb.gc.recordPkgImport(pSpec.NeedsPkg)
				if a.Kind == AttrExpr {
					prevIdx := len(sb.bindings)
					sb.bindings = append(sb.bindings, flatWatchBinding{
						nodeField: nField,
						prevField: fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
						goType:    pSpec.GoType,
						expr:      a.Value,
						line:      a.Pos.Line,
						spec:      pSpec,
					})
				} else {
					lit := formatStaticLiteral(a, pSpec.GoType)
					fmt.Fprintf(&sb.buf, "\t%s.SetStatic(m, %s, %s, %s)\n", rt, nField, pSpec.SchemaExpr, lit)
				}
			}
		}
	}

	if len(baseClasses) > 0 || len(condClasses) > 0 || len(layoutParts) > 0 || len(modsFields) > 0 {
		sb.gc.needsStyle = true
		layExpr := "style.LayoutSpec{}"
		for _, lp := range layoutParts {
			layExpr = fmt.Sprintf("(%s).Merge(%s)", layExpr, lp)
		}
		clsExpr := "nil"
		if len(baseClasses) > 0 {
			clsExpr = "[]*style.Class{" + strings.Join(baseClasses, ", ") + "}"
		}
		condExpr := "nil"
		if len(condClasses) > 0 {
			condExpr = "[]" + rt + ".CondClass{" + strings.Join(condClasses, ", ") + "}"
		}
		modsExpr := rt + ".Mods{}"
		if len(modsFields) > 0 {
			modsExpr = rt + ".Mods{" + strings.Join(modsFields, ", ") + "}"
		}
		fmt.Fprintf(&sb.buf, "\tm.ApplyStyleAndMods(%s, %s.BaseTheme, %s, %s, %s, %s, nil)\n",
			nField, wSpec.SchemaExpr, layExpr, clsExpr, condExpr, modsExpr)
	}

	emitSubSlots := func() error {
		for _, ns := range el.NamedSlots {
			subSlotExpr, ok := wSpec.NamedSubSlot[ns.Name]
			if !ok {
				return fmt.Errorf("%s:%d: native widget <%s> has no named sub-slot <:%s>", sb.gc.file.Filename, ns.Line, el.Tag, ns.Name)
			}
			subSlotExpr = sb.gc.qualifyRuntimeExpr(subSlotExpr)
			fmt.Fprintf(&sb.buf, "\t_prevSub := m.SubSlotBegin(%s)\n", subSlotExpr)
			for _, ch := range ns.Content {
				if err := sb.emitNode(ch); err != nil {
					return err
				}
			}
			sb.buf.WriteString("\tm.SubSlotEnd(_prevSub)\n")
		}
		return nil
	}

	if err := emitSubSlots(); err != nil {
		return err
	}
	if hiddenInExpr != "" {
		childView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb.buf, "\tm.MountHiddenChildren(%s, %s, %s)\n", nField, hiddenInExpr, childView)
	} else {
		for _, ch := range el.Children {
			if err := sb.emitNode(ch); err != nil {
				return err
			}
		}
	}
	sb.buf.WriteString("\tm.ElemEnd()\n")
	return nil
}

func (sb *subBlockBuilder) emitCustomComponent(el *ElementNode) error {
	rt := sb.gc.rtPkg
	var (
		fields       []string
		modsFields   []string
		extClasses   []string
		extConds     []string
		layoutParts  []string
		firstModName string
		firstModLine int
	)
	recordMod := func(name string, line int) {
		if firstModName == "" {
			firstModName = name
			firstModLine = line
		}
	}

	preamble := sb.gc.emitInlineLoopCaptures(sb.loops)
	peerSig, hasPeerSig := sb.gc.peers[el.Tag]

	for _, a := range el.Attrs {
		switch {
		case a.Name == "class":
			recordMod("class", a.Pos.Line)
			for _, cn := range strings.Fields(a.Value) {
				clsVar, ok := sb.gc.styleVars[cn]
				if !ok {
					return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, cn)
				}
				extClasses = append(extClasses, clsVar)
			}
		case a.Kind == AttrClassCond:
			recordMod("class:"+a.Name, a.Pos.Line)
			clsVar, ok := sb.gc.styleVars[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, a.Name)
			}
			expr := rewriteDollarVars(a.Value, sb.loops)
			extConds = append(extConds, fmt.Sprintf("%s.CondClass{Class: %s, When: %s.Fn(func() bool {\n\t\t%s\n//line %s:%d\n\t\treturn %s\n\t})}",
				rt, clsVar, rt, preamble, sb.gc.file.Filename, a.Pos.Line, expr))
		case a.Name == "testID":
			modsFields = append(modsFields, fmt.Sprintf("TestID: %q", a.Value))
		case a.Name == "tooltip":
			recordMod("tooltip", a.Pos.Line)
			if a.Kind == AttrExpr {
				expr := rewriteDollarVars(a.Value, sb.loops)
				modsFields = append(modsFields, fmt.Sprintf("Tooltip: %s.Fn(func() string {\n\t\t%s\n//line %s:%d\n\t\treturn %s\n\t})",
					rt, preamble, sb.gc.file.Filename, a.Pos.Line, expr))
			} else {
				modsFields = append(modsFields, fmt.Sprintf("Tooltip: %s.V(%q)", rt, a.Value))
			}
		case a.Name == "hidden":
			if a.Kind == AttrExpr {
				expr := rewriteDollarVars(a.Value, sb.loops)
				modsFields = append(modsFields, fmt.Sprintf("Hidden: %s.Fn(func() bool {\n\t\t%s\n//line %s:%d\n\t\treturn %s\n\t})",
					rt, preamble, sb.gc.file.Filename, a.Pos.Line, expr))
			} else {
				modsFields = append(modsFields, fmt.Sprintf("Hidden: %s.V(%s)", rt, a.Value))
			}
		case a.Name == "expand":
			recordMod("expand", a.Pos.Line)
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, compileExpandSpec(a.Value))
		case a.Name == "flex":
			recordMod("flex", a.Pos.Line)
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasStretchRatio, StretchRatio: %s}", a.Value))
		case a.Name == "clip":
			recordMod("clip", a.Pos.Line)
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasClip, ClipContents: %s}", a.Value))
		case a.Name == "minWidth":
			recordMod("minWidth", a.Pos.Line)
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.V2(%s, 0)}", a.Value))
		case a.Name == "minHeight":
			recordMod("minHeight", a.Pos.Line)
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.V2(0, %s)}", a.Value))
		case a.Kind == AttrTransition:
			te, err := sb.gc.compileTransitionAttr(a)
			if err != nil {
				return err
			}
			modsFields = append(modsFields, "Transition: "+te)

		case a.Kind == AttrRawProp:
			expr := rewriteDollarVars(strings.TrimSpace(a.Value), sb.loops)
			fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr))

		case a.Kind == AttrModel:
			fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, sb.gc.wrapModelArg(a.Value)))

		case a.Kind == AttrEvent:
			evField, err := sb.emitCustomComponentEventField(el, a, peerSig, hasPeerSig, preamble)
			if err != nil {
				return err
			}
			fields = append(fields, evField)

		case a.Kind == AttrExpr:
			trimmed := strings.TrimSpace(a.Value)
			isDirect := sb.gc.isAlreadyInExpr(trimmed)
			if !isDirect && hasPeerSig {
				if pDecl, ok := peerSig.Params[a.Name]; ok && (pDecl.Kind == ParamSlot || pDecl.Kind == ParamOut || pDecl.Kind == ParamModel) {
					isDirect = true
				}
			}
			if isDirect {
				expr := rewriteDollarVars(trimmed, sb.loops)
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr))
			} else {
				sb.gc.livePropCounter++
				lpVar := fmt.Sprintf("_lp%d", sb.gc.livePropCounter)
				expr := rewriteDollarVars(trimmed, sb.loops)
				fmt.Fprintf(&sb.buf, "//line %s:%d\n\t%s := %s.NewLiveProp(m, %s)\n", sb.gc.file.Filename, a.Pos.Line, lpVar, rt, expr)
				sb.liveProps = append(sb.liveProps, livePropSync{sigVar: lpVar, expr: trimmed, line: a.Pos.Line})
				fields = append(fields, fmt.Sprintf("%s: %s.S(%s)", a.Name, rt, lpVar))
			}

		default:
			lit := formatUntypedStaticLiteral(a)
			fields = append(fields, fmt.Sprintf("%s: %s.V(%s)", a.Name, rt, lit))
		}
	}

	// Gap E: Compile-time multi-root Fragment Mods validation (same-file & cross-file within directory).
	if firstModName != "" && hasPeerSig && peerSig.RootKind == RootMultiFragment {
		errLine := firstModLine
		if errLine == 0 {
			errLine = el.Pos.Line
		}
		return fmt.Errorf("%s:%d: cannot pass modifier %q to multi-root fragment component <%s>; wrap it in a container widget or declare explicit component inputs",
			sb.gc.file.Filename, errLine, firstModName, el.Tag)
	}

	if len(el.Children) > 0 {
		if hasPeerSig {
			if pDecl, ok := peerSig.Params["Children"]; !ok || pDecl.Kind != ParamSlot {
				return fmt.Errorf("%s:%d: component <%s> does not declare default 'slot Children'",
					sb.gc.file.Filename, el.Pos.Line, el.Tag)
			}
		}
		chView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fields = append(fields, "Children: "+chView)
	}

	for _, ns := range el.NamedSlots {
		if hasPeerSig {
			pDecl, ok := peerSig.Params[ns.Name]
			if !ok || pDecl.Kind != ParamSlot {
				return fmt.Errorf("%s:%d: component <%s> has no named slot <:%s>",
					sb.gc.file.Filename, ns.Line, el.Tag, ns.Name)
			}
			if ns.LetVar != "" {
				if pDecl.SlotArgType == "" {
					return fmt.Errorf("%s:%d: named slot <:%s> on <%s> is not a scoped slot (takes no parameter)",
						sb.gc.file.Filename, ns.Line, ns.Name, el.Tag)
				}
				argType := substituteTypeParams(pDecl.SlotArgType, peerSig.TypeParamNames, el.TypeArgs)
				nsView, err := sb.gc.emitSubBlockView(ns.Content, sb.loops)
				if err != nil {
					return err
				}
				fields = append(fields, fmt.Sprintf("%s: func(%s %s) %s.View {\n\t\t_ = %s\n\t\treturn %s\n\t}",
					ns.Name, ns.LetVar, argType, rt, ns.LetVar, nsView))
				continue
			}
		} else if ns.LetVar != "" {
			return fmt.Errorf("%s:%d: scoped slot `<:%s let:%s>` on external component <%s> requires explicit typed func prop `raw:%s={func(%s Type) %s.View { ... }}`",
				sb.gc.file.Filename, ns.Line, ns.Name, ns.LetVar, el.Tag, ns.Name, ns.LetVar, rt)
		}
		nsView, err := sb.gc.emitSubBlockView(ns.Content, sb.loops)
		if err != nil {
			return err
		}
		fields = append(fields, fmt.Sprintf("%s: %s", ns.Name, nsView))
	}

	if len(extClasses) > 0 {
		sb.gc.needsStyle = true
		modsFields = append(modsFields, "Classes: []*style.Class{"+strings.Join(extClasses, ", ")+"}")
	}
	if len(extConds) > 0 {
		modsFields = append(modsFields, "CondClasses: []"+rt+".CondClass{"+strings.Join(extConds, ", ")+"}")
	}
	if len(layoutParts) > 0 {
		sb.gc.needsStyle = true
		layExpr := "style.LayoutSpec{}"
		for _, lp := range layoutParts {
			layExpr = fmt.Sprintf("(%s).Merge(%s)", layExpr, lp)
		}
		modsFields = append(modsFields, "Layout: "+layExpr)
	}
	if len(modsFields) > 0 {
		fields = append(fields, fmt.Sprintf("Mods: %s.Mods{%s}", rt, strings.Join(modsFields, ", ")))
	}

	fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, el.Pos.Line)
	fmt.Fprintf(&sb.buf, "\t(%s%s{%s}).Mount(m)\n", el.Tag, el.TypeArgs, strings.Join(fields, ", "))
	return nil
}

func (sb *subBlockBuilder) emitCustomComponentEventField(
	el *ElementNode,
	a AttrDecl,
	peerSig ComponentSig,
	hasPeerSig bool,
	preamble string,
) (string, error) {
	trimmed := strings.TrimSpace(a.Value)
	expr := rewriteDollarVars(trimmed, sb.loops)
	hasDollarEvent := containsDollarEvent(trimmed)

	// Explicit Go function literal `func(...) { ... }` — never double-wrap in `func() { ... }`.
	if isFuncLiteralExpr(expr) {
		if preamble != "" {
			expr = injectPreambleIntoFuncLit(expr, preamble)
		}
		return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
	}

	if hasPeerSig {
		pDecl, ok := peerSig.Params[a.Name]
		if !ok || pDecl.Kind != ParamOut {
			return "", fmt.Errorf("%s:%d: component <%s> has no 'out %s' event",
				sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
		}
		if pDecl.OutArgType == "" {
			if hasDollarEvent {
				return "", fmt.Errorf("%s:%d: event @%s on <%s> is a zero-payload Action and has no $event value",
					sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			if isCallOrStmtExpr(expr) {
				return fmt.Sprintf("\n\t\t%s: func() {\n\t\t\t%s\n//line %s:%d\n\t\t\t%s\n\t\t}",
					a.Name, preamble, sb.gc.file.Filename, a.Pos.Line, expr), nil
			}
			return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
		}

		argType := substituteTypeParams(pDecl.OutArgType, peerSig.TypeParamNames, el.TypeArgs)
		if strings.HasPrefix(argType, "schema.") {
			sb.gc.needsSchema = true
		} else if strings.HasPrefix(argType, "style.") {
			sb.gc.needsStyle = true
		} else if strings.HasPrefix(argType, "richtext.") {
			sb.gc.needsRichText = true
		}
		if hasDollarEvent || isCallOrStmtExpr(expr) {
			body := replaceDollarEvent(expr, "_ev")
			return fmt.Sprintf("\n\t\t%s: func(_ev %s) {\n\t\t\t_ = _ev\n\t\t\t%s\n//line %s:%d\n\t\t\t%s\n\t\t}",
				a.Name, argType, preamble, sb.gc.file.Filename, a.Pos.Line, body), nil
		}
		return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
	}

	if hasDollarEvent {
		return "", fmt.Errorf("%s:%d: on external component <%s>, pass a typed callback `func(ev T) { ... }` to @%s={...} instead of untyped $event",
			sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
	}
	if isCallOrStmtExpr(expr) {
		return fmt.Sprintf("\n\t\t%s: func() {\n\t\t\t%s\n//line %s:%d\n\t\t\t%s\n\t\t}",
			a.Name, preamble, sb.gc.file.Filename, a.Pos.Line, expr), nil
	}
	return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
}
