package runtime

import "github.com/gradii/gx/anim"

// Slot tracks a zero-placeholder virtual range of real host nodes inside a single
// (hostParent, subSlot) container region. During two-phase Leave transitions,
// realCount remains pinned until the exit transition finishes and physically
// calls RemoveAndFree, ensuring sibling MoveChild/AddChild indices never shift off-by-one.
type Slot struct {
	parent       *Slot
	borrowedTo   *Slot
	hostParent   NodeID
	subSlot      SubSlotID
	children     []*Slot
	node         NodeID
	realCount    int
	leaving      bool
	retired      bool
	isPortalRoot bool
	hidden       bool
	nodeHidden   bool
	leaveSpec    *anim.TransitionSpec
	cancelLeave  func()
}

func (s *Slot) setDefaultLeave(spec anim.TransitionSpec) {
	if s == nil || spec.IsZero() || s.leaveSpec != nil {
		return
	}
	cp := spec
	s.leaveSpec = &cp
}

func (s *Slot) hasPendingLeave() bool {
	if s == nil {
		return false
	}
	if s.leaveSpec != nil && !s.leaveSpec.IsZero() {
		return true
	}
	if s.node != 0 {
		return false
	}
	for _, c := range s.children {
		if c.hasPendingLeave() {
			return true
		}
	}
	return false
}

func newRootSlot(hostParent NodeID, subSlot SubSlotID) *Slot {
	return &Slot{
		hostParent: hostParent,
		subSlot:    subSlot,
	}
}

func (s *Slot) promoteOwnNode() {
	if s.node == 0 {
		return
	}
	first := &Slot{
		parent:     s,
		hostParent: s.hostParent,
		subSlot:    s.subSlot,
		node:       s.node,
		realCount:  1,
		nodeHidden: s.nodeHidden,
		leaveSpec:  s.leaveSpec,
	}
	s.node = 0
	s.nodeHidden = false
	s.leaveSpec = nil
	s.children = append(s.children, first)
}

func (s *Slot) newChildSlot() *Slot {
	s.promoteOwnNode()
	child := &Slot{
		parent:     s,
		hostParent: s.hostParent,
		subSlot:    s.subSlot,
	}
	s.children = append(s.children, child)
	return child
}

func (s *Slot) insertChildSlotAt(idx int) *Slot {
	s.promoteOwnNode()
	if idx < 0 {
		idx = 0
	}
	if idx > len(s.children) {
		idx = len(s.children)
	}
	child := &Slot{
		parent:     s,
		hostParent: s.hostParent,
		subSlot:    s.subSlot,
	}
	s.children = append(s.children, nil)
	copy(s.children[idx+1:], s.children[idx:])
	s.children[idx] = child
	return child
}

func (s *Slot) addRealCount(delta int) {
	if delta == 0 {
		return
	}
	for cur := s; cur != nil; cur = cur.parent {
		cur.realCount += delta
		if cur.parent == nil || cur.parent.hostParent != cur.hostParent || cur.parent.subSlot != cur.subSlot {
			break
		}
	}
}

// startIndex computes the exact 0-based physical child index inside (hostParent, subSlot)
// where the first real node of s belongs.
func (s *Slot) startIndex() int {
	idx := 0
	for cur := s; cur.parent != nil && cur.parent.hostParent == cur.hostParent && cur.parent.subSlot == cur.subSlot; cur = cur.parent {
		for _, sib := range cur.parent.children {
			if sib == cur {
				break
			}
			if sib.hostParent == cur.hostParent && sib.subSlot == cur.subSlot {
				idx += sib.realCount
			}
		}
	}
	return idx
}

func (s *Slot) attachNode(host Host, id NodeID) {
	s.node = id
	idx := s.startIndex()
	host.AddChild(s.hostParent, id, s.subSlot, idx)
	s.addRealCount(1)
	if s.isRegionHidden() {
		host.SetVisible(id, false)
	}
}

