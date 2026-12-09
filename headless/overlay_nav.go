package headless

import (
	"strings"

	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/style"
)

// OverlayToken provides the root *OverlayStack down the component hierarchy via DI.
var OverlayToken = rt.NewTokenWithDefault[*OverlayStack]("gx.OverlayStack", NewOverlayStack)

// OverlayEntry describes one active dismissible floating layer (Dropdown, Popover, Modal).
type OverlayEntry struct {
	ID             uint64
	Kind           string // "dropdown", "popover", "modal"
	CloseOnEsc     bool
	CloseOnOutside bool
	TrapFocus      bool
	BoundsFn       func() style.Rect
	TriggerBounds  func() style.Rect
	OnDismiss      func()
	Focusables     []rt.Focusable
	RestoreFocus   rt.Focusable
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
		// Modal explicitly blocks Escape dismissal -> still consume Escape so lower layers don't close!
		return top.TrapFocus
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
		n := len(e.Focusables)
		if n == 0 {
			return true
		}
		cur := -1
		for idx, f := range e.Focusables {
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
		if e.Focusables[next] != nil {
			e.Focusables[next].Focus()
		}
		return true
	}
	return false
}

// RovingIndex advances active list/menu/tab index skipping disabled items, with
// Home/End/ArrowUp/ArrowDown and prefix typeahead support.
func RovingMove(current, count, delta int, wrap bool, isDisabled func(int) bool) int {
	if count <= 0 {
		return -1
	}
	idx := current
	if idx < 0 || idx >= count {
		if delta >= 0 {
			idx = -1
		} else {
			idx = count
		}
	}
	for steps := 0; steps < count; steps++ {
		idx += delta
		if wrap {
			idx = ((idx % count) + count) % count
		} else {
			if idx < 0 {
				idx = 0
			}
			if idx >= count {
				idx = count - 1
			}
		}
		if isDisabled == nil || !isDisabled(idx) {
			return idx
		}
		if !wrap && (idx == 0 || idx == count-1) {
			break
		}
	}
	return current
}

// TypeaheadMatch finds the next enabled item starting after current whose label
// begins with query (case-insensitive).
func TypeaheadMatch(current, count int, query string, labelOf func(int) string, isDisabled func(int) bool) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || count <= 0 || labelOf == nil {
		return current
	}
	for step := 1; step <= count; step++ {
		idx := (current + step) % count
		if idx < 0 {
			idx = 0
		}
		if isDisabled != nil && isDisabled(idx) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(labelOf(idx)), q) {
			return idx
		}
	}
	return current
}
