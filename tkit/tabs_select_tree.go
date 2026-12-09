package tkit

import (
	"strings"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// TabsController coordinates active tab selection between <TTabs>, <TTab>, and <TTabPanel> via DI.
type TabsController struct {
	Active rt.Model[string]
	srt    *signals.Runtime
}

func (tc *TabsController) Select(id string) {
	tc.Active.Set(tc.srt, id)
}

// TabsToken is the hierarchical DI token linking TTab & TTabPanel to their nearest ancestor TTabs.
var TabsToken = rt.NewToken[*TabsController]("tkit.Tabs")

type tTabsState struct {
	ctrl *TabsController
}

func (u *TTabs) Init(c *rt.Ctx) {
	u.ctrl = &TabsController{
		Active: u.Active,
		srt:    c.Runtime(),
	}
	TabsToken.Provide(c, u.ctrl)
}

type tTabState struct {
	tabs *TabsController
}

func (u *TTab) Init(c *rt.Ctx) {
	u.tabs = TabsToken.Inject(c)
}

func (u *TTab) isActive() bool {
	return u.tabs.Active.Get() == u.ID.Get()
}

func (u *TTab) selectSelf() {
	if !u.Disabled.Get() {
		u.tabs.Select(u.ID.Get())
	}
}

type tTabPanelState struct {
	tabs *TabsController
}

func (u *TTabPanel) Init(c *rt.Ctx) {
	u.tabs = TabsToken.Inject(c)
}

func (u *TTabPanel) isActive() bool {
	return u.tabs.Active.Get() == u.ID.Get()
}

// SelectOption represents one selectable item in TSelect.
type SelectOption struct {
	Value    string
	Label    string
	Disabled bool
}

type tSelectState struct {
	srt          *signals.Runtime
	overlays     *headless.OverlayStack
	open         *signals.Signal[bool]
	filter       *signals.Signal[string]
	highlightIdx *signals.Signal[int]
	triggerRef   rt.Ref[rt.ControlHandle]
	popupRef     rt.Ref[rt.ControlHandle]
	popOverlay   func()
}

func (u *TSelect) Init(c *rt.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	u.open = rt.Signal(c, false)
	u.filter = rt.Signal(c, "")
	u.highlightIdx = rt.Signal(c, 0)
	c.OnDestroy(u.clearOverlay)
}

func (u *TSelect) clearOverlay() {
	if u.popOverlay != nil {
		fn := u.popOverlay
		u.popOverlay = nil
		fn()
	}
}

func (u *TSelect) setOpen(next bool) {
	if u.open.Get() == next {
		return
	}
	u.open.Set(next)
	if next {
		u.filter.Set("")
		u.popOverlay = u.overlays.Push(headless.OverlayEntry{
			Kind:           "dropdown",
			CloseOnEsc:     true,
			CloseOnOutside: true,
			OnDismiss:      func() { u.setOpen(false) },
			BoundsFn: func() (r styleRectAlias) {
				if h, ok := u.popupRef.Get(); ok {
					return h.GlobalRect()
				}
				return
			},
			TriggerBounds: func() (r styleRectAlias) {
				if h, ok := u.triggerRef.Get(); ok {
					return h.GlobalRect()
				}
				return
			},
		})
	} else {
		u.clearOverlay()
	}
}

func (u *TSelect) toggleOpen() {
	if !u.Disabled.Get() {
		u.setOpen(!u.open.Get())
	}
}

func (u *TSelect) displayLabel() string {
	cur := u.Value.Get()
	for _, opt := range u.Options.Get() {
		if opt.Value == cur {
			return opt.Label
		}
	}
	return u.Placeholder.Get()
}

func (u *TSelect) filteredOptions() []SelectOption {
	all := u.Options.Get()
	q := strings.ToLower(strings.TrimSpace(u.filter.Get()))
	if q == "" {
		return all
	}
	out := make([]SelectOption, 0, len(all))
	for _, opt := range all {
		if strings.Contains(strings.ToLower(opt.Label), q) {
			out = append(out, opt)
		}
	}
	return out
}

func (u *TSelect) choose(val string) {
	u.Value.Set(u.srt, val)
	u.setOpen(false)
}

func (u *TSelect) onKey(ev schema.KeyEvent) {
	opts := u.filteredOptions()
	switch ev.Key {
	case "ArrowDown":
		if !u.open.Get() {
			u.setOpen(true)
			return
		}
		next := headless.RovingMove(u.highlightIdx.Get(), len(opts), 1, true, func(i int) bool { return opts[i].Disabled })
		u.highlightIdx.Set(next)
	case "ArrowUp":
		if !u.open.Get() {
			u.setOpen(true)
			return
		}
		next := headless.RovingMove(u.highlightIdx.Get(), len(opts), -1, true, func(i int) bool { return opts[i].Disabled })
		u.highlightIdx.Set(next)
	case "Enter":
		if u.open.Get() {
			idx := u.highlightIdx.Get()
			if idx >= 0 && idx < len(opts) && !opts[idx].Disabled {
				u.choose(opts[idx].Value)
			}
		}
	}
}
