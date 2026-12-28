package godot_test

import (
	"testing"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Object"
)

type noopTextureResolver struct{}

func (noopTextureResolver) ResolveTexture(string) (Texture2D.Instance, bool) {
	return Texture2D.Nil, false
}

func TestThemeCacheNilAndZeroValueSafe(t *testing.T) {
	var nilCache *godot.ThemeCache
	nilCache.BeginUpdate()
	nilCache.EndUpdate()
	nilCache.SetTokens(style.LightTokens())
	nilCache.SetBaseTheme(Theme.Nil)
	nilCache.SetTextures(noopTextureResolver{})

	var zero godot.ThemeCache
	zero.BeginUpdate()
	zero.EndUpdate()
	zero.SetTokens(style.LightTokens())
	zero.SetBaseTheme(Theme.Nil)
	zero.SetTextures(noopTextureResolver{})
}

func TestGodotThemeUpdatesCoalesceMountFlushAndNestedMutations(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		stage := mountStage(t, requireSceneTree(t))
		cache := godot.NewThemeCache(Theme.Nil, style.DarkTokens())
		changes := 0
		cache.Theme().AsResource().OnChanged(func() { changes++ })
		colorA := style.NewClass("batch.a", style.BgToken(style.TokenSurfaceCard), style.PaddingAll(8))
		colorB := style.NewClass("batch.b", style.BgToken(style.TokenSurfaceElevated), style.PaddingAll(10))
		rt := godot.NewRuntime()
		tokens := schema.NewThemeSignal(rt, style.DarkTokens())
		app := godot.MountApp(stage, ui.VBox(ui.Panel(ui.Label("a")).Class(colorA), ui.Panel(ui.Label("b")).Class(colorB)),
			godot.MountOptions{Runtime: rt, ThemeSig: tokens, HostOptions: godot.HostOptions{ThemeCache: cache}})
		defer app.Destroy()
		obj := Object.Instance(cache.Theme().AsObject())
		if changes != 1 || obj.SignalsBlocked() {
			t.Fatalf("mount changes=%d blocked=%v", changes, obj.SignalsBlocked())
		}
		tokens.Set(style.LightTokens())
		app.Flush()
		if changes != 2 || obj.SignalsBlocked() {
			t.Fatalf("flush changes=%d blocked=%v", changes, obj.SignalsBlocked())
		}
		cache.SetTokens(style.LightTokens())
		if changes != 2 {
			t.Fatal("unchanged tokens emitted a theme update")
		}
		gold := style.RegisterColorToken("$test.batch.gold", style.Hex(0xFFD700))
		customA := style.LightTokens().WithCustom(gold, style.Hex(0x112233))
		cache.SetTokens(customA)
		if changes != 3 {
			t.Fatalf("custom token update changes=%d, want 3", changes)
		}
		cache.SetTokens(style.LightTokens().WithCustom(gold, style.Hex(0x112233)))
		if changes != 3 {
			t.Fatal("unchanged custom tokens emitted a theme update")
		}
		customA.Custom[gold] = style.Hex(0x445566)
		cache.SetTokens(customA)
		if changes != 4 {
			t.Fatalf("mutated custom token map did not emit update: changes=%d, want 4", changes)
		}
		cache.BeginUpdate()
		cache.EndUpdate()
		if changes != 4 || obj.SignalsBlocked() {
			t.Fatalf("no-op batch emitted update or stayed blocked: changes=%d blocked=%v", changes, obj.SignalsBlocked())
		}
		// Cache-hit ResolveVariation must not mark dirty or emit a theme notification.
		cache.ResolveVariation(runtime.BasePanel, []*style.Class{colorA})
		if changes != 4 {
			t.Fatalf("cache-hit ResolveVariation emitted update: changes=%d", changes)
		}
		// Unbalanced EndUpdate must panic.
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("EndUpdate without BeginUpdate did not panic")
				}
			}()
			cache.EndUpdate()
		}()
		cache.BeginUpdate()
		for _, name := range []string{"c", "d"} {
			cache.ResolveVariation(runtime.BaseButton, []*style.Class{style.NewClass(name, style.PaddingAll(4))})
		}
		cache.EndUpdate()
		if changes != 5 || obj.SignalsBlocked() {
			t.Fatalf("nested changes=%d blocked=%v", changes, obj.SignalsBlocked())
		}
		func() {
			defer func() { _ = recover() }()
			cache.BeginUpdate()
			defer cache.EndUpdate()
			panic("interrupted update")
		}()
		if obj.SignalsBlocked() {
			t.Fatal("panic left theme signals blocked")
		}
		obj.SetSignalsBlocked(true)
		cache.SetTokens(style.DarkTokens())
		if !obj.SignalsBlocked() || changes != 5 {
			t.Fatal("batch failed to preserve caller-blocked signals")
		}
		obj.SetSignalsBlocked(false)
		cache.BeginUpdate()
		artist := Theme.New()
		artist.SetDefaultFontSize(19)
		app.Host().SetBaseTheme(artist)
		cache.EndUpdate()
		if Object.Instance(cache.Theme().AsObject()).SignalsBlocked() || obj.SignalsBlocked() {
			t.Fatal("replaced theme kept old or new signals blocked")
		}
		prevThemeObj := Object.Instance(cache.Theme().AsObject())
		cache.BeginUpdate()
		cache.SetTextures(noopTextureResolver{})
		cache.EndUpdate()
		if Object.Instance(cache.Theme().AsObject()).SignalsBlocked() || prevThemeObj.SignalsBlocked() {
			t.Fatal("SetTextures inside batch left old or new theme signals blocked")
		}
	})
}

