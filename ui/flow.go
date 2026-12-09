package ui

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/rt"
)

// MountComp mounts a Pure-Go component struct inside a DynamicBlock frame.
func MountComp(m *rt.Assembler, name string, mods rt.Mods, initFn func(*rt.Ctx), buildFn func(*rt.Ctx) rt.View) {
	m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: name}, mods, initFn, buildFn)
}

// --- Declarative Control-Flow Views (Option A Pure Go) ---

// WhenView represents an @if / @else if / @else blueprint implementing rt.View.
type WhenView struct {
	clauses []rt.CondClause
	elseV   rt.View
	trans   anim.Transition
}

func When(cond rt.In[bool], thenViews ...rt.View) WhenView {
	return WhenView{
		clauses: []rt.CondClause{{Cond: cond, Render: rt.Fragment(thenViews...)}},
	}
}

func (w WhenView) ElseIf(cond rt.In[bool], views ...rt.View) WhenView {
	cp := make([]rt.CondClause, len(w.clauses)+1)
	copy(cp, w.clauses)
	cp[len(w.clauses)] = rt.CondClause{Cond: cond, Render: rt.Fragment(views...)}
	w.clauses = cp
	return w
}

func (w WhenView) Else(views ...rt.View) WhenView {
	w.elseV = rt.Fragment(views...)
	return w
}

func (w WhenView) Transition(t anim.Transition) WhenView {
	w.trans = t
	return w
}

func (w WhenView) Mount(m *rt.Assembler) {
	m.MountConditional(w.clauses, w.elseV, w.trans)
}

// WhenVal mounts thenFn(narrowedVal) when read() returns (val, true).
func WhenVal[T any](read func() (T, bool), thenFn func(rt.In[T]) rt.View, elseViews ...rt.View) rt.View {
	elseV := rt.Fragment(elseViews...)
	return rt.ViewFunc(func(m *rt.Assembler) {
		rt.MountWhenVal(m, read, thenFn, elseV, anim.Transition{})
	})
}

// Switch mounts the branch matching key.Get().
func Switch[K comparable](key rt.In[K], cases map[K]rt.View, fallback ...rt.View) rt.View {
	fb := rt.Fragment(fallback...)
	return rt.ViewFunc(func(m *rt.Assembler) {
		rt.MountSwitch(m, key, cases, fb, anim.Transition{})
	})
}

// ForView represents an Angular @for blueprint implementing rt.View.
type ForView[T any, K comparable] struct {
	cfg rt.RepeaterConfig[T, K]
}

func For[T any, K comparable](items rt.In[[]T], keyFn func(T) K, rowFn func(row *rt.RowCtx[T, K]) rt.View) ForView[T, K] {
	return ForView[T, K]{
		cfg: rt.RepeaterConfig[T, K]{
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

func (f ForView[T, K]) Empty(views ...rt.View) ForView[T, K] {
	f.cfg.Empty = rt.Fragment(views...)
	return f
}

func (f ForView[T, K]) Transition(t anim.Transition) ForView[T, K] {
	f.cfg.Transition = t
	return f
}

func (f ForView[T, K]) Mount(m *rt.Assembler) {
	rt.MountRepeater(m, f.cfg)
}

// Keyed mounts buildFn(key) and fresh-mounts a clean subtree whenever key changes (@key).
func Keyed[K comparable](key rt.In[K], buildFn func(K) rt.View) rt.View {
	return rt.ViewFunc(func(m *rt.Assembler) {
		rt.MountKeyed(m, key, buildFn, anim.Transition{})
	})
}

// PortalView represents a <Portal> blueprint implementing rt.View with optional Enter/Leave transitions.
type PortalView struct {
	layer string
	body  rt.View
	trans anim.Transition
}

// Portal mounts children physically under layer (e.g. "modal", "popover") while
// keeping logical DI and teardown tethered to the caller component.
func Portal(layer string, children ...rt.View) PortalView {
	return PortalView{
		layer: layer,
		body:  rt.Fragment(children...),
	}
}

func (p PortalView) Transition(t anim.Transition) PortalView {
	p.trans = t
	return p
}

func (p PortalView) Mount(m *rt.Assembler) {
	m.MountPortal(p.layer, p.body, p.trans)
}

// ErrorBoundary isolates panics inside children during Mount and Watch flushes.
func ErrorBoundary(
	fallback func(err any, reset func()) rt.View,
	onError func(err any, stack []byte),
	children ...rt.View,
) rt.View {
	body := rt.Fragment(children...)
	return rt.ViewFunc(func(m *rt.Assembler) {
		m.MountErrorBoundary(body, fallback, onError)
	})
}
