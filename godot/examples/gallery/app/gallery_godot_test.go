package app_test

import (
	"strings"
	"testing"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/godot/examples/gallery/app"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"graphics.gd/classdb/BaseButton"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Engine"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/SceneTree"
	_ "graphics.gd/startup"
	"graphics.gd/variant/Callable"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
)

type galleryFatalSentinel struct{}

type galleryChannelTB struct {
	*testing.T
	calls chan<- func(*testing.T)
}

func (c *galleryChannelTB) Fatal(args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Fatal(args...) }
	panic(galleryFatalSentinel{})
}

func (c *galleryChannelTB) Fatalf(format string, args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Fatalf(format, args...) }
	panic(galleryFatalSentinel{})
}

func runGalleryOnMain(t *testing.T, fn func(t testing.TB)) {
	t.Helper()
	calls := make(chan func(*testing.T), 8)
	Callable.Defer(Callable.New(func() {
		defer close(calls)
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(galleryFatalSentinel); !ok {
					panic(r)
				}
			}
		}()
		fn(&galleryChannelTB{T: t, calls: calls})
	}))
	for call := range calls {
		call(t)
	}
}

func TestGalleryFullMountThemeSwitchTabsPortalVisibilityCrashRecoveryAndCleanTeardown(t *testing.T) {
	runGalleryOnMain(t, func(t testing.TB) {
		tree, ok := Object.As[SceneTree.Instance](Engine.GetMainLoop())
		if !ok {
			t.Fatal("gallery integration test requires Godot 4.8 SceneTree headless runner")
		}

		stage := Control.New()
		stage.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
		tree.Root().AsNode().AddChild(stage.AsNode())
		stage.SetSize(Vector2.XY{X: 1440, Y: 860})
		defer func() {
			tree.Root().AsNode().RemoveChild(stage.AsNode())
			stage.AsNode().QueueFree()
		}()

		srt := godot.NewRuntime()
		themeSig := schema.NewThemeSignal(srt, style.DarkTokens())
		toastSvc := tkit.NewToastService(srt)

		gxApp := godot.MountApp(stage, app.BuildGalleryRoot(srt), godot.MountOptions{
			Runtime:  srt,
			ThemeSig: themeSig,
			Bindings: []runtime.Binding{
				app.ThemeControllerToken.Bind(themeSig),
				tkit.ToastToken.Bind(toastSvc),
			},
		})

		// Mounting the entire Gallery (including 100,000-row TVirtualList + TTable + 4 TTabPanels)
		// MUST allocate < 250 real Godot nodes thanks to TVirtualList pooling!
		if live := gxApp.Host().LiveNodes(); live == 0 || live > 250 {
			t.Fatalf("unexpected live Godot node count for 100k-row Gallery: got %d (want 1..250)", live)
		}

		// Gallery root shell (<Panel expand="both"> inside non-Container GXContent) MUST stretch
		// to the full 1440x860 viewport rather than shrinking to minimum size at (0, 0).
		shellID, ok := gxApp.Host().FindByTestID("gallery-root")
		if !ok {
			t.Fatal("missing gallery-root")
		}
		shellRect := gxApp.Host().GlobalRect(shellID)
		if shellRect.Size.X < 1400 || shellRect.Size.Y < 800 {
			t.Fatalf("expected gallery-root to fill 1440x860 viewport, got rect=%+v", shellRect)
		}

		// Open Settings Modal (TDialog) and verify tdialog-backdrop fills the viewport.
		openModalBtnID, ok := gxApp.Host().FindByTestID("btn-open-modal")
		if !ok {
			t.Fatal("missing btn-open-modal")
		}
		openModalBtnNode, _ := gxApp.Host().NodeOf(openModalBtnID)
		Object.Call(openModalBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		backdropID, ok := gxApp.Host().FindByTestID("tdialog-backdrop")
		if !ok {
			t.Fatal("missing tdialog-backdrop")
		}
		backdropRect := gxApp.Host().GlobalRect(backdropID)
		if backdropRect.Size.X < 1400 || backdropRect.Size.Y < 800 {
			t.Fatalf("expected tdialog-backdrop to fill 1440x860 viewport, got rect=%+v", backdropRect)
		}
		// Force synchronous C++ Container child sorting on backdrop -> CenterContainer so we can
		// verify tdialog-card is centered in the viewport rather than stuck at (0, 0) top-left.
		if backdropNode, ok := gxApp.Host().NodeOf(backdropID); ok {
			Object.Call(backdropNode, "notification", 51) // Container.NOTIFICATION_SORT_CHILDREN
			if backdropNode.GetChildCount() > 0 {
				Object.Call(backdropNode.GetChild(0), "notification", 51)
			}
		}
		dlgCardID, ok := gxApp.Host().FindByTestID("tdialog-card")
		if !ok {
			t.Fatal("missing tdialog-card")
		}
		dlgRect := gxApp.Host().GlobalRect(dlgCardID)
		if dlgRect.Pos.X < 200 || dlgRect.Pos.Y < 150 {
			t.Fatalf("expected centered tdialog-card inside 1440x860 viewport, got top-left pos=%+v (rect=%+v)", dlgRect.Pos, dlgRect)
		}
		closeModalBtnID, ok := gxApp.Host().FindByTestID("tdialog-close")
		if !ok {
			t.Fatal("missing tdialog-close")
		}
		closeModalBtnNode, _ := gxApp.Host().NodeOf(closeModalBtnID)
		Object.Call(closeModalBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		// Open the TSelect <Portal> dropdown inside the "controls" tab, then switch tabs to verify
		// Gap A: hiding the owning tab panel immediately marks the physical portal node in OverlayRoot invisible!
		selRootID, ok := gxApp.Host().FindByTestID("gallery-select-backend")
		if !ok {
			t.Fatal("missing gallery-select-backend")
		}
		selRootNode, _ := gxApp.Host().NodeOf(selRootID)
		if selRootNode.GetChildCount() == 0 {
			t.Fatal("expected trigger button child inside gallery-select-backend")
		}
		Object.Call(selRootNode.GetChild(0), "emit_signal", "pressed")
		gxApp.Flush()

		popupID, ok := gxApp.Host().FindByTestID("tselect-popup")
		if !ok {
			t.Fatal("expected tselect-popup mounted inside OverlayRoot (GXPopovers)")
		}
		popupNode, _ := gxApp.Host().NodeOf(popupID)
		popupCtrl, _ := Object.As[Control.Instance](popupNode)
		if !popupCtrl.AsCanvasItem().Visible() {
			t.Fatal("expected open tselect-popup visible while 'controls' tab is active")
		}

		// Switch to "tab-data" -> "controls" TTabPanel becomes hidden=true -> open <Portal> in OverlayRoot MUST become hidden!
		tabDataID, ok := gxApp.Host().FindByTestID("tab-data")
		if !ok {
			t.Fatal("missing tab-data")
		}
		tabDataNode, _ := gxApp.Host().NodeOf(tabDataID)
		Object.Call(tabDataNode, "emit_signal", "pressed")
		gxApp.Flush()

		if popupCtrl.AsCanvasItem().Visible() {
			t.Fatal("expected open <Portal> inside hidden 'controls' tab to be hidden (Visible == false) in OverlayRoot")
		}

		// Switch back to "tab-controls" -> open <Portal> in OverlayRoot MUST restore Visible == true!
		tabControlsID, ok := gxApp.Host().FindByTestID("tab-controls")
		if !ok {
			t.Fatal("missing tab-controls")
		}
		tabControlsNode, _ := gxApp.Host().NodeOf(tabControlsID)
		Object.Call(tabControlsNode, "emit_signal", "pressed")
		gxApp.Flush()

		if !popupCtrl.AsCanvasItem().Visible() {
			t.Fatal("expected <Portal> in OverlayRoot to restore Visible == true when 'controls' tab reactivates")
		}

		// Close TSelect dropdown cleanly before exercising imperative OpenOverlay, C++ Tween & remaining tabs.
		Object.Call(selRootNode.GetChild(0), "emit_signal", "pressed")
		gxApp.Flush()

		// Exercise native C++ Pulse Tween micro-interaction and imperative OpenOverlay[string] typed result flow.
		pulseBtnID, ok := gxApp.Host().FindByTestID("btn-pulse-tween")
		if !ok {
			t.Fatal("missing btn-pulse-tween")
		}
		pulseBtnNode, _ := gxApp.Host().NodeOf(pulseBtnID)
		Object.Call(pulseBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		openOvBtnID, ok := gxApp.Host().FindByTestID("btn-imperative-overlay")
		if !ok {
			t.Fatal("missing btn-imperative-overlay")
		}
		openOvBtnNode, _ := gxApp.Host().NodeOf(openOvBtnID)
		Object.Call(openOvBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		acceptBtnID, ok := gxApp.Host().FindByTestID("confirm-overlay-accept")
		if !ok {
			t.Fatal("expected imperative OpenOverlay dialog confirm-overlay-accept mounted")
		}
		acceptBtnNode, _ := gxApp.Host().NodeOf(acceptBtnID)
		Object.Call(acceptBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		resLblID, ok := gxApp.Host().FindByTestID("lbl-overlay-result")
		if !ok {
			t.Fatal("missing lbl-overlay-result")
		}
		resLblNode, _ := gxApp.Host().NodeOf(resLblID)
		if lbl, ok := Object.As[Label.Instance](resLblNode); !ok || !strings.Contains(lbl.Text(), "deployed:Asteroid Alpha") {
			t.Fatalf("expected typed OpenOverlay result 'deployed:Asteroid Alpha', got %q", lbl.Text())
		}

		// Switch themes via themeSig -> LightTokens -> DarkTokens.
		themeSig.Set(style.LightTokens())
		gxApp.Flush()
		themeSig.Set(style.DarkTokens())
		gxApp.Flush()

		// Switch tabs by firing real Godot BaseButton press on tab-data, tab-hierarchy & tab-richtext!
		for _, tabTestID := range []string{"tab-data", "tab-hierarchy", "tab-richtext"} {
			tabID, ok := gxApp.Host().FindByTestID(tabTestID)
			if !ok {
				t.Fatalf("missing gallery tab %q", tabTestID)
			}
			tabNode, _ := gxApp.Host().NodeOf(tabID)
			if bb, ok := Object.As[BaseButton.Instance](tabNode); ok {
				Object.Call(bb, "emit_signal", "pressed")
				gxApp.Flush()
			}
		}

		// Trigger isolated crash inside TErrorBoundary and recover cleanly!
		crashBtnID, ok := gxApp.Host().FindByTestID("btn-trigger-crash")
		if !ok {
			t.Fatal("missing btn-trigger-crash")
		}
		crashBtnNode, _ := gxApp.Host().NodeOf(crashBtnID)
		Object.Call(crashBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		if _, ok := gxApp.Host().FindByTestID("crashable-label"); ok {
			t.Fatal("expected faulted subtree torn down by TErrorBoundary")
		}
		recoverBtnID, ok := gxApp.Host().FindByTestID("btn-recover-crash")
		if !ok {
			t.Fatal("expected recovery fallback button mounted")
		}
		recoverBtnNode, _ := gxApp.Host().NodeOf(recoverBtnID)
		Object.Call(recoverBtnNode, "emit_signal", "pressed")
		gxApp.Flush()

		if _, ok := gxApp.Host().FindByTestID("crashable-label"); !ok {
			t.Fatal("expected TErrorBoundary reset() to remount healthy child subtree")
		}

		appRootObjID := Object.Instance(gxApp.Control().AsObject()).ID()
		gxApp.Destroy()
		if gxApp.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host nodes after Gallery Destroy", gxApp.Host().LiveNodes())
		}
		if stage.AsNode().GetChildCount() != 0 {
			t.Fatal("expected Gallery root detached from stage")
		}
		if inst := appRootObjID.Instance(); inst != Object.Nil {
			if c, ok := Object.As[Control.Instance](inst); !ok || !c.AsNode().IsQueuedForDeletion() {
				t.Fatal("expected Gallery root freed or queued for C++ deletion")
			}
		}
	})
}
