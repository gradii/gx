package godot

import (
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/BaseButton"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/FoldableContainer"
	"graphics.gd/classdb/HScrollBar"
	"graphics.gd/classdb/Input"
	"graphics.gd/classdb/InputEvent"
	"graphics.gd/classdb/InputEventKey"
	"graphics.gd/classdb/InputEventMouseButton"
	"graphics.gd/classdb/InputEventMouseMotion"
	"graphics.gd/classdb/InputEventPanGesture"
	"graphics.gd/classdb/ItemList"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/OptionButton"
	"graphics.gd/classdb/Range"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/ScrollContainer"
	"graphics.gd/classdb/TabBar"
	"graphics.gd/classdb/TabContainer"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Tree"
	"graphics.gd/classdb/TreeItem"
	"graphics.gd/classdb/VScrollBar"
	"graphics.gd/classdb/Viewport"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
)

// EventBinder wires a Godot signal or GUI input hook on node to invoke handler.
// External consumers should check h.CanFireEvent(id) inside signal callbacks so
// suppressed programmatic updates and freed nodes never dispatch stale events.
type EventBinder func(h *Host, id runtime.NodeID, node Node.Instance, handler any)

var (
	eventMu    sync.Mutex
	eventTable atomic.Pointer[[]EventBinder]
)

// RegisterEventBinder registers or overrides an event signal binder for ev so
// external open-source packages can bind custom Godot signals without modifying gx/godot.
func RegisterEventBinder(ev runtime.EventID, fn EventBinder) {
	if ev == 0 || fn == nil {
		return
	}
	eventMu.Lock()
	defer eventMu.Unlock()

	var cur []EventBinder
	if p := eventTable.Load(); p != nil {
		cur = *p
	}
	need := int(ev) + 1
	if need < len(cur) {
		need = len(cur)
	}
	next := make([]EventBinder, need)
	copy(next, cur)
	next[ev] = fn
	eventTable.Store(&next)
}

func lookupEventBinder(ev runtime.EventID) EventBinder {
	p := eventTable.Load()
	if p == nil {
		return nil
	}
	tbl := *p
	if int(ev) >= len(tbl) {
		return nil
	}
	return tbl[ev]
}

type trampolineBox struct {
	alive    bool
	suppress int

	boundGuiInput bool
	boundClick    bool
	boundPtrEnter bool
	boundPtrExit  bool
	boundResized  bool
	boundToggle   bool
	boundValue    bool
	boundScrollX  bool
	boundScrollY  bool
	boundText     bool
	boundSubmit   bool
	boundFocus    bool
	boundItemSel  bool
	boundTabSel   bool
	boundFold     bool
	boundMeta     bool
	boundTreeSel  bool
	boundTreeCol  bool
	boundTreeBtn  bool

	onClick        []func()
	onDoubleClick  []func()
	onRightClick   []func()
	onPtrEnter     []func()
	onPtrExit      []func()
	onResized      []func()
	onToggle       []func(bool)
	onFoldChange   []func(bool)
	onFocusChange  []func(bool)
	onValueChange  []func(float64)
	onTextChange   []func(string)
	onTextSubmit   []func(string)
	onTabSelect    []func(int)
	onItemSelect   []func(int)
	onScrollX      []func(int)
	onScrollY      []func(int)
	onKeyDown      []func(schema.KeyEvent)
	onKeyUp        []func(schema.KeyEvent)
	onMetaClick    []func(schema.MetaLinkEvent)
	onTreeSelect   []func(string)
	onTreeCollapse []func(schema.TreeCollapseEvent)
	onTreeButton   []func(schema.TreeButtonEvent)
	onPointerMove  []func(schema.PointerEvent)
	onWheel        []func(schema.WheelEvent)
}

func (b *trampolineBox) withSuppress(fn func()) {
	b.suppress++
	defer func() { b.suppress-- }()
	fn()
}

func (b *trampolineBox) canFire() bool {
	return b != nil && b.alive && b.suppress == 0
}

