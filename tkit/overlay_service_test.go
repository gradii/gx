package tkit_test

import (
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type confirmResult struct {
	Approved bool
	Note     string
}

func deepConfirmActions() runtime.View {
	return ui.Comp("DeepConfirmActions", func(c *runtime.Ctx) runtime.View {
		ovRef := headless.OverlayRefToken.Inject(c)
		prompt, _ := headless.OverlayData[string](c)
		return ui.HBox(
			ui.Label(prompt).TestID("overlay-prompt"),
			ui.Button("Cancel").TestID("btn-cancel").OnClick(func() {
				ovRef.Close()
			}),
			ui.Button("Approve").TestID("btn-approve").OnClick(func() {
				ovRef.CloseWith(confirmResult{Approved: true, Note: prompt})
			}),
		)
	})
}

func TestImperativeOpenOverlayDeepChildCloseResultFocusTrapAndRefusableGuard(t *testing.T) {
	srt := signals.NewRuntime()
	showOriginSig := srt.NewSignal(true)

	var (
		triggerRef  runtime.Ref[runtime.ControlHandle]
		childOrigin runtime.Origin
	)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.Button("Open Modal").Ref(&triggerRef).TestID("trigger-btn"),
		ui.When(runtime.S(showOriginSig),
			ui.Comp("SubOrigin", func(c *runtime.Ctx) runtime.View {
				childOrigin = c.Origin()
				return ui.Label("sub")
			}),
		),
	))
	defer app.Destroy()

	triggerID := app.Host.MustFind("trigger-btn")
	app.Host.Focus(triggerID)
	if !app.Host.HasFocus(triggerID) {
		t.Fatal("expected trigger button focused before opening overlay")
	}

	// 1. Imperative OpenOverlay with ComponentPortal, OverlayData, auto-focus, Tab focus-trap,
	//    deep child OverlayRefToken.CloseWith(result), and RestoreFocus:
	cfg := headless.ModalOverlayConfig()
	cfg.Data = "Deploy v1.0?"
	modalPortal := portal.NewComponentPortalFunc(func() runtime.View {
		return ui.Panel(deepConfirmActions()).TestID("imp-modal-card")
	}, portal.WithTransition(anim.Fade(120*time.Millisecond)))

	var (
		gotRes   confirmResult
		gotOK    bool
		closedCt int
	)
	ref := headless.OpenOverlay[confirmResult](app.Root, modalPortal, cfg)
	ref.OnClosed(func(res confirmResult, ok bool) {
		gotRes = res
		gotOK = ok
		closedCt++
	})

	cancelID := app.Host.MustFind("btn-cancel")
	approveID := app.Host.MustFind("btn-approve")
	if !app.Host.HasFocus(cancelID) {
		t.Fatal("expected AutoFocus to move focus to first modal button (Cancel)")
	}
	if got := app.Host.TextOf(app.Host.MustFind("overlay-prompt")); got != "Deploy v1.0?" {
		t.Fatalf("expected OverlayData 'Deploy v1.0?', got %q", got)
	}

	// Modal Tab focus ring cycles Cancel -> Approve -> Cancel:
	app.Overlays.HandleTab(false)
	if !app.Host.HasFocus(approveID) {
		t.Fatal("expected Tab to advance focus to Approve")
	}
	app.Overlays.HandleTab(false)
	if !app.Host.HasFocus(cancelID) {
		t.Fatal("expected Tab to wrap around to Cancel")
	}

	// Click deep Approve button -> closes with strongly-typed confirmResult & immediately restores focus:
	app.Host.Click(approveID)
	app.Flush()
	if closedCt != 1 || !gotOK || !gotRes.Approved || gotRes.Note != "Deploy v1.0?" {
		t.Fatalf("expected OnClosed({Approved:true, Note:'Deploy v1.0?'}, true), got (%+v, %v) ct=%d", gotRes, gotOK, closedCt)
	}
	if !app.Host.HasFocus(triggerID) {
		t.Fatal("expected focus restored to trigger button immediately upon CloseWith")
	}
	if app.Overlays.Len() != 0 {
		t.Fatalf("expected OverlayStack immediately popped on CloseWith (got len=%d)", app.Overlays.Len())
	}
	app.AdvanceClock(150 * time.Millisecond)

	// 2. Nested LIFO overlays + Refusable CanClose busy guard:
	outerClosed := false
	outerRef := headless.OpenOverlay[struct{}](app.Root, portal.NewViewPortal(
		ui.Panel(ui.Button("OuterBtn").TestID("outer-btn")).TestID("outer-modal"),
		app.Root,
	))
	outerRef.OnClosed(func(_ struct{}, _ bool) { outerClosed = true })

	busy := true
	innerCfg := headless.ModalOverlayConfig()
	innerCfg.CanClose = func(reason headless.OverlayDismissReason) bool {
		return !busy
	}
	var innerOK = true
	innerClosed := false
	innerRef := headless.OpenOverlay[string](app.Root, portal.NewViewPortal(
		ui.Panel(ui.Button("InnerBtn").TestID("inner-btn")).TestID("inner-modal"),
		app.Root,
	), innerCfg)
	innerRef.OnClosed(func(_ string, ok bool) {
		innerClosed = true
		innerOK = ok
	})

	// Escape while busy == true MUST be refused by CanClose without closing inner or outer modal!
	app.PressEscape()
	if innerClosed || outerClosed || !innerRef.IsOpen() {
		t.Fatal("expected CanClose guard to refuse Escape while busy == true")
	}
	if _, ok := app.Host.FindByTestID("inner-modal"); !ok {
		t.Fatal("expected inner-modal nodes kept intact when dismissal refused")
	}

	// Clear busy -> Escape #1 closes ONLY inner modal (ok == false); Escape #2 closes outer modal!
	busy = false
	app.PressEscape()
	if !innerClosed || innerOK || outerClosed || !outerRef.IsOpen() {
		t.Fatalf("expected Escape #1 to close only inner modal with ok=false (innerClosed=%v ok=%v outerClosed=%v)", innerClosed, innerOK, outerClosed)
	}
	app.PressEscape()
	if !outerClosed || app.Overlays.Len() != 0 {
		t.Fatal("expected Escape #2 to close outer modal")
	}

	// 3. Unmounting Origin component while imperative overlay (WithOrigin) is open tears down cleanly:
	tetherClosed := false
	tetherP := portal.NewViewPortal(ui.Panel(ui.Label("Tethered")).TestID("tethered-modal"), childOrigin)
	tetherRef := headless.OpenOverlay[struct{}](childOrigin, tetherP)
	tetherRef.OnClosed(func(_ struct{}, _ bool) { tetherClosed = true })
	if app.Overlays.Len() != 1 {
		t.Fatalf("expected 1 active overlay, got %d", app.Overlays.Len())
	}
	showOriginSig.Set(false)
	app.Flush()
	if !tetherClosed || tetherRef.IsOpen() || app.Overlays.Len() != 0 {
		t.Fatalf("expected Origin unmount to ForceClose overlay and pop OverlayStack (closed=%v len=%d)", tetherClosed, app.Overlays.Len())
	}
}

