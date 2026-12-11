package app

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

type inspectorSectionState struct {
	accArchOpen  *signals.Signal[bool]
	accStatsOpen *signals.Signal[bool]
}

func (u *InspectorSection) Init(c *runtime.Ctx) {
	u.accArchOpen = runtime.Signal(c, true)
	u.accStatsOpen = runtime.Signal(c, true)
}
