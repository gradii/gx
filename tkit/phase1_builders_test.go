package tkit_test

import (
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

var customBtnCls = style.NewClass("test.FluentBtn", style.PaddingAll(6))

func TestPhase1GeneratedWithBuildersCrossPackageCustomUnionAndBatchedEmit(t *testing.T) {
	srt := signals.NewRuntime()
	labelSig := srt.NewSignal("Deploy")
	variantSig := srt.NewSignal(tkit.VariantPrimary)
	inputSig := srt.NewSignal("hello")
	dialogOpen := srt.NewSignal(false)

	sigA := srt.NewSignal(0)
	sigB := srt.NewSignal(0)
	effectRuns := 0
	fx := srt.Effect(func() {
		_ = sigA.Get() + sigB.Get()
		effectRuns++
	})
	defer fx.Destroy()
	srt.Flush()
	effectRuns = 0

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		// Cross-package calls to WithLabel (standard StringVal) AND WithVariant (unexported _gxVal_TButton_Variant)
		// with both enum literal and *signals.Signal[tkit.ButtonVariant]!
		tkit.TButton{}.
			WithLabel(labelSig).
			WithVariant(tkit.VariantDanger).
			WithVariant(variantSig).
			WithDisabled(false).
			WithClass(customBtnCls).
			WithTestID("fluent-btn").
			WithClick(func() {
				sigA.Set(sigA.Get() + 1)
				sigB.Set(sigB.Get() + 10)
			}),
		tkit.TInput{}.
			WithValue(inputSig).
			WithPlaceholder("Type...").
			WithClearable(true).
			WithTestID("fluent-input"),
		tkit.TDialog{}.
			WithOpen(dialogOpen).
			WithTitle(func() string { return "Dialog: " + labelSig.Get() }).
			WithChildren(
				ui.Label("Modal Body").TestID("fluent-modal-body"),
				ui.Label("Modal Note").TestID("fluent-modal-note"),
			),
	))
	defer app.Destroy()

	btnID := app.Host.MustFind("fluent-btn")
	if got := app.Host.TextOf(btnID); got != "Deploy" {
		t.Fatalf("expected initial TButton label 'Deploy', got %q", got)
	}

	// Clicking stateless TButton emits via u.Click.Emit(m.Runtime()), batching sigA + sigB into 1 Effect run!
	app.Host.Click(btnID)
	app.Flush()
	if sigA.Get() != 1 || sigB.Get() != 10 {
		t.Fatalf("expected sigA=1 sigB=10, got %d %d", sigA.Get(), sigB.Get())
	}
	if effectRuns != 1 {
		t.Fatalf("expected batched Click output to trigger Effect once, got %d", effectRuns)
	}

	// Update custom enum signal & label signal.
	labelSig.Set("Shipped")
	variantSig.Set(tkit.VariantGhost)
	dialogOpen.Set(true)
	app.Flush()

	if got := app.Host.TextOf(btnID); got != "Shipped" {
		t.Fatalf("expected updated TButton label 'Shipped', got %q", got)
	}
	if _, ok := app.Host.FindByTestID("fluent-modal-body"); !ok {
		t.Fatal("expected TDialog opened via WithOpen(dialogOpen)")
	}
	if _, ok := app.Host.FindByTestID("fluent-modal-note"); !ok {
		t.Fatal("expected second variadic child in TDialog.WithChildren(...)")
	}
}
