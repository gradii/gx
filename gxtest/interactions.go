package gxtest

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

// Click simulates a primary mouse button / keyboard activation click on node id.
func (h *Host) Click(id runtime.NodeID) { h.fireActionEvent(id, schema.EvClick.ID) }

// DoubleClick simulates a double-click action on node id.
func (h *Host) DoubleClick(id runtime.NodeID) { h.fireActionEvent(id, schema.EvDoubleClick.ID) }

// RightClick simulates a context-menu / secondary mouse click on node id.
func (h *Host) RightClick(id runtime.NodeID) { h.fireActionEvent(id, schema.EvRightClick.ID) }

// PointerEnter simulates cursor hover entry on node id.
func (h *Host) PointerEnter(id runtime.NodeID) { h.fireActionEvent(id, schema.EvPointerEnter.ID) }

// PointerExit simulates cursor hover exit on node id.
func (h *Host) PointerExit(id runtime.NodeID) { h.fireActionEvent(id, schema.EvPointerExit.ID) }

// PointerMove simulates cursor motion over node id and dispatches schema.EvPointerMove.
func (h *Host) PointerMove(id runtime.NodeID, ev schema.PointerEvent) {
	for _, fn := range h.handlers(id, schema.EvPointerMove.ID) {
		if cb, ok := fn.(func(schema.PointerEvent)); ok {
			cb(ev)
		}
	}
}

// Wheel simulates mouse wheel or trackpad pan scrolling over node id and dispatches schema.EvWheel.
func (h *Host) Wheel(id runtime.NodeID, ev schema.WheelEvent) {
	for _, fn := range h.handlers(id, schema.EvWheel.ID) {
		if cb, ok := fn.(func(schema.WheelEvent)); ok {
			cb(ev)
		}
	}
}

// Toggle simulates toggling a CheckBox / CheckButton / toggleable Button.
func (h *Host) Toggle(id runtime.NodeID, pressed bool) {
	if n := h.nodes[id]; n != nil {
		n.Bools[schema.PropPressed.ID] = pressed
	}
	h.fireBoolEvent(id, schema.EvToggle.ID, pressed)
}

// TypeText simulates user text entry on a LineEdit / TextEdit and fires schema.EvTextChange.
func (h *Host) TypeText(id runtime.NodeID, text string) {
	if n := h.nodes[id]; n != nil {
		n.Strings[schema.PropText.ID] = text
	}
	h.fireStringEvent(id, schema.EvTextChange.ID, text)
}

// InputText is a backward-compatible alias for TypeText.
func (h *Host) InputText(id runtime.NodeID, text string) {
	h.TypeText(id, text)
}

// SubmitText simulates pressing Enter inside a single-line text input.
func (h *Host) SubmitText(id runtime.NodeID, text string) {
	h.fireStringEvent(id, schema.EvTextSubmit.ID, text)
}

// SetIMEComposition sets or clears active CJK IME pre-edit composition state on node id.
func (h *Host) SetIMEComposition(id runtime.NodeID, active bool, preedit string) {
	if n := h.nodes[id]; n != nil {
		n.IMEActive = active
		if active {
			n.IMEPreedit = preedit
		} else {
			n.IMEPreedit = ""
		}
	}
}

// StartIME begins an active CJK IME pre-edit session on node id.
func (h *Host) StartIME(id runtime.NodeID, preedit string) {
	h.SetIMEComposition(id, true, preedit)
}

// CommitIME finishes CJK IME composition and commits the final string to PropText + EvTextChange.
func (h *Host) CommitIME(id runtime.NodeID, committed string) {
	if n := h.nodes[id]; n != nil {
		n.IMEActive = false
		n.IMEPreedit = ""
		n.Strings[schema.PropText.ID] = committed
	}
	h.fireStringEvent(id, schema.EvTextChange.ID, committed)
}

// CancelIMEAndBlur aborts CJK IME pre-edit composition and releases focus, triggering deferred model sync.
func (h *Host) CancelIMEAndBlur(id runtime.NodeID) {
	h.SetIMEComposition(id, false, "")
	h.Blur(id)
}

// Focus moves keyboard focus to node id (when visible, enabled, and non-inert) and fires
// EvFocusChange(false) on the previous node followed by EvFocusChange(true) on id.
func (h *Host) Focus(id runtime.NodeID) {
	if id != 0 && !h.canReceiveFocus(id) {
		return
	}
	if h.focusedID == id {
		return
	}
	prev := h.focusedID
	h.focusedID = id
	if prev != 0 {
		h.fireBoolEvent(prev, schema.EvFocusChange.ID, false)
	}
	if id != 0 {
		h.fireBoolEvent(id, schema.EvFocusChange.ID, true)
	}
}

// ReleaseFocus clears focus if node id currently holds it and fires EvFocusChange(false).
func (h *Host) ReleaseFocus(id runtime.NodeID) {
	if h.focusedID == id && id != 0 {
		h.focusedID = 0
		h.fireBoolEvent(id, schema.EvFocusChange.ID, false)
	}
}

// Blur releases keyboard focus from node id (if focused). When id == 0, blurs whichever node is focused.
func (h *Host) Blur(id runtime.NodeID) {
	if id == 0 {
		id = h.focusedID
	}
	h.ReleaseFocus(id)
}

// DispatchKey dispatches a normalized schema.KeyEvent to node id (or the currently focused node if id == 0),
// forwarding unconsumed key presses to Stage-3 overlay/shortcut handling when mounted inside gxtest.App.
func (h *Host) DispatchKey(id runtime.NodeID, ev schema.KeyEvent) {
	h.dispatchKeyDown(id, ev)
}

