package headless

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
)

// OverlayToken provides the root *OverlayStack down the component hierarchy via DI.
var OverlayToken = runtime.NewTokenWithDefault[*OverlayStack]("gx.OverlayStack", NewOverlayStack)

// OverlayDismissReason classifies why an overlay requested dismissal.
type OverlayDismissReason uint8

const (
	DismissProgrammatic OverlayDismissReason = iota
	DismissEscape
	DismissOutside
	DismissBackdrop
	DismissOwnerDestroy
)

type hostSubtreeQuery interface {
	FocusedID() runtime.NodeID
	ContainsNode(root, target runtime.NodeID) bool
}

// OverlayEntry describes one active dismissible floating layer (Dropdown, Popover, Modal).
type OverlayEntry struct {
	ID                  uint64
	Kind                string // "dropdown", "popover", "modal"
	Ref                 *OverlayRef
	ContainerID         runtime.NodeID
	ContainerIDs        []runtime.NodeID
	CloseOnEsc          bool
	CloseOnOutside      bool
	CloseOnTab          bool
	TrapFocus           bool
	BoundsFn            func() style.Rect
	TriggerBounds       func() style.Rect
	OnDismiss           func()
	OnDismissWithReason func(OverlayDismissReason) bool
	Focusables          []runtime.Focusable
	FocusablesFn        func() []runtime.Focusable
	RestoreFocus        runtime.Focusable
}

func (e *OverlayEntry) focusList() []runtime.Focusable {
	if e.FocusablesFn != nil {
		return e.FocusablesFn()
	}
	return e.Focusables
}

func (e *OverlayEntry) forEachContainer(fn func(runtime.NodeID)) {
	if e == nil {
		return
	}
	if e.ContainerID != 0 {
		fn(e.ContainerID)
	}
	for _, id := range e.ContainerIDs {
		if id != 0 && id != e.ContainerID {
			fn(id)
		}
	}
}

// OverlayStack coordinates LIFO Escape dismissal, click-outside dismissal, background
// SetInert synchronization, CloseOnTab dropdown dismissal, and multi-overlay Tab focus-trapping.
type OverlayStack struct {
	nextID    uint64
	host      runtime.Host
	baseRoots []runtime.NodeID
	entries   []*OverlayEntry
}

func NewOverlayStack() *OverlayStack {
	return &OverlayStack{}
}

// SetBaseRoots configures the underlying application content root(s) that should be
// automatically marked inert via Host.SetInert whenever a TrapFocus modal is active.
func (s *OverlayStack) SetBaseRoots(host runtime.Host, roots ...runtime.NodeID) {
	if s == nil {
		return
	}
	s.host = host
	s.baseRoots = append(s.baseRoots[:0], roots...)
	s.syncInert()
}

func (s *OverlayStack) Len() int { return len(s.entries) }

func (s *OverlayStack) topModalIndex() int {
	if s == nil {
		return -1
	}
	for i := len(s.entries) - 1; i >= 0; i-- {
		if s.entries[i].TrapFocus {
			return i
		}
	}
	return -1
}

// TopModal returns the topmost active TrapFocus modal OverlayEntry, or nil if none is active.
func (s *OverlayStack) TopModal() *OverlayEntry {
	idx := s.topModalIndex()
	if idx < 0 {
		return nil
	}
	return s.entries[idx]
}

// AllowsShortcutOverlay reports whether a shortcut registered inside ov (or outside any overlay when
// ov == nil) is eligible to fire given the currently active TrapFocus modal stack.
// Aligned with Angular CDK multi-overlay semantics: when a TrapFocus modal sits at topModalIdx,
// shortcuts belonging to that modal OR any child/sibling overlay (e.g. Popover) stacked at
// index >= topModalIdx (or inheriting from it via OverlayRef.Parent) are permitted.
func (s *OverlayStack) AllowsShortcutOverlay(ov *OverlayRef) bool {
	topIdx := s.topModalIndex()
	if topIdx < 0 {
		return true
	}
	for cur := ov; cur != nil; cur = cur.Parent() {
		for j := topIdx; j < len(s.entries); j++ {
			if s.entries[j].Ref != nil && s.entries[j].Ref == cur {
				return true
			}
		}
	}
	if s.entries[topIdx].Ref == nil {
		return ov != nil
	}
	return false
}

func (s *OverlayStack) syncInert() {
	if s == nil || s.host == nil {
		return
	}
	topModalIdx := s.topModalIndex()
	hasModal := topModalIdx >= 0
	for _, rootID := range s.baseRoots {
		if rootID != 0 {
			s.host.SetInert(rootID, hasModal)
		}
	}
	for i, ent := range s.entries {
		if !ent.TrapFocus {
			continue
		}
		inert := i < topModalIdx
		ent.forEachContainer(func(cid runtime.NodeID) {
			s.host.SetInert(cid, inert)
		})
	}
}

func (s *OverlayStack) shouldRestoreFocus(removed *OverlayEntry) bool {
	if removed == nil || removed.RestoreFocus == nil {
		return false
	}
	sq, ok := s.host.(hostSubtreeQuery)
	if !ok || sq == nil {
		return true
	}
	fid := sq.FocusedID()
	if fid == 0 {
		return true
	}
	hasContainer := false
	inside := false
	removed.forEachContainer(func(cid runtime.NodeID) {
		hasContainer = true
		if sq.ContainsNode(cid, fid) {
			inside = true
		}
	})
	if !hasContainer {
		return true
	}
	return inside
}

