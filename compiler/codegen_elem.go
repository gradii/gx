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
	case *LetNode:
		return sb.emitLet(tn)
	default:
		return fmt.Errorf("unsupported AST node %T", n)
	}
}

func (sb *subBlockBuilder) emitElement(el *ElementNode) error {
	switch el.Tag {
	case "slot":
		return sb.emitSlotOutlet(el)
	case "Portal":
		return sb.emitPortal(el)
	case "PortalTemplate":
		return sb.emitPortalTemplate(el)
	case "PortalOutlet":
		return sb.emitPortalOutlet(el)
	}

	if wSpec, isNative := sb.gc.cat.LookupWidget(el.Tag); isNative {
		return sb.emitNativeElement(el, wSpec, sb.singleRootElem == el)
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
			argExpr = sb.rewriteMountExpr(argAttr.Value)
		} else {
			argExpr = formatUntypedStaticLiteral(*argAttr)
		}
		if len(el.Children) == 0 {
			fmt.Fprintf(&sb.buf, "\tif %s.%s != nil {\n", recv, slotName)
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, argAttr.Pos.Line)
			fmt.Fprintf(&sb.buf, "\t\tm.Project(%s.%s(%s))\n\t}\n", recv, slotName, argExpr)
			return nil
		}
		fbView, err := sb.gc.emitSubBlockView(el.Children, sb.loops, sb.childLetScope(""), false, sb.subDecls)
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
	fbView, err := sb.gc.emitSubBlockView(el.Children, sb.loops, sb.childLetScope(""), false, sb.subDecls)
	if err != nil {
		return err
	}
	fmt.Fprintf(&sb.buf, "\tm.ProjectOr(%s.%s, %s)\n", recv, slotName, fbView)
	return nil
}