func (h *Host) ensurePointerMouseFilter(s *nodeSlot) {
	if s == nil || s.ctrl == Control.Nil || s.hasExplicitMouseFilter {
		return
	}
	if s.ctrl.MouseFilter() == Control.MouseFilterIgnore {
		s.ctrl.SetMouseFilter(Control.MouseFilterPass)
	}
}

func (h *Host) ensureGuiInputHook(s *nodeSlot) {
	box := s.box
	if box.boundGuiInput || s.ctrl == Control.Nil {
		return
	}
	box.boundGuiInput = true
	ctrl := s.ctrl
	h.ensurePointerMouseFilter(s)
	_, isBaseButton := Object.As[BaseButton.Instance](s.node)

	ctrl.OnGuiInput(func(ev InputEvent.Instance) {
		if !box.canFire() || ev == InputEvent.Nil {
			return
		}
		if mm, ok := Object.As[InputEventMouseMotion.Instance](ev); ok {
			if len(box.onPointerMove) > 0 {
				em := mm.AsInputEventMouse()
				mods := mm.AsInputEventWithModifiers()
				pev := schema.PointerEvent{
					LocalPos:  fromGDVec2(em.Position()),
					GlobalPos: fromGDVec2(em.GlobalPosition()),
					Delta:     fromGDVec2(mm.Relative()),
					Buttons:   uint8(em.ButtonMask()),
					Alt:       mods.AltPressed(),
					Shift:     mods.ShiftPressed(),
					Ctrl:      mods.CtrlPressed(),
					Meta:      mods.MetaPressed(),
				}
				for _, fn := range box.onPointerMove {
					fn(pev)
				}
			}
			return
		}
		if mb, ok := Object.As[InputEventMouseButton.Instance](ev); ok {
			switch mb.ButtonIndex() {
			case Input.MouseButtonLeft:
				if mb.AsInputEvent().IsPressed() {
					if mb.DoubleClick() && len(box.onDoubleClick) > 0 {
						ctrl.AcceptEvent()
						for _, fn := range box.onDoubleClick {
							fn()
						}
						return
					}
					if !isBaseButton && len(box.onClick) > 0 {
						ctrl.AcceptEvent()
						for _, fn := range box.onClick {
							fn()
						}
					}
				}
			case Input.MouseButtonRight:
				if len(box.onRightClick) > 0 {
					// Consume RMB on both press and release so context menus never leak to game camera.
					ctrl.AcceptEvent()
					if mb.AsInputEvent().IsPressed() {
						for _, fn := range box.onRightClick {
							fn()
						}
					}
				}
			case Input.MouseButtonWheelUp, Input.MouseButtonWheelDown, Input.MouseButtonWheelLeft, Input.MouseButtonWheelRight:
				if len(box.onWheel) > 0 {
					ctrl.AcceptEvent()
					if mb.AsInputEvent().IsPressed() {
						factor := float32(mb.Factor())
						if factor <= 0 {
							factor = 1.0
						}
						var delta style.Vec2
						switch mb.ButtonIndex() {
						case Input.MouseButtonWheelUp:
							delta = style.V2(0, -factor)
						case Input.MouseButtonWheelDown:
							delta = style.V2(0, factor)
						case Input.MouseButtonWheelLeft:
							delta = style.V2(-factor, 0)
						case Input.MouseButtonWheelRight:
							delta = style.V2(factor, 0)
						}
						em := mb.AsInputEventMouse()
						mods := mb.AsInputEventWithModifiers()
						wev := schema.WheelEvent{
							LocalPos:  fromGDVec2(em.Position()),
							GlobalPos: fromGDVec2(em.GlobalPosition()),
							Delta:     delta,
							Factor:    factor,
							Alt:       mods.AltPressed(),
							Shift:     mods.ShiftPressed(),
							Ctrl:      mods.CtrlPressed(),
							Meta:      mods.MetaPressed(),
						}
						for _, fn := range box.onWheel {
							fn(wev)
						}
					}
				}
			}
			return
		}
		if pg, ok := Object.As[InputEventPanGesture.Instance](ev); ok {
			if len(box.onWheel) > 0 {
				ctrl.AcceptEvent()
				eg := pg.AsInputEventGesture()
				mods := pg.AsInputEventWithModifiers()
				local := fromGDVec2(eg.Position())
				global := local
				if ctrl.AsNode().IsInsideTree() {
					gr := fromGDRect(ctrl.GetGlobalRect())
					global = style.V2(gr.Pos.X+local.X, gr.Pos.Y+local.Y)
				}
				wev := schema.WheelEvent{
					LocalPos:  local,
					GlobalPos: global,
					Delta:     fromGDVec2(pg.Delta()),
					Factor:    1.0,
					Alt:       mods.AltPressed(),
					Shift:     mods.ShiftPressed(),
					Ctrl:      mods.CtrlPressed(),
					Meta:      mods.MetaPressed(),
				}
				for _, fn := range box.onWheel {
					fn(wev)
				}
			}
			return
		}
		if ke, ok := Object.As[InputEventKey.Instance](ev); ok {
			isDown := ke.AsInputEvent().IsPressed()
			if (isDown && len(box.onKeyDown) == 0) || (!isDown && len(box.onKeyUp) == 0) {
				return
			}
			kev, releaseFlag, ok := h.keyEventFromGodot(ke)
			if !ok {
				return
			}
			if isDown {
				for _, fn := range box.onKeyDown {
					fn(kev)
				}
			} else {
				for _, fn := range box.onKeyUp {
					fn(kev)
				}
			}
			consumed := kev.IsConsumed()
			releaseFlag()
			if consumed {
				ctrl.AcceptEvent()
			}
		}
	})
}

