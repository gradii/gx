package tkit

import (
	"strings"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// SelectOption represents one selectable item in TSelect.
type SelectOption struct {
	Value    string
	Label    string
	Disabled bool
}

type tSelectState struct {
	srt              *signals.Runtime
	overlays         *headless.OverlayStack
	baseAnchor       headless.AnchorConfig
	parentFocusScope *ui.FocusScope
	filter           *signals.Signal[string]
	highlightIdx     *signals.Signal[int]
	rootRef          runtime.Ref[runtime.ControlHandle]
	triggerRef       runtime.Ref[runtime.ControlHandle]
	effTriggerRef    runtime.Ref[runtime.ControlHandle]
	popupRef         runtime.Ref[runtime.ControlHandle]
	popOverlay       func()
}

func (u *TSelect) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	if cfg, ok := headless.AnchorConfigToken.TryInject(c); ok {
		u.baseAnchor = cfg
	} else {
		u.baseAnchor = headless.DefaultAnchorConfig(headless.BottomStart)
	}
	u.parentFocusScope, _ = ui.FocusScopeToken.TryInject(c)
	// Isolate transient dropdown popup controls from polluting an enclosing modal dialog's Tab ring.
	ui.FocusScopeToken.Provide(c, nil)

	u.filter = runtime.Signal(c, "")
	u.highlightIdx = runtime.Signal(c, 0)
	c.OnDestroy(u.clearOverlay)
}

func (u *TSelect) bindTriggerRef(m *runtime.Assembler) *runtime.Ref[runtime.ControlHandle] {
	if u.parentFocusScope != nil {
		owner := m.CurrentBlock()
		var probe runtime.BlockHead
		ctx, fin := m.InitAOTBlock(&probe, runtime.CompMeta{Kind: "FocusTrack"}, nil)
		u.parentFocusScope.AddRef(ctx, owner, &u.triggerRef, u.Disabled, runtime.In[bool]{})
		fin()
	}
	return &u.triggerRef
}

func (u *TSelect) anchorTrigger() *runtime.Ref[runtime.ControlHandle] {
	return bindEffectiveTriggerRef(&u.effTriggerRef, &u.triggerRef, &u.rootRef)
}

func (u *TSelect) anchorCfg() headless.AnchorConfig {
	return resolveAnchorConfig(u.baseAnchor, u.Placement, u.Gap)
}

func (u *TSelect) onPopupMount() {
	if u.popOverlay != nil {
		return
	}
	opts := u.filteredOptions()
	first := headless.RovingFirst(len(opts), func(i int) bool { return opts[i].Disabled })
	if first >= 0 {
		u.highlightIdx.Set(first)
	}
	u.popOverlay = u.overlays.Push(headless.OverlayEntry{
		Kind:           "dropdown",
		CloseOnEsc:     true,
		CloseOnOutside: true,
		OnDismiss:      func() { u.setOpen(false) },
		BoundsFn: func() style.Rect {
			if h, ok := u.popupRef.Get(); ok {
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

func (u *TSelect) clearOverlay() {
	if u.popOverlay != nil {
		fn := u.popOverlay
		u.popOverlay = nil
		fn()
	}
}

func (u *TSelect) setOpen(next bool) {
	if u.Open.Get() == next {
		return
	}
	if next {
		u.filter.Set("")
	} else {
		u.clearOverlay()
	}
	u.Open.Set(u.srt, next)
}

func (u *TSelect) toggleOpen() {
	if !u.Disabled.Get() {
		u.setOpen(!u.Open.Get())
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
	isDisabled := func(i int) bool { return opts[i].Disabled }
	switch ev.Key {
	case "ArrowDown":
		if !u.Open.Get() {
			u.setOpen(true)
			return
		}
		next := headless.RovingMove(u.highlightIdx.Get(), len(opts), 1, true, isDisabled)
		u.highlightIdx.Set(next)
	case "ArrowUp":
		if !u.Open.Get() {
			u.setOpen(true)
			return
		}
		next := headless.RovingMove(u.highlightIdx.Get(), len(opts), -1, true, isDisabled)
		u.highlightIdx.Set(next)
	case "Home":
		if u.Open.Get() {
			if first := headless.RovingFirst(len(opts), isDisabled); first >= 0 {
				u.highlightIdx.Set(first)
			}
		}
	case "End":
		if u.Open.Get() {
			if last := headless.RovingLast(len(opts), isDisabled); last >= 0 {
				u.highlightIdx.Set(last)
			}
		}
	case "Enter":
		if u.Open.Get() {
			idx := u.highlightIdx.Get()
			if idx >= 0 && idx < len(opts) && !opts[idx].Disabled {
				u.choose(opts[idx].Value)
			}
		}
	case "Escape":
		if u.Open.Get() {
			u.setOpen(false)
		}
	}
}
