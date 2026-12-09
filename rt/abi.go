// Package rt implements the zero-VDOM, zero-reflection reactive UI instruction
// kernel shared identically by hand-written Go components (Option A) and
// AOT-compiled .gx templates (Option B).
package rt

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// View is the universal component and element mount blueprint contract.
// Mount executes once inside UntrackDo when a component or structural branch
// enters the tree, assembling host controls and attaching fine-grained Watch blocks.
type View interface {
	Mount(m *Assembler)
}

// ViewFunc adapts a plain mount function to the View interface.
type ViewFunc func(m *Assembler)

func (f ViewFunc) Mount(m *Assembler) {
	if f != nil {
		f(m)
	}
}

type fragmentView []View

func (f fragmentView) Mount(m *Assembler) {
	for _, v := range f {
		if v != nil {
			v.Mount(m)
		}
	}
}

// Fragment groups zero or more child Views without creating any wrapper host node.
func Fragment(views ...View) View {
	if len(views) == 0 {
		return nil
	}
	if len(views) == 1 {
		return views[0]
	}
	return fragmentView(views)
}

// Getter is satisfied natively by *signals.Signal[T], signals.ReadonlySignal[T],
// *signals.Computed[T], *signals.LinkedSignal[T], and zero-node Map lenses.
type Getter[T any] interface {
	Get() T
}

// ReadWriter is satisfied natively by *signals.Signal[T] and *signals.LinkedSignal[T].
type ReadWriter[T any] interface {
	Get() T
	Set(T)
}

// In[T] is a zero-boxing value struct holding either an inline static literal T
// (sig == nil -> 0 heap allocs, 0 Watch bindings) or a reactive Getter[T], with
// explicit set tracking so omitted props trigger component defaults even when
// 0 / "" / false is passed explicitly.
type In[T any] struct {
	val T
	sig Getter[T]
	set bool
}

// V wraps a static literal value T into an In[T] with zero heap allocation.
func V[T any](lit T) In[T] {
	return In[T]{val: lit, set: true}
}

// S wraps a reactive signal/computed Getter[T] into an In[T].
func S[T any](sig Getter[T]) In[T] {
	if sig == nil {
		return In[T]{}
	}
	return In[T]{sig: sig, set: true}
}

type fnGetter[T any] struct {
	fn func() T
}

func (f fnGetter[T]) Get() T { return f.fn() }

// Fn wraps an arbitrary reactive getter expression into an In[T].
func Fn[T any](fn func() T) In[T] {
	if fn == nil {
		return In[T]{}
	}
	return In[T]{sig: fnGetter[T]{fn: fn}, set: true}
}

type mapGetter[T, R any] struct {
	src Getter[T]
	fn  func(T) R
}

func (m mapGetter[T, R]) Get() R { return m.fn(m.src.Get()) }

// Map derives a projected In[R] from src without allocating a heap Computed node.
// Static inputs fold immediately at call time into a static V(fn(val)).
func Map[T, R any](src In[T], project func(T) R) In[R] {
	if !src.set || project == nil {
		return In[R]{}
	}
	if src.sig == nil {
		return V(project(src.val))
	}
	return In[R]{
		sig: mapGetter[T, R]{src: src.sig, fn: project},
		set: true,
	}
}

// IsSet reports whether the caller explicitly supplied this input.
func (in In[T]) IsSet() bool { return in.set }

// Static returns (value, true) if in holds a static literal (0 reactive dependencies).
func (in In[T]) Static() (T, bool) {
	if in.set && in.sig == nil {
		return in.val, true
	}
	var zero T
	return zero, false
}

// IsReactive reports whether in is backed by a dynamic reactive Getter.
func (in In[T]) IsReactive() bool { return in.set && in.sig != nil }

// Get reads the current value (recording a reactive dependency if backed by a Signal).
func (in In[T]) Get() T {
	if !in.set {
		var zero T
		return zero
	}
	if in.sig != nil {
		return in.sig.Get()
	}
	return in.val
}

// WithDefault returns V(def) when in was omitted (!in.IsSet()), otherwise in.
func (in In[T]) WithDefault(def T) In[T] {
	if !in.set {
		return V(def)
	}
	return in
}

// Action is a nil-safe zero-argument output callback.
type Action func()

// Emit dispatches Action safely inside Batch + UntrackDo when srt is non-nil.
func (a Action) Emit(srt *signals.Runtime) {
	if a == nil {
		return
	}
	if srt == nil {
		a()
		return
	}
	srt.Batch(func() {
		srt.UntrackDo(a)
	})
}

// Out[E] is a nil-safe typed event output emitter.
type Out[E any] func(E)

// Emit dispatches ev safely inside Batch + UntrackDo when srt is non-nil.
func (o Out[E]) Emit(srt *signals.Runtime, ev E) {
	if o == nil {
		return
	}
	if srt == nil {
		o(ev)
		return
	}
	srt.Batch(func() {
		srt.UntrackDo(func() { o(ev) })
	})
}

// Model[T] represents a two-way reactive binding (In[T] + Out[T]), supporting
// both controlled external signals and uncontrolled component-local fallback via Ctx.UseModel.
type Model[T any] struct {
	In  In[T]
	Out Out[T]
}

