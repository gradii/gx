package godot_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
	"graphics.gd/classdb/AccessibilityServer"
	"graphics.gd/classdb/Button"
	"graphics.gd/classdb/CanvasLayer"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Engine"
	"graphics.gd/classdb/Image"
	"graphics.gd/classdb/ImageTexture"
	"graphics.gd/classdb/Input"
	"graphics.gd/classdb/InputEventKey"
	"graphics.gd/classdb/InputEventMouseButton"
	"graphics.gd/classdb/InputEventMouseMotion"
	"graphics.gd/classdb/InputEventPanGesture"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/NinePatchRect"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/PanelContainer"
	"graphics.gd/classdb/ProgressBar"
	"graphics.gd/classdb/PropertyTweener"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/SceneTree"
	"graphics.gd/classdb/StyleBoxFlat"
	"graphics.gd/classdb/StyleBoxTexture"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/classdb/Theme"
	"graphics.gd/classdb/Tween"
	_ "graphics.gd/startup"
	"graphics.gd/variant/Callable"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Rect2"
	"graphics.gd/variant/Vector2"
)

type fatalSentinel struct{}

type channelTB struct {
	*testing.T
	calls    chan<- func(*testing.T)
	cleanups []func()
}

func (c *channelTB) Error(args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Error(args...) }
}
func (c *channelTB) Errorf(format string, args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Errorf(format, args...) }
}
func (c *channelTB) Fatal(args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Fatal(args...) }
	panic(fatalSentinel{})
}
func (c *channelTB) Fatalf(format string, args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Fatalf(format, args...) }
	panic(fatalSentinel{})
}
func (c *channelTB) FailNow() {
	c.calls <- func(t *testing.T) { t.Helper(); t.FailNow() }
	panic(fatalSentinel{})
}
func (c *channelTB) Fail() {
	c.calls <- func(t *testing.T) { t.Fail() }
}
func (c *channelTB) Log(args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Log(args...) }
}
func (c *channelTB) Logf(format string, args ...any) {
	c.calls <- func(t *testing.T) { t.Helper(); t.Logf(format, args...) }
}
func (c *channelTB) Cleanup(fn func()) {
	c.cleanups = append(c.cleanups, fn)
}

func isLoadedInGodotHost() bool {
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

// runOnMain dispatches fn onto Godot's OS main thread via Callable.Defer and blocks
// until it completes (running registered Cleanups in LIFO order on the main thread
// before returning, while forwarding Fatal/Error calls back to the testing goroutine).
func runOnMain(t *testing.T, fn func(t testing.TB)) {
	t.Helper()
	if !isLoadedInGodotHost() {
		t.Skip("skipping Godot 4.8 SceneTree integration test outside c-shared Godot host (run bash examples/scripts/gd-test.sh)")
	}
	calls := make(chan func(*testing.T), 16)
	Callable.Defer(Callable.New(func() {
		ctb := &channelTB{T: t, calls: calls}
		defer close(calls)
		defer func() {
			for i := len(ctb.cleanups) - 1; i >= 0; i-- {
				ctb.cleanups[i]()
			}
		}()
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(fatalSentinel); !ok {
					panic(r)
				}
			}
		}()
		fn(ctb)
	}))
	for call := range calls {
		call(t)
	}
}

func requireSceneTree(t testing.TB) SceneTree.Instance {
	t.Helper()
	if !isLoadedInGodotHost() {
		t.Skip("skipping Godot 4.8 SceneTree integration test outside c-shared Godot host (run bash examples/scripts/gd-test.sh)")
	}
	tree, ok := Object.As[SceneTree.Instance](Engine.GetMainLoop())
	if !ok {
		t.Fatal("gx/godot integration tests require the Godot 4.8 SceneTree headless runner")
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

func mountStage(t testing.TB, tree SceneTree.Instance) Control.Instance {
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
	runOnMain(t, func(t testing.TB) {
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
	})
}

// 2. LineEdit equal-string reactive write preserves CaretColumn + TextEdit multi-line two-way model: sync.
func TestGodotLineEditCaretPreservationAndTextEditMultilineModelSync(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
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
	})
}

// 3. Real InputEventKey (KEY_ESCAPE) dispatched through UIRootNode.ShortcutInput closes nested LIFO overlays one per press.
func TestGodotShortcutInputKeyEscapeNestedLIFOOverlays(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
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
	})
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
	runOnMain(t, func(t testing.TB) {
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
	})
}

// 5. Real Godot viewport edge auto-flip on TSelect and TPopover (bottom-right trigger -> auto-flips above trigger, GlobalPosition != (0,0)).
func TestGodotViewportEdgeAutoFlipOnTSelectAndTPopover(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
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
	})
}

type thirdPartyBadgeSpec struct {
	Prefix string
	Count  int
}

// 6. Custom third-party widget registration via RegisterWidgetFactory + RegisterPropHandler + RegisterEventBinder.
func TestGodotOpenExtensionRegistriesThirdPartyWidget(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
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
	})
}

// Zero CGo feedback loops across all native controls, C++ Tween teardown safety, and generational ControlOf.
func TestGodotZeroCGoFeedbackLoopsTweenAndGenerationalControlOf(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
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
	})
}

func TestGodotAfterRenderSameFramePopupDynamicTextGrowthAutoFlip(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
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
	})
}

func newFrameStepper(t *testing.T, tree SceneTree.Instance) func(frames int) {
	t.Helper()
	var armed atomic.Bool
	done := make(chan struct{}, 1)
	endOfFrame := Callable.New(func() {
		select {
		case done <- struct{}{}:
		default:
		}
	})
	onFrame := Callable.New(func() {
		if armed.CompareAndSwap(true, false) {
			Callable.Defer(endOfFrame)
		}
	})
	Object.Call(tree, "connect", "process_frame", onFrame)
	t.Cleanup(func() {
		Object.Call(tree, "disconnect", "process_frame", onFrame)
	})
	return func(frames int) {
		t.Helper()
		for i := 0; i < frames; i++ {
			armed.Store(true)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("timed out waiting for Godot process frame %d/%d", i+1, frames)
			}
		}
	}
}

// Step 9 Acid Test: True Zoneless on-demand wakeup in Godot 4.7.
// Advancing 10 consecutive idle frames triggers strictly 0 App.Flush() runs
// (IsProcessing() == false); mutating a signal on frame 11 wakes UIRootNode once
// so frame 12 flushes strictly 1 time and immediately returns to SetProcess(false).
func TestGodotZonelessIdleFramesZeroFlushesAndSingleFrameWakeup(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)
	stepFrames := newFrameStepper(t, tree)

	srt := godot.NewRuntime()
	statusSig := srt.NewSignal("Idle-0")
	hiddenSig := srt.NewSignal("Hidden-0")
	effectOnlySig := srt.NewSignal(0)
	var effectObserved atomic.Int64

	app := godot.MountApp(stage, ui.VBox(
		ui.Label().BindText(runtime.S[string](statusSig)).TestID("zoneless-lbl"),
		ui.Comp("HiddenSub", func(_ *runtime.Ctx) runtime.View {
			return ui.Label().BindText(runtime.S[string](hiddenSig))
		}).WithMods(runtime.Mods{Hidden: runtime.V(true)}),
		ui.Comp("EffectProbe", func(c *runtime.Ctx) runtime.View {
			c.Effect("probe", func() {
				effectObserved.Store(int64(effectOnlySig.Get()))
			})
			return ui.Label().Text("fx")
		}),
	), godot.MountOptions{Runtime: srt})
	defer app.Destroy()

	rootNode := app.Control().AsNode()
	if rootNode.IsProcessing() {
		t.Fatal("expected UIRootNode IsProcessing() == false immediately after quiescent MountApp")
	}
	if got := app.FlushCount(); got != 0 {
		t.Fatalf("expected 0 post-mount FlushCount() initially, got %d", got)
	}

	// Frames 1..10: advance 10 consecutive idle Godot frames -> strictly 0 flushes!
	startEngineFrame := Engine.GetProcessFrames()
	stepFrames(10)
	elapsedFrames := Engine.GetProcessFrames() - startEngineFrame
	if elapsedFrames < 10 {
		t.Fatalf("expected >= 10 real Godot process frames elapsed, got %d", elapsedFrames)
	}
	if got := app.FlushCount(); got != 0 {
		t.Fatalf("expected strictly 0 App.Flush() runs across 10 idle frames, got %d", got)
	}
	if rootNode.IsProcessing() {
		t.Fatal("expected UIRootNode to remain in SetProcess(false) across 10 idle frames")
	}

	// Frame 11: mutate signal (coalescing multiple writes) WITHOUT manual app.Flush().
	stepFrames(1)
	for i := 1; i <= 10; i++ {
		statusSig.Set("Frame-11-intermediate")
	}
	statusSig.Set("Frame-11-settled")
	if !rootNode.IsProcessing() {
		t.Fatal("expected 0->1 dirty edge on frame 11 to arm SetProcess(true)")
	}
	if got := app.FlushCount(); got != 0 {
		t.Fatalf("expected FlushCount() still 0 prior to frame 12 _process, got %d", got)
	}

	// Frame 12: advance 1 frame -> flushes strictly 1 time, updates C++ Label, and returns to SetProcess(false)!
	stepFrames(1)
	if got := app.FlushCount(); got != 1 {
		t.Fatalf("expected strictly 1 App.Flush() on frame 12, got %d", got)
	}
	if rootNode.IsProcessing() {
		t.Fatal("expected UIRootNode to immediately return to SetProcess(false) after frame 12 flush")
	}
	lblID, ok := app.Host().FindByTestID("zoneless-lbl")
	if !ok {
		t.Fatal("missing zoneless-lbl")
	}
	lblNode, _ := app.Host().NodeOf(lblID)
	lbl, _ := Object.As[Label.Instance](lblNode)
	if lbl.Text() != "Frame-11-settled" {
		t.Fatalf("expected C++ Label text updated to 'Frame-11-settled' on frame 12, got %q", lbl.Text())
	}

	// Hidden subtree silence: mutating a signal inside hidden=true subtree across 5 frames wakes 0 times!
	hiddenSig.Set("Hidden-Noise")
	if rootNode.IsProcessing() {
		t.Fatal("expected signal mutation inside hidden=true subtree NOT to wake UIRootNode")
	}
	stepFrames(5)
	if got := app.FlushCount(); got != 1 {
		t.Fatalf("expected FlushCount() to remain 1 across 5 more idle frames, got %d", got)
	}

	// Pure Effect wakeup: mutating a signal tracked ONLY by c.Effect wakes via Runtime.SetScheduler, flushes once, and sleeps again!
	effectOnlySig.Set(77)
	if !rootNode.IsProcessing() {
		t.Fatal("expected pure c.Effect dirty edge to arm SetProcess(true)")
	}
	stepFrames(1)
	if got := app.FlushCount(); got != 2 || effectObserved.Load() != 77 || rootNode.IsProcessing() {
		t.Fatalf("expected pure Effect flush (FlushCount=2, effectObserved=77, IsProcessing=false), got flushes=%d val=%d proc=%v",
			app.FlushCount(), effectObserved.Load(), rootNode.IsProcessing())
	}
}

func mustFindID(t testing.TB, h *godot.Host, testID string) runtime.NodeID {
	t.Helper()
	id, ok := h.FindByTestID(testID)
	if !ok {
		t.Fatalf("missing Godot node with testID=%q", testID)
	}
	return id
}

