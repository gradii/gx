package tkit

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

// TabsController coordinates active tab selection between <TTabs>, <TTab>, and <TTabPanel> via DI.
type TabsController struct {
	Active runtime.Model[string]
	srt    *signals.Runtime
}

func (tc *TabsController) Select(id string) {
	tc.Active.Set(tc.srt, id)
}

// TabsToken is the hierarchical DI token linking TTab & TTabPanel to their nearest ancestor TTabs.
var TabsToken = runtime.NewToken[*TabsController]("tkit.Tabs")

type tTabsState struct {
	ctrl *TabsController
}

func (u *TTabs) Init(c *runtime.Ctx) {
	u.ctrl = &TabsController{
		Active: u.Active,
		srt:    c.Runtime(),
	}
	TabsToken.Provide(c, u.ctrl)
}

type tTabState struct {
	tabs *TabsController
}

func (u *TTab) Init(c *runtime.Ctx) {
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

func (u *TTabPanel) Init(c *runtime.Ctx) {
	u.tabs = TabsToken.Inject(c)
}

func (u *TTabPanel) isActive() bool {
	return u.tabs.Active.Get() == u.ID.Get()
}