// attachLeafNode attaches a childless widget directly onto s when s is an empty
// non-portal child slot (allocating 0 extra *Slot and 0 []*Slot slices). If a
// sibling is later appended to s, promoteOwnNode lazily promotes s.node into s.children[0].
func (s *Slot) attachLeafNode(host Host, id NodeID) {
	if s.parent != nil && !s.isPortalRoot && !s.leaving && !s.retired && s.node == 0 && len(s.children) == 0 {
		s.attachNode(host, id)
		return
	}
	leaf := s.newChildSlot()
	leaf.attachNode(host, id)
}

func (s *Slot) collectTopRealNodes(out []NodeID) []NodeID {
	if s.node != 0 {
		return append(out, s.node)
	}
	for _, c := range s.children {
		if c.hostParent == s.hostParent && c.subSlot == s.subSlot {
			out = c.collectTopRealNodes(out)
		}
	}
	return out
}

func (s *Slot) moveRealNodesTo(host Host, targetIdx int) {
	var stackBuf [4]NodeID
	nodes := s.collectTopRealNodes(stackBuf[:0])
	for i, id := range nodes {
		host.MoveChild(s.hostParent, id, s.subSlot, targetIdx+i)
	}
}

func (s *Slot) parentRegionHidden() bool {
	if s.isPortalRoot {
		return false
	}
	for p := s.parent; p != nil && p.hostParent == s.hostParent && p.subSlot == s.subSlot; p = p.parent {
		if p.hidden {
			return true
		}
		if p.isPortalRoot {
			break
		}
	}
	return false
}

func (s *Slot) isRegionHidden() bool {
	return s.hidden || s.parentRegionHidden()
}

func (s *Slot) setHidden(host Host, hidden bool) {
	s.hidden = hidden
	s.syncRegionVisibility(host, s.parentRegionHidden())
}

// SetNodeHidden records a native widget's own hidden state on its leaf Slot so
// enclosing visibility regions (such as @show branches or hidden components)
// compose with element-level hidden instead of clobbering it.
func (s *Slot) SetNodeHidden(host Host, hidden bool) {
	if s == nil {
		return
	}
	s.nodeHidden = hidden
	if dst := s.borrowedTo; dst != nil {
		dst.SetNodeHidden(host, hidden)
		return
	}
	if s.node != 0 {
		host.SetVisible(s.node, !(s.isRegionHidden() || s.nodeHidden))
	}
}

func (s *Slot) syncRegionVisibility(host Host, parentHidden bool) {
	hidden := parentHidden || s.hidden
	if s.node != 0 {
		host.SetVisible(s.node, !(hidden || s.nodeHidden))
		return
	}
	for _, c := range s.children {
		if !c.isPortalRoot && c.hostParent == s.hostParent && c.subSlot == s.subSlot {
			c.syncRegionVisibility(host, hidden)
		}
	}
}

func (s *Slot) hasLeavingSubtree() bool {
	if s.leaving {
		return true
	}
	for _, c := range s.children {
		if c.hasLeavingSubtree() {
			return true
		}
	}
	return false
}

// retireVirtualSubtree tears down all non-leaving descendants immediately while
// allowing descendant slots with an active Phase-2 Leave transition (such as an
// inner <Portal @transition:...> or inner @if branch) to finish animating before
// detaching. Never called when a physical container (s.node != 0) or the root Tree
// is forcing immediate teardown.
func (s *Slot) retireVirtualSubtree(tree *Tree) {
	if s.leaving {
		return
	}
	if s.leaveSpec != nil {
		spec := *s.leaveSpec
		s.leaveSpec = nil
		s.leaveSubtree(tree, spec)
		return
	}
	if s.node != 0 {
		s.removeSubtreeImmediate(tree.host)
		return
	}
	// Iterate backwards because non-leaving children detach themselves from s.children.
	for i := len(s.children) - 1; i >= 0; i-- {
		c := s.children[i]
		c.retireVirtualSubtree(tree)
	}
	if len(s.children) == 0 {
		s.retired = false
		s.detachEmptyFromParent()
	} else {
		s.retired = true
	}
}

