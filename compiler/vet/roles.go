package vet

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

const (
	signalsPkgPath  = "github.com/gradii/signals"
	runtimePkgPath  = "github.com/gradii/gx/runtime"
	uiPkgPath       = "github.com/gradii/gx/ui"
	portalPkgPath   = "github.com/gradii/gx/portal"
	headlessPkgPath = "github.com/gradii/gx/headless"
	tkitPkgPath     = "github.com/gradii/gx/tkit"
)

// role classifies the reactive execution context of a function, method, or closure.
type role uint8

const (
	roleUnknown role = iota
	roleSetup
	roleTracked
	roleEffect
	roleAfterWrite
	roleHandler
	roleFactory
	roleGoroutine
	roleUntracked
	roleInline
)

func (r role) String() string {
	switch r {
	case roleSetup:
		return "component setup"
	case roleTracked:
		return "tracked read-only computation"
	case roleEffect:
		return "Effect"
	case roleAfterWrite:
		return "AfterRender hook"
	case roleHandler:
		return "event/lifecycle handler"
	case roleFactory:
		return "DI factory"
	case roleGoroutine:
		return "background goroutine"
	case roleUntracked:
		return "UntrackDo"
	default:
		return "unknown context"
	}
}

// roleState pairs the effective outer execution role with whether reads are
// wrapped inside an explicit UntrackDo snapshot scope.
type roleState struct {
	base      role
	untracked bool
	pending   bool
}

func mergeRole(a, b roleState) roleState {
	switch {
	case b.pending:
		return a
	case a.pending:
		return b
	case a.base == b.base && a.untracked == b.untracked:
		return a
	default:
		return roleState{base: roleUnknown}
	}
}

type objBinding struct {
	obj types.Object
	rhs ast.Expr
}

type analyzer struct {
	mapper         *posMapper
	pkg            *types.Package
	info           *types.Info
	parents        map[ast.Node]ast.Node
	decls          map[*types.Func]*ast.FuncDecl
	uses           map[types.Object][]*ast.Ident
	assignRHS      map[types.Object][]ast.Expr
	fnRoles        map[ast.Node]roleState
	objRoles       map[types.Object]roleState
	liveProps      map[types.Object]bool     // compiler-generated runtime.NewLiveProp relay signals
	goroutineOwner map[types.Object]ast.Node // local objects derived from a goroutine's own signals.NewRuntime()
	seen           map[string]bool
	diags          []Diagnostic
}

func analyzePackage(mapper *posMapper, files []*ast.File, pkg *types.Package, info *types.Info) []Diagnostic {
	a := &analyzer{
		mapper:         mapper,
		pkg:            pkg,
		info:           info,
		parents:        make(map[ast.Node]ast.Node),
		decls:          make(map[*types.Func]*ast.FuncDecl),
		uses:           make(map[types.Object][]*ast.Ident),
		assignRHS:      make(map[types.Object][]ast.Expr),
		fnRoles:        make(map[ast.Node]roleState),
		objRoles:       make(map[types.Object]roleState),
		liveProps:      make(map[types.Object]bool),
		goroutineOwner: make(map[types.Object]ast.Node),
		seen:           make(map[string]bool),
	}

	var bindings []objBinding

	for _, f := range files {
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			if len(stack) > 0 {
				a.parents[n] = stack[len(stack)-1]
			}
			stack = append(stack, n)

			switch x := n.(type) {
			case *ast.FuncDecl:
				if obj, ok := info.Defs[x.Name].(*types.Func); ok {
					a.decls[obj] = x
				}
			case *ast.AssignStmt:
				if len(x.Lhs) == len(x.Rhs) {
					for i, rhs := range x.Rhs {
						if a.isNewLivePropCall(rhs) {
							a.markLivePropTarget(x.Lhs[i])
						}
						if obj := a.lhsVarObject(x.Lhs[i]); obj != nil {
							bindings = append(bindings, objBinding{obj: obj, rhs: rhs})
							if x.Tok == token.ASSIGN {
								a.assignRHS[obj] = append(a.assignRHS[obj], rhs)
							}
						}
					}
				}
			case *ast.ValueSpec:
				if len(x.Names) == len(x.Values) {
					for i, rhs := range x.Values {
						obj := info.Defs[x.Names[i]]
						if a.isNewLivePropCall(rhs) && obj != nil {
							a.liveProps[obj] = true
						}
						if obj != nil {
							bindings = append(bindings, objBinding{obj: obj, rhs: rhs})
						}
					}
				}
			}
			return true
		})
	}

	for id, obj := range info.Uses {
		a.uses[obj] = append(a.uses[obj], id)
	}

	a.resolveGoroutineOwnedObjects(bindings)

	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				a.checkCall(x)
			case *ast.CompositeLit:
				a.checkCompositeLit(x)
			}
			return true
		})
	}

	return a.diags
}

