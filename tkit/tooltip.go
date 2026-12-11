package tkit

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

type tTooltipState struct {
	srt        *signals.Runtime
	baseAnchor headless.AnchorConfig
	hovered    *signals.Signal[bool]
	triggerRef runtime.Ref[runtime.ControlHandle]
	popupRef   runtime.Ref[runtime.ControlHandle]
}

func (u *TTooltip) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	if cfg, ok := headless.AnchorConfigToken.TryInject(c); ok {
		u.baseAnchor = cfg
	} else {
		u.baseAnchor = headless.DefaultAnchorConfig(headless.BottomStart)
	}
	u.hovered = runtime.Signal(c, false)
}

func (u *TTooltip) setHovered(v bool) {
	u.hovered.Set(v)
	u.Open.Set(u.srt, v)
}

func (u *TTooltip) shouldShow() bool {
	return (u.Open.Get() || u.hovered.Get()) && (u.Content != nil || u.Text.Get() != "")
}

func (u *TTooltip) anchorCfg() headless.AnchorConfig {
	return resolveAnchorConfig(u.srt, u.baseAnchor, u.Placement, u.Gap)
}
