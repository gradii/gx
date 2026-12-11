// Package portal implements a zero-reflection Go port of Angular CDK's @angular/cdk/portal,
// decoupling dynamic UI payloads (ComponentPortal, TemplatePortal, NodePortal) from
// arbitrary physical or inline rendering targets (Outlet, HostOutlet, InlineOutlet).
package portal

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
)

// AttachedRef is implemented by *ComponentRef[T], *EmbeddedViewRef[C], and *NodeRef
// returned when a Portal attaches to an Outlet.
type AttachedRef interface {
	RootNodes() []runtime.NodeID
	Detach()
}

// Any is the common non-generic interface implemented by *ComponentPortal[T],
// *TemplatePortal[C], and *NodePortal so heterogeneous portals can be stored in
// signals, passed through component inputs, and attached to any Outlet.
type Any interface {
	Detach()
	IsAttached() bool
	AttachedOutlet() Outlet
	isNil() bool
	setAttachedHost(host Outlet)
	prepareAttach(nextHost Outlet, nextAnchor *runtime.PortalAnchor)
	attachToAnchor(host Outlet, anchor *runtime.PortalAnchor, extra []runtime.Binding, onExtDestroy func()) (AttachedRef, func(), bool)
}

func mergePortalBindings(base, extra []runtime.Binding) []runtime.Binding {
	if len(extra) == 0 {
		return base
	}
	if len(base) == 0 {
		return extra
	}
	cp := make([]runtime.Binding, len(base)+len(extra))
	copy(cp, base)
	copy(cp[len(base):], extra)
	return cp
}

func isNilPortal(p Any) bool {
	return p == nil || p.isNil()
}

type portalConfig struct {
	origin    runtime.Origin
	hasOrigin bool
	injector  runtime.Injector
	bindings  []runtime.Binding
	mods      runtime.Mods
	hasMods   bool
}

// Option configures a ComponentPortal or TemplatePortal.
type Option func(*portalConfig)

// WithOrigin specifies where the attached component or template lives in the logical
// component tree (controlling lifecycle ownership and default DI ancestry when no
// explicit WithInjector is set; 1:1 with Angular ComponentPortal.viewContainerRef).
func WithOrigin(src runtime.OriginSource) Option {
	return func(c *portalConfig) {
		if src != nil {
			c.origin = src.PortalOrigin()
			c.hasOrigin = true
		}
	}
}

// WithInjector overrides the DI Injector used when instantiating the portal's view
// (taking highest priority over WithOrigin and the destination Outlet's Injector).
func WithInjector(inj runtime.Injector) Option {
	return func(c *portalConfig) {
		c.injector = inj
	}
}

// WithBindings attaches per-mount DI bindings scoped strictly to this portal attachment
// (any lazy BindFactory Destroyer instances are cleaned up automatically on Detach).
func WithBindings(bindings ...runtime.Binding) Option {
	return func(c *portalConfig) {
		if len(bindings) > 0 {
			cp := make([]runtime.Binding, len(c.bindings)+len(bindings))
			copy(cp, c.bindings)
			copy(cp[len(c.bindings):], bindings)
			c.bindings = cp
		}
	}
}

// WithMods overlays external runtime.Mods (classes, conditional classes, layout,
// tooltip, hidden, testID, or Enter/Leave transitions) onto the attached component
// (modeled on Angular ComponentPortal directives / host bindings).
func WithMods(mods runtime.Mods) Option {
	return func(c *portalConfig) {
		c.mods = c.mods.Merge(mods)
		c.hasMods = true
	}
}

// WithTransition configures Enter/Leave transitions on the portal attachment.
func WithTransition(t anim.Transition) Option {
	return func(c *portalConfig) {
		c.mods.Transition = t
		c.hasMods = true
	}
}

// ComponentRef holds the mounted instance and lifecycle handles of an attached ComponentPortal[T].
type ComponentRef[T runtime.View] struct {
	Instance *T
	portal   *ComponentPortal[T]
	mountRef *runtime.PortalMountRef
}

func (r *ComponentRef[T]) Injector() runtime.Injector {
	if r == nil || r.mountRef == nil {
		return runtime.Injector{}
	}
	return r.mountRef.Injector()
}

