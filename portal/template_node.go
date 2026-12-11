package portal

import "github.com/gradii/gx/runtime"

// EmbeddedViewRef holds the mounted view state and bound context C of an attached TemplatePortal[C]
// (1:1 Angular EmbeddedViewRef<C>).
type EmbeddedViewRef[C any] struct {
	Context  C
	portal   *TemplatePortal[C]
	mountRef *runtime.PortalMountRef
}

func (r *EmbeddedViewRef[C]) Injector() runtime.Injector {
	if r == nil || r.mountRef == nil {
		return runtime.Injector{}
	}
	return r.mountRef.Injector()
}

func (r *EmbeddedViewRef[C]) RootNodes() []runtime.NodeID {
	if r == nil || r.mountRef == nil {
		return nil
	}
	return r.mountRef.RootNodes()
}

func (r *EmbeddedViewRef[C]) Detach() {
	if r != nil && r.portal != nil && r.portal.IsAttached() {
		r.portal.Detach()
	}
}

// TemplatePortal represents an embedded template func(C) runtime.View captured with
// an optional declaration Origin, persistent default Context C, and optional DI overrides
// (1:1 Angular TemplatePortal<C>).
type TemplatePortal[C any] struct {
	Render       func(C) runtime.View
	Context      C
	hasOverride  bool
	overrideCtx  C
	cfg          portalConfig
	attachedHost Outlet
}

// NewTemplatePortal creates a typed TemplatePortal[C] with optional declaration Origin and options.
func NewTemplatePortal[C any](render func(C) runtime.View, origin runtime.OriginSource, opts ...Option) *TemplatePortal[C] {
	p := &TemplatePortal[C]{Render: render}
	if origin != nil {
		p.cfg.origin = origin.PortalOrigin()
		p.cfg.hasOrigin = true
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&p.cfg)
		}
	}
	return p
}

// NewTemplatePortalWithContext creates a TemplatePortal[C] seeded with a default Context C
// (used whenever attached without an explicit AttachWithContext override; 1:1 with
// `new TemplatePortal(tmpl, vcr, defaultContext)` in portal.spec.ts:234-242).
func NewTemplatePortalWithContext[C any](
	render func(C) runtime.View,
	origin runtime.OriginSource,
	defaultCtx C,
	opts ...Option,
) *TemplatePortal[C] {
	p := NewTemplatePortal(render, origin, opts...)
	p.Context = defaultCtx
	return p
}

// NewViewPortal creates a zero-context TemplatePortal[struct{}] from a static or reactive runtime.View.
func NewViewPortal(view runtime.View, origin runtime.OriginSource, opts ...Option) *TemplatePortal[struct{}] {
	return NewTemplatePortal(func(struct{}) runtime.View { return view }, origin, opts...)
}

// TemplateRefTarget constrains compile-time valid ref={...} targets on <PortalTemplate[C]>.
type TemplateRefTarget[C any] interface {
	**TemplatePortal[C] | *Any | *runtime.Ref[*TemplatePortal[C]] | *runtime.Ref[Any] | func(*TemplatePortal[C])
}

// BindTemplateRef assigns tpl into target during component Mount and automatically
// clears target when m's current block unmounts.
func BindTemplateRef[C any, R TemplateRefTarget[C]](m *runtime.Assembler, target R, tpl *TemplatePortal[C]) {
	switch dst := any(target).(type) {
	case **TemplatePortal[C]:
		if dst != nil {
			*dst = tpl
			m.OnDestroy(func() {
				if *dst == tpl {
					*dst = nil
				}
			})
		}
	case *Any:
		if dst != nil {
			*dst = tpl
			m.OnDestroy(func() {
				if *dst == Any(tpl) {
					*dst = nil
				}
			})
		}
	case *runtime.Ref[*TemplatePortal[C]]:
		if dst != nil {
			dst.Set(tpl)
			m.OnDestroy(func() {
				if cur, ok := dst.Get(); ok && cur == tpl {
					dst.Clear()
				}
			})
		}
	case *runtime.Ref[Any]:
		if dst != nil {
			dst.Set(tpl)
			m.OnDestroy(func() {
				if cur, ok := dst.Get(); ok && cur == Any(tpl) {
					dst.Clear()
				}
			})
		}
	case func(*TemplatePortal[C]):
		if dst != nil {
			dst(tpl)
		}
	}
}

