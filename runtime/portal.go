package runtime

import "github.com/gradii/gx/anim"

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