// Push registers entry at the top of the LIFO stack and returns an unregister function
// suitable for `c.OnDestroy(unregister)`.
func (s *OverlayStack) Push(entry OverlayEntry) (unregister func()) {
	s.nextID++
	entry.ID = s.nextID
	ptr := &entry
	s.entries = append(s.entries, ptr)
	s.syncInert()
	return func() {
		for i := len(s.entries) - 1; i >= 0; i-- {
			if s.entries[i].ID == ptr.ID {
				removed := s.entries[i]
				shouldRestore := s.shouldRestoreFocus(removed)
				restore := removed.RestoreFocus
				copy(s.entries[i:], s.entries[i+1:])
				s.entries[len(s.entries)-1] = nil
				s.entries = s.entries[:len(s.entries)-1]
				if s.host != nil && removed.TrapFocus {
					removed.forEachContainer(func(cid runtime.NodeID) {
						s.host.SetInert(cid, false)
					})
				}
				// Restore non-inert state on baseRoots / underlying modal BEFORE focusing restore target!
				s.syncInert()
				if shouldRestore && restore != nil {
					restore.Focus()
				}
				return
			}
		}
	}
}

// HandleEscape pops and dismisses ONLY the topmost active overlay with CloseOnEsc == true,
// returning true if consumed (preventing Escape from closing lower modals or game pause menus).
func (s *OverlayStack) HandleEscape() bool {
	if len(s.entries) == 0 {
		return false
	}
	top := s.entries[len(s.entries)-1]
	if !top.CloseOnEsc {
		return top.TrapFocus
	}
	if top.OnDismissWithReason != nil {
		_ = top.OnDismissWithReason(DismissEscape)
		return true
	}
	if top.OnDismiss != nil {
		top.OnDismiss()
	}
	return true
}

// HandlePointerDown checks click-outside on top-of-stack overlays; returns true if an overlay dismissed.
func (s *OverlayStack) HandlePointerDown(screenPt style.Vec2) bool {
	if len(s.entries) == 0 {
		return false
	}
	top := s.entries[len(s.entries)-1]
	if !top.CloseOnOutside {
		return false
	}
	if top.BoundsFn != nil && top.BoundsFn().Contains(screenPt) {
		return false
	}
	if top.TriggerBounds != nil && top.TriggerBounds().Contains(screenPt) {
		return false
	}
	if top.OnDismissWithReason != nil {
		return top.OnDismissWithReason(DismissOutside)
	}
	if top.OnDismiss != nil {
		top.OnDismiss()
		return true
	}
	return false
}

// HandleTab implements Angular CDK multi-overlay Tab semantics:
//  1. Topmost CloseOnTab overlays (Menu / Select) close first and restore focus to their Trigger.
//  2. If a TrapFocus modal is active at topModalIdx, Tab cycles across the union of that modal
//     and any open non-modal overlays (e.g. Popover) stacked above topModalIdx.
func (s *OverlayStack) HandleTab(shift bool) bool {
	if s == nil || len(s.entries) == 0 {
		return false
	}
	for len(s.entries) > 0 {
		top := s.entries[len(s.entries)-1]
		if !top.CloseOnTab {
			break
		}
		prevLen := len(s.entries)
		if top.OnDismissWithReason != nil {
			if !top.OnDismissWithReason(DismissProgrammatic) {
				break
			}
		} else if top.OnDismiss != nil {
			top.OnDismiss()
		} else {
			break
		}
		if len(s.entries) == prevLen {
			break
		}
	}

	topModalIdx := s.topModalIndex()
	if topModalIdx < 0 {
		return false
	}
	list := s.activeTrapFocusList(topModalIdx)
	if len(list) == 0 {
		return true
	}
	CycleFocusables(list, shift)
	return true
}

func (s *OverlayStack) activeTrapFocusList(topModalIdx int) []runtime.Focusable {
	base := s.entries[topModalIdx].focusList()
	if topModalIdx == len(s.entries)-1 {
		return base
	}
	out := make([]runtime.Focusable, 0, len(base)+8)
	seen := make(map[runtime.NodeID]bool, len(base)+8)
	appendUnique := func(items []runtime.Focusable) {
		for _, f := range items {
			if f == nil {
				continue
			}
			id := f.NodeID()
			if id != 0 {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			out = append(out, f)
		}
	}
	appendUnique(base)
	for j := topModalIdx + 1; j < len(s.entries); j++ {
		if !s.entries[j].CloseOnTab {
			appendUnique(s.entries[j].focusList())
		}
	}
	return out
}

// CycleFocusables advances keyboard focus forward (shift == false) or backward (shift == true)
// with wraparound across list, returning true if list was non-empty.
func CycleFocusables(list []runtime.Focusable, shift bool) bool {
	n := len(list)
	if n == 0 {
		return false
	}
	cur := -1
	for idx, f := range list {
		if f != nil && f.HasFocus() {
			cur = idx
			break
		}
	}
	var next int
	if cur < 0 {
		if shift {
			next = n - 1
		} else {
			next = 0
		}
	} else if shift {
		next = (cur - 1 + n) % n
	} else {
		next = (cur + 1) % n
	}
	if list[next] != nil {
		list[next].Focus()
	}
	return true
}
