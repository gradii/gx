package tkit

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

type tPopoverState struct {
	srt           *signals.Runtime
	overlays      *headless.OverlayStack
	baseAnchor    headless.AnchorConfig
	rootRef       runtime.Ref[runtime.ControlHandle]
	triggerRef    runtime.Ref[runtime.ControlHandle]
	effTriggerRef runtime.Ref[runtime.ControlHandle]
	popupRef      runtime.Ref[runtime.ControlHandle]
	popOverlay    func()
}

func (u *TPopover) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	headless.OverlayRefToken.Provide(c, headless.NewDeclarativeOverlayRef(func() {
		u.Open.Set(u.srt, false)
	}, u.Open.Get))
	if cfg, ok := headless.AnchorConfigToken.TryInject(c); ok {
		u.baseAnchor = cfg
	} else {
		u.baseAnchor = headless.DefaultAnchorConfig(headless.BottomStart)
	}
	c.OnDestroy(u.clearOverlay)
}

func (u *TPopover) anchorTrigger() *runtime.Ref[runtime.ControlHandle] {
	return bindEffectiveTriggerRef(&u.effTriggerRef, &u.triggerRef, &u.rootRef)
}

func (u *TPopover) anchorCfg() headless.AnchorConfig {
	return resolveAnchorConfig(u.baseAnchor, u.Placement, u.Gap)
}

func (u *TPopover) onPopupMount() {
	if u.popOverlay != nil {
		return
	}
	u.popOverlay = u.overlays.Push(headless.OverlayEntry{
		Kind:           "popover",
		CloseOnEsc:     true,
		CloseOnOutside: true,
		OnDismiss:      func() { u.Open.Set(u.srt, false) },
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

func (u *TPopover) clearOverlay() {
	if u.popOverlay != nil {
		fn := u.popOverlay
		u.popOverlay = nil
		fn()
	}
}

// --- Shared Zero-Node Popup Anchor Lifecycle Helper ---

func resolveAnchorConfig(base headless.AnchorConfig, placement runtime.In[headless.Placement], gap runtime.In[float32]) headless.AnchorConfig {
	cfg := base
	if placement.IsSet() {
		cfg.Placement = placement.Get()
	}
	if gap.IsSet() {
		cfg.Gap = gap.Get()
	}
	return cfg
}

type effectiveTriggerHandle struct {
	primary  *runtime.Ref[runtime.ControlHandle]
	fallback *runtime.Ref[runtime.ControlHandle]
}

func (e effectiveTriggerHandle) active() (runtime.ControlHandle, bool) {
	if e.primary != nil {
		if h, ok := e.primary.Get(); ok {
			return h, true
		}
	}
	if e.fallback != nil {
		if h, ok := e.fallback.Get(); ok {
			return h, true
		}
	}
	return nil, false
}

func (e effectiveTriggerHandle) NodeID() runtime.NodeID {
	if h, ok := e.active(); ok {
		return h.NodeID()
	}
	return 0
}

func (e effectiveTriggerHandle) Host() runtime.Host {
	if h, ok := e.active(); ok {
		return h.Host()
	}
	return nil
}

func (e effectiveTriggerHandle) Focus() {
	if h, ok := e.active(); ok {
		h.Focus()
	}
}

func (e effectiveTriggerHandle) ReleaseFocus() {
	if h, ok := e.active(); ok {
		h.ReleaseFocus()
	}
}

func (e effectiveTriggerHandle) HasFocus() bool {
	if h, ok := e.active(); ok {
		return h.HasFocus()
	}
	return false
}

func (e effectiveTriggerHandle) ScrollTo(x, y int) {
	if h, ok := e.active(); ok {
		h.ScrollTo(x, y)
	}
}

func (e effectiveTriggerHandle) ScrollOffset() (int, int) {
	if h, ok := e.active(); ok {
		return h.ScrollOffset()
	}
	return 0, 0
}

func (e effectiveTriggerHandle) GlobalRect() style.Rect {
	if e.primary != nil {
		if p, ok := e.primary.Get(); ok {
			pr := p.GlobalRect()
			if pr.Pos.X != 0 || pr.Pos.Y != 0 {
				return pr
			}
			if e.fallback != nil {
				if f, ok2 := e.fallback.Get(); ok2 {
					fr := f.GlobalRect()
					if fr.Pos.X != 0 || fr.Pos.Y != 0 {
						return fr
					}
				}
			}
			return pr
		}
	}
	if e.fallback != nil {
		if f, ok := e.fallback.Get(); ok {
			return f.GlobalRect()
		}
	}
	return style.Rect{}
}

func (e effectiveTriggerHandle) CombinedMinSize() style.Vec2 {
	if h, ok := e.active(); ok {
		return h.CombinedMinSize()
	}
	return style.Vec2{}
}

func (e effectiveTriggerHandle) SetGlobalPosition(pos style.Vec2) {
	if h, ok := e.active(); ok {
		h.SetGlobalPosition(pos)
	}
}

func (e effectiveTriggerHandle) Tween(tw anim.Tween, onDone ...func()) func() {
	if h, ok := e.active(); ok {
		return h.Tween(tw, onDone...)
	}
	if len(onDone) > 0 && onDone[0] != nil {
		onDone[0]()
	}
	return func() {}
}

func bindEffectiveTriggerRef(dst, primary, fallback *runtime.Ref[runtime.ControlHandle]) *runtime.Ref[runtime.ControlHandle] {
	dst.Set(effectiveTriggerHandle{primary: primary, fallback: fallback})
	return dst
}

// popupAnchor mounts zero host nodes inside a portaled popup <Panel ref={...}> AFTER
// the popup ref and all child controls are bound, synchronously executing
// headless.BindPopupAnchor (4-edge auto-flip + EvResized dynamic re-anchor) so
// floating overlays never flash or linger at (0,0).
type popupAnchor struct {
	Popup     *runtime.Ref[runtime.ControlHandle]
	Trigger   *runtime.Ref[runtime.ControlHandle]
	Cfg       headless.AnchorConfig
	OnMount   func()
	OnUnmount func()
}

func (a popupAnchor) Mount(m *runtime.Assembler) {
	detach := headless.BindPopupAnchorInTree(m, a.Popup, a.Trigger, a.Cfg)
	if detach != nil {
		m.OnDestroy(detach)
	}
	if a.OnUnmount != nil {
		m.OnDestroy(a.OnUnmount)
	}
	if a.OnMount != nil {
		a.OnMount()
	}
}
