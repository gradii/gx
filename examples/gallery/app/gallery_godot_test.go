package app_test

import (
	"os"
	"path/filepath"
	stdruntime "runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/examples/gallery/app"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"graphics.gd/classdb/BaseButton"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Engine"
	"graphics.gd/classdb/Input"
	"graphics.gd/classdb/InputEventMouseButton"
	"graphics.gd/classdb/InputEventMouseMotion"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/SceneTree"
	_ "graphics.gd/startup"
	"graphics.gd/variant/Callable"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
	"graphics.gd/variant/Vector2i"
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

func isLoadedInGodotGalleryHost() bool {
	if stdruntime.GOOS == "js" {
		return false
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-buildmode" && s.Value == "c-shared" {
				return true
			}
		}
	}
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	base := strings.ToLower(filepath.Base(exe))
	if strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe") {
		return false
	}
	return strings.Contains(base, "godot")
}

func runGalleryOnMain(t *testing.T, fn func(t testing.TB)) {
	t.Helper()
	if !isLoadedInGodotGalleryHost() {
		t.Skip("skipping Godot 4.8 gallery integration test outside c-shared Godot host (run bash examples/scripts/gd-test.sh)")
	}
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

func mustFindTestID(t testing.TB, h *godot.Host, testID string) runtime.NodeID {
	t.Helper()
	id, ok := h.FindByTestID(testID)
	if !ok {
		t.Fatalf("missing testID %q", testID)
	}
	return id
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

		// Mounting the entire 5-tab composed Gallery (11 separate .gx & Pure-Go components + 100k-row TVirtualList)
		// MUST allocate < 450 real Godot nodes thanks to TVirtualList pooling!
		if live := gxApp.Host().LiveNodes(); live == 0 || live > 450 {
			t.Fatalf("unexpected live Godot node count for 100k-row Gallery: got %d (want 1..450)", live)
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

		// Verify subtree hover tooltip over a MOUSE_FILTER_STOP child Button (btn-hover-tooltip inside TTooltip):
		hoverBtnID, ok := gxApp.Host().FindByTestID("btn-hover-tooltip")
		if !ok {
			t.Fatal("missing btn-hover-tooltip")
		}
		hoverBtnNode, _ := gxApp.Host().NodeOf(hoverBtnID)
		hoverBtnCtrl, _ := Object.As[Control.Instance](hoverBtnNode)
		gxApp.Host().SyncHoveredControl(hoverBtnCtrl)
		gxApp.Flush()

		tipCardID, ok := gxApp.Host().FindByTestID("ttooltip-card")
		if !ok {
			t.Fatal("expected ttooltip-card mounted when hovering child Button inside TTooltip")
		}
		tipCardNode, _ := gxApp.Host().NodeOf(tipCardID)
		if tipCardCtrl, ok := Object.As[Control.Instance](tipCardNode); !ok || tipCardCtrl.MouseFilter() != Control.MouseFilterIgnore {
			t.Fatal("expected ttooltip-card MouseFilterIgnore to prevent self-occlusion hover flicker")
		}
		gxApp.Host().SyncHoveredControl(Control.Nil)
		gxApp.Flush()

		// Switch themes via themeSig -> LightTokens -> DarkTokens.
		themeSig.Set(style.LightTokens())
		gxApp.Flush()
		themeSig.Set(style.DarkTokens())
		gxApp.Flush()

		// Exercise Portals & C++ Choreography tab: teleport live stateful-pod across Bay A -> Bay B -> Bay A!
		tabPortalsID, ok := gxApp.Host().FindByTestID("tab-portals")
		if !ok {
			t.Fatal("missing tab-portals")
		}
		if tabPortalsNode, ok := gxApp.Host().NodeOf(tabPortalsID); ok {
			Object.Call(tabPortalsNode, "emit_signal", "pressed")
			gxApp.Flush()
		}
		podID, ok := gxApp.Host().FindByTestID("stateful-pod")
		bayAID, okA := gxApp.Host().FindByTestID("pod-bay-a")
		bayBID, okB := gxApp.Host().FindByTestID("pod-bay-b")
		if !ok || !okA || !okB {
			t.Fatal("missing stateful-pod or pod bays in tab-portals")
		}
		if !gxApp.Host().ContainsNode(bayAID, podID) {
			t.Fatal("expected stateful-pod initially docked inside pod-bay-a")
		}
		if toBayBNode, ok := gxApp.Host().NodeOf(mustFindTestID(t, gxApp.Host(), "btn-pod-bay-b")); ok {
			Object.Call(toBayBNode, "emit_signal", "pressed")
			gxApp.Flush()
		}
		if !gxApp.Host().ContainsNode(bayBID, podID) || gxApp.Host().ContainsNode(bayAID, podID) {
			t.Fatal("expected NodePortal to reparent live stateful-pod into pod-bay-b")
		}
		if toBayANode, ok := gxApp.Host().NodeOf(mustFindTestID(t, gxApp.Host(), "btn-pod-bay-a")); ok {
			Object.Call(toBayANode, "emit_signal", "pressed")
			gxApp.Flush()
		}
		if !gxApp.Host().ContainsNode(bayAID, podID) {
			t.Fatal("expected NodePortal detach to restore live stateful-pod back into pod-bay-a")
		}
		if spawnChipNode, ok := gxApp.Host().NodeOf(mustFindTestID(t, gxApp.Host(), "btn-spawn-chip")); ok {
			Object.Call(spawnChipNode, "emit_signal", "pressed")
			gxApp.Flush()
		}
		if detailedTplNode, ok := gxApp.Host().NodeOf(mustFindTestID(t, gxApp.Host(), "btn-tpl-detailed")); ok {
			Object.Call(detailedTplNode, "emit_signal", "pressed")
			gxApp.Flush()
		}

		// Exercise CommandPalette component (open via header button, verify search input mounted, close modal)
		if openPalNode, ok := gxApp.Host().NodeOf(mustFindTestID(t, gxApp.Host(), "btn-open-palette")); ok {
			Object.Call(openPalNode, "emit_signal", "pressed")
			gxApp.Flush()
		}
		if _, ok := gxApp.Host().FindByTestID("cmd-palette-input"); !ok {
			t.Fatal("expected CommandPalette cmd-palette-input mounted when palette opened")
		}
		if palCloseNode, ok := gxApp.Host().NodeOf(mustFindTestID(t, gxApp.Host(), "tdialog-close")); ok {
			Object.Call(palCloseNode, "emit_signal", "pressed")
			gxApp.Flush()
		}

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

// TestGalleryLiveMouseClickTabsWithoutManualFlush verifies real user mouse interaction
// across all 5 TTabs buttons and clickable KPI StatCard tiles using Viewport.PushInput
// (motion + left button press + real Godot frame tick + left button release, WITHOUT
// calling gxApp.Flush() manually) when mounted detached via SceneTree.Add as in main.go.
func TestGalleryLiveMouseClickTabsWithoutManualFlush(t *testing.T) {
	var (
		tree    SceneTree.Instance
		gxApp   *godot.App
		onFrame Callable.Function
		armed   bool
		doneCh  = make(chan struct{}, 1)
	)
	stepFrames := func(n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			runGalleryOnMain(t, func(_ testing.TB) {
				armed = true
			})
			select {
			case <-doneCh:
			case <-time.After(5 * time.Second):
				t.Fatalf("timed out waiting for Godot process frame %d/%d", i+1, n)
			}
		}
	}

	runGalleryOnMain(t, func(tb testing.TB) {
		var ok bool
		tree, ok = Object.As[SceneTree.Instance](Engine.GetMainLoop())
		if !ok {
			tb.Fatal("requires Godot 4.8 SceneTree")
		}
		tree.Root().SetSize(Vector2i.XY{X: 1440, Y: 860})
		onFrame = Callable.New(func() {
			if armed {
				armed = false
				select {
				case doneCh <- struct{}{}:
				default:
				}
			}
		})
		Object.Call(tree, "connect", "process_frame", onFrame)

		srt := godot.NewRuntime()
		themeSig := schema.NewThemeSignal(srt, style.DarkTokens())
		toastSvc := tkit.NewToastService(srt)

		gxApp = godot.MountApp(Control.Nil, app.BuildGalleryRoot(srt), godot.MountOptions{
			Runtime:  srt,
			ThemeSig: themeSig,
			Bindings: []runtime.Binding{
				app.ThemeControllerToken.Bind(themeSig),
				tkit.ToastToken.Bind(toastSvc),
			},
		})
		SceneTree.Add(gxApp.RootNode())
	})
	defer func() {
		runGalleryOnMain(t, func(_ testing.TB) {
			Object.Call(tree, "disconnect", "process_frame", onFrame)
			if gxApp != nil {
				gxApp.Destroy()
			}
		})
	}()

	stepFrames(2)

	realClickTestID := func(clickTestID string) {
		t.Helper()
		var center Vector2.XY
		runGalleryOnMain(t, func(tb testing.TB) {
			id := mustFindTestID(tb, gxApp.Host(), clickTestID)
			r := gxApp.Host().GlobalRect(id)
			if r.Size.X <= 0 || r.Size.Y <= 0 {
				tb.Fatalf("expected non-empty hit rect for %q, got %+v", clickTestID, r)
			}
			center = Vector2.XY{
				X: Float.X(r.Pos.X + r.Size.X*0.5),
				Y: Float.X(r.Pos.Y + r.Size.Y*0.5),
			}
			vp := tree.Root().AsViewport()
			mm := InputEventMouseMotion.New()
			mm.AsInputEventMouse().SetPosition(center)
			mm.AsInputEventMouse().SetGlobalPosition(center)
			vp.MoreArgs().PushInput(mm.AsInputEvent(), false)

			down := InputEventMouseButton.New()
			down.SetButtonIndex(Input.MouseButtonLeft)
			down.SetPressed(true)
			down.AsInputEventMouse().SetButtonMask(Input.MouseButtonMaskLeft)
			down.AsInputEventMouse().SetPosition(center)
			down.AsInputEventMouse().SetGlobalPosition(center)
			vp.MoreArgs().PushInput(down.AsInputEvent(), false)
		})
		stepFrames(1)
		runGalleryOnMain(t, func(_ testing.TB) {
			vp := tree.Root().AsViewport()
			up := InputEventMouseButton.New()
			up.SetButtonIndex(Input.MouseButtonLeft)
			up.SetPressed(false)
			up.AsInputEventMouse().SetPosition(center)
			up.AsInputEventMouse().SetGlobalPosition(center)
			vp.MoreArgs().PushInput(up.AsInputEvent(), false)
		})
		stepFrames(2)
	}

	assertVisibleInTree := func(visibleID, hiddenID string) {
		t.Helper()
		runGalleryOnMain(t, func(tb testing.TB) {
			vid := mustFindTestID(tb, gxApp.Host(), visibleID)
			vn, _ := gxApp.Host().NodeOf(vid)
			vc, _ := Object.As[Control.Instance](vn)
			vRect := gxApp.Host().GlobalRect(vid)
			if !vc.AsCanvasItem().IsVisibleInTree() || vRect.Size.X <= 0 || vRect.Size.Y <= 0 {
				tb.Fatalf("expected %q visible in tree with non-zero size after tab click, got visInTree=%v rect=%+v",
					visibleID, vc.AsCanvasItem().IsVisibleInTree(), vRect)
			}

			hid := mustFindTestID(tb, gxApp.Host(), hiddenID)
			hn, _ := gxApp.Host().NodeOf(hid)
			hc, _ := Object.As[Control.Instance](hn)
			if hc.AsCanvasItem().IsVisibleInTree() {
				tb.Fatalf("expected inactive tab node %q hidden in tree, got IsVisibleInTree()==true", hiddenID)
			}
		})
	}

	// Click through all 5 TTab buttons + KPI StatCard tile using real mouse events:
	realClickTestID("tab-portals")
	assertVisibleInTree("stateful-pod", "gallery-input-name")
	assertVisibleInTree("diag-template-outlet", "gallery-input-name")

	realClickTestID("tab-data")
	assertVisibleInTree("tvirtuallist-scroll", "stateful-pod")

	realClickTestID("tab-hierarchy")
	assertVisibleInTree("task-board-add-btn", "tvirtuallist-scroll")

	realClickTestID("tab-richtext")
	assertVisibleInTree("btn-trigger-crash", "task-board-add-btn")

	realClickTestID("tab-controls")
	assertVisibleInTree("gallery-input-name", "btn-trigger-crash")

	// Clicking the KPI StatCard ("MISSION CHECKLIST") must also switch TTabs to "hierarchy":
	realClickTestID("kpi-card-tasks")
	assertVisibleInTree("task-board-add-btn", "gallery-input-name")
}
