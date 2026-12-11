package tkit

import (
	"strings"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// SelectOption represents one selectable item in TSelect.
type SelectOption struct {
	Value    string
	Label    string
	Disabled bool
}

type tSelectState struct {
	srt           *signals.Runtime
	overlays      *headless.OverlayStack
	baseAnchor    headless.AnchorConfig
	filter        *signals.Signal[string]
	highlightIdx  *signals.Signal[int]
	rootRef       runtime.Ref[runtime.ControlHandle]
	triggerRef    runtime.Ref[runtime.ControlHandle]
	effTriggerRef runtime.Ref[runtime.ControlHandle]
	popupRef      runtime.Ref[runtime.ControlHandle]
	filterRef     runtime.Ref[runtime.ControlHandle]
	popOverlay    func()
	typeahead     typeaheadTracker
}

func (u *TSelect) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	if cfg, ok := headless.AnchorConfigToken.TryInject(c); ok {
		u.baseAnchor = cfg
	} else {
		u.baseAnchor = headless.DefaultAnchorConfig(headless.BottomStart)
	}

	u.filter = runtime.Signal(c, "")
	u.highlightIdx = runtime.Signal(c, 0)
	c.OnDestroy(u.clearOverlay)
}

func (u *TSelect) anchorTrigger() *runtime.Ref[runtime.ControlHandle] {
	return bindEffectiveTriggerRef(&u.effTriggerRef, &u.triggerRef, &u.rootRef)
}

func (u *TSelect) anchorCfg() headless.AnchorConfig {
	return resolveAnchorConfig(u.srt, u.baseAnchor, u.Placement, u.Gap)
}

func (u *TSelect) onPopupMount() {
	u.typeahead.reset()
	if u.popOverlay != nil {
		return
	}
	opts := u.filteredOptions()
	curVal := u.Value.Get()
	selIdx := -1
	for i, opt := range opts {
		if opt.Value == curVal && !opt.Disabled {
			selIdx = i
			break
		}
	}
	if selIdx >= 0 {
		u.highlightIdx.Set(selIdx)
	} else {
		first := headless.RovingFirst(len(opts), func(i int) bool { return opts[i].Disabled })
		if first >= 0 {
			u.highlightIdx.Set(first)
		}
	}
	var popupID runtime.NodeID
	if h, ok := u.popupRef.Get(); ok && h != nil {
		popupID = h.NodeID()
	}
	var restore runtime.Focusable
	if th, ok := u.triggerRef.Get(); ok && th != nil {
		restore = th
	}
	u.popOverlay = u.overlays.Push(headless.OverlayEntry{
		Kind:           "dropdown",
		ContainerID:    popupID,
		CloseOnEsc:     true,
		CloseOnOutside: true,
		CloseOnTab:     true,
		OnDismiss:      func() { u.setOpen(false) },
		RestoreFocus:   restore,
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
	// Align with Angular CDK / Spartan BrnSelect:
	// Searchable mode auto-focuses the filter LineEdit; non-searchable mode keeps focus on triggerRef.
	if u.Searchable.Get() {
		if fh, ok := u.filterRef.Get(); ok && fh != nil {
			fh.Focus()
		}
	} else if th, ok := u.triggerRef.Get(); ok && th != nil && !th.HasFocus() {
		th.Focus()
	}
}

func (u *TSelect) clearOverlay() {
	u.typeahead.reset()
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
	u.typeahead.reset()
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

func (u *TSelect) currentValueIndex(opts []SelectOption) int {
	cur := u.Value.Get()
	for i, opt := range opts {
		if opt.Value == cur {
			return i
		}
	}
	return -1
}

func (u *TSelect) onKey(ev schema.KeyEvent) {
	if u.Disabled.Get() {
		return
	}
	opts := u.filteredOptions()
	isDisabled := func(i int) bool { return i < 0 || i >= len(opts) || opts[i].Disabled }
	switch ev.Key {
	case "ArrowDown":
		ev.Consume()
		if !u.Open.Get() {
			u.setOpen(true)
			return
		}
		next := headless.RovingMove(u.highlightIdx.Get(), len(opts), 1, true, isDisabled)
		u.highlightIdx.Set(next)
	case "ArrowUp":
		ev.Consume()
		if !u.Open.Get() {
			u.setOpen(true)
			return
		}
		next := headless.RovingMove(u.highlightIdx.Get(), len(opts), -1, true, isDisabled)
		u.highlightIdx.Set(next)
	case "PageDown":
		if u.Open.Get() {
			ev.Consume()
			next := rovingStepClamp(u.highlightIdx.Get(), len(opts), 1, 5, isDisabled)
			u.highlightIdx.Set(next)
		}
	case "PageUp":
		if u.Open.Get() {
			ev.Consume()
			next := rovingStepClamp(u.highlightIdx.Get(), len(opts), -1, 5, isDisabled)
			u.highlightIdx.Set(next)
		}
	case "Home":
		if u.Open.Get() && !u.Searchable.Get() {
			ev.Consume()
			if first := headless.RovingFirst(len(opts), isDisabled); first >= 0 {
				u.highlightIdx.Set(first)
			}
		}
	case "End":
		if u.Open.Get() && !u.Searchable.Get() {
			ev.Consume()
			if last := headless.RovingLast(len(opts), isDisabled); last >= 0 {
				u.highlightIdx.Set(last)
			}
		}
	case "Enter":
		if u.Open.Get() {
			ev.Consume()
			idx := u.highlightIdx.Get()
			if idx >= 0 && idx < len(opts) && !opts[idx].Disabled {
				u.choose(opts[idx].Value)
			}
		}
	case "Space":
		if !u.Open.Get() {
			ev.Consume()
			u.setOpen(true)
			return
		}
		if !u.Searchable.Get() {
			ev.Consume()
			idx := u.highlightIdx.Get()
			if idx >= 0 && idx < len(opts) && !opts[idx].Disabled {
				u.choose(opts[idx].Value)
			}
		}
	case "Escape":
		if u.Open.Get() {
			ev.Consume()
			if u.overlays != nil && u.overlays.HandleEscape() {
				return
			}
			u.setOpen(false)
		}
	default:
		if u.Searchable.Get() && u.Open.Get() {
			return
		}
		labelOf := func(i int) string { return opts[i].Label }
		baseIdx := u.highlightIdx.Get()
		if !u.Open.Get() {
			baseIdx = u.currentValueIndex(opts)
		}
		if matched, ok := u.typeahead.match(ev, baseIdx, len(opts), labelOf, isDisabled); ok {
			ev.Consume()
			if u.Open.Get() {
				u.highlightIdx.Set(matched)
			} else {
				u.Value.Set(u.srt, opts[matched].Value)
			}
		}
	}
}
