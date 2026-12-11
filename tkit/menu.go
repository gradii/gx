package tkit

import (
	"fmt"
	"strings"
	"time"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

const typeaheadResetWindow = 500 * time.Millisecond

// MenuItem describes one command or separator in TMenu.
type MenuItem struct {
	ID        string
	Label     string
	Shortcut  string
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
	Key          string
	Index        int
	Item         MenuItem
	ShortcutText string
}

type typeaheadTracker struct {
	buf string
	at  time.Time
}

func (tt *typeaheadTracker) match(ev schema.KeyEvent, current, count int, labelOf func(int) string, isDisabled func(int) bool) (int, bool) {
	ch := extractTypeaheadChar(ev)
	if ch == "" || count <= 0 {
		return current, false
	}
	now := time.Now()
	if tt.buf == "" || now.Sub(tt.at) > typeaheadResetWindow {
		tt.buf = ch
	} else {
		tt.buf += ch
	}
	tt.at = now

	query := tt.buf
	startFrom := current - 1
	// Pressing the same letter repeatedly (e.g. "e", "e") cycles across matching items.
	if len(query) > 1 && allSameASCII(query) {
		query = ch
		startFrom = current
	}
	matched := headless.TypeaheadMatch(startFrom, count, query, labelOf, isDisabled)
	if len(tt.buf) > 1 && matched == startFrom {
		// Fallback to single-char match starting after current if rolling prefix had no match.
		tt.buf = ch
		matched = headless.TypeaheadMatch(current, count, ch, labelOf, isDisabled)
	}
	if matched < 0 || matched >= count || (isDisabled != nil && isDisabled(matched)) {
		return current, false
	}
	if !strings.HasPrefix(strings.ToLower(labelOf(matched)), strings.ToLower(query)) {
		return current, false
	}
	return matched, true
}

func (tt *typeaheadTracker) reset() {
	tt.buf = ""
}

func extractTypeaheadChar(ev schema.KeyEvent) string {
	if ev.HasCommandMod() {
		return ""
	}
	if ev.Text != "" && ev.Text != " " {
		return ev.Text
	}
	if len(ev.Key) == 1 && ev.Key != " " {
		return ev.Key
	}
	return ""
}

func allSameASCII(s string) bool {
	for i := 1; i < len(s); i++ {
		if !strings.EqualFold(s[:1], s[i:i+1]) {
			return false
		}
	}
	return true
}

func rovingStepClamp(current, count, delta, steps int, isDisabled func(int) bool) int {
	idx := current
	for i := 0; i < steps; i++ {
		next := headless.RovingMove(idx, count, delta, false, isDisabled)
		if next == idx {
			break
		}
		idx = next
	}
	return idx
}

func formatMenuShortcut(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if chord, err := schema.ParseShortcut(trimmed); err == nil {
		return chord.FormatDisplay()
	}
	return trimmed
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
	typeahead     typeaheadTracker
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
			u.closeMenu()
			if u.parentMenu != nil && u.parentMenu.CloseTree != nil {
				u.parentMenu.CloseTree()
			}
		},
	}
	MenuToken.Provide(c, u.ctrl)

	u.activeIdx = runtime.Signal(c, -1)
	u.itemRefs = make(map[string]*runtime.Ref[runtime.ControlHandle], 8)
	c.OnDestroy(u.clearOverlay)
}

func (u *TMenu) closeMenu() {
	u.clearOverlay()
	u.Open.Set(u.srt, false)
}

func (u *TMenu) entries() []menuEntry {
	items := u.Items.Get()
	if len(items) == 0 {
		return nil
	}
	out := make([]menuEntry, len(items))
	for i, it := range items {
		out[i] = menuEntry{
			Key:          menuItemKey(it, i),
			Index:        i,
			Item:         it,
			ShortcutText: formatMenuShortcut(it.Shortcut),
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
	return resolveAnchorConfig(u.srt, u.baseAnchor, u.Placement, u.Gap)
}

func (u *TMenu) onPopupMount() {
	u.typeahead.reset()
	if u.popOverlay == nil {
		var (
			host    runtime.Host
			menuID  runtime.NodeID
			restore runtime.Focusable
		)
		if h, ok := u.menuRef.Get(); ok && h != nil {
			host = h.Host()
			menuID = h.NodeID()
		}
		if host != nil {
			if sq, ok := host.(hostSubtreeCheck); ok {
				if fid := sq.FocusedID(); fid != 0 && (menuID == 0 || !sq.ContainsNode(menuID, fid)) {
					restore = runtime.NewControlHandle(host, fid)
				}
			}
		}
		if restore == nil {
			if th, ok := u.anchorTrigger().Get(); ok && th != nil && th.NodeID() != 0 {
				restore = th
			}
		}
		u.popOverlay = u.overlays.Push(headless.OverlayEntry{
			Kind:           "dropdown",
			ContainerID:    menuID,
			CloseOnEsc:     true,
			CloseOnOutside: true,
			CloseOnTab:     true,
			OnDismiss:      u.closeMenu,
			RestoreFocus:   restore,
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
	u.typeahead.reset()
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
		ev.Consume()
		if !u.Open.Get() {
			u.Open.Set(u.srt, true)
			return
		}
		next := headless.RovingMove(cur, len(items), 1, true, isDisabled)
		u.focusItemAt(items, next)
	case "ArrowUp":
		ev.Consume()
		if !u.Open.Get() {
			u.Open.Set(u.srt, true)
			return
		}
		prev := headless.RovingMove(cur, len(items), -1, true, isDisabled)
		u.focusItemAt(items, prev)
	case "PageDown":
		if u.Open.Get() {
			ev.Consume()
			next := rovingStepClamp(cur, len(items), 1, 5, isDisabled)
			u.focusItemAt(items, next)
		}
	case "PageUp":
		if u.Open.Get() {
			ev.Consume()
			prev := rovingStepClamp(cur, len(items), -1, 5, isDisabled)
			u.focusItemAt(items, prev)
		}
	case "Home":
		if u.Open.Get() {
			ev.Consume()
			first := headless.RovingFirst(len(items), isDisabled)
			u.focusItemAt(items, first)
		}
	case "End":
		if u.Open.Get() {
			ev.Consume()
			last := headless.RovingLast(len(items), isDisabled)
			u.focusItemAt(items, last)
		}
	case "Enter", "Space":
		if !u.Open.Get() {
			ev.Consume()
			u.Open.Set(u.srt, true)
			return
		}
		if cur >= 0 && cur < len(items) && !isDisabled(cur) {
			ev.Consume()
			u.pick(items[cur].ID)
		}
	case "Escape":
		if u.Open.Get() {
			ev.Consume()
			if u.overlays != nil && u.overlays.HandleEscape() {
				return
			}
			u.closeMenu()
		}
	default:
		if u.Open.Get() {
			labelOf := func(i int) string { return items[i].Label }
			if matched, ok := u.typeahead.match(ev, cur, len(items), labelOf, isDisabled); ok {
				ev.Consume()
				u.focusItemAt(items, matched)
			}
		}
	}
}

func (u *TMenu) pick(id string) {
	u.Select.Emit(u.srt, id)
	u.ctrl.CloseTree()
}
