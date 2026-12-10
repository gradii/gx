package ui

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
)

// MountComp mounts a Pure-Go component struct inside a DynamicBlock frame.
func MountComp(m *runtime.Assembler, name string, mods runtime.Mods, initFn func(*runtime.Ctx), buildFn func(*runtime.Ctx) runtime.View) {
	m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: name}, mods, initFn, buildFn)
}

// --- Declarative Control-Flow Views (Option A Pure Go) ---

// WhenView represents an @if / @else if / @else blueprint implementing runtime.View.
type WhenView struct {
	clauses []runtime.CondClause
	elseV   runtime.View
	trans   anim.Transition
}

func When(cond runtime.In[bool], thenViews ...runtime.View) WhenView {
	return WhenView{
		clauses: []runtime.CondClause{{Cond: cond, Render: runtime.Fragment(thenViews...)}},
	}
}

func (w WhenView) ElseIf(cond runtime.In[bool], views ...runtime.View) WhenView {
	cp := make([]runtime.CondClause, len(w.clauses)+1)
	copy(cp, w.clauses)
	cp[len(w.clauses)] = runtime.CondClause{Cond: cond, Render: runtime.Fragment(views...)}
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

func For[T any, K comparable](items runtime.In[[]T], keyFn func(T) K, rowFn func(row *runtime.RowCtx[T, K]) runtime.View) ForView[T, K] {
	return ForView[T, K]{
		cfg: runtime.RepeaterConfig[T, K]{
			Items: items,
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