func (a *analyzer) lhsVarObject(lhs ast.Expr) types.Object {
	id, ok := ast.Unparen(lhs).(*ast.Ident)
	if !ok {
		return nil
	}
	if obj := a.info.Defs[id]; obj != nil {
		return obj
	}
	return a.info.Uses[id]
}

func (a *analyzer) isSignalsNewRuntimeCall(e ast.Expr) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := a.callee(call)
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == signalsPkgPath &&
		recvTypeName(fn) == "" && fn.Name() == "NewRuntime"
}

func (a *analyzer) resolveGoroutineOwnedObjects(bindings []objBinding) {
	// Seed 1: `localRT := signals.NewRuntime()` inside a roleGoroutine function body.
	for _, b := range bindings {
		if b.obj == nil || b.rhs == nil {
			continue
		}
		if a.isSignalsNewRuntimeCall(b.rhs) {
			if goFn := a.enclosingGoroutineFunc(b.rhs); goFn != nil && isPosInsideFuncBody(b.obj.Pos(), goFn) {
				a.goroutineOwner[b.obj] = goFn
			}
		}
	}
	if len(a.goroutineOwner) == 0 {
		return
	}

	// Propagate to signals derived from that goroutine-local Runtime (`localRT.NewSignal`, etc.).
	for changed := true; changed; {
		changed = false
		for _, b := range bindings {
			if b.obj == nil || b.rhs == nil || a.goroutineOwner[b.obj] != nil {
				continue
			}
			goFn := a.enclosingGoroutineFunc(b.rhs)
			if goFn == nil || !isPosInsideFuncBody(b.obj.Pos(), goFn) {
				continue
			}
			if owner := a.derivedGoroutineRuntimeOwner(b.rhs); owner == goFn {
				a.goroutineOwner[b.obj] = goFn
				changed = true
			}
		}
	}
}

func (a *analyzer) derivedGoroutineRuntimeOwner(e ast.Expr) ast.Node {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return nil
	}
	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != signalsPkgPath {
		return nil
	}
	recv := recvTypeName(fn)
	name := fn.Name()
	switch {
	case recv == "Runtime" && (name == "NewSignal" || name == "NewComputed" || name == "NewLinkedSignal"):
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			if a.isSignalsNewRuntimeCall(sel.X) {
				return a.enclosingGoroutineFunc(call)
			}
			if rtObj := a.rootObjectOfExpr(sel.X); rtObj != nil {
				return a.goroutineOwner[rtObj]
			}
		}
	case recv == "" && (name == "NewSignal" || name == "NewComputed" || name == "NewLinkedSignal") && len(call.Args) >= 1:
		if a.isSignalsNewRuntimeCall(call.Args[0]) {
			return a.enclosingGoroutineFunc(call)
		}
		if rtObj := a.rootObjectOfExpr(call.Args[0]); rtObj != nil {
			return a.goroutineOwner[rtObj]
		}
	case (recv == "Signal" || recv == "Computed" || recv == "LinkedSignal") && name == "AsReadonly":
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			if sigObj := a.rootObjectOfExpr(sel.X); sigObj != nil {
				return a.goroutineOwner[sigObj]
			}
		}
	}
	return nil
}