func TestGodotZonelessBoundaryCasesDetachedMountCanvasLayerMultiHUDAndAsyncWakeup(t *testing.T) {
	tree := requireSceneTree(t)
	stage := mountStage(t, tree)
	stepFrames := newFrameStepper(t, tree)

	// Boundary 1: Detached MountApp(Control.Nil) WITHOUT AfterRender hooks -> AddChild -> 0 extra flushes & immediate sleep!
	{
		detachedNoHooks := godot.MountApp(Control.Nil, ui.Label("Detached Static"), godot.MountOptions{})
		stage.AsNode().AddChild(detachedNoHooks.Control().AsNode())
		if detachedNoHooks.Control().AsNode().IsProcessing() {
			t.Fatal("expected detached App without AfterRender hooks to stay SetProcess(false) after Ready()")
		}
		stepFrames(3)
		if got := detachedNoHooks.FlushCount(); got != 0 {
			t.Fatalf("expected 0 post-mount flushes for detached App without AfterRender hooks, got %d", got)
		}
		detachedNoHooks.Destroy()
	}

	// Boundary 2: Detached MountApp(Control.Nil) WITH open TPopover (AfterEveryRender) -> AddChild triggers
	// Ready() RequestAfterRender() -> Frame 1 re-anchors above bottom-edge trigger and returns to SetProcess(false)!
	{
		srt := godot.NewRuntime()
		openSig := srt.NewSignal(true)
		var wrapRef runtime.Ref[runtime.ControlHandle]
		detachedPop := godot.MountApp(Control.Nil, ui.Control(
			ui.VBox(
				tkit.TPopover{
					Open:    runtime.Bind[bool](openSig),
					Trigger: ui.Button("Detached Trigger").MinSize(120, 28),
					Content: ui.Label(strings.Repeat("Tall detached popup line\n", 10) + "End"),
				},
			).Ref(&wrapRef),
		), godot.MountOptions{Runtime: srt})

		stage.AsNode().AddChild(detachedPop.Control().AsNode())
		vp := detachedPop.Host().ViewportRect()
		trigY := Float.X(vp.Bottom() - 60)
		trigPos := Vector2.XY{X: 140, Y: trigY}
		wrapH, _ := wrapRef.Get()
		wrapCtrl, _ := godot.ControlOf(detachedPop.Host(), wrapH)
		wrapCtrl.SetSize(Vector2.XY{X: 120, Y: 28})
		wrapCtrl.SetGlobalPosition(trigPos)
		if innerVBox, ok := Object.As[Control.Instance](wrapCtrl.AsNode().GetChild(0)); ok {
			innerVBox.SetSize(Vector2.XY{X: 120, Y: 28})
			innerVBox.SetGlobalPosition(trigPos)
		}

		// Ready() queued 1 AfterRender wakeup on entering SceneTree -> advance 1 frame!
		stepFrames(1)
		if got := detachedPop.FlushCount(); got != 1 {
			t.Fatalf("expected 1 Ready()-triggered AfterRender flush on frame 1, got %d", got)
		}
		if detachedPop.Control().AsNode().IsProcessing() {
			t.Fatal("expected detachedPop to return to SetProcess(false) right after Frame 1 anchor pass")
		}
		popID, ok := detachedPop.Host().FindByTestID("tpopover-card")
		if !ok {
			t.Fatal("missing tpopover-card in detachedPop")
		}
		popRect := detachedPop.Host().GlobalRect(popID)
		if popRect.Pos.Y >= float32(trigY) {
			t.Fatalf("expected detachedPop to auto-flip ABOVE bottom-edge trigger (Y < %.1f) on Frame 1, got %+v",
				float32(trigY), popRect)
		}
		detachedPop.Destroy()
	}

	// Boundary 3: Non-Control CanvasLayer parent (rootCtrl == Control.Nil) & off-tree Control.New() deterministic Flush().
	runOnMain(t, func(t testing.TB) {
		cl := CanvasLayer.New()
		stage.AsNode().AddChild(cl.AsNode())
		host := godot.NewHost(godot.HostOptions{})
		parentID := host.WrapExternalParent(cl.AsNode())
		srt := godot.NewRuntime()
		nextRan := 0
		fxRan := 0
		sig := srt.NewSignal(1)
		root := runtime.MountRoot(srt, host, parentID, ui.Comp("CanvasLayerProbe", func(c *runtime.Ctx) runtime.View {
			c.AfterNextRender(runtime.AfterRenderSpec{Read: func() { nextRan++ }})
			c.AfterRenderEffect(runtime.AfterRenderSpec{EarlyRead: func() { _ = sig.Get(); fxRan++ }})
			return ui.Label().Text("in-canvas-layer")
		}))
		if nextRan != 1 || fxRan != 1 {
			t.Fatalf("expected CanvasLayer AfterNextRender=1 & AfterRenderEffect=1 (no deadlock), got next=%d fx=%d", nextRan, fxRan)
		}
		sig.Set(2)
		root.Flush()
		if nextRan != 1 || fxRan != 2 {
			t.Fatalf("expected CanvasLayer AfterRenderEffect update fx=2, got next=%d fx=%d", nextRan, fxRan)
		}
		root.Destroy()
		stage.AsNode().RemoveChild(cl.AsNode())
		cl.AsNode().QueueFree()

		// Off-tree Control.New() (never added to SceneTree) deterministic Flush():
		offBox := Control.New()
		offSrt := godot.NewRuntime()
		offSig := offSrt.NewSignal(10)
		offRuns := 0
		offApp := godot.MountApp(offBox, ui.Comp("OffTreeProbe", func(c *runtime.Ctx) runtime.View {
			c.AfterRenderEffect(runtime.AfterRenderSpec{EarlyRead: func() { _ = offSig.Get(); offRuns++ }})
			return ui.Label().Text("off-tree")
		}), godot.MountOptions{Runtime: offSrt})
		offSig.Set(20)
		offApp.Flush()
		if offRuns != 2 {
			t.Fatalf("expected deterministic off-tree Flush() to execute AfterRenderEffect twice, got %d", offRuns)
		}
		offApp.Destroy()
		offBox.AsNode().QueueFree()
	})

	// Boundary 4 & 5: Overlapping & 20x repeated Multi-HUD create/destroy sharing 1 *signals.Runtime
	// + real background goroutine ScheduleAsync wakeup without clobbering or data races!
	{
		sharedRT := godot.NewRuntime()
		asyncVal := sharedRT.NewSignal(0)
		var hud2EffectObserved atomic.Int64

		oldHUD := godot.MountApp(stage, ui.Label("Old HUD"), godot.MountOptions{Runtime: sharedRT})
		// Overlap: mount surviving hud2 BEFORE destroying oldHUD (simulating cross-fade scene transition)!
		hud2 := godot.MountApp(stage, ui.VBox(
			ui.Label().BindText(runtime.Fn(func() string {
				return fmt.Sprintf("Async-%d", asyncVal.Get())
			})).TestID("hud2-async-lbl"),
			ui.Comp("HUD2Effect", func(c *runtime.Ctx) runtime.View {
				c.Effect("hud2fx", func() {
					hud2EffectObserved.Store(int64(asyncVal.Get()))
				})
				return ui.Label().Text("ok")
			}),
		), godot.MountOptions{Runtime: sharedRT})
		defer hud2.Destroy()

		// Destroy oldHUD after hud2 mounted, plus 20 rapid transient HUD mount/destroy cycles on sharedRT!
		oldHUD.Destroy()
		for i := 0; i < 20; i++ {
			transient := godot.MountApp(stage, ui.Label("Transient"), godot.MountOptions{Runtime: sharedRT})
			transient.Destroy()
		}

		if hud2.Control().AsNode().IsProcessing() {
			t.Fatal("expected surviving hud2 to remain asleep (SetProcess(false)) after sibling HUD churn")
		}

		// Fire ScheduleAsync from a real background goroutine while hud2 is asleep!
		dispatched := make(chan struct{})
		go func() {
			sharedRT.ScheduleAsync(func() {
				asyncVal.Set(2026)
			})
			close(dispatched)
		}()
		<-dispatched

		// Step 2 frames so background wakeup + Process flush settle deterministically.
		stepFrames(2)
		if got := hud2EffectObserved.Load(); got != 2026 {
			t.Fatalf("expected surviving hud2 Effect to wake from background ScheduleAsync and observe 2026, got %d", got)
		}
		if hud2.Control().AsNode().IsProcessing() {
			t.Fatal("expected surviving hud2 to return to SetProcess(false) after draining ScheduleAsync")
		}
		lblID, ok := hud2.Host().FindByTestID("hud2-async-lbl")
		if !ok {
			t.Fatal("missing hud2-async-lbl")
		}
		lblNode, _ := hud2.Host().NodeOf(lblID)
		lbl, _ := Object.As[Label.Instance](lblNode)
		if lbl.Text() != "Async-2026" {
			t.Fatalf("expected hud2 C++ Label updated to 'Async-2026', got %q", lbl.Text())
		}
		hud2.Destroy() // Destroy() is also deferred above -> exercises Destroy() idempotency too!
	}

	// Boundary 6: Simultaneous coexisting Multi-HUDs (TopHUD + BottomHUD) both alive on 1 Runtime
	// + custom prevSched restoration after the last HUD is destroyed!
	{
		var prevSchedCalls atomic.Int64
		customRT := signals.NewRuntime(signals.RuntimeOptions{
			Scheduler:  func(func()) { prevSchedCalls.Add(1) },
			OwnerCheck: signals.SerialGoroutines,
		})
		sharedNum := customRT.NewSignal(1)
		var topFx, botFx atomic.Int64

		var topHUD, botHUD *godot.App
		runOnMain(t, func(t testing.TB) {
			topHUD = godot.MountApp(stage, ui.VBox(
				ui.Label().BindText(runtime.Fn(func() string { return fmt.Sprintf("Top-%d", sharedNum.Get()) })).TestID("coexist-top-lbl"),
				ui.Comp("TopFx", func(c *runtime.Ctx) runtime.View {
					c.Effect("top", func() { topFx.Store(int64(sharedNum.Get())) })
					return ui.Label().Text("t")
				}),
			), godot.MountOptions{Runtime: customRT})

			botHUD = godot.MountApp(stage, ui.VBox(
				ui.Label().BindText(runtime.Fn(func() string { return fmt.Sprintf("Bot-%d", sharedNum.Get()) })).TestID("coexist-bot-lbl"),
				ui.Comp("BotFx", func(c *runtime.Ctx) runtime.View {
					c.Effect("bot", func() { botFx.Store(int64(sharedNum.Get())) })
					return ui.Label().Text("b")
				}),
			), godot.MountOptions{Runtime: customRT})

			if topHUD.Control().AsNode().IsProcessing() || botHUD.Control().AsNode().IsProcessing() {
				t.Fatal("expected both coexisting HUDs to start asleep (SetProcess(false))")
			}

			// Mutate shared signal once on Godot main thread -> BOTH coexisting HUDs wake up!
			sharedNum.Set(88)
			if !topHUD.Control().AsNode().IsProcessing() || !botHUD.Control().AsNode().IsProcessing() {
				t.Fatal("expected shared signal mutation to wake BOTH topHUD and botHUD")
			}
		})
		stepFrames(1)
		var topLbl, botLbl Label.Instance
		runOnMain(t, func(t testing.TB) {
			if topHUD.Control().AsNode().IsProcessing() || botHUD.Control().AsNode().IsProcessing() {
				t.Fatal("expected both coexisting HUDs to return to SetProcess(false) after flush")
			}
			topNode, _ := topHUD.Host().NodeOf(mustFindID(t, topHUD.Host(), "coexist-top-lbl"))
			botNode, _ := botHUD.Host().NodeOf(mustFindID(t, botHUD.Host(), "coexist-bot-lbl"))
			topLbl, _ = Object.As[Label.Instance](topNode)
			botLbl, _ = Object.As[Label.Instance](botNode)
			if topLbl.Text() != "Top-88" || botLbl.Text() != "Bot-88" || topFx.Load() != 88 || botFx.Load() != 88 {
				t.Fatalf("simultaneous multi-HUD sync mismatch: top=%q/%d bot=%q/%d",
					topLbl.Text(), topFx.Load(), botLbl.Text(), botFx.Load())
			}

			// Destroy topHUD -> botHUD still wakes & updates cleanly!
			topHUD.Destroy()
			sharedNum.Set(99)
		})
		stepFrames(1)
		runOnMain(t, func(t testing.TB) {
			if botLbl.Text() != "Bot-99" || botFx.Load() != 99 {
				t.Fatalf("expected surviving botHUD to update to Bot-99, got %q/%d", botLbl.Text(), botFx.Load())
			}

			// Destroy last HUD (botHUD) -> customRT's original prevSched MUST be restored (0 map leak)!
			botHUD.Destroy()
		})
		beforeRestoreCount := prevSchedCalls.Load()
		standaloneFx := customRT.Effect(func() { _ = sharedNum.Get() })
		customRT.Flush()
		sharedNum.Set(100)
		if prevSchedCalls.Load() <= beforeRestoreCount {
			t.Fatal("expected original Runtime scheduler restored after last HUD Destroy()")
		}
		standaloneFx.Destroy()
	}

	// Boundary 7: Concurrent background goroutines hammering ScheduleAsync AT THE EXACT MOMENT
	// app.Destroy() runs + advancing frames past C++ _flush_delete_queue memdelete (ObjectDB wakeNodeID safety)!
	for round := 0; round < 10; round++ {
		raceRT := godot.NewRuntime()
		raceSig := raceRT.NewSignal(0)
		victim := godot.MountApp(stage, ui.Label().BindText(runtime.Fn(func() string {
			return fmt.Sprintf("R-%d", raceSig.Get())
		})), godot.MountOptions{Runtime: raceRT})

		var wg sync.WaitGroup
		gun := make(chan struct{})
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(v int) {
				defer wg.Done()
				<-gun
				for k := 0; k < 8; k++ {
					raceRT.ScheduleAsync(func() {
						raceSig.Set(v + k)
					})
				}
			}(g * 10)
		}
		close(gun)
		victim.Destroy()
		stepFrames(2) // forces Godot C++ _flush_delete_queue memdelete while background calls drain!
		wg.Wait()
	}

	// Boundary 8: Detached MountApp(Control.Nil) + Signal mutated WHILE STILL DETACHED -> then AddChild!
	{
		preRT := godot.NewRuntime()
		preSig := preRT.NewSignal("Cold-Boot")
		preApp := godot.MountApp(Control.Nil, ui.Label().BindText(runtime.S[string](preSig)).TestID("prewarm-lbl"),
			godot.MountOptions{Runtime: preRT})
		// Mutate signal BEFORE attaching to SceneTree (without manual Flush):
		preSig.Set("Mutated-While-Detached")
		stage.AsNode().AddChild(preApp.Control().AsNode())
		stepFrames(1)
		if preApp.FlushCount() != 1 || preApp.Control().AsNode().IsProcessing() {
			t.Fatalf("expected detached mutation to auto-flush once on Frame 1 and sleep, got flushes=%d proc=%v",
				preApp.FlushCount(), preApp.Control().AsNode().IsProcessing())
		}
		preNode, _ := preApp.Host().NodeOf(mustFindID(t, preApp.Host(), "prewarm-lbl"))
		preLbl, _ := Object.As[Label.Instance](preNode)
		if preLbl.Text() != "Mutated-While-Detached" {
			t.Fatalf("expected prewarmed label 'Mutated-While-Detached', got %q", preLbl.Text())
		}
		preApp.Destroy()
	}

	// Boundary 9: Reactive Unhide (hideSig: true -> false) + Asleep Button Click & Escape ShortcutInput
	// + 15 full whole-HUD MountApp -> Destroy recreations!
	{
		uiRT := godot.NewRuntime()
		hideTab := uiRT.NewSignal(true)
		tabText := uiRT.NewSignal("Hidden-Init")
		modalOpen := uiRT.NewSignal(false)
		clicks := uiRT.NewSignal(0)
		nextRenderCount := 0

		hud := godot.MountApp(stage, ui.VBox(
			ui.Button("WakeClick").OnClick(func() {
				clicks.Set(clicks.Get() + 1)
				modalOpen.Set(true)
			}).TestID("asleep-btn"),
			ui.Label().BindText(runtime.Fn(func() string { return fmt.Sprintf("Clicks-%d", clicks.Get()) })).TestID("asleep-clicks"),
			ui.Comp("DeferredTab", func(c *runtime.Ctx) runtime.View {
				c.AfterNextRender(runtime.AfterRenderSpec{Read: func() { nextRenderCount++ }})
				return ui.Label().BindText(runtime.S[string](tabText)).TestID("deferred-tab-lbl")
			}).WithMods(runtime.Mods{Hidden: runtime.S[bool](hideTab)}),
			tkit.TDialog{
				Open:     runtime.Bind[bool](modalOpen),
				Title:    runtime.V("WakeModal"),
				Children: ui.Label("Body").TestID("wake-modal-body"),
			},
		), godot.MountOptions{Runtime: uiRT})

		// Mutate tabText while hidden -> 0 wakeups across 3 frames!
		tabText.Set("Revealed-Fresh")
		stepFrames(3)
		if hud.FlushCount() != 0 || nextRenderCount != 0 || hud.Control().AsNode().IsProcessing() {
			t.Fatalf("expected 0 wakeups while reactive tab hidden, got flushes=%d next=%d", hud.FlushCount(), nextRenderCount)
		}

		// Unhide reactive tab -> wakes once, updates C++ Label + fires deferred AfterNextRender, then sleeps!
		hideTab.Set(false)
		stepFrames(1)
		tabNode, _ := hud.Host().NodeOf(mustFindID(t, hud.Host(), "deferred-tab-lbl"))
		tabLbl, _ := Object.As[Label.Instance](tabNode)
		if tabLbl.Text() != "Revealed-Fresh" || nextRenderCount != 1 || hud.Control().AsNode().IsProcessing() {
			t.Fatalf("reactive unhide failed: text=%q next=%d proc=%v",
				tabLbl.Text(), nextRenderCount, hud.Control().AsNode().IsProcessing())
		}

		// Click real Godot Button while asleep (without manual Flush) -> wakes Process strictly once, opens TDialog, and sleeps!
		flushesBeforeClick := hud.FlushCount()
		btnNode, _ := hud.Host().NodeOf(mustFindID(t, hud.Host(), "asleep-btn"))
		Object.Call(btnNode, "emit_signal", "pressed")
		stepFrames(1)
		if hud.FlushCount() != flushesBeforeClick+1 {
			t.Fatalf("expected Button press while asleep to wake Process strictly once (%d -> %d), got %d",
				flushesBeforeClick, flushesBeforeClick+1, hud.FlushCount())
		}
		if _, open := hud.Host().FindByTestID("wake-modal-body"); !open || hud.Control().AsNode().IsProcessing() {
			t.Fatal("expected TDialog mounted via auto-wake Process and UIRootNode back to SetProcess(false)")
		}

		// Press Escape via ShortcutInput while asleep -> closes TDialog synchronously (while C++ Leave Tween runs at 0 Go Process wakeups)!
		esc := InputEventKey.New()
		esc.SetKeycode(Input.KeyEscape)
		esc.SetPressed(true)
		hud.RootNode().ShortcutInput(esc.AsInputEvent())
		if modalOpen.Get() || hud.Overlays().Len() != 0 || hud.Control().AsNode().IsProcessing() {
			t.Fatalf("expected Escape ShortcutInput to close TDialog (open=%v overlays=%d) and remain SetProcess(false) (proc=%v)",
				modalOpen.Get(), hud.Overlays().Len(), hud.Control().AsNode().IsProcessing())
		}
		flushesAfterEsc := hud.FlushCount()
		stepFrames(3)
		if hud.FlushCount() != flushesAfterEsc {
			t.Fatalf("expected 0 extra flushes across 3 frames after Escape close, got %d -> %d", flushesAfterEsc, hud.FlushCount())
		}
		hud.Destroy()

		// 15 full whole-HUD MountApp -> Destroy cycles in real Godot!
		wholeHUDNextRuns := 0
		for i := 0; i < 15; i++ {
			cycleApp := godot.MountApp(stage, ui.Comp("CycleHUD", func(c *runtime.Ctx) runtime.View {
				c.AfterNextRender(runtime.AfterRenderSpec{Read: func() { wholeHUDNextRuns++ }})
				return ui.Label("cycle")
			}), godot.MountOptions{})
			stepFrames(1)
			cycleApp.Destroy()
		}
		if wholeHUDNextRuns != 15 || stage.AsNode().GetChildCount() != 0 {
			t.Fatalf("whole-HUD 15x cycle mismatch: nextRuns=%d children=%d",
				wholeHUDNextRuns, stage.AsNode().GetChildCount())
		}
	}
}

