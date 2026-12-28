package vet

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"github.com/gradii/gx/compiler"
)

func (a *analyzer) report(pos token.Pos, code, format string, args ...any) {
	absFile, dispFile, line, col := a.mapper.resolve(pos)
	if a.mapper.isIgnored(absFile, line, code) {
		return
	}
	key := fmt.Sprintf("%s:%d:%d:%s", absFile, line, col, code)
	if a.seen[key] {
		return
	}
	a.seen[key] = true
	a.diags = append(a.diags, Diagnostic{
		File:    dispFile,
		Line:    line,
		Col:     col,
		Code:    code,
		Message: fmt.Sprintf(format, args...),
	})
}

func (a *analyzer) checkCall(call *ast.CallExpr) {
	a.checkGX1001SetupRead(call)
	a.checkGX1002TrackedWrite(call)
	a.checkGX1003DIAndRenderHooks(call)
	a.checkGX1004TrackedAlloc(call)
	a.checkGX1006RepeaterKeyCall(call)
	a.checkGX1007SliceOrMapSignal(call)
	a.checkGX1008GoroutineUI(call)
	a.checkGX1009IgnoredMouseInteraction(call)
}

func (a *analyzer) checkCompositeLit(lit *ast.CompositeLit) {
	tv, ok := a.info.Types[lit]
	if !ok || tv.Type == nil {
		return
	}
	if !isNamedType(derefType(tv.Type), runtimePkgPath, "RepeaterConfig") {
		return
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "KeyFn" {
			a.checkKeyFuncExpr(kv.Value)
		}
	}
}

// --- GX1001: Direct reactive .Get() or fmt.* formatting during one-time roleSetup ---

func (a *analyzer) checkGX1001SetupRead(call *ast.CallExpr) {
	if a.readRole(call) != roleSetup {
		return
	}
	if a.insideNewLivePropSeed(call) {
		return
	}

	fn := a.callee(call)
	if fn == nil {
		return
	}

	// Case 1: direct `.Get()` call on Signal / Computed / LinkedSignal / ReadonlySignal / In / Model.
	if fn.Name() == "Get" && len(call.Args) == 0 {
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			if kind, ok := reactiveValueKind(a.info.Types[sel.X].Type); ok {
				a.report(call.Pos(), CodeSetupRead,
					"reactive %s.Get() read once during setup; pass a signal/closure or wrap in UntrackDo for an intentional snapshot",
					kind)
				return
			}
		}
	}

	// Case 2: passing a Signal / In / Model directly to fmt.Sprint* / fmt.Print* / fmt.Errorf.
	if fn.Pkg() != nil && fn.Pkg().Path() == "fmt" && isFmtStringerCall(fn.Name()) {
		for _, arg := range call.Args {
			if kind, ok := reactiveValueKind(a.info.Types[arg].Type); ok {
				a.report(arg.Pos(), CodeSetupRead,
					"reactive %s passed directly to fmt.%s during setup without .Get() inside a reactive closure",
					kind, fn.Name())
			}
		}
	}
}

func (a *analyzer) insideNewLivePropSeed(n ast.Node) bool {
	for cur := n; cur != nil; cur = a.parents[cur] {
		switch cur.(type) {
		case *ast.FuncLit, *ast.FuncDecl:
			return false
		}
		p := a.parents[cur]
		call, ok := p.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 || call.Args[1] != cur {
			continue
		}
		if a.isNewLivePropCall(call) {
			return true
		}
	}
	return false
}

func isFmtStringerCall(name string) bool {
	switch name {
	case "Sprint", "Sprintf", "Sprintln",
		"Print", "Printf", "Println",
		"Fprint", "Fprintf", "Fprintln",
		"Errorf":
		return true
	}
	return false
}

func reactiveValueKind(t types.Type) (string, bool) {
	if t == nil {
		return "", false
	}
	base := derefType(t)
	named, ok := types.Unalias(base).(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return "", false
	}
	pkgPath := named.Obj().Pkg().Path()
	name := named.Obj().Name()
	switch pkgPath {
	case signalsPkgPath:
		switch name {
		case "Signal", "Computed", "LinkedSignal", "ReadonlySignal", "SignalGetter":
			return name, true
		}
	case runtimePkgPath:
		switch name {
		case "In", "Model", "Getter":
			return name, true
		}
	}
	return "", false
}

// --- GX1002: Signal mutation or Out/Action emission inside read-only roleTracked ---