func (a *analyzer) isNewLivePropCall(e ast.Expr) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := a.callee(call)
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == runtimePkgPath && fn.Name() == "NewLiveProp"
}

func (a *analyzer) markLivePropTarget(lhs ast.Expr) {
	var id *ast.Ident
	switch x := ast.Unparen(lhs).(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return
	}
	if obj := a.info.Defs[id]; obj != nil {
		a.liveProps[obj] = true
	} else if obj := a.info.Uses[id]; obj != nil {
		a.liveProps[obj] = true
	}
}

func (a *analyzer) enclosingFunc(n ast.Node) ast.Node {
	for p := a.parents[n]; p != nil; p = a.parents[p] {
		switch p.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return p
		}
	}
	return nil
}

// enclosingGoroutineFunc returns the innermost function/closure running directly as roleGoroutine
// without crossing a main-thread marshaling boundary such as ScheduleAsync (roleHandler).
func (a *analyzer) enclosingGoroutineFunc(n ast.Node) ast.Node {
	for fn := a.enclosingFunc(n); fn != nil; fn = a.enclosingFunc(fn) {
		st := a.roleOfFunc(fn)
		if st.base == roleInline {
			continue
		}
		if st.base == roleGoroutine {
			return fn
		}
		return nil
	}
	return nil
}

func (a *analyzer) stateAt(n ast.Node) roleState {
	untracked := false
	for fn := a.enclosingFunc(n); fn != nil; fn = a.enclosingFunc(fn) {
		st := a.roleOfFunc(fn)
		if st.untracked {
			untracked = true
		}
		switch st.base {
		case roleInline:
			continue
		case roleUntracked:
			untracked = true
			continue
		default:
			return roleState{base: st.base, untracked: untracked}
		}
	}
	return roleState{base: roleUnknown, untracked: untracked}
}

// readRole returns the effective role for signal reads (returning roleUntracked inside UntrackDo).
func (a *analyzer) readRole(n ast.Node) role {
	st := a.stateAt(n)
	if st.untracked {
		return roleUntracked
	}
	return st.base
}

// outerRole returns the enclosing execution role ignoring UntrackDo/Batch pass-throughs.
func (a *analyzer) outerRole(n ast.Node) role {
	return a.stateAt(n).base
}

func (a *analyzer) roleOfFunc(fn ast.Node) roleState {
	if st, ok := a.fnRoles[fn]; ok {
		return st
	}
	a.fnRoles[fn] = roleState{pending: true}
	var st roleState
	switch f := fn.(type) {
	case *ast.FuncDecl:
		st = a.declRole(f)
	case *ast.FuncLit:
		st = a.valueRole(f)
	}
	if st.pending {
		st = roleState{base: roleUnknown}
	}
	a.fnRoles[fn] = st
	return st
}

func (a *analyzer) declRole(d *ast.FuncDecl) roleState {
	obj, _ := a.info.Defs[d.Name].(*types.Func)
	if obj == nil {
		return roleState{base: roleUnknown}
	}
	if seeded, ok := seedMethodDeclRole(obj); ok {
		return roleState{base: seeded}
	}
	return a.objectRole(obj, d)
}

func seedMethodDeclRole(fn *types.Func) (role, bool) {
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return roleUnknown, false
	}
	// Do not seed runtime/ui/portal framework internals' own View.Mount implementations as user setup
	// when checking framework packages themselves except user-facing component Mount/Init/Build.
	switch fn.Name() {
	case "Init":
		if sig.Params().Len() == 1 && sig.Results().Len() == 0 && isPtrToNamed(sig.Params().At(0).Type(), runtimePkgPath, "Ctx") {
			return roleSetup, true
		}
	case "Build":
		if sig.Params().Len() == 1 && sig.Results().Len() == 1 &&
			isPtrToNamed(sig.Params().At(0).Type(), runtimePkgPath, "Ctx") &&
			isNamedType(sig.Results().At(0).Type(), runtimePkgPath, "View") {
			return roleSetup, true
		}
	case "Mount":
		if sig.Params().Len() == 1 && sig.Results().Len() == 0 && isPtrToNamed(sig.Params().At(0).Type(), runtimePkgPath, "Assembler") {
			return roleSetup, true
		}
	}
	return roleUnknown, false
}