func TestGodotReparentKeepLocalTransformSameParentAndBookmarkIndex(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)
		var (
			boxRef    runtime.Ref[runtime.ControlHandle]
			targetRef runtime.Ref[runtime.ControlHandle]
			anchor    *runtime.PortalAnchor
		)
		app := godot.MountApp(stage, ui.VBox(
			ui.HBox(
				ui.Label("A"),
				ui.Panel(ui.Label("Video")).Ref(&boxRef),
				ui.Label("B"),
			).Ref(&targetRef),
			ui.HBox(
				ui.Label("Before"),
				runtime.ViewFunc(func(m *runtime.Assembler) {
					anchor = m.NewInlinePortalAnchor(nil)
				}),
				ui.Label("After"),
			),
		), godot.MountOptions{})
		defer app.Destroy()

		panelHandle := boxRef.Must()
		panelID := panelHandle.NodeID()
		panelCtrl, ok := godot.ControlOf(app.Host(), panelHandle)
		if !ok {
			t.Fatal("expected Control.Instance for panelHandle")
		}
		// Simulate a non-zero offset position before borrowing so keep_global_transform=false reset is verified.
		panelCtrl.SetPosition(Vector2.XY{X: 320, Y: 240})

		borrowed, err := anchor.BorrowNode(panelID)
		if err != nil {
			t.Fatalf("BorrowNode in Godot failed: %v", err)
		}
		if pos := panelCtrl.Position(); pos.Y != 0 || pos.X == 320 {
			t.Fatalf("expected Reparent(..., false) to discard old (320,240) offset in Godot HBox, got (%v,%v)", pos.X, pos.Y)
		}
		panelObjID := Object.Instance(panelCtrl.AsObject()).ID()
		outParent := panelCtrl.AsNode().GetParent()
		if outParent.GetChildCount() != 3 || Object.Instance(outParent.GetChild(1).AsObject()).ID() != panelObjID {
			t.Fatalf("expected borrowed Control at exact middle child index 1 in Godot outlet HBox")
		}

		// Restore and verify same-parent Reparent move (moving index 1 -> index 0 inside the same Godot HBox).
		srcHandle := targetRef.Must()
		srcHBoxID := srcHandle.NodeID()
		borrowed.Restore()
		srcParent, _ := godot.ControlOf(app.Host(), srcHandle)
		if srcParent.AsNode().GetChildCount() != 3 || Object.Instance(srcParent.AsNode().GetChild(1).AsObject()).ID() != panelObjID {
			t.Fatalf("expected restored Control back at exact middle child index 1 in source Godot HBox")
		}
		app.Host().Reparent(panelID, srcHBoxID, runtime.SubSlotDefault, 0)
		if Object.Instance(srcParent.AsNode().GetChild(0).AsObject()).ID() != panelObjID {
			t.Fatalf("expected same-parent Reparent to move Control to index 0")
		}
	})
}

func TestGodotPortalOutletSwitchingComponentTemplateAndNodePortal(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		var (
			selectedSig *signals.Signal[portal.Any]
			msgSig      *signals.Signal[string]
			appOrigin   runtime.Origin
			srcHBoxRef  runtime.Ref[runtime.ControlHandle]
			badgeRef    runtime.Ref[runtime.ControlHandle]
			outHBoxRef  runtime.Ref[runtime.ControlHandle]
			outletRef   runtime.Ref[*portal.InlineOutlet]
		)

		app := godot.MountApp(stage, ui.Comp("GodotPortalHarness", func(c *runtime.Ctx) runtime.View {
			appOrigin = c.Origin()
			selectedSig = c.Runtime().NewSignal[portal.Any](nil)
			msgSig = c.Runtime().NewSignal("Live-1")
			return ui.VBox(
				ui.HBox(
					ui.Label("SrcBefore"),
					ui.Panel(ui.Label("").BindText(runtime.S(msgSig))).Ref(&badgeRef),
					ui.Label("SrcAfter"),
				).Ref(&srcHBoxRef),
				ui.HBox(
					ui.Label("OutBefore"),
					portal.NewOutletView(runtime.S(selectedSig)).BindRef(&outletRef),
					ui.Label("OutAfter"),
				).Ref(&outHBoxRef),
			)
		}), godot.MountOptions{})
		defer app.Destroy()

		srcCtrl, _ := godot.ControlOf(app.Host(), srcHBoxRef.Must())
		outCtrl, _ := godot.ControlOf(app.Host(), outHBoxRef.Must())
		badgeCtrl, _ := godot.ControlOf(app.Host(), badgeRef.Must())
		badgeObjID := Object.Instance(badgeCtrl.AsObject()).ID()

		// 1. Attach TemplatePortal into InlineOutlet between OutBefore and OutAfter:
		tmplP := portal.NewViewPortal(ui.Label("FromTemplate"), appOrigin)
		selectedSig.Set(tmplP)
		app.Flush()
		if outCtrl.AsNode().GetChildCount() != 3 {
			t.Fatalf("expected 3 children in Godot outHBox with TemplatePortal attached, got %d", outCtrl.AsNode().GetChildCount())
		}

		// 2. Switch to NodePortal: real Godot Panel moves from srcHBox index 1 to outHBox index 1!
		nodeP := portal.NewNodePortal(&badgeRef)
		selectedSig.Set(nodeP)
		app.Flush()
		if srcCtrl.AsNode().GetChildCount() != 2 || outCtrl.AsNode().GetChildCount() != 3 {
			t.Fatalf("expected src=2 out=3 children while NodePortal attached, got src=%d out=%d",
				srcCtrl.AsNode().GetChildCount(), outCtrl.AsNode().GetChildCount())
		}
		if Object.Instance(outCtrl.AsNode().GetChild(1).AsObject()).ID() != badgeObjID {
			t.Fatal("expected Godot badge Control at middle index 1 of outHBox")
		}

		// 3. Detach -> Godot Panel restores strictly to middle index 1 of srcHBox!
		selectedSig.Set(nil)
		app.Flush()
		if srcCtrl.AsNode().GetChildCount() != 3 || outCtrl.AsNode().GetChildCount() != 2 {
			t.Fatalf("expected src=3 out=2 children after detach, got src=%d out=%d",
				srcCtrl.AsNode().GetChildCount(), outCtrl.AsNode().GetChildCount())
		}
		if Object.Instance(srcCtrl.AsNode().GetChild(1).AsObject()).ID() != badgeObjID {
			t.Fatal("expected Godot badge Control restored to exact middle index 1 of srcHBox")
		}
	})
}

func TestGodotImperativeOpenOverlayDeepChildCloseResultLIFOEscapeAndFocusRestore(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		var (
			appOrigin     runtime.Origin
			triggerRef    runtime.Ref[runtime.ControlHandle]
			confirmBtnRef runtime.Ref[runtime.ControlHandle]
		)

		app := godot.MountApp(stage, ui.Comp("GodotOverlayServiceHarness", func(c *runtime.Ctx) runtime.View {
			appOrigin = c.Origin()
			return ui.VBox(
				ui.Button("Open Imperative Dialog").Ref(&triggerRef),
			)
		}), godot.MountOptions{})
		defer app.Destroy()

		trigHandle := triggerRef.Must()
		trigHandle.Focus()
		if !trigHandle.HasFocus() {
			t.Fatal("expected Godot trigger Button to hold focus initially")
		}

		dialogPortal := portal.NewComponentPortalFunc(func() runtime.View {
			return ui.Panel(
				ui.Comp("GodotDeepConfirm", func(c *runtime.Ctx) runtime.View {
					ov := headless.OverlayRefToken.Inject(c)
					return ui.VBox(
						ui.Button("Confirm").Ref(&confirmBtnRef).OnClick(func() {
							ov.CloseWith("approved-in-godot")
						}),
					)
				}),
			)
		})

		var (
			gotResult string
			gotOK     bool
		)
		ovRef := headless.OpenOverlay[string](appOrigin, dialogPortal, headless.ModalOverlayConfig())
		ovRef.OnClosed(func(res string, ok bool) {
			gotResult = res
			gotOK = ok
		})

		confirmHandle := confirmBtnRef.Must()
		if !confirmHandle.HasFocus() {
			t.Fatal("expected Godot modal AutoFocus to move focus onto Confirm button")
		}

		confirmBtnCtrl, ok := godot.ControlOf(app.Host(), confirmHandle)
		if !ok {
			t.Fatal("expected Godot Control for confirmHandle")
		}
		Object.Call(confirmBtnCtrl, "emit_signal", "pressed")
		app.Flush()

		if !gotOK || gotResult != "approved-in-godot" || ovRef.IsOpen() {
			t.Fatalf("expected OnClosed('approved-in-godot', true), got (%q, %v) open=%v", gotResult, gotOK, ovRef.IsOpen())
		}
		if !trigHandle.HasFocus() {
			t.Fatalf("expected Godot focus restored back to trigger Button (trigID=%d focusedID=%d)", trigHandle.NodeID(), app.Host().FocusedID())
		}
	})
}

