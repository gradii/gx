package runtime

import (
	"github.com/gradii/gx/anim"
)

// Origin identifies a logical parent frame in a mounted Tree (modeled on Angular
// ViewContainerRef for ComponentPortal / TemplatePortal logical ownership).
type Origin struct {
	block *BlockHead
}

func (o Origin) IsValid() bool        { return o.block != nil && (o.block.flags&flagDestroyed) == 0 }
func (o Origin) Injector() Injector   { return Injector{block: o.block} }
func (o Origin) PortalOrigin() Origin { return o }
func (o Origin) Tree() *Tree {
	if o.block == nil {
		return nil
	}
	return o.block.tree
}

// OriginSource is satisfied by *Ctx, *Assembler, *RootRef, and Origin itself so
// portal options can accept any active lifecycle handle without boilerplate conversion.
type OriginSource interface {
	PortalOrigin() Origin
}

// PortalAnchor represents the physical placement site of a PortalOutlet: either an
// arbitrary host container NodeID (NewHostPortalAnchor, backing HostOutlet / DomPortalOutlet)
// or an exact sibling-indexed inline virtual Slot inside a template (NewInlinePortalAnchor,
// backing CdkPortalOutlet / <PortalOutlet>).
type PortalAnchor struct {
	tree         *Tree
	ownerBlock   *BlockHead
	inlineSlot   *Slot
	hostRootSlot *Slot
	fixedSlot    *Slot
	defaultInj   Injector
}

// NewHostPortalAnchor creates a PortalAnchor targeting children of hostParent
// (modeled on Angular DomPortalOutlet).
func (t *Tree) NewHostPortalAnchor(hostParent NodeID, subSlot SubSlotID, defaultInj ...Injector) *PortalAnchor {
	var inj Injector
	if len(defaultInj) > 0 && defaultInj[0].IsValid() {
		inj = defaultInj[0]
	} else if t != nil && t.root != nil {
		inj = Injector{block: t.root}
	}
	return &PortalAnchor{
		tree:         t,
		hostRootSlot: t.hostContainerSlot(hostParent, subSlot),
		defaultInj:   inj,
	}
}

// NewInlinePortalAnchor reserves an inline virtual Slot at the current Assembler
// cursor position (preserving exact sibling insertion order between preceding and
// following elements) and calls onOwnerDestroy if the enclosing block unmounts.
func (m *Assembler) NewInlinePortalAnchor(onOwnerDestroy func()) *PortalAnchor {
	slot := m.curSlot.newChildSlot()
	if onOwnerDestroy != nil {
		m.OnDestroy(onOwnerDestroy)
	}
	return &PortalAnchor{
		tree:       m.tree,
		ownerBlock: m.curBlock,
		inlineSlot: slot,
		defaultInj: Injector{block: m.curBlock},
	}
}

func (a *PortalAnchor) Tree() *Tree {
	if a == nil {
		return nil
	}
	return a.tree
}

func (a *PortalAnchor) allocChildSlot(_ *BlockHead) *Slot {
	if a.fixedSlot != nil {
		return a.fixedSlot
	}
	if a.inlineSlot != nil {
		return a.inlineSlot.newChildSlot()
	}
	s := a.hostRootSlot.newChildSlot()
	s.isPortalRoot = true
	return s
}

// PortalMountConfig configures mounting a View into a PortalAnchor.
type PortalMountConfig struct {
	TView      *TView
	View       View
	Origin     Origin
	Injector   Injector
	Bindings   []Binding
	Transition anim.Transition
}

// PortalMountRef controls a View mounted into a PortalAnchor.
type PortalMountRef struct {
	head      *BlockHead
	slot      *Slot
	onDestroy []func()
	unmounted bool
}

func (r *PortalMountRef) Injector() Injector {
	if r == nil || r.head == nil {
		return Injector{}
	}
	return Injector{block: r.head}
}

func (r *PortalMountRef) RootNodes() []NodeID {
	if r == nil || r.slot == nil {
		return nil
	}
	return r.slot.collectTopRealNodes(nil)
}

// OnExternalDestroy registers fn to run if the logical Origin tears down this
// mounted portal while it is still attached to an Outlet.
func (r *PortalMountRef) OnExternalDestroy(fn func()) {
	if r == nil || fn == nil {
		return
	}
	if r.unmounted || r.head == nil || (r.head.flags&flagDestroyed) != 0 {
		fn()
		return
	}
	r.onDestroy = append(r.onDestroy, fn)
}

// Unmount tears down the mounted portal View (idempotent).
func (r *PortalMountRef) Unmount() {
	if r == nil || r.unmounted {
		return
	}
	r.unmounted = true
	r.onDestroy = nil
	if r.head != nil && (r.head.flags&flagDestroyed) == 0 {
		r.head.scope.Destroy()
	}
}

