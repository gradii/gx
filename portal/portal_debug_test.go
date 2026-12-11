//go:build race || sigdebug

package portal

import (
	"strings"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

type noopHost struct {
	next runtime.NodeID
}

func (h *noopHost) CreateNode(_ runtime.WidgetDesc) runtime.NodeID                         { h.next++; return h.next }
func (h *noopHost) AddChild(_, _ runtime.NodeID, _ runtime.SubSlotID, _ int)               {}
func (h *noopHost) MoveChild(_, _ runtime.NodeID, _ runtime.SubSlotID, _ int)              {}
func (h *noopHost) Reparent(_, _ runtime.NodeID, _ runtime.SubSlotID, _ int)               {}
func (h *noopHost) RemoveAndFree(_, _ runtime.NodeID, _ runtime.SubSlotID)                 {}
func (h *noopHost) SetVisible(_ runtime.NodeID, _ bool)                                    {}
func (h *noopHost) SetBool(_ runtime.NodeID, _ runtime.PropID, _ bool)                     {}
func (h *noopHost) SetInt(_ runtime.NodeID, _ runtime.PropID, _ int)                       {}
func (h *noopHost) SetFloat(_ runtime.NodeID, _ runtime.PropID, _ float64)                 {}
func (h *noopHost) SetString(_ runtime.NodeID, _ runtime.PropID, _ string)                 {}
func (h *noopHost) SetColor(_ runtime.NodeID, _ runtime.PropID, _ style.RGBA)              {}
func (h *noopHost) SetVec2(_ runtime.NodeID, _ runtime.PropID, _ style.Vec2)               {}
func (h *noopHost) SetInsets(_ runtime.NodeID, _ runtime.PropID, _ style.Insets)           {}
func (h *noopHost) SetLayout(_ runtime.NodeID, _ style.LayoutSpec)                         {}
func (h *noopHost) SetClasses(_ runtime.NodeID, _ runtime.BaseThemeKind, _ []*style.Class) {}
func (h *noopHost) SetTestID(_ runtime.NodeID, _ string)                                   {}
func (h *noopHost) SetCustomProp(_ runtime.NodeID, _ runtime.PropID, _ any)                {}
func (h *noopHost) BindEvent(_ runtime.NodeID, _ runtime.EventID, _ any)                   {}
func (h *noopHost) Focus(_ runtime.NodeID)                                                 {}
func (h *noopHost) ReleaseFocus(_ runtime.NodeID)                                          {}
func (h *noopHost) HasFocus(_ runtime.NodeID) bool                                         { return false }
func (h *noopHost) FocusablesIn(_ runtime.NodeID) []runtime.Focusable                      { return nil }
func (h *noopHost) InitialFocusIn(_ runtime.NodeID) runtime.Focusable                      { return nil }
func (h *noopHost) SetInert(_ runtime.NodeID, _ bool)                                      {}
func (h *noopHost) ScrollTo(_ runtime.NodeID, _, _ int)                                    {}
func (h *noopHost) ScrollOffset(_ runtime.NodeID) (int, int)                               { return 0, 0 }
func (h *noopHost) GlobalRect(_ runtime.NodeID) style.Rect                                 { return style.Rect{} }
func (h *noopHost) CombinedMinSize(_ runtime.NodeID) style.Vec2                            { return style.Vec2{} }
func (h *noopHost) ViewportRect() style.Rect                                               { return style.Rect{} }
func (h *noopHost) SetGlobalPosition(_ runtime.NodeID, _ style.Vec2)                       {}
func (h *noopHost) HasIMEComposition(_ runtime.NodeID) bool                                { return false }
func (h *noopHost) StartTransition(_ runtime.NodeID, _ anim.Direction, _ anim.TransitionSpec, onDone func()) func() {
	if onDone != nil {
		onDone()
	}
	return func() {}
}
func (h *noopHost) StartTween(_ runtime.NodeID, _ anim.Tween, onDone func()) func() {
	if onDone != nil {
		onDone()
	}
	return func() {}
}

type fakeUnknownPortal struct{}

func (fakeUnknownPortal) Detach()                                         {}
func (fakeUnknownPortal) IsAttached() bool                                { return false }
func (fakeUnknownPortal) AttachedOutlet() Outlet                          { return nil }
func (fakeUnknownPortal) setAttachedHost(_ Outlet)                        {}
func (fakeUnknownPortal) prepareAttach(_ Outlet, _ *runtime.PortalAnchor) {}
func (fakeUnknownPortal) isNil() bool                                     { return false }
func (fakeUnknownPortal) attachToAnchor(_ Outlet, _ *runtime.PortalAnchor, _ []runtime.Binding, _ func()) (AttachedRef, func(), bool) {
	return nil, nil, false
}

func assertPanicsContaining(t *testing.T, label, substr string, fn func()) {
	t.Helper()
	defer func() {
		rec := recover()
		if rec == nil {
			t.Fatalf("%s: expected panic containing %q, got nil", label, substr)
		}
		msg, _ := rec.(string)
		if !strings.Contains(msg, substr) {
			t.Fatalf("%s: expected panic containing %q, got %v", label, substr, rec)
		}
	}()
	fn()
}

func TestPortalDebugErrorGuardsAll7Cases(t *testing.T) {
	srt := signals.NewRuntime()
	host := &noopHost{}
	rootRef := runtime.MountRoot(srt, host, 1, runtime.ViewFunc(func(_ *runtime.Assembler) {}))
	defer rootRef.Destroy()

	outlet := NewHostOutlet(rootRef.Tree(), 1)
	p1 := NewViewPortal(runtime.ViewFunc(func(_ *runtime.Assembler) {}), rootRef)
	p2 := NewViewPortal(runtime.ViewFunc(func(_ *runtime.Assembler) {}), rootRef)

	// 1. Null portal (untyped nil & typed nil) -> throwNullPortalError
	assertPanicsContaining(t, "nil-portal", "must provide a portal to attach", func() {
		outlet.Attach(nil)
	})
	var typedNilPortal *TemplatePortal[struct{}]
	assertPanicsContaining(t, "typed-nil-portal", "must provide a portal to attach", func() {
		outlet.Attach(typedNilPortal)
	})

	// 2. Null outlet (untyped nil & typed nil) -> throwNullPortalOutletError
	assertPanicsContaining(t, "nil-outlet", "attempting to attach a portal to a nil PortalOutlet", func() {
		p1.Attach(nil)
	})
	var typedNilOutlet *HostOutlet
	assertPanicsContaining(t, "typed-nil-outlet", "attempting to attach a portal to a nil PortalOutlet", func() {
		p1.Attach(typedNilOutlet)
	})

	// 3. Detach when not attached -> throwNoPortalAttachedError
	assertPanicsContaining(t, "detach-unattached", "attempting to detach a portal that is not attached to a host", func() {
		p1.Detach()
	})

	// 4. Attach when outlet already has a portal attached -> throwPortalAlreadyAttachedError
	p1.Attach(outlet)
	assertPanicsContaining(t, "already-attached-via-portal", "host already has a portal attached", func() {
		p2.Attach(outlet)
	})
	assertPanicsContaining(t, "already-attached-via-outlet", "host already has a portal attached", func() {
		outlet.Attach(p2)
	})
	outlet.Detach()

	// 5. Unknown portal type -> throwUnknownPortalTypeError
	assertPanicsContaining(t, "unknown-portal-type", "attempting to attach an unknown Portal type", func() {
		outlet.Attach(fakeUnknownPortal{})
	})

	// 6. Unparented NodePortal -> 'NodePortal content must be attached to a parent node' (portal.spec.ts:178-189, 763-773)
	orphanID := host.CreateNode(runtime.WidgetDesc{Name: "Orphan"})
	orphanPortal := NewNodeIDPortal(orphanID)
	assertPanicsContaining(t, "unparented-node-portal", "NodePortal content must be attached to a parent node", func() {
		orphanPortal.Attach(outlet)
	})

	// 7. Attach to already-disposed outlet -> throwPortalOutletAlreadyDisposedError
	outlet.Dispose()
	assertPanicsContaining(t, "disposed-outlet", "this PortalOutlet has already been disposed", func() {
		outlet.Attach(p1)
	})
}
