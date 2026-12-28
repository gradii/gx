package godot

import (
	"sync"
	"sync/atomic"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
	"graphics.gd/classdb"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Input"
	"graphics.gd/classdb/InputEvent"
	"graphics.gd/classdb/InputEventKey"
	"graphics.gd/classdb/InputEventMouseButton"
	"graphics.gd/classdb/InputEventMouseMotion"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/SceneTree"
	"graphics.gd/classdb/SpinBox"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Viewport"
	"graphics.gd/classdb/Window"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
)

var (
	registerOnce    sync.Once
	runtimeMuxMu    sync.Mutex
	runtimeWakeMuxs = make(map[*signals.Runtime]*runtimeWakeMux)
)

type runtimeWakeMux struct {
	apps []*App
	prev func(func())
}

func (m *runtimeWakeMux) dispatch(func()) {
	var stackBuf [4]*App
	runtimeMuxMu.Lock()
	targets := append(stackBuf[:0], m.apps...)
	runtimeMuxMu.Unlock()
	for _, a := range targets {
		a.onRuntimeScheduled()
	}
}

// attachRuntimeWakeup subscribes app to srt's Effect/ScheduleAsync scheduler without
// clobbering sibling HUDs or overlapping scene-transition MountApp/Destroy lifecycles.
func attachRuntimeWakeup(srt *signals.Runtime, app *App) func() {
	if srt == nil || app == nil {
		return func() {}
	}
	runtimeMuxMu.Lock()
	mux := runtimeWakeMuxs[srt]
	install := false
	if mux == nil {
		mux = &runtimeWakeMux{}
		runtimeWakeMuxs[srt] = mux
		install = true
	}
	mux.apps = append(mux.apps, app)
	runtimeMuxMu.Unlock()

	if install {
		prev := srt.SetScheduler(mux.dispatch)
		runtimeMuxMu.Lock()
		mux.prev = prev
		runtimeMuxMu.Unlock()
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			var restore func(func())
			shouldRestore := false
			runtimeMuxMu.Lock()
			if cur := runtimeWakeMuxs[srt]; cur == mux {
				for i, a := range mux.apps {
					if a == app {
						last := len(mux.apps) - 1
						mux.apps[i] = mux.apps[last]
						mux.apps[last] = nil
						mux.apps = mux.apps[:last]
						break
					}
				}
				if len(mux.apps) == 0 {
					delete(runtimeWakeMuxs, srt)
					restore = mux.prev
					shouldRestore = true
				}
			}
			runtimeMuxMu.Unlock()

			if shouldRestore && restore != nil {
				srt.SetScheduler(restore)
			}
		})
	}
}

// RegisterClasses registers gx/godot's Control.Extension classes with Godot's ClassDB.
// Safe to call multiple times; must be called before loading the main scene.
func RegisterClasses() {
	registerOnce.Do(func() {
		classdb.Register[UIRootNode]()
	})
}

// NewRuntime creates a frame-coalesced *signals.Runtime tailored for Godot's
// single-threaded main loop (reactive signals queue dirty blocks and UIRootNode.Process
// flushes them once per frame).
func NewRuntime() *signals.Runtime {
	return signals.NewRuntime(signals.RuntimeOptions{
		Scheduler:  func(func()) {},
		OwnerCheck: signals.SerialGoroutines,
	})
}

// MountOptions configures MountApp.
type MountOptions struct {
	HostOptions
	Runtime             *signals.Runtime
	ThemeSig            *signals.Signal[style.Tokens]
	Bindings            []runtime.Binding
	ExtraPortalLayers   []string
	AutoQuitAfterFrames int
}

// UIRootNode is the Godot 4.7 Control.Extension node driving frame flushes and
// Godot's 4-stage input funnel. All Go pointers stay unexported so zero non-Variant
// types leak into Godot ClassDB reflection.
type UIRootNode struct {
	Control.Extension[UIRootNode] // MUST be first embedded field per graphics.gd FFI rules

	app *App
}

