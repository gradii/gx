package ui

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
)

// MountComp mounts a Pure-Go component struct inside a DynamicBlock frame using a static *runtime.TView.
func MountComp(m *runtime.Assembler, tview *runtime.TView, mods runtime.Mods, initFn func(*runtime.Ctx), buildFn func(*runtime.Ctx) runtime.View) {
	m.MountDynamic(tview, mods, initFn, buildFn)
}

// CompView is a Pure-Go SolidJS-style functional component blueprint whose setup
// function executes once upon mounting as the component's DI & reactive constructor.
type CompView struct {
	tview *runtime.TView
	mods  runtime.Mods
	setup func(c *runtime.Ctx) runtime.View
}

// Comp defines a Pure-Go setup-once functional component. setup(c) runs once when
// mounted into the tree (with full DI Provide/Inject access); as soon as setup(c)
// returns its View blueprint, c's DI constructor window closes before child views mount.
func Comp(name string, setup func(c *runtime.Ctx) runtime.View) CompView {
	var tv *runtime.TView
	if name == "" {
		tv = &runtime.TViewDynamicComp
	} else {
		tv = &runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: name}
	}
	return CompView{tview: tv, setup: setup}
}

func (cv CompView) WithMods(mods runtime.Mods) CompView {
	cv.mods = cv.mods.Merge(mods)
	return cv
}

func (cv CompView) Class(cls ...*style.Class) CompView {
	cv.mods = cv.mods.Merge(runtime.Mods{Classes: cls})
	return cv
}

func (cv CompView) TestID(id string) CompView { cv.mods.TestID = id; return cv }
func (cv CompView) Hidden[V runtime.BoolVal](h V) CompView {
	cv.mods.Hidden = runtime.ToInBool(h)
	return cv
}
func (cv CompView) BindHidden(in runtime.In[bool]) CompView { cv.mods.Hidden = in; return cv }
func (cv CompView) Tooltip[V runtime.StringVal](tip V) CompView {
	cv.mods.Tooltip = runtime.ToInString(tip)
	return cv
}

func (cv CompView) Mount(m *runtime.Assembler) {
	m.MountDynamic(cv.tview, cv.mods, nil, cv.setup)
}

// --- Declarative Control-Flow Views (Option A Pure Go) ---

// WhenView represents an @if / @else if / @else blueprint implementing runtime.View.
type WhenView struct {
	clauses []runtime.CondClause
	elseV   runtime.View
	trans   anim.Transition
}

func When[V runtime.BoolVal](cond V, thenViews ...runtime.View) WhenView {
	return WhenView{
		clauses: []runtime.CondClause{{Cond: runtime.ToInBool(cond), Render: runtime.Fragment(thenViews...)}},
	}
}

func (w WhenView) ElseIf[V runtime.BoolVal](cond V, views ...runtime.View) WhenView {
	cp := make([]runtime.CondClause, len(w.clauses)+1)
	copy(cp, w.clauses)
	cp[len(w.clauses)] = runtime.CondClause{Cond: runtime.ToInBool(cond), Render: runtime.Fragment(views...)}
	w.clauses = cp
	return w
}

func (w WhenView) Else(views ...runtime.View) WhenView {
	w.elseV = runtime.Fragment(views...)
	return w
}

func (w WhenView) Transition(t anim.Transition) WhenView {
	w.trans = t
	return w
}

func (w WhenView) Mount(m *runtime.Assembler) {
	m.MountConditional(w.clauses, w.elseV, w.trans)
}

// ShowView is the pure-Go counterpart of @show: branches are mounted once and
// retained while hidden, with their watches suspended until shown again.
type ShowView struct {
	clauses []runtime.CondClause
	elseV   runtime.View
}

// Show constructs a retained visibility branch without a layout wrapper.
// Setup runs even when initially false; use When to defer or destroy instances.
func Show[V runtime.BoolVal](cond V, views ...runtime.View) ShowView {
	return ShowView{clauses: []runtime.CondClause{{Cond: runtime.ToInBool(cond), Render: runtime.Fragment(views...)}}}
}