func (a *analyzer) objectRole(obj types.Object, self ast.Node) roleState {
	if st, ok := a.objRoles[obj]; ok {
		return st
	}
	a.objRoles[obj] = roleState{pending: true}
	merged := roleState{pending: true}
	for _, id := range a.uses[obj] {
		if self != nil && withinNode(id, self, a.parents) {
			continue
		}
		// Skip LHS of `fn = ...` assignment when merging how `fn` is consumed.
		if asgn, ok := a.parents[id].(*ast.AssignStmt); ok {
			isLHS := false
			for _, lhs := range asgn.Lhs {
				if ast.Unparen(lhs) == id {
					isLHS = true
					break
				}
			}
			if isLHS {
				continue
			}
		}
		merged = mergeRole(merged, a.useRole(id))
		if !merged.pending && merged.base == roleUnknown {
			break
		}
	}
	if merged.pending {
		merged = roleState{base: roleUnknown}
	}
	a.objRoles[obj] = merged
	return merged
}

func withinNode(n, outer ast.Node, parents map[ast.Node]ast.Node) bool {
	for p := n; p != nil; p = parents[p] {
		if p == outer {
			return true
		}
	}
	return false
}

func (a *analyzer) useRole(id *ast.Ident) roleState {
	var e ast.Expr = id
	if sel, ok := a.parents[id].(*ast.SelectorExpr); ok && sel.Sel == id {
		e = sel
	}
	return a.valueRole(e)
}

func (a *analyzer) valueRole(e ast.Expr) roleState {
	p := a.parents[e]
	for {
		switch x := p.(type) {
		case *ast.ParenExpr:
			e, p = x, a.parents[x]
			continue
		case *ast.IndexExpr:
			if x.X == e {
				e, p = x, a.parents[x]
				continue
			}
		case *ast.IndexListExpr:
			if x.X == e {
				e, p = x, a.parents[x]
				continue
			}
		}
		break
	}

	switch x := p.(type) {
	case *ast.CallExpr:
		if x.Fun == e {
			switch a.parents[x].(type) {
			case *ast.GoStmt:
				return roleState{base: roleGoroutine}
			case *ast.DeferStmt:
				if _, isLit := ast.Unparen(e).(*ast.FuncLit); isLit {
					return roleState{base: roleInline}
				}
			}
			if _, isLit := ast.Unparen(e).(*ast.FuncLit); isLit {
				return roleState{base: roleInline}
			}
			st := a.stateAt(x)
			if st.base == roleUnknown {
				return roleState{base: roleUnknown}
			}
			return st
		}
		for i, arg := range x.Args {
			if arg == e {
				r := a.callArgRole(x, i)
				switch r {
				case roleInline:
					return a.stateAt(x)
				case roleUntracked:
					st := a.stateAt(x)
					st.untracked = true
					if st.base == roleUnknown {
						return roleState{base: roleUntracked, untracked: true}
					}
					return st
				default:
					return roleState{base: r}
				}
			}
		}

	case *ast.KeyValueExpr:
		if x.Value == e {
			if lit, ok := a.parents[x].(*ast.CompositeLit); ok {
				return roleState{base: a.structFieldRole(lit, x)}
			}
		}

	case *ast.AssignStmt:
		if (x.Tok == token.DEFINE || x.Tok == token.ASSIGN) && len(x.Lhs) == len(x.Rhs) {
			for i, rhs := range x.Rhs {
				if rhs == e {
					if id, ok := ast.Unparen(x.Lhs[i]).(*ast.Ident); ok {
						if x.Tok == token.DEFINE {
							if obj := a.info.Defs[id]; obj != nil {
								return a.objectRole(obj, nil)
							}
						} else if obj := a.info.Uses[id]; obj != nil && len(a.assignRHS[obj]) == 1 {
							return a.objectRole(obj, nil)
						}
					}
				}
			}
		}

	case *ast.ValueSpec:
		if len(x.Names) == len(x.Values) {
			for i, rhs := range x.Values {
				if rhs == e {
					if obj := a.info.Defs[x.Names[i]]; obj != nil {
						return a.objectRole(obj, nil)
					}
				}
			}
		}
	}

	return roleState{base: roleUnknown}
}