func (a *analyzer) checkGX1002TrackedWrite(call *ast.CallExpr) {
	if a.outerRole(call) != roleTracked {
		return
	}
	fn := a.callee(call)
	if fn == nil {
		return
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return
	}

	recvT := derefType(a.info.Types[sel.X].Type)
	named, ok := types.Unalias(recvT).(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return
	}
	pkgPath := named.Obj().Pkg().Path()
	typeName := named.Obj().Name()
	method := fn.Name()

	switch pkgPath {
	case signalsPkgPath:
		if (typeName == "Signal" || typeName == "LinkedSignal") && (method == "Set" || method == "Update") {
			if a.isLivePropExpr(sel.X) {
				return
			}
			a.report(call.Pos(), CodeTrackedWrite,
				"reactive write %s.%s inside read-only tracked computation (triggers NG0600 / render loop)",
				typeName, method)
		}
	case runtimePkgPath:
		if typeName == "Model" && method == "Set" {
			a.report(call.Pos(), CodeTrackedWrite,
				"reactive write Model.Set inside read-only tracked computation (triggers NG0600 / render loop)")
		} else if (typeName == "Out" || typeName == "Action") && method == "Emit" {
			a.report(call.Pos(), CodeTrackedWrite,
				"output emission %s.Emit inside read-only tracked computation; emit from an event handler or Effect instead",
				typeName)
		}
	}
}

func (a *analyzer) isLivePropExpr(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return a.liveProps[a.info.Uses[x]]
	case *ast.SelectorExpr:
		return a.liveProps[a.info.Uses[x.Sel]]
	}
	return false
}

// --- GX1003: Constructor-only DI or Ctx.After*Render outside roleSetup/roleFactory ---

func (a *analyzer) checkGX1003DIAndRenderHooks(call *ast.CallExpr) {
	r := a.outerRole(call)
	if r == roleUnknown {
		return
	}
	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != runtimePkgPath {
		return
	}
	recv := recvTypeName(fn)
	name := fn.Name()

	switch recv {
	case "Token":
		switch name {
		case "Provide", "ProvideFactory":
			if r == roleFactory {
				a.report(call.Pos(), CodeDIOutsideSetup,
					"Token.%s cannot register new DI providers inside a DI factory",
					name)
				return
			}
			if r != roleSetup {
				a.report(call.Pos(), CodeDIOutsideSetup,
					"constructor-only Token.%s called inside %s",
					name, r)
			}
		case "Inject", "TryInject", "InjectOr", "TryInjectSkipSelf", "TryInjectSelf":
			if r != roleSetup && r != roleFactory {
				a.report(call.Pos(), CodeDIOutsideSetup,
					"constructor-only Token.%s called inside %s; capture c.Injector() during setup and use Token.Resolve/TryResolve",
					name, r)
			}
		}

	case "Ctx":
		switch name {
		case "AfterNextRender", "AfterEveryRender", "AfterRenderEffect":
			if r != roleSetup {
				a.report(call.Pos(), CodeDIOutsideSetup,
					"constructor-only Ctx.%s called inside %s; register render hooks during component setup",
					name, r)
			}
		}
	}
}

// --- GX1004: Allocating stateful reactive primitives inside roleTracked ---

func (a *analyzer) checkGX1004TrackedAlloc(call *ast.CallExpr) {
	if a.outerRole(call) != roleTracked {
		return
	}
	// Exempt internal package runtime implementation helpers (e.g. MountWhenVal).
	if a.pkg != nil && a.pkg.Path() == runtimePkgPath {
		return
	}

	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil {
		return
	}
	pkgPath := fn.Pkg().Path()
	recv := recvTypeName(fn)
	name := fn.Name()

	switch pkgPath {
	case runtimePkgPath:
		switch recv {
		case "":
			switch name {
			case "Signal", "SliceSignal", "Computed", "LinkedSignal", "UseModel", "NewRef":
				a.report(call.Pos(), CodeTrackedAlloc,
					"runtime.%s allocates a new reactive primitive on every tracked evaluation; hoist it to setup",
					name)
			}
		case "Ctx":
			if name == "Effect" {
				a.report(call.Pos(), CodeTrackedAlloc,
					"Ctx.Effect registers a new side-effect on every tracked evaluation; hoist it to setup")
			}
		}

	case signalsPkgPath:
		switch recv {
		case "Runtime":
			switch name {
			case "NewSignal", "NewComputed", "NewLinkedSignal", "Effect":
				a.report(call.Pos(), CodeTrackedAlloc,
					"Runtime.%s allocates a new reactive primitive on every tracked evaluation; hoist it to setup",
					name)
			}
		case "":
			switch name {
			case "NewSignal", "NewComputed", "NewLinkedSignal":
				a.report(call.Pos(), CodeTrackedAlloc,
					"signals.%s allocates a new reactive primitive on every tracked evaluation; hoist it to setup",
					name)
			}
		}
	}
}