// Ready runs immediately after Godot C++ NOTIFICATION_READY (which implicitly enables
// processing on any Node overriding _process). If MountApp ran detached (e.g. Control.Nil
// prior to SceneTree.Add), Ready requests one post-entry AfterRender pass when layout
// hooks exist, then syncs UIRootNode to SetProcess(false) whenever quiescent.
func (n *UIRootNode) Ready() {
	if a := n.app; a != nil && !a.destroyed.Load() {
		if a.mountedDetached && a.rootRef != nil {
			a.mountedDetached = false
			a.rootRef.Tree().RequestAfterRender()
		}
		a.syncProcessState()
	}
}

// ExitTree runs automatically when Godot's SceneTree shuts down (e.g. window close
// or tree.Quit()), cleaning up Go reactive watches and DI services without touching
// already-tearing-down C++ scene nodes, and making post-Scene() Destroy() idempotent.
func (n *UIRootNode) ExitTree() {
	if n.app != nil && !n.app.destroyed.Load() {
		n.app.teardownFromSceneExit()
	}
}

// Process flushes coalesced signal updates top-down once per Godot idle frame when
// dirty, and immediately suspends itself via SetProcess(false) once drained.
func (n *UIRootNode) Process(_ Float.X) {
	a := n.app
	if a == nil || a.destroyed.Load() {
		return
	}
	if a.hoverDirty.Swap(false) {
		a.syncHover()
	}
	if a.HasPendingWork() {
		a.Flush()
	}
	if a.quitFramesLeft > 0 {
		a.quitFramesLeft--
		if a.quitFramesLeft == 0 {
			if tree := SceneTree.Get(n.Super().AsNode()); tree != SceneTree.Nil {
				tree.Quit()
			}
		}
	}
	a.sleepIfIdle()
}

// Input intercepts outside pointer-down events when a dismissible dropdown/popover/modal
// is open on OverlayStack, and schedules a single post-Stage-2 subtree hover sync frame
// when pointer motion occurs while hover listeners (e.g. TTooltip) are mounted.
func (n *UIRootNode) Input(event InputEvent.Instance) {
	a := n.app
	if a == nil || a.destroyed.Load() || event == InputEvent.Nil {
		return
	}
	if a.host.HasHoverListeners() {
		if _, isMotion := Object.As[InputEventMouseMotion.Instance](event); isMotion {
			a.hoverDirty.Store(true)
			a.wake()
		}
	}
	if mb, ok := Object.As[InputEventMouseButton.Instance](event); ok {
		if a.host.HasHoverListeners() {
			a.hoverDirty.Store(true)
			a.wake()
		}
		if a.overlays != nil && a.overlays.Len() > 0 && mb.AsInputEvent().IsPressed() && mb.ButtonIndex() == Input.MouseButtonLeft {
			pos := mb.AsInputEventMouse().GlobalPosition()
			pt := style.V2(float32(pos.X), float32(pos.Y))
			if a.overlays.HandlePointerDown(pt) {
				a.Flush()
				if vp := Viewport.Get(n.Super().AsNode()); vp != Viewport.Nil {
					vp.SetInputAsHandled()
				}
			}
		}
	}
}

// ShortcutInput sits at Stage 3 of Godot's input funnel (AFTER focused LineEdit /
// TextEdit _GuiInput has had first right of refusal, and BEFORE _UnhandledInput
// reaches gameplay hotkeys or pause menus), consuming Escape in strict LIFO order
// across nested dropdowns, popovers, and modal dialogs, Tab focus-trapping, and
// component-scoped ShortcutRegistry bindings.
func (n *UIRootNode) ShortcutInput(event InputEvent.Instance) {
	a := n.app
	if a == nil || a.destroyed.Load() || event == InputEvent.Nil {
		return
	}
	ke, ok := Object.As[InputEventKey.Instance](event)
	if !ok || !ke.AsInputEvent().IsPressed() {
		return
	}
	kev, releaseFlag, ok := a.host.keyEventFromGodot(ke)
	if !ok {
		return
	}
	handled := a.handleStage3Key(kev)
	releaseFlag()
	if handled {
		a.Flush()
		if vp := Viewport.Get(n.Super().AsNode()); vp != Viewport.Nil {
			vp.SetInputAsHandled()
		}
	} else if a.HasPendingWork() {
		// Flush synchronous CloseOnTab unmounts even when Tab is handed off to Godot Stage-4 focus navigation.
		a.Flush()
	}
}

