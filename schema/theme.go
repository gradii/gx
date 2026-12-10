// Package schema defines the canonical 1:1 Godot 4 native widget, property,
// two-way model, and event descriptors built atop gx/runtime's open registry.
package schema

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// ThemeToken is the standard hierarchical DI token holding a reactive design-token
// signal (defaulting to DarkTokens when no root Env overrides it).
var ThemeToken = runtime.NewTokenWithDefault[runtime.Getter[style.Tokens]]("gx.Theme", func() runtime.Getter[style.Tokens] {
	return runtime.V(style.DarkTokens())
})

// NewThemeSignal creates a writable root *signals.Signal[style.Tokens] for hot-swapping themes.
func NewThemeSignal(srt *signals.Runtime, initial style.Tokens) *signals.Signal[style.Tokens] {
	return srt.NewSignal(initial, signals.SignalOptions[style.Tokens]{DebugName: "gx.ThemeSignal"})
}