// --- GX1006: Constant or local-value-address key in ui.For / MountRepeater / .gx @for ---

func (a *analyzer) checkGX1006RepeaterKeyCall(call *ast.CallExpr) {
	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil {
		return
	}
	pkgPath := fn.Pkg().Path()
	recv := recvTypeName(fn)
	name := fn.Name()

	// 1. Pure-Go `ui.For(items, keyFn, rowFn)`
	if pkgPath == uiPkgPath && recv == "" && name == "For" && len(call.Args) >= 2 {
		a.checkKeyFuncExpr(call.Args[1])
		return
	}

	// 2. AOT-compiled `.gx` `@for (item of items; track expr)` inside `(*runtime.ForScope).Watch(func() { ... })`
	if pkgPath == runtimePkgPath && recv == "ForScope" && name == "Watch" && len(call.Args) == 1 {
		if lit, ok := ast.Unparen(call.Args[0]).(*ast.FuncLit); ok && lit.Body != nil {
			a.checkCompiledGXForWatch(lit.Body)
		}
	}
}

func (a *analyzer) checkKeyFuncExpr(expr ast.Expr) {
	expr = ast.Unparen(expr)
	switch fn := expr.(type) {
	case *ast.FuncLit:
		a.checkKeyFuncBody(fn.Type, fn.Body)
	case *ast.Ident:
		if obj, ok := a.info.Uses[fn].(*types.Func); ok {
			if decl, ok := a.decls[obj]; ok && decl.Body != nil {
				a.checkKeyFuncBody(decl.Type, decl.Body)
			}
		}
	case *ast.SelectorExpr:
		if obj, ok := a.info.Uses[fn.Sel].(*types.Func); ok {
			if decl, ok := a.decls[obj]; ok && decl.Body != nil {
				a.checkKeyFuncBody(decl.Type, decl.Body)
			}
		}
	}
}

func (a *analyzer) checkKeyFuncBody(ftype *ast.FuncType, body *ast.BlockStmt) {
	if ftype == nil || body == nil {
		return
	}
	var itemObj types.Object
	var itemByValue bool
	if ftype.Params != nil && len(ftype.Params.List) > 0 && len(ftype.Params.List[0].Names) > 0 {
		paramIdent := ftype.Params.List[0].Names[0]
		itemObj = a.info.Defs[paramIdent]
		if itemObj != nil && itemObj.Type() != nil {
			_, isPtr := types.Unalias(itemObj.Type()).(*types.Pointer)
			itemByValue = !isPtr
		}
	}

	var retExprs []ast.Expr
	ast.Inspect(body, func(n ast.Node) bool {
		if _, isNested := n.(*ast.FuncLit); isNested {
			return false
		}
		if ret, ok := n.(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			retExprs = append(retExprs, ret.Results[0])
		}
		return true
	})
	if len(retExprs) == 0 {
		return
	}

	allConst := true
	var firstConst string
	for _, re := range retExprs {
		tv, ok := a.info.Types[re]
		if !ok || tv.Value == nil {
			allConst = false
		} else if firstConst == "" {
			firstConst = tv.Value.String()
		}
		if varName, ok := a.takesAddrOfFuncLocalValue(re, itemObj, itemByValue, body); ok {
			a.report(re.Pos(), CodeBadRepeaterKey,
				"repeater keyFn takes address of local value variable %q, allocating a fresh pointer on every evaluation",
				varName)
		}
	}
	if allConst {
		a.report(retExprs[0].Pos(), CodeBadRepeaterKey,
			"repeater keyFn returns constant %s, which panics with duplicate keys (NG0955) when len > 1",
			firstConst)
	}
}