func (h *Host) keyEventFromGodot(ke InputEventKey.Instance) (schema.KeyEvent, func(), bool) {
	rawCode := ke.Keycode()
	keyName := normalizeKeycode(rawCode)
	physName := normalizeKeycode(ke.PhysicalKeycode())
	if keyName == "" {
		keyName = physName
	}
	var txt string
	if u := rune(ke.Unicode()); u >= 0x20 && u != 0x7f && utf8.ValidRune(u) {
		txt = string(u)
		if keyName == "" {
			keyName = txt
		}
	}
	if keyName == "" {
		return schema.KeyEvent{}, nil, false
	}
	mods := ke.AsInputEventWithModifiers()
	shift := mods.ShiftPressed() || rawCode == Input.KeyBacktab
	idx := h.keyDepth & 7
	h.keyDepth++
	h.keyConsumed[idx] = false
	kev := schema.KeyEvent{
		Key:      keyName,
		Physical: physName,
		Text:     txt,
		Repeat:   ke.AsInputEvent().IsEcho(),
		Shift:    shift,
		Ctrl:     mods.CtrlPressed(),
		Alt:      mods.AltPressed(),
		Meta:     mods.MetaPressed(),
	}.BindConsumedFlag(&h.keyConsumed[idx])
	return kev, func() { h.keyDepth-- }, true
}

