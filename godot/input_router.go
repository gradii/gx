package godot

import (
	"sync"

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
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/SceneTree"
	"graphics.gd/classdb/SpinBox"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Viewport"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
)

var registerOnce sync.Once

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
	AutoQuitAfterFrames int
}

// UIRootNode is the Godot 4.7 Control.Extension node driving frame flushes and
// Godot's 4-stage input funnel. All Go pointers stay unexported so zero non-Variant
// types leak into Godot ClassDB reflection.
type UIRootNode struct {
	Control.Extension[UIRootNode] // MUST be first embedded field per graphics.gd FFI rules

	app *App
}

// ExitTree runs automatically when Godot's SceneTree shuts down (e.g. window close
// or tree.Quit()), cleaning up Go reactive watches and DI services without touching
// already-tearing-down C++ scene nodes, and making post-Scene() Destroy() idempotent.
func (n *UIRootNode) ExitTree() {
	if n.app != nil && !n.app.destroyed {
		n.app.teardownFromSceneExit()
	}
}

// Process flushes coalesced signal updates top-down once per Godot idle frame.
func (n *UIRootNode) Process(_ Float.X) {
	if n.app != nil {
		n.app.Flush()
		if n.app.quitFramesLeft > 0 {
			n.app.quitFramesLeft--
			if n.app.quitFramesLeft == 0 {
				if tree := SceneTree.Get(n.Super().AsNode()); tree != SceneTree.Nil {
					tree.Quit()
				}
			}
		}
	}
}