func (a *analyzer) checkCompiledGXForWatch(body *ast.BlockStmt) {
	for _, stmt := range body.List {
		rng, ok := stmt.(*ast.RangeStmt)
		if !ok || rng.Body == nil {
			continue
		}
		var localItemObj types.Object
		var itemByValue bool
		for _, inner := range rng.Body.List {
			asgn, ok := inner.(*ast.AssignStmt)
			if !ok || len(asgn.Lhs) != 1 || len(asgn.Rhs) != 1 {
				continue
			}
			// `item := _itemsN[_i]`
			if asgn.Tok == token.DEFINE {
				if id, ok := asgn.Lhs[0].(*ast.Ident); ok {
					if obj := a.info.Defs[id]; obj != nil && obj.Type() != nil {
						localItemObj = obj
						_, isPtr := types.Unalias(obj.Type()).(*types.Pointer)
						itemByValue = !isPtr
					}
				}
				continue
			}
			// `_keys[_i] = <trackExpr>`
			if asgn.Tok == token.ASSIGN {
				idx, ok := asgn.Lhs[0].(*ast.IndexExpr)
				if !ok {
					continue
				}
				keyIdent, ok := idx.X.(*ast.Ident)
				if !ok || keyIdent.Name != "_keys" {
					continue
				}
				rhs := asgn.Rhs[0]
				if tv, ok := a.info.Types[rhs]; ok && tv.Value != nil {
					a.report(rhs.Pos(), CodeBadRepeaterKey,
						"@for track expression evaluates to constant %s, which panics with duplicate keys (NG0955) when len > 1",
						tv.Value.String())
					continue
				}
				if varName, ok := a.takesAddrOfFuncLocalValue(rhs, localItemObj, itemByValue, rng.Body); ok {
					a.report(rhs.Pos(), CodeBadRepeaterKey,
						"@for track expression takes address of by-value loop variable %q, allocating a fresh pointer on every evaluation",
						varName)
				}
			}
		}
	}
}

func (a *analyzer) takesAddrOfFuncLocalValue(
	expr ast.Expr,
	paramObj types.Object,
	paramByValue bool,
	body *ast.BlockStmt,
) (string, bool) {
	un, ok := ast.Unparen(expr).(*ast.UnaryExpr)
	if !ok || un.Op != token.AND {
		return "", false
	}
	cur := ast.Unparen(un.X)
	for {
		switch x := cur.(type) {
		case *ast.Ident:
			obj := a.info.Uses[x]
			if obj == nil {
				return "", false
			}
			if paramByValue && obj == paramObj {
				return obj.Name(), true
			}
			if v, ok := obj.(*types.Var); ok && body != nil && v.Pos().IsValid() &&
				v.Pos() >= body.Lbrace && v.Pos() <= body.Rbrace {
				if _, isPtr := types.Unalias(v.Type()).(*types.Pointer); !isPtr {
					return v.Name(), true
				}
			}
			return "", false
		case *ast.SelectorExpr:
			sel := a.info.Selections[x]
			if sel != nil && sel.Indirect() {
				// Auto-dereferenced an inner pointer field (`&item.Ptr.Field`), so the address
				// points to heap memory rather than the local stack value copy.
				return "", false
			}
			cur = ast.Unparen(x.X)
		default:
			return "", false
		}
	}
}

// --- GX1007: Slice or Map Signal created without SliceSignal or SignalOptions{Equal: ...} ---

func (a *analyzer) checkGX1007SliceOrMapSignal(call *ast.CallExpr) {
	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil {
		return
	}
	pkgPath := fn.Pkg().Path()
	recv := recvTypeName(fn)
	name := fn.Name()

	var optsIdx int
	var callLabel string
	switch {
	case pkgPath == runtimePkgPath && recv == "" && name == "Signal":
		// Skip runtime.UseModel's internal generic fallback `Signal(c, defaultVal)` where T is a type parameter.
		optsIdx = 2
		callLabel = "runtime.Signal"
	case pkgPath == signalsPkgPath && recv == "Runtime" && name == "NewSignal":
		if a.pkg != nil && a.pkg.Path() == runtimePkgPath {
			// runtime.Signal / runtime.NewLiveProp delegate here with explicit or generic T.
			return
		}
		optsIdx = 1
		callLabel = "Runtime.NewSignal"
	case pkgPath == signalsPkgPath && recv == "" && name == "NewSignal":
		optsIdx = 2
		callLabel = "signals.NewSignal"
	default:
		return
	}

	valType := a.signalElemType(call)
	if valType == nil {
		return
	}
	// Type parameters (`T`) are not concrete slice/map allocations at the call site.
	if _, isTP := types.Unalias(valType).(*types.TypeParam); isTP {
		return
	}
	var containerKind string
	switch valType.Underlying().(type) {
	case *types.Slice:
		containerKind = "slice"
	case *types.Map:
		containerKind = "map"
	default:
		return
	}

	if len(call.Args) > optsIdx {
		if a.signalOptionsHasEqual(call.Args[optsIdx]) {
			return
		}
	}

	if containerKind == "map" {
		a.report(call.Pos(), CodeSliceNoEqual,
			"%s on map type %s without custom Equal comparator; pass signals.SignalOptions{Equal: ...}",
			callLabel, types.TypeString(valType, types.RelativeTo(a.pkg)))
		return
	}
	a.report(call.Pos(), CodeSliceNoEqual,
		"%s on slice type %s without custom Equal comparator; use runtime.SliceSignal or pass signals.SignalOptions{Equal: ...}",
		callLabel, types.TypeString(valType, types.RelativeTo(a.pkg)))
}