func TestGodotPhase2NativeCppTweenZeroGoFlushesPreemptionAndCreateTweenEscapeHatch(t *testing.T) {
	var (
		tree       SceneTree.Instance
		stage      Control.Instance
		stepFrames func(int)
		app        *godot.App
		pctSig     *signals.Signal[float64]
		showSpin   *signals.Signal[bool]
		barRef     runtime.Ref[runtime.ControlHandle]
		cardRef    runtime.Ref[runtime.ControlHandle]
		spinRef    runtime.Ref[runtime.ControlHandle]
		barCtrl    ProgressBar.Instance
		cardCtrl   Control.Instance
		rawTween   Tween.Instance
		seqDone    atomic.Bool
	)

	runOnMain(t, func(tb testing.TB) {
		tree = requireSceneTree(tb)
		stage = Control.New()
		stage.SetAnchorsAndOffsetsPreset(Control.PresetFullRect)
		stage.SetSize(Vector2.XY{X: 1280, Y: 720})
		tree.Root().AsNode().AddChild(stage.AsNode())
		stepFrames = newFrameStepper(t, tree)

		srt := godot.NewRuntime()
		pctSig = srt.NewSignal(20.0)
		showSpin = srt.NewSignal(true)

		app = godot.MountApp(stage, ui.VBox(
			ui.ProgressBar().Range(0, 100, 0.1).Ref(&barRef).TweenValue(pctSig, 30*time.Millisecond, anim.TransSpring),
			ui.Panel(ui.Label("Animated")).Ref(&cardRef).MinSize(100, 40),
			ui.When(showSpin,
				ui.Control().Ref(&spinRef).MinSize(32, 32),
			),
		), godot.MountOptions{Runtime: srt})

		barNode, _ := app.Host().NodeOf(barRef.Must().NodeID())
		barCtrl, _ = Object.As[ProgressBar.Instance](barNode)
		cardCtrl, _ = godot.ControlOf(app.Host(), cardRef.Must())

		// Initial TweenValue mount writes 20.0 statically with 0 post-mount flushes.
		if got := float64(barCtrl.AsRange().Value()); math.Abs(got-20.0) > 1e-3 {
			tb.Fatalf("expected initial static ProgressBar value 20.0, got %v", got)
		}

		// Trigger reactive @tween/TweenValue update (20 -> 50 preempted immediately by -> 85)
		// plus ControlHandle.Tween choreography and native godot.CreateTween escape hatch!
		pctSig.Set(50.0)
		app.Flush()
		pctSig.Set(85.0)
		app.Flush()

		cardRef.Must().Tween(anim.Chain(
			anim.Parallel(
				anim.OpacityTo(0.4, 15*time.Millisecond),
				anim.ScaleTo(1.25, 1.25, 20*time.Millisecond).Trans(anim.TransBack),
			),
			anim.Interval(10*time.Millisecond),
			anim.OpacityTo(1.0, 15*time.Millisecond),
		), func() {
			seqDone.Store(true)
		})

		var ok bool
		rawTween, ok = godot.CreateTween(app.Host(), spinRef.Must())
		if !ok || rawTween == Tween.Nil {
			tb.Fatal("expected godot.CreateTween escape hatch to return live C++ Tween.Instance")
		}
		rawTween.SetLoops()
		spinCtrl, _ := godot.ControlOf(app.Host(), spinRef.Must())
		PropertyTweener.Make(rawTween, spinCtrl.AsObject(), "rotation_degrees", Float.X(360), Float.X(2.0))
	})

	var flushesBefore uint64
	runOnMain(t, func(_ testing.TB) {
		flushesBefore = app.FlushCount()
	})

	// Step real Godot 4.8 C++ SceneTree frames until the ~50ms C++ Tweens finish (up to 40 frames).
	for attempt := 0; attempt < 8; attempt++ {
		stepFrames(5)
		var done bool
		runOnMain(t, func(_ testing.TB) {
			done = seqDone.Load() && math.Abs(float64(barCtrl.AsRange().Value())-85.0) < 0.5
		})
		if done {
			break
		}
	}

	runOnMain(t, func(t testing.TB) {
		defer func() {
			app.Destroy()
			tree.Root().AsNode().RemoveChild(stage.AsNode())
			stage.AsNode().QueueFree()
		}()

		if !seqDone.Load() {
			t.Fatal("expected C++ Tween sequence OnFinished callback to fire")
		}
		if got := float64(barCtrl.AsRange().Value()); math.Abs(got-85.0) > 0.5 {
			t.Fatalf("expected C++ PropertyTweener to drive ProgressBar value to 85.0, got %v", got)
		}
		if gotA := float64(cardCtrl.AsCanvasItem().Modulate().A); math.Abs(gotA-1.0) > 1e-2 {
			t.Fatalf("expected card final alpha 1.0, got %v", gotA)
		}
		if sc := cardCtrl.Scale(); math.Abs(float64(sc.X)-1.25) > 1e-2 || math.Abs(float64(sc.Y)-1.25) > 1e-2 {
			t.Fatalf("expected card final scale (1.25, 1.25), got (%v, %v)", sc.X, sc.Y)
		}
		// Zero Go per-frame interpolation: App.FlushCount() MUST NOT have incremented during C++ Tween ticks!
		if got := app.FlushCount(); got != flushesBefore {
			t.Fatalf("expected strictly 0 Go App.Flush() calls during C++ Tween ticks (before=%d after=%d)", flushesBefore, got)
		}

		// Unmounting spinRef MUST automatically Kill() the infinite rawTween created via godot.CreateTween!
		if !rawTween.IsValid() || !rawTween.IsRunning() {
			t.Fatal("expected infinite rawTween still running prior to unmount")
		}
		showSpin.Set(false)
		app.Flush()
		if rawTween.IsValid() && rawTween.IsRunning() {
			t.Fatal("expected unmounting node to automatically Kill() escape-hatch Tween.Instance")
		}
	})
}

// Phase 3 Godot 4.8 C++ verification:
//   - Portal layer order: GXContent < GXModals < GXPopovers < GXTooltips < GXToasts
//   - AccessibilityServer properties: SetAccessibilityName / Description / Live
//   - FocusBehaviorRecursive (SetInert & PropDisabled) + GetFocusModeWithOverride + AutoFocus + dynamic FocusablesIn
//   - Stage-3 UIRootNode.ShortcutInput (CmdOrCtrl+K, F5, isTyping guard, modal isolation, LIFO Escape)
func TestGodot48Phase3FocusBehaviorAccessibilityPortalZOrderAndShortcuts(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		srt := godot.NewRuntime()
		dlgOpen := srt.NewSignal(false)
		selOpen := srt.NewSignal(false)
		showDyn := srt.NewSignal(false)
		nameSig := srt.NewSignal("")
		langSig := srt.NewSignal("go")
		toastSvc := tkit.NewToastService(srt)

		var (
			bgHits    int
			modalHits int
			slashHits int
			keyUps    int
		)

		app := godot.MountApp(stage, ui.VBox(
			tkit.TToastViewport{},
			ui.Shortcut("CmdOrCtrl+K", func() { bgHits++ }),
			ui.Shortcut("/", func() { slashHits++ }),
			ui.Button("Launch Modal").
				TestID("p3-bg-btn").
				AriaLabel("Launch Colony Dialog").
				AriaDescription("Opens colony creation modal").
				OnClick(func() { dlgOpen.Set(true) }).
				OnKeyUp(func(ev schema.KeyEvent) {
					if ev.Key == "F5" {
						keyUps++
						ev.Consume()
					}
				}),
			tkit.TDialog{}.
				WithOpen(dlgOpen).
				WithTitle("New Colony").
				WithAriaLive("assertive").
				WithChildren(
					ui.Shortcut("CmdOrCtrl+K", func() { modalHits++ }),
					tkit.TInput{}.WithValue(nameSig).WithAutoFocus(true).WithTestID("p3-dlg-input"),
					ui.When(showDyn,
						tkit.TButton{}.WithLabel("Dynamic Extra").WithTestID("p3-dlg-dyn"),
					),
					tkit.TSelect{}.
						WithOpen(selOpen).
						WithValue(langSig).
						WithOptions([]tkit.SelectOption{
							{Value: "go", Label: "Go"},
							{Value: "gd", Label: "GDScript"},
						}).
						WithTestID("p3-dlg-select"),
				).
				WithFooter(
					tkit.TButton{}.WithLabel("Create").WithVariant(tkit.VariantPrimary).WithTestID("p3-dlg-create"),
				),
		), godot.MountOptions{
			Runtime:  srt,
			Bindings: []runtime.Binding{tkit.ToastToken.Bind(toastSvc)},
		})
		app.Shortcuts().SetOS("darwin")

		// 1. Verify portal layer child order under GXUIRoot: GXContent(0) < GXModals(1) < GXPopovers(2) < GXTooltips(3) < GXToasts(4).
		rootNode := app.Control().AsNode()
		wantLayers := []string{"GXContent", "GXModals", "GXPopovers", "GXTooltips", "GXToasts"}
		if got := rootNode.GetChildCount(); got != len(wantLayers) {
			t.Fatalf("expected %d portal layers under GXUIRoot, got %d", len(wantLayers), got)
		}
		for i, want := range wantLayers {
			if got := rootNode.GetChild(i).Name(); got != want {
				t.Fatalf("portal layer[%d] = %q, want %q (GXPopovers MUST sit above GXModals)", i, got, want)
			}
		}

		// 2. Verify Godot 4.8 native AccessibilityServer properties on Control & Toast live region:
		bgBtnID, ok := app.Host().FindByTestID("p3-bg-btn")
		if !ok {
			t.Fatal("missing p3-bg-btn")
		}
		bgNode, _ := app.Host().NodeOf(bgBtnID)
		bgCtrl, _ := Object.As[Control.Instance](bgNode)
		if bgCtrl.AccessibilityName() != "Launch Colony Dialog" {
			t.Fatalf("AccessibilityName = %q, want 'Launch Colony Dialog'", bgCtrl.AccessibilityName())
		}
		if bgCtrl.AccessibilityDescription() != "Opens colony creation modal" {
			t.Fatalf("AccessibilityDescription = %q, want 'Opens colony creation modal'", bgCtrl.AccessibilityDescription())
		}
		toastSvc.Info("Colony ready")
		app.Flush()
		toastVPID, _ := app.Host().FindByTestID("ttoast-viewport")
		toastVPNode, _ := app.Host().NodeOf(toastVPID)
		toastCardCtrl, _ := Object.As[Control.Instance](toastVPNode.GetChild(0))
		if toastCardCtrl.AccessibilityLive() != AccessibilityServer.LivePolite {
			t.Fatalf("expected toast panel AccessibilityLive == LivePolite, got %v", toastCardCtrl.AccessibilityLive())
		}

		// 3. Focus bgBtn, test ShortcutInput CmdOrCtrl+K & bare '/' before modal opens:
		app.Host().Focus(bgBtnID)
		if !bgCtrl.HasFocus() {
			t.Fatal("expected p3-bg-btn to grab Godot GUI focus")
		}
		makeKey := func(code Input.Key, unicode int, pressed, meta bool) InputEventKey.Instance {
			ke := InputEventKey.New()
			ke.SetKeycode(code)
			ke.SetPhysicalKeycode(code)
			ke.SetUnicode(unicode)
			ke.SetPressed(pressed)
			ke.AsInputEventWithModifiers().SetMetaPressed(meta)
			return ke
		}

		Object.Call(bgCtrl, "emit_signal", "gui_input", makeKey(Input.KeyF5, 0, false, false))
		if keyUps != 1 {
			t.Fatalf("expected EvKeyUp(F5) on Godot Control gui_input release, got %d", keyUps)
		}

		app.RootNode().ShortcutInput(makeKey(Input.KeyK, 0, true, true).AsInputEvent())
		if bgHits != 1 {
			t.Fatalf("expected background CmdOrCtrl+K shortcut to fire once, got %d", bgHits)
		}
		app.RootNode().ShortcutInput(makeKey(Input.KeySlash, '/', true, false).AsInputEvent())
		if slashHits != 1 {
			t.Fatalf("expected '/' shortcut to fire when Button has focus, got %d", slashHits)
		}

		// 4. Open TDialog -> GXContent becomes FocusBehaviorDisabled (bgCtrl.GetFocusModeWithOverride() == FocusNone
		// while preserving bgCtrl.FocusMode() == FocusAll!), AutoFocus lands on p3-dlg-input LineEdit!
		dlgOpen.Set(true)
		app.Flush()

		contentCtrl, _ := Object.As[Control.Instance](rootNode.GetChild(0))
		if contentCtrl.FocusBehaviorRecursive() != Control.FocusBehaviorDisabled {
			t.Fatalf("expected GXContent FocusBehaviorDisabled while modal open, got %v", contentCtrl.FocusBehaviorRecursive())
		}
		if bgCtrl.FocusMode() != Control.FocusAll || bgCtrl.GetFocusModeWithOverride() != Control.FocusNone {
			t.Fatalf("expected bgCtrl FocusMode=FocusAll preserved while GetFocusModeWithOverride=FocusNone, got mode=%v override=%v",
				bgCtrl.FocusMode(), bgCtrl.GetFocusModeWithOverride())
		}

		dlgCardID, ok := app.Host().FindByTestID("tdialog-card")
		if !ok {
			t.Fatal("missing tdialog-card")
		}
		dlgCardNode, _ := app.Host().NodeOf(dlgCardID)
		dlgCardCtrl, _ := Object.As[Control.Instance](dlgCardNode)
		if dlgCardCtrl.AccessibilityLive() != AccessibilityServer.LiveAssertive {
			t.Fatalf("expected alert TDialog AccessibilityLive == LiveAssertive, got %v", dlgCardCtrl.AccessibilityLive())
		}

		inpWrapID, _ := app.Host().FindByTestID("p3-dlg-input")
		inpWrapNode, _ := app.Host().NodeOf(inpWrapID)
		lineEditCtrl, _ := Object.As[Control.Instance](inpWrapNode.GetChild(0).GetChild(0))
		if !lineEditCtrl.HasFocus() {
			t.Fatal("expected AutoFocus inside TDialog to focus p3-dlg-input LineEdit")
		}

		// Bare '/' shortcut MUST be suppressed by IsTyping() while LineEdit holds focus,
		// whereas modal's CmdOrCtrl+K fires (and isolates background bgHits)!
		app.RootNode().ShortcutInput(makeKey(Input.KeySlash, '/', true, false).AsInputEvent())
		if slashHits != 1 {
			t.Fatalf("expected IsTyping() to block bare '/' while LineEdit focused, slashHits=%d", slashHits)
		}
		app.RootNode().ShortcutInput(makeKey(Input.KeyK, 0, true, true).AsInputEvent())
		if modalHits != 1 || bgHits != 1 {
			t.Fatalf("expected modal CmdOrCtrl+K to fire and isolate background: modal=%d bg=%d", modalHits, bgHits)
		}

		// 5. Dynamically mount p3-dlg-dyn button & open TSelect inside TDialog:
		// TSelect popup mounts in GXPopovers (above GXModals) and is NOT FocusBehaviorDisabled!
		showDyn.Set(true)
		selOpen.Set(true)
		app.Flush()

		if ring := app.Host().FocusablesIn(dlgCardID); len(ring) != 5 {
			t.Fatalf("expected 5 live tabbable controls in TDialog [close, input, dyn, selectTrigger, create], got %d", len(ring))
		}
		selPopupID, ok := app.Host().FindByTestID("tselect-popup")
		if !ok {
			t.Fatal("expected tselect-popup mounted inside GXPopovers")
		}
		selPopupNode, _ := app.Host().NodeOf(selPopupID)
		// First option Button inside tselect-popup -> VBox -> Button(0) uses FocusClick (tabindex=-1, NOT inert FocusNone!):
		firstOptCtrl, _ := Object.As[Control.Instance](selPopupNode.GetChild(0).GetChild(0))
		if firstOptCtrl.GetFocusModeWithOverride() != Control.FocusClick {
			t.Fatalf("expected TSelect option inside GXPopovers NOT inert (want FocusClick, got %v)", firstOptCtrl.GetFocusModeWithOverride())
		}

		// Pressing Tab while TSelect is open inside TDialog MUST close TSelect (CloseOnTab)
		// and advance focus from p3-dlg-select's trigger to p3-dlg-create!
		app.RootNode().ShortcutInput(makeKey(Input.KeyTab, 0, true, false).AsInputEvent())
		createBtnID, _ := app.Host().FindByTestID("p3-dlg-create")
		createBtnNode, _ := app.Host().NodeOf(createBtnID)
		createBtnCtrl, _ := Object.As[Control.Instance](createBtnNode)
		if selOpen.Get() || !dlgOpen.Get() || !createBtnCtrl.HasFocus() {
			t.Fatalf("expected Tab to close TSelect and focus p3-dlg-create: selOpen=%v dlgOpen=%v createFocused=%v",
				selOpen.Get(), dlgOpen.Get(), createBtnCtrl.HasFocus())
		}

		// 6. Re-open TSelect; LIFO Escape #1 closes TSelect; Escape #2 closes TDialog, restores GXContent FocusBehaviorInherited,
		// and restores GUI focus to p3-bg-btn!
		selOpen.Set(true)
		app.Flush()
		app.RootNode().ShortcutInput(makeKey(Input.KeyEscape, 0, true, false).AsInputEvent())
		if selOpen.Get() || !dlgOpen.Get() {
			t.Fatalf("expected Escape #1 to close only TSelect: selOpen=%v dlgOpen=%v", selOpen.Get(), dlgOpen.Get())
		}
		app.RootNode().ShortcutInput(makeKey(Input.KeyEscape, 0, true, false).AsInputEvent())
		if dlgOpen.Get() {
			t.Fatal("expected Escape #2 to close TDialog")
		}
		if contentCtrl.FocusBehaviorRecursive() != Control.FocusBehaviorInherited {
			t.Fatalf("expected GXContent restored to FocusBehaviorInherited after modal close, got %v", contentCtrl.FocusBehaviorRecursive())
		}
		if !bgCtrl.HasFocus() {
			t.Fatal("expected RestoreFocus back onto p3-bg-btn immediately upon modal close")
		}

		app.Destroy()
		if app.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
		}
	})
}

