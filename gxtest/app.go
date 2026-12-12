package gxtest

import (
	"time"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// AppOptions aliases HostOptions for callers constructing a headless test App with custom options.
type AppOptions = HostOptions

// MountOptions aliases HostOptions (1:1 with godot.MountOptions.ExtraPortalLayers).
type MountOptions = HostOptions

// App bundles a mounted *runtime.RootRef, *signals.Runtime, *Host, *headless.OverlayStack,
// and *headless.ShortcutRegistry for ergonomic pure-Go component and kernel tests.
type App struct {
	Runtime   *signals.Runtime
	Host      *Host
	Overlays  *headless.OverlayStack
	Shortcuts *headless.ShortcutRegistry
	Root      *runtime.RootRef
}

// NewApp creates a standalone headless App with default 1280x720 viewport and mounts root.
func NewApp(root runtime.View, extraBindings ...runtime.Binding) *App {
	return NewAppWithOptions(root, HostOptions{}, extraBindings...)
}

// NewAppWithOptions creates a headless App configured via opts and mounts root.
func NewAppWithOptions(root runtime.View, opts HostOptions, extraBindings ...runtime.Binding) *App {
	srt := opts.Runtime
	if srt == nil {
		srt = signals.NewRuntime(signals.RuntimeOptions{
			Scheduler:  func(func()) {}, // Frame-driven via App.Flush() (1:1 with Godot Process)
			OwnerCheck: signals.SerialGoroutines,
		})
	} else {
		srt.SetScheduler(func(func()) {})
	}
	host := NewHostWithOptions(opts)
	overlays := headless.NewOverlayStack()
	extraIDs := host.ExtraPortalLayerIDs()
	baseRoots := make([]runtime.NodeID, 0, 1+len(extraIDs))
	baseRoots = append(baseRoots, host.RootID())
	baseRoots = append(baseRoots, extraIDs...)
	overlays.SetBaseRoots(host, baseRoots...)
	shortcuts := headless.NewShortcutRegistry()

	bindings := make([]runtime.Binding, 0, 2+len(opts.Bindings)+len(extraBindings))
	bindings = append(bindings,
		headless.OverlayToken.Bind(overlays),
		headless.ShortcutToken.Bind(shortcuts),
	)
	bindings = append(bindings, opts.Bindings...)
	bindings = append(bindings, extraBindings...)

	app := &App{
		Runtime:   srt,
		Host:      host,
		Overlays:  overlays,
		Shortcuts: shortcuts,
	}
	host.onUnhandledKey = app.handleStage3Key

	extraNames := host.ExtraPortalLayers()
	mountOpts := make([]runtime.MountOption, 0, 2+len(extraNames))
	mountOpts = append(mountOpts,
		runtime.WithEnv(runtime.NewEnv(bindings...)),
		runtime.WithOverlayRoot(host.OverlayID()),
	)
	for _, name := range extraNames {
		if id, ok := host.PortalLayerID(name); ok {
			mountOpts = append(mountOpts, runtime.WithPortalLayer(name, id))
		}
	}

	app.Root = runtime.MountRoot(
		srt,
		host,
		host.RootID(),
		root,
		mountOpts...,
	)
	return app
}

// Mount creates a standalone headless App with frame-coalesced scheduling and mounts view.
func Mount(view runtime.View, extraBindings ...runtime.Binding) *App {
	return NewApp(view, extraBindings...)
}

// MountWithRuntime mounts view onto an already-created *signals.Runtime (useful when
// caller signals were pre-allocated on srt before mounting).
func MountWithRuntime(srt *signals.Runtime, view runtime.View, extraBindings ...runtime.Binding) *App {
	return NewAppWithOptions(view, HostOptions{Runtime: srt}, extraBindings...)
}

// MountWithOptions mounts view onto srt using custom HostOptions (such as custom Viewport dimensions).
func MountWithOptions(srt *signals.Runtime, view runtime.View, opts HostOptions, extraBindings ...runtime.Binding) *App {
	opts.Runtime = srt
	return NewAppWithOptions(view, opts, extraBindings...)
}

// MountWithLayers mounts view onto a standalone headless App with custom named portal layers.
func MountWithLayers(view runtime.View, layers []string, extraBindings ...runtime.Binding) *App {
	return NewAppWithOptions(view, HostOptions{ExtraPortalLayers: layers}, extraBindings...)
}

// PortalLayerID returns the container NodeID registered for a named portal layer.
func (a *App) PortalLayerID(name string) (runtime.NodeID, bool) {
	return a.Host.PortalLayerID(name)
}

// PointerMove dispatches schema.EvPointerMove to node id and flushes pending reactive updates.
func (a *App) PointerMove(id runtime.NodeID, ev schema.PointerEvent) {
	a.Host.PointerMove(id, ev)
	a.Flush()
}

// Wheel dispatches schema.EvWheel to node id and flushes pending reactive updates.
func (a *App) Wheel(id runtime.NodeID, ev schema.WheelEvent) {
	a.Host.Wheel(id, ev)
	a.Flush()
}

func (a *App) Flush()                        { a.Root.Flush() }
func (a *App) PressEscape() bool             { return a.SendKey(schema.KeyEvent{Key: "Escape"}) }
func (a *App) AdvanceClock(dt time.Duration) { a.Host.AdvanceClock(dt); a.Flush() }
func (a *App) Animating() bool               { return a.Host.Animating() }
func (a *App) Destroy()                      { a.Root.Destroy() }

// SendKey simulates Godot's GUI + ShortcutInput keyboard pipeline:
//  1. Dispatches EvKeyDown to the currently focused control (if any).
//  2. If unconsumed, routes Escape / Tab to OverlayStack and any matching chord to ShortcutRegistry.
//  3. Flushes pending reactive updates.
func (a *App) SendKey(ev schema.KeyEvent) bool {
	handled := a.Host.dispatchKeyDown(0, ev)
	a.Flush()
	return handled
}

// SendKeyUp dispatches EvKeyUp to the currently focused control and flushes reactive updates.
func (a *App) SendKeyUp(ev schema.KeyEvent) bool {
	handled := a.Host.DispatchKeyUp(0, ev)
	a.Flush()
	return handled
}

// PressShortcut parses chord (e.g. "CmdOrCtrl+Shift+K") and sends its synthesized KeyEvent through SendKey.
func (a *App) PressShortcut(chord string) bool {
	parsed := schema.MustParseShortcut(chord)
	return a.SendKey(parsed.ToKeyEvent(a.Shortcuts.OS()))
}

func (a *App) handleStage3Key(ev schema.KeyEvent) bool {
	if a.Overlays != nil && a.Overlays.Len() > 0 {
		switch ev.Key {
		case "Escape":
			if !ev.Repeat && !ev.HasCommandMod() && !ev.Shift {
				if a.Overlays.HandleEscape() {
					ev.Consume()
					return true
				}
			}
		case "Tab":
			if !ev.HasCommandMod() {
				if a.Overlays.HandleTab(ev.Shift) {
					ev.Consume()
					return true
				}
			}
		}
	}
	if a.Shortcuts != nil {
		if a.Shortcuts.DispatchWithOverlays(ev, a.Host.IsTyping(), a.Overlays) {
			return true
		}
	}
	// Stage-4 fallback (1:1 with Godot Viewport ui_focus_next / ui_focus_prev when no modal traps Tab):
	if ev.Key == "Tab" && !ev.HasCommandMod() {
		var list []runtime.Focusable
		list = append(list, a.Host.FocusablesIn(a.Host.RootID())...)
		for _, id := range a.Host.ExtraPortalLayerIDs() {
			list = append(list, a.Host.FocusablesIn(id)...)
		}
		list = append(list, a.Host.FocusablesIn(a.Host.OverlayID())...)
		if headless.CycleFocusables(list, ev.Shift) {
			ev.Consume()
			return true
		}
	}
	return false
}