func (a *analyzer) signalElemType(call *ast.CallExpr) types.Type {
	tv, ok := a.info.Types[call]
	if !ok || tv.Type == nil {
		return nil
	}
	named, ok := types.Unalias(derefType(tv.Type)).(*types.Named)
	if !ok || named.TypeArgs().Len() != 1 {
		return nil
	}
	return named.TypeArgs().At(0)
}

func (a *analyzer) signalOptionsHasEqual(optArg ast.Expr) bool {
	lit, ok := ast.Unparen(optArg).(*ast.CompositeLit)
	if !ok {
		// Non-literal SignalOptions variable/helper result: assume caller populated options intentionally.
		return true
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			// Positional struct literal `SignalOptions[T]{equalFn, ...}`
			if len(lit.Elts) > 0 && !isNilIdent(lit.Elts[0]) {
				return true
			}
			continue
		}
		if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Equal" && !isNilIdent(kv.Value) {
			return true
		}
	}
	return false
}

func isNilIdent(e ast.Expr) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	return ok && id.Name == "nil"
}

// --- GX1008: Direct off-thread Signal / Host / ControlHandle access inside roleGoroutine ---

func (a *analyzer) checkGX1008GoroutineUI(call *ast.CallExpr) {
	if a.outerRole(call) != roleGoroutine {
		return
	}
	goFn := a.enclosingGoroutineFunc(call)
	if goFn == nil {
		return
	}
	fn := a.callee(call)
	if fn == nil {
		return
	}

	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return
	}

	// `(*signals.Runtime).ScheduleAsync(fn)` is the sanctioned thread-safe wakeup bridge,
	// and `c.Runtime().ScheduleAsync(fn)` / `tree.Runtime().ScheduleAsync(fn)` read write-once
	// immutable pointers strictly to dispatch ScheduleAsync.
	if fn.Pkg() != nil && fn.Pkg().Path() == signalsPkgPath && recvTypeName(fn) == "Runtime" && fn.Name() == "ScheduleAsync" {
		return
	}
	if fn.Pkg() != nil && fn.Pkg().Path() == runtimePkgPath &&
		(recvTypeName(fn) == "Ctx" || recvTypeName(fn) == "Tree") &&
		fn.Name() == "Runtime" && a.isChainedIntoScheduleAsync(call) {
		return
	}

	targetDesc, ok := mainThreadOnlyReceiverKind(a.info.Types[sel.X].Type)
	if !ok {
		return
	}

	// Exempt only isolated signals.Runtime / Signal instances created from `signals.NewRuntime()`
	// inside this goroutine itself (never local aliases of main-thread signals or handles).
	if a.isSignalsNewRuntimeCall(sel.X) {
		return
	}
	if rootObj := a.rootObjectOfExpr(sel.X); rootObj != nil && a.goroutineOwner[rootObj] == goFn {
		return
	}

	a.report(call.Pos(), CodeGoroutineUI,
		"%s.%s accessed directly from a background goroutine; marshal onto the UI thread via Runtime().ScheduleAsync",
		targetDesc, fn.Name())
}