type nineSliceEntry struct {
	tex    Texture2D.Instance
	border style.Insets
}

type testNineSliceResolver struct {
	slices map[string]nineSliceEntry
	plain  map[string]Texture2D.Instance
	calls  []string
}

func (r *testNineSliceResolver) ResolveTexture(key string) (Texture2D.Instance, bool) {
	r.calls = append(r.calls, key)
	if e, ok := r.slices[key]; ok {
		return e.tex, true
	}
	tex, ok := r.plain[key]
	return tex, ok
}

func (r *testNineSliceResolver) ResolveNineSlice(key string) (Texture2D.Instance, style.Insets, bool) {
	r.calls = append(r.calls, "9s:"+key)
	if e, ok := r.slices[key]; ok {
		return e.tex, e.border, true
	}
	if tex, ok := r.plain[key]; ok {
		return tex, style.Insets{}, true
	}
	return Texture2D.Nil, style.Insets{}, false
}

func colorNear(a, b Color.RGBA) bool {
	return math.Abs(float64(a.R-b.R)) < 0.02 &&
		math.Abs(float64(a.G-b.G)) < 0.02 &&
		math.Abs(float64(a.B-b.B)) < 0.02 &&
		math.Abs(float64(a.A-b.A)) < 0.02
}

func toGDColorTest(c style.RGBA) Color.RGBA {
	return Color.RGBA{
		R: Float.X(c.R) / 255.0,
		G: Float.X(c.G) / 255.0,
		B: Float.X(c.B) / 255.0,
		A: Float.X(c.A) / 255.0,
	}
}

