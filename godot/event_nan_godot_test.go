package godot_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"graphics.gd/classdb/Button"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/ProgressBar"
	"graphics.gd/variant/Object"
)

// Step 3 Godot Headless Integration Test:
//  1. Verifies a real Godot Button "pressed" CGo callback panicking inside <TErrorBoundary>
//     does NOT SIGABRT the Godot process, switches cleanly to Fallback, and recovers via Retry;
//  2. Verifies SetFloat clamps NaN / ±Inf to 0 on real Godot Range/ProgressBar controls with 0 C++ errors.
func TestGodotEventPanicErrorBoundaryAndNaNSetFloatClamp(t *testing.T) {
	runOnMain(t, func(t testing.TB) {
		tree := requireSceneTree(t)
		stage := mountStage(t, tree)

		srt := godot.NewRuntime()
		shouldCrash := true
		ratioSig := srt.NewSignal(math.NaN())

		app := godot.MountApp(stage, ui.VBox(
			ui.ProgressBar().TestID("gd-nan-bar").BindValue(runtime.S[float64](ratioSig)),
			tkit.TErrorBoundary{
				Children: ui.Button("Explode").TestID("gd-crash-btn").OnClick(func() {
					if shouldCrash {
						panic("godot-cgo-click-panic")
					}
				}),
				Fallback: func(err any, reset func()) runtime.View {
					return ui.HBox(
						ui.Label(fmt.Sprintf("Caught: %v", err)).TestID("gd-err-lbl"),
						ui.Button("Retry").TestID("gd-retry-btn").OnClick(reset),
					)
				},
			},
		), godot.MountOptions{Runtime: srt})
		defer app.Destroy()

		// 1. Verify NaN and +Inf clamp safely to 0 on real Godot C++ ProgressBar.
		barID, ok := app.Host().FindByTestID("gd-nan-bar")
		if !ok {
			t.Fatal("missing gd-nan-bar")
		}
		barNode, _ := app.Host().NodeOf(barID)
		pb, _ := Object.As[ProgressBar.Instance](barNode)
		if got := float64(pb.AsRange().Value()); got != 0 {
			t.Fatalf("expected NaN clamped to 0 on Godot ProgressBar, got %v", got)
		}
		ratioSig.Set(math.Inf(1))
		app.Flush()
		if got := float64(pb.AsRange().Value()); got != 0 {
			t.Fatalf("expected +Inf clamped to 0 on Godot ProgressBar, got %v", got)
		}
		ratioSig.Set(42.5)
		app.Flush()
		if got := float64(pb.AsRange().Value()); got != 42.5 {
			t.Fatalf("expected finite 42.5 applied on Godot ProgressBar, got %v", got)
		}

		// 2. Emit real Godot C++ "pressed" signal on gd-crash-btn -> MUST isolate into TErrorBoundary!
		btnID, ok := app.Host().FindByTestID("gd-crash-btn")
		if !ok {
			t.Fatal("missing gd-crash-btn")
		}
		btnNode, _ := app.Host().NodeOf(btnID)
		gdBtn, _ := Object.As[Button.Instance](btnNode)
		Object.Call(gdBtn, "emit_signal", "pressed")

		errLblID, hasFallback := app.Host().FindByTestID("gd-err-lbl")
		if !hasFallback {
			t.Fatal("expected TErrorBoundary fallback mounted immediately after Godot C++ pressed signal panic")
		}
		errNode, _ := app.Host().NodeOf(errLblID)
		errLbl, _ := Object.As[Label.Instance](errNode)
		if !strings.Contains(errLbl.Text(), "godot-cgo-click-panic") {
			t.Fatalf("expected fallback label to contain panic message, got %q", errLbl.Text())
		}

		// 3. Disarm crash and emit "pressed" on Retry button -> primary button mounts back cleanly!
		shouldCrash = false
		retryID, ok := app.Host().FindByTestID("gd-retry-btn")
		if !ok {
			t.Fatal("missing gd-retry-btn")
		}
		retryNode, _ := app.Host().NodeOf(retryID)
		retryBtn, _ := Object.As[Button.Instance](retryNode)
		Object.Call(retryBtn, "emit_signal", "pressed")

		if _, restored := app.Host().FindByTestID("gd-crash-btn"); !restored {
			t.Fatal("expected gd-crash-btn restored after clicking Retry in Godot")
		}
	})
}
