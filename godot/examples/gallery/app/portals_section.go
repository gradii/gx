package app

import (
	"fmt"
	"strconv"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/godot/examples/gallery/components"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/signals"
)

type PodDiagnostic struct {
	Tag   string
	Title string
}

type AnimChip struct {
	ID    int
	Label string
}

type portalsChoreoSectionState struct {
	srt             *signals.Runtime
	podNodeRef      runtime.Ref[runtime.ControlHandle]
	podPortal       *portal.NodePortal
	podNote         *signals.Signal[string]
	bayBPortal      *signals.Signal[portal.Any]
	bayCPortal      *signals.Signal[portal.Any]
	diagCompactTpl  runtime.Ref[*portal.TemplatePortal[PodDiagnostic]]
	diagDetailedTpl runtime.Ref[*portal.TemplatePortal[PodDiagnostic]]
	diagMode        *signals.Signal[string]
	choreoBoxRef    runtime.Ref[runtime.ControlHandle]
	lastChoreo      *signals.Signal[string]
	morphWidth      *signals.Signal[float32]
	morphOpts       []components.SegmentOption
	animChips       *signals.Signal[[]AnimChip]
	nextChipID      int
}

func (u *PortalsChoreoSection) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.podPortal = portal.NewNodePortal(&u.podNodeRef)
	u.podNote = runtime.Signal(c, "O2 Scrubber Online")
	u.bayBPortal = runtime.Signal[portal.Any](c, nil)
	u.bayCPortal = runtime.Signal[portal.Any](c, nil)
	u.diagMode = runtime.Signal(c, "compact")
	u.lastChoreo = runtime.Signal(c, "idle")
	u.morphWidth = runtime.Signal[float32](c, 260)
	u.morphOpts = []components.SegmentOption{
		{Value: "140", Label: "140px"},
		{Value: "260", Label: "260px"},
		{Value: "380", Label: "380px"},
	}
	u.nextChipID = 3
	u.animChips = runtime.SliceSignal(c, []AnimChip{
		{ID: 1, Label: "Signal #1"},
		{ID: 2, Label: "Tween #2"},
	})
}

func (u *PortalsChoreoSection) bayButtonVariant(bay string) tkit.ButtonVariant {
	if u.PodBay.Get() == bay {
		return tkit.VariantPrimary
	}
	return tkit.VariantSecondary
}

func (u *PortalsChoreoSection) movePodToBay(bay string) {
	switch bay {
	case "B":
		u.bayCPortal.Set(nil)
		u.bayBPortal.Set(u.podPortal)
		u.PodBay.Set(u.srt, "B")
	case "C":
		u.bayBPortal.Set(nil)
		u.bayCPortal.Set(u.podPortal)
		u.PodBay.Set(u.srt, "C")
	default:
		u.bayBPortal.Set(nil)
		u.bayCPortal.Set(nil)
		u.PodBay.Set(u.srt, "A")
	}
}

func (u *PortalsChoreoSection) incrementPodTicks() {
	u.PodTicks.Set(u.srt, u.PodTicks.Get()+1)
}

func (u *PortalsChoreoSection) tplButtonVariant(mode string) tkit.ButtonVariant {
	if u.diagMode.Get() == mode {
		return tkit.VariantPrimary
	}
	return tkit.VariantGhost
}

func (u *PortalsChoreoSection) setDiagMode(mode string) {
	u.diagMode.Set(mode)
}

func (u *PortalsChoreoSection) activeDiagTemplate() portal.Any {
	switch u.diagMode.Get() {
	case "compact":
		if tpl, ok := u.diagCompactTpl.Get(); ok && tpl != nil {
			return tpl
		}
	case "detailed":
		if tpl, ok := u.diagDetailedTpl.Get(); ok && tpl != nil {
			return tpl
		}
	}
	return nil
}

func (u *PortalsChoreoSection) compactDiagCtx() PodDiagnostic {
	return PodDiagnostic{Tag: "COMPACT", Title: "Compact Pod Badge"}
}

func (u *PortalsChoreoSection) detailedDiagCtx() PodDiagnostic {
	return PodDiagnostic{Tag: "DETAIL", Title: "Detailed Diagnostic Snapshot"}
}

func (u *PortalsChoreoSection) runChoreo(kind string) {
	h, ok := u.choreoBoxRef.Get()
	if !ok || h == nil {
		return
	}
	u.lastChoreo.Set(kind)
	switch kind {
	case "pulse":
		h.Tween(anim.Pulse(1.08, 180*time.Millisecond))
	case "shake":
		h.Tween(anim.Shake(9, 240*time.Millisecond))
	case "chain":
		h.Tween(anim.Chain(
			anim.Parallel(
				anim.ScaleTo(1.06, 1.06, 110*time.Millisecond).Trans(anim.TransCubic).Ease(anim.EaseOut),
				anim.RotateTo(4, 110*time.Millisecond).Trans(anim.TransCubic).Ease(anim.EaseOut),
			),
			anim.RotateTo(-4, 110*time.Millisecond).Trans(anim.TransSine).Ease(anim.EaseInOut),
			anim.Parallel(
				anim.ScaleTo(1.0, 1.0, 130*time.Millisecond).Trans(anim.TransBack).Ease(anim.EaseOut),
				anim.RotateTo(0, 130*time.Millisecond).Trans(anim.TransBack).Ease(anim.EaseOut),
			),
		))
	}
}

func (u *PortalsChoreoSection) activeMorphKey() string {
	return strconv.Itoa(int(u.morphWidth.Get() + 0.5))
}

func (u *PortalsChoreoSection) morphWidthModel() runtime.Model[string] {
	return runtime.Controlled(runtime.Fn(u.activeMorphKey), u.onMorphPick)
}

func (u *PortalsChoreoSection) onMorphPick(val string) {
	if parsed, err := strconv.ParseFloat(val, 32); err == nil {
		u.morphWidth.Set(float32(parsed))
	}
}

func (u *PortalsChoreoSection) spawnAnimChip() {
	id := u.nextChipID
	u.nextChipID++
	cur := u.animChips.Get()
	next := make([]AnimChip, len(cur)+1)
	copy(next, cur)
	next[len(cur)] = AnimChip{ID: id, Label: fmt.Sprintf("Chip #%d", id)}
	u.animChips.Set(next)
}

func (u *PortalsChoreoSection) removeAnimChip(id int) {
	cur := u.animChips.Get()
	next := make([]AnimChip, 0, len(cur))
	for _, ch := range cur {
		if ch.ID != id {
			next = append(next, ch)
		}
	}
	u.animChips.Set(next)
}

func (u *PortalsChoreoSection) clearAnimChips() {
	u.animChips.Set(nil)
}
