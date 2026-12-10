package runtime

import (
	"fmt"

	"github.com/gradii/gx/style"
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
		panic(fmt.Sprintf("gx/runtime: Ref[%T] accessed while unmounted", v))
	}
	return v
}