func normalizeKeycode(k Input.Key) string {
	switch {
	case k >= Input.KeyA && k <= Input.KeyZ:
		return string(rune('A' + (k - Input.KeyA)))
	case k >= Input.Key0 && k <= Input.Key9:
		return string(rune('0' + (k - Input.Key0)))
	case k >= Input.KeyKp0 && k <= Input.KeyKp9:
		return string(rune('0' + (k - Input.KeyKp0)))
	case k >= Input.KeyF1 && k <= Input.KeyF35:
		return "F" + strconv.Itoa(int(k-Input.KeyF1)+1)
	}
	switch k {
	case Input.KeyEscape:
		return "Escape"
	case Input.KeyEnter, Input.KeyKpEnter:
		return "Enter"
	case Input.KeyTab, Input.KeyBacktab:
		return "Tab"
	case Input.KeyBackspace:
		return "Backspace"
	case Input.KeyDelete:
		return "Delete"
	case Input.KeyInsert:
		return "Insert"
	case Input.KeyPause:
		return "Pause"
	case Input.KeyPrint:
		return "Print"
	case Input.KeyClear:
		return "Clear"
	case Input.KeyMenu:
		return "Menu"
	case Input.KeyHome:
		return "Home"
	case Input.KeyEnd:
		return "End"
	case Input.KeyPageup:
		return "PageUp"
	case Input.KeyPagedown:
		return "PageDown"
	case Input.KeyUp:
		return "ArrowUp"
	case Input.KeyDown:
		return "ArrowDown"
	case Input.KeyLeft:
		return "ArrowLeft"
	case Input.KeyRight:
		return "ArrowRight"
	case Input.KeySpace:
		return "Space"
	case Input.KeyShift:
		return "Shift"
	case Input.KeyCtrl:
		return "Control"
	case Input.KeyAlt:
		return "Alt"
	case Input.KeyMeta:
		return "Meta"
	case Input.KeyCapslock:
		return "CapsLock"
	case Input.KeyPlus, Input.KeyKpAdd:
		return "+"
	case Input.KeyMinus, Input.KeyKpSubtract:
		return "-"
	case Input.KeyAsterisk, Input.KeyKpMultiply:
		return "*"
	case Input.KeySlash, Input.KeyKpDivide:
		return "/"
	case Input.KeyPeriod, Input.KeyKpPeriod:
		return "."
	case Input.KeyComma:
		return ","
	case Input.KeyEqual:
		return "="
	case Input.KeySemicolon:
		return ";"
	case Input.KeyColon:
		return ":"
	case Input.KeyApostrophe:
		return "'"
	case Input.KeyQuotedbl:
		return "\""
	case Input.KeyQuoteleft:
		return "`"
	case Input.KeyAsciitilde:
		return "~"
	case Input.KeyBracketleft:
		return "["
	case Input.KeyBracketright:
		return "]"
	case Input.KeyBraceleft:
		return "{"
	case Input.KeyBraceright:
		return "}"
	case Input.KeyBackslash:
		return "\\"
	case Input.KeyBar:
		return "|"
	case Input.KeyExclam:
		return "!"
	case Input.KeyAt:
		return "@"
	case Input.KeyNumbersign:
		return "#"
	case Input.KeyDollar:
		return "$"
	case Input.KeyPercent:
		return "%"
	case Input.KeyAsciicircum:
		return "^"
	case Input.KeyAmpersand:
		return "&"
	case Input.KeyParenleft:
		return "("
	case Input.KeyParenright:
		return ")"
	case Input.KeyUnderscore:
		return "_"
	case Input.KeyLess:
		return "<"
	case Input.KeyGreater:
		return ">"
	case Input.KeyQuestion:
		return "?"
	default:
		return ""
	}
}

func (h *Host) BindEvent(id runtime.NodeID, ev runtime.EventID, handler any) {
	s := h.resolveSlot(id)
	if s == nil || handler == nil {
		return
	}
	if binder := lookupEventBinder(ev); binder != nil {
		binder(h, id, s.node, handler)
		return
	}
	if s.custom.BindCustomEv != nil {
		s.custom.BindCustomEv(ev, handler)
	}
}

