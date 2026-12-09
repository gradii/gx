package godot_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Engine"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/PanelContainer"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/SceneTree"
	"graphics.gd/classdb/StyleBoxFlat"
	_ "graphics.gd/startup"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
)

func requireSceneTree(t *testing.T) SceneTree.Instance {
	t.Helper()
	tree, ok := Object.As[SceneTree.Instance](Engine.GetMainLoop())
	if !ok {
		t.Fatal("gx/godot integration tests require the Godot 4.7 SceneTree runner (gd test)")
	}
	return tree
}

func mountStage(t *testing.T, tree SceneTree.Instance) Control.Instance {
	t.Helper()
	stage := Control.New()
	stage.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
	tree.Root().AsNode().AddChild(stage.AsNode())
	t.Cleanup(func() {
		tree.Root().AsNode().RemoveChild(stage.AsNode())
		stage.AsNode().QueueFree()
	})
	return stage
}

func TestGodotThemeCacheVariationReuseAndInPlaceTokenHotSwap(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	cardClass := style.NewClass("test.card",
		style.PaddingAll(12),
		style.Radius(8),
		style.BgToken(style.TokenSurfaceCard),
		style.BorderToken(1, style.TokenBorderDefault),
	)
	accentClass := style.NewClass("test.accent",
		style.BorderToken(2, style.TokenAccentPrimary),
	)

	srt := godot.NewRuntime()
	themeSig := schema.NewThemeSignal(srt, style.DarkTokens())

	app := godot.MountApp(stage, ui.VBox(
		ui.Panel(ui.Label("Card A")).Class(cardClass, accentClass).TestID("card-a"),
		ui.Panel(ui.Label("Card B")).Class(cardClass, accentClass).TestID("card-b"),
		ui.Panel(ui.Label("Card C")).Class(cardClass, accentClass).TestID("card-c"),
	), godot.MountOptions{
		Runtime:  srt,
		ThemeSig: themeSig,
	})

	tc := app.Host().ThemeCache()
	if tc.VariationCount() != 1 {
		t.Fatalf("expected 3 identical class stacks to reuse 1 Theme TypeVariation, got %d", tc.VariationCount())
	}

	idA, ok := app.Host().FindByTestID("card-a")
	if !ok {
		t.Fatal("missing card-a")
	}
	nodeA, _ := app.Host().NodeOf(idA)
	panelA, _ := Object.As[PanelContainer.Instance](nodeA)
	varName := panelA.AsControl().ThemeTypeVariation()
	if varName == "" || !tc.Theme().IsTypeVariation(varName, "PanelContainer") {
		t.Fatalf("expected PanelContainer TypeVariation inheritance, got %q", varName)
	}

	sb := tc.Theme().GetStylebox("panel", varName)
	flat, ok := Object.As[StyleBoxFlat.Instance](sb)
	if !ok {
		t.Fatal("expected StyleBoxFlat registered on variation")
	}
	darkR := float64(style.DarkTokens().SurfaceCard.R) / 255.0
	if math.Abs(float64(flat.BgColor().R)-darkR) > 0.01 {
		t.Fatalf("initial dark bg R mismatch: got %v, want %v", flat.BgColor().R, darkR)
	}

	// Hot-swap global ThemeSignal to LightTokens -> mutates existing StyleBoxFlat in place!
	themeSig.Set(style.LightTokens())
	app.Flush()

	if tc.VariationCount() != 1 {
		t.Fatalf("token hot-swap must NOT allocate duplicate variations, got %d", tc.VariationCount())
	}
	lightR := float64(style.LightTokens().SurfaceCard.R) / 255.0
	if math.Abs(float64(flat.BgColor().R)-lightR) > 0.01 {
		t.Fatalf("hot-swapped light bg R mismatch: got %v, want %v", flat.BgColor().R, lightR)
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots after Destroy", app.Host().LiveNodes())
	}
}