func (h *Host) dispatchKeyDown(id runtime.NodeID, ev schema.KeyEvent) bool {
	routeStage3 := id == 0 || id == h.focusedID
	target := id
	if target == 0 {
		target = h.focusedID
	}
	idx := h.keyDepth & 7
	h.keyDepth++
	h.keyConsumed[idx] = false
	ev = ev.BindConsumedFlag(&h.keyConsumed[idx])
	defer func() { h.keyDepth-- }()

	if target != 0 && h.canReceiveFocus(target) {
		for _, fn := range h.handlers(target, schema.EvKeyDown.ID) {
			if cb, ok := fn.(func(schema.KeyEvent)); ok {
				cb(ev)
			}
		}
	}
	if ev.IsConsumed() {
		return true
	}
	if routeStage3 && h.onUnhandledKey != nil {
		return h.onUnhandledKey(ev)
	}
	return false
}

// DispatchKeyUp dispatches a normalized key-release schema.KeyEvent to node id (or focused node if id == 0).
func (h *Host) DispatchKeyUp(id runtime.NodeID, ev schema.KeyEvent) bool {
	if id == 0 {
		id = h.focusedID
	}
	if id == 0 || !h.canReceiveFocus(id) {
		return false
	}
	idx := h.keyDepth & 7
	h.keyDepth++
	h.keyConsumed[idx] = false
	ev = ev.BindConsumedFlag(&h.keyConsumed[idx])
	defer func() { h.keyDepth-- }()

	for _, fn := range h.handlers(id, schema.EvKeyUp.ID) {
		if cb, ok := fn.(func(schema.KeyEvent)); ok {
			cb(ev)
		}
	}
	return ev.IsConsumed()
}

// PressKey is a shorthand for DispatchKey with no modifier keys pressed.
func (h *Host) PressKey(id runtime.NodeID, key string) {
	h.DispatchKey(id, schema.KeyEvent{Key: key})
}

// ResizeNode updates node id's CombinedMinSize and bounding Rect.Size (preserving Rect.Pos)
// and synchronously fires all bound schema.EvResized / runtime.ResizedEventID handlers.
func (h *Host) ResizeNode(id runtime.NodeID, minSize style.Vec2) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	n.MinSize = minSize
	n.Rect.Size = minSize
	n.ExplicitSize = true
	evID := schema.EvResized.ID
	h.fireActionEvent(id, evID)
	if runtime.ResizedEventID != 0 && runtime.ResizedEventID != evID {
		h.fireActionEvent(id, runtime.ResizedEventID)
	}
}

// ChangeValue simulates changing a range/slider/spinbox numeric value.
func (h *Host) ChangeValue(id runtime.NodeID, val float64) {
	if n := h.nodes[id]; n != nil {
		n.Floats[schema.PropValue.ID] = val
	}
	for _, fn := range h.handlers(id, schema.EvValueChange.ID) {
		if cb, ok := fn.(func(float64)); ok {
			cb(val)
		}
	}
}

// SelectTab simulates selecting a tab index on a TabBar/TabContainer.
func (h *Host) SelectTab(id runtime.NodeID, idx int) {
	if n := h.nodes[id]; n != nil {
		n.Ints[schema.PropCurrentTab.ID] = idx
	}
	h.fireIntEvent(id, schema.EvTabSelect.ID, idx)
}

// SelectItem simulates selecting an item index on an OptionButton/ItemList.
func (h *Host) SelectItem(id runtime.NodeID, idx int) {
	if n := h.nodes[id]; n != nil {
		n.Ints[schema.PropSelectedIndex.ID] = idx
	}
	h.fireIntEvent(id, schema.EvItemSelect.ID, idx)
}

// UserScrollX simulates horizontal user scrolling on a ScrollContainer.
func (h *Host) UserScrollX(id runtime.NodeID, x int) {
	if n := h.nodes[id]; n != nil {
		n.ScrollX = x
	}
	h.fireIntEvent(id, schema.EvScrollX.ID, x)
}

// UserScrollY simulates vertical user scrolling on a ScrollContainer.
func (h *Host) UserScrollY(id runtime.NodeID, y int) {
	if n := h.nodes[id]; n != nil {
		n.ScrollY = y
	}
	h.fireIntEvent(id, schema.EvScrollY.ID, y)
}

func (h *Host) handlers(id runtime.NodeID, ev runtime.EventID) []any {
	n := h.nodes[id]
	if n == nil {
		return nil
	}
	cp := make([]any, len(n.Events[ev]))
	copy(cp, n.Events[ev])
	return cp
}

func (h *Host) fireActionEvent(id runtime.NodeID, ev runtime.EventID) {
	for _, fn := range h.handlers(id, ev) {
		switch cb := fn.(type) {
		case func():
			cb()
		case func(struct{}):
			cb(struct{}{})
		}
	}
}

func (h *Host) fireBoolEvent(id runtime.NodeID, ev runtime.EventID, v bool) {
	for _, fn := range h.handlers(id, ev) {
		if cb, ok := fn.(func(bool)); ok {
			cb(v)
		}
	}
}

func (h *Host) fireIntEvent(id runtime.NodeID, ev runtime.EventID, v int) {
	for _, fn := range h.handlers(id, ev) {
		if cb, ok := fn.(func(int)); ok {
			cb(v)
		}
	}
}

func (h *Host) fireStringEvent(id runtime.NodeID, ev runtime.EventID, v string) {
	for _, fn := range h.handlers(id, ev) {
		if cb, ok := fn.(func(string)); ok {
			cb(v)
		}
	}
}
