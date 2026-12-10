package tkit

import (
	"fmt"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// MenuItem describes one command or separator in TMenu.
type MenuItem struct {
	ID        string
	Label     string
	Disabled  bool
	Separator bool
}

// MenuToken allows nested submenus (<TMenu> inside <TMenu>) to discover their parent menu via TryInjectSkipSelf.
var MenuToken = runtime.NewToken[*TMenuController]("tkit.Menu")

type TMenuController struct {
	CloseTree func()
	Depth     int
}

type menuEntry struct {
	Key   string
	Index int
	Item  MenuItem
}

type tMenuState struct {
	srt           *signals.Runtime
	overlays      *headless.OverlayStack
	baseAnchor    headless.AnchorConfig
	parentMenu    *TMenuController
	ctrl          *TMenuController
	activeIdx     *signals.Signal[int]
	rootRef       runtime.Ref[runtime.ControlHandle]
	triggerRef    runtime.Ref[runtime.ControlHandle]
	effTriggerRef runtime.Ref[runtime.ControlHandle]
	menuRef       runtime.Ref[runtime.ControlHandle]
	itemRefs      map[string]*runtime.Ref[runtime.ControlHandle]
	popOverlay    func()
}

func (u *TMenu) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	if cfg, ok := headless.AnchorConfigToken.TryInject(c); ok {
		u.baseAnchor = cfg
	} else {
		u.baseAnchor = headless.DefaultAnchorConfig(headless.BottomStart)
	}
	if pm, ok := MenuToken.TryInjectSkipSelf(c); ok {
		u.parentMenu = pm
	}
	depth := 0
	if u.parentMenu != nil {
		depth = u.parentMenu.Depth + 1
	}
	u.ctrl = &TMenuController{
		Depth: depth,
		CloseTree: func() {
			u.Open.Set(u.srt, false)
			if u.parentMenu != nil && u.parentMenu.CloseTree != nil {
				u.parentMenu.CloseTree()
			}
		},
	}
	MenuToken.Provide(c, u.ctrl)
	// Isolate transient popup menu buttons from polluting an enclosing modal dialog's Tab ring.
	ui.FocusScopeToken.Provide(c, nil)

	u.activeIdx = runtime.Signal(c, -1)
	u.itemRefs = make(map[string]*runtime.Ref[runtime.ControlHandle], 8)
	c.OnDestroy(u.clearOverlay)
}

func (u *TMenu) entries() []menuEntry {
	items := u.Items.Get()
	if len(items) == 0 {
		return nil
	}
	out := make([]menuEntry, len(items))
	for i, it := range items {
		out[i] = menuEntry{
			Key:   menuItemKey(it, i),
			Index: i,
			Item:  it,
		}
	}
	return out
}

func menuItemKey(it MenuItem, idx int) string {
	if !it.Separator && it.ID != "" {
		return it.ID
	}
	return fmt.Sprintf("__menu_%d", idx)
}

func (u *TMenu) bindItemRef(key string) *runtime.Ref[runtime.ControlHandle] {
	if u.itemRefs == nil {
		u.itemRefs = make(map[string]*runtime.Ref[runtime.ControlHandle], 8)
	}
	r, ok := u.itemRefs[key]
	if !ok {
		r = &runtime.Ref[runtime.ControlHandle]{}
		u.itemRefs[key] = r
	}
	return r
}

func (u *TMenu) anchorTrigger() *runtime.Ref[runtime.ControlHandle] {
	return bindEffectiveTriggerRef(&u.effTriggerRef, &u.triggerRef, &u.rootRef)
}

func (u *TMenu) anchorCfg() headless.AnchorConfig {
	return resolveAnchorConfig(u.baseAnchor, u.Placement, u.Gap)
}

func (u *TMenu) onPopupMount() {
	if u.popOverlay == nil {
		u.popOverlay = u.overlays.Push(headless.OverlayEntry{
			Kind:           "dropdown",
			CloseOnEsc:     true,
			CloseOnOutside: true,
			OnDismiss:      func() { u.Open.Set(u.srt, false) },
			BoundsFn: func() style.Rect {
				if h, ok := u.menuRef.Get(); ok {
					return h.GlobalRect()
				}
				return style.Rect{}
			},
			TriggerBounds: func() style.Rect {
				if h, ok := u.anchorTrigger().Get(); ok {
					return h.GlobalRect()
				}
				return style.Rect{}
			},
		})
	}
	items := u.Items.Get()
	first := headless.RovingFirst(len(items), u.disabledPredicate(items))
	u.focusItemAt(items, first)
}

func (u *TMenu) clearOverlay() {
	if u.popOverlay != nil {
		fn := u.popOverlay
		u.popOverlay = nil
		fn()
	}
}

func (u *TMenu) disabledPredicate(items []MenuItem) func(int) bool {
	return func(i int) bool {
		return i < 0 || i >= len(items) || items[i].Disabled || items[i].Separator
	}
}

func (u *TMenu) currentActiveIndex(items []MenuItem) int {
	for i, it := range items {
		if it.Separator {
			continue
		}
		if ref, ok := u.itemRefs[menuItemKey(it, i)]; ok {
			if h, ok2 := ref.Get(); ok2 && h.HasFocus() {
				return i
			}
		}
	}
	return u.activeIdx.Get()
}

func (u *TMenu) focusItemAt(items []MenuItem, idx int) {
	u.activeIdx.Set(idx)
	if idx >= 0 && idx < len(items) && !items[idx].Separator && !items[idx].Disabled {
		if ref, ok := u.itemRefs[menuItemKey(items[idx], idx)]; ok {
			if h, ok2 := ref.Get(); ok2 {
				h.Focus()
				return
			}
		}
	}
	if panel, ok := u.menuRef.Get(); ok {
		panel.Focus()
	}
}

func (u *TMenu) onKeyDown(ev schema.KeyEvent) {
	items := u.Items.Get()
	isDisabled := u.disabledPredicate(items)
	cur := u.currentActiveIndex(items)

	switch ev.Key {
	case "ArrowDown":
		if !u.Open.Get() {
			u.Open.Set(u.srt, true)
			return
		}
		next := headless.RovingMove(cur, len(items), 1, true, isDisabled)
		u.focusItemAt(items, next)
	case "ArrowUp":
		if !u.Open.Get() {
			u.Open.Set(u.srt, true)
			return
		}
		prev := headless.RovingMove(cur, len(items), -1, true, isDisabled)
		u.focusItemAt(items, prev)
	case "Home":
		if u.Open.Get() {
			first := headless.RovingFirst(len(items), isDisabled)
			u.focusItemAt(items, first)
		}
	case "End":
		if u.Open.Get() {
			last := headless.RovingLast(len(items), isDisabled)
			u.focusItemAt(items, last)
		}
	case "Enter":
		if u.Open.Get() && cur >= 0 && cur < len(items) && !isDisabled(cur) {
			u.pick(items[cur].ID)
		}
	case "Escape":
		if u.Open.Get() {
			if u.overlays != nil && u.overlays.HandleEscape() {
				return
			}
			u.Open.Set(u.srt, false)
		}
	}
}

func (u *TMenu) pick(id string) {
	u.Select.Emit(u.srt, id)
	u.ctrl.CloseTree()
}
