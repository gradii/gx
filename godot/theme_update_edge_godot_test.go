package godot_test

import (
	"strings"
	"testing"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Image"
	"graphics.gd/classdb/ImageTexture"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/StyleBoxFlat"
	"graphics.gd/classdb/StyleBoxTexture"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Object"
)

func TestGodotThemeUpdateEmptyBatchesAndCacheHitsDoNotNotify(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		cache := godot.NewThemeCache(Theme.Nil, style.DarkTokens())
		changes := 0
		cache.Theme().AsResource().OnChanged(func() { changes++ })
		obj := Object.Instance(cache.Theme().AsObject())
		cache.BeginUpdate()
		cache.BeginUpdate()
		cache.EndUpdate()
		if !obj.SignalsBlocked() || changes != 0 {
			t.Fatal("inner empty batch restored outer signals prematurely")
		}
		cache.EndUpdate()
		if obj.SignalsBlocked() || changes != 0 {
			t.Fatal("empty batch emitted or blocked signals")
		}
		cls := style.NewClass("update-edge.hit", style.PaddingAll(4))
		cache.BeginUpdate()
		cache.BeginUpdate()
		name, _ := cache.ResolveVariation(runtime.BasePanel, []*style.Class{cls})
		cache.EndUpdate()
		if changes != 0 || !obj.SignalsBlocked() {
			t.Fatal("inner mutation batch notified before outer completion")
		}
		cache.EndUpdate()
		if changes != 1 || obj.SignalsBlocked() {
			t.Fatal("outer mutation batch failed to notify once")
		}
		cache.BeginUpdate()
		hit, _ := cache.ResolveVariation(runtime.BasePanel, []*style.Class{cls})
		cache.EndUpdate()
		if hit != name || cache.VariationCount() != 1 || changes != 1 {
			t.Fatal("cache hit changed or recompiled the theme")
		}
	})
}

func TestGodotThemeUpdateUnbalancedEndDoesNotPoisonFollowingBatch(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		cache := godot.NewThemeCache(Theme.Nil, style.DarkTokens())
		var failure any
		func() { defer func() { failure = recover() }(); cache.EndUpdate() }()
		message, ok := failure.(string)
		if !ok || !strings.Contains(message, "EndUpdate without BeginUpdate") {
			t.Fatalf("unexpected unmatched-end failure: %v", failure)
		}
		changes := 0
		cache.Theme().AsResource().OnChanged(func() { changes++ })
		cache.BeginUpdate()
		cache.SetTokens(style.LightTokens())
		cache.EndUpdate()
		if changes != 1 || Object.Instance(cache.Theme().AsObject()).SignalsBlocked() {
			t.Fatal("unbalanced end poisoned the following valid batch")
		}
	})
}

func TestGodotThemeUpdateCustomTokenInPlaceMutationRecolors(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		key := style.RegisterColorToken("test.theme-update.custom", style.RGB(1, 2, 3))
		tokens := style.DarkTokens().WithCustom(key, style.RGB(10, 20, 30))
		cache := godot.NewThemeCache(Theme.Nil, tokens)
		name, _ := cache.ResolveVariation(runtime.BasePanel, []*style.Class{style.NewClass("update-edge.custom", style.BgToken(key))})
		box, ok := Object.As[StyleBoxFlat.Instance](cache.Theme().GetStylebox("panel", name))
		if !ok || !colorNear(box.BgColor(), toGDColorTest(style.RGB(10, 20, 30))) {
			t.Fatal("custom token did not color the initial style")
		}
		changes := 0
		cache.Theme().AsResource().OnChanged(func() { changes++ })
		tokens.Custom[key] = style.RGB(200, 210, 220)
		cache.SetTokens(tokens)
		if changes != 1 || !colorNear(box.BgColor(), toGDColorTest(style.RGB(200, 210, 220))) {
			t.Fatal("in-place custom token mutation was skipped")
		}
	})
}

func TestGodotThemeUpdateTextureReplacementRestoresOldAndNewSignals(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		name := "unblocked"
		if blocked {
			name = "caller-blocked"
		}
		t.Run(name, func(t *testing.T) {
			runOnMain(t, func(t testing.TB) {
				cache := godot.NewThemeCache(Theme.Nil, style.DarkTokens())
				variation, _ := cache.ResolveVariation(runtime.BasePanel, []*style.Class{style.NewClass("update-edge.texture", style.NineSlice("frame"))})
				old := Object.Instance(cache.Theme().AsObject())
				old.SetSignalsBlocked(blocked)
				image := Image.CreateEmpty(16, 16, false, Image.FormatRgba8)
				texture := ImageTexture.CreateFromImage(image).AsTexture2D()
				resolver := &testNineSliceResolver{slices: map[string]nineSliceEntry{"frame": {tex: texture, border: style.InsetsAll(2)}}}
				cache.BeginUpdate()
				cache.SetTextures(resolver)
				current := Object.Instance(cache.Theme().AsObject())
				if old.ID() == current.ID() || !old.SignalsBlocked() || !current.SignalsBlocked() {
					t.Fatal("replacement failed to keep old and new themes blocked until outer EndUpdate")
				}
				changes := 0
				cache.Theme().AsResource().OnChanged(func() { changes++ })
				cache.EndUpdate()
				if changes != 1 || current.SignalsBlocked() || old.SignalsBlocked() != blocked {
					t.Fatal("replacement failed to restore old/new signal delivery")
				}
				if _, ok := Object.As[StyleBoxTexture.Instance](cache.Theme().GetStylebox("panel", variation)); !ok {
					t.Fatal("texture replacement failed to rebuild cached styles")
				}
				old.SetSignalsBlocked(false)
			})
		})
	}
}

func TestGodotShowPreservesEditedNativeDraftAcrossHiding(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		stage := mountStage(t, requireSceneTree(t))
		rt := godot.NewRuntime()
		on := rt.NewSignal(true)
		app := godot.MountApp(stage, ui.Show(on, ui.LineEdit().Text("initial").TestID("draft")), godot.MountOptions{Runtime: rt})
		defer app.Destroy()
		id, ok := app.Host().FindByTestID("draft")
		if !ok {
			t.Fatal("missing native draft")
		}
		node, _ := app.Host().NodeOf(id)
		edit, _ := Object.As[LineEdit.Instance](node)
		control, _ := Object.As[Control.Instance](node)
		objectID := Object.Instance(node.AsObject()).ID()
		edit.SetText("unsaved native draft")
		for i := 0; i < 3; i++ {
			on.Set(false)
			app.Flush()
			if control.AsCanvasItem().IsVisibleInTree() {
				t.Fatal("closed native draft remained visible")
			}
			on.Set(true)
			app.Flush()
		}
		current, _ := app.Host().FindByTestID("draft")
		node, _ = app.Host().NodeOf(current)
		if current != id || Object.Instance(node.AsObject()).ID() != objectID || edit.Text() != "unsaved native draft" {
			t.Fatal("show recreated the native editor or reset its draft")
		}
	})
}