func (p *TemplatePortal[C]) clearOverride() {
	p.hasOverride = false
	var zero C
	p.overrideCtx = zero
}

func (p *TemplatePortal[C]) isNil() bool            { return p == nil }
func (p *TemplatePortal[C]) Origin() runtime.Origin { return p.cfg.origin }
func (p *TemplatePortal[C]) IsAttached() bool       { return p != nil && !isNilOutlet(p.attachedHost) }
func (p *TemplatePortal[C]) AttachedOutlet() Outlet { return p.attachedHost }
func (p *TemplatePortal[C]) setAttachedHost(h Outlet) {
	p.attachedHost = h
	if isNilOutlet(h) {
		p.clearOverride()
	}
}

func (p *TemplatePortal[C]) prepareAttach(nextHost Outlet, _ *runtime.PortalAnchor) {
	if p != nil && !isNilOutlet(p.attachedHost) && p.attachedHost != nextHost {
		p.Detach()
	}
}

// Attach mounts p into host using p.Context.
func (p *TemplatePortal[C]) Attach(host Outlet) *EmbeddedViewRef[C] {
	checkNotNilPortal(p)
	checkNotNilOutlet(host)
	checkPortalNotAlreadyAttached(host)
	if isNilPortal(p) || isNilOutlet(host) || host.HasAttached() {
		return nil
	}
	ref, _ := host.Attach(p).(*EmbeddedViewRef[C])
	return ref
}

// AttachWithContext mounts p into host overriding Context strictly for this attachment
// (taking precedence over p.Context without clobbering p.Context on Detach).
func (p *TemplatePortal[C]) AttachWithContext(host Outlet, ctx C) *EmbeddedViewRef[C] {
	checkNotNilPortal(p)
	checkNotNilOutlet(host)
	checkPortalNotAlreadyAttached(host)
	if isNilPortal(p) || isNilOutlet(host) || host.HasAttached() {
		return nil
	}
	if !isNilOutlet(p.attachedHost) && p.attachedHost != host {
		p.Detach()
	}
	p.overrideCtx = ctx
	p.hasOverride = true
	ref, _ := host.Attach(p).(*EmbeddedViewRef[C])
	if ref == nil {
		p.clearOverride()
	}
	return ref
}

// Detach unmounts p from its Outlet and clears any temporary AttachWithContext override.
func (p *TemplatePortal[C]) Detach() {
	if p == nil {
		checkPortalIsAttached(false)
		return
	}
	p.clearOverride()
	host := p.attachedHost
	if !isNilOutlet(host) {
		p.attachedHost = nil
		host.Detach()
	} else {
		checkPortalIsAttached(false)
	}
}

func (p *TemplatePortal[C]) attachToAnchor(
	_ Outlet,
	anchor *runtime.PortalAnchor,
	extra []runtime.Binding,
	onExtDestroy func(),
) (AttachedRef, func(), bool) {
	if p == nil || p.Render == nil || anchor == nil {
		return nil, nil, false
	}
	ctxVal := p.Context
	if p.hasOverride {
		ctxVal = p.overrideCtx
	}
	view := p.Render(ctxVal)
	mRef := anchor.MountView(runtime.PortalMountConfig{
		View:       view,
		Origin:     p.cfg.origin,
		Injector:   p.cfg.injector,
		Bindings:   mergePortalBindings(p.cfg.bindings, extra),
		Transition: p.cfg.mods.Transition,
	})
	if onExtDestroy != nil {
		mRef.OnExternalDestroy(onExtDestroy)
	}
	vRef := &EmbeddedViewRef[C]{
		Context:  ctxVal,
		portal:   p,
		mountRef: mRef,
	}
	return vRef, mRef.Unmount, true
}

// NodeRef holds the reparented NodeID of an attached NodePortal.
type NodeRef struct {
	ID     runtime.NodeID
	portal *NodePortal
}

