package app_test

import (
	"testing"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/godot/examples/gallery/app"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"graphics.gd/classdb/BaseButton"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Engine"
	"graphics.gd/classdb/SceneTree"
	_ "graphics.gd/startup"
	"graphics.gd/variant/Object"
)

func TestGalleryFullMountThemeSwitchTabs100kVirtualAndCleanTeardown(t *testing.T) {
	tree, ok := Object.As[SceneTree.Instance](Engine.GetMainLoop())
	if !ok {
		t.Fatal("gallery integration test requires Godot 4.7 SceneTree runner (gd test)")
	}

	stage := Control.New()
	stage.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
	tree.Root().AsNode().AddChild(stage.AsNode())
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
		Bindings: []rt.Binding{
			app.ThemeControllerToken.Bind(themeSig),
			tkit.ToastToken.Bind(toastSvc),
		},
	})

	// Mounting the entire Gallery (including 100,000-row TVirtualList + TTable + 4 TTabPanels)
	// MUST allocate < 250 real Godot nodes thanks to TVirtualList pooling!
	if live := gxApp.Host().LiveNodes(); live == 0 || live > 250 {
		t.Fatalf("unexpected live Godot node count for 100k-row Gallery: got %d (want 1..250)", live)
	}

	// Switch themes via themeSig -> LightTokens -> DarkTokens
	themeSig.Set(style.LightTokens())
	gxApp.Flush()
	themeSig.Set(style.DarkTokens())
	gxApp.Flush()

	// Switch tabs by firing real Godot BaseButton press on tab-data & tab-richtext!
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

	appRootNode := gxApp.Control().AsNode()
	gxApp.Destroy()
	if gxApp.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host nodes after Gallery Destroy", gxApp.Host().LiveNodes())
	}
	if stage.AsNode().GetChildCount() != 0 || !appRootNode.IsQueuedForDeletion() {
		t.Fatal("expected Gallery root detached and queued for C++ deletion")
	}
}
