package app

import (
	"strconv"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/godot/examples/gallery/components"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/signals"
)

type controlsSectionState struct {
	srt           *signals.Runtime
	toasts        *tkit.ToastService
	lockButtons   *signals.Signal[bool]
	menuOpen      *signals.Signal[bool]
	popoverOpen   *signals.Signal[bool]
	pulseCardRef  runtime.Ref[runtime.ControlHandle]
	volPresetOpts []components.SegmentOption
	quickActions  []tkit.MenuItem
}

func (u *ControlsSection) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.toasts = tkit.ToastToken.Inject(c)
	u.lockButtons = runtime.Signal(c, false)
	u.menuOpen = runtime.Signal(c, false)
	u.popoverOpen = runtime.Signal(c, false)

	u.volPresetOpts = []components.SegmentOption{
		{Value: "0", Label: "0%"},
		{Value: "50", Label: "50%"},
		{Value: "75", Label: "75%"},
		{Value: "100", Label: "100%"},
	}
	u.quickActions = []tkit.MenuItem{
		{ID: "snapshot", Label: "Capture Frame Snapshot", Shortcut: "CmdOrCtrl+Shift+S"},
		{ID: "confirm", Label: "Confirm via OpenOverlay", Shortcut: "CmdOrCtrl+K"},
		{ID: "alert", Label: "Critical Alert Dialog"},
		{Separator: true},
		{ID: "reset", Label: "Reset Form Defaults", Shortcut: "CmdOrCtrl+R"},
	}
}

func (u *ControlsSection) topPlacement() headless.Placement { return headless.TopCenter }

func (u *ControlsSection) projectNameError() string {
	if len(u.ProjectName.Get()) == 0 {
		return "Project name cannot be empty"
	}
	return ""
}

func (u *ControlsSection) activeVolPresetKey() string {
	switch int(u.Volume.Get() + 0.5) {
	case 0:
		return "0"
	case 50:
		return "50"
	case 75:
		return "75"
	case 100:
		return "100"
	default:
		return ""
	}
}

func (u *ControlsSection) volPresetModel() runtime.Model[string] {
	return runtime.Controlled(runtime.Fn(u.activeVolPresetKey), u.onVolumePresetPick)
}

func (u *ControlsSection) onVolumePresetPick(val string) {
	if parsed, err := strconv.ParseFloat(val, 64); err == nil {
		u.Volume.Set(u.srt, parsed)
	}
}

func (u *ControlsSection) onVariantClick(name string) {
	u.toasts.Info("Clicked " + name + " button variant")
}

func (u *ControlsSection) pulseCard() {
	h, ok := u.pulseCardRef.Get()
	if !ok || h == nil {
		return
	}
	if len(u.ProjectName.Get()) == 0 {
		h.Tween(anim.Shake(6, 220*time.Millisecond))
		return
	}
	h.Tween(anim.Pulse(1.03, 160*time.Millisecond))
}

func (u *ControlsSection) toggleMenu()    { u.menuOpen.Set(!u.menuOpen.Get()) }
func (u *ControlsSection) togglePopover() { u.popoverOpen.Set(!u.popoverOpen.Get()) }

func (u *ControlsSection) onQuickAction(id string) {
	switch id {
	case "confirm":
		u.OpenConfirm.Emit(u.srt)
		return
	case "alert":
		u.OpenAlert.Emit(u.srt)
		return
	case "reset":
		u.lockButtons.Set(false)
		u.ResetDefaults.Emit(u.srt)
		return
	}
	u.toasts.Info("Executed action: " + id)
}
