package tkit_test

import (
	"fmt"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestTTabsHierarchicalDICommunicationAndInactiveSuspension(t *testing.T) {
	srt := signals.NewRuntime()
	activeSig := srt.NewSignal("overview")
	statsCounter := srt.NewSignal(0)
	statsEvalCount := 0

	app := gxtest.MountWithRuntime(srt, tkit.TTabs{
		Active: runtime.Bind[string](activeSig),
		Bar: runtime.Fragment(
			tkit.TTab{ID: runtime.V("overview"), Label: runtime.V("Overview"), Mods: runtime.Mods{TestID: "tab-overview"}},
			tkit.TTab{ID: runtime.V("stats"), Label: runtime.V("Stats"), Mods: runtime.Mods{TestID: "tab-stats"}},
		),
		Children: runtime.Fragment(
			tkit.TTabPanel{
				ID:       runtime.V("overview"),
				Children: ui.Label("Overview Body").TestID("panel-overview"),
			},
			tkit.TTabPanel{
				ID: runtime.V("stats"),
				Children: ui.Label().TestID("panel-stats").BindText(runtime.Fn(func() string {
					statsEvalCount++
					return fmt.Sprintf("Count=%d", statsCounter.Get())
				})),
			},
		),
	})
	defer app.Destroy()

	// Stats panel is initially hidden -> mutating statsCounter 10 times MUST NOT evaluate its bindings!
	evalsBefore := statsEvalCount
	for i := 1; i <= 10; i++ {
		statsCounter.Set(i)
		app.Flush()
	}
	if statsEvalCount != evalsBefore {
		t.Fatalf("expected inactive TTabPanel suspended (0 evals), got %d extra evals", statsEvalCount-evalsBefore)
	}

	// Click "Stats" tab -> communicates via TabsToken DI, unhides Stats panel, and syncs Count=10!
	app.Host.Click(app.Host.MustFind("tab-stats"))
	app.Flush()
	if activeSig.Get() != "stats" {
		t.Fatalf("expected active tab switched to stats via DI, got %q", activeSig.Get())
	}
	if got := app.Host.TextOf(app.Host.MustFind("panel-stats")); got != "Count=10" {
		t.Fatalf("expected Count=10 synced on tab show, got %q", got)
	}
}

func TestLayoutSurfacesSplitPaneAccordionAndErrorBoundary(t *testing.T) {
	srt := signals.NewRuntime()
	horizSig := srt.NewSignal(false)
	vertSplitSig := srt.NewSignal(false)
	accOpen := srt.NewSignal(true)
	shouldCrash := srt.NewSignal(false)
	siblingClicks := 0

	app := gxtest.MountWithRuntime(srt, tkit.TVBox{
		Gap: runtime.V(10),
		Children: runtime.Fragment(
			tkit.THBox{
				Gap: runtime.V(6),
				Children: tkit.TButton{
					Label:   runtime.V("Sibling"),
					Variant: runtime.V(tkit.VariantPrimary),
					Click:   func() { siblingClicks++ },
					Mods:    runtime.Mods{TestID: "btn-sibling"},
				},
			},
			tkit.TBox{
				Horizontal: runtime.S[bool](horizSig),
				Children: tkit.TCard{
					Title:    runtime.V("Surface Card"),
					Children: ui.Label("Card Body").TestID("card-body"),
					Footer:   ui.Label("Card Footer").TestID("card-footer"),
				},
			},
			tkit.TSplitPane{
				Vertical: runtime.S[bool](vertSplitSig),
				Offset:   runtime.V(220),
				Mods:     runtime.Mods{TestID: "split-root"},
				First: tkit.TAccordion{
					Title:    runtime.V("Details"),
					Open:     runtime.Bind[bool](accOpen),
					Children: ui.Label("Inside Accordion").TestID("acc-content"),
					Mods:     runtime.Mods{TestID: "acc-root"},
				},
				Second: ui.Label("Right Pane"),
			},
			tkit.TErrorBoundary{
				Children: ui.Label().TestID("isolated-child").BindText(runtime.Fn(func() string {
					if shouldCrash.Get() {
						panic("boom inside isolated child")
					}
					return "Healthy"
				})),
			},
		),
	})
	defer app.Destroy()

	// Switch TBox orientation and reactive TSplitPane orientation.
	horizSig.Set(true)
	vertSplitSig.Set(true)
	app.Flush()
	splitID := app.Host.MustFind("split-root")
	if app.Host.Node(splitID).Widget != schema.VSplit {
		t.Fatalf("expected reactive TSplitPane to switch to VSplit, got %s", app.Host.Node(splitID).Widget.Name)
	}

	// Toggle TAccordion closed -> unmounts acc-content.
	accOpen.Set(false)
	app.Flush()
	if _, ok := app.Host.FindByTestID("acc-content"); ok {
		t.Fatal("expected accordion body unmounted when Open=false")
	}

	// TErrorBoundary isolates crash without killing sibling controls, and Retry recovers cleanly!
	shouldCrash.Set(true)
	app.Flush()
	if _, ok := app.Host.FindByTestID("gx-error-fallback"); !ok {
		t.Fatal("expected default TErrorBoundary fallback mounted")
	}
	app.Host.Click(app.Host.MustFind("btn-sibling"))
	if siblingClicks != 1 {
		t.Fatalf("expected sibling button alive after isolated crash, got %d", siblingClicks)
	}

	// Recover via Retry button inside default error fallback.
	shouldCrash.Set(false)
	fbPanel := app.Host.MustFind("gx-error-fallback")
	fbHBox := app.Host.ChildrenOf(fbPanel)[0]
	retryBtn := app.Host.ChildrenOf(fbHBox)[1]
	app.Host.Click(retryBtn)
	app.Flush()
	if got := app.Host.TextOf(app.Host.MustFind("isolated-child")); got != "Healthy" {
		t.Fatalf("expected recovered child text 'Healthy', got %q", got)
	}
}