func (a *App) handleStage3Key(kev schema.KeyEvent) bool {
	if a.overlays != nil && a.overlays.Len() > 0 {
		switch kev.Key {
		case "Escape":
			if !kev.Repeat && !kev.HasCommandMod() && !kev.Shift {
				if a.overlays.HandleEscape() {
					kev.Consume()
					return true
				}
			}
		case "Tab":
			if !kev.HasCommandMod() {
				if a.overlays.HandleTab(kev.Shift) {
					kev.Consume()
					return true
				}
			}
		}
	}
	if a.shortcuts != nil {
		if a.shortcuts.DispatchWithOverlays(kev, a.IsTyping(), a.overlays) {
			return true
		}
	}
	return false
}

type namedExtraLayer struct {
	name string
	ctrl Control.Instance
}

// App is the Go handle to a mounted gx application root inside Godot 4.8,
// coordinating stacked portal overlay layers ("modal", "popover", "tooltip",
// "toast"), live ThemeToken hot-swap, component shortcuts, and LIFO Escape/focus management.
type App struct {
	node            *UIRootNode
	wakeNodeID      Object.ID
	srt             *signals.Runtime
	detachSched     func()
	host            *Host
	overlays        *headless.OverlayStack
	shortcuts       *headless.ShortcutRegistry
	rootRef         *runtime.RootRef
	themeSig        *signals.Signal[style.Tokens]
	themeFx         *signals.EffectRef
	contentLayer    Control.Instance
	extraLayers     []namedExtraLayer
	modalLayer      Control.Instance
	popoverLayer    Control.Instance
	tooltipLayer    Control.Instance
	toastLayer      Control.Instance
	flushCount      atomic.Uint64
	quitFramesLeft  int
	mountedDetached bool
	windowExitBound bool
	hoverDirty      atomic.Bool
	rtDirty         atomic.Bool
	awake           atomic.Bool
	mounting        atomic.Bool
	destroyed       atomic.Bool
}