func (a *analyzer) callArgRole(call *ast.CallExpr, argIdx int) role {
	// Type conversion `runtime.ViewFunc(func(m *runtime.Assembler) { ... })`
	if tv, ok := a.info.Types[call.Fun]; ok && tv.IsType() {
		if isNamedType(tv.Type, runtimePkgPath, "ViewFunc") {
			return roleSetup
		}
		return roleUnknown
	}

	fn := a.callee(call)
	if fn == nil || fn.Pkg() == nil {
		return roleUnknown
	}
	pkgPath := fn.Pkg().Path()
	recv := recvTypeName(fn)
	name := fn.Name()

	switch pkgPath {
	case signalsPkgPath:
		switch recv {
		case "Runtime":
			switch name {
			case "UntrackDo":
				if argIdx == 0 {
					return roleUntracked
				}
			case "Batch":
				if argIdx == 0 {
					return roleInline
				}
			case "ScheduleAsync":
				if argIdx == 0 {
					return roleHandler
				}
			case "NewComputed", "NewLinkedSignal":
				if argIdx == 0 {
					return roleTracked
				}
			case "Effect":
				if argIdx == 0 {
					return roleEffect
				}
			case "CreateWatch":
				if argIdx == 0 && a.pkg.Path() != runtimePkgPath {
					if len(call.Args) >= 3 && a.isBoolConst(call.Args[2], false) {
						return roleTracked
					}
					return roleEffect
				}
			}
		case "DestroyRef":
			if name == "OnDestroy" && argIdx == 0 {
				return roleHandler
			}
		case "":
			switch name {
			case "NewComputed", "NewLinkedSignal":
				if argIdx == 1 {
					return roleTracked
				}
			}
		}

	case runtimePkgPath:
		switch recv {
		case "Ctx":
			switch name {
			case "Effect":
				if argIdx == 1 {
					return roleEffect
				}
			case "OnMount", "OnShow", "OnHide", "OnDestroy":
				if argIdx == 0 {
					return roleHandler
				}
			}
		case "Assembler":
			switch name {
			case "EnterAOT":
				if argIdx == 3 {
					return roleSetup
				}
			case "MountDynamic":
				if argIdx == 2 || argIdx == 3 {
					return roleSetup
				}
			case "WatchBlock":
				if argIdx == 2 {
					if len(call.Args) >= 2 && a.isBoolConst(call.Args[1], false) {
						return roleTracked
					}
					return roleEffect
				}
			case "OnDestroy":
				if argIdx == 0 {
					return roleHandler
				}
			case "MountErrorBoundary":
				if argIdx == 1 {
					return roleSetup
				}
				if argIdx == 2 {
					return roleHandler
				}
			}
		case "ForScope":
			switch name {
			case "Init":
				if argIdx == 2 {
					return roleSetup
				}
			case "Watch":
				if argIdx == 0 {
					return roleTracked
				}
			}
		case "KeyScope":
			if name == "Watch" && argIdx == 0 {
				return roleTracked
			}
		case "Token":
			switch name {
			case "ProvideFactory":
				if argIdx == 1 {
					return roleFactory
				}
			case "BindFactory":
				if argIdx == 0 {
					return roleFactory
				}
			}
		case "ControlHandle":
			if name == "Tween" && argIdx >= 1 {
				return roleHandler
			}
		case "":
			switch name {
			case "Fn":
				if argIdx == 0 {
					return roleTracked
				}
			case "LazyProp", "Map", "Computed", "LinkedSignal":
				if argIdx == 1 {
					return roleTracked
				}
			case "On", "OnAction":
				if argIdx == 3 {
					return roleHandler
				}
			case "SyncFor":
				if argIdx == 3 {
					return roleSetup
				}
			case "SyncKey", "MountKeyed":
				if argIdx == 2 {
					return roleSetup
				}
			case "MountWhenVal":
				if argIdx == 1 {
					return roleTracked
				}
				if argIdx == 2 {
					return roleSetup
				}
			case "NewTokenWithDefault":
				if argIdx == 1 {
					return roleFactory
				}
			case "ToIn", "ToInString", "ToInBool", "ToInInt", "ToInUint",
				"ToInFloat", "ToInFloat32", "ToInColor", "ToInVec2", "ToInInsets", "ToInSlice":
				if argIdx == 0 && a.isZeroArgValueFunc(call.Args[argIdx]) {
					return roleTracked
				}
			}
		}

	case uiPkgPath:
		switch recv {
		case "Elem":
			if strings.HasPrefix(name, "On") && argIdx == 0 {
				return roleHandler
			}
		case "":
			switch name {
			case "Comp":
				if argIdx == 1 {
					return roleSetup
				}
			case "MountComp":
				if argIdx == 2 || argIdx == 3 {
					return roleSetup
				}
			case "WhenVal":
				if argIdx == 0 {
					return roleTracked
				}
				if argIdx == 1 {
					return roleSetup
				}
			case "For":
				if argIdx == 1 {
					return roleTracked
				}
				if argIdx == 2 {
					return roleSetup
				}
			case "Keyed":
				if argIdx == 1 {
					return roleSetup
				}
			case "ErrorBoundary":
				if argIdx == 0 {
					return roleSetup
				}
				if argIdx == 1 {
					return roleHandler
				}
			case "On", "OnAction":
				if argIdx == 2 {
					return roleHandler
				}
			case "Shortcut":
				if argIdx == 1 {
					return roleHandler
				}
			}
		}

	case portalPkgPath:
		switch recv {
		case "OutletView":
			if name == "Attached" && argIdx == 0 {
				return roleHandler
			}
		case "HostOutlet", "InlineOutlet", "Outlet":
			if (name == "OnHostDispose" || name == "OnExternalDetach") && argIdx == 0 {
				return roleHandler
			}
		case "":
			switch name {
			case "NewComponentPortalFunc", "NewTemplatePortal", "NewTemplatePortalWithContext":
				if argIdx == 0 {
					return roleSetup
				}
			}
		}

	case headlessPkgPath:
		switch recv {
		case "OverlayRef":
			if (name == "OnClosing" || name == "OnClosedAny") && argIdx == 0 {
				return roleHandler
			}
		case "TypedOverlayRef":
			if name == "OnClosed" && argIdx == 0 {
				return roleHandler
			}
		case "":
			switch name {
			case "BindShortcut":
				if argIdx == 2 {
					return roleHandler
				}
			case "NewDeclarativeOverlayRef":
				if argIdx == 0 {
					return roleHandler
				}
			}
		}
	}

	// Universal Phase 1 union `func() T` reactive inputs & AOT component `With<Event>(fn)` builders:
	if argIdx < len(call.Args) {
		if r := a.genericOrBuilderArgRole(fn, call.Args[argIdx], argIdx); r != roleUnknown {
			return r
		}
	}

	return roleUnknown
}

