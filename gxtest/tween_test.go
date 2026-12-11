package gxtest_test

import (
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestControlHandleTweenChannelPreemptionPresetsAndInfiniteUnmount(t *testing.T) {
	srt := signals.NewRuntime()
	showExtra := srt.NewSignal(true)
	var (
		barRef   runtime.Ref[runtime.ControlHandle]
		panelRef runtime.Ref[runtime.ControlHandle]
		spinRef  runtime.Ref[runtime.ControlHandle]
	)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.ProgressBar().Ref(&barRef).Value(10).TestID("tw-bar"),
		ui.Panel(ui.Label("Card")).Ref(&panelRef).TestID("tw-panel"),
		ui.When(showExtra,
			ui.Control().Ref(&spinRef).TestID("tw-spin"),
		),
	))
	defer app.Destroy()

	barID := app.Host.MustFind("tw-bar")
	panelID := app.Host.MustFind("tw-panel")
	app.Host.SetGlobalPosition(panelID, style.V2(100, 50))

	if app.Animating() {
		t.Fatal("expected quiescent initial mount with Animating() == false")
	}

	// 1. Channel preemption: start 250ms tween to 60, then at 50ms preempt with shorter 100ms tween to 90;
	// simultaneously run an independent "modulate" tween on the same node so channels do not collide!
	done60, done90, doneMod := 0, 0, 0
	barRef.Must().Tween(anim.ValueTo(60, 250*time.Millisecond), func() { done60++ })
	targetTint := style.Hex(0x22cc88)
	barRef.Must().Tween(anim.ModulateTo(targetTint, 200*time.Millisecond), func() { doneMod++ })

	app.AdvanceClock(50 * time.Millisecond)
	barRef.Must().Tween(anim.ValueTo(90, 100*time.Millisecond).Trans(anim.TransSpring), func() { done90++ })

	// At t=150ms (+100ms), ValueTo(90) completes while ModulateTo (due at 200ms) is still running.
	app.AdvanceClock(100 * time.Millisecond)
	if got := app.Host.Node(barID).Float(schema.PropValue); got != 90 {
		t.Fatalf("at t=150ms expected preempting ValueTo(90) applied, got %v", got)
	}
	if done60 != 0 || done90 != 1 || doneMod != 0 || !app.Animating() {
		t.Fatalf("unexpected completion state at t=150ms: done60=%d done90=%d doneMod=%d animating=%v",
			done60, done90, doneMod, app.Animating())
	}

	// Advancing past t=250ms completes ModulateTo AND must NOT revert value back to stale 60!
	app.AdvanceClock(120 * time.Millisecond)
	if got := app.Host.Node(barID).Float(schema.PropValue); got != 90 {
		t.Fatalf("preempted ValueTo(60) overwrote newer value: got %v, want 90", got)
	}
	if got := app.Host.Node(barID).Color(schema.PropModulate); got != targetTint || doneMod != 1 || done60 != 0 {
		t.Fatalf("expected independent ModulateTo completed without done60: col=%+v doneMod=%d done60=%d", got, doneMod, done60)
	}

	// 2. Shake + Pulse micro-interaction presets and custom Property path.
	panelDone := 0
	panelRef.Must().Tween(anim.Chain(
		anim.Shake(10, 100*time.Millisecond),
		anim.Pulse(1.12, 100*time.Millisecond),
		anim.Property("shader_parameter/glow", float32(0.75), 50*time.Millisecond).From(float32(0.0)),
	), func() { panelDone++ })

	// Explicit From(0.0) is visible prior to completion.
	if got := app.Host.Node(panelID).TweenProps["shader_parameter/glow"]; got != float32(0.0) {
		t.Fatalf("expected immediate From(0.0) on custom property, got %v", got)
	}
	app.AdvanceClock(250 * time.Millisecond)
	pNode := app.Host.Node(panelID)
	if panelDone != 1 || pNode.Rect.Pos != style.V2(100, 50) || pNode.Scale != style.V2(1, 1) {
		t.Fatalf("expected Shake/Pulse to return to exact origin (100,50) & scale (1,1): done=%d pos=%v scale=%v",
			panelDone, pNode.Rect.Pos, pNode.Scale)
	}
	if got := pNode.TweenProps["shader_parameter/glow"]; got != float32(0.75) {
		t.Fatalf("expected final shader_parameter/glow=0.75, got %v", got)
	}

	// 3. Infinite loop tween stays active across AdvanceClock and cancels automatically when node unmounts.
	spinRef.Must().Tween(anim.RotateTo(360, 500*time.Millisecond).Relative().Loops(0))
	if !app.Animating() {
		t.Fatal("expected infinite tween to report Animating() == true")
	}
	app.AdvanceClock(2 * time.Second)
	if !app.Animating() {
		t.Fatal("expected infinite tween to remain active across clock advances")
	}
	showExtra.Set(false)
	app.Flush()
	if app.Animating() {
		t.Fatal("expected unmounting node to automatically cancel infinite tween")
	}
}