func (sb *subBlockBuilder) emitNativeElement(el *ElementNode, wSpec WidgetSpec, isSingleRoot bool) error {
	rt := sb.gc.rtPkg
	recv := sb.gc.comp.Receiver
	if strings.HasPrefix(wSpec.SchemaExpr, "schema.") {
		sb.gc.needsSchema = true
	}
	sb.gc.recordPkgImport(wSpec.NeedsPkg)

	isContainer := len(el.Children) > 0 || len(el.NamedSlots) > 0
	pLine := preambleLine(sb.gc.emitInlineLoopCaptures(sb.loops))

	var (
		baseClassVars     []string
		condClassVars     []string
		condBits          []condBitExpr
		layAccum          = newLayoutAccum()
		testIDLit         string
		transExprs        []string
		tweenSpecs        map[string]compiledTweenAttr
		reactiveProps     map[string]AttrDecl
		modelProps        map[string]bool
		containerHiddenIn string
		leafStaticHidden  string
		leafDynHiddenAttr *AttrDecl
		needsField        bool
		needsLocal        = len(wSpec.DefaultProps) > 0
	)

	// Pre-scan @tween:<prop> directives and validate compatibility with target properties.
	for i := range el.Attrs {
		a := &el.Attrs[i]
		switch a.Kind {
		case AttrModel:
			if modelProps == nil {
				modelProps = make(map[string]bool, 2)
			}
			modelProps[strings.ToLower(a.Name)] = true
		case AttrExpr:
			if reactiveProps == nil {
				reactiveProps = make(map[string]AttrDecl, 4)
			}
			reactiveProps[a.Name] = *a
		case AttrTween:
			if tweenSpecs == nil {
				tweenSpecs = make(map[string]compiledTweenAttr, 2)
			}
			if _, dup := tweenSpecs[a.Name]; dup {
				return fmt.Errorf("%s:%d: duplicate @tween:%s on <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			ct, err := sb.gc.compileTweenAttr(*a, el.Tag)
			if err != nil {
				return err
			}
			tweenSpecs[a.Name] = ct
			needsField = true
		}
	}
	for propName, ct := range tweenSpecs {
		if modelProps[strings.ToLower(propName)] {
			return fmt.Errorf("%s:%d: cannot combine two-way model:%s with @tween:%s on <%s>",
				sb.gc.file.Filename, ct.line, propName, propName, el.Tag)
		}
		if _, hasExpr := reactiveProps[propName]; !hasExpr {
			return fmt.Errorf("%s:%d: @tween:%s requires a reactive %s={...} binding on <%s>",
				sb.gc.file.Filename, ct.line, propName, propName, el.Tag)
		}
	}

	// Pass 1: classify classes, folded layout, visibility, and whether NodeID is needed
	// in WatchBlock (struct field), only during Mount (stack local), or discarded.
	for i := range el.Attrs {
		a := &el.Attrs[i]
		switch a.Kind {
		case AttrRef, AttrModel, AttrEvent:
			needsLocal = true
		case AttrTween:
			// validated in pre-scan
		case AttrTransition:
			te, err := sb.compileTransitionAttr(*a)
			if err != nil {
				return err
			}
			transExprs = append(transExprs, te)
			needsLocal = true
		case AttrClassCond:
			clsVar, ok := sb.gc.styleVars[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: undefined <style> class %q in class:%s", sb.gc.file.Filename, a.Pos.Line, a.Name, a.Name)
			}
			condClassVars = append(condClassVars, clsVar)
			condBits = append(condBits, condBitExpr{expr: sb.rewriteWatchExpr(a.Value), line: a.Pos.Line})
			needsField = true
		case AttrRawProp:
			return fmt.Errorf("%s:%d: raw:%s is only valid on Go component struct fields, not native widget <%s>",
				sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
		default:
			if a.Kind == AttrExpr && (a.Name == "minWidth" || a.Name == "minHeight" || a.Name == "focusMode" || a.Name == "mouseFilter") {
				sb.gc.needsStyle = true
				needsField = true
				continue
			}
			if layAccum.addAttr(*a, sb.mountLets, sb.loops) {
				continue
			}
			switch a.Name {
			case "class":
				for _, cn := range strings.Fields(a.Value) {
					clsVar, ok := sb.gc.styleVars[cn]
					if !ok {
						return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, cn)
					}
					baseClassVars = append(baseClassVars, clsVar)
				}
			case "testID":
				testIDLit = a.Value
				needsLocal = true
			case "hidden":
				if isContainer {
					if a.Kind == AttrExpr {
						expr := sb.rewriteMountExpr(a.Value)
						containerHiddenIn = fmt.Sprintf("%s.Fn(func() bool {\n%s//line %s:%d\n\t\treturn %s\n\t})",
							rt, pLine, sb.gc.file.Filename, a.Pos.Line, expr)
					} else {
						containerHiddenIn = fmt.Sprintf("%s.V(%s)", rt, a.Value)
					}
					needsLocal = true
				} else if a.Kind == AttrExpr {
					leafDynHiddenAttr = a
					needsField = true
				} else {
					leafStaticHidden = a.Value
					needsLocal = true
				}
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
					needsField = true
				} else {
					needsLocal = true
				}
			}
		}
	}

	if isSingleRoot && len(condBits) > 16 {
		return fmt.Errorf("%s:%d: root widget <%s> exceeds 16 dynamic class:* conditions (%d)", sb.gc.file.Filename, el.Pos.Line, el.Tag, len(condBits))
	}
	if !isSingleRoot && len(condBits) > 64 {
		return fmt.Errorf("%s:%d: widget <%s> exceeds 64 dynamic class:* conditions (%d)", sb.gc.file.Filename, el.Pos.Line, el.Tag, len(condBits))
	}

	hasDynClass := len(condBits) > 0
	var baseClsExpr, condClsExpr, comboTableExpr string
	if hasDynClass {
		comboTableExpr = sb.gc.hoistClassComboTable(baseClassVars, condClassVars)
	}
	if !hasDynClass || isSingleRoot || comboTableExpr == "" {
		baseClsExpr = sb.gc.hoistClassSlice(baseClassVars)
		condClsExpr = sb.gc.hoistCondClassSlice(condClassVars)
	} else {
		baseClsExpr = "nil"
		condClsExpr = "nil"
	}
	forceStyleInCall := isSingleRoot || !isContainer || hasDynClass || baseClsExpr != "nil" || len(baseClassVars) > 0
	layExpr, hasLayout := sb.gc.finishLayoutExpr(layAccum, forceStyleInCall || !layAccum.isEmpty())

	var nRef string
	var assignPrefix string
	if needsField {
		idx := sb.nodeCount
		sb.nodeCount++
		nRef = fmt.Sprintf("%s.n%d", sb.blockVar, idx)
		assignPrefix = nRef + " = "
	} else if needsLocal {
		idx := sb.localNodeCount
		sb.localNodeCount++
		nRef = fmt.Sprintf("_n%d", idx)
		assignPrefix = nRef + " := "
	}

	// Pass 2: emit single-pass element creation (fusing static classes, layout, and root Mods).
	switch {
	case isSingleRoot && !isContainer:
		initCls, initLay := baseClsExpr, layExpr
		if hasDynClass {
			initCls, initLay = "nil", "style.LayoutSpec{}"
		}
		fmt.Fprintf(&sb.buf, "\t%sm.ElemLeafRoot(&%s.BlockHead, %s, %s, %s, %s.Mods, %v)\n",
			assignPrefix, sb.blockVar, wSpec.SchemaExpr, initCls, initLay, recv, hasDynClass)
	case isSingleRoot && isContainer:
		initCls, initLay := baseClsExpr, layExpr
		if hasDynClass {
			initCls, initLay = "nil", "style.LayoutSpec{}"
		}
		fmt.Fprintf(&sb.buf, "\t%sm.ElemBeginRoot(&%s.BlockHead, %s, %s, %s, %s.Mods, %v)\n",
			assignPrefix, sb.blockVar, wSpec.SchemaExpr, initCls, initLay, recv, hasDynClass)
	case !isContainer:
		initCls, initLay := baseClsExpr, layExpr
		if hasDynClass {
			initCls, initLay = "nil", "style.LayoutSpec{}"
		}
		fmt.Fprintf(&sb.buf, "\t%sm.ElemLeaf(%s, %s, %s)\n",
			assignPrefix, wSpec.SchemaExpr, initCls, initLay)
	default:
		if hasDynClass || (baseClsExpr == "nil" && !hasLayout) {
			fmt.Fprintf(&sb.buf, "\t%sm.ElemBegin(%s)\n", assignPrefix, wSpec.SchemaExpr)
		} else {
			fmt.Fprintf(&sb.buf, "\t%sm.ElemBeginStyled(%s, %s, %s)\n",
				assignPrefix, wSpec.SchemaExpr, baseClsExpr, layExpr)
		}
	}

	if hasDynClass {
		ci := len(sb.classSyncs)
		sb.classSyncs = append(sb.classSyncs, classWatchSync{
			nodeField:      nRef,
			prevField:      fmt.Sprintf("%s.prevClass%d", sb.blockVar, ci),
			maskType:       pickCondMaskType(len(condBits), isSingleRoot),
			baseThemeExpr:  wSpec.SchemaExpr + ".BaseTheme",
			baseClsExpr:    baseClsExpr,
			condClsExpr:    condClsExpr,
			comboTableExpr: comboTableExpr,
			layoutExpr:     layExpr,
			isRoot:         isSingleRoot,
			conds:          condBits,
		})
	}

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
			fmt.Fprintf(&sb.buf, "\t%s.SetStatic(m, %s, %s, %s)\n", rt, nRef, propExpr, wSpec.DefaultProps[propExpr])
		}
	}

	if testIDLit != "" {
		if isSingleRoot {
			fmt.Fprintf(&sb.buf, "\tm.SetDefaultTestID(%s, %q, %s.Mods)\n", nRef, testIDLit, recv)
		} else {
			fmt.Fprintf(&sb.buf, "\tm.Host().SetTestID(%s, %q)\n", nRef, testIDLit)
		}
	}
	for _, te := range transExprs {
		if isSingleRoot {
			fmt.Fprintf(&sb.buf, "\tif %s.Mods.Transition.IsZero() {\n\t\tm.BindTransition(%s, %s)\n\t}\n", recv, nRef, te)
		} else {
			fmt.Fprintf(&sb.buf, "\tm.BindTransition(%s, %s)\n", nRef, te)
		}
	}
	if leafStaticHidden != "" {
		fmt.Fprintf(&sb.buf, "\tm.Host().SetVisible(%s, !(%s))\n", nRef, leafStaticHidden)
	}
	if leafDynHiddenAttr != nil {
		prevIdx := len(sb.bindings)
		sb.bindings = append(sb.bindings, flatWatchBinding{
			nodeField: nRef,
			prevField: fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
			goType:    "bool",
			expr:      sb.rewriteWatchExpr(leafDynHiddenAttr.Value),
			line:      leafDynHiddenAttr.Pos.Line,
			isHidden:  true,
		})
	}

	// Pass 3: emit refs, models, events, static widget props, and dynamic prop bindings in source order.
	for _, a := range el.Attrs {
		switch a.Kind {
		case AttrRef:
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, a.Pos.Line)
			fmt.Fprintf(&sb.buf, "\tm.BindControlRef(%s, %s)\n", sb.rewriteMountExpr(a.Value), nRef)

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
			fmt.Fprintf(&sb.buf, "\t%s.BindModel(m, %s, %s, %s)\n", rt, nRef, mpVar, sb.gc.wrapModelArg(sb.rewriteMountExpr(a.Value)))

		case AttrEvent:
			evSpec, ok := sb.gc.cat.LookupWidgetEvent(a.Name)
			if !ok {
				return fmt.Errorf("%s:%d: unknown event @%s on <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			if strings.HasPrefix(evSpec.SchemaExpr, "schema.") || strings.HasPrefix(evSpec.PayloadType, "schema.") {
				sb.gc.needsSchema = true
			}
			sb.gc.recordPkgImport(evSpec.NeedsPkg)
			expr := sb.rewriteMountExpr(a.Value)
			if evSpec.IsAction {
				fmt.Fprintf(&sb.buf, "\t%s.OnAction(m, %s, %s, func() {\n%s//line %s:%d\n\t\t%s\n\t})\n",
					rt, nRef, evSpec.SchemaExpr, pLine, sb.gc.file.Filename, a.Pos.Line, expr)
			} else {
				body := replaceDollarEvent(expr, "_ev")
				fmt.Fprintf(&sb.buf, "\t%s.On(m, %s, %s, func(_ev %s) {\n\t\t_ = _ev\n%s//line %s:%d\n\t\t%s\n\t})\n",
					rt, nRef, evSpec.SchemaExpr, evSpec.PayloadType, pLine, sb.gc.file.Filename, a.Pos.Line, body)
			}

		case AttrTransition, AttrTween, AttrClassCond, AttrRawProp:
			// handled in Pass 1/2

		default:
			switch a.Name {
			case "class", "testID", "hidden", "expand", "flex", "clip", "preset":
				// handled in Pass 1/2
			case "mouseFilter":
				if a.Kind == AttrExpr {
					prevIdx := len(sb.bindings)
					sb.bindings = append(sb.bindings, flatWatchBinding{
						nodeField:    nRef,
						prevField:    fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
						goType:       "style.MouseFilter",
						expr:         sb.rewriteWatchExpr(a.Value),
						line:         a.Pos.Line,
						initApplyFmt: "_host.SetLayout(%s, style.LayoutSpec{Mask: style.LayoutHasMouseFilter, MouseFilter: %s})",
					})
				}
			case "minWidth", "minHeight":
				if a.Kind == AttrExpr {
					initFmt := "_host.SetLayout(%s, style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.Vec2{X: %s}})"
					if a.Name == "minHeight" {
						initFmt = "_host.SetLayout(%s, style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.Vec2{Y: %s}})"
					}
					var twFmt string
					if ct, isTweened := tweenSpecs[a.Name]; isTweened {
						twFmt = ct.tweenExprFmt
					}
					prevIdx := len(sb.bindings)
					sb.bindings = append(sb.bindings, flatWatchBinding{
						nodeField:    nRef,
						prevField:    fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
						goType:       "float32",
						expr:         "float32(" + sb.rewriteWatchExpr(a.Value) + ")",
						line:         a.Pos.Line,
						initApplyFmt: initFmt,
						tweenExprFmt: twFmt,
					})
				}
			case "focusMode":
				if a.Kind == AttrExpr {
					prevIdx := len(sb.bindings)
					sb.bindings = append(sb.bindings, flatWatchBinding{
						nodeField:    nRef,
						prevField:    fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
						goType:       "style.FocusMode",
						expr:         sb.rewriteWatchExpr(a.Value),
						line:         a.Pos.Line,
						initApplyFmt: "_host.SetLayout(%s, style.LayoutSpec{Mask: style.LayoutHasFocusMode, FocusMode: %s})",
					})
				}
			default:
				pSpec, _ := sb.gc.cat.LookupWidgetProp(a.Name)
				if a.Kind == AttrExpr {
					prevIdx := len(sb.bindings)
					var twFmt string
					if ct, isTweened := tweenSpecs[a.Name]; isTweened {
						twFmt = ct.tweenExprFmt
					}
					sb.bindings = append(sb.bindings, flatWatchBinding{
						nodeField:    nRef,
						prevField:    fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
						goType:       pSpec.GoType,
						expr:         sb.rewriteWatchExpr(a.Value),
						line:         a.Pos.Line,
						spec:         pSpec,
						tweenExprFmt: twFmt,
					})
				} else {
					lit := formatStaticLiteral(a, pSpec.GoType)
					fmt.Fprintf(&sb.buf, "\t%s.SetStatic(m, %s, %s, %s)\n", rt, nRef, pSpec.SchemaExpr, lit)
				}
			}
		}
	}

	if !isContainer {
		return nil
	}

	for _, ns := range el.NamedSlots {
		subSlotExpr, ok := wSpec.NamedSubSlot[ns.Name]
		if !ok {
			return fmt.Errorf("%s:%d: native widget <%s> has no named sub-slot <:%s>", sb.gc.file.Filename, ns.Line, el.Tag, ns.Name)
		}
		subSlotExpr = sb.gc.qualifyRuntimeExpr(subSlotExpr)
		fmt.Fprintf(&sb.buf, "\t_prevSub := m.SubSlotBegin(%s)\n", subSlotExpr)
		savedSlotScope := sb.snapshotLexicalLetScope()
		for _, ch := range ns.Content {
			if err := sb.emitNode(ch); err != nil {
				return err
			}
		}
		sb.restoreLexicalLetScope(savedSlotScope)
		sb.buf.WriteString("\tm.SubSlotEnd(_prevSub)\n")
	}

	if containerHiddenIn != "" {
		childView, err := sb.gc.emitSubBlockView(el.Children, sb.loops, sb.childLetScope(""), true, sb.subDecls)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb.buf, "\tm.MountHiddenChildren(%s, %s, %s)\n", nRef, containerHiddenIn, childView)
	} else {
		savedChildScope := sb.snapshotLexicalLetScope()
		for _, ch := range el.Children {
			if err := sb.emitNode(ch); err != nil {
				return err
			}
		}
		sb.restoreLexicalLetScope(savedChildScope)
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
		layAccum     = newLayoutAccum()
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
	pLine := preambleLine(preamble)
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
			expr := sb.rewriteMountExpr(a.Value)
			extConds = append(extConds, fmt.Sprintf("%s.CondClass{Class: %s, When: %s.Fn(func() bool {\n%s//line %s:%d\n\t\treturn %s\n\t})}",
				rt, clsVar, rt, pLine, sb.gc.file.Filename, a.Pos.Line, expr))
		case a.Name == "testID":
			modsFields = append(modsFields, fmt.Sprintf("TestID: %q", a.Value))
		case a.Name == "tooltip":
			recordMod("tooltip", a.Pos.Line)
			if a.Kind == AttrExpr {
				expr := sb.rewriteMountExpr(a.Value)
				modsFields = append(modsFields, fmt.Sprintf("Tooltip: %s.Fn(func() string {\n%s//line %s:%d\n\t\treturn %s\n\t})",
					rt, pLine, sb.gc.file.Filename, a.Pos.Line, expr))
			} else {
				modsFields = append(modsFields, fmt.Sprintf("Tooltip: %s.V(%q)", rt, a.Value))
			}
		case a.Name == "hidden":
			if a.Kind == AttrExpr {
				expr := sb.rewriteMountExpr(a.Value)
				modsFields = append(modsFields, fmt.Sprintf("Hidden: %s.Fn(func() bool {\n%s//line %s:%d\n\t\treturn %s\n\t})",
					rt, pLine, sb.gc.file.Filename, a.Pos.Line, expr))
			} else {
				modsFields = append(modsFields, fmt.Sprintf("Hidden: %s.V(%s)", rt, a.Value))
			}
		case a.Name == "expand" || a.Name == "flex" || a.Name == "clip" || a.Name == "minWidth" || a.Name == "minHeight" || a.Name == "focusMode" || a.Name == "preset" || a.Name == "mouseFilter":
			recordMod(a.Name, a.Pos.Line)
			layAccum.addAttr(a, sb.mountLets, sb.loops)
		case a.Kind == AttrTransition:
			te, err := sb.compileTransitionAttr(a)
			if err != nil {
				return err
			}
			modsFields = append(modsFields, "Transition: "+te)

		case a.Kind == AttrTween:
			return fmt.Errorf("%s:%d: @tween:%s is only valid on native host widgets, not component <%s>",
				sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)

		case a.Kind == AttrRawProp:
			expr := sb.rewriteMountExpr(strings.TrimSpace(a.Value))
			fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr))

		case a.Kind == AttrModel:
			if hasPeerSig && !peerSig.HasEmbeddedFields {
				if pDecl, ok := peerSig.Params[a.Name]; !ok || pDecl.Kind != ParamModel {
					return fmt.Errorf("%s:%d: component <%s> has no 'model %s' two-way parameter",
						sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
				}
			}
			fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, sb.gc.wrapModelArg(sb.rewriteMountExpr(a.Value))))

		case a.Kind == AttrEvent:
			evField, err := sb.emitCustomComponentEventField(el, a, peerSig, hasPeerSig, preamble)
			if err != nil {
				return err
			}
			fields = append(fields, evField)

		case a.Kind == AttrExpr:
			trimmed := strings.TrimSpace(a.Value)
			isDirect := sb.gc.isAlreadyInExpr(trimmed)
			var pDecl ParamDecl
			var hasParam bool
			if hasPeerSig {
				pDecl, hasParam = peerSig.Params[a.Name]
				if !hasParam && !peerSig.HasEmbeddedFields {
					return fmt.Errorf("%s:%d: component <%s> has no input or field %q",
						sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
				}
				if !isDirect && hasParam && (pDecl.Kind == ParamSlot || pDecl.Kind == ParamOut || pDecl.Kind == ParamModel || pDecl.Kind == ParamRawField) {
					isDirect = true
				}
			}
			expr := sb.rewriteMountExpr(trimmed)
			if isDirect {
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr))
			} else if hasParam && pDecl.Kind == ParamIn {
				if targetType, ok := sb.gc.resolvePeerPropType(pDecl.TypeExpr, peerSig, el.TypeArgs); ok {
					fields = append(fields, fmt.Sprintf("%s: %s.LazyProp(m, func() %s {\n%s//line %s:%d\n\t\treturn %s\n\t})",
						a.Name, rt, targetType, pLine, sb.gc.file.Filename, a.Pos.Line, expr))
					continue
				}
				sb.gc.livePropCounter++
				lpVar := fmt.Sprintf("_lp%d", sb.gc.livePropCounter)
				fmt.Fprintf(&sb.buf, "//line %s:%d\n\t%s := %s.NewLiveProp(m, %s)\n", sb.gc.file.Filename, a.Pos.Line, lpVar, rt, expr)
				sb.liveProps = append(sb.liveProps, livePropSync{sigVar: lpVar, expr: sb.rewriteWatchExpr(trimmed), line: a.Pos.Line})
				fields = append(fields, fmt.Sprintf("%s: %s.S(%s)", a.Name, rt, lpVar))
			} else {
				sb.gc.livePropCounter++
				lpVar := fmt.Sprintf("_lp%d", sb.gc.livePropCounter)
				fmt.Fprintf(&sb.buf, "//line %s:%d\n\t%s := %s.NewLiveProp(m, %s)\n", sb.gc.file.Filename, a.Pos.Line, lpVar, rt, expr)
				sb.liveProps = append(sb.liveProps, livePropSync{sigVar: lpVar, expr: sb.rewriteWatchExpr(trimmed), line: a.Pos.Line})
				fields = append(fields, fmt.Sprintf("%s: %s.S(%s)", a.Name, rt, lpVar))
			}

		default:
			lit := formatUntypedStaticLiteral(a)
			if hasPeerSig {
				pDecl, ok := peerSig.Params[a.Name]
				if !ok && !peerSig.HasEmbeddedFields {
					return fmt.Errorf("%s:%d: component <%s> has no input or field %q",
						sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
				}
				if ok && pDecl.Kind == ParamRawField {
					fields = append(fields, fmt.Sprintf("%s: %s", a.Name, lit))
					continue
				}
			}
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
		chView, err := sb.gc.emitSubBlockView(el.Children, sb.loops, sb.childLetScope(""), false, sb.subDecls)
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
				argType, ok := sb.gc.resolvePeerPropType(pDecl.SlotArgType, peerSig, el.TypeArgs)
				if !ok {
					argType = substituteTypeParams(pDecl.SlotArgType, peerSig.TypeParamNames, el.TypeArgs)
				}
				nsView, err := sb.gc.emitSubBlockView(ns.Content, filterShadowedLoops(sb.loops, ns.LetVar), sb.childLetScope(ns.LetVar), false, sb.subDecls)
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
		nsView, err := sb.gc.emitSubBlockView(ns.Content, sb.loops, sb.childLetScope(""), false, sb.subDecls)
		if err != nil {
			return err
		}
		fields = append(fields, fmt.Sprintf("%s: %s", ns.Name, nsView))
	}

	if len(extClasses) > 0 {
		clsExpr := sb.gc.hoistClassSlice(extClasses)
		modsFields = append(modsFields, "Classes: "+clsExpr)
	}
	if len(extConds) > 0 {
		modsFields = append(modsFields, "CondClasses: []"+rt+".CondClass{"+strings.Join(extConds, ", ")+"}")
	}
	if !layAccum.isEmpty() {
		layExpr, _ := sb.gc.finishLayoutExpr(layAccum, true)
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
	expr := sb.rewriteMountExpr(trimmed)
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
				return fmt.Sprintf("\n\t\t%s: func() {\n%s//line %s:%d\n\t\t\t%s\n\t\t}",
					a.Name, preambleLine(preamble), sb.gc.file.Filename, a.Pos.Line, expr), nil
			}
			return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
		}

		argType, ok := sb.gc.resolvePeerPropType(pDecl.OutArgType, peerSig, el.TypeArgs)
		if !ok {
			argType = substituteTypeParams(pDecl.OutArgType, peerSig.TypeParamNames, el.TypeArgs)
		}
		if strings.HasPrefix(argType, "schema.") {
			sb.gc.needsSchema = true
		} else if strings.HasPrefix(argType, "style.") {
			sb.gc.needsStyle = true
		} else if strings.HasPrefix(argType, "richtext.") {
			sb.gc.needsRichText = true
		}
		if hasDollarEvent || isCallOrStmtExpr(expr) {
			body := replaceDollarEvent(expr, "_ev")
			return fmt.Sprintf("\n\t\t%s: func(_ev %s) {\n\t\t\t_ = _ev\n%s//line %s:%d\n\t\t\t%s\n\t\t}",
				a.Name, argType, preambleLine(preamble), sb.gc.file.Filename, a.Pos.Line, body), nil
		}
		return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
	}

	if hasDollarEvent {
		return "", fmt.Errorf("%s:%d: on external component <%s>, pass a typed callback `func(ev T) { ... }` to @%s={...} instead of untyped $event",
			sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
	}
	if isCallOrStmtExpr(expr) {
		return fmt.Sprintf("\n\t\t%s: func() {\n%s//line %s:%d\n\t\t\t%s\n\t\t}",
			a.Name, preambleLine(preamble), sb.gc.file.Filename, a.Pos.Line, expr), nil
	}
	return fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr), nil
}