func init() {
	RegisterEventBinder(schema.EvClick.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func())
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onClick = append(box.onClick, fn)
		if bb, ok := Object.As[BaseButton.Instance](node); ok {
			if !box.boundClick {
				box.boundClick = true
				bb.OnPressed(func() {
					if box.canFire() {
						for _, cb := range box.onClick {
							cb()
						}
					}
				})
			}
		} else {
			h.ensureGuiInputHook(s)
		}
	})

	RegisterEventBinder(schema.EvDoubleClick.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		if fn, ok := handler.(func()); ok {
			if s := h.resolveSlot(id); s != nil {
				s.box.onDoubleClick = append(s.box.onDoubleClick, fn)
				h.ensureGuiInputHook(s)
			}
		}
	})

	RegisterEventBinder(schema.EvRightClick.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		if fn, ok := handler.(func()); ok {
			if s := h.resolveSlot(id); s != nil {
				s.box.onRightClick = append(s.box.onRightClick, fn)
				h.ensureGuiInputHook(s)
			}
		}
	})

	RegisterEventBinder(schema.EvPointerEnter.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func())
		s := h.resolveSlot(id)
		if !ok || s == nil || s.ctrl == Control.Nil {
			return
		}
		h.ensurePointerMouseFilter(s)
		if !s.hasHoverHook {
			s.hasHoverHook = true
			h.hoverListeners++
		}
		box := s.box
		box.onPtrEnter = append(box.onPtrEnter, fn)
		if !box.boundPtrEnter {
			box.boundPtrEnter = true
			s.ctrl.OnMouseEntered(func() {
				h.enterPointerSlot(id)
			})
		}
	})

	RegisterEventBinder(schema.EvPointerExit.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func())
		s := h.resolveSlot(id)
		if !ok || s == nil || s.ctrl == Control.Nil {
			return
		}
		h.ensurePointerMouseFilter(s)
		if !s.hasHoverHook {
			s.hasHoverHook = true
			h.hoverListeners++
		}
		box := s.box
		box.onPtrExit = append(box.onPtrExit, fn)
		if !box.boundPtrExit {
			box.boundPtrExit = true
			s.ctrl.OnMouseExited(func() {
				cur := h.resolveSlot(id)
				if cur == nil || cur.node == Node.Nil {
					return
				}
				if cur.node.IsInsideTree() {
					if vp := Viewport.Get(cur.node); vp != Viewport.Nil {
						if hov := vp.GuiGetHoveredControl(); hov != Control.Nil && isNodeOrDescendant(cur.node, hov.AsNode()) {
							// Pointer moved from container onto its own MOUSE_FILTER_STOP child: remain hovered.
							return
						}
					}
				}
				h.exitPointerSlot(id)
			})
		}
	})

	RegisterEventBinder(schema.EvResized.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func())
		s := h.resolveSlot(id)
		if !ok || s == nil || s.ctrl == Control.Nil {
			return
		}
		box := s.box
		box.onResized = append(box.onResized, fn)
		if !box.boundResized {
			box.boundResized = true
			s.ctrl.OnResized(func() {
				if box.canFire() {
					for _, cb := range box.onResized {
						cb()
					}
				}
			})
		}
	})

	RegisterEventBinder(schema.EvToggle.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(bool))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onToggle = append(box.onToggle, fn)
		if !box.boundToggle {
			if bb, ok := Object.As[BaseButton.Instance](node); ok {
				box.boundToggle = true
				bb.OnToggled(func(pressed bool) {
					if box.canFire() {
						for _, cb := range box.onToggle {
							cb(pressed)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvFoldChange.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(bool))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onFoldChange = append(box.onFoldChange, fn)
		if !box.boundFold {
			if fc, ok := Object.As[FoldableContainer.Instance](node); ok {
				box.boundFold = true
				fc.OnFoldingChanged(func(folded bool) {
					if box.canFire() {
						for _, cb := range box.onFoldChange {
							cb(folded)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvFocusChange.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func(bool))
		s := h.resolveSlot(id)
		if !ok || s == nil || s.ctrl == Control.Nil {
			return
		}
		box := s.box
		box.onFocusChange = append(box.onFocusChange, fn)
		if !box.boundFocus {
			box.boundFocus = true
			s.ctrl.OnFocusEntered(func() {
				if box.canFire() {
					for _, cb := range box.onFocusChange {
						cb(true)
					}
				}
			})
			s.ctrl.OnFocusExited(func() {
				if box.canFire() {
					for _, cb := range box.onFocusChange {
						cb(false)
					}
				}
			})
		}
	})

	RegisterEventBinder(schema.EvValueChange.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(float64))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onValueChange = append(box.onValueChange, fn)
		if !box.boundValue {
			if rg, ok := Object.As[Range.Instance](node); ok {
				box.boundValue = true
				rg.OnValueChanged(func(v Float.X) {
					if box.canFire() {
						fv := float64(v)
						for _, cb := range box.onValueChange {
							cb(fv)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvScrollX.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(int))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onScrollX = append(box.onScrollX, fn)
		if !box.boundScrollX {
			if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
				if hb := sc.GetHScrollBar(); hb != HScrollBar.Nil {
					box.boundScrollX = true
					hb.AsRange().OnValueChanged(func(v Float.X) {
						if box.canFire() {
							iv := int(v)
							for _, cb := range box.onScrollX {
								cb(iv)
							}
						}
					})
				}
			}
		}
	})

	RegisterEventBinder(schema.EvScrollY.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(int))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onScrollY = append(box.onScrollY, fn)
		if !box.boundScrollY {
			if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
				if vb := sc.GetVScrollBar(); vb != VScrollBar.Nil {
					box.boundScrollY = true
					vb.AsRange().OnValueChanged(func(v Float.X) {
						if box.canFire() {
							iv := int(v)
							for _, cb := range box.onScrollY {
								cb(iv)
							}
						}
					})
				}
			}
		}
	})

	RegisterEventBinder(schema.EvTextChange.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(string))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onTextChange = append(box.onTextChange, fn)
		if !box.boundText {
			if le, ok := Object.As[LineEdit.Instance](node); ok {
				box.boundText = true
				le.OnTextChanged(func(txt string) {
					if box.canFire() {
						for _, cb := range box.onTextChange {
							cb(txt)
						}
					}
				})
			} else if te, ok := Object.As[TextEdit.Instance](node); ok {
				box.boundText = true
				te.OnTextChanged(func() {
					if box.canFire() {
						txt := te.Text()
						for _, cb := range box.onTextChange {
							cb(txt)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvTextSubmit.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(string))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onTextSubmit = append(box.onTextSubmit, fn)
		if !box.boundSubmit {
			if le, ok := Object.As[LineEdit.Instance](node); ok {
				box.boundSubmit = true
				le.OnTextSubmitted(func(txt string) {
					if box.canFire() {
						for _, cb := range box.onTextSubmit {
							cb(txt)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvTabSelect.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(int))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onTabSelect = append(box.onTabSelect, fn)
		if !box.boundTabSel {
			if tb, ok := Object.As[TabBar.Instance](node); ok {
				box.boundTabSel = true
				tb.OnTabSelected(func(idx int) {
					if box.canFire() {
						for _, cb := range box.onTabSelect {
							cb(idx)
						}
					}
				})
			} else if tc, ok := Object.As[TabContainer.Instance](node); ok {
				box.boundTabSel = true
				tc.OnTabSelected(func(idx int) {
					if box.canFire() {
						for _, cb := range box.onTabSelect {
							cb(idx)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvItemSelect.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(int))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onItemSelect = append(box.onItemSelect, fn)
		if !box.boundItemSel {
			if ob, ok := Object.As[OptionButton.Instance](node); ok {
				box.boundItemSel = true
				ob.OnItemSelected(func(idx int) {
					if box.canFire() {
						for _, cb := range box.onItemSelect {
							cb(idx)
						}
					}
				})
			} else if il, ok := Object.As[ItemList.Instance](node); ok {
				box.boundItemSel = true
				il.OnItemSelected(func(idx int) {
					if box.canFire() {
						for _, cb := range box.onItemSelect {
							cb(idx)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvKeyDown.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func(schema.KeyEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		s.box.onKeyDown = append(s.box.onKeyDown, fn)
		if s.ctrl != Control.Nil && s.ctrl.FocusMode() == Control.FocusNone && !s.hasExplicitFocusMode {
			s.ctrl.SetFocusMode(Control.FocusClick)
		}
		h.ensureGuiInputHook(s)
	})

	RegisterEventBinder(schema.EvKeyUp.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func(schema.KeyEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		s.box.onKeyUp = append(s.box.onKeyUp, fn)
		if s.ctrl != Control.Nil && s.ctrl.FocusMode() == Control.FocusNone && !s.hasExplicitFocusMode {
			s.ctrl.SetFocusMode(Control.FocusClick)
		}
		h.ensureGuiInputHook(s)
	})

	RegisterEventBinder(schema.EvMetaClick.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(schema.MetaLinkEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onMetaClick = append(box.onMetaClick, fn)
		if !box.boundMeta {
			if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
				box.boundMeta = true
				rtl.OnMetaClicked(func(meta any) {
					if box.canFire() {
						kind, payload := splitMetaLinkPayload(fmt.Sprint(meta))
						ev := schema.MetaLinkEvent{Kind: kind, Payload: payload}
						for _, cb := range box.onMetaClick {
							cb(ev)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvTreeSelect.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(string))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onTreeSelect = append(box.onTreeSelect, fn)
		if !box.boundTreeSel {
			if tree, ok := Object.As[Tree.Instance](node); ok {
				if s.tree == nil {
					s.tree = &treeState{}
				}
				ts := s.tree
				box.boundTreeSel = true
				tree.OnItemSelected(func() {
					if !box.canFire() {
						return
					}
					sel := tree.GetSelected()
					if sel == TreeItem.Nil {
						return
					}
					if key, ok := ts.lookupMeta(sel.GetMetadata(0)); ok {
						for _, cb := range box.onTreeSelect {
							cb(key)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvTreeCollapse.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(schema.TreeCollapseEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onTreeCollapse = append(box.onTreeCollapse, fn)
		if !box.boundTreeCol {
			if tree, ok := Object.As[Tree.Instance](node); ok {
				if s.tree == nil {
					s.tree = &treeState{}
				}
				ts := s.tree
				box.boundTreeCol = true
				tree.OnItemCollapsed(func(item TreeItem.Instance) {
					if !box.canFire() || item == TreeItem.Nil {
						return
					}
					if key, ok := ts.lookupMeta(item.GetMetadata(0)); ok {
						ev := schema.TreeCollapseEvent{Key: key, Collapsed: item.Collapsed()}
						for _, cb := range box.onTreeCollapse {
							cb(ev)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvTreeButton.ID, func(h *Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(schema.TreeButtonEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		box := s.box
		box.onTreeButton = append(box.onTreeButton, fn)
		if !box.boundTreeBtn {
			if tree, ok := Object.As[Tree.Instance](node); ok {
				if s.tree == nil {
					s.tree = &treeState{}
				}
				ts := s.tree
				box.boundTreeBtn = true
				tree.OnButtonClicked(func(item TreeItem.Instance, col int, btnID int, _ int) {
					if !box.canFire() || item == TreeItem.Nil {
						return
					}
					if key, ok := ts.lookupMeta(item.GetMetadata(0)); ok {
						ev := schema.TreeButtonEvent{Key: key, Column: col, ButtonID: btnID}
						for _, cb := range box.onTreeButton {
							cb(ev)
						}
					}
				})
			}
		}
	})

	RegisterEventBinder(schema.EvPointerMove.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func(schema.PointerEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		s.box.onPointerMove = append(s.box.onPointerMove, fn)
		h.ensureGuiInputHook(s)
	})

	RegisterEventBinder(schema.EvWheel.ID, func(h *Host, id runtime.NodeID, _ Node.Instance, handler any) {
		fn, ok := handler.(func(schema.WheelEvent))
		s := h.resolveSlot(id)
		if !ok || s == nil {
			return
		}
		s.box.onWheel = append(s.box.onWheel, fn)
		h.ensureGuiInputHook(s)
	})
}
