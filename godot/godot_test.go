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
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"graphics.gd/classdb/Button"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Engine"
	"graphics.gd/classdb/Image"
	"graphics.gd/classdb/ImageTexture"
	"graphics.gd/classdb/Input"
	"graphics.gd/classdb/InputEventKey"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/PanelContainer"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/SceneTree"
	"graphics.gd/classdb/StyleBoxFlat"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/classdb/Theme"
	_ "graphics.gd/startup"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
)

func requireSceneTree(t *testing.T) SceneTree.Instance {
	t.Helper()
	tree, ok := Object.As[SceneTree.Instance](Engine.GetMainLoop())
	if !ok {
		t.Fatal("gx/godot integration tests require the Godot 4.7 SceneTree headless runner")
	}
	return tree
}

func isFreedOrQueuedForDeletion(id Object.ID) bool {
	if id == 0 {
		return false
	}
	inst := id.Instance()
	if inst == Object.Nil {
		return true
	}
	n, ok := Object.As[Node.Instance](inst)
	return ok && n.IsQueuedForDeletion()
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

// 1. ThemeCache variation reuse, artist base Theme merge & inheritance, and O(K) in-place token hot-swap.
func TestGodotThemeCacheVariationReuseArtistBaseThemeAndInPlaceTokenHotSwap(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	artistTheme := Theme.New()
	artistTheme.SetDefaultFontSize(21)
	artistTheme.SetFontSize("font_size", "Label", 19)
	artistBtnSB := StyleBoxFlat.New()
	artistBtnColor := Color.RGBA{R: 0.22, G: 0.46, B: 0.78, A: 1.0}
	artistBtnSB.SetBgColor(artistBtnColor)
	artistTheme.SetStylebox("normal", "Button", artistBtnSB.AsStyleBox())

	cardClass := style.NewClass("test.card",
		style.PaddingAll(12),
		style.Radius(8),
		style.BgToken(style.TokenSurfaceCard),
		style.BorderToken(1, style.TokenBorderDefault),
	)
	accentClass := style.NewClass("test.accent",
		style.BorderToken(2, style.TokenAccentPrimary),
	)
	labelTintClass := style.NewClass("test.label_tint",
		style.FontColorToken(style.TokenTextSecondary),
	)

	srt := godot.NewRuntime()
	themeSig := schema.NewThemeSignal(srt, style.DarkTokens())

	app := godot.MountApp(stage, ui.VBox(
		ui.Panel(ui.Label("Card A")).Class(cardClass, accentClass).TestID("card-a"),
		ui.Panel(ui.Label("Card B")).Class(cardClass, accentClass).TestID("card-b"),
		ui.Panel(ui.Label("Card C")).Class(cardClass, accentClass).TestID("card-c"),
		ui.Label("Artist Inherited Label").Class(labelTintClass).TestID("artist-label"),
		ui.Button("Artist Base Button").TestID("artist-btn"),
	), godot.MountOptions{
		Runtime:  srt,
		ThemeSig: themeSig,
		HostOptions: godot.HostOptions{
			BaseTheme: artistTheme,
		},
	})

	tc := app.Host().ThemeCache()
	if tc.VariationCount() != 2 {
		t.Fatalf("expected 2 unique TypeVariations (1 shared across 3 panels + 1 label), got %d", tc.VariationCount())
	}
	if artistTheme.HasStylebox("panel", "PanelContainer") {
		t.Fatal("ThemeCache must merge artist BaseTheme non-destructively without mutating caller Theme")
	}
	if tc.Theme().DefaultFontSize() != 21 {
		t.Fatalf("expected merged Theme DefaultFontSize=21 from artist BaseTheme, got %d", tc.Theme().DefaultFontSize())
	}

	// Verify Label TypeVariation inherits artist base font_size=19 from "Label".
	lblID, ok := app.Host().FindByTestID("artist-label")
	if !ok {
		t.Fatal("missing artist-label")
	}
	lblNode, _ := app.Host().NodeOf(lblID)
	lblCtrl, _ := Object.As[Control.Instance](lblNode)
	if gotFS := lblCtrl.GetThemeFontSize("font_size"); gotFS != 19 {
		t.Fatalf("expected GX_Label TypeVariation to inherit artist Label font_size=19, got %d", gotFS)
	}

	// Verify unclassed Button preserves artist "normal" StyleBoxFlat override.
	btnID, ok := app.Host().FindByTestID("artist-btn")
	if !ok {
		t.Fatal("missing artist-btn")
	}
	btnNode, _ := app.Host().NodeOf(btnID)
	btnCtrl, _ := Object.As[Control.Instance](btnNode)
	btnNormalSB, ok := Object.As[StyleBoxFlat.Instance](btnCtrl.GetThemeStylebox("normal"))
	if !ok || math.Abs(float64(btnNormalSB.BgColor().R-artistBtnColor.R)) > 0.01 {
		t.Fatalf("expected Button normal stylebox to preserve artist bg color, got %+v", btnNormalSB.BgColor())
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

	// Hot-swap global ThemeSignal to LightTokens -> mutates existing StyleBoxFlat in place (0 new variations)!
	themeSig.Set(style.LightTokens())
	app.Flush()

	if tc.VariationCount() != 2 {
		t.Fatalf("token hot-swap must NOT allocate new variations, got %d", tc.VariationCount())
	}
	lightR := float64(style.LightTokens().SurfaceCard.R) / 255.0
	if math.Abs(float64(flat.BgColor().R)-lightR) > 0.01 {
		t.Fatalf("hot-swapped light bg R mismatch: got %v, want %v", flat.BgColor().R, lightR)
	}
	// Artist button stylebox must remain preserved across token hot-swaps.
	btnNormalAfter, _ := Object.As[StyleBoxFlat.Instance](btnCtrl.GetThemeStylebox("normal"))
	if math.Abs(float64(btnNormalAfter.BgColor().R-artistBtnColor.R)) > 0.01 {
		t.Fatalf("token hot-swap clobbered artist Button normal stylebox: got %+v", btnNormalAfter.BgColor())
	}

	// Runtime SetBaseTheme updates inherited base font_size while keeping compiled variations intact.
	artistTheme2 := Theme.New()
	artistTheme2.SetFontSize("font_size", "Label", 24)
	app.Host().SetBaseTheme(artistTheme2)
	if gotFS := lblCtrl.GetThemeFontSize("font_size"); gotFS != 24 {
		t.Fatalf("expected SetBaseTheme to update inherited Label font_size=24, got %d", gotFS)
	}
	if tc.VariationCount() != 2 {
		t.Fatalf("SetBaseTheme must preserve existing compiled variations, got %d", tc.VariationCount())
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots after Destroy", app.Host().LiveNodes())
	}
}

// 2. LineEdit equal-string reactive write preserves CaretColumn + TextEdit multi-line two-way model: sync.
func TestGodotLineEditCaretPreservationAndTextEditMultilineModelSync(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	srt := godot.NewRuntime()
	lineSig := srt.NewSignal("HelloWorld")
	multiSig := srt.NewSignal("line1\nline2")

	lineChanges := 0
	multiChanges := 0

	var leRef runtime.Ref[runtime.ControlHandle]
	var teRef runtime.Ref[runtime.ControlHandle]

	app := godot.MountApp(stage, ui.VBox(
		// Controlled 1-way BindText + OnTextChange writes equal string back through Host.SetString!
		ui.LineEdit().
			Ref(&leRef).
			BindText(runtime.S[string](lineSig)).
			OnTextChange(func(next string) {
				lineChanges++
				lineSig.Set(next)
			}).
			TestID("caret-line-edit"),
		// Multi-line TextEdit two-way model:text binding.
		ui.TextEdit().
			Ref(&teRef).
			MinSize(240, 100).
			ModelText(runtime.Bind[string](multiSig)).
			OnTextChange(func(string) {
				multiChanges++
			}).
			TestID("multiline-text-edit"),
	), godot.MountOptions{Runtime: srt})

	leHandle, ok := leRef.Get()
	if !ok {
		t.Fatal("missing leRef")
	}
	leCtrl, _ := godot.ControlOf(app.Host(), leHandle)
	le, _ := Object.As[LineEdit.Instance](leCtrl.AsNode())

	// Simulate user typing mid-word at column 5 -> text becomes "Hello_World", caret at column 6.
	le.SetText("Hello_World")
	le.SetCaretColumn(6)
	Object.Call(le, "emit_signal", "text_changed", "Hello_World")
	app.Flush()

	if lineSig.Get() != "Hello_World" {
		t.Fatalf("expected lineSig='Hello_World', got %q", lineSig.Get())
	}
	if lineChanges != 1 {
		t.Fatalf("expected exactly 1 OnTextChange (no ping-pong), got %d", lineChanges)
	}
	if gotCol := le.CaretColumn(); gotCol != 6 {
		t.Fatalf("equal-string reactive write reset LineEdit CaretColumn: got %d, want 6", gotCol)
	}

	// Direct equal-string Host.SetString must also preserve arbitrary CaretColumn.
	le.SetCaretColumn(3)
	app.Host().SetString(leHandle.NodeID(), schema.PropText.ID, "Hello_World")
	if gotCol := le.CaretColumn(); gotCol != 3 {
		t.Fatalf("Host.SetString with equal string altered CaretColumn: got %d, want 3", gotCol)
	}

	// Verify TextEdit programmatic multi-line update causes 0 feedback echoes.
	teHandle, ok := teRef.Get()
	if !ok {
		t.Fatal("missing teRef")
	}
	teCtrl, _ := godot.ControlOf(app.Host(), teHandle)
	te, _ := Object.As[TextEdit.Instance](teCtrl.AsNode())

	multiChanges = 0
	multiSig.Set("alpha\nbeta\ngamma")
	app.Flush()
	if te.Text() != "alpha\nbeta\ngamma" {
		t.Fatalf("TextEdit programmatic sync mismatch: got %q", te.Text())
	}
	if multiChanges != 0 {
		t.Fatalf("programmatic TextEdit update caused %d feedback echoes (want 0)", multiChanges)
	}

	// Equal-string Host.SetString on TextEdit must preserve CaretLine & CaretColumn.
	te.SetCaretLine(1)
	te.SetCaretColumn(3)
	app.Host().SetString(teHandle.NodeID(), schema.PropText.ID, "alpha\nbeta\ngamma")
	if te.GetCaretLine() != 1 || te.GetCaretColumn() != 3 {
		t.Fatalf("equal-string write jumped TextEdit caret to (%d,%d), want (1,3)", te.GetCaretLine(), te.GetCaretColumn())
	}

	// Simulated user multi-line edit on TextEdit syncs back to multiSig without ping-pong or caret jump.
	te.SetText("alpha\nbeta_edited\ngamma")
	te.SetCaretLine(1)
	te.SetCaretColumn(11)
	Object.Call(te, "emit_signal", "text_changed")
	app.Flush()

	if multiSig.Get() != "alpha\nbeta_edited\ngamma" {
		t.Fatalf("TextEdit user edit did not sync to signal: got %q", multiSig.Get())
	}
	if multiChanges != 1 {
		t.Fatalf("expected 1 TextEdit change callback without ping-pong, got %d", multiChanges)
	}
	if te.GetCaretLine() != 1 || te.GetCaretColumn() != 11 {
		t.Fatalf("two-way model sync jumped TextEdit caret to (%d,%d), want (1,11)", te.GetCaretLine(), te.GetCaretColumn())
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
	}
}

// 3. Real InputEventKey (KEY_ESCAPE) dispatched through UIRootNode.ShortcutInput closes nested LIFO overlays one per press.
func TestGodotShortcutInputKeyEscapeNestedLIFOOverlays(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	srt := godot.NewRuntime()
	dialogOpen := srt.NewSignal(true)
	popoverOpen := srt.NewSignal(false)

	app := godot.MountApp(stage, ui.VBox(
		tkit.TDialog{
			Open:  runtime.Bind[bool](dialogOpen),
			Title: runtime.V("Outer Settings Modal"),
			Children: tkit.TPopover{
				Open:    runtime.Bind[bool](popoverOpen),
				Trigger: ui.Button("Nested Trigger"),
				Content: ui.Label("Nested Popover Body"),
			},
		},
	), godot.MountOptions{Runtime: srt})

	// Open nested TPopover inside the active TDialog so it pushes on top of the LIFO OverlayStack.
	popoverOpen.Set(true)
	app.Flush()

	if app.Overlays().Len() != 2 {
		t.Fatalf("expected 2 stacked LIFO overlays (modal + nested popover), got %d", app.Overlays().Len())
	}
	if _, ok := app.Host().FindByTestID("tdialog-card"); !ok {
		t.Fatal("expected outer tdialog-card mounted")
	}
	if _, ok := app.Host().FindByTestID("tpopover-card"); !ok {
		t.Fatal("expected inner tpopover-card mounted")
	}

	esc := InputEventKey.New()
	esc.SetKeycode(Input.KeyEscape)
	esc.SetPressed(true)

	// 1st Escape press: MUST dismiss ONLY the topmost nested TPopover, leaving TDialog open!
	app.RootNode().ShortcutInput(esc.AsInputEvent())
	if popoverOpen.Get() {
		t.Fatal("1st KEY_ESCAPE should have closed nested TPopover")
	}
	if !dialogOpen.Get() {
		t.Fatal("1st KEY_ESCAPE must NOT close outer TDialog while nested TPopover was open")
	}
	if app.Overlays().Len() != 1 {
		t.Fatalf("expected 1 remaining overlay after 1st Escape, got %d", app.Overlays().Len())
	}

	// 2nd Escape press: now dismisses the outer TDialog!
	app.RootNode().ShortcutInput(esc.AsInputEvent())
	if dialogOpen.Get() {
		t.Fatal("2nd KEY_ESCAPE should have closed outer TDialog")
	}
	if app.Overlays().Len() != 0 {
		t.Fatalf("expected 0 remaining overlays after 2nd Escape, got %d", app.Overlays().Len())
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
	}
}

type mapTextureResolver map[string]Texture2D.Instance

func (m mapTextureResolver) ResolveTexture(key string) (Texture2D.Instance, bool) {
	tex, ok := m[key]
	return tex, ok
}

func collectRichNodeKinds(nodes []richtext.Node, mask *uint32) {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		*mask |= 1 << uint(n.Kind())
		switch v := n.(type) {
		case richtext.StyleNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.ColorNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.BgColorNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.FontSizeNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.LinkNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.HintNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.ParagraphNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.HeadingNode:
			collectRichNodeKinds(v.Children, mask)
		case richtext.ListNode:
			for _, item := range v.Items {
				collectRichNodeKinds(item, mask)
			}
		case richtext.TableNode:
			for _, cell := range v.Cells {
				collectRichNodeKinds(cell.Children, mask)
			}
		}
	}
}

// 4. All 15 richtext AST nodes rendered into a real Godot RichTextLabel via RichTextSink + OnMetaClicked callback.
func TestGodotRichTextAll15ASTNodesAndOnMetaClicked(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	img := Image.CreateEmpty(4, 4, false, Image.FormatRgba8)
	tex := ImageTexture.CreateFromImage(img).AsTexture2D()
	resolver := mapTextureResolver{
		"icon-ok":  tex,
		"image-ok": tex,
	}

	doc := richtext.New(
		richtext.Heading(1, richtext.Text("HeadingOne")),
		richtext.Paragraph(style.AlignStart,
			richtext.Text("PlainSpan "),
			richtext.Bold(richtext.Text("BoldSpan")),
			richtext.Text(" "),
			richtext.Italic(richtext.Text("ItalicSpan")),
			richtext.Text(" "),
			richtext.Bold(richtext.Italic(richtext.Text("BoldItalicSpan"))),
			richtext.Text(" "),
			richtext.Underline(richtext.Text("UnderlineSpan")),
			richtext.Text(" "),
			richtext.Strike(richtext.Text("StrikeSpan")),
			richtext.Text(" "),
			richtext.Code("InlineCodeSpan"),
			richtext.Break(),
			richtext.Colored(style.Hex(0x22C55E), richtext.Text("ColorSpan")),
			richtext.Text(" "),
			richtext.BgColored(style.Hex(0x1E293B), richtext.Text("BgColorSpan")),
			richtext.Text(" "),
			richtext.Sized(18, richtext.Text("SizedSpan")),
			richtext.Text(" "),
			richtext.Hint("Tooltip explanation", richtext.Text("HintSpan")),
			richtext.Text(" "),
			richtext.Link("doc", "ast-15", "Open spec", richtext.Text("MetaLinkSpan")),
			richtext.Text(" "),
			richtext.Icon("icon-ok", 16, style.Hex(0x38BDF8)),
			richtext.Icon("icon-fallback", 16, style.RGBA{}),
			richtext.Image("image-ok", 24, 12, "ResolvedImgAlt"),
			richtext.Image("image-missing", 24, 12, "FallbackImgAlt"),
		),
		richtext.Paragraph(style.AlignCenter,
			richtext.Italic(richtext.Text("CenteredQuoteBlock")),
		),
		richtext.Paragraph(style.AlignEnd,
			richtext.Code("func CodeBlock() {}"),
		),
		richtext.Rule(2, style.Hex(0x64748B)),
		richtext.BulletList(
			richtext.ListItem(richtext.Text("BulletAlpha")),
			richtext.ListItem(richtext.Text("BulletBeta")),
		),
		richtext.OrderedList(
			richtext.ListItem(richtext.Text("OrderedOne")),
			richtext.ListItem(richtext.Text("OrderedTwo")),
		),
		richtext.Table(2,
			richtext.Cell(richtext.BoldText("HeaderLeft")),
			richtext.AlignedCell(style.AlignEnd, richtext.BoldText("HeaderRight")),
			richtext.Cell(richtext.Text("Row1Col1")),
			richtext.AlignedCell(style.AlignEnd, richtext.Text("Row1Col2")),
		),
	)

	var seenKinds uint32
	collectRichNodeKinds(doc.Nodes, &seenKinds)
	const wantAll15Kinds = (uint32(1) << 15) - 1
	if seenKinds != wantAll15Kinds {
		t.Fatalf("expected all 15 richtext.NodeKind AST types (mask 0x%x), got 0x%x", wantAll15Kinds, seenKinds)
	}

	var clickedEvents []schema.MetaLinkEvent
	app := godot.MountApp(stage,
		ui.RichText().
			Doc(doc).
			OnMetaClick(func(ev schema.MetaLinkEvent) {
				clickedEvents = append(clickedEvents, ev)
			}).
			TestID("all15-richtext"),
		godot.MountOptions{
			HostOptions: godot.HostOptions{
				Textures: resolver,
			},
		},
	)

	rtID, ok := app.Host().FindByTestID("all15-richtext")
	if !ok {
		t.Fatal("missing all15-richtext")
	}
	rtNode, _ := app.Host().NodeOf(rtID)
	rtl, _ := Object.As[RichTextLabel.Instance](rtNode)
	if rtl.BbcodeEnabled() {
		t.Fatal("RichTextLabel MUST keep BBCode permanently disabled")
	}

	parsed := rtl.GetParsedText()
	for _, want := range []string{
		"HeadingOne", "PlainSpan", "BoldSpan", "ItalicSpan", "BoldItalicSpan",
		"UnderlineSpan", "StrikeSpan", "InlineCodeSpan", "ColorSpan", "BgColorSpan",
		"SizedSpan", "HintSpan", "MetaLinkSpan", "[icon-fallback]", "FallbackImgAlt",
		"CenteredQuoteBlock", "func CodeBlock() {}",
		"BulletAlpha", "BulletBeta", "OrderedOne", "OrderedTwo",
		"HeaderLeft", "HeaderRight", "Row1Col1", "Row1Col2",
	} {
		if !strings.Contains(parsed, want) {
			t.Fatalf("RichTextLabel GetParsedText() missing %q; full text=%q", want, parsed)
		}
	}

	Object.Call(rtl, "emit_signal", "meta_clicked", "doc:ast-15")
	app.Flush()
	if len(clickedEvents) != 1 || clickedEvents[0].Kind != "doc" || clickedEvents[0].Payload != "ast-15" {
		t.Fatalf("unexpected OnMetaClicked events: %+v", clickedEvents)
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
	}
}

// 5. Real Godot viewport edge auto-flip on TSelect and TPopover (bottom-right trigger -> auto-flips above trigger, GlobalPosition != (0,0)).
func TestGodotViewportEdgeAutoFlipOnTSelectAndTPopover(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	srt := godot.NewRuntime()
	popOpen := srt.NewSignal(false)
	selOpen := srt.NewSignal(false)
	selVal := srt.NewSignal("opt1")

	var popWrapRef runtime.Ref[runtime.ControlHandle]
	var selWrapRef runtime.Ref[runtime.ControlHandle]

	// Mount inside a free-layout Control so we can place triggers near the bottom-right viewport edge.
	app := godot.MountApp(stage, ui.Control(
		ui.VBox(
			tkit.TPopover{
				Open:    runtime.Bind[bool](popOpen),
				Trigger: ui.Button("Edge Popover Trigger").MinSize(120, 28),
				Content: ui.Control().MinSize(220, 160),
			},
		).Ref(&popWrapRef),
		ui.VBox(
			tkit.TSelect{
				Open:       runtime.Bind[bool](selOpen),
				Value:      runtime.Bind[string](selVal),
				Searchable: runtime.V(true),
				Options: runtime.V([]tkit.SelectOption{
					{Value: "opt1", Label: "Option One"},
					{Value: "opt2", Label: "Option Two"},
					{Value: "opt3", Label: "Option Three"},
					{Value: "opt4", Label: "Option Four"},
					{Value: "opt5", Label: "Option Five"},
				}),
			},
		).Ref(&selWrapRef),
	), godot.MountOptions{Runtime: srt})

	vp := app.Host().ViewportRect()
	if vp.Size.X <= 0 || vp.Size.Y <= 0 {
		t.Fatalf("expected positive real Godot ViewportRect(), got %+v", vp)
	}

	trigPos := Vector2.XY{
		X: Float.X(vp.Right() - 130),
		Y: Float.X(vp.Bottom() - 32),
	}

	popWrapH, _ := popWrapRef.Get()
	popWrapCtrl, _ := godot.ControlOf(app.Host(), popWrapH)
	popWrapCtrl.SetGlobalPosition(trigPos)
	popWrapCtrl.SetSize(Vector2.XY{X: 120, Y: 28})

	selWrapH, _ := selWrapRef.Get()
	selWrapCtrl, _ := godot.ControlOf(app.Host(), selWrapH)
	selWrapCtrl.SetGlobalPosition(trigPos)
	selWrapCtrl.SetSize(Vector2.XY{X: 120, Y: 28})
	// Ensure inner TSelect trigger Button also reflects its placed geometry immediately.
	if selVBox, ok := Object.As[Control.Instance](selWrapCtrl.AsNode().GetChild(0)); ok {
		selVBox.SetGlobalPosition(trigPos)
		selVBox.SetSize(Vector2.XY{X: 120, Y: 28})
		if selBtn, ok := Object.As[Control.Instance](selVBox.AsNode().GetChild(0)); ok {
			selBtn.SetGlobalPosition(trigPos)
			selBtn.SetSize(Vector2.XY{X: 120, Y: 28})
		}
	}
	if popVBox, ok := Object.As[Control.Instance](popWrapCtrl.AsNode().GetChild(0)); ok {
		popVBox.SetGlobalPosition(trigPos)
		popVBox.SetSize(Vector2.XY{X: 120, Y: 28})
		if popTrigBox, ok := Object.As[Control.Instance](popVBox.AsNode().GetChild(0)); ok {
			popTrigBox.SetGlobalPosition(trigPos)
			popTrigBox.SetSize(Vector2.XY{X: 120, Y: 28})
		}
	}

	// Open TPopover near bottom-right -> popup in OverlayRoot MUST auto-flip above trigger and clamp inside right margin!
	popOpen.Set(true)
	app.Flush()

	popCardID, ok := app.Host().FindByTestID("tpopover-card")
	if !ok {
		t.Fatal("missing tpopover-card in OverlayRoot")
	}
	popCardNode, _ := app.Host().NodeOf(popCardID)
	popCardCtrl, _ := Object.As[Control.Instance](popCardNode)
	popPos := popCardCtrl.GlobalPosition()
	if popPos.X <= 0 || popPos.Y <= 0 {
		t.Fatalf("expected TPopover GlobalPosition != (0,0), got (%v, %v)", popPos.X, popPos.Y)
	}
	if float32(popPos.Y) >= float32(trigPos.Y) {
		t.Fatalf("expected bottom-edge TPopover to auto-flip ABOVE trigger (popY=%v, trigY=%v)", popPos.Y, trigPos.Y)
	}
	if float32(popPos.X)+220 > vp.Right() {
		t.Fatalf("expected right-edge TPopover X=%v clamped within viewport right=%v", popPos.X, vp.Right())
	}
	popOpen.Set(false)
	app.Flush()

	// Open TSelect near bottom-right -> dropdown in OverlayRoot MUST auto-flip above trigger!
	selOpen.Set(true)
	app.Flush()

	selPopupID, ok := app.Host().FindByTestID("tselect-popup")
	if !ok {
		t.Fatal("missing tselect-popup in OverlayRoot")
	}
	selPopupNode, _ := app.Host().NodeOf(selPopupID)
	selPopupCtrl, _ := Object.As[Control.Instance](selPopupNode)
	selPos := selPopupCtrl.GlobalPosition()
	if selPos.X <= 0 || selPos.Y <= 0 {
		t.Fatalf("expected TSelect GlobalPosition != (0,0), got (%v, %v)", selPos.X, selPos.Y)
	}
	if float32(selPos.Y) >= float32(trigPos.Y) {
		t.Fatalf("expected bottom-edge TSelect dropdown to auto-flip ABOVE trigger (selY=%v, trigY=%v)", selPos.Y, trigPos.Y)
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
	}
}

type thirdPartyBadgeSpec struct {
	Prefix string
	Count  int
}

// 6. Custom third-party widget registration via RegisterWidgetFactory + RegisterPropHandler + RegisterEventBinder.
func TestGodotOpenExtensionRegistriesThirdPartyWidget(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	extWidget := runtime.RegisterWidget("ThirdPartyBadgeButton", runtime.BaseButton)
	extTagProp := runtime.RegisterStringProp("thirdparty.badge_tag")
	extSpecProp := runtime.RegisterCustomProp[thirdPartyBadgeSpec]("thirdparty.badge_spec", func(a, b thirdPartyBadgeSpec) bool {
		return a == b
	})
	extActivateEv := runtime.RegisterEvent[string]("thirdparty.badge_activate")

	factoryCalls := 0
	godot.RegisterWidgetFactory(extWidget, func() Node.Instance {
		factoryCalls++
		b := Button.New()
		return b.AsNode()
	})
	godot.RegisterPropHandler(extTagProp.ID, func(h *godot.Host, id runtime.NodeID, node Node.Instance, val any) {
		if btn, ok := Object.As[Button.Instance](node); ok {
			tag, _ := val.(string)
			h.WithSuppress(id, func() {
				btn.SetText(tag)
			})
		}
	})
	var lastAppliedSpec thirdPartyBadgeSpec
	godot.RegisterPropHandler(extSpecProp.ID, func(_ *godot.Host, _ runtime.NodeID, node Node.Instance, val any) {
		if spec, ok := val.(thirdPartyBadgeSpec); ok {
			lastAppliedSpec = spec
			if btn, ok := Object.As[Button.Instance](node); ok {
				btn.AsControl().SetTooltipText(spec.Prefix)
			}
		}
	})
	godot.RegisterEventBinder(extActivateEv.ID, func(h *godot.Host, id runtime.NodeID, node Node.Instance, handler any) {
		fn, ok := handler.(func(string))
		btn, okBtn := Object.As[Button.Instance](node)
		if !ok || !okBtn {
			return
		}
		btn.AsBaseButton().OnPressed(func() {
			if h.CanFireEvent(id) {
				fn(btn.Text())
			}
		})
	})

	srt := godot.NewRuntime()
	tagSig := srt.NewSignal("Badge-v1")
	specSig := srt.NewSignal(thirdPartyBadgeSpec{Prefix: "Colony", Count: 3})
	var activatedPayloads []string

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		id := m.ElemBegin(extWidget)
		m.Host().SetTestID(id, "ext-badge")
		runtime.BindProp(m, id, extTagProp, runtime.S[string](tagSig))
		runtime.BindProp(m, id, extSpecProp, runtime.S[thirdPartyBadgeSpec](specSig))
		runtime.On(m, id, extActivateEv, func(payload string) {
			activatedPayloads = append(activatedPayloads, payload)
		})
		m.ElemEnd()
	})

	app := godot.MountApp(stage, view, godot.MountOptions{Runtime: srt})
	if factoryCalls != 1 {
		t.Fatalf("expected RegisterWidgetFactory constructor called once, got %d", factoryCalls)
	}
	if lastAppliedSpec != (thirdPartyBadgeSpec{Prefix: "Colony", Count: 3}) {
		t.Fatalf("unexpected initial custom struct prop: %+v", lastAppliedSpec)
	}

	badgeID, ok := app.Host().FindByTestID("ext-badge")
	if !ok {
		t.Fatal("missing ext-badge")
	}
	badgeNode, _ := app.Host().NodeOf(badgeID)
	badgeBtn, _ := Object.As[Button.Instance](badgeNode)
	if badgeBtn.Text() != "Badge-v1" || badgeBtn.AsControl().TooltipText() != "Colony" {
		t.Fatalf("unexpected badge props on Godot Button: text=%q tooltip=%q", badgeBtn.Text(), badgeBtn.AsControl().TooltipText())
	}

	tagSig.Set("Badge-v2")
	specSig.Set(thirdPartyBadgeSpec{Prefix: "Orbital", Count: 9})
	app.Flush()

	if badgeBtn.Text() != "Badge-v2" || lastAppliedSpec.Count != 9 {
		t.Fatalf("reactive third-party prop update failed: text=%q spec=%+v", badgeBtn.Text(), lastAppliedSpec)
	}

	Object.Call(badgeBtn, "emit_signal", "pressed")
	app.Flush()
	if len(activatedPayloads) != 1 || activatedPayloads[0] != "Badge-v2" {
		t.Fatalf("expected RegisterEventBinder callback with 'Badge-v2', got %+v", activatedPayloads)
	}

	app.Destroy()
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
	}
}