// 14. First-Class Native 9-Slice ThemeCache (StyleBoxTexture + O(K) SetTokens + StyleBoxFlat fallback) & NinePatchRect full props.
func TestGodotNineSliceThemeCacheStyleBoxTextureFallbackAndNinePatchRect(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		imgA := Image.CreateEmpty(24, 24, false, Image.FormatRgba8)
		texFrame := ImageTexture.CreateFromImage(imgA).AsTexture2D()
		imgB := Image.CreateEmpty(24, 24, false, Image.FormatRgba8)
		texHover := ImageTexture.CreateFromImage(imgB).AsTexture2D()

		resolver := &testNineSliceResolver{
			slices: map[string]nineSliceEntry{
				"oni_frame": {tex: texFrame, border: style.Insets{Left: 4, Top: 5, Right: 6, Bottom: 7}},
				"oni_hover": {tex: texHover, border: style.Insets{Left: 3, Top: 3, Right: 3, Bottom: 3}},
			},
		}

		// Class 1: pre-colored 9-slice panel with dark fallback Bg (#151F2E) and partial PaddingX(12)
		// (NO NineSliceTint!). When texture resolves, ModulateColor MUST remain opaque white (1,1,1,1)
		// (un-darkened original artwork!) and Top/Bottom ContentMargin MUST remain -1 (inheriting TextureMargin).
		intrinsicPanelCls := style.NewClass("test.oni.intrinsic_panel",
			style.NineSlice("oni_frame"),
			style.Bg(style.Hex(0x151F2E)),
			style.PaddingX(12),
		)
		// Class 2: grayscale mask button with explicit PatchMargins + NineSliceTintToken + decoupled fallback Bg
		// + DrawCenter(false) + AxisStretch + Hover/Pressed state 9-slice & tints.
		btnCls := style.NewClass("test.oni.kbutton",
			style.NineSlice("oni_frame", style.Insets{Left: 9, Top: 10, Right: 11, Bottom: 12}),
			style.NineSliceDrawCenter(false),
			style.NineSliceStretch(style.StretchTile, style.StretchTileFit),
			style.NineSliceTintToken(style.TokenSurfaceCard),
			style.PaddingAll(6),
			style.Bg(style.Hex(0x1E2A38)),
			style.OnHover(
				style.StateNineSlice("oni_hover", style.InsetsAll(5)),
				style.StateNineSliceTintToken(style.TokenAccentPrimary),
			),
			style.OnPressed(
				style.StateNineSliceTint(style.Hex(0xFF80AA)),
			),
		)
		// Class 3: missing texture key -> MUST automatically fall back to StyleBoxFlat using Bg (ignoring NineSliceTint)!
		missingTexCls := style.NewClass("test.oni.missing_fallback",
			style.NineSlice("non_existent_slice"),
			style.NineSliceTint(style.Hex(0x00FF00)),
			style.BgToken(style.TokenDanger),
			style.Radius(7),
			style.PaddingAll(10),
		)

		srt := godot.NewRuntime()
		dark := style.DarkTokens()
		light := style.LightTokens()
		themeSig := schema.NewThemeSignal(srt, dark)

		app := godot.MountApp(stage, ui.VBox(
			ui.Panel(ui.Label("Intrinsic")).Class(intrinsicPanelCls).TestID("ns-intrinsic"),
			ui.Button("KButton").Class(btnCls).TestID("ns-btn"),
			ui.Panel(ui.Label("Fallback")).Class(missingTexCls).TestID("ns-fallback"),
			ui.NinePatch("oni_frame").TestID("np-intrinsic"),
			ui.NinePatch("oni_frame").
				PatchMargins(style.Insets{Left: 8, Top: 9, Right: 10, Bottom: 11}).
				RegionRect(style.Rect{Pos: style.V2(2, 4), Size: style.V2(16, 12)}).
				DrawCenter(false).
				AxisStretch(style.StretchTile, style.StretchTileFit).
				TestID("np-explicit"),
		), godot.MountOptions{
			Runtime:  srt,
			ThemeSig: themeSig,
			HostOptions: godot.HostOptions{
				Textures: resolver,
			},
		})

		// 1. Verify pre-colored 9-slice Panel uses StyleBoxTexture with border (4,5,6,7), partial PaddingX(12) ->
		// ContentMargin (12, -1, 12, -1), and opaque white (1,1,1,1) ModulateColor even though fallback Bg=#151F2E is set!
		pID, _ := app.Host().FindByTestID("ns-intrinsic")
		pNode, _ := app.Host().NodeOf(pID)
		pCtrl, _ := Object.As[Control.Instance](pNode)
		sbPanel := pCtrl.GetThemeStylebox("panel")
		sbtPanel, ok := Object.As[StyleBoxTexture.Instance](sbPanel)
		if !ok || sbtPanel == StyleBoxTexture.Nil {
			t.Fatal("expected StyleBoxTexture bound on ns-intrinsic PanelContainer")
		}
		if sbtPanel.TextureMarginLeft() != 4 || sbtPanel.TextureMarginTop() != 5 ||
			sbtPanel.TextureMarginRight() != 6 || sbtPanel.TextureMarginBottom() != 7 {
			t.Fatalf("expected intrinsic border (4,5,6,7), got (%v,%v,%v,%v)",
				sbtPanel.TextureMarginLeft(), sbtPanel.TextureMarginTop(),
				sbtPanel.TextureMarginRight(), sbtPanel.TextureMarginBottom())
		}
		if sbtPanel.AsStyleBox().ContentMarginLeft() != 12 || sbtPanel.AsStyleBox().ContentMarginRight() != 12 ||
			sbtPanel.AsStyleBox().ContentMarginTop() != -1 || sbtPanel.AsStyleBox().ContentMarginBottom() != -1 {
			t.Fatalf("expected partial PaddingX(12) ContentMargin (12,-1,12,-1), got (%v,%v,%v,%v)",
				sbtPanel.AsStyleBox().ContentMarginLeft(), sbtPanel.AsStyleBox().ContentMarginTop(),
				sbtPanel.AsStyleBox().ContentMarginRight(), sbtPanel.AsStyleBox().ContentMarginBottom())
		}
		if !sbtPanel.DrawCenter() {
			t.Fatal("expected default DrawCenter=true on StyleBoxTexture")
		}
		if !colorNear(sbtPanel.ModulateColor(), Color.RGBA{R: 1, G: 1, B: 1, A: 1}) {
			t.Fatalf("expected opaque white (1,1,1,1) ModulateColor when NineSliceTint is unset (Bg must NOT darken texture!), got %+v", sbtPanel.ModulateColor())
		}

		// 2. Verify explicit PatchMargins, DrawCenter=false, AxisStretch, NineSliceTint modulate, Hover/Pressed states, and O(K) SetTokens hot-swap.
		bID, _ := app.Host().FindByTestID("ns-btn")
		bNode, _ := app.Host().NodeOf(bID)
		bCtrl, _ := Object.As[Control.Instance](bNode)
		sbtNorm, ok := Object.As[StyleBoxTexture.Instance](bCtrl.GetThemeStylebox("normal"))
		if !ok || sbtNorm == StyleBoxTexture.Nil {
			t.Fatal("expected StyleBoxTexture bound on ns-btn normal")
		}
		if sbtNorm.TextureMarginLeft() != 9 || sbtNorm.TextureMarginTop() != 10 ||
			sbtNorm.TextureMarginRight() != 11 || sbtNorm.TextureMarginBottom() != 12 {
			t.Fatalf("expected explicit PatchMargins (9,10,11,12), got (%v,%v,%v,%v)",
				sbtNorm.TextureMarginLeft(), sbtNorm.TextureMarginTop(),
				sbtNorm.TextureMarginRight(), sbtNorm.TextureMarginBottom())
		}
		if sbtNorm.DrawCenter() {
			t.Fatal("expected DrawCenter=false on ns-btn normal")
		}
		if sbtNorm.AxisStretchHorizontal() != StyleBoxTexture.AxisStretchModeTile ||
			sbtNorm.AxisStretchVertical() != StyleBoxTexture.AxisStretchModeTileFit {
			t.Fatalf("unexpected AxisStretch modes: h=%v v=%v",
				sbtNorm.AxisStretchHorizontal(), sbtNorm.AxisStretchVertical())
		}
		if !colorNear(sbtNorm.ModulateColor(), toGDColorTest(dark.SurfaceCard)) {
			t.Fatalf("expected dark SurfaceCard NineSliceTint ModulateColor, got %+v", sbtNorm.ModulateColor())
		}

		sbtHover, ok := Object.As[StyleBoxTexture.Instance](bCtrl.GetThemeStylebox("hover"))
		if !ok || sbtHover == StyleBoxTexture.Nil {
			t.Fatal("expected StyleBoxTexture bound on ns-btn hover")
		}
		if sbtHover.TextureMarginLeft() != 5 || !colorNear(sbtHover.ModulateColor(), toGDColorTest(dark.AccentPrimary)) {
			t.Fatalf("unexpected hover StyleBoxTexture: marginL=%v mod=%+v", sbtHover.TextureMarginLeft(), sbtHover.ModulateColor())
		}

		sbtPressed, ok := Object.As[StyleBoxTexture.Instance](bCtrl.GetThemeStylebox("pressed"))
		if !ok || sbtPressed == StyleBoxTexture.Nil {
			t.Fatal("expected StyleBoxTexture bound on ns-btn pressed")
		}
		if !colorNear(sbtPressed.ModulateColor(), toGDColorTest(style.Hex(0xFF80AA))) {
			t.Fatalf("unexpected pressed literal NineSliceTint ModulateColor: %+v", sbtPressed.ModulateColor())
		}

		varCountBefore := app.Host().ThemeCache().VariationCount()
		normIDBefore := sbtNorm.ID()
		themeSig.Set(light)
		app.Flush()
		if app.Host().ThemeCache().VariationCount() != varCountBefore {
			t.Fatalf("SetTokens must mutate StyleBoxTexture in-place without allocating new variations (%d -> %d)",
				varCountBefore, app.Host().ThemeCache().VariationCount())
		}
		if sbtNorm.ID() != normIDBefore || !colorNear(sbtNorm.ModulateColor(), toGDColorTest(light.SurfaceCard)) {
			t.Fatalf("expected in-place ModulateColor update to light SurfaceCard, got %+v", sbtNorm.ModulateColor())
		}
		if !colorNear(sbtPanel.ModulateColor(), Color.RGBA{R: 1, G: 1, B: 1, A: 1}) {
			t.Fatalf("expected un-tinted 9-slice panel to remain (1,1,1,1) after SetTokens, got %+v", sbtPanel.ModulateColor())
		}

		// 3. Verify missing texture key falls back cleanly to StyleBoxFlat with Bg, Radius, and Padding.
		fbID, _ := app.Host().FindByTestID("ns-fallback")
		fbNode, _ := app.Host().NodeOf(fbID)
		fbCtrl, _ := Object.As[Control.Instance](fbNode)
		sbf, ok := Object.As[StyleBoxFlat.Instance](fbCtrl.GetThemeStylebox("panel"))
		if !ok || sbf == StyleBoxFlat.Nil {
			t.Fatal("expected missing 9-slice key to fall back to StyleBoxFlat")
		}
		if sbf.CornerRadiusTopLeft() != 7 || sbf.AsStyleBox().ContentMarginLeft() != 10 ||
			!colorNear(sbf.BgColor(), toGDColorTest(light.Danger)) {
			t.Fatalf("unexpected StyleBoxFlat fallback properties: radius=%d pad=%v bg=%+v",
				sbf.CornerRadiusTopLeft(), sbf.AsStyleBox().ContentMarginLeft(), sbf.BgColor())
		}

		// 4. Verify NinePatchRect intrinsic auto-apply vs explicit PatchMargins, RegionRect, DrawCenter, and AxisStretch.
		npIntID, _ := app.Host().FindByTestID("np-intrinsic")
		npIntNode, _ := app.Host().NodeOf(npIntID)
		npInt, _ := Object.As[NinePatchRect.Instance](npIntNode)
		if npInt.PatchMarginLeft() != 4 || npInt.PatchMarginTop() != 5 || npInt.PatchMarginRight() != 6 || npInt.PatchMarginBottom() != 7 {
			t.Fatalf("expected NinePatchRect intrinsic border (4,5,6,7), got (%d,%d,%d,%d)",
				npInt.PatchMarginLeft(), npInt.PatchMarginTop(), npInt.PatchMarginRight(), npInt.PatchMarginBottom())
		}

		npExpID, _ := app.Host().FindByTestID("np-explicit")
		npExpNode, _ := app.Host().NodeOf(npExpID)
		npExp, _ := Object.As[NinePatchRect.Instance](npExpNode)
		if npExp.PatchMarginLeft() != 8 || npExp.PatchMarginTop() != 9 || npExp.PatchMarginRight() != 10 || npExp.PatchMarginBottom() != 11 {
			t.Fatalf("expected NinePatchRect explicit margins (8,9,10,11), got (%d,%d,%d,%d)",
				npExp.PatchMarginLeft(), npExp.PatchMarginTop(), npExp.PatchMarginRight(), npExp.PatchMarginBottom())
		}
		wantReg := Rect2.PositionSize{Position: Vector2.XY{X: 2, Y: 4}, Size: Vector2.XY{X: 16, Y: 12}}
		if npExp.RegionRect() != wantReg {
			t.Fatalf("expected NinePatchRect RegionRect=%+v, got %+v", wantReg, npExp.RegionRect())
		}
		if npExp.DrawCenter() {
			t.Fatal("expected NinePatchRect DrawCenter=false")
		}
		if npExp.AxisStretchHorizontal() != NinePatchRect.AxisStretchModeTile ||
			npExp.AxisStretchVertical() != NinePatchRect.AxisStretchModeTileFit {
			t.Fatalf("unexpected NinePatchRect AxisStretch: h=%v v=%v",
				npExp.AxisStretchHorizontal(), npExp.AxisStretchVertical())
		}

		app.Destroy()
		if app.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
		}

		// 5. Verify nil TextureResolver (no-assets CI!) automatically falls back to StyleBoxFlat using decoupled Bg!
		noAssetsStage := mountStage(t, tree)
		appNoAssets := godot.MountApp(noAssetsStage, ui.VBox(
			ui.Panel(ui.Label("CI Panel")).Class(intrinsicPanelCls).TestID("ci-panel"),
			ui.Button("CI Fallback").Class(btnCls).TestID("ci-btn"),
		), godot.MountOptions{}) // Textures == nil

		ciPanelID, _ := appNoAssets.Host().FindByTestID("ci-panel")
		ciPanelNode, _ := appNoAssets.Host().NodeOf(ciPanelID)
		ciPanelCtrl, _ := Object.As[Control.Instance](ciPanelNode)
		sbfPanel, ok := Object.As[StyleBoxFlat.Instance](ciPanelCtrl.GetThemeStylebox("panel"))
		if !ok || !colorNear(sbfPanel.BgColor(), toGDColorTest(style.Hex(0x151F2E))) {
			t.Fatalf("expected ci-panel StyleBoxFlat fallback with dark Bg #151F2E, got ok=%v bg=%+v", ok, sbfPanel.BgColor())
		}

		ciBtnID, _ := appNoAssets.Host().FindByTestID("ci-btn")
		ciBtnNode, _ := appNoAssets.Host().NodeOf(ciBtnID)
		ciBtnCtrl, _ := Object.As[Control.Instance](ciBtnNode)
		sbfBtn, ok := Object.As[StyleBoxFlat.Instance](ciBtnCtrl.GetThemeStylebox("normal"))
		if !ok || !colorNear(sbfBtn.BgColor(), toGDColorTest(style.Hex(0x1E2A38))) {
			t.Fatalf("expected ci-btn StyleBoxFlat fallback with decoupled Bg #1E2A38, got ok=%v bg=%+v", ok, sbfBtn.BgColor())
		}
		appNoAssets.Destroy()
	})
}

// 15. Free-Canvas Reactive Geometry (pos, size, scale, rotation, pivot + Tweens) and @PointerMove / @Wheel GUI Input.
func TestGodotFreeCanvasReactiveGeometryTweensAndPointerWheelEvents(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		srt := godot.NewRuntime()
		posSig := srt.NewSignal(style.V2(32, 48))
		sizeSig := srt.NewSignal(style.V2(140, 80))
		scaleSig := srt.NewSignal(style.V2(1.25, 1.25))
		rotSig := srt.NewSignal(0.5) // radians
		pivotSig := srt.NewSignal(style.V2(25, 15))

		var (
			gotMoves  []schema.PointerEvent
			gotWheels []schema.WheelEvent
		)

		app := godot.MountApp(stage,
			ui.Control(
				ui.Panel(ui.Label("SkillNode")).
					BindPivot(runtime.S(pivotSig)).
					TweenPos(posSig, 60*time.Millisecond).
					BindSize(runtime.S(sizeSig)).
					TweenScale(scaleSig, 60*time.Millisecond).
					BindRotation(runtime.S(rotSig)).
					TestID("gd-free-node"),
			).
				ExpandBoth().
				OnPointerMove(func(ev schema.PointerEvent) { gotMoves = append(gotMoves, ev) }).
				OnWheel(func(ev schema.WheelEvent) { gotWheels = append(gotWheels, ev) }).
				TestID("gd-free-canvas"),
			godot.MountOptions{Runtime: srt},
		)

		nodeID, _ := app.Host().FindByTestID("gd-free-node")
		gdNode, _ := app.Host().NodeOf(nodeID)
		nodeCtrl, _ := Object.As[Control.Instance](gdNode)

		if nodeCtrl.Position() != (Vector2.XY{X: 32, Y: 48}) {
			t.Fatalf("expected Position=(32,48), got %+v", nodeCtrl.Position())
		}
		if nodeCtrl.Size() != (Vector2.XY{X: 140, Y: 80}) {
			t.Fatalf("expected Size=(140,80), got %+v", nodeCtrl.Size())
		}
		if nodeCtrl.Scale() != (Vector2.XY{X: 1.25, Y: 1.25}) {
			t.Fatalf("expected Scale=(1.25,1.25), got %+v", nodeCtrl.Scale())
		}
		if math.Abs(float64(nodeCtrl.Rotation())-0.5) > 0.001 {
			t.Fatalf("expected Rotation=0.5 rad, got %v", nodeCtrl.Rotation())
		}
		if nodeCtrl.PivotOffset() != (Vector2.XY{X: 25, Y: 15}) {
			t.Fatalf("expected PivotOffset=(25,15), got %+v", nodeCtrl.PivotOffset())
		}

		// Trigger reactive @tween:scale and @tween:pos -> explicit PivotOffset=(25,15) MUST NOT be clobbered!
		scaleSig.Set(style.V2(2.0, 2.0))
		posSig.Set(style.V2(100, 120))
		sizeSig.Set(style.V2(180, 96))
		rotSig.Set(-0.25)
		app.Flush()
		if nodeCtrl.PivotOffset() != (Vector2.XY{X: 25, Y: 15}) {
			t.Fatalf("expected explicit PivotOffset=(25,15) preserved during scale tween, got %+v", nodeCtrl.PivotOffset())
		}
		if nodeCtrl.Size() != (Vector2.XY{X: 180, Y: 96}) || math.Abs(float64(nodeCtrl.Rotation())-(-0.25)) > 0.001 {
			t.Fatalf("expected immediate Size=(180,96) & Rotation=-0.25, got size=%+v rot=%v", nodeCtrl.Size(), nodeCtrl.Rotation())
		}

		// Dispatch real Godot InputEventMouseMotion, InputEventMouseButton (WheelUp/Down), and InputEventPanGesture.
		canvasID, _ := app.Host().FindByTestID("gd-free-canvas")
		canvasNode, _ := app.Host().NodeOf(canvasID)
		canvasCtrl, _ := Object.As[Control.Instance](canvasNode)

		mm := InputEventMouseMotion.New()
		mm.AsInputEventMouse().SetPosition(Vector2.XY{X: 55, Y: 77})
		mm.AsInputEventMouse().SetGlobalPosition(Vector2.XY{X: 155, Y: 177})
		mm.AsInputEventMouse().SetButtonMask(Input.MouseButtonMaskLeft | Input.MouseButtonMaskMiddle)
		mm.SetRelative(Vector2.XY{X: 6, Y: -4})
		mm.AsInputEventWithModifiers().SetShiftPressed(true)
		mm.AsInputEventWithModifiers().SetAltPressed(true)
		Object.Call(canvasCtrl, "emit_signal", "gui_input", mm.AsInputEvent())

		if len(gotMoves) != 1 {
			t.Fatalf("expected 1 PointerEvent, got %d", len(gotMoves))
		}
		wantButtons := uint8(schema.MouseMaskLeft | schema.MouseMaskMiddle)
		if gotMoves[0].LocalPos != style.V2(55, 77) ||
			gotMoves[0].GlobalPos != style.V2(155, 177) ||
			gotMoves[0].Delta != style.V2(6, -4) ||
			gotMoves[0].Buttons != wantButtons ||
			!gotMoves[0].Shift || !gotMoves[0].Alt || gotMoves[0].Ctrl {
			t.Fatalf("unexpected PointerEvent payload: %+v", gotMoves[0])
		}

		wb := InputEventMouseButton.New()
		wb.SetButtonIndex(Input.MouseButtonWheelUp)
		wb.SetPressed(true)
		wb.SetFactor(2.5)
		wb.AsInputEventMouse().SetPosition(Vector2.XY{X: 40, Y: 60})
		wb.AsInputEventMouse().SetGlobalPosition(Vector2.XY{X: 140, Y: 160})
		wb.AsInputEventWithModifiers().SetCtrlPressed(true)
		Object.Call(canvasCtrl, "emit_signal", "gui_input", wb.AsInputEvent())

		// Released wheel button event MUST be ignored (no duplicate firing on button release).
		wbRelease := InputEventMouseButton.New()
		wbRelease.SetButtonIndex(Input.MouseButtonWheelUp)
		wbRelease.SetPressed(false)
		Object.Call(canvasCtrl, "emit_signal", "gui_input", wbRelease.AsInputEvent())

		pan := InputEventPanGesture.New()
		pan.SetDelta(Vector2.XY{X: 1.5, Y: 3.0})
		pan.AsInputEventGesture().SetPosition(Vector2.XY{X: 20, Y: 30})
		Object.Call(canvasCtrl, "emit_signal", "gui_input", pan.AsInputEvent())

		if len(gotWheels) != 2 {
			t.Fatalf("expected 2 WheelEvents (1 pressed WheelUp + 1 PanGesture), got %d: %+v", len(gotWheels), gotWheels)
		}
		if gotWheels[0].Delta != style.V2(0, -2.5) || gotWheels[0].Factor != 2.5 || !gotWheels[0].Ctrl {
			t.Fatalf("unexpected WheelUp event: %+v", gotWheels[0])
		}
		if gotWheels[1].Delta != style.V2(1.5, 3.0) || gotWheels[1].LocalPos != style.V2(20, 30) {
			t.Fatalf("unexpected PanGesture WheelEvent: %+v", gotWheels[1])
		}

		app.Destroy()
		if app.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
		}
	})
}

