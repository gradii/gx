package portal

import "github.com/gradii/gx/runtime"

// Outlet is a target slot capable of hosting a single attached Portal at a time
// (1:1 with Angular CDK PortalOutlet).
type Outlet interface {
	Attach(p Any) AttachedRef
	AttachWithBindings(p Any, extraBindings ...runtime.Binding) AttachedRef
	Detach()
	Dispose()
	HasAttached() bool
	Portal() Any
	AttachedRef() AttachedRef
	isNilOutlet() bool
	releaseForHandoff(p Any)
}

func isNilOutlet(h Outlet) bool {
	return h == nil || h.isNilOutlet()
}

// baseOutlet implements the shared attachment, detachment, and disposal state machine
// for HostOutlet (DomPortalOutlet) and InlineOutlet (CdkPortalOutlet) (1:1 BasePortalOutlet).
type baseOutlet struct {
	self           Outlet
	anchor         *runtime.PortalAnchor
	attachedPortal Any
	attachedRef    AttachedRef
	disposeFn      func()
	onAttached     func(AttachedRef)
	onExtDetach    func()
	attachGen      uint64
	disposed       bool
}

func (o *baseOutlet) initBase(self Outlet, anchor *runtime.PortalAnchor) {
	o.self = self
	o.anchor = anchor
}

func (o *baseOutlet) isNilOutlet() bool             { return o == nil }
func (o *baseOutlet) Anchor() *runtime.PortalAnchor { return o.anchor }
func (o *baseOutlet) IsDisposed() bool              { return o == nil || o.disposed }
func (o *baseOutlet) HasAttached() bool             { return o != nil && !isNilPortal(o.attachedPortal) }
func (o *baseOutlet) Portal() Any                   { return o.attachedPortal }
func (o *baseOutlet) AttachedRef() AttachedRef      { return o.attachedRef }

func (o *baseOutlet) releaseForHandoff(p Any) {
	if o == nil || o.attachedPortal != p {
		return
	}
	o.attachGen++
	o.attachedPortal = nil
	o.attachedRef = nil
	o.disposeFn = nil
	p.setAttachedHost(nil)
}

// SetDisposeFn registers a cleanup callback invoked on the next Detach() or Dispose()
// (even if no Portal is currently attached when Dispose() runs; 1:1 portal.spec.ts:736-747).
func (o *baseOutlet) SetDisposeFn(fn func()) {
	if o != nil {
		o.disposeFn = fn
	}
}

// OnExternalDetach registers a callback invoked if the attached portal's logical
// Origin tears down while still attached to this Outlet.
func (o *baseOutlet) OnExternalDetach(fn func()) {
	if o != nil {
		o.onExtDetach = fn
	}
}

func (o *baseOutlet) invokeDisposeFn() {
	if o != nil && o.disposeFn != nil {
		fn := o.disposeFn
		o.disposeFn = nil
		fn()
	}
}

// Attach mounts p into this Outlet and returns its AttachedRef.
// If p is currently attached to another Outlet, p automatically detaches (or hands off
// in a single Reparent for NodePortal) before attaching to this Outlet.
func (o *baseOutlet) Attach(p Any) AttachedRef {
	return o.AttachWithBindings(p)
}

// AttachWithBindings mounts p into this Outlet with additional per-attachment DI bindings
// scoped strictly to this mount (used by OverlayService to inject OverlayRefToken/FocusScopeToken
// regardless of whether p uses WithInjector, WithOrigin, or Outlet fallback DI).
func (o *baseOutlet) AttachWithBindings(p Any, extraBindings ...runtime.Binding) AttachedRef {
	if o == nil {
		checkNotNilOutlet(nil)
		return nil
	}
	checkOutletNotDisposed(o.disposed)
	checkNotNilPortal(p)
	checkPortalNotAlreadyAttached(o.outer())
	if o.disposed || isNilPortal(p) || o.HasAttached() {
		return nil
	}

	p.prepareAttach(o.outer(), o.anchor)

	o.attachGen++
	gen := o.attachGen
	ref, cleanup, known := p.attachToAnchor(o.outer(), o.anchor, extraBindings, func() {
		if o.attachGen == gen && o.attachedPortal == p {
			p.setAttachedHost(nil)
			o.attachedPortal = nil
			o.attachedRef = nil
			o.disposeFn = nil
			if o.onExtDetach != nil {
				o.onExtDetach()
			}
		}
	})
	if !known {
		checkKnownPortalType()
		return nil
	}
	if ref == nil {
		return nil
	}
	p.setAttachedHost(o.outer())
	o.attachedPortal = p
	o.attachedRef = ref
	o.disposeFn = cleanup
	if o.onAttached != nil {
		o.onAttached(ref)
	}
	return ref
}

// Detach unmounts any currently attached Portal without permanently disposing this Outlet.
func (o *baseOutlet) Detach() {
	if o == nil {
		return
	}
	o.attachGen++
	if !isNilPortal(o.attachedPortal) {
		p := o.attachedPortal
		o.attachedPortal = nil
		o.attachedRef = nil
		p.setAttachedHost(nil)
	} else {
		o.attachedRef = nil
	}
	o.invokeDisposeFn()
}

// Dispose detaches any attached Portal, runs any registered dispose callback, and
// permanently marks this Outlet as disposed.
func (o *baseOutlet) Dispose() {
	if o == nil || o.disposed {
		return
	}
	if o.HasAttached() {
		o.Detach()
	} else {
		o.invokeDisposeFn()
	}
	o.attachedRef = nil
	o.attachedPortal = nil
	o.disposed = true
}

func (o *baseOutlet) outer() Outlet {
	if o.self != nil {
		return o.self
	}
	return o
}

// AttachComponent attaches a typed *ComponentPortal[T] to host and returns *ComponentRef[T]
// (1:1 helper corresponding to `outlet.attachComponentPortal(portal)`).
func AttachComponent[T runtime.View](host Outlet, p *ComponentPortal[T]) *ComponentRef[T] {
	if p == nil {
		checkNotNilPortal(nil)
		return nil
	}
	return p.Attach(host)
}

// AttachTemplate attaches a typed *TemplatePortal[C] to host and returns *EmbeddedViewRef[C]
// (1:1 helper corresponding to `outlet.attachTemplatePortal(portal)`).
func AttachTemplate[C any](host Outlet, p *TemplatePortal[C]) *EmbeddedViewRef[C] {
	if p == nil {
		checkNotNilPortal(nil)
		return nil
	}
	return p.Attach(host)
}

// AttachNode attaches a *NodePortal to host and returns *NodeRef
// (1:1 helper corresponding to `outlet.attachDomPortal(portal)`).
func AttachNode(host Outlet, p *NodePortal) *NodeRef {
	if p == nil {
		checkNotNilPortal(nil)
		return nil
	}
	return p.Attach(host)
}

// AttachWithBindings attaches p to host with extra per-mount DI bindings.
func AttachWithBindings(host Outlet, p Any, extraBindings ...runtime.Binding) AttachedRef {
	if isNilOutlet(host) {
		checkNotNilOutlet(nil)
		return nil
	}
	if isNilPortal(p) {
		checkNotNilPortal(nil)
		return nil
	}
	return host.AttachWithBindings(p, extraBindings...)
}