func TestGodotZeroCGoFeedbackLoopsRichTextTweenAndGenerationalControlOf(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	customProp := rt.RegisterStringProp("godot_test.custom_tag")
	var lastCustomVal string
	customDestroyed := false
	customDesc := godot.DefineControl("CustomSpark", rt.BaseControl, func() godot.CustomWidgetInstance {
		c := Control.New()
		return godot.CustomWidgetInstance{
			Node: c.AsNode(),
			SetCustom: func(prop rt.PropID, val any) {
				if prop == customProp.ID {
					lastCustomVal, _ = val.(string)
				}
			},
			Destroy: func() { customDestroyed = true },
		}
	})

	srt := godot.NewRuntime()
	chkSig := srt.NewSignal(false)
	valSig := srt.NewSignal(10.0)
	textSig := srt.NewSignal("Alpha")
	tabSig := srt.NewSignal(0)
	foldSig := srt.NewSignal(false)
	scrollXSig := srt.NewSignal(0)
	treeSig := srt.NewSignal(schema.TreeSpec{
		Columns:     []schema.TreeColumn{{Title: "Col", Expand: true}},
		HideRoot:    true,
		SelectedKey: "k1",
		Rows: []schema.TreeRow{
			{Key: "k1", Cells: []string{"Row 1"}, Selectable: true},
			{Key: "k2", Cells: []string{"Row 2"}, Selectable: true},
		},
	})
	showDialog := srt.NewSignal(true)
	customValSig := srt.NewSignal("v1")

	echoCount := 0
	bumpEcho := func() { echoCount++ }

	var editRef rt.Ref[rt.ControlHandle]
	var triggerRef rt.Ref[rt.ControlHandle]
	var popupRef rt.Ref[rt.ControlHandle]

	view := ui.VBox(
		ui.CheckBox("Check").ModelPressed(rt.Bind[bool](chkSig)).OnToggle(func(bool) { bumpEcho() }),
		ui.SpinBox().Range(0, 100, 1).ModelValue(rt.Bind[float64](valSig)).OnValueChange(func(float64) { bumpEcho() }),
		ui.HSlider().Range(0, 100, 1).ModelValue(rt.Bind[float64](valSig)).OnValueChange(func(float64) { bumpEcho() }),
		ui.LineEdit().Ref(&editRef).ModelText(rt.Bind[string](textSig)).OnTextChange(func(string) { bumpEcho() }).TestID("gd-edit"),
		ui.TabBar().BindTabs(rt.V([]string{"One", "Two"})).ModelTab(rt.Bind[int](tabSig)),
		ui.Foldable("Section", ui.Label("Inside")).
			InSubSlot(rt.SubSlotHeader, ui.Button("HdrBtn")).
			ModelFolded(rt.Bind[bool](foldSig)),
		ui.Scroll(ui.Control().MinSize(800, 800)).
			MinSize(120, 120).
			ModelScrollX(rt.Bind[int](scrollXSig)),
		ui.Tree().BindTreeSpec(rt.S[schema.TreeSpec](treeSig)).OnTreeSelect(func(string) { bumpEcho() }),
		ui.Button("Near Bottom").Ref(&triggerRef),
		ui.Panel(ui.Label("Popup Body")).Ref(&popupRef).MinSize(180, 120),
		tkit.TRichText{
			Doc: rt.V(richtext.New(
				richtext.Heading(1, richtext.Text("Godot RichText")),
				richtext.Paragraph(style.AlignStart,
					richtext.Bold(richtext.Text("Bold")),
					richtext.Text(" "),
					richtext.Italic(richtext.Text("Italic")),
					richtext.Text(" "),
					richtext.Code("Mono"),
				),
				richtext.BulletList([]richtext.Node{richtext.Text("Item A")}),
			)),
			Mods: rt.Mods{TestID: "gd-richtext"},
		},
		rt.ViewFunc(func(m *rt.Assembler) {
			id := m.ElemBegin(customDesc)
			rt.BindProp(m, id, customProp, rt.S[string](customValSig))
			m.ElemEnd()
		}),
		ui.When(rt.S[bool](showDialog),
			ui.Portal("modal",
				ui.Panel(ui.Label("Animated Modal")).TestID("gd-tween-modal"),
			).Transition(anim.Scale(180*time.Millisecond, 0.92)),
		),
	)

	app := godot.MountApp(stage, view, godot.MountOptions{
		Runtime: srt,
		HostOptions: godot.HostOptions{
			ReleaseButtonFocusOnClick: true,
		},
	})

	// 1. Verify custom DefineControl mounted and updated reactively.
	if lastCustomVal != "v1" {
		t.Fatalf("expected custom control prop 'v1', got %q", lastCustomVal)
	}
	customValSig.Set("v2")
	app.Flush()
	if lastCustomVal != "v2" {
		t.Fatalf("expected custom control prop 'v2', got %q", lastCustomVal)
	}

	// 2. Drive programmatic mutations across ALL interactive controls -> MUST trigger 0 feedback echoes!
	echoCount = 0
	chkSig.Set(true)
	valSig.Set(55.0)
	textSig.Set("Beta")
	tabSig.Set(1)
	foldSig.Set(true)
	scrollXSig.Set(40)
	treeSig.Set(schema.TreeSpec{
		Columns:     []schema.TreeColumn{{Title: "Col", Expand: true}},
		HideRoot:    true,
		SelectedKey: "k2",
		Rows: []schema.TreeRow{
			{Key: "k1", Cells: []string{"Row 1"}, Selectable: true},
			{Key: "k2", Cells: []string{"Row 2"}, Selectable: true},
		},
	})
	app.Flush()
	if echoCount != 0 {
		t.Fatalf("programmatic signal updates caused %d CGo feedback loop echoes (want 0)!", echoCount)
	}

	// 3. Verify LineEdit equality guard & ControlOf generational handle safety.
	handle, ok := editRef.Get()
	if !ok {
		t.Fatal("expected editRef bound")
	}
	ctrl, ok := godot.ControlOf(app.Host(), handle)
	if !ok || ctrl == Control.Nil {
		t.Fatal("expected ControlOf to unwrap live LineEdit Control.Instance")
	}
	le, _ := Object.As[LineEdit.Instance](ctrl.AsNode())
	if le.Text() != "Beta" {
		t.Fatalf("LineEdit text mismatch: got %q, want Beta", le.Text())
	}

	// 4. Verify RichTextLabel has BBCode disabled and rendered multi-node typed AST!
	rtID, ok := app.Host().FindByTestID("gd-richtext")
	if !ok {
		t.Fatal("missing gd-richtext")
	}
	rtNode, _ := app.Host().NodeOf(rtID)
	rtl, _ := Object.As[RichTextLabel.Instance](rtNode)
	if rtl.BbcodeEnabled() {
		t.Fatal("RichTextLabel MUST keep BBCode permanently disabled")
	}
	parsed := rtl.GetParsedText()
	for _, want := range []string{"Godot RichText", "Bold", "Italic", "Mono", "Item A"} {
		if !strings.Contains(parsed, want) {
			t.Fatalf("RichTextLabel GetParsedText()=%q missing %q", parsed, want)
		}
	}

	// 5. Verify PositionPopup 4-edge auto-flip using real Godot Control geometry!
	trigH, _ := triggerRef.Get()
	popH, _ := popupRef.Get()
	trigCtrl, _ := godot.ControlOf(app.Host(), trigH)
	popCtrl, _ := godot.ControlOf(app.Host(), popH)
	vpSize := popCtrl.AsCanvasItem().GetViewportRect().Size
	trigCtrl.SetGlobalPosition(Vector2.XY{X: 40, Y: vpSize.Y - Float.X(24)})
	trigCtrl.SetSize(Vector2.XY{X: 100, Y: 20})
	placeRes := godot.PositionPopup(popCtrl, trigCtrl, headless.BottomStart, 6, 8)
	if !placeRes.Flipped || placeRes.Placement != headless.TopStart {
		t.Fatalf("expected bottom-edge popup to auto-flip to TopStart, got %+v", placeRes)
	}

	// 6. Trigger C++ Tween leave transition on modal, then Destroy early to verify tween.Kill() safety!
	showDialog.Set(false)
	app.Flush()
	modalID, stillHeld := app.Host().FindByTestID("gd-tween-modal")
	if !stillHeld {
		t.Fatal("expected gd-tween-modal held while C++ Leave Tween is active")
	}
	modalNode, _ := app.Host().NodeOf(modalID)
	appRootNode := app.Control().AsNode()

	app.Destroy()

	// After Destroy: ControlOf on previously captured handle MUST return (Control.Nil, false)!
	if staleCtrl, ok := godot.ControlOf(app.Host(), handle); ok || staleCtrl != Control.Nil {
		t.Fatal("expected generational ControlOf to reject stale handle after Destroy")
	}
	if !customDestroyed {
		t.Fatal("expected custom widget Destroy callback invoked")
	}
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("expected 0 live nodes after Destroy, got %d", app.Host().LiveNodes())
	}
	if stage.AsNode().GetChildCount() != 0 {
		t.Fatalf("expected 0 remaining stage children, got %d", stage.AsNode().GetChildCount())
	}
	if !modalNode.IsQueuedForDeletion() || !le.AsNode().IsQueuedForDeletion() || !appRootNode.IsQueuedForDeletion() {
		t.Fatal("expected all unmounted Godot C++ nodes queued for deletion (0 un-freed orphan leaks)")
	}
}