// 16. Custom Named Portal Layers (ExtraPortalLayers Z-order between GXContent and GXModals + Modal Inertness).
func TestGodotExtraPortalLayersZOrderAndModalInertness(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		srt := godot.NewRuntime()
		dlgOpen := srt.NewSignal(false)

		app := godot.MountApp(stage, ui.VBox(
			ui.Button("Base Btn").TestID("ep-base-btn"),
			ui.Portal("hud",
				ui.Button("HUD Btn").TestID("ep-hud-btn"),
			),
			ui.Portal("inspect",
				ui.Button("Inspect Btn").TestID("ep-inspect-btn"),
			),
			tkit.TDialog{}.
				WithOpen(dlgOpen).
				WithTitle("Confirm Colony").
				WithChildren(
					ui.Button("Confirm").
						AutoFocus(true).
						TestID("ep-dlg-confirm"),
				),
		), godot.MountOptions{
			Runtime:           srt,
			ExtraPortalLayers: []string{"hud", "inspect", "drawer", "modal", "hud"},
		})

		// 1. Verify exact SceneTree child order under GXRoot:
		// GXContent -> GXLayer_hud -> GXLayer_inspect -> GXLayer_drawer -> GXModals -> GXPopovers -> GXTooltips -> GXToasts.
		rootNode := app.Control().AsNode()
		wantOrder := []string{
			"GXContent",
			"GXLayer_hud",
			"GXLayer_inspect",
			"GXLayer_drawer",
			"GXModals",
			"GXPopovers",
			"GXTooltips",
			"GXToasts",
		}
		if rootNode.GetChildCount() != len(wantOrder) {
			t.Fatalf("expected %d children under GXRoot, got %d", len(wantOrder), rootNode.GetChildCount())
		}
		for i, wantName := range wantOrder {
			ch := rootNode.GetChild(i)
			if string(ch.Name()) != wantName {
				t.Fatalf("child[%d]: expected %q, got %q", i, wantName, string(ch.Name()))
			}
			chCtrl, _ := Object.As[Control.Instance](ch)
			if strings.HasPrefix(wantName, "GXLayer_") && chCtrl.MouseFilter() != Control.MouseFilterIgnore {
				t.Fatalf("expected %s MouseFilterIgnore, got %v", wantName, chCtrl.MouseFilter())
			}
		}

		// 2. Verify <Portal layer="hud"> and <Portal layer="inspect"> physically parent into their named Controls.
		hudLayerCtrl, ok := app.PortalLayer("hud")
		if !ok || hudLayerCtrl == Control.Nil {
			t.Fatal("expected app.PortalLayer(\"hud\") to return live Control")
		}
		inspectLayerCtrl, ok := app.PortalLayer("inspect")
		if !ok || inspectLayerCtrl == Control.Nil {
			t.Fatal("expected app.PortalLayer(\"inspect\") to return live Control")
		}
		hudBtnID, _ := app.Host().FindByTestID("ep-hud-btn")
		hudBtnNode, _ := app.Host().NodeOf(hudBtnID)
		if hudBtnNode.GetParent().ID() != hudLayerCtrl.AsNode().ID() {
			t.Fatalf("expected ep-hud-btn parented directly under GXLayer_hud")
		}
		inspectBtnID, _ := app.Host().FindByTestID("ep-inspect-btn")
		inspectBtnNode, _ := app.Host().NodeOf(inspectBtnID)
		if inspectBtnNode.GetParent().ID() != inspectLayerCtrl.AsNode().ID() {
			t.Fatalf("expected ep-inspect-btn parented directly under GXLayer_inspect")
		}

		// 3. Open modal TDialog -> GXContent AND GXLayer_hud/inspect/drawer MUST become FocusBehaviorDisabled!
		dlgOpen.Set(true)
		app.Flush()
		if hudLayerCtrl.FocusBehaviorRecursive() != Control.FocusBehaviorDisabled {
			t.Fatalf("expected GXLayer_hud FocusBehaviorDisabled while modal is open, got %v", hudLayerCtrl.FocusBehaviorRecursive())
		}
		hudBtnCtrl, _ := Object.As[Control.Instance](hudBtnNode)
		if hudBtnCtrl.GetFocusModeWithOverride() != Control.FocusNone {
			t.Fatalf("expected ep-hud-btn GetFocusModeWithOverride=FocusNone while modal open, got %v", hudBtnCtrl.GetFocusModeWithOverride())
		}

		// Closing modal restores FocusBehaviorInherited on GXLayer_hud.
		dlgOpen.Set(false)
		app.Flush()
		if hudLayerCtrl.FocusBehaviorRecursive() != Control.FocusBehaviorInherited {
			t.Fatalf("expected GXLayer_hud restored to FocusBehaviorInherited, got %v", hudLayerCtrl.FocusBehaviorRecursive())
		}

		app.Destroy()
		if app.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
		}
	})
}

// 17. Root-Scale-Aware PositionPopup under a KCanvasScaler-scaled (2x) root Control.
func TestGodotPositionPopupRootCanvasScaleAutoFlip(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		// Build a 2x-scaled root Control simulating KCanvasScaler.
		scaler := Control.New()
		scaler.SetScale(Vector2.XY{X: 2, Y: 2})
		stage.AsNode().AddChild(scaler.AsNode())

		var (
			trigRef runtime.Ref[runtime.ControlHandle]
			popRef  runtime.Ref[runtime.ControlHandle]
		)
		app := godot.MountApp(scaler, ui.Control(
			ui.Button("Trigger").MinSize(40, 10).Ref(&trigRef), // 80x20 global pixels at 2x scale
			ui.Portal("popover",
				ui.Control().MinSize(50, 90).Ref(&popRef), // 100x180 global pixels at 2x scale!
			),
		), godot.MountOptions{})
		defer app.Destroy()

		vp := app.Host().ViewportRect()
		trigH, _ := trigRef.Get()
		popH, _ := popRef.Get()
		trig, _ := godot.ControlOf(app.Host(), trigH)
		popup, _ := godot.ControlOf(app.Host(), popH)
		trig.SetSize(Vector2.XY{X: 40, Y: 10})
		// Position trigger so 130 global pixels remain below its bottom edge (vp.Size.Y - 150 + 20 = vp.Size.Y - 130).
		trig.SetGlobalPosition(Vector2.XY{X: 60, Y: Float.X(vp.Size.Y) - 150})

		// At 1x scale, 90px + gap(4) + margin(8) = 102px <= 130px -> would NOT flip.
		// At 2x scale, 90*2 = 180px + 4 + 8 = 192px > 130px -> MUST auto-flip to TopStart!
		res := godot.PositionPopup(popup, trig, headless.BottomStart, 4, 8)
		if !res.Flipped || res.Placement != headless.TopStart {
			t.Fatalf("expected 2x-scaled popup (180px global height) to auto-flip to TopStart, got %+v (vp=%+v)", res, vp)
		}
		wantGlobalY := vp.Size.Y - 150 - 180 - 4
		if math.Abs(float64(res.Pos.Y-wantGlobalY)) > 1.0 {
			t.Fatalf("expected flipped global Y ~ %v, got %v", wantGlobalY, res.Pos.Y)
		}
	})
}

// 18. RichTextSink.AppendIcon inline sprite/atlas resolution via TextureResolver with text fallback.
func TestGodotRichTextInlineSpriteIconsAndUnresolvedFallback(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		img := Image.CreateEmpty(16, 16, false, Image.FormatRgba8)
		iconTex := ImageTexture.CreateFromImage(img).AsTexture2D()
		resolver := &testNineSliceResolver{
			plain: map[string]Texture2D.Instance{
				"sprite_o2": iconTex,
			},
		}

		doc := richtext.New(
			richtext.Paragraph(style.AlignStart,
				richtext.Text("Produce "),
				richtext.Icon("sprite_o2", 28, style.Hex(0x38BDF8)),
				richtext.Text(" and "),
				richtext.Icon("sprite_unknown", 28, style.Hex(0xFFFFFF)),
			),
		)

		app := godot.MountApp(stage,
			ui.RichText(doc).TestID("rt-icons"),
			godot.MountOptions{
				HostOptions: godot.HostOptions{
					Textures: resolver,
				},
			},
		)

		rtID, _ := app.Host().FindByTestID("rt-icons")
		rtNode, _ := app.Host().NodeOf(rtID)
		rtl, _ := Object.As[RichTextLabel.Instance](rtNode)

		parsed := rtl.GetParsedText()
		if strings.Contains(parsed, "[sprite_o2]") {
			t.Fatalf("expected resolved sprite_o2 rendered via AddImage rather than text fallback, got parsed=%q", parsed)
		}
		if !strings.Contains(parsed, "[sprite_unknown]") {
			t.Fatalf("expected unresolved sprite_unknown to fall back to '[sprite_unknown]', got parsed=%q", parsed)
		}
		foundO2Call := false
		for _, k := range resolver.calls {
			if k == "sprite_o2" {
				foundO2Call = true
				break
			}
		}
		if !foundO2Call {
			t.Fatalf("expected TextureResolver.ResolveTexture(\"sprite_o2\") called, got %v", resolver.calls)
		}

		app.Destroy()
		if app.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
		}
	})
}