func (a *analyzer) genericOrBuilderArgRole(fn *types.Func, arg ast.Expr, argIdx int) role {
	origSig, ok := fn.Type().(*types.Signature)
	if !ok {
		return roleUnknown
	}
	paramType := paramTypeAt(origSig, argIdx)
	if paramType == nil {
		return roleUnknown
	}

	// 1. Any `func() T` argument passed to a generic type parameter constrained by a
	// reactive *Val union (containing runtime.In[...] / signals.Signal[...]).
	if tp, ok := types.Unalias(paramType).(*types.TypeParam); ok {
		if isReactiveValUnion(tp.Constraint()) && a.isZeroArgValueFunc(arg) {
			return roleTracked
		}
	}

	// 2. Any fluent `With<Event>(fn)` builder on a View struct taking an event callback
	// (`runtime.Action`, `runtime.Out[E]`, `func()`, or `func(E)`).
	if origSig.Recv() != nil && strings.HasPrefix(fn.Name(), "With") && implementsView(origSig.Recv().Type()) {
		if isNamedType(paramType, runtimePkgPath, "Action") || isNamedType(paramType, runtimePkgPath, "Out") {
			return roleHandler
		}
		if sig, ok := paramType.Underlying().(*types.Signature); ok && sig.Results().Len() == 0 && sig.Params().Len() <= 1 {
			return roleHandler
		}
	}

	return roleUnknown
}