// Bind creates a two-way Model[T] directly from a writable *signals.Signal[T] or *signals.LinkedSignal[T].
func Bind[T any](rw ReadWriter[T]) Model[T] {
	if rw == nil {
		return Model[T]{}
	}
	return Model[T]{
		In:  S[T](rw),
		Out: func(v T) { rw.Set(v) },
	}
}

// Controlled creates a two-way Model[T] from an arbitrary reactive reader and custom write interceptor.
func Controlled[T any](read In[T], write func(T)) Model[T] {
	return Model[T]{
		In:  read,
		Out: Out[T](write),
	}
}

func (m Model[T]) IsBound() bool                    { return m.In.IsSet() || m.Out != nil }
func (m Model[T]) Get() T                           { return m.In.Get() }
func (m Model[T]) Set(srt *signals.Runtime, next T) { m.Out.Emit(srt, next) }

// CondClass pairs a style.Class with a reactive boolean condition (for `class:active={cond}`).
type CondClass struct {
	Class *style.Class
	When  In[bool]
}

// Mods bundles external layout, class, visibility, tooltip, transition, and test-ID
// modifiers passed by a caller onto a single-root component or native element.
type Mods struct {
	Layout      style.LayoutSpec
	Classes     []*style.Class
	CondClasses []CondClass
	Hidden      In[bool]
	Tooltip     In[string]
	Transition  anim.Transition
	TestID      string
}

// HasLayoutOrClass reports whether Mods carries visual class or box-layout overrides
// (which are forbidden on multi-root fragment components).
func (m Mods) HasLayoutOrClass() bool {
	return m.Layout.Mask != 0 || len(m.Classes) > 0 || len(m.CondClasses) > 0 || m.Tooltip.IsSet()
}

// Merge appends/overlays next onto m in deterministic priority order.
func (m Mods) Merge(next Mods) Mods {
	m.Layout = m.Layout.Merge(next.Layout)
	if len(next.Classes) > 0 {
		cp := make([]*style.Class, 0, len(m.Classes)+len(next.Classes))
		cp = append(cp, m.Classes...)
		cp = append(cp, next.Classes...)
		m.Classes = cp
	}
	if len(next.CondClasses) > 0 {
		cp := make([]CondClass, 0, len(m.CondClasses)+len(next.CondClasses))
		cp = append(cp, m.CondClasses...)
		cp = append(cp, next.CondClasses...)
		m.CondClasses = cp
	}
	if next.Hidden.IsSet() {
		m.Hidden = next.Hidden
	}
	if next.Tooltip.IsSet() {
		m.Tooltip = next.Tooltip
	}
	if !next.Transition.IsZero() {
		m.Transition = next.Transition
	}
	if next.TestID != "" {
		m.TestID = next.TestID
	}
	return m
}

// --- Imperative ViewChild / Ref[H] Capability Handles ---

// NodeHandle exposes the underlying opaque NodeID (used by gx/godot.ControlOf).
type NodeHandle interface {
	NodeID() NodeID
}

// Focusable provides host-agnostic keyboard/GUI focus control.
type Focusable interface {
	NodeHandle
	Focus()
	ReleaseFocus()
	HasFocus() bool
}

// Scrollable provides host-agnostic scroll offset control.
type Scrollable interface {
	NodeHandle
	ScrollTo(x, y int)
	ScrollOffset() (x, y int)
}

// Measurable queries live screen bounding rect and combined minimum size.
type Measurable interface {
	NodeHandle
	GlobalRect() style.Rect
	CombinedMinSize() style.Vec2
}

// ControlHandle combines Focusable, Scrollable, and Measurable for native controls.
type ControlHandle interface {
	Focusable
	Scrollable
	Measurable
}

type hostControlHandle struct {
	host Host
	id   NodeID
}

func (h hostControlHandle) NodeID() NodeID              { return h.id }
func (h hostControlHandle) Focus()                      { h.host.Focus(h.id) }
func (h hostControlHandle) ReleaseFocus()               { h.host.ReleaseFocus(h.id) }
func (h hostControlHandle) HasFocus() bool              { return h.host.HasFocus(h.id) }
func (h hostControlHandle) ScrollTo(x, y int)           { h.host.ScrollTo(h.id, x, y) }
func (h hostControlHandle) ScrollOffset() (int, int)    { return h.host.ScrollOffset(h.id) }
func (h hostControlHandle) GlobalRect() style.Rect      { return h.host.GlobalRect(h.id) }
func (h hostControlHandle) CombinedMinSize() style.Vec2 { return h.host.CombinedMinSize(h.id) }

// NewControlHandle wraps (host, id) as a typed ControlHandle.
func NewControlHandle(host Host, id NodeID) ControlHandle {
	return hostControlHandle{host: host, id: id}
}

// Ref[H] holds a lifecycle-managed imperative handle to a mounted child widget
// or component (automatically cleared when the target unmounts).
type Ref[H any] struct {
	val H
	ok  bool
}

func (r *Ref[H]) Set(v H) {
	if r != nil {
		r.val = v
		r.ok = true
	}
}

func (r *Ref[H]) Clear() {
	if r != nil {
		var zero H
		r.val = zero
		r.ok = false
	}
}

func (r *Ref[H]) Get() (H, bool) {
	if r == nil || !r.ok {
		var zero H
		return zero, false
	}
	return r.val, true
}

func (r *Ref[H]) Must() H {
	v, ok := r.Get()
	if !ok {
		panic(fmt.Sprintf("gx/rt: Ref[%T] accessed while unmounted", v))
	}
	return v
}