func (a *analyzer) isChainedIntoScheduleAsync(call *ast.CallExpr) bool {
	var cur ast.Node = call
	for {
		p := a.parents[cur]
		if par, ok := p.(*ast.ParenExpr); ok {
			cur = par
			continue
		}
		outerSel, ok := p.(*ast.SelectorExpr)
		if !ok || ast.Unparen(outerSel.X) != ast.Unparen(call) || outerSel.Sel.Name != "ScheduleAsync" {
			return false
		}
		var selNode ast.Node = outerSel
		for {
			p2 := a.parents[selNode]
			if par2, ok := p2.(*ast.ParenExpr); ok {
				selNode = par2
				continue
			}
			outerCall, ok := p2.(*ast.CallExpr)
			return ok && ast.Unparen(outerCall.Fun) == outerSel
		}
	}
}

func mainThreadOnlyReceiverKind(t types.Type) (string, bool) {
	if t == nil {
		return "", false
	}
	base := derefType(t)
	named, ok := types.Unalias(base).(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return "", false
	}
	pkgPath := named.Obj().Pkg().Path()
	name := named.Obj().Name()

	switch pkgPath {
	case signalsPkgPath:
		switch name {
		case "Signal", "Computed", "LinkedSignal", "ReadonlySignal", "SignalGetter", "Runtime":
			return name, true
		}
	case runtimePkgPath:
		switch name {
		case "In", "Model", "Out", "Action", "Ctx", "Tree", "Assembler",
			"Host", "ControlHandle", "Focusable", "Scrollable", "Measurable", "Ref":
			return name, true
		}
	}
	return "", false
}

func (a *analyzer) rootObjectOfExpr(e ast.Expr) types.Object {
	cur := ast.Unparen(e)
	for {
		switch x := cur.(type) {
		case *ast.Ident:
			return a.info.Uses[x]
		case *ast.SelectorExpr:
			// If `u.count` is accessed, root is `u`; if `pkg.GlobalSig` is accessed, `x.X` is `*types.PkgName` so return `x.Sel`.
			if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
				if _, isPkg := a.info.Uses[id].(*types.PkgName); isPkg {
					return a.info.Uses[x.Sel]
				}
			}
			cur = ast.Unparen(x.X)
		case *ast.StarExpr:
			cur = ast.Unparen(x.X)
		case *ast.IndexExpr:
			cur = ast.Unparen(x.X)
		default:
			return nil
		}
	}
}

func isPosInsideFuncBody(pos token.Pos, fn ast.Node) bool {
	if !pos.IsValid() {
		return false
	}
	var body *ast.BlockStmt
	switch f := fn.(type) {
	case *ast.FuncLit:
		body = f.Body
	case *ast.FuncDecl:
		body = f.Body
	}
	return body != nil && pos >= body.Lbrace && pos <= body.Rbrace
}

// --- GX1009: Explicit mouseFilter="ignore" conflicting with pointer events, tooltip, or click focus ---

const stylePkgPath = "github.com/gradii/gx/style"

func isGXPointerEventName(name string) bool {
	switch name {
	case "Click", "DoubleClick", "RightClick", "PointerEnter", "PointerExit", "PointerMove", "Wheel":
		return true
	}
	return false
}

func isElemPointerMethodName(name string) (evLabel string, ok bool) {
	switch name {
	case "OnClick", "OnDoubleClick", "OnRightClick", "OnPointerEnter", "OnPointerExit", "OnPointerMove", "OnWheel":
		return "." + name + "(...)", true
	}
	return "", false
}

