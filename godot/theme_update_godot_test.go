package godot_test

import (
	"testing"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Image"
	"graphics.gd/classdb/ImageTexture"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/StyleBoxFlat"
	"graphics.gd/classdb/StyleBoxTexture"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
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

func TestGodotThemeSharedCacheSetTexturesAndSingleNotificationOrder(t *testing.T) {
	if !isLoadedInGodotHost() {
		t.Skip("skipping Godot 4.8 SceneTree integration test outside c-shared Godot host (run bash examples/scripts/gd-test.sh)")
	}
	drainDeferred := func() {
		runOnMain(t, func(testing.TB) {})
	}

	var (
		stageID                    Object.ID
		shared                     *godot.ThemeCache
		appA, appB                 *godot.App
		tokA                       *signals.Signal[style.Tokens]
		lblAID, modalAID, panelAID runtime.NodeID
		lblBID                     runtime.NodeID
		notifsA                    int
	)
	ctrlOf := func(h *godot.Host, id runtime.NodeID) Control.Instance {
		n, _ := h.NodeOf(id)
		c, _ := Object.As[Control.Instance](n)
		return c
	}
	defer func() {
		runOnMain(t, func(t testing.TB) {
			if appB != nil {
				appB.Destroy()
			}
			if appA != nil {
				appA.Destroy()
			}
			if stageID != 0 {
				if inst := stageID.Instance(); inst != Object.Nil {
					if sc, ok := Object.As[Control.Instance](inst); ok {
						tree := requireSceneTree(t)
						tree.Root().AsNode().RemoveChild(sc.AsNode())
						sc.AsNode().QueueFree()
					}
				}
			}
		})
	}()

	// Mount two Apps sharing one ThemeCache on the main thread.
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := Control.New()
		stage.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
		tree.Root().AsNode().AddChild(stage.AsNode())
		stageID = Object.Instance(stage.AsObject()).ID()

		base19 := Theme.New()
		base19.SetFontSize("font_size", "Label", 19)
		shared = godot.NewThemeCache(base19, style.DarkTokens())

		skinCls := style.NewClass("shared.nine", style.NineSlice("shared:frame"), style.Bg(style.Hex(0x223344)))
		rtA := godot.NewRuntime()
		tokA = schema.NewThemeSignal(rtA, style.DarkTokens())
		appA = godot.MountApp(stage, ui.VBox(
			ui.Panel(ui.Label("A").TestID("lbl-a")).Class(skinCls).TestID("panel-a"),
			ui.Portal("modal", ui.Label("ModalA").TestID("modal-lbl-a")),
		), godot.MountOptions{Runtime: rtA, ThemeSig: tokA, HostOptions: godot.HostOptions{ThemeCache: shared}})

		rtB := godot.NewRuntime()
		tokB := schema.NewThemeSignal(rtB, style.DarkTokens())
		appB = godot.MountApp(stage, ui.Label("B").TestID("lbl-b"),
			godot.MountOptions{Runtime: rtB, ThemeSig: tokB, HostOptions: godot.HostOptions{ThemeCache: shared}})

		for _, layer := range []string{"content", "modal", "popover", "tooltip", "toast"} {
			lc, ok := appA.PortalLayer(layer)
			if !ok || lc.Theme() != Theme.Nil {
				t.Fatalf("portal layer %q expected Theme.Nil (inherited from GXUIRoot), got %v", layer, lc.Theme())
			}
		}

		lblAID, _ = appA.Host().FindByTestID("lbl-a")
		modalAID, _ = appA.Host().FindByTestID("modal-lbl-a")
		panelAID, _ = appA.Host().FindByTestID("panel-a")
		lblBID, _ = appB.Host().FindByTestID("lbl-b")

		if ctrlOf(appA.Host(), lblAID).GetThemeFontSize("font_size") != 19 ||
			ctrlOf(appA.Host(), modalAID).GetThemeFontSize("font_size") != 19 ||
			ctrlOf(appB.Host(), lblBID).GetThemeFontSize("font_size") != 19 {
			t.Fatal("initial shared base theme font_size=19 did not apply to both apps and modal portal")
		}
		if _, isFlat := Object.As[StyleBoxFlat.Instance](ctrlOf(appA.Host(), panelAID).GetThemeStylebox("panel")); !isFlat {
			t.Fatal("expected initial missing-texture panel to use fallback StyleBoxFlat")
		}
	})
	drainDeferred()

	// 1. Token flush emits strictly 1 theme_changed notification on child controls (after Godot CONNECT_DEFERRED drain).
	runOnMain(t, func(testing.TB) {
		ctrlOf(appA.Host(), lblAID).OnThemeChanged(func() { notifsA++ })
		notifsA = 0
		tokA.Set(style.LightTokens())
		appA.Flush()
	})
	drainDeferred()
	runOnMain(t, func(t testing.TB) {
		if notifsA != 1 {
			t.Fatalf("token flush notified child control %d times after deferred queue drain, want 1", notifsA)
		}

		// 2. App A updates base theme font 19 -> 25: both App A and App B update, with strictly 1 notification.
		notifsA = 0
		base25 := Theme.New()
		base25.SetFontSize("font_size", "Label", 25)
		appA.Host().SetBaseTheme(base25)
		gotA := ctrlOf(appA.Host(), lblAID).GetThemeFontSize("font_size")
		gotModal := ctrlOf(appA.Host(), modalAID).GetThemeFontSize("font_size")
		gotB := ctrlOf(appB.Host(), lblBID).GetThemeFontSize("font_size")
		if gotA != 25 || gotModal != 25 || gotB != 25 {
			t.Fatalf("shared ThemeCache SetBaseTheme font sizes: A=%d modal=%d B=%d, want 25", gotA, gotModal, gotB)
		}
	})
	drainDeferred()
	runOnMain(t, func(t testing.TB) {
		if notifsA != 1 {
			t.Fatalf("normal SetBaseTheme notified child control %d times (sync + deferred), want 1", notifsA)
		}

		// 3. Nested BeginUpdate + SetBaseTheme + SetTokens emits strictly 1 notification (sync + deferred).
		notifsA = 0
		base28 := Theme.New()
		base28.SetFontSize("font_size", "Label", 28)
		shared.BeginUpdate()
		appA.Host().SetBaseTheme(base28)
		shared.SetTokens(style.DarkTokens())
		shared.EndUpdate()
		gotA := ctrlOf(appA.Host(), lblAID).GetThemeFontSize("font_size")
		gotB := ctrlOf(appB.Host(), lblBID).GetThemeFontSize("font_size")
		if gotA != 28 || gotB != 28 {
			t.Fatalf("nested SetBaseTheme+SetTokens fontA=%d fontB=%d, want 28/28", gotA, gotB)
		}
	})
	drainDeferred()
	runOnMain(t, func(t testing.TB) {
		if notifsA != 1 {
			t.Fatalf("nested SetBaseTheme+SetTokens notified child control %d times (sync + deferred), want 1", notifsA)
		}

		// 4. Post-mount cache.SetTextures() rebinds mounted roots so live Panel switches to StyleBoxTexture in 1 notification.
		notifsA = 0
		img := Image.CreateEmpty(16, 16, false, Image.FormatRgba8)
		tex := ImageTexture.CreateFromImage(img).AsTexture2D()
		shared.SetTextures(&testNineSliceResolver{
			slices: map[string]nineSliceEntry{"shared:frame": {tex: tex, border: style.InsetsAll(3)}},
		})
		if _, isTex := Object.As[StyleBoxTexture.Instance](ctrlOf(appA.Host(), panelAID).GetThemeStylebox("panel")); !isTex {
			t.Fatal("post-mount cache.SetTextures did not rebind live Panel to StyleBoxTexture")
		}
	})
	drainDeferred()
	runOnMain(t, func(t testing.TB) {
		if notifsA != 1 {
			t.Fatalf("post-mount SetTextures notified child control %d times (sync + deferred), want 1", notifsA)
		}

		// 5. Multiple independent external Controls on one Host both rebind on SetBaseTheme (33 -> 35).
		stage := mountStage(t, requireSceneTree(t))
		extBox1 := Control.New()
		extBox2 := Control.New()
		stage.AsNode().AddChild(extBox1.AsNode())
		stage.AsNode().AddChild(extBox2.AsNode())
		defer func() {
			stage.AsNode().RemoveChild(extBox1.AsNode())
			stage.AsNode().RemoveChild(extBox2.AsNode())
			extBox1.AsNode().QueueFree()
			extBox2.AsNode().QueueFree()
		}()

		base33 := Theme.New()
		base33.SetFontSize("font_size", "Label", 33)
		extHost := godot.NewHost(godot.HostOptions{BaseTheme: base33})
		p1 := extHost.WrapExternalParent(extBox1.AsNode())
		p2 := extHost.WrapExternalParent(extBox2.AsNode())
		extRT := godot.NewRuntime()
		r1 := runtime.MountRoot(extRT, extHost, p1, ui.Label("E1").TestID("ext-1"))
		r2 := runtime.MountRoot(extRT, extHost, p2, ui.Label("E2").TestID("ext-2"))

		e1ID, _ := extHost.FindByTestID("ext-1")
		e2ID, _ := extHost.FindByTestID("ext-2")
		if ctrlOf(extHost, e1ID).GetThemeFontSize("font_size") != 33 || ctrlOf(extHost, e2ID).GetThemeFontSize("font_size") != 33 {
			t.Fatal("initial external controls did not inherit font_size=33")
		}

		base35 := Theme.New()
		base35.SetFontSize("font_size", "Label", 35)
		extHost.SetBaseTheme(base35)
		if ctrlOf(extHost, e1ID).GetThemeFontSize("font_size") != 35 || ctrlOf(extHost, e2ID).GetThemeFontSize("font_size") != 35 {
			t.Fatalf("external controls font sizes after SetBaseTheme: e1=%d e2=%d, want 35",
				ctrlOf(extHost, e1ID).GetThemeFontSize("font_size"), ctrlOf(extHost, e2ID).GetThemeFontSize("font_size"))
		}

		r1.Destroy()
		r2.Destroy()
		if extHost.LiveNodes() != 0 {
			t.Fatalf("expected extHost.LiveNodes()==0 after Destroy, got %d", extHost.LiveNodes())
		}
	})
}