func (r *ComponentRef[T]) RootNodes() []runtime.NodeID {
	if r == nil || r.mountRef == nil {
		return nil
	}
	return r.mountRef.RootNodes()
}

func (r *ComponentRef[T]) Detach() {
	if r != nil && r.portal != nil && r.portal.IsAttached() {
		r.portal.Detach()
	}
}

// ComponentPortal instantiates a gx component T upon attachment to an Outlet
// (1:1 Angular ComponentPortal<T>).
type ComponentPortal[T runtime.View] struct {
	factory      func() T
	cfg          portalConfig
	attachedHost Outlet
}

// NewComponentPortal creates a ComponentPortal mounting comp on attachment.
func NewComponentPortal[T runtime.View](comp T, opts ...Option) *ComponentPortal[T] {
	return NewComponentPortalFunc(func() T { return comp }, opts...)
}

// NewComponentPortalFunc creates a ComponentPortal invoking factory on each attachment.
func NewComponentPortalFunc[T runtime.View](factory func() T, opts ...Option) *ComponentPortal[T] {
	p := &ComponentPortal[T]{factory: factory}
	for _, opt := range opts {
		if opt != nil {
			opt(&p.cfg)
		}
	}
	return p
}

func (p *ComponentPortal[T]) isNil() bool              { return p == nil }
func (p *ComponentPortal[T]) IsAttached() bool         { return p != nil && !isNilOutlet(p.attachedHost) }
func (p *ComponentPortal[T]) AttachedOutlet() Outlet   { return p.attachedHost }
func (p *ComponentPortal[T]) setAttachedHost(h Outlet) { p.attachedHost = h }

func (p *ComponentPortal[T]) prepareAttach(nextHost Outlet, _ *runtime.PortalAnchor) {
	if p != nil && !isNilOutlet(p.attachedHost) && p.attachedHost != nextHost {
		p.Detach()
	}
}

// Attach mounts p into host and returns a typed *ComponentRef[T].
func (p *ComponentPortal[T]) Attach(host Outlet) *ComponentRef[T] {
	checkNotNilPortal(p)
	checkNotNilOutlet(host)
	checkPortalNotAlreadyAttached(host)
	if isNilPortal(p) || isNilOutlet(host) || host.HasAttached() {
		return nil
	}
	ref, _ := host.Attach(p).(*ComponentRef[T])
	return ref
}

// Detach unmounts p from its currently attached Outlet.
func (p *ComponentPortal[T]) Detach() {
	if p == nil {
		checkPortalIsAttached(false)
		return
	}
	host := p.attachedHost
	if !isNilOutlet(host) {
		p.attachedHost = nil
		host.Detach()
	} else {
		checkPortalIsAttached(false)
	}
}

func (p *ComponentPortal[T]) attachToAnchor(
	_ Outlet,
	anchor *runtime.PortalAnchor,
	extra []runtime.Binding,
	onExtDestroy func(),
) (AttachedRef, func(), bool) {
	if p == nil || p.factory == nil || anchor == nil {
		return nil, nil, false
	}
	inst := p.factory()
	var view runtime.View = inst
	trans := p.cfg.mods.Transition
	if p.cfg.hasMods {
		if wm, ok := any(inst).(interface{ WithMods(runtime.Mods) T }); ok {
			inst = wm.WithMods(p.cfg.mods)
			view = inst
		} else if p.cfg.mods.HasLayoutOrClass() || p.cfg.mods.TestID != "" || p.cfg.mods.Hidden.IsSet() {
			mods := p.cfg.mods
			inner := inst
			view = runtime.ViewFunc(func(m *runtime.Assembler) {
				m.MountDynamic(&runtime.TViewDynamicComp, mods, nil, func(*runtime.Ctx) runtime.View {
					return inner
				})
			})
		}
	}
	mRef := anchor.MountView(runtime.PortalMountConfig{
		View:       view,
		Origin:     p.cfg.origin,
		Injector:   p.cfg.injector,
		Bindings:   mergePortalBindings(p.cfg.bindings, extra),
		Transition: trans,
	})
	if onExtDestroy != nil {
		mRef.OnExternalDestroy(onExtDestroy)
	}
	cRef := &ComponentRef[T]{
		Instance: &inst,
		portal:   p,
		mountRef: mRef,
	}
	return cRef, mRef.Unmount, true
}