func checkGX1009Files(mapper *posMapper, cat *compiler.Catalog, files []parsedGXFile) []Diagnostic {
	if len(files) == 0 {
		return nil
	}
	var out []Diagnostic
	seen := make(map[string]bool)

	emit := func(f parsedGXFile, pos compiler.Pos, elLine, mfLine int, msg string) {
		line := pos.Line
		col := pos.Col
		if line < 1 {
			line = elLine
		}
		if line < 1 {
			line = 1
		}
		if col < 1 {
			col = 1
		}
		if mapper.isIgnored(f.absPath, line, CodeIgnoredMouseInteraction) ||
			mapper.isIgnored(f.absPath, elLine, CodeIgnoredMouseInteraction) ||
			mapper.isIgnored(f.absPath, mfLine, CodeIgnoredMouseInteraction) {
			return
		}
		key := fmt.Sprintf("%s:%d:%d", f.absPath, line, col)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Diagnostic{
			File:    f.displayPath,
			Line:    line,
			Col:     col,
			Code:    CodeIgnoredMouseInteraction,
			Message: msg,
		})
	}

	var walkNodes func(f parsedGXFile, nodes []compiler.Node)
	walkNodes = func(f parsedGXFile, nodes []compiler.Node) {
		for _, n := range nodes {
			switch tn := n.(type) {
			case *compiler.ElementNode:
				checkElementGX1009(f, cat, tn, emit)
				for _, ns := range tn.NamedSlots {
					walkNodes(f, ns.Content)
				}
				walkNodes(f, tn.Children)
			case *compiler.IfNode:
				for _, br := range tn.Branches {
					walkNodes(f, br.Body)
				}
				walkNodes(f, tn.ElseBody)
			case *compiler.SwitchNode:
				for _, cs := range tn.Cases {
					walkNodes(f, cs.Body)
				}
				walkNodes(f, tn.DefaultBody)
			case *compiler.ForNode:
				walkNodes(f, tn.Body)
				walkNodes(f, tn.EmptyBody)
			case *compiler.KeyNode:
				walkNodes(f, tn.Body)
			}
		}
	}

	for _, f := range files {
		if f.ast == nil {
			continue
		}
		for i := range f.ast.Components {
			walkNodes(f, f.ast.Components[i].Body)
		}
	}
	return out
}

func isStaticMouseIgnoreAttr(a compiler.AttrDecl) bool {
	if a.Name != "mouseFilter" {
		return false
	}
	if a.Kind == compiler.AttrStaticString {
		return strings.EqualFold(strings.TrimSpace(a.Value), "ignore")
	}
	if a.Kind == compiler.AttrExpr {
		v := strings.TrimSpace(a.Value)
		return v == "MouseIgnore" || strings.HasSuffix(v, ".MouseIgnore")
	}
	return false
}

func isStaticFocusClickAttr(a compiler.AttrDecl) bool {
	if a.Name != "focusMode" {
		return false
	}
	if a.Kind == compiler.AttrStaticString {
		return strings.EqualFold(strings.TrimSpace(a.Value), "click")
	}
	if a.Kind == compiler.AttrExpr {
		v := strings.TrimSpace(a.Value)
		return v == "FocusClick" || strings.HasSuffix(v, ".FocusClick")
	}
	return false
}

func checkElementGX1009(
	f parsedGXFile,
	cat *compiler.Catalog,
	el *compiler.ElementNode,
	emit func(f parsedGXFile, pos compiler.Pos, elLine, mfLine int, msg string),
) {
	if el == nil {
		return
	}
	switch el.Tag {
	case "slot", "Portal", "PortalTemplate", "PortalOutlet":
		return
	}
	var mfAttr *compiler.AttrDecl
	for i := range el.Attrs {
		if isStaticMouseIgnoreAttr(el.Attrs[i]) {
			mfAttr = &el.Attrs[i]
		}
	}
	if mfAttr == nil {
		return
	}
	isNative := false
	if cat != nil {
		_, isNative = cat.LookupWidget(el.Tag)
	}
	for _, a := range el.Attrs {
		switch {
		case isNative && a.Kind == compiler.AttrEvent && isGXPointerEventName(a.Name):
			emit(f, a.Pos, el.Pos.Line, mfAttr.Pos.Line,
				fmt.Sprintf("<%s> sets mouseFilter=\"ignore\", which prevents @%s from ever receiving pointer input; use mouseFilter=\"pass\" or \"stop\"", el.Tag, a.Name))
		case a.Name == "tooltip" && a.Kind != compiler.AttrEvent && a.Kind != compiler.AttrModel && a.Kind != compiler.AttrTween &&
			!(a.Kind == compiler.AttrStaticString && a.Value == ""):
			emit(f, a.Pos, el.Pos.Line, mfAttr.Pos.Line,
				fmt.Sprintf("<%s> sets mouseFilter=\"ignore\", which prevents tooltip from ever displaying on hover; use mouseFilter=\"pass\" (or remove mouseFilter=\"ignore\")", el.Tag))
		case isStaticFocusClickAttr(a):
			emit(f, a.Pos, el.Pos.Line, mfAttr.Pos.Line,
				fmt.Sprintf("<%s> sets mouseFilter=\"ignore\" with focusMode=\"click\", which can never be clicked to focus; use mouseFilter=\"pass\" or \"stop\"", el.Tag))
		}
	}
}