func (a *analyzer) structFieldRole(lit *ast.CompositeLit, kv *ast.KeyValueExpr) role {
	fieldIdent, ok := kv.Key.(*ast.Ident)
	if !ok {
		return roleUnknown
	}
	tv, ok := a.info.Types[lit]
	if !ok || tv.Type == nil {
		return roleUnknown
	}
	t := derefType(tv.Type)
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj() == nil {
		return roleUnknown
	}
	pkgPath := ""
	if named.Obj().Pkg() != nil {
		pkgPath = named.Obj().Pkg().Path()
	}
	typeName := named.Obj().Name()
	fieldName := fieldIdent.Name

	switch pkgPath {
	case runtimePkgPath:
		switch typeName {
		case "AfterRenderSpec":
			switch fieldName {
			case "Write":
				return roleAfterWrite
			case "EarlyRead", "Read":
				if a.isArgOfAfterRenderEffect(lit) {
					return roleTracked
				}
				return roleAfterWrite
			}
		case "CondClause":
			if fieldName == "Render" {
				return roleSetup
			}
		case "RepeaterConfig":
			switch fieldName {
			case "KeyFn":
				return roleTracked
			case "Row":
				return roleSetup
			}
		}

	case portalPkgPath:
		if typeName == "OutletView" && fieldName == "OnAttached" {
			return roleHandler
		}

	case headlessPkgPath:
		switch typeName {
		case "OverlayConfig":
			if fieldName == "CanClose" {
				return roleHandler
			}
		case "OverlayEntry":
			if fieldName == "OnDismiss" || fieldName == "OnDismissWithReason" {
				return roleHandler
			}
		case "AnchorConfig":
			if fieldName == "OnPositionChange" {
				return roleHandler
			}
		}

	case tkitPkgPath:
		switch typeName {
		case "TVirtualList":
			if fieldName == "Row" {
				return roleSetup
			}
		case "TableColumn":
			if fieldName == "Cell" {
				return roleSetup
			}
		case "TErrorBoundary":
			switch fieldName {
			case "Fallback":
				return roleSetup
			case "OnError":
				return roleHandler
			}
		}
	}

	// Component struct fields (`runtime.Action`, `runtime.Out[E]`, or OnMount/OnUnmount callbacks):
	if implementsView(t) {
		if fieldObj, ok := a.info.Uses[fieldIdent].(*types.Var); ok {
			ft := fieldObj.Type()
			if isNamedType(ft, runtimePkgPath, "Action") || isNamedType(ft, runtimePkgPath, "Out") {
				return roleHandler
			}
			if (fieldName == "OnMount" || fieldName == "OnUnmount" || fieldName == "OnDestroy" || fieldName == "OnClose") &&
				isVoidCallbackType(ft) {
				return roleHandler
			}
		}
	}

	return roleUnknown
}

func (a *analyzer) isArgOfAfterRenderEffect(lit *ast.CompositeLit) bool {
	var e ast.Node = lit
	for {
		p := a.parents[e]
		if par, ok := p.(*ast.ParenExpr); ok {
			e = par
			continue
		}
		call, ok := p.(*ast.CallExpr)
		if !ok {
			return false
		}
		fn := a.callee(call)
		return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == runtimePkgPath && fn.Name() == "AfterRenderEffect"
	}
}