// Input intercepts outside pointer-down events when a dismissible dropdown/popover/modal
// is open on OverlayStack.
func (n *UIRootNode) Input(event InputEvent.Instance) {
	if n.app == nil || n.app.overlays == nil || n.app.overlays.Len() == 0 || event == InputEvent.Nil {
		return
	}
	if mb, ok := Object.As[InputEventMouseButton.Instance](event); ok {
		if mb.AsInputEvent().IsPressed() && mb.ButtonIndex() == Input.MouseButtonLeft {
			pos := mb.AsInputEventMouse().GlobalPosition()
			pt := style.V2(float32(pos.X), float32(pos.Y))
			if n.app.overlays.HandlePointerDown(pt) {
				n.app.Flush()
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
// across nested dropdowns, popovers, and modal dialogs, plus Tab focus-trapping.
func (n *UIRootNode) ShortcutInput(event InputEvent.Instance) {
	if n.app == nil || n.app.overlays == nil || n.app.overlays.Len() == 0 || event == InputEvent.Nil {
		return
	}
	ke, ok := Object.As[InputEventKey.Instance](event)
	if !ok || !ke.AsInputEvent().IsPressed() || ke.AsInputEvent().IsEcho() {
		return
	}
	switch ke.Keycode() {
	case Input.KeyEscape:
		if n.app.overlays.HandleEscape() {
			n.app.Flush()
			if vp := Viewport.Get(n.Super().AsNode()); vp != Viewport.Nil {
				vp.SetInputAsHandled()
			}
		}
	case Input.KeyTab:
		shift := ke.AsInputEventWithModifiers().ShiftPressed()
		if n.app.overlays.HandleTab(shift) {
			if vp := Viewport.Get(n.Super().AsNode()); vp != Viewport.Nil {
				vp.SetInputAsHandled()
			}
		}
	}
}

// App is the Go handle to a mounted gx application root inside Godot 4.7,
// coordinating stacked portal overlay layers ("popover", "modal", "tooltip",
// "toast"), live ThemeToken hot-swap, and LIFO Escape/focus management.
type App struct {
	node           *UIRootNode
	srt            *signals.Runtime
	host           *Host
	overlays       *headless.OverlayStack
	rootRef        *runtime.RootRef
	themeSig       *signals.Signal[style.Tokens]
	themeFx        *signals.EffectRef
	contentLayer   Control.Instance
	modalLayer     Control.Instance
	popoverLayer   Control.Instance
	tooltipLayer   Control.Instance
	toastLayer     Control.Instance
	quitFramesLeft int
	destroyed      bool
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
	} else {
		srt.SetScheduler(func(func()) {})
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
	rootCtrl.SetTheme(host.ThemeCache().Theme())

	mkLayer := func(name string) Control.Instance {
		c := Control.New()
		c.AsNode().SetName(name)
		c.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
		c.SetMouseFilter(Control.MouseFilterIgnore)
		rootCtrl.AsNode().AddChild(c.AsNode())
		return c
	}

	app := &App{
		node:           uiNode,
		srt:            srt,
		host:           host,
		overlays:       headless.NewOverlayStack(),
		themeSig:       themeSig,
		contentLayer:   mkLayer("GXContent"),
		popoverLayer:   mkLayer("GXPopovers"),
		modalLayer:     mkLayer("GXModals"),
		tooltipLayer:   mkLayer("GXTooltips"),
		toastLayer:     mkLayer("GXToasts"),
		quitFramesLeft: opts.AutoQuitAfterFrames,
	}
	uiNode.app = app

	contentID := host.WrapExternalParent(app.contentLayer.AsNode())
	popoverID := host.WrapExternalParent(app.popoverLayer.AsNode())
	modalID := host.WrapExternalParent(app.modalLayer.AsNode())
	tooltipID := host.WrapExternalParent(app.tooltipLayer.AsNode())
	toastID := host.WrapExternalParent(app.toastLayer.AsNode())

	// Subscribe ThemeCache to themeSig so token changes hot-swap cached StyleBoxes in O(K).
	app.themeFx = srt.Effect(func() {
		tok := themeSig.Get()
		srt.UntrackDo(func() {
			host.SetTokens(tok)
		})
	})

	bindings := make([]runtime.Binding, 0, len(opts.Bindings)+2)
	bindings = append(bindings,
		headless.OverlayToken.Bind(app.overlays),
		schema.ThemeToken.Bind(themeSig.AsReadonly()),
	)
	bindings = append(bindings, opts.Bindings...)

	app.rootRef = runtime.MountRoot(
		srt,
		host,
		contentID,
		view,
		runtime.WithEnv(runtime.NewEnv(bindings...)),
		runtime.WithOverlayRoot(popoverID),
		runtime.WithPortalLayer("overlay", popoverID),
		runtime.WithPortalLayer("popover", popoverID),
		runtime.WithPortalLayer("modal", modalID),
		runtime.WithPortalLayer("tooltip", tooltipID),
		runtime.WithPortalLayer("toast", toastID),
	)

	rootCtrl.AsNode().SetProcess(true)
	rootCtrl.AsNode().SetProcessInput(true)
	rootCtrl.AsNode().SetProcessShortcutInput(true)
	return app
}

func (a *App) RootNode() *UIRootNode                      { return a.node }
func (a *App) Control() Control.Instance                  { return a.node.Super() }
func (a *App) Runtime() *signals.Runtime                  { return a.srt }
func (a *App) Host() *Host                                { return a.host }
func (a *App) Overlays() *headless.OverlayStack           { return a.overlays }
func (a *App) Root() *runtime.RootRef                     { return a.rootRef }
func (a *App) ThemeSignal() *signals.Signal[style.Tokens] { return a.themeSig }
func (a *App) Flush() {
	if a.rootRef != nil {
		a.rootRef.Flush()
	}
}

// IsTyping reports whether the user currently has keyboard focus inside a text-entry
// control (LineEdit, TextEdit, or SpinBox), allowing game WASD/hotkey handlers in
// _UnhandledInput to yield cleanly.
func (a *App) IsTyping() bool {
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
	vp := Viewport.Get(a.node.Super().AsNode())
	if vp == Viewport.Nil {
		return false
	}
	return vp.GuiGetHoveredControl() != Control.Nil
}

func (a *App) teardownFromSceneExit() {
	if a.destroyed {
		return
	}
	a.destroyed = true
	a.host.sceneShuttingDown = true
	if a.themeFx != nil {
		a.themeFx.Destroy()
		a.themeFx = nil
	}
	if a.rootRef != nil {
		a.rootRef.Destroy()
		a.rootRef = nil
	}
	if a.node != nil {
		a.node.app = nil
	}
}

// Destroy tears down the mounted reactive UI tree, effects, and UIRootNode cleanly.
// Safe and idempotent even if called after startup.Scene() has already exited.
func (a *App) Destroy() {
	if a.destroyed {
		return
	}
	a.destroyed = true
	if a.themeFx != nil {
		a.themeFx.Destroy()
		a.themeFx = nil
	}
	if a.rootRef != nil {
		a.rootRef.Destroy()
		a.rootRef = nil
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