func TestGodotThemeMountUnchangedCustomPaletteEmitsZeroChanges(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		stage := mountStage(t, requireSceneTree(t))
		gold := style.RegisterColorToken("$test.mount.gold", style.Hex(0xFFD700))
		tok := style.DarkTokens().WithCustom(gold, style.Hex(0x223344))
		cache := godot.NewThemeCache(Theme.Nil, tok)
		changes := 0
		cache.Theme().AsResource().OnChanged(func() { changes++ })
		rt := godot.NewRuntime()
		tokens := schema.NewThemeSignal(rt, tok)
		app := godot.MountApp(stage, ui.Label("plain"),
			godot.MountOptions{Runtime: rt, ThemeSig: tokens, HostOptions: godot.HostOptions{ThemeCache: cache}})
		defer app.Destroy()
		if changes != 0 {
			t.Fatalf("plain mount with unchanged custom palette emitted %d changes, want 0", changes)
		}
	})
}

func TestGodotShowPreservesDirectChildHiddenAndFocus(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		stage := mountStage(t, requireSceneTree(t))
		rt := godot.NewRuntime()
		open := rt.NewSignal(true)
		hideBox := rt.NewSignal(true)
		app := godot.MountApp(stage, ui.Show(open,
			ui.Label("secret").Hidden(true).TestID("gd-static-hidden"),
			ui.VBox(ui.Label("inner")).Hidden(hideBox).TestID("gd-box-hidden"),
			ui.LineEdit().TestID("gd-editor"),
		), godot.MountOptions{Runtime: rt})
		defer app.Destroy()

		host := app.Host()
		staticID, _ := host.FindByTestID("gd-static-hidden")
		boxID, _ := host.FindByTestID("gd-box-hidden")
		editorID, _ := host.FindByTestID("gd-editor")
		staticNode, _ := host.NodeOf(staticID)
		boxNode, _ := host.NodeOf(boxID)
		editorNode, _ := host.NodeOf(editorID)
		staticCtrl, _ := Object.As[Control.Instance](staticNode)
		boxCtrl, _ := Object.As[Control.Instance](boxNode)
		editorCtrl, _ := Object.As[Control.Instance](editorNode)
		editorLE, _ := Object.As[LineEdit.Instance](editorNode)

		if staticCtrl.AsCanvasItem().IsVisibleInTree() || boxCtrl.AsCanvasItem().IsVisibleInTree() || !editorCtrl.AsCanvasItem().IsVisibleInTree() {
			t.Fatal("native @show clobbered child hidden flags on initial mount")
		}
		editorLE.SetText("draft")
		host.Focus(editorID)
		open.Set(false)
		app.Flush()
		if host.HasFocus(editorID) || editorCtrl.AsCanvasItem().IsVisibleInTree() {
			t.Fatal("native @show kept focus or visibility when hidden")
		}
		open.Set(true)
		app.Flush()
		if staticCtrl.AsCanvasItem().IsVisibleInTree() || boxCtrl.AsCanvasItem().IsVisibleInTree() ||
			!editorCtrl.AsCanvasItem().IsVisibleInTree() || editorLE.Text() != "draft" {
			t.Fatal("native @show clobbered child hidden or lost editor text across toggle")
		}
	})
}

func TestGodotShowRetainsNativeNodesAndRefreshesHiddenText(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		stage := mountStage(t, requireSceneTree(t))
		rt := godot.NewRuntime()
		on := rt.NewSignal(true)
		text := rt.NewSignal("initial")
		reads := 0
		app := godot.MountApp(stage, ui.Show(on, ui.Text(func() string { reads++; return text.Get() }).TestID("kept")).Else(ui.Label("fallback").TestID("fallback")), godot.MountOptions{Runtime: rt})
		defer app.Destroy()
		host := app.Host()
		id, ok := host.FindByTestID("kept")
		if !ok {
			t.Fatal("missing retained native label")
		}
		node, _ := host.NodeOf(id)
		objectID := Object.Instance(node.AsObject()).ID()
		control, _ := Object.As[Control.Instance](node)
		on.Set(false)
		app.Flush()
		beforeReads := reads
		text.Set("latest")
		app.Flush()
		if reads != beforeReads || control.AsCanvasItem().IsVisibleInTree() {
			t.Fatal("hidden native show stayed active")
		}
		on.Set(true)
		app.Flush()
		current, _ := host.FindByTestID("kept")
		node, _ = host.NodeOf(current)
		label, _ := Object.As[Label.Instance](node)
		if current != id || Object.Instance(node.AsObject()).ID() != objectID || label.Text() != "latest" || !control.AsCanvasItem().IsVisibleInTree() {
			t.Fatal("native show recreated its label or exposed stale text")
		}
	})
}
