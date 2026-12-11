package ui

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
)

var tviewShortcut = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "Shortcut"}

// ShortcutOption aliases headless.ShortcutOption for declarative ui.Shortcut callers.
type ShortcutOption = headless.ShortcutOption

var (
	// WithAllowInInput permits a shortcut to fire while focus is inside a text-entry control.
	WithAllowInInput = headless.WithAllowInInput
	// WithAllowRepeat permits a shortcut to fire on OS key auto-repeat events.
	WithAllowRepeat = headless.WithAllowRepeat
	// WithGlobalShortcut permits a shortcut to fire even when a modal dialog is open above it.
	WithGlobalShortcut = headless.WithGlobalShortcut
)

type shortcutView struct {
	chord string
	fn    func()
	opts  []headless.ShortcutOption
}

func (s shortcutView) Mount(m *runtime.Assembler) {
	m.MountDynamic(&tviewShortcut, runtime.Mods{}, nil, func(c *runtime.Ctx) runtime.View {
		headless.BindShortcut(c, s.chord, s.fn, s.opts...)
		return nil
	})
}

// Shortcut returns a zero-node declarative View that registers a component-scoped keyboard
// shortcut ("CmdOrCtrl+K", "Ctrl+S", "F5", "/", etc.) for the lifetime of its enclosing slot.
// Automatically suspends inside hidden containers/tabs, isolates under active modals, and
// unregisters when unmounted.
func Shortcut(chord string, fn func(), opts ...headless.ShortcutOption) runtime.View {
	return shortcutView{chord: chord, fn: fn, opts: opts}
}
