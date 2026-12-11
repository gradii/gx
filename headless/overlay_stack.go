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

// OverlayEntry describes one active dismissible floating layer (Dropdown, Popover, Modal).
type OverlayEntry struct {
	ID                  uint64
	Kind                string // "dropdown", "popover", "modal"
	CloseOnEsc          bool
	CloseOnOutside      bool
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

// OverlayStack coordinates LIFO Escape dismissal, click-outside dismissal, and
// modal Tab focus-trapping across nested popovers, menus, and dialogs.
type OverlayStack struct {
	nextID  uint64
	entries []*OverlayEntry
}

func NewOverlayStack() *OverlayStack {
	return &OverlayStack{}
}

func (s *OverlayStack) Len() int { return len(s.entries) }

// Push registers entry at the top of the LIFO stack and returns an unregister function
// suitable for `c.OnDestroy(unregister)`.
func (s *OverlayStack) Push(entry OverlayEntry) (unregister func()) {
	s.nextID++
	entry.ID = s.nextID
	ptr := &entry
	s.entries = append(s.entries, ptr)
	return func() {
		for i := len(s.entries) - 1; i >= 0; i-- {
			if s.entries[i].ID == ptr.ID {
				restore := s.entries[i].RestoreFocus
				copy(s.entries[i:], s.entries[i+1:])
				s.entries[len(s.entries)-1] = nil
				s.entries = s.entries[:len(s.entries)-1]
				if restore != nil {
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

// HandleTab cycles focus strictly inside the topmost TrapFocus overlay (Tab / Shift+Tab).
func (s *OverlayStack) HandleTab(shift bool) bool {
	for i := len(s.entries) - 1; i >= 0; i-- {
		e := s.entries[i]
		if !e.TrapFocus {
			continue
		}
		list := e.focusList()
		n := len(list)
		if n == 0 {
			return true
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
	return false
}