func (r *NodeRef) RootNodes() []runtime.NodeID {
	if r == nil || r.ID == 0 {
		return nil
	}
	return []runtime.NodeID{r.ID}
}

func (r *NodeRef) Detach() {
	if r != nil && r.portal != nil && r.portal.IsAttached() {
		r.portal.Detach()
	}
}

// NodePortal physically moves an already-mounted live widget (identified by a
// ControlHandle Ref or direct NodeID) into an Outlet on Attach and restores it
// to its exact original parent and sibling index on Detach (1:1 Angular DomPortal).
type NodePortal struct {
	ref          *runtime.Ref[runtime.ControlHandle]
	directID     runtime.NodeID
	borrowed     *runtime.PortalBorrowedNode
	attachedHost Outlet
}

// NewNodePortal creates a NodePortal from a mounted component widget Ref (`ref={&u.boxRef}`).
func NewNodePortal(ref *runtime.Ref[runtime.ControlHandle]) *NodePortal {
	return &NodePortal{ref: ref}
}

// NewNodeIDPortal creates a NodePortal from a direct physical runtime.NodeID.
func NewNodeIDPortal(id runtime.NodeID) *NodePortal {
	return &NodePortal{directID: id}
}

func (p *NodePortal) resolveNodeID() runtime.NodeID {
	if p == nil {
		return 0
	}
	if p.ref != nil {
		if h, ok := p.ref.Get(); ok && h != nil {
			return h.NodeID()
		}
		return 0
	}
	return p.directID
}

func (p *NodePortal) isNil() bool              { return p == nil }
func (p *NodePortal) NodeID() runtime.NodeID   { return p.resolveNodeID() }
func (p *NodePortal) IsAttached() bool         { return p != nil && !isNilOutlet(p.attachedHost) }
func (p *NodePortal) AttachedOutlet() Outlet   { return p.attachedHost }
func (p *NodePortal) setAttachedHost(h Outlet) { p.attachedHost = h }

func (p *NodePortal) prepareAttach(nextHost Outlet, nextAnchor *runtime.PortalAnchor) {
	if p == nil || isNilOutlet(p.attachedHost) || p.attachedHost == nextHost {
		return
	}
	if p.borrowed != nil && p.borrowed.CanReborrowTo(nextAnchor) {
		p.attachedHost.releaseForHandoff(p)
		return
	}
	p.Detach()
}

// Attach physically moves p's target node into host.
func (p *NodePortal) Attach(host Outlet) *NodeRef {
	checkNotNilPortal(p)
	checkNotNilOutlet(host)
	checkPortalNotAlreadyAttached(host)
	if isNilPortal(p) || isNilOutlet(host) || host.HasAttached() {
		return nil
	}
	ref, _ := host.Attach(p).(*NodeRef)
	return ref
}

// Detach restores p's target node back to its original parent and sibling index.
func (p *NodePortal) Detach() {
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

func (p *NodePortal) attachToAnchor(
	_ Outlet,
	anchor *runtime.PortalAnchor,
	_ []runtime.Binding,
	_ func(),
) (AttachedRef, func(), bool) {
	if p == nil || anchor == nil {
		return nil, nil, false
	}
	if p.borrowed != nil && p.borrowed.CanReborrowTo(anchor) {
		if err := p.borrowed.ReborrowTo(anchor); err != nil {
			checkNodePortalHasParent(err)
			return nil, nil, true
		}
		b := p.borrowed
		return &NodeRef{ID: b.NodeID(), portal: p}, func() {
			if p.borrowed == b {
				p.borrowed = nil
			}
			b.Restore()
		}, true
	}
	id := p.resolveNodeID()
	borrowed, err := anchor.BorrowNode(id)
	if err != nil {
		checkNodePortalHasParent(err)
		return nil, nil, true
	}
	p.borrowed = borrowed
	return &NodeRef{
		ID:     borrowed.NodeID(),
		portal: p,
	}, func() {
		if p.borrowed == borrowed {
			p.borrowed = nil
		}
		borrowed.Restore()
	}, true
}
