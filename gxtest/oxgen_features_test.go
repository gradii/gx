package gxtest

import (
	"math"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestNinePatchRectPropsAndNaNDedupInGXTest(t *testing.T) {
	srt := signals.NewRuntime()
	regionSig := srt.NewSignal(style.Rect{Pos: style.V2(16, 32), Size: style.V2(64, 48)})
	drawCenterSig := srt.NewSignal(false)

	app := MountWithRuntime(srt,
		ui.NinePatch("oni_frame_slices").
			PatchMargins(style.Insets{Left: 6, Top: 8, Right: 10, Bottom: 12}).
			BindRegionRect(runtime.S(regionSig)).
			BindDrawCenter(runtime.S(drawCenterSig)).
			AxisStretch(style.StretchTile, style.StretchTileFit).
			TestID("np-card"),
	)
	defer func() {
		app.Destroy()
		if live := app.Host.LiveNodes(); live != 0 {
			t.Fatalf("expected 0 live nodes after Destroy, got %d", live)
		}
	}()

	npID := app.Host.MustFind("np-card")
	n := app.Host.Node(npID)
	if got := n.String(schema.PropTexture); got != "oni_frame_slices" {
		t.Fatalf("expected texture 'oni_frame_slices', got %q", got)
	}
	if got := n.InsetsOf(schema.PropPatchMargins); got != (style.Insets{Left: 6, Top: 8, Right: 10, Bottom: 12}) {
		t.Fatalf("unexpected patchMargins: %+v", got)
	}
	if got := n.RegionRect(); got != (style.Rect{Pos: style.V2(16, 32), Size: style.V2(64, 48)}) {
		t.Fatalf("unexpected regionRect: %+v", got)
	}
	if n.Bool(schema.PropDrawCenter) {
		t.Fatal("expected drawCenter=false")
	}
	if n.Int(schema.PropAxisStretchH) != int(style.StretchTile) || n.Int(schema.PropAxisStretchV) != int(style.StretchTileFit) {
		t.Fatalf("unexpected axis stretch modes: h=%d v=%d", n.Int(schema.PropAxisStretchH), n.Int(schema.PropAxisStretchV))
	}

	// NaN-safe EqRect deduplication: repeated NaN writes must not re-dirty host props.
	nan := float32(math.NaN())
	regionSig.Set(style.Rect{Pos: style.V2(nan, 0), Size: style.V2(32, 32)})
	app.Flush()
	writesBefore := app.Host.PropWriteCount
	regionSig.Set(style.Rect{Pos: style.V2(nan, 0), Size: style.V2(32, 32)})
	app.Flush()
	if app.Host.PropWriteCount != writesBefore {
		t.Fatalf("expected NaN-equal Rect to skip redundant host write: before=%d after=%d", writesBefore, app.Host.PropWriteCount)
	}
}

func TestFreeCanvasReactiveGeometryTweensAndPointerWheelEvents(t *testing.T) {
	srt := signals.NewRuntime()
	posSig := srt.NewSignal(style.V2(20, 40))
	sizeSig := srt.NewSignal(style.V2(160, 90))
	scaleSig := srt.NewSignal(style.V2(1, 1))
	rotSig := srt.NewSignal(math.Pi / 4)
	pivotSig := srt.NewSignal(style.V2(80, 45))

	var (
		moves  []schema.PointerEvent
		wheels []schema.WheelEvent
	)

	app := MountWithRuntime(srt,
		ui.Control(
			ui.Panel(ui.Label("Node")).
				TweenPos(posSig, 100*time.Millisecond, anim.TransCubic).
				BindSize(runtime.S(sizeSig)).
				TweenScale(scaleSig, 80*time.Millisecond, anim.TransQuad).
				BindRotation(runtime.S(rotSig)).
				BindPivot(runtime.S(pivotSig)).
				TestID("graph-node"),
		).
			ExpandBoth().
			OnPointerMove(func(ev schema.PointerEvent) { moves = append(moves, ev) }).
			OnWheel(func(ev schema.WheelEvent) { wheels = append(wheels, ev) }).
			TestID("graph-canvas"),
	)
	defer func() {
		app.Destroy()
		if live := app.Host.LiveNodes(); live != 0 {
			t.Fatalf("expected 0 live nodes after Destroy, got %d", live)
		}
	}()

	nodeID := app.Host.MustFind("graph-node")
	n := app.Host.Node(nodeID)
	if n.Rect.Pos != style.V2(20, 40) || n.Rect.Size != style.V2(160, 90) {
		t.Fatalf("expected initial Rect Pos=(20,40) Size=(160,90), got %+v", n.Rect)
	}
	if n.Pivot != style.V2(80, 45) {
		t.Fatalf("expected Pivot=(80,45), got %+v", n.Pivot)
	}
	if math.Abs(float64(n.RotationDeg)-45.0) > 0.01 {
		t.Fatalf("expected RotationDeg ~45, got %v", n.RotationDeg)
	}

	// Reactive @tween:pos and @tween:scale apply on clock completion while preserving explicit Pivot.
	posSig.Set(style.V2(240, 180))
	scaleSig.Set(style.V2(1.5, 1.5))
	sizeSig.Set(style.V2(200, 110))
	app.Flush()

	if !app.Animating() {
		t.Fatal("expected pos and scale tweens active before clock advance")
	}
	if n.Rect.Size != style.V2(200, 110) {
		t.Fatalf("expected non-tweened BindSize applied immediately, got %+v", n.Rect.Size)
	}
	app.AdvanceClock(120 * time.Millisecond)
	if app.Animating() {
		t.Fatal("expected tweens completed after 120ms")
	}
	if n.Rect.Pos != style.V2(240, 180) || n.Scale != style.V2(1.5, 1.5) || n.Pivot != style.V2(80, 45) {
		t.Fatalf("unexpected post-tween state: pos=%+v scale=%+v pivot=%+v", n.Rect.Pos, n.Scale, n.Pivot)
	}

	// Dispatch @PointerMove and @Wheel on canvas.
	canvasID := app.Host.MustFind("graph-canvas")
	wantMove := schema.PointerEvent{
		LocalPos:  style.V2(110, 75),
		GlobalPos: style.V2(310, 275),
		Delta:     style.V2(12, -8),
		Buttons:   schema.MouseMaskMiddle,
		Shift:     true,
	}
	app.PointerMove(canvasID, wantMove)
	if len(moves) != 1 || moves[0] != wantMove {
		t.Fatalf("unexpected @PointerMove events: %+v", moves)
	}

	wantWheel := schema.WheelEvent{
		LocalPos:  style.V2(110, 75),
		GlobalPos: style.V2(310, 275),
		Delta:     style.V2(0, -1),
		Factor:    1,
		Ctrl:      true,
	}
	app.Wheel(canvasID, wantWheel)
	if len(wheels) != 1 || wheels[0] != wantWheel {
		t.Fatalf("unexpected @Wheel events: %+v", wheels)
	}
}

func TestExtraPortalLayersOrderingFocusAndModalInertness(t *testing.T) {
	app := MountWithLayers(
		ui.VBox(
			ui.Button("World Btn").TestID("world-btn"),
			ui.Portal("hud",
				ui.Button("HUD Btn").TestID("hud-btn"),
			),
			ui.Portal("inspect",
				ui.Button("Inspect Btn").TestID("inspect-btn"),
			),
			ui.Portal("modal",
				ui.Button("Modal Btn").TestID("modal-btn"),
			),
		),
		[]string{"hud", "inspect", "drawer", "modal", "hud"},
	)

	// Reserved "modal" and duplicate "hud" are filtered; custom order preserved.
	gotLayers := app.Host.ExtraPortalLayers()
	if len(gotLayers) != 3 || gotLayers[0] != "hud" || gotLayers[1] != "inspect" || gotLayers[2] != "drawer" {
		t.Fatalf("expected ExtraPortalLayers [hud inspect drawer], got %v", gotLayers)
	}

	hudLayerID, ok := app.PortalLayerID("hud")
	if !ok || hudLayerID == 0 || hudLayerID == app.Host.RootID() || hudLayerID == app.Host.OverlayID() {
		t.Fatalf("expected dedicated HUD portal layer container, got id=%d ok=%v", hudLayerID, ok)
	}
	inspectLayerID, _ := app.PortalLayerID("inspect")
	hudBtnID := app.Host.MustFind("hud-btn")
	inspectBtnID := app.Host.MustFind("inspect-btn")
	modalBtnID := app.Host.MustFind("modal-btn")

	if app.Host.Node(hudBtnID).Parent != hudLayerID {
		t.Fatalf("expected hud-btn mounted inside GXLayer_hud (%d), got parent=%d", hudLayerID, app.Host.Node(hudBtnID).Parent)
	}
	if app.Host.Node(inspectBtnID).Parent != inspectLayerID {
		t.Fatalf("expected inspect-btn mounted inside GXLayer_inspect (%d), got parent=%d", inspectLayerID, app.Host.Node(inspectBtnID).Parent)
	}
	if app.Host.Node(modalBtnID).Parent != app.Host.OverlayID() {
		t.Fatalf("expected modal-btn mounted inside OverlayRoot (%d), got parent=%d", app.Host.OverlayID(), app.Host.Node(modalBtnID).Parent)
	}

	// Stage-4 Tab order cycles: Root -> GXLayer_hud -> GXLayer_inspect -> OverlayRoot.
	worldBtnID := app.Host.MustFind("world-btn")
	app.Host.Focus(worldBtnID)
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if app.Host.FocusedID() != hudBtnID {
		t.Fatalf("expected Tab from world-btn to focus hud-btn, got %d", app.Host.FocusedID())
	}
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if app.Host.FocusedID() != inspectBtnID {
		t.Fatalf("expected Tab from hud-btn to focus inspect-btn, got %d", app.Host.FocusedID())
	}

	// Pushing a modal marks BOTH Root AND all ExtraPortalLayers inert!
	releaseModal := app.Overlays.Push(headless.OverlayEntry{
		Kind:         "modal",
		ContainerID:  modalBtnID,
		TrapFocus:    true,
		RestoreFocus: runtime.NewControlHandle(app.Host, inspectBtnID),
	})
	if !app.Host.Node(app.Host.RootID()).Inert || !app.Host.Node(hudLayerID).Inert || !app.Host.Node(inspectLayerID).Inert {
		t.Fatal("expected Root, GXLayer_hud, and GXLayer_inspect marked inert while modal is open")
	}
	app.Host.Focus(hudBtnID)
	if app.Host.FocusedID() == hudBtnID {
		t.Fatal("expected inert GXLayer_hud button to reject Focus while modal is open")
	}
	releaseModal()
	if app.Host.Node(hudLayerID).Inert || app.Host.FocusedID() != inspectBtnID {
		t.Fatalf("expected GXLayer_hud restored and focus returned to inspect-btn, inert=%v focused=%d",
			app.Host.Node(hudLayerID).Inert, app.Host.FocusedID())
	}

	app.Destroy()
	if live := app.Host.LiveNodes(); live != 0 {
		t.Fatalf("expected 0 live nodes after Destroy with ExtraPortalLayers, got %d", live)
	}
}

func TestPopupAnchorRootScaleAutoFlipInGXTest(t *testing.T) {
	srt := signals.NewRuntime()
	var (
		trigRef runtime.Ref[runtime.ControlHandle]
		popRef  runtime.Ref[runtime.ControlHandle]
		lastRes headless.PlacementResult
	)

	mountScaled := func(scale float32) {
		app := NewAppWithOptions(
			ui.Comp("ScaledPopupProbe", func(c *runtime.Ctx) runtime.View {
				return ui.Control(
					ui.Button("Trigger").Ref(&trigRef).TestID("trig"),
					ui.Portal("popover",
						ui.Panel(ui.Label("Popup")).Ref(&popRef).TestID("pop"),
					),
					runtime.ViewFunc(func(m *runtime.Assembler) {
						detach := headless.BindPopupAnchorInTree(m, &popRef, &trigRef, headless.AnchorConfig{
							Placement:        headless.BottomStart,
							Gap:              4,
							ViewportMargin:   8,
							OnPositionChange: func(r headless.PlacementResult) { lastRes = r },
						})
						c.OnDestroy(detach)
					}),
				)
			}),
			HostOptions{
				Runtime:   srt,
				Viewport:  style.Rect{Size: style.V2(800, 600)},
				RootScale: style.V2(scale, scale),
			},
		)
		defer app.Destroy()

		trigID := app.Host.MustFind("trig")
		popID := app.Host.MustFind("pop")
		// Trigger at Y=450..470 leaves 130px below before viewport bottom (600).
		// Unscaled popup height is 90px (fits in 130px); 2x-scaled popup is 180px (overflows 130px -> auto-flips!).
		app.Host.SetMockGeometry(trigID, style.Rect{Pos: style.V2(100, 450), Size: style.V2(80, 20)}, style.V2(80, 20))
		app.Host.ResizeNode(popID, style.V2(100, 90))
		app.Flush()
	}

	mountScaled(1.0)
	if lastRes.Flipped || lastRes.Placement != headless.BottomStart {
		t.Fatalf("expected scale=1.0 popup (90px) to fit below trigger without flip, got %+v", lastRes)
	}

	mountScaled(2.0)
	if !lastRes.Flipped || lastRes.Placement != headless.TopStart {
		t.Fatalf("expected scale=2.0 popup (180px global) to auto-flip to TopStart, got %+v", lastRes)
	}
}