// removeSubtreeImmediate cancels any in-flight leave transitions and immediately
// removes and frees every real host node under s (including Portal children
// mounted under a different hostParent!), then detaches s from s.parent.
func (s *Slot) removeSubtreeImmediate(host Host) {
	s.leaving = false
	s.retired = false
	s.borrowedTo = nil
	s.leaveSpec = nil
	if s.cancelLeave != nil {
		cancel := s.cancelLeave
		s.cancelLeave = nil
		cancel()
	}
	// Recursively free descendant slots bottom-up first.
	for len(s.children) > 0 {
		last := s.children[len(s.children)-1]
		last.removeSubtreeImmediate(host)
	}
	if s.node != 0 {
		id := s.node
		s.node = 0
		s.nodeHidden = false
		s.addRealCount(-1)
		host.RemoveAndFree(s.hostParent, id, s.subSlot)
	}
	p := s.parent
	s.detachEmptyFromParent()
	// Clean up any ancestor virtual slots that were waiting solely on leaving children.
	for p != nil && p.retired && len(p.children) == 0 {
		nextP := p.parent
		p.retired = false
		p.detachEmptyFromParent()
		p = nextP
	}
}

func (s *Slot) detachEmptyFromParent() {
	p := s.parent
	if p == nil {
		return
	}
	if s.realCount != 0 {
		p.addRealCount(-s.realCount)
		s.realCount = 0
	}
	for i, c := range p.children {
		if c == s {
			copy(p.children[i:], p.children[i+1:])
			p.children[len(p.children)-1] = nil
			p.children = p.children[:len(p.children)-1]
			break
		}
	}
	s.parent = nil
}

// leaveSubtree performs Phase 2 visual teardown of s: if forceImmediate is set,
// frees everything synchronously; if leaveSpec is zero, retires virtual containers
// while preserving any inner slots already running a leave transition; otherwise
// starts transitions on s's top-level real nodes while keeping s.realCount pinned.
func (s *Slot) leaveSubtree(tree *Tree, leaveSpec anim.TransitionSpec) {
	host := tree.host
	if tree.forceImmediate > 0 {
		s.removeSubtreeImmediate(host)
		return
	}
	if leaveSpec.IsZero() && s.leaveSpec != nil {
		leaveSpec = *s.leaveSpec
		s.leaveSpec = nil
	}
	if leaveSpec.IsZero() {
		s.retireVirtualSubtree(tree)
		return
	}
	var stackBuf [4]NodeID
	roots := s.collectTopRealNodes(stackBuf[:0])
	if len(roots) == 0 {
		s.retireVirtualSubtree(tree)
		return
	}
	s.leaving = true
	tree.registerLeavingSlot(s)
	remaining := len(roots)
	cancelled := false
	cancels := make([]func(), 0, len(roots))

	s.cancelLeave = func() {
		if cancelled {
			return
		}
		cancelled = true
		tree.unregisterLeavingSlot(s)
		for _, fn := range cancels {
			if fn != nil {
				fn()
			}
		}
	}

	onOneDone := func() {
		if cancelled {
			return
		}
		remaining--
		if remaining == 0 {
			s.cancelLeave = nil
			tree.unregisterLeavingSlot(s)
			s.removeSubtreeImmediate(host)
		}
	}

	for _, id := range roots {
		cancel := host.StartTransition(id, anim.Leave, leaveSpec, onOneDone)
		if cancelled {
			if cancel != nil {
				cancel()
			}
			return
		}
		if cancel != nil {
			cancels = append(cancels, cancel)
		}
	}
}

func (s *Slot) findMountedLeafSlot(id NodeID) *Slot {
	if s == nil || s.leaving || s.retired {
		return nil
	}
	if s.node == id && s.borrowedTo == nil {
		return s
	}
	for _, c := range s.children {
		if found := c.findMountedLeafSlot(id); found != nil {
			return found
		}
	}
	return nil
}
