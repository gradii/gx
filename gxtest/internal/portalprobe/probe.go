package portalprobe

import (
	"strconv"

	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

var SnackFlavorToken = runtime.NewToken[string]("PortalProbe.SnackFlavor")

type SnackCtx struct {
	Status string
}

type RowItem struct {
	ID   string
	Name string
}

type pizzaCardState struct {
	injectedFlavor string
}

func (p *PizzaCard) Init(c *runtime.Ctx) {
	p.injectedFlavor = SnackFlavorToken.InjectOr(c, "Plain")
}

type WorkbenchHandle struct {
	Comp         *PortalWorkbench
	Selected     *signals.Signal[portal.Any]
	BadgeCount   *signals.Signal[int]
	AttachedRefs []portal.AttachedRef
	RowPortals   map[string]*portal.TemplatePortal[SnackCtx]
}

type portalWorkbenchState struct {
	Hook         *WorkbenchHandle
	Selected     *signals.Signal[portal.Any]
	BadgeCount   *signals.Signal[int]
	CakePortal   *portal.TemplatePortal[struct{}]
	SnackPortal  *portal.TemplatePortal[SnackCtx]
	MainOutlet   *portal.InlineOutlet
	AltOutletRef runtime.Ref[*portal.InlineOutlet]
	BadgeRef     runtime.Ref[runtime.ControlHandle]
}

func (u *PortalWorkbench) Init(c *runtime.Ctx) {
	SnackFlavorToken.Provide(c, "OriginChoc")
	u.Selected = c.Runtime().NewSignal[portal.Any](nil)
	u.BadgeCount = c.Runtime().NewSignal(1)
	if u.Hook != nil {
		u.Hook.Comp = u
		u.Hook.Selected = u.Selected
		u.Hook.BadgeCount = u.BadgeCount
		if u.Hook.RowPortals == nil {
			u.Hook.RowPortals = make(map[string]*portal.TemplatePortal[SnackCtx])
		}
	}
}

func (u *PortalWorkbench) onAttached(ref portal.AttachedRef) {
	if u.Hook != nil {
		u.Hook.AttachedRefs = append(u.Hook.AttachedRefs, ref)
	}
}

func (u *PortalWorkbench) badgeText() string {
	if u.BadgeCount == nil {
		return "0"
	}
	return strconv.Itoa(u.BadgeCount.Get())
}

func (u *PortalWorkbench) incBadge() {
	if u.BadgeCount != nil {
		u.BadgeCount.Set(u.BadgeCount.Get() + 1)
	}
}

func (u *PortalWorkbench) bindRowPortal(id string) func(*portal.TemplatePortal[SnackCtx]) {
	return func(tp *portal.TemplatePortal[SnackCtx]) {
		if u.Hook != nil {
			if u.Hook.RowPortals == nil {
				u.Hook.RowPortals = make(map[string]*portal.TemplatePortal[SnackCtx])
			}
			u.Hook.RowPortals[id] = tp
		}
	}
}