func TestElemTweenModifiersInitialStaticAndSubsequentAnimated(t *testing.T) {
	srt := signals.NewRuntime()
	pct := srt.NewSignal(35.0)
	tint := srt.NewSignal(style.Hex(0x112233))
	sz := srt.NewSignal(style.V2(180, 40))

	app := gxtest.MountWithRuntime(srt, ui.Panel(
		ui.ProgressBar().TweenValue(pct, 200*time.Millisecond, anim.TransSpring).TestID("live-bar"),
	).TweenModulate(tint, 150*time.Millisecond).TweenMinSize(sz, 180*time.Millisecond).TestID("live-box"))
	defer app.Destroy()

	barID := app.Host.MustFind("live-bar")
	boxID := app.Host.MustFind("live-box")

	// Initial mount MUST apply values statically with zero active animations.
	if app.Animating() {
		t.Fatal("expected initial TweenValue/TweenModulate/TweenMinSize mount to be static (0 tweens)")
	}
	if app.Host.Node(barID).Float(schema.PropValue) != 35.0 ||
		app.Host.Node(boxID).Color(schema.PropModulate) != style.Hex(0x112233) ||
		app.Host.CombinedMinSize(boxID) != style.V2(180, 40) {
		t.Fatal("initial static values mismatch")
	}

	// Reactive mutation schedules Host.StartTween; values settle when virtual clock reaches dueAt.
	pct.Set(85.0)
	tint.Set(style.Hex(0x445566))
	sz.Set(style.V2(260, 64))
	app.Flush()

	if !app.Animating() {
		t.Fatal("expected reactive Tween* updates to schedule host tweens")
	}
	if app.Host.Node(barID).Float(schema.PropValue) != 35.0 {
		t.Fatal("expected value to remain at 35.0 until dueAt")
	}

	app.AdvanceClock(200 * time.Millisecond)
	if app.Animating() {
		t.Fatal("expected all tweens completed at 200ms")
	}
	if got := app.Host.Node(barID).Float(schema.PropValue); got != 85.0 {
		t.Fatalf("expected final value 85.0, got %v", got)
	}
	if got := app.Host.Node(boxID).Color(schema.PropModulate); got != style.Hex(0x445566) {
		t.Fatalf("expected final modulate 0x445566, got %+v", got)
	}
	if got := app.Host.CombinedMinSize(boxID); got != style.V2(260, 64) {
		t.Fatalf("expected final MinSize (260, 64), got %v", got)
	}
}

func TestPerRowDynamicLeaveTransitionWithNestedComponentAndZeroDoubleEval(t *testing.T) {
	type rowItem struct {
		ID       string
		LeaveDur time.Duration
	}
	srt := signals.NewRuntime()
	items := srt.NewSignal([]rowItem{
		{ID: "fast", LeaveDur: 100 * time.Millisecond},
		{ID: "slow", LeaveDur: 250 * time.Millisecond},
	}, signals.SignalOptions[[]rowItem]{Equal: runtime.AlwaysUpdate[[]rowItem]})
	showCond := srt.NewSignal(false)
	condEvalCount := 0
	childDestroyed := 0

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		// @if false branch MUST perform 0 evaluations of its transition constructor!
		ui.When(showCond, runtime.ViewFunc(func(m *runtime.Assembler) {
			condEvalCount++
			id := m.ElemBegin(schema.Panel)
			m.BindTransition(id, anim.Fade(120*time.Millisecond))
			m.ElemEnd()
		})),
		// Per-row dynamic transition depending on rowItem.LeaveDur with a nested child component inside!
		ui.For(items, func(r rowItem) string { return r.ID }, func(rc *runtime.RowCtx[rowItem, string]) runtime.View {
			dur := rc.Item().LeaveDur
			return ui.Panel(
				ui.Comp("InnerBadge", func(c *runtime.Ctx) runtime.View {
					c.OnDestroy(func() { childDestroyed++ })
					return ui.Label("badge-" + rc.Key()).TestID("badge-" + rc.Key())
				}),
			).Transition(anim.Fade(dur)).TestID("row-" + rc.Key())
		}),
	))
	defer app.Destroy()

	if condEvalCount != 0 {
		t.Fatalf("expected 0 evaluations while When(false), got %d", condEvalCount)
	}

	// Remove both rows simultaneously: "fast" holds for 100ms, "slow" holds for 250ms,
	// while both inner child components run OnDestroy immediately yet keep their visual badge nodes inside!
	items.Set(nil)
	app.Flush()

	if childDestroyed != 2 {
		t.Fatalf("expected both inner child components logically destroyed immediately, got %d", childDestroyed)
	}
	if _, ok := app.Host.FindByTestID("badge-fast"); !ok {
		t.Fatal("expected nested child visual node badge-fast preserved inside leaving Panel")
	}
	if _, ok := app.Host.FindByTestID("badge-slow"); !ok {
		t.Fatal("expected nested child visual node badge-slow preserved inside leaving Panel")
	}

	// At t=120ms: "fast" (100ms) is physically removed, "slow" (250ms) is still leaving!
	app.AdvanceClock(120 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("row-fast"); ok {
		t.Fatal("expected row-fast physically removed after 100ms")
	}
	if _, ok := app.Host.FindByTestID("badge-slow"); !ok {
		t.Fatal("expected row-slow and nested badge-slow still held at 120ms")
	}

	// At t=260ms: "slow" finishes and frees all remaining nodes (0 leaks).
	app.AdvanceClock(140 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("row-slow"); ok {
		t.Fatal("expected row-slow physically removed after 250ms")
	}
}