func (s ShowView) ElseIf[V runtime.BoolVal](cond V, views ...runtime.View) ShowView {
	clauses := make([]runtime.CondClause, len(s.clauses)+1)
	copy(clauses, s.clauses)
	clauses[len(s.clauses)] = runtime.CondClause{Cond: runtime.ToInBool(cond), Render: runtime.Fragment(views...)}
	s.clauses = clauses
	return s
}

func (s ShowView) Else(views ...runtime.View) ShowView {
	s.elseV = runtime.Fragment(views...)
	return s
}

func (s ShowView) Mount(m *runtime.Assembler) {
	m.MountShow(s.clauses, s.elseV)
}

// WhenVal mounts thenFn(narrowedVal) when read() returns (val, true).
func WhenVal[T any](read func() (T, bool), thenFn func(runtime.In[T]) runtime.View, elseViews ...runtime.View) runtime.View {
	elseV := runtime.Fragment(elseViews...)
	return runtime.ViewFunc(func(m *runtime.Assembler) {
		runtime.MountWhenVal(m, read, thenFn, elseV, anim.Transition{})
	})
}

// Switch mounts the branch matching key.Get().
func Switch[K comparable](key runtime.In[K], cases map[K]runtime.View, fallback ...runtime.View) runtime.View {
	fb := runtime.Fragment(fallback...)
	return runtime.ViewFunc(func(m *runtime.Assembler) {
		runtime.MountSwitch(m, key, cases, fb, anim.Transition{})
	})
}

// ForView represents an Angular @for blueprint implementing runtime.View.
type ForView[T any, K comparable] struct {
	cfg runtime.RepeaterConfig[T, K]
}

func For[T any, K comparable, V runtime.SliceVal[T]](items V, keyFn func(T) K, rowFn func(row *runtime.RowCtx[T, K]) runtime.View) ForView[T, K] {
	return ForView[T, K]{
		cfg: runtime.RepeaterConfig[T, K]{
			Items: runtime.ToInSlice[T](items),
			KeyFn: keyFn,
			Row:   rowFn,
		},
	}
}

func (f ForView[T, K]) TrackIndex() ForView[T, K] {
	f.cfg.TrackIndex = true
	return f
}

func (f ForView[T, K]) Empty(views ...runtime.View) ForView[T, K] {
	f.cfg.Empty = runtime.Fragment(views...)
	return f
}

func (f ForView[T, K]) Transition(t anim.Transition) ForView[T, K] {
	f.cfg.Transition = t
	return f
}

func (f ForView[T, K]) Mount(m *runtime.Assembler) {
	runtime.MountRepeater(m, f.cfg)
}

// Keyed mounts buildFn(key) and fresh-mounts a clean subtree whenever key changes (@key).
func Keyed[K comparable](key runtime.In[K], buildFn func(K) runtime.View) runtime.View {
	return runtime.ViewFunc(func(m *runtime.Assembler) {
		runtime.MountKeyed(m, key, buildFn, anim.Transition{})
	})
}

// PortalView represents a <Portal> blueprint implementing runtime.View with optional Enter/Leave transitions.
type PortalView struct {
	layer string
	body  runtime.View
	trans anim.Transition
}

// Portal mounts children physically under layer (e.g. "modal", "popover") while
// keeping logical DI and teardown tethered to the caller component.
func Portal(layer string, children ...runtime.View) PortalView {
	return PortalView{
		layer: layer,
		body:  runtime.Fragment(children...),
	}
}

func (p PortalView) Transition(t anim.Transition) PortalView {
	p.trans = t
	return p
}

func (p PortalView) Mount(m *runtime.Assembler) {
	m.MountPortal(p.layer, p.body, p.trans)
}

// ErrorBoundary isolates panics inside children during Mount and Watch flushes.
func ErrorBoundary(
	fallback func(err any, reset func()) runtime.View,
	onError func(err any, stack []byte),
	children ...runtime.View,
) runtime.View {
	body := runtime.Fragment(children...)
	return runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountErrorBoundary(body, fallback, onError)
	})
}