// Zero CGo feedback loops across all native controls, C++ Tween teardown safety, and generational ControlOf.
func TestGodotZeroCGoFeedbackLoopsTweenAndGenerationalControlOf(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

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

	echoCount := 0
	bumpEcho := func() { echoCount++ }

	var editRef runtime.Ref[runtime.ControlHandle]
	var triggerRef runtime.Ref[runtime.ControlHandle]
	var popupRef runtime.Ref[runtime.ControlHandle]

	view := ui.VBox(
		ui.CheckBox("Check").ModelPressed(runtime.Bind[bool](chkSig)).OnToggle(func(bool) { bumpEcho() }),
		ui.SpinBox().Range(0, 100, 1).ModelValue(runtime.Bind[float64](valSig)).OnValueChange(func(float64) { bumpEcho() }),
		ui.HSlider().Range(0, 100, 1).ModelValue(runtime.Bind[float64](valSig)).OnValueChange(func(float64) { bumpEcho() }),
		ui.LineEdit().Ref(&editRef).ModelText(runtime.Bind[string](textSig)).OnTextChange(func(string) { bumpEcho() }).TestID("gd-edit"),
		ui.TabBar().BindTabs(runtime.V([]string{"One", "Two"})).ModelTab(runtime.Bind[int](tabSig)),
		ui.Foldable("Section", ui.Label("Inside")).
			InSubSlot(runtime.SubSlotHeader, ui.Button("HdrBtn")).
			ModelFolded(runtime.Bind[bool](foldSig)),
		ui.Scroll(ui.Control().MinSize(800, 800)).
			MinSize(120, 120).
			ModelScrollX(runtime.Bind[int](scrollXSig)),
		ui.Tree().BindTreeSpec(runtime.S[schema.TreeSpec](treeSig)).OnTreeSelect(func(string) { bumpEcho() }),
		ui.Control(
			ui.Button("Near Bottom").Ref(&triggerRef),
			ui.Panel(ui.Label("Popup Body")).Ref(&popupRef).MinSize(180, 120),
		),
		ui.When(runtime.S[bool](showDialog),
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

	handle, ok := editRef.Get()
	if !ok {
		t.Fatal("expected editRef bound")
	}
	ctrl, ok := godot.ControlOf(app.Host(), handle)
	if !ok || ctrl == Control.Nil {
		t.Fatal("expected ControlOf to unwrap live LineEdit Control.Instance")
	}
	le, _ := Object.As[LineEdit.Instance](ctrl.AsNode())

	trigH, _ := triggerRef.Get()
	popH, _ := popupRef.Get()
	trigCtrl, _ := godot.ControlOf(app.Host(), trigH)
	popCtrl, _ := godot.ControlOf(app.Host(), popH)
	vp := app.Host().ViewportRect()
	trigCtrl.SetSize(Vector2.XY{X: 100, Y: 20})
	trigCtrl.SetGlobalPosition(Vector2.XY{X: 40, Y: Float.X(vp.Size.Y) - Float.X(24)})
	placeRes := godot.PositionPopup(popCtrl, trigCtrl, headless.BottomStart, 6, 8)
	if !placeRes.Flipped || placeRes.Placement != headless.TopStart {
		t.Fatalf("expected bottom-edge popup to auto-flip to TopStart, got %+v", placeRes)
	}

	showDialog.Set(false)
	app.Flush()
	modalID, stillHeld := app.Host().FindByTestID("gd-tween-modal")
	if !stillHeld {
		t.Fatal("expected gd-tween-modal held while C++ Leave Tween is active")
	}
	modalNode, _ := app.Host().NodeOf(modalID)
	modalObjID := Object.Instance(modalNode.AsObject()).ID()
	leObjID := Object.Instance(le.AsObject()).ID()
	appRootObjID := Object.Instance(app.Control().AsObject()).ID()

	app.Destroy()

	if staleCtrl, ok := godot.ControlOf(app.Host(), handle); ok || staleCtrl != Control.Nil {
		t.Fatal("expected generational ControlOf to reject stale handle after Destroy")
	}
	if app.Host().LiveNodes() != 0 {
		t.Fatalf("expected 0 live nodes after Destroy, got %d", app.Host().LiveNodes())
	}
	if stage.AsNode().GetChildCount() != 0 {
		t.Fatalf("expected 0 remaining stage children, got %d", stage.AsNode().GetChildCount())
	}
	if !isFreedOrQueuedForDeletion(modalObjID) || !isFreedOrQueuedForDeletion(leObjID) || !isFreedOrQueuedForDeletion(appRootObjID) {
		t.Fatal("expected all unmounted Godot C++ nodes freed or queued for deletion (0 un-freed orphan leaks)")
	}
}

func TestGodotAfterRenderSameFramePopupDynamicTextGrowthAutoFlip(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)

	srt := godot.NewRuntime()
	popOpen := srt.NewSignal(true)
	popText := srt.NewSignal("Short 1-line note")

	var wrapRef runtime.Ref[runtime.ControlHandle]
	app := godot.MountApp(stage, ui.Control(
		ui.VBox(
			tkit.TPopover{
				Open:    runtime.Bind[bool](popOpen),
				Trigger: ui.Button("Anchor Trigger").MinSize(120, 28),
				Content: ui.Label().BindText(runtime.S[string](popText)),
			},
		).Ref(&wrapRef),
	), godot.MountOptions{Runtime: srt})

	vp := app.Host().ViewportRect()
	// Leave 90px below the 28px-tall trigger: fits a 1-line popover below, overflows when 12 lines are appended.
	trigY := Float.X(vp.Bottom() - 118)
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
	initialRect := app.Host().GlobalRect(popID)
	trigBottom := float32(trigY) + 28
	if initialRect.Pos.Y <= trigBottom {
		t.Fatalf("expected 1-line Godot TPopover placed BELOW trigger (Y > %.1f), got %+v", trigBottom, initialRect)
	}

	// Same-frame dynamic text growth: 14 lines -> height > 2x and overflows viewport bottom -> flips ABOVE trigger!
	popText.Set(strings.Repeat("Godot 4.7 dynamic multiline diagnostic line\n", 13) + "Line 14")
	app.Flush()

	grownSize := app.Host().CombinedMinSize(popID)
	grownRect := app.Host().GlobalRect(popID)
	if grownSize.Y < initialRect.Size.Y*2 {
		t.Fatalf("expected Godot popup height to more than double, got initial=%.1f grown=%.1f", initialRect.Size.Y, grownSize.Y)
	}
	if grownRect.Pos.Y+grownSize.Y > float32(trigY) {
		t.Fatalf("expected grown Godot TPopover (H=%.1f) to flip ABOVE trigger (Y=%.1f) in same frame, got Pos=%+v",
			grownSize.Y, float32(trigY), grownRect.Pos)
	}

	// Shrink back to 1 line -> flips back BELOW trigger and shrinks bounding box in the same frame!
	popText.Set("Short 1-line note")
	app.Flush()
	shrunkRect := app.Host().GlobalRect(popID)
	if shrunkRect.Pos.Y <= trigBottom {
		t.Fatalf("expected shrunk Godot TPopover to flip back BELOW trigger (Y > %.1f), got %+v", trigBottom, shrunkRect)
	}
	if shrunkRect.Size.Y > initialRect.Size.Y+1 {
		t.Fatalf("expected shrunk Godot TPopover bounding box height to reset back to ~%.1f, got %.1f",
			initialRect.Size.Y, shrunkRect.Size.Y)
	}

	app.Destroy()
}