func TestDeclarativeTDialogAndTPopoverProvideUnifiedOverlayRefToken(t *testing.T) {
	srt := signals.NewRuntime()
	dialogOpen := srt.NewSignal(true)
	popOpen := srt.NewSignal(true)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TDialog{
			Open:  runtime.Bind[bool](dialogOpen),
			Title: runtime.V("Unified Close"),
			Children: ui.Comp("DeepDialogCloseChild", func(c *runtime.Ctx) runtime.View {
				ov := headless.OverlayRefToken.Inject(c)
				return ui.Button("Close Dialog").TestID("deep-dlg-close").OnClick(func() {
					ov.Close()
				})
			}),
		},
		tkit.TPopover{
			Open:    runtime.Bind[bool](popOpen),
			Trigger: ui.Button("PopTrigger"),
			Content: ui.Comp("DeepPopoverCloseChild", func(c *runtime.Ctx) runtime.View {
				inj := c.Injector()
				return ui.Button("Close Popover").TestID("deep-pop-close").OnClick(func() {
					headless.CloseOverlay(inj)
				})
			}),
		},
	))
	defer app.Destroy()

	app.Host.Click(app.Host.MustFind("deep-pop-close"))
	app.Flush()
	if popOpen.Get() {
		t.Fatal("expected deep child CloseOverlay(c) to close declarative TPopover")
	}
	if !dialogOpen.Get() {
		t.Fatal("expected TDialog still open after closing TPopover")
	}

	app.Host.Click(app.Host.MustFind("deep-dlg-close"))
	app.Flush()
	if dialogOpen.Get() {
		t.Fatal("expected deep child OverlayRefToken.Inject(c).Close() to close declarative TDialog")
	}
}