func TestGodotThemeAfterRenderEarlyReadReentrantCallbacksAndExternalControlReuse(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		// 1. [P1] Effect calls SetBaseTheme(16 -> 36): AfterRender EarlyRead and TPopover auto-flip
		//    must observe the new 36px theme on the exact same Flush().
		base16 := Theme.New()
		base16.SetFontSize("font_size", "Label", 16)
		rt := godot.NewRuntime()
		useBigFont := rt.NewSignal(false)
		popOpen := rt.NewSignal(true)
		popText := rt.NewSignal("Line 1\nLine 2")

		var (
			app             *godot.App
			wrapRef         runtime.Ref[runtime.ControlHandle]
			earlyFontSize   int
			earlyMinSize    Vector2.XY
			base16MinHeight Float.X
		)

		app = godot.MountApp(stage, ui.Comp("AfterRenderThemeProbe", func(c *runtime.Ctx) runtime.View {
			c.Effect("themeFontSwitch", func() {
				big := useBigFont.Get()
				c.Runtime().UntrackDo(func() {
					if big && app != nil {
						base36 := Theme.New()
						base36.SetFontSize("font_size", "Label", 36)
						app.Host().SetBaseTheme(base36)
					}
				})
			})
			c.AfterRenderEffect(runtime.AfterRenderSpec{
				EarlyRead: func() {
					_ = useBigFont.Get()
					if app == nil {
						return
					}
					if id, ok := app.Host().FindByTestID("probe-lbl"); ok {
						if n, ok := app.Host().NodeOf(id); ok {
							if ctrl, ok := Object.As[Control.Instance](n); ok {
								earlyFontSize = ctrl.GetThemeFontSize("font_size")
								earlyMinSize = ctrl.GetCombinedMinimumSize()
							}
						}
					}
				},
			})
			return ui.Control(
				ui.Label("Theme Layout Probe").TestID("probe-lbl"),
				ui.VBox(
					tkit.TPopover{
						Open:    runtime.Bind[bool](popOpen),
						Trigger: ui.Button("Anchor").MinSize(120, 28),
						Content: ui.Label().BindText(runtime.S[string](popText)),
					},
				).Ref(&wrapRef),
			)
		}), godot.MountOptions{Runtime: rt, HostOptions: godot.HostOptions{BaseTheme: base16}})
		defer app.Destroy()

		probeID, _ := app.Host().FindByTestID("probe-lbl")
		probeNode, _ := app.Host().NodeOf(probeID)
		probeCtrl, _ := Object.As[Control.Instance](probeNode)
		base16MinHeight = probeCtrl.GetCombinedMinimumSize().Y

		// Position TPopover trigger with 112px clearance below: fits 2 lines at 16px (~69px), overflows at 36px + 3 lines (~160px).
		vp := app.Host().ViewportRect()
		trigY := Float.X(vp.Bottom() - 140)
		trigPos := Vector2.XY{X: 160, Y: trigY}
		wrapH, _ := wrapRef.Get()
		wrapCtrl, _ := godot.ControlOf(app.Host(), wrapH)
		wrapCtrl.SetSize(Vector2.XY{X: 120, Y: 28})
		wrapCtrl.SetGlobalPosition(trigPos)
		if innerVBox, ok := Object.As[Control.Instance](wrapCtrl.AsNode().GetChild(0)); ok {
			innerVBox.SetSize(Vector2.XY{X: 120, Y: 28})
			innerVBox.SetGlobalPosition(trigPos)
		}
		app.Root().Tree().RequestAfterRender()
		app.Flush()

		popID, ok := app.Host().FindByTestID("tpopover-card")
		if !ok {
			t.Fatal("missing tpopover-card")
		}
		trigBottom := float32(trigY) + 28
		if rect16 := app.Host().GlobalRect(popID); rect16.Pos.Y <= trigBottom {
			t.Fatalf("expected 16px popover placed BELOW trigger (Y > %.1f), got %+v", trigBottom, rect16)
		}

		// Trigger theme switch 16 -> 36 + content update in the same frame:
		// EarlyRead must measure font=36 and expanded minSize, and TPopover must flip ABOVE trigger on this Flush().
		useBigFont.Set(true)
		popText.Set("Line 1\nLine 2\nLine 3")
		app.Flush()

		if earlyFontSize != 36 {
			t.Fatalf("AfterRender EarlyRead observed stale font size %d, want 36", earlyFontSize)
		}
		if earlyMinSize.Y <= base16MinHeight {
			t.Fatalf("AfterRender EarlyRead observed stale minSize %+v (16px height=%v)", earlyMinSize, base16MinHeight)
		}
		if rect36 := app.Host().GlobalRect(popID); rect36.Pos.Y >= float32(trigY) {
			t.Fatalf("expected 36px popover to auto-flip ABOVE trigger on same Flush (Y < %.1f), got %+v", float32(trigY), rect36)
		}

		// 2A. [P2] Mounting a new shared-cache App C inside App A's OnThemeChanged callback preserves C in roots.
		base19 := Theme.New()
		base19.SetFontSize("font_size", "Label", 19)
		reentCache := godot.NewThemeCache(base19, style.DarkTokens())
		reentA := godot.MountApp(stage, ui.Label("RA").TestID("ra"),
			godot.MountOptions{HostOptions: godot.HostOptions{ThemeCache: reentCache}})
		defer reentA.Destroy()

		var reentC *godot.App
		defer func() {
			if reentC != nil {
				reentC.Destroy()
			}
		}()
		spawnedC := false
		reentA.Control().OnThemeChanged(func() {
			if !spawnedC {
				spawnedC = true
				reentC = godot.MountApp(stage, ui.Label("RC").TestID("rc"),
					godot.MountOptions{HostOptions: godot.HostOptions{ThemeCache: reentCache}})
			}
		})

		base25 := Theme.New()
		base25.SetFontSize("font_size", "Label", 25)
		reentCache.SetBaseTheme(base25)
		if reentC == nil {
			t.Fatal("expected OnThemeChanged to mount App C")
		}
		rcID, _ := reentC.Host().FindByTestID("rc")
		rcNode, _ := reentC.Host().NodeOf(rcID)
		rcCtrl, _ := Object.As[Control.Instance](rcNode)
		if got := rcCtrl.GetThemeFontSize("font_size"); got != 25 {
			t.Fatalf("newly mounted App C initial font_size=%d, want 25", got)
		}

		base32 := Theme.New()
		base32.SetFontSize("font_size", "Label", 32)
		reentCache.SetBaseTheme(base32)
		if got := rcCtrl.GetThemeFontSize("font_size"); got != 32 {
			t.Fatalf("App C lost from roots after callback registration: font_size=%d, want 32", got)
		}

		// 2B. [P2] A, B, C share cache; A's OnThemeChanged destroys B -> C still updates across consecutive theme switches.
		delCache := godot.NewThemeCache(base19, style.DarkTokens())
		delA := godot.MountApp(stage, ui.Label("DA").TestID("da"),
			godot.MountOptions{HostOptions: godot.HostOptions{ThemeCache: delCache}})
		defer delA.Destroy()
		delB := godot.MountApp(stage, ui.Label("DB").TestID("db"),
			godot.MountOptions{HostOptions: godot.HostOptions{ThemeCache: delCache}})
		defer delB.Destroy()
		delC := godot.MountApp(stage, ui.Label("DC").TestID("dc"),
			godot.MountOptions{HostOptions: godot.HostOptions{ThemeCache: delCache}})
		defer delC.Destroy()

		destroyedB := false
		delA.Control().OnThemeChanged(func() {
			if !destroyedB {
				destroyedB = true
				delB.Destroy()
			}
		})
		dcID, _ := delC.Host().FindByTestID("dc")
		dcNode, _ := delC.Host().NodeOf(dcID)
		dcCtrl, _ := Object.As[Control.Instance](dcNode)

		delCache.SetBaseTheme(base25)
		if got := dcCtrl.GetThemeFontSize("font_size"); got != 25 {
			t.Fatalf("App C skipped when sibling B destroyed during rebind: font_size=%d, want 25", got)
		}
		delCache.SetBaseTheme(base32)
		if got := dcCtrl.GetThemeFontSize("font_size"); got != 32 {
			t.Fatalf("App C failed second theme update after sibling B destruction: font_size=%d, want 32", got)
		}

		// 3. [P2] External Control reused by an independent Host after RootRef.Destroy() must not be overwritten by old shared ThemeCache.
		reusedCtrl := Control.New()
		stage.AsNode().AddChild(reusedCtrl.AsNode())
		defer func() {
			stage.AsNode().RemoveChild(reusedCtrl.AsNode())
			reusedCtrl.AsNode().QueueFree()
		}()

		oldShared := godot.NewThemeCache(base19, style.DarkTokens())
		hudApp := godot.MountApp(stage, ui.Label("HUD").TestID("hud-lbl"),
			godot.MountOptions{HostOptions: godot.HostOptions{ThemeCache: oldShared}})
		defer hudApp.Destroy()

		hostPageA := godot.NewHost(godot.HostOptions{ThemeCache: oldShared})
		pA := hostPageA.WrapExternalParent(reusedCtrl.AsNode())
		rootPageA := runtime.MountRoot(godot.NewRuntime(), hostPageA, pA, ui.Label("PageA"))
		rootPageA.Destroy() // Destroy Page A while keeping external reusedCtrl alive for Page B.

		base31 := Theme.New()
		base31.SetFontSize("font_size", "Label", 31)
		hostPageB := godot.NewHost(godot.HostOptions{BaseTheme: base31})
		pB := hostPageB.WrapExternalParent(reusedCtrl.AsNode())
		rootPageB := runtime.MountRoot(godot.NewRuntime(), hostPageB, pB, ui.Label("PageB").TestID("page-b"))
		defer rootPageB.Destroy()

		pbID, _ := hostPageB.FindByTestID("page-b")
		pbNode, _ := hostPageB.NodeOf(pbID)
		pbCtrl, _ := Object.As[Control.Instance](pbNode)
		if got := pbCtrl.GetThemeFontSize("font_size"); got != 31 {
			t.Fatalf("Page B initial font_size=%d, want 31", got)
		}

		// HUD switches oldShared to 25: HUD updates to 25, while Page B on reusedCtrl MUST stay 31.
		oldShared.SetBaseTheme(base25)
		hudID, _ := hudApp.Host().FindByTestID("hud-lbl")
		hudNode, _ := hudApp.Host().NodeOf(hudID)
		hudCtrl, _ := Object.As[Control.Instance](hudNode)
		if gotHUD, gotPageB := hudCtrl.GetThemeFontSize("font_size"), pbCtrl.GetThemeFontSize("font_size"); gotHUD != 25 || gotPageB != 31 {
			t.Fatalf("after oldShared SetBaseTheme(25): HUD=%d (want 25), reused PageB=%d (want 31)", gotHUD, gotPageB)
		}
	})
}