// MountApp creates and attaches a full-rect UIRootNode mounting view with stacked
// portal layers, OverlayStack LIFO Esc handling, and reactive theme token hot-swapping.
func MountApp(parent Control.Instance, view runtime.View, opts MountOptions) *App {
	RegisterClasses()

	uiNode := new(UIRootNode)
	rootCtrl := uiNode.Super()
	rootCtrl.AsNode().SetName("GXUIRoot")
	rootCtrl.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
	rootCtrl.SetMouseFilter(Control.MouseFilterIgnore)

	if parent != Control.Nil {
		parent.AsNode().AddChild(rootCtrl.AsNode())
	}

	srt := opts.Runtime
	if srt == nil {
		srt = NewRuntime()
	}

	themeSig := opts.ThemeSig
	if themeSig == nil {
		tok := opts.InitialTokens
		if tok.Name == "" {
			tok = style.DarkTokens()
		}
		themeSig = schema.NewThemeSignal(srt, tok)
	}
	if opts.InitialTokens.Name == "" {
		opts.InitialTokens = themeSig.Get()
	}

	host := NewHost(opts.HostOptions)
	host.ThemeCache().BeginUpdate()
	defer host.ThemeCache().EndUpdate()
	rootCtrl.SetTheme(host.ThemeCache().Theme())

	mkLayer := func(name string) Control.Instance {
		c := Control.New()
		c.AsNode().SetName(name)
		c.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
		c.SetMouseFilter(Control.MouseFilterIgnore)
		rootCtrl.AsNode().AddChild(c.AsNode())
		return c
	}

	// Order layers strictly bottom-to-top:
	// GXContent -> ExtraPortalLayers (in slice order) -> GXModals -> GXPopovers -> GXTooltips -> GXToasts
	// so game HUD/inspect/drawer layers stack cleanly below modals while dropdowns/popovers/menus
	// opened inside a modal dialog render ABOVE the modal and stay interactive.
	contentLayer := mkLayer("GXContent")

	var orderedExtras []namedExtraLayer
	if len(opts.ExtraPortalLayers) > 0 {
		orderedExtras = make([]namedExtraLayer, 0, len(opts.ExtraPortalLayers))
		for _, rawName := range opts.ExtraPortalLayers {
			if rawName == "" || isReservedPortalLayerName(rawName) {
				continue
			}
			dup := false
			for _, existing := range orderedExtras {
				if existing.name == rawName {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			c := mkLayer("GXLayer_" + rawName)
			orderedExtras = append(orderedExtras, namedExtraLayer{name: rawName, ctrl: c})
		}
	}

	app := &App{
		node:            uiNode,
		wakeNodeID:      Object.Instance(rootCtrl.AsObject()).ID(),
		srt:             srt,
		host:            host,
		overlays:        headless.NewOverlayStack(),
		shortcuts:       headless.NewShortcutRegistry(),
		themeSig:        themeSig,
		contentLayer:    contentLayer,
		extraLayers:     orderedExtras,
		modalLayer:      mkLayer("GXModals"),
		popoverLayer:    mkLayer("GXPopovers"),
		tooltipLayer:    mkLayer("GXTooltips"),
		toastLayer:      mkLayer("GXToasts"),
		quitFramesLeft:  opts.AutoQuitAfterFrames,
		mountedDetached: !rootCtrl.AsNode().IsInsideTree(),
	}
	app.mounting.Store(true)
	uiNode.app = app
	app.detachSched = attachRuntimeWakeup(srt, app)

	contentID := host.WrapExternalParent(app.contentLayer.AsNode())
	baseRoots := make([]runtime.NodeID, 0, 1+len(orderedExtras))
	baseRoots = append(baseRoots, contentID)
	mountOpts := make([]runtime.MountOption, 0, 8+len(orderedExtras))
	for _, ext := range orderedExtras {
		extID := host.WrapExternalParent(ext.ctrl.AsNode())
		baseRoots = append(baseRoots, extID)
		mountOpts = append(mountOpts, runtime.WithPortalLayer(ext.name, extID))
	}
	modalID := host.WrapExternalParent(app.modalLayer.AsNode())
	popoverID := host.WrapExternalParent(app.popoverLayer.AsNode())
	tooltipID := host.WrapExternalParent(app.tooltipLayer.AsNode())
	toastID := host.WrapExternalParent(app.toastLayer.AsNode())
	app.overlays.SetBaseRoots(host, baseRoots...)

	// Subscribe ThemeCache to themeSig so token changes hot-swap cached StyleBoxes in O(K).
	app.themeFx = srt.Effect(func() {
		tok := themeSig.Get()
		srt.UntrackDo(func() {
			host.SetTokens(tok)
		})
	})

	bindings := make([]runtime.Binding, 0, len(opts.Bindings)+3)
	bindings = append(bindings,
		headless.OverlayToken.Bind(app.overlays),
		headless.ShortcutToken.Bind(app.shortcuts),
		schema.ThemeToken.Bind(themeSig.AsReadonly()),
	)
	bindings = append(bindings, opts.Bindings...)

	mountOpts = append(mountOpts,
		runtime.WithEnv(runtime.NewEnv(bindings...)),
		runtime.WithWakeup(app.wake),
		runtime.WithOverlayRoot(popoverID),
		runtime.WithPortalLayer("overlay", popoverID),
		runtime.WithPortalLayer("popover", popoverID),
		runtime.WithPortalLayer("modal", modalID),
		runtime.WithPortalLayer("tooltip", tooltipID),
		runtime.WithPortalLayer("toast", toastID),
	)
	app.rootRef = runtime.MountRoot(
		srt,
		host,
		contentID,
		view,
		mountOpts...,
	)
	app.rtDirty.Store(false)
	app.mounting.Store(false)

	app.syncProcessState()
	rootCtrl.AsNode().SetProcessInput(true)
	rootCtrl.AsNode().SetProcessShortcutInput(true)
	return app
}

func (a *App) ensureWindowMouseExitHook() {
	if a == nil || a.windowExitBound || a.node == nil || a.destroyed.Load() {
		return
	}
	rootNode := a.node.Super().AsNode()
	if !rootNode.IsInsideTree() {
		return
	}
	win := Window.Get(rootNode)
	if win == Window.Nil {
		return
	}
	a.windowExitBound = true
	win.OnMouseExited(func() {
		if a == nil || a.destroyed.Load() || !a.host.HasHoverListeners() {
			return
		}
		a.host.SyncHoveredControl(Control.Nil)
		if a.HasPendingWork() {
			a.Flush()
		}
	})
}

func (a *App) syncHover() {
	if a == nil || a.destroyed.Load() || a.node == nil || !a.host.HasHoverListeners() {
		return
	}
	a.ensureWindowMouseExitHook()
	rootNode := a.node.Super().AsNode()
	if !rootNode.IsInsideTree() {
		return
	}
	vp := Viewport.Get(rootNode)
	if vp == Viewport.Nil {
		return
	}
	a.host.SyncHoveredControl(vp.GuiGetHoveredControl())
}

func isReservedPortalLayerName(name string) bool {
	switch name {
	case "content", "overlay", "popover", "modal", "tooltip", "toast":
		return true
	default:
		return false
	}
}

// PortalLayer returns the full-rect Control container for a built-in ("content",
// "modal", "popover", "overlay", "tooltip", "toast") or ExtraPortalLayers layer name.
func (a *App) PortalLayer(name string) (Control.Instance, bool) {
	if a == nil {
		return Control.Nil, false
	}
	switch name {
	case "content":
		return a.contentLayer, a.contentLayer != Control.Nil
	case "modal":
		return a.modalLayer, a.modalLayer != Control.Nil
	case "popover", "overlay":
		return a.popoverLayer, a.popoverLayer != Control.Nil
	case "tooltip":
		return a.tooltipLayer, a.tooltipLayer != Control.Nil
	case "toast":
		return a.toastLayer, a.toastLayer != Control.Nil
	default:
		for _, ext := range a.extraLayers {
			if ext.name == name && ext.ctrl != Control.Nil {
				return ext.ctrl, true
			}
		}
		return Control.Nil, false
	}
}

func (a *App) RootNode() *UIRootNode                      { return a.node }
func (a *App) Control() Control.Instance                  { return a.node.Super() }
func (a *App) Runtime() *signals.Runtime                  { return a.srt }
func (a *App) Host() *Host                                { return a.host }
func (a *App) Overlays() *headless.OverlayStack           { return a.overlays }
func (a *App) Shortcuts() *headless.ShortcutRegistry      { return a.shortcuts }
func (a *App) Root() *runtime.RootRef                     { return a.rootRef }
func (a *App) ThemeSignal() *signals.Signal[style.Tokens] { return a.themeSig }

// FlushCount returns the cumulative number of post-mount App.Flush() executions
// (0 across idle Zoneless frames when no reactive work is pending).
func (a *App) FlushCount() uint64 {
	if a == nil {
		return 0
	}
	return a.flushCount.Load()
}

// HasPendingWork reports whether dirty UI Watch blocks, Effects, ScheduleAsync callbacks,
// or phased AfterRender hooks await execution on the next Flush().
func (a *App) HasPendingWork() bool {
	if a == nil || a.destroyed.Load() {
		return false
	}
	if a.rtDirty.Load() {
		return true
	}
	return a.rootRef != nil && a.rootRef.Tree().HasPendingWork()
}

func (a *App) shouldProcess() bool {
	return !a.destroyed.Load() && (a.HasPendingWork() || a.hoverDirty.Load() || a.quitFramesLeft > 0)
}

func (a *App) setNodeProcess(enable bool) {
	if a == nil || a.wakeNodeID == 0 || a.destroyed.Load() {
		return
	}
	inst := a.wakeNodeID.Instance()
	if inst == Object.Nil || a.destroyed.Load() {
		return
	}
	if n, ok := Object.As[Node.Instance](inst); ok && !n.IsQueuedForDeletion() {
		n.SetProcess(enable)
	}
}

func (a *App) wake() {
	if a == nil || a.mounting.Load() || a.destroyed.Load() {
		return
	}
	if a.awake.CompareAndSwap(false, true) {
		a.setNodeProcess(true)
	}
}

func (a *App) onRuntimeScheduled() {
	if a == nil || a.destroyed.Load() {
		return
	}
	a.rtDirty.Store(true)
	a.wake()
}

func (a *App) syncProcessState() {
	if a == nil || a.wakeNodeID == 0 || a.destroyed.Load() {
		return
	}
	want := a.shouldProcess()
	a.awake.Store(want)
	a.setNodeProcess(want)
}

func (a *App) sleepIfIdle() {
	if a == nil || a.wakeNodeID == 0 || a.destroyed.Load() || a.shouldProcess() {
		return
	}
	if a.awake.CompareAndSwap(true, false) {
		if a.shouldProcess() {
			if a.awake.CompareAndSwap(false, true) {
				return
			}
		}
		a.setNodeProcess(false)
	}
}

func (a *App) Flush() {
	if a == nil || a.destroyed.Load() {
		return
	}
	a.host.ThemeCache().BeginUpdate()
	defer a.host.ThemeCache().EndUpdate()
	a.flushCount.Add(1)
	a.rtDirty.Store(false)
	if a.rootRef != nil {
		a.rootRef.Flush()
	}
	a.sleepIfIdle()
}

// IsTyping reports whether the user currently has keyboard focus inside a text-entry
// control (LineEdit, TextEdit, or SpinBox), allowing game WASD/hotkey handlers in
// _UnhandledInput to yield cleanly.
func (a *App) IsTyping() bool {
	if a == nil || a.destroyed.Load() || a.node == nil {
		return false
	}
	vp := Viewport.Get(a.node.Super().AsNode())
	if vp == Viewport.Nil {
		return false
	}
	foc := vp.GuiGetFocusOwner()
	if foc == Control.Nil {
		return false
	}
	if _, ok := Object.As[LineEdit.Instance](foc); ok {
		return true
	}
	if _, ok := Object.As[TextEdit.Instance](foc); ok {
		return true
	}
	if _, ok := Object.As[SpinBox.Instance](foc); ok {
		return true
	}
	return false
}

// IsPointerOverUI reports whether the mouse cursor is currently hovering an interactive
// GUI Control (useful for suppressing 2D/3D world zoom/click selection).
func (a *App) IsPointerOverUI() bool {
	if a == nil || a.destroyed.Load() || a.node == nil {
		return false
	}
	vp := Viewport.Get(a.node.Super().AsNode())
	if vp == Viewport.Nil {
		return false
	}
	return vp.GuiGetHoveredControl() != Control.Nil
}

func (a *App) teardownFromSceneExit() {
	if !a.destroyed.CompareAndSwap(false, true) {
		return
	}
	a.host.sceneShuttingDown = true
	if a.themeFx != nil {
		a.themeFx.Destroy()
		a.themeFx = nil
	}
	if a.rootRef != nil {
		a.rootRef.Destroy()
		a.rootRef = nil
	}
	if a.detachSched != nil {
		a.detachSched()
		a.detachSched = nil
	}
	if a.node != nil {
		a.node.app = nil
	}
}

// Destroy tears down the mounted reactive UI tree, effects, and UIRootNode cleanly.
// Safe and idempotent even if called after startup.Scene() has already exited.
func (a *App) Destroy() {
	if !a.destroyed.CompareAndSwap(false, true) {
		return
	}
	if a.themeFx != nil {
		a.themeFx.Destroy()
		a.themeFx = nil
	}
	if a.rootRef != nil {
		a.rootRef.Destroy()
		a.rootRef = nil
	}
	if a.detachSched != nil {
		a.detachSched()
		a.detachSched = nil
	}
	if a.node != nil {
		n := a.node
		a.node = nil
		n.app = nil
		ctrl := n.Super()
		if p := ctrl.AsNode().GetParent(); p != (Control.Nil.AsNode()) {
			p.RemoveChild(ctrl.AsNode())
		}
		ctrl.AsNode().QueueFree()
	}
}
