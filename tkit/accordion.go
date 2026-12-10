package tkit

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

type tAccordionState struct {
	srt *signals.Runtime
}

func (u *TAccordion) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
}

func (u *TAccordion) headerText() string {
	arrow := "▸ "
	if u.Open.Get() {
		arrow = "▾ "
	}
	return arrow + u.Title.Get()
}

func (u *TAccordion) toggle() {
	u.Open.Set(u.srt, !u.Open.Get())
}