// 19. PropThemeVariation ("variation") composes cleanly with <style> compiled GX_* TypeVariations without clobbering.
func TestGodotThemeVariationPreservesCompiledClassVariationAndExplicitOverride(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		img := Image.CreateEmpty(20, 20, false, Image.FormatRgba8)
		texSlice := ImageTexture.CreateFromImage(img).AsTexture2D()
		resolver := &testNineSliceResolver{
			slices: map[string]nineSliceEntry{
				"r3_slice": {tex: texSlice, border: style.InsetsAll(4)},
			},
		}

		artistTheme := Theme.New()
		artistTheme.SetTypeVariation("CustomVar", "Button")
		customSB := StyleBoxFlat.New()
		customColor := Color.RGBA{R: 0.85, G: 0.32, B: 0.18, A: 1.0}
		customSB.SetBgColor(customColor)
		artistTheme.SetStylebox("normal", "CustomVar", customSB.AsStyleBox())

		btnBaseCls := style.NewClass("r3.btn_base",
			style.NineSlice("r3_slice"),
			style.NineSliceTint(style.Hex(0xFFFFFF)),
			style.PaddingAll(6),
		)
		btnActiveCls := style.NewClass("r3.btn_active",
			style.NineSliceTint(style.Hex(0x38BDF8)),
		)
		panelSliceCls := style.NewClass("r3.panel_slice",
			style.NineSlice("r3_slice"),
			style.PaddingAll(8),
		)
		panelFlatCls := style.NewClass("r3.panel_flat",
			style.Bg(style.Hex(0x1E293B)),
			style.Radius(6),
			style.PaddingAll(8),
		)

		srt := godot.NewRuntime()
		btnVarSig := srt.NewSignal("")
		activeSig := srt.NewSignal(false)
		phaseSig := srt.NewSignal(1)

		app := godot.MountApp(stage, ui.VBox(
			ui.Button("Action").
				Class(btnBaseCls).
				ClassWhen(btnActiveCls, activeSig).
				Variation(btnVarSig).
				TestID("r3-btn"),
			ui.Panel(ui.Label("Slice Panel")).
				Class(panelSliceCls).
				Variation("").
				TestID("r3-panel-slice"),
			ui.Panel(ui.Label("Flat Panel")).
				Class(panelFlatCls).
				Variation("").
				TestID("r3-panel-flat"),
			ui.When(func() bool { return phaseSig.Get() == 1 },
				ui.Button("Ephemeral").
					Class(btnBaseCls).
					Variation("CustomVar").
					TestID("r3-ephemeral"),
			),
			ui.When(func() bool { return phaseSig.Get() == 2 },
				ui.Button("Recycled").
					TestID("r3-recycled"),
			),
		), godot.MountOptions{
			Runtime: srt,
			HostOptions: godot.HostOptions{
				BaseTheme: artistTheme,
				Textures:  resolver,
			},
		})

		tc := app.Host().ThemeCache()

		// 1. Initial mount with variation="" MUST retain compiled GX_* variations and StyleBoxTexture / StyleBoxFlat.
		btnID, ok := app.Host().FindByTestID("r3-btn")
		if !ok {
			t.Fatal("missing r3-btn")
		}
		btnNode, _ := app.Host().NodeOf(btnID)
		btnCtrl, _ := Object.As[Control.Instance](btnNode)
		baseVar := string(btnCtrl.ThemeTypeVariation())
		if !strings.HasPrefix(baseVar, "GX_Button_") || !tc.Theme().IsTypeVariation(baseVar, "Button") {
			t.Fatalf("expected r3-btn with variation=\"\" to retain compiled GX_Button_* variation, got %q", baseVar)
		}
		if sbt, ok := Object.As[StyleBoxTexture.Instance](btnCtrl.GetThemeStylebox("normal")); !ok || sbt == StyleBoxTexture.Nil {
			t.Fatal("expected r3-btn with variation=\"\" to resolve 9-slice StyleBoxTexture")
		}

		psID, _ := app.Host().FindByTestID("r3-panel-slice")
		psNode, _ := app.Host().NodeOf(psID)
		psCtrl, _ := Object.As[Control.Instance](psNode)
		psVar := string(psCtrl.ThemeTypeVariation())
		if !strings.HasPrefix(psVar, "GX_PanelContainer_") || !tc.Theme().IsTypeVariation(psVar, "PanelContainer") {
			t.Fatalf("expected r3-panel-slice with variation=\"\" to retain compiled GX_PanelContainer_* variation, got %q", psVar)
		}
		if sbt, ok := Object.As[StyleBoxTexture.Instance](psCtrl.GetThemeStylebox("panel")); !ok || sbt == StyleBoxTexture.Nil {
			t.Fatal("expected r3-panel-slice with variation=\"\" to resolve 9-slice StyleBoxTexture")
		}

		pfID, _ := app.Host().FindByTestID("r3-panel-flat")
		pfNode, _ := app.Host().NodeOf(pfID)
		pfCtrl, _ := Object.As[Control.Instance](pfNode)
		pfVar := string(pfCtrl.ThemeTypeVariation())
		if !strings.HasPrefix(pfVar, "GX_PanelContainer_") || !tc.Theme().IsTypeVariation(pfVar, "PanelContainer") {
			t.Fatalf("expected r3-panel-flat with variation=\"\" to retain compiled GX_PanelContainer_* variation, got %q", pfVar)
		}
		if sbf, ok := Object.As[StyleBoxFlat.Instance](pfCtrl.GetThemeStylebox("panel")); !ok || sbf == StyleBoxFlat.Nil || !colorNear(sbf.BgColor(), toGDColorTest(style.Hex(0x1E293B))) {
			t.Fatalf("expected r3-panel-flat with variation=\"\" to resolve StyleBoxFlat(#1E293B)")
		}

		// 2. Setting variation="CustomVar" overrides ThemeTypeVariation to "CustomVar".
		btnVarSig.Set("CustomVar")
		app.Flush()
		if got := string(btnCtrl.ThemeTypeVariation()); got != "CustomVar" {
			t.Fatalf("expected explicit variation=\"CustomVar\", got %q", got)
		}
		if sbf, ok := Object.As[StyleBoxFlat.Instance](btnCtrl.GetThemeStylebox("normal")); !ok || !colorNear(sbf.BgColor(), customColor) {
			t.Fatalf("expected CustomVar StyleBoxFlat on r3-btn, got %+v", btnCtrl.GetThemeStylebox("normal"))
		}

		// 3. Toggling conditional classes while explicitVariation != "" preserves "CustomVar" while tracking classVariation.
		activeSig.Set(true)
		app.Flush()
		if got := string(btnCtrl.ThemeTypeVariation()); got != "CustomVar" {
			t.Fatalf("class toggle while explicitVariation=\"CustomVar\" clobbered ThemeTypeVariation: got %q", got)
		}

		// 4. Resetting variation="" restores the updated compiled classVariation (base + active).
		btnVarSig.Set("")
		app.Flush()
		activeVar := string(btnCtrl.ThemeTypeVariation())
		if !strings.HasPrefix(activeVar, "GX_Button_") || activeVar == baseVar {
			t.Fatalf("expected resetting variation=\"\" to restore active GX_Button_* variation (!= %q), got %q", baseVar, activeVar)
		}
		sbtActive, ok := Object.As[StyleBoxTexture.Instance](btnCtrl.GetThemeStylebox("normal"))
		if !ok || sbtActive == StyleBoxTexture.Nil || !colorNear(sbtActive.ModulateColor(), toGDColorTest(style.Hex(0x38BDF8))) {
			t.Fatalf("expected active 9-slice tint #38BDF8 after resetting variation=\"\", got %+v", sbtActive.ModulateColor())
		}

		// Toggling conditional class off while variation="" returns to baseVar.
		activeSig.Set(false)
		app.Flush()
		if got := string(btnCtrl.ThemeTypeVariation()); got != baseVar {
			t.Fatalf("expected base GX_Button_* variation %q after unsetting active class, got %q", baseVar, got)
		}

		// 5. Slot release & reuse clears both classVariation and explicitVariation to "".
		phaseSig.Set(0)
		app.Flush()
		phaseSig.Set(2)
		app.Flush()
		recID, ok := app.Host().FindByTestID("r3-recycled")
		if !ok {
			t.Fatal("missing r3-recycled")
		}
		recNode, _ := app.Host().NodeOf(recID)
		recCtrl, _ := Object.As[Control.Instance](recNode)
		if got := string(recCtrl.ThemeTypeVariation()); got != "" {
			t.Fatalf("expected recycled unclassed slot to have empty ThemeTypeVariation, got %q", got)
		}

		app.Destroy()
		if app.Host().LiveNodes() != 0 {
			t.Fatalf("leaked %d live host slots", app.Host().LiveNodes())
		}
	})
}

// 20. Pure layout containers default to MouseFilterIgnore and auto-upgrade to MouseFilterPass
// when pointer events or tooltips are attached, while honoring explicit mouseFilter overrides.
func TestGodotLayoutContainersDefaultMouseFilterIgnoreAndAutoUpgrade(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		srt := godot.NewRuntime()
		dynTip := srt.NewSignal("")
		app := godot.MountApp(stage, ui.Panel(
			ui.VBox().TestID("mf-vbox"),
			ui.HBox().TestID("mf-hbox"),
			ui.Flow().TestID("mf-flow"),
			ui.Grid(2).TestID("mf-grid"),
			ui.Margin(style.InsetsAll(4)).TestID("mf-margin"),
			ui.Center().TestID("mf-center"),
			ui.AspectRatio(float32(1)).TestID("mf-aspect"),
			ui.Control().TestID("mf-ctrl"),
			ui.Panel().TestID("mf-panel"),
			ui.Button("OK").TestID("mf-btn"),
			ui.HBox().OnPointerEnter(func() {}).TestID("mf-hbox-hover"),
			ui.VBox().OnClick(func() {}).TestID("mf-vbox-click"),
			ui.Control().Tooltip("Tip").TestID("mf-ctrl-tip"),
			ui.Label("Dyn").Tooltip(dynTip).TestID("mf-lbl-dyntip"),
			ui.Panel().Tooltip(dynTip).TestID("mf-panel-dyntip"),
			ui.VBox().FocusMode(style.FocusClick).TestID("mf-vbox-focus"),
			ui.HBox().MouseFilter(style.MouseIgnore).OnPointerEnter(func() {}).TestID("mf-explicit-ignore"), //gx:ignore GX1009 -- intentional explicit MouseIgnore override test
			ui.VBox().MouseFilter(style.MouseStop).TestID("mf-explicit-stop"),
		), godot.MountOptions{Runtime: srt})
		defer app.Destroy()

		checkMF := func(tid string, want Control.MouseFilter) {
			t.Helper()
			id, ok := app.Host().FindByTestID(tid)
			if !ok {
				t.Fatalf("missing TestID %q", tid)
			}
			node, ok := app.Host().NodeOf(id)
			if !ok {
				t.Fatalf("missing node for %q", tid)
			}
			ctrl, ok := Object.As[Control.Instance](node)
			if !ok {
				t.Fatalf("node %q is not a Control", tid)
			}
			if got := ctrl.MouseFilter(); got != want {
				t.Errorf("%s MouseFilter = %v, want %v", tid, got, want)
			}
		}

		for _, tid := range []string{
			"mf-vbox", "mf-hbox", "mf-flow", "mf-grid",
			"mf-margin", "mf-center", "mf-aspect", "mf-ctrl",
		} {
			checkMF(tid, Control.MouseFilterIgnore)
		}
		checkMF("mf-panel", Control.MouseFilterStop)
		checkMF("mf-btn", Control.MouseFilterStop)
		checkMF("mf-hbox-hover", Control.MouseFilterPass)
		checkMF("mf-vbox-click", Control.MouseFilterPass)
		checkMF("mf-ctrl-tip", Control.MouseFilterPass)
		checkMF("mf-lbl-dyntip", Control.MouseFilterIgnore)
		checkMF("mf-panel-dyntip", Control.MouseFilterStop)
		checkMF("mf-vbox-focus", Control.MouseFilterPass)
		checkMF("mf-explicit-ignore", Control.MouseFilterIgnore)
		checkMF("mf-explicit-stop", Control.MouseFilterStop)

		// Dynamic tooltip reversibly upgrades Ignore -> Pass and restores Ignore when cleared,
		// while preserving Stop default on Panel.
		dynTip.Set("Live tooltip")
		app.Flush()
		checkMF("mf-lbl-dyntip", Control.MouseFilterPass)
		checkMF("mf-panel-dyntip", Control.MouseFilterStop)

		dynTip.Set("")
		app.Flush()
		checkMF("mf-lbl-dyntip", Control.MouseFilterIgnore)
		checkMF("mf-panel-dyntip", Control.MouseFilterStop)

		// Logical MouseAuto clears explicit override and restores derived MouseFilter.
		stopID, _ := app.Host().FindByTestID("mf-explicit-stop")
		app.Host().SetLayout(stopID, style.LayoutSpec{Mask: style.LayoutHasMouseFilter, MouseFilter: style.MouseAuto})
		checkMF("mf-explicit-stop", Control.MouseFilterIgnore)

		ignID, _ := app.Host().FindByTestID("mf-explicit-ignore")
		app.Host().SetLayout(ignID, style.LayoutSpec{Mask: style.LayoutHasMouseFilter, MouseFilter: style.MouseAuto})
		checkMF("mf-explicit-ignore", Control.MouseFilterPass)
	})
}

// 21. Multiple <Portal layer="modal"> dialogs stack in chronological LIFO open order inside
// GXModals (newest dialog at highest Godot child index = rendered on top and hit-tested first),
// regardless of template declaration order.
func TestGodotStackedModalPortalsMountOnTopInLIFOOrder(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		srt := godot.NewRuntime()
		openDialog1 := srt.NewSignal(false)
		openDialog2 := srt.NewSignal(false)

		app := godot.MountApp(stage, runtime.ViewFunc(func(m *runtime.Assembler) {
			// Declare dialog 2 BEFORE dialog 1 in template order.
			m.MountConditional([]runtime.CondClause{{
				Cond: runtime.S[bool](openDialog2),
				Render: runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountPortal("modal", ui.Panel(ui.Button("Close 2").TestID("dlg2-btn")).TestID("dlg2-card"), anim.Fade(200*time.Millisecond))
				}),
			}}, nil, anim.Transition{})
			m.MountConditional([]runtime.CondClause{{
				Cond: runtime.S[bool](openDialog1),
				Render: runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountPortal("modal", ui.Panel(ui.Button("Open 2").TestID("dlg1-btn")).TestID("dlg1-card"), anim.Transition{})
				}),
			}}, nil, anim.Transition{})
		}), godot.MountOptions{Runtime: srt})
		defer app.Destroy()

		// Open dialog 1 first, then open dialog 2 from inside dialog 1.
		openDialog1.Set(true)
		app.Flush()
		openDialog2.Set(true)
		app.Flush()

		id1, ok1 := app.Host().FindByTestID("dlg1-card")
		id2, ok2 := app.Host().FindByTestID("dlg2-card")
		if !ok1 || !ok2 {
			t.Fatalf("missing stacked dialog nodes: ok1=%v ok2=%v", ok1, ok2)
		}
		n1, _ := app.Host().NodeOf(id1)
		n2, _ := app.Host().NodeOf(id2)
		if Object.Instance(n1.GetParent().AsObject()).ID() != Object.Instance(n2.GetParent().AsObject()).ID() {
			t.Fatalf("expected dlg1 and dlg2 under same GXModals parent")
		}
		if idx1, idx2 := n1.MoreArgs().GetIndex(false), n2.MoreArgs().GetIndex(false); idx2 <= idx1 {
			t.Fatalf("expected second-opened dialog on top (idx2 > idx1), got idx1=%d idx2=%d", idx1, idx2)
		}

		// Closing dialog 2 (with 200ms fade-out leave transition) immediately switches its entire
		// leaving subtree to MouseFilterIgnore so clicks pass straight through to dialog 1.
		btn2ID, _ := app.Host().FindByTestID("dlg2-btn")
		btn2Node, _ := app.Host().NodeOf(btn2ID)
		openDialog2.Set(false)
		app.Flush()
		c2, _ := Object.As[Control.Instance](n2)
		b2, _ := Object.As[Control.Instance](btn2Node)
		if c2.MouseFilter() != Control.MouseFilterIgnore || b2.MouseFilter() != Control.MouseFilterIgnore {
			t.Fatalf("expected leaving dialog 2 subtree immediately MouseFilterIgnore, got card=%v btn=%v",
				c2.MouseFilter(), b2.MouseFilter())
		}
	})
}
