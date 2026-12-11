package portal

import "github.com/gradii/gx/runtime"

// HostOutlet attaches portals directly into an arbitrary physical host container NodeID
// (such as a named top-level overlay layer or an external Godot Control container;
// 1:1 Angular DomPortalOutlet).
type HostOutlet struct {
	baseOutlet
	targetParent  runtime.NodeID
	removeOnClose func()
}

// NewHostOutlet creates a HostOutlet projecting attached portals into targetParent.
func NewHostOutlet(tree *runtime.Tree, targetParent runtime.NodeID, defaultInj ...runtime.Injector) *HostOutlet {
	h := &HostOutlet{targetParent: targetParent}
	var anchor *runtime.PortalAnchor
	if tree != nil {
		anchor = tree.NewHostPortalAnchor(targetParent, runtime.SubSlotDefault, defaultInj...)
	}
	h.initBase(h, anchor)
	return h
}

// NewLayerOutlet creates a HostOutlet targeting a named portal layer registered on tree
// (e.g. "modal", "popover", "tooltip", "toast").
func NewLayerOutlet(tree *runtime.Tree, layer string, defaultInj ...runtime.Injector) *HostOutlet {
	var target runtime.NodeID
	if tree != nil {
		target = tree.ResolvePortalLayer(layer)
	}
	return NewHostOutlet(tree, target, defaultInj...)
}

func (h *HostOutlet) isNilOutlet() bool          { return h == nil }
func (h *HostOutlet) TargetNode() runtime.NodeID { return h.targetParent }

// OnHostDispose registers an optional host-container removal callback run when Dispose()
// permanently tears down this HostOutlet (analogous to DomPortalOutlet removing an owned wrapper element).
func (h *HostOutlet) OnHostDispose(fn func()) {
	if h != nil {
		h.removeOnClose = fn
	}
}

func (h *HostOutlet) Dispose() {
	if h == nil || h.disposed {
		return
	}
	h.baseOutlet.Dispose()
	if h.removeOnClose != nil {
		fn := h.removeOnClose
		h.removeOnClose = nil
		fn()
	}
}

// InlineOutlet is the live handle exposed by an inline <PortalOutlet> or OutletView
// inside a component template (bound via `ref={&u.outlet}` or `OutletView.BindRef`;
// 1:1 Angular CdkPortalOutlet).
type InlineOutlet struct {
	baseOutlet
	initialized bool
}

func (o *InlineOutlet) isNilOutlet() bool { return o == nil }

func (o *InlineOutlet) syncBoundPortal(next Any) {
	// Guard matching CdkPortalOutlet.portal setter (portal-directives.ts:79-85):
	// if `portal` evaluates nil before initialization completes while a portal was
	// already attached programmatically, preserve the programmatically attached portal.
	if o.HasAttached() && isNilPortal(next) && !o.initialized {
		o.initialized = true
		return
	}
	o.initialized = true
	if o.attachedPortal == next && (!isNilPortal(next) || !o.HasAttached()) {
		return
	}
	if o.HasAttached() {
		o.Detach()
	}
	if !isNilPortal(next) {
		o.Attach(next)
	}
}

// OutletView is a declarative runtime.View placing an inline PortalOutlet at the current
// template position (used both by pure-Go UI components and AOT-compiled <PortalOutlet>).
type OutletView struct {
	Portal     runtime.In[Any]
	Ref        *runtime.Ref[*InlineOutlet]
	OnAttached func(AttachedRef)
	bindOut    func(*InlineOutlet)
	clearOut   func(*InlineOutlet)
}

// OutletRefTarget constrains compile-time valid ref={...} targets on <PortalOutlet>.
type OutletRefTarget interface {
	**InlineOutlet | *Outlet | *runtime.Ref[*InlineOutlet] | *runtime.Ref[Outlet] | func(*InlineOutlet)
}

// BindOutletRef binds an InlineOutlet reference on v to target and clears target
// automatically when the outlet's enclosing block unmounts.
func BindOutletRef[R OutletRefTarget](v OutletView, target R) OutletView {
	switch dst := any(target).(type) {
	case **InlineOutlet:
		if dst != nil {
			v.bindOut = func(o *InlineOutlet) { *dst = o }
			v.clearOut = func(o *InlineOutlet) {
				if *dst == o {
					*dst = nil
				}
			}
		}
	case *Outlet:
		if dst != nil {
			v.bindOut = func(o *InlineOutlet) { *dst = o }
			v.clearOut = func(o *InlineOutlet) {
				if *dst == Outlet(o) {
					*dst = nil
				}
			}
		}
	case *runtime.Ref[*InlineOutlet]:
		v.Ref = dst
	case *runtime.Ref[Outlet]:
		if dst != nil {
			v.bindOut = func(o *InlineOutlet) { dst.Set(o) }
			v.clearOut = func(o *InlineOutlet) {
				if cur, ok := dst.Get(); ok && cur == Outlet(o) {
					dst.Clear()
				}
			}
		}
	case func(*InlineOutlet):
		v.bindOut = dst
	}
	return v
}

// NewOutletView creates a declarative inline PortalOutlet bound to an optional reactive In[Any].
func NewOutletView(in ...runtime.In[Any]) OutletView {
	var v OutletView
	if len(in) > 0 {
		v.Portal = in[0]
	}
	return v
}

func (v OutletView) BindRef(ref *runtime.Ref[*InlineOutlet]) OutletView {
	v.Ref = ref
	return v
}

func (v OutletView) Attached(fn func(AttachedRef)) OutletView {
	v.OnAttached = fn
	return v
}

func (v OutletView) Mount(m *runtime.Assembler) {
	out := &InlineOutlet{}
	anchor := m.NewInlinePortalAnchor(func() {
		if v.Ref != nil {
			v.Ref.Clear()
		}
		if v.clearOut != nil {
			v.clearOut(out)
		}
		out.Dispose()
	})
	out.initBase(out, anchor)
	out.onAttached = v.OnAttached

	if v.Ref != nil {
		v.Ref.Set(out)
	}
	if v.bindOut != nil {
		v.bindOut(out)
	}

	if !v.Portal.IsSet() {
		out.initialized = true
		return
	}

	if staticVal, ok := v.Portal.Static(); ok {
		out.syncBoundPortal(staticVal)
		return
	}

	subHead := &runtime.BlockHead{}
	m.EnterAOTSub(subHead, &runtime.TViewPortalOutlet)
	m.WatchBlock(subHead, false, func() {
		next := v.Portal.Get()
		m.Runtime().UntrackDo(func() {
			out.syncBoundPortal(next)
		})
	})
	m.LeaveAOT()
}
