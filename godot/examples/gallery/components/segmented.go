// Package components provides reusable domain-agnostic UI components composed by the
// Godot 4.8 Component Gallery (KPI StatCard, StatusPill, SegmentedControl, CommandPalette).
package components

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

// SegmentOption defines one selectable option in SegmentedControl.
type SegmentOption struct {
	Value string
	Label string
}

type segmentedControlState struct {
	srt *signals.Runtime
}

func (u *SegmentedControl) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
}

func (u *SegmentedControl) pick(val string) {
	u.Value.Set(u.srt, val)
	u.Change.Emit(u.srt, val)
}