func (a *analyzer) isUIElemMethodCall(call *ast.CallExpr) (*types.Func, *ast.SelectorExpr, bool) {
	if call == nil {
		return nil, nil, false
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, nil, false
	}
	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != uiPkgPath {
		return nil, nil, false
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return nil, nil, false
	}
	if !isNamedType(derefType(sig.Recv().Type()), uiPkgPath, "Elem") {
		return nil, nil, false
	}
	return fn, sel, true
}

func (a *analyzer) isNamedConst(expr ast.Expr, pkgPath, constName string) bool {
	if expr == nil {
		return false
	}
	e := ast.Unparen(expr)
	var id *ast.Ident
	switch x := e.(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	}
	if id == nil {
		return false
	}
	obj, ok := a.info.Uses[id].(*types.Const)
	return ok && obj.Pkg() != nil && obj.Pkg().Path() == pkgPath && obj.Name() == constName
}

func (a *analyzer) checkGX1009IgnoredMouseInteraction(call *ast.CallExpr) {
	if _, _, ok := a.isUIElemMethodCall(call); !ok {
		return
	}
	// Only walk once from the outermost call of a fluent ui.Elem chain.
	if parentSel, ok := a.parents[call].(*ast.SelectorExpr); ok && parentSel.X == call {
		if parentCall, ok := a.parents[parentSel].(*ast.CallExpr); ok {
			if _, _, isChain := a.isUIElemMethodCall(parentCall); isChain {
				return
			}
		}
	}

	type conflictItem struct {
		pos token.Pos
		msg string
	}
	hasMouseIgnore := false
	var mfPos token.Pos
	var conflicts []conflictItem

	cur := call
	for {
		fn, sel, ok := a.isUIElemMethodCall(cur)
		if !ok {
			break
		}
		switch fn.Name() {
		case "MouseFilter":
			if len(cur.Args) == 1 {
				if a.isNamedConst(cur.Args[0], stylePkgPath, "MouseIgnore") {
					hasMouseIgnore = true
					mfPos = sel.Sel.Pos()
				} else {
					// Later .MouseFilter(...) in fluent chain overrides earlier ones; stop if overridden first!
					if !hasMouseIgnore {
						return
					}
				}
			}
		case "Tooltip":
			if len(cur.Args) == 1 {
				tv := a.info.Types[cur.Args[0]]
				if tv.Value == nil || tv.Value.Kind() != constant.String || constant.StringVal(tv.Value) != "" {
					conflicts = append(conflicts, conflictItem{
						pos: sel.Sel.Pos(),
						msg: "ui.Elem sets MouseFilter(style.MouseIgnore), which prevents .Tooltip(...) from ever displaying on hover; use style.MousePass or omit MouseFilter",
					})
				}
			}
		case "BindTooltip":
			conflicts = append(conflicts, conflictItem{
				pos: sel.Sel.Pos(),
				msg: "ui.Elem sets MouseFilter(style.MouseIgnore), which prevents .BindTooltip(...) from ever displaying on hover; use style.MousePass or omit MouseFilter",
			})
		case "FocusMode":
			if len(cur.Args) == 1 && a.isNamedConst(cur.Args[0], stylePkgPath, "FocusClick") {
				conflicts = append(conflicts, conflictItem{
					pos: sel.Sel.Pos(),
					msg: "ui.Elem sets MouseFilter(style.MouseIgnore) with FocusMode(style.FocusClick), which can never be clicked to focus; use style.MousePass or style.MouseStop",
				})
			}
		default:
			if label, isPtr := isElemPointerMethodName(fn.Name()); isPtr {
				conflicts = append(conflicts, conflictItem{
					pos: sel.Sel.Pos(),
					msg: fmt.Sprintf("ui.Elem sets MouseFilter(style.MouseIgnore), which prevents %s from ever receiving pointer input; use style.MousePass or style.MouseStop", label),
				})
			}
		}
		nextCall, ok := ast.Unparen(sel.X).(*ast.CallExpr)
		if !ok {
			break
		}
		cur = nextCall
	}

	if !hasMouseIgnore || len(conflicts) == 0 {
		return
	}
	absMF, _, mfLine, _ := a.mapper.resolve(mfPos)
	for i := len(conflicts) - 1; i >= 0; i-- {
		c := conflicts[i]
		if absMF != "" && a.mapper.isIgnored(absMF, mfLine, CodeIgnoredMouseInteraction) {
			continue
		}
		a.report(c.pos, CodeIgnoredMouseInteraction, "%s", c.msg)
	}
}