func (a *analyzer) callee(call *ast.CallExpr) *types.Func {
	fun := ast.Unparen(call.Fun)
	switch x := fun.(type) {
	case *ast.IndexExpr:
		fun = ast.Unparen(x.X)
	case *ast.IndexListExpr:
		fun = ast.Unparen(x.X)
	}
	var id *ast.Ident
	switch x := fun.(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return nil
	}
	fn, _ := a.info.Uses[id].(*types.Func)
	if fn != nil {
		return fn.Origin()
	}
	return nil
}

func (a *analyzer) isBoolConst(e ast.Expr, want bool) bool {
	tv, ok := a.info.Types[e]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.Bool {
		return false
	}
	return constant.BoolVal(tv.Value) == want
}

func (a *analyzer) isZeroArgValueFunc(e ast.Expr) bool {
	tv, ok := a.info.Types[e]
	if !ok || tv.Type == nil {
		return false
	}
	sig, ok := tv.Type.Underlying().(*types.Signature)
	if !ok || sig.Params().Len() != 0 || sig.Results().Len() != 1 {
		return false
	}
	return !isNamedType(sig.Results().At(0).Type(), runtimePkgPath, "View")
}

func paramTypeAt(sig *types.Signature, idx int) types.Type {
	params := sig.Params()
	n := params.Len()
	if n == 0 {
		return nil
	}
	if sig.Variadic() && idx >= n-1 {
		if sl, ok := params.At(n - 1).Type().(*types.Slice); ok {
			return sl.Elem()
		}
		return nil
	}
	if idx < n {
		return params.At(idx).Type()
	}
	return nil
}

func isReactiveValUnion(constraint types.Type) bool {
	iface, ok := constraint.Underlying().(*types.Interface)
	if !ok {
		return false
	}
	return interfaceHasInTerm(iface)
}

func interfaceHasInTerm(iface *types.Interface) bool {
	for i := 0; i < iface.NumEmbeddeds(); i++ {
		emb := iface.EmbeddedType(i)
		switch u := emb.(type) {
		case *types.Union:
			for j := 0; j < u.Len(); j++ {
				if isNamedType(u.Term(j).Type(), runtimePkgPath, "In") {
					return true
				}
			}
		default:
			if sub, ok := emb.Underlying().(*types.Interface); ok && interfaceHasInTerm(sub) {
				return true
			}
		}
	}
	return false
}

func implementsView(t types.Type) bool {
	t = derefType(t)
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	for _, recv := range []types.Type{named, types.NewPointer(named)} {
		mset := types.NewMethodSet(recv)
		for i := 0; i < mset.Len(); i++ {
			fn, ok := mset.At(i).Obj().(*types.Func)
			if !ok || fn.Name() != "Mount" {
				continue
			}
			sig, ok := fn.Type().(*types.Signature)
			if ok && sig.Params().Len() == 1 && sig.Results().Len() == 0 &&
				isPtrToNamed(sig.Params().At(0).Type(), runtimePkgPath, "Assembler") {
				return true
			}
		}
	}
	return false
}

func isVoidCallbackType(t types.Type) bool {
	sig, ok := t.Underlying().(*types.Signature)
	return ok && sig.Results().Len() == 0
}

func recvTypeName(fn *types.Func) string {
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return ""
	}
	t := derefType(sig.Recv().Type())
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj() != nil {
		return n.Obj().Name()
	}
	return ""
}

func derefType(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		return types.Unalias(p.Elem())
	}
	return t
}

func isPtrToNamed(t types.Type, pkgPath, name string) bool {
	p, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return false
	}
	return isNamedType(p.Elem(), pkgPath, name)
}

func isNamedType(t types.Type, pkgPath, name string) bool {
	if t == nil {
		return false
	}
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj() == nil || n.Obj().Name() != name {
		return false
	}
	return n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == pkgPath
}
