package runtime

import (
	"errors"

	"github.com/gradii/gx/anim"
)

// ErrNodePortalNoParent indicates that a NodePortal target NodeID is not currently
// attached to any mounted parent slot in the UI tree.
var ErrNodePortalNoParent = errors.New("gx/runtime: portal target node must be attached to a parent node")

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
		hostRootSlot: newRootSlot(hostParent, subSlot),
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

func (a *PortalAnchor) allocChildSlot(lifecycleParent *BlockHead) *Slot {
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

// MountView mounts cfg.View physically at a's placement site while setting logical
// lifecycle ownership to Origin (or Outlet) and DI lookup chain strictly along
// ExplicitInjector > Origin > Outlet (1:1 with Angular CDK Portal).
func (a *PortalAnchor) MountView(cfg PortalMountConfig) *PortalMountRef {
	if a == nil || a.tree == nil || cfg.View == nil {
		return &PortalMountRef{unmounted: true}
	}
	tr := a.tree

	// 1. Lifecycle parent: Origin (when valid on same Tree) > Outlet ownerBlock > Tree.root.
	var lifecycleParent *BlockHead
	if cfg.Origin.IsValid() && cfg.Origin.block.tree == tr {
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
	if diParent != lifecycleParent {
		pHead.setDIParent(diParent)
	}
	if len(cfg.Bindings) > 0 {
		populateBindings(pHead.ensureProviders(), cfg.Bindings)
	}

	ref := &PortalMountRef{head: pHead, slot: physSlot}
	pHead.scope.OnDestroy(func() {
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
	if (pHead.flags & flagEffHidden) != 0 {
		physSlot.setSubtreeVisible(tr.host, false)
	}
	return ref
}

// PortalBorrowedNode tracks a live physical NodeID temporarily moved into a PortalAnchor
// via BorrowNode (backing NodePortal / Angular DomPortal) and restores it to its exact
// bookmarked home sibling index on Restore().
type PortalBorrowedNode struct {
	tree     *Tree
	id       NodeID
	homeSlot *Slot
	dstSlot  *Slot
	restored bool
}

func (b *PortalBorrowedNode) NodeID() NodeID {
	if b == nil {
		return 0
	}
	return b.id
}

// BorrowNode physically reparents an already-mounted live NodeID into a's placement
// site while leaving homeSlot in place as a 0-realCount sibling bookmark.
func (a *PortalAnchor) BorrowNode(id NodeID) (*PortalBorrowedNode, error) {
	if a == nil || a.tree == nil || a.tree.root == nil || a.tree.root.slot == nil || id == 0 {
		return nil, ErrNodePortalNoParent
	}
	tr := a.tree
	homeSlot := tr.root.slot.findMountedLeafSlot(id)
	if homeSlot == nil || homeSlot.parent == nil || homeSlot.hostParent == 0 {
		return nil, ErrNodePortalNoParent
	}

	homeSlot.node = 0
	homeSlot.borrowed = true
	homeSlot.addRealCount(-1)

	dstSlot := a.allocChildSlot(a.ownerBlock)
	dstIdx := dstSlot.startIndex()
	tr.host.Reparent(id, dstSlot.hostParent, dstSlot.subSlot, dstIdx)
	dstSlot.node = id
	dstSlot.addRealCount(1)

	return &PortalBorrowedNode{
		tree:     tr,
		id:       id,
		homeSlot: homeSlot,
		dstSlot:  dstSlot,
	}, nil
}

// Restore returns the borrowed physical NodeID back to its original parent container
// at its exact bookmarked sibling index (safely tolerating an already-destroyed source
// parent or cleared outlet without panicking, 1:1 with Angular DomPortal).
func (b *PortalBorrowedNode) Restore() {
	if b == nil || b.restored {
		return
	}
	b.restored = true
	tr := b.tree
	if tr == nil {
		return
	}

	dst := b.dstSlot
	dstHadParent := false
	var dstHostParent NodeID
	var dstSubSlot SubSlotID
	if dst != nil {
		dstHostParent = dst.hostParent
		dstSubSlot = dst.subSlot
		dstHadParent = dst.parent != nil && !dst.leaving && !dst.retired
		dst.node = 0
		if dst.parent != nil {
			dst.addRealCount(-1)
			dst.detachEmptyFromParent()
		}
	}

	home := b.homeSlot
	if home != nil && home.parent != nil && !home.leaving && !home.retired && tr.forceImmediate == 0 {
		backIdx := home.startIndex()
		tr.host.Reparent(b.id, home.hostParent, home.subSlot, backIdx)
		home.node = b.id
		home.borrowed = false
		home.addRealCount(1)
		return
	}

	if home != nil {
		home.borrowed = false
	}
	if dstHadParent && dstHostParent != 0 {
		tr.host.RemoveAndFree(dstHostParent, b.id, dstSubSlot)
	}
}

// MountPortal mounts child physically under the named overlay layer (escaping
// ScrollContainer clipping and z-index stacking) while keeping its logical
// BlockHead.parent tethered to m.curBlock for DI Inject, effHidden suspension,
// and automatic teardown when the owning component unmounts (zero zombie popups).
func (m *Assembler) MountPortal(layer string, child View, trans anim.Transition) {
	if child == nil {
		return
	}
	targetHostParent := m.tree.resolvePortalTarget(layer, m.curSlot.hostParent)
	portalAnchor := m.curSlot.newChildSlot()

	physSlot := newRootSlot(targetHostParent, SubSlotDefault)
	physSlot.isPortalRoot = true
	physSlot.parent = portalAnchor
	portalAnchor.children = append(portalAnchor.children, physSlot)

	pHead := &BlockHead{}
	pHead.init(portalTView(layer), m.tree, m.curBlock, physSlot, trans.Leave)

	func() {
		subAsm, saved := m.tree.enterSubtree(pHead, physSlot)
		defer m.tree.leaveSubtree(saved)
		child.Mount(subAsm)
	}()
	if !trans.Enter.IsZero() {
		var buf [4]NodeID
		for _, id := range physSlot.collectTopRealNodes(buf[:0]) {
			m.tree.host.StartTransition(id, anim.Enter, trans.Enter, func() {})
		}
	}
	if (pHead.flags & flagEffHidden) != 0 {
		physSlot.setSubtreeVisible(m.tree.host, false)
	}
}
