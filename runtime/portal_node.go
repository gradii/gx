package runtime

import "errors"

// ErrNodePortalNoParent indicates that a NodePortal target NodeID is not currently
// attached to any mounted parent slot in the UI tree.
var ErrNodePortalNoParent = errors.New("gx/runtime: portal target node must be attached to a parent node")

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

func (b *PortalBorrowedNode) IsRestored() bool {
	return b == nil || b.restored
}

func (b *PortalBorrowedNode) CanReborrowTo(nextAnchor *PortalAnchor) bool {
	return b != nil && !b.restored && b.tree != nil && nextAnchor != nil && nextAnchor.tree == b.tree
}

func findPortalBlockLeafSlot(b *BlockHead, id NodeID) *Slot {
	for ch := b.firstChild; ch != nil; ch = ch.nextSibling {
		if (ch.flags & flagDestroyed) != 0 {
			continue
		}
		if ch.slot != nil && ch.slot.isPortalRoot {
			if found := ch.slot.findMountedLeafSlot(id); found != nil {
				return found
			}
		}
		if found := findPortalBlockLeafSlot(ch, id); found != nil {
			return found
		}
	}
	return nil
}

// BorrowNode physically reparents an already-mounted live NodeID into a's placement
// site while leaving homeSlot in place as a 0-realCount sibling bookmark.
func (a *PortalAnchor) BorrowNode(id NodeID) (*PortalBorrowedNode, error) {
	if a == nil || a.tree == nil || a.tree.root == nil || a.tree.root.slot == nil || id == 0 {
		return nil, ErrNodePortalNoParent
	}
	tr := a.tree
	homeSlot := tr.root.slot.findMountedLeafSlot(id)
	if homeSlot == nil {
		homeSlot = findPortalBlockLeafSlot(tr.root, id)
	}
	if homeSlot == nil || homeSlot.parent == nil || homeSlot.hostParent == 0 {
		return nil, ErrNodePortalNoParent
	}

	homeHidden := homeSlot.isRegionHidden() || homeSlot.nodeHidden
	homeSlot.node = 0
	homeSlot.addRealCount(-1)

	dstSlot := a.allocChildSlot(a.ownerBlock)
	homeSlot.borrowedTo = dstSlot
	dstIdx := dstSlot.startIndex()
	tr.host.Reparent(id, dstSlot.hostParent, dstSlot.subSlot, dstIdx)
	dstSlot.node = id
	dstSlot.nodeHidden = homeSlot.nodeHidden
	dstSlot.addRealCount(1)
	if dstHidden := dstSlot.isRegionHidden() || dstSlot.nodeHidden; dstHidden != homeHidden {
		tr.host.SetVisible(id, !dstHidden)
	}

	return &PortalBorrowedNode{
		tree:     tr,
		id:       id,
		homeSlot: homeSlot,
		dstSlot:  dstSlot,
	}, nil
}

// ReborrowTo transfers an already-borrowed physical NodeID directly from its current
// Outlet anchor into nextAnchor in a single Host.Reparent call while preserving its
// original homeSlot sibling bookmark (zero destruction, zero double-Reparent).
func (b *PortalBorrowedNode) ReborrowTo(nextAnchor *PortalAnchor) error {
	if b == nil || b.restored || b.tree == nil || nextAnchor == nil || nextAnchor.tree != b.tree {
		return ErrNodePortalNoParent
	}
	prevHidden := false
	nodeHidden := false
	if oldDst := b.dstSlot; oldDst != nil {
		nodeHidden = oldDst.nodeHidden
		prevHidden = oldDst.isRegionHidden() || nodeHidden
		oldDst.node = 0
		oldDst.nodeHidden = false
		if oldDst.parent != nil {
			oldDst.addRealCount(-1)
			oldDst.detachEmptyFromParent()
		}
	}
	newDst := nextAnchor.allocChildSlot(nextAnchor.ownerBlock)
	if b.homeSlot != nil && !b.homeSlot.leaving && !b.homeSlot.retired {
		b.homeSlot.borrowedTo = newDst
	}
	newIdx := newDst.startIndex()
	b.tree.host.Reparent(b.id, newDst.hostParent, newDst.subSlot, newIdx)
	newDst.node = b.id
	newDst.nodeHidden = nodeHidden
	newDst.addRealCount(1)
	if nextHidden := newDst.isRegionHidden() || newDst.nodeHidden; nextHidden != prevHidden {
		b.tree.host.SetVisible(b.id, !nextHidden)
	}
	b.dstSlot = newDst
	return nil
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
	prevHidden := false
	var dstHostParent NodeID
	var dstSubSlot SubSlotID
	if dst != nil {
		prevHidden = dst.isRegionHidden() || dst.nodeHidden
		dstHostParent = dst.hostParent
		dstSubSlot = dst.subSlot
		dstHadParent = dst.parent != nil && !dst.leaving && !dst.retired
		dst.node = 0
		dst.nodeHidden = false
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
		home.borrowedTo = nil
		home.addRealCount(1)
		if homeHidden := home.isRegionHidden() || home.nodeHidden; homeHidden != prevHidden {
			tr.host.SetVisible(b.id, !homeHidden)
		}
		return
	}

	if home != nil {
		home.borrowedTo = nil
	}
	if dstHadParent && dstHostParent != 0 {
		tr.host.RemoveAndFree(dstHostParent, b.id, dstSubSlot)
	}
}
