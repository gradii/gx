package gxtest

import (
	"time"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

// AppOptions aliases HostOptions for callers constructing a headless test App with custom options.
type AppOptions = HostOptions

// App bundles a mounted *runtime.RootRef, *signals.Runtime, *Host, and *headless.OverlayStack
// for ergonomic pure-Go component and kernel tests.
type App struct {
	Runtime  *signals.Runtime
	Host     *Host
	Overlays *headless.OverlayStack
	Root     *runtime.RootRef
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
	bindings := make([]runtime.Binding, 0, 1+len(opts.Bindings)+len(extraBindings))
	bindings = append(bindings, headless.OverlayToken.Bind(overlays))
	bindings = append(bindings, opts.Bindings...)
	bindings = append(bindings, extraBindings...)

	rootRef := runtime.MountRoot(
		srt,
		host,
		host.RootID(),
		root,
		runtime.WithEnv(runtime.NewEnv(bindings...)),
		runtime.WithOverlayRoot(host.OverlayID()),
	)
	return &App{
		Runtime:  srt,
		Host:     host,
		Overlays: overlays,
		Root:     rootRef,
	}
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

func (a *App) Flush()                        { a.Root.Flush() }
func (a *App) PressEscape() bool             { ok := a.Overlays.HandleEscape(); a.Flush(); return ok }
func (a *App) AdvanceClock(dt time.Duration) { a.Host.AdvanceClock(dt); a.Flush() }
func (a *App) Animating() bool               { return a.Host.Animating() }
func (a *App) Destroy()                      { a.Root.Destroy() }