// MountView mounts cfg.View physically at a's placement site:
//   - For inline outlets (a.inlineSlot != nil), visibility suspension (effHidden) and
//     scheduling depth follow the outlet's enclosing ownerBlock while an unlinkable
//     Origin destroy tether automatically tears down the view if Origin unmounts.
//   - For top-level host/layer outlets, lifecycle & effHidden follow Origin (or Tree.root).
//   - DI lookup chain strictly follows ExplicitInjector > Origin > Outlet (1:1 Angular CDK).
func (a *PortalAnchor) MountView(cfg PortalMountConfig) *PortalMountRef {
	if a == nil || a.tree == nil || cfg.View == nil {
		return &PortalMountRef{unmounted: true}
	}
	tr := a.tree

	// 1. Physical/visibility scheduling parent:
	var lifecycleParent *BlockHead
	var originTetherTarget *BlockHead
	if a.inlineSlot != nil && a.ownerBlock != nil && (a.ownerBlock.flags&flagDestroyed) == 0 {
		lifecycleParent = a.ownerBlock
		if cfg.Origin.IsValid() && cfg.Origin.block.tree == tr && cfg.Origin.block != lifecycleParent {
			originTetherTarget = cfg.Origin.block
		}
	} else if cfg.Origin.IsValid() && cfg.Origin.block.tree == tr {
		lifecycleParent = cfg.Origin.block
	} else if a.ownerBlock != nil && (a.ownerBlock.flags&flagDestroyed) == 0 {
		lifecycleParent = a.ownerBlock
	} else {
		lifecycleParent = tr.root
	}

	// 2. DI parent single-chain priority: Explicit Injector > Origin > Outlet defaultInjector > lifecycleParent.
	var diParent *BlockHead
	switch {
	case cfg.Injector.IsValid():
		diParent = cfg.Injector.block
	case cfg.Origin.IsValid():
		diParent = cfg.Origin.block
	case a.defaultInj.IsValid():
		diParent = a.defaultInj.block
	default:
		diParent = lifecycleParent
	}

	tview := cfg.TView
	if tview == nil {
		tview = &TViewPortal
	}
	physSlot := a.allocChildSlot(lifecycleParent)
	pHead := &BlockHead{}
	pHead.init(tview, tr, lifecycleParent, physSlot, cfg.Transition.Leave)
	if physSlot.isPortalRoot && (pHead.flags&maskHidden) != 0 {
		physSlot.hidden = true
	}
	if diParent != lifecycleParent {
		pHead.setDIParent(diParent)
	}
	if len(cfg.Bindings) > 0 {
		populateBindings(pHead.ensureProviders(), cfg.Bindings)
	}

	var tether *portalTether
	if originTetherTarget != nil {
		tether = originTetherTarget.addDestroyTether(func() {
			if (pHead.flags & flagDestroyed) == 0 {
				pHead.scope.Destroy()
			}
		})
	}

	ref := &PortalMountRef{head: pHead, slot: physSlot}
	pHead.scope.OnDestroy(func() {
		if tether != nil {
			tether.unlink()
			tether = nil
		}
		if ref.unmounted {
			return
		}
		ref.unmounted = true
		cbs := ref.onDestroy
		ref.onDestroy = nil
		for _, fn := range cbs {
			fn()
		}
	})

	mountNow := func() {
		subAsm, saved := tr.enterSubtree(pHead, physSlot)
		defer tr.leaveSubtree(saved)
		cfg.View.Mount(subAsm)
	}
	if tr.mounting || tr.flushing {
		tr.rt.UntrackDo(mountNow)
	} else {
		tr.rt.Batch(func() {
			tr.rt.UntrackDo(mountNow)
		})
		tr.Flush()
	}

	if !cfg.Transition.Enter.IsZero() {
		var buf [4]NodeID
		for _, id := range physSlot.collectTopRealNodes(buf[:0]) {
			tr.host.StartTransition(id, anim.Enter, cfg.Transition.Enter, func() {})
		}
	}
	if physSlot.isPortalRoot && (pHead.flags&maskHidden) != 0 {
		physSlot.setHidden(tr.host, true)
	}
	return ref
}

// MountPortal mounts child physically under the named overlay layer (escaping
// ScrollContainer clipping and z-index stacking) while keeping its logical
// BlockHead.parent tethered to m.curBlock for DI Inject, effHidden suspension,
// and automatic teardown when the owning component unmounts (zero zombie popups).
func (m *Assembler) MountPortal(layer string, child View, trans anim.Transition) {
	if child == nil || (m.curBlock != nil && (m.curBlock.flags&flagDestroyed) != 0) {
		return
	}
	fallback := m.curSlot.hostParent
	if m.tree != nil && m.tree.root != nil && m.tree.root.slot != nil {
		fallback = m.tree.root.slot.hostParent
	}
	targetHostParent := m.tree.resolvePortalTarget(layer, fallback)
	layerRoot := m.tree.hostContainerSlot(targetHostParent, SubSlotDefault)
	physSlot := layerRoot.newChildSlot()
	physSlot.isPortalRoot = true

	anchor := PortalAnchor{
		tree:       m.tree,
		ownerBlock: m.curBlock,
		fixedSlot:  physSlot,
		defaultInj: Injector{block: m.curBlock},
	}
	anchor.MountView(PortalMountConfig{
		TView:      portalTView(layer),
		View:       child,
		Origin:     Origin{block: m.curBlock},
		Transition: trans,
	})
}
