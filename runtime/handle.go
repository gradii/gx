package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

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

// Measurable queries and positions live screen bounding geometry.
type Measurable interface {
	NodeHandle
	GlobalRect() style.Rect
	CombinedMinSize() style.Vec2
	SetGlobalPosition(pos style.Vec2)
	Host() Host
}

// ControlHandle combines Focusable, Scrollable, Measurable, and native Tween execution.
type ControlHandle interface {
	Focusable
	Scrollable
	Measurable
	Tween(tw anim.Tween, onDone ...func()) (cancel func())
}

type hostControlHandle struct {
	host Host
	id   NodeID
}

func (h hostControlHandle) NodeID() NodeID                   { return h.id }
func (h hostControlHandle) Host() Host                       { return h.host }
func (h hostControlHandle) Focus()                           { h.host.Focus(h.id) }
func (h hostControlHandle) ReleaseFocus()                    { h.host.ReleaseFocus(h.id) }
func (h hostControlHandle) HasFocus() bool                   { return h.host.HasFocus(h.id) }
func (h hostControlHandle) ScrollTo(x, y int)                { h.host.ScrollTo(h.id, x, y) }
func (h hostControlHandle) ScrollOffset() (int, int)         { return h.host.ScrollOffset(h.id) }
func (h hostControlHandle) GlobalRect() style.Rect           { return h.host.GlobalRect(h.id) }
func (h hostControlHandle) CombinedMinSize() style.Vec2      { return h.host.CombinedMinSize(h.id) }
func (h hostControlHandle) SetGlobalPosition(pos style.Vec2) { h.host.SetGlobalPosition(h.id, pos) }
func (h hostControlHandle) Tween(tw anim.Tween, onDone ...func()) func() {
	var cb func()
	if len(onDone) > 0 {
		cb = onDone[0]
	}
	if h.host == nil {
		if cb != nil {
			cb()
		}
		return func() {}
	}
	return h.host.StartTween(h.id, tw, cb)
}

// NewControlHandle wraps (host, id) as a typed ControlHandle.
func NewControlHandle(host Host, id NodeID) ControlHandle {
	return hostControlHandle{host: host, id: id}
}

type refState[H any] struct {
	val H
	ok  bool
}

type refReactive[H any] struct {
	srt *signals.Runtime
	sig *signals.Signal[refState[H]]
}

// Ref[H] holds a lifecycle-managed handle to a mounted child widget or component
// (automatically cleared when the bound target unmounts).
//
// Zero-value Ref[H] performs zero heap allocations for imperative reads in event
// handlers and OnMount hooks. Calling Track(c) (or creating via NewRef(c)) upgrades
// Ref[H] to a reactive signal (1:1 with Angular viewChild()), notifying any Effect
// or Computed reading Get() whenever the referenced node mounts, rebinds, or unmounts.
type Ref[H any] struct {
	val    H
	rx     *refReactive[H]
	nodeID NodeID
	ok     bool
}

// NewRef allocates a reactive *Ref[H] tracked on c's Runtime (ideal for ui.Comp
// functional components that read the ref inside c.Effect or Computed).
func NewRef[H any](c *Ctx) *Ref[H] {
	r := &Ref[H]{}
	return r.Track(c)
}

// Track upgrades r in-place so Get() records reactive dependencies on c's Runtime
// whenever read inside c.Effect, Computed, or Watch. Idempotent if called more than once.
func (r *Ref[H]) Track(c *Ctx) *Ref[H] {
	if r == nil || c == nil || c.block == nil || r.rx != nil {
		return r
	}
	srt := c.Runtime()
	r.rx = &refReactive[H]{
		srt: srt,
		sig: srt.NewSignal(
			refState[H]{val: r.val, ok: r.ok},
			signals.SignalOptions[refState[H]]{Equal: AlwaysUpdate[refState[H]]},
		),
	}
	return r
}

func (r *Ref[H]) notifyReactive() {
	if r.rx != nil {
		st := refState[H]{val: r.val, ok: r.ok}
		r.rx.srt.UntrackDo(func() {
			r.rx.sig.Set(st)
		})
	}
}

func (r *Ref[H]) bindNode(v H, id NodeID) {
	if r == nil {
		return
	}
	r.val = v
	r.nodeID = id
	r.ok = true
	r.notifyReactive()
}

func (r *Ref[H]) Set(v H) {
	if r == nil {
		return
	}
	r.val = v
	r.nodeID = 0
	r.ok = true
	r.notifyReactive()
}

func (r *Ref[H]) Clear() {
	if r == nil || !r.ok {
		return
	}
	var zero H
	r.val = zero
	r.nodeID = 0
	r.ok = false
	r.notifyReactive()
}

// ClearIfNode clears r only if r has not already been rebound to a different NodeID.
func (r *Ref[H]) ClearIfNode(id NodeID) {
	if r == nil || !r.ok {
		return
	}
	if r.nodeID != 0 && r.nodeID != id {
		return
	}
	var zero H
	r.val = zero
	r.nodeID = 0
	r.ok = false
	r.notifyReactive()
}

func (r *Ref[H]) Get() (H, bool) {
	if r == nil {
		var zero H
		return zero, false
	}
	if r.rx != nil {
		st := r.rx.sig.Get()
		return st.val, st.ok
	}
	if !r.ok {
		var zero H
		return zero, false
	}
	return r.val, true
}

func (r *Ref[H]) Must() H {
	v, ok := r.Get()
	if !ok {
		panic(fmt.Sprintf("gx/runtime: Ref[%T] accessed while unmounted", v))
	}
	return v
}
