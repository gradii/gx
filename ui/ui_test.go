package ui_test

import (
	"fmt"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

var badgeStyle = style.NewClass("test.Badge",
	style.PaddingXY(8, 4),
	style.Radius(4),
	style.BgToken(style.TokenAccentPrimary),
)

// StatusBadge is a Pure-Go (Option A) component struct implementing runtime.View.
type StatusBadge struct {
	Label  runtime.In[string]
	Online runtime.In[bool]
	Mods   runtime.Mods
}

var statusBadgeTView = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "StatusBadge"}

func (p StatusBadge) Mount(m *runtime.Assembler) {
	ui.MountComp(m, &statusBadgeTView, p.Mods, nil, p.Build)
}

func (p StatusBadge) Build(_ *runtime.Ctx) runtime.View {
	return ui.Panel(
		ui.HBox(
			ui.When(p.Online,
				ui.Label("ONLINE").TestID("online-tag"),
			).Else(
				ui.Label("OFFLINE").TestID("offline-tag"),
			),
			ui.Label().BindText(p.Label).TestID("badge-label"),
		).Gap(4),
	).Class(badgeStyle)
}

func TestPureGoDeclarativeOptionAComponentAndSingleRootMods(t *testing.T) {
	srt := signals.NewRuntime()
	onlineSig := srt.NewSignal(true)
	nameSig := srt.NewSignal("Colony-1")

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		StatusBadge{
			Label:  runtime.S[string](nameSig),
			Online: runtime.S[bool](onlineSig),
			Mods:   runtime.Mods{TestID: "badge-root"},
		},
	).Gap(8))
	defer app.Destroy()

	rootPanel := app.Host.MustFind("badge-root")
	if len(app.Host.Node(rootPanel).Classes) != 1 {
		t.Fatalf("expected badgeStyle applied to single root Panel")
	}
	if _, ok := app.Host.FindByTestID("online-tag"); !ok {
		t.Fatal("expected ONLINE branch mounted")
	}
	if got := app.Host.TextOf(app.Host.MustFind("badge-label")); got != "Colony-1" {
		t.Fatalf("expected Colony-1, got %q", got)
	}

	onlineSig.Set(false)
	nameSig.Set("Colony-2")
	app.Flush()

	if _, ok := app.Host.FindByTestID("online-tag"); ok {
		t.Fatal("expected ONLINE branch unmounted")
	}
	if _, ok := app.Host.FindByTestID("offline-tag"); !ok {
		t.Fatal("expected OFFLINE branch mounted")
	}
	if got := app.Host.TextOf(app.Host.MustFind("badge-label")); got != "Colony-2" {
		t.Fatalf("expected Colony-2, got %q", got)
	}
}

var prefixToken = runtime.NewToken[string]("ui.CounterPrefix")

// FunctionalCounter demonstrates a Pure-Go SolidJS-style setup-once functional component
// built with ui.Comp (zero companion state struct, lexical DI + Signal constructor).
func FunctionalCounter(idPrefix string, initial int, setupCount *int) ui.CompView {
	return ui.Comp("FunctionalCounter", func(c *runtime.Ctx) runtime.View {
		*setupCount++
		prefix := prefixToken.Inject(c)
		count := runtime.Signal(c, initial)
		var btnRef runtime.Ref[runtime.ControlHandle]
		c.OnMount(func() {
			// Verify static Ref is already bound when OnMount fires in ui.Comp.
			_ = btnRef.Must()
		})

		return ui.HBox(
			ui.Label().TestID(idPrefix+"-lbl").BindText(runtime.Fn(func() string {
				return fmt.Sprintf("%s:%d", prefix, count.Get())
			})),
			ui.Button("+").Ref(&btnRef).TestID(idPrefix+"-btn").OnClick(func() {
				count.Set(count.Get() + 1)
			}),
		)
	})
}

func TestFunctionalCompSetupOnceIsolationAndClosedDIWindow(t *testing.T) {
	setupRuns := 0
	app := gxtest.Mount(
		runtime.ProvideScope(
			[]runtime.Binding{prefixToken.Bind("Clicks")},
			ui.VBox(
				FunctionalCounter("c1", 10, &setupRuns).Class(badgeStyle).TestID("c1-root"),
				FunctionalCounter("c2", 50, &setupRuns).TestID("c2-root"),
			),
		),
	)
	defer app.Destroy()

	if setupRuns != 2 {
		t.Fatalf("expected setup to run once per instance (2 total), got %d", setupRuns)
	}
	if len(app.Host.Node(app.Host.MustFind("c1-root")).Classes) != 1 {
		t.Fatal("expected external Class forwarded to single-root ui.Comp")
	}

	// Click c1 three times: setup MUST NOT re-run, and c2 MUST stay untouched at 50!
	for range 3 {
		app.Host.Click(app.Host.MustFind("c1-btn"))
	}
	app.Flush()
	if setupRuns != 2 {
		t.Fatalf("expected 0 setup re-runs across signal updates, got %d", setupRuns)
	}
	if got1 := app.Host.TextOf(app.Host.MustFind("c1-lbl")); got1 != "Clicks:13" {
		t.Fatalf("expected c1=Clicks:13, got %q", got1)
	}
	if got2 := app.Host.TextOf(app.Host.MustFind("c2-lbl")); got2 != "Clicks:50" {
		t.Fatalf("expected c2 isolated at Clicks:50, got %q", got2)
	}
}

func TestPhase1UnifiedGenericElemControlFlowAndModels(t *testing.T) {
	srt := signals.NewRuntime()
	nameSig := srt.NewSignal("Alpha")
	upperComp := srt.NewComputed(func() string { return "C:" + nameSig.Get() })
	activeSig := srt.NewSignal(true)
	modeSig := srt.NewSignal(1)
	hpSig := srt.NewSignal(75.0)
	draftSig := srt.NewSignal("initial")
	hideCompSig := srt.NewSignal(false)
	itemsSig := srt.NewSignal([]string{"r1", "r2"}, signals.SignalOptions[[]string]{Equal: runtime.AlwaysUpdate[[]string]})

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.Text(nameSig).TestID("txt-sig"),
		ui.Label().Text(upperComp).TestID("txt-comp"),
		ui.Label().Text(func() string { return fmt.Sprintf("HP=%.0f", hpSig.Get()) }).TestID("txt-fn"),
		ui.Button("Act").Disabled(func() bool { return !activeSig.Get() }).ClassWhen(badgeStyle, activeSig).TestID("act-btn"),
		ui.ProgressBar().Range(0, float32(200), 5).Value(hpSig).TestID("hp-bar"),
		ui.LineEdit().ModelText(draftSig).TestID("draft-input"),
		ui.When(func() bool { return modeSig.Get() == 1 },
			ui.Label("Mode-1").TestID("m1"),
		).ElseIf(func() bool { return modeSig.Get() == 2 },
			ui.Label("Mode-2").TestID("m2"),
		).Else(
			ui.Label("Mode-Other").TestID("m0"),
		),
		ui.For(itemsSig, func(s string) string { return s }, func(rc *runtime.RowCtx[string, string]) runtime.View {
			return ui.Text(rc.Item).TestID("row-" + rc.Key())
		}),
		ui.Comp("HideableCard", func(_ *runtime.Ctx) runtime.View {
			return ui.Label("Card").TestID("comp-card")
		}).Hidden(hideCompSig).Tooltip(nameSig),
	).Gap(6))
	defer app.Destroy()

	if got := app.Host.TextOf(app.Host.MustFind("txt-sig")); got != "Alpha" {
		t.Fatalf("expected Alpha, got %q", got)
	}
	if got := app.Host.TextOf(app.Host.MustFind("txt-comp")); got != "C:Alpha" {
		t.Fatalf("expected C:Alpha, got %q", got)
	}
	if got := app.Host.TextOf(app.Host.MustFind("txt-fn")); got != "HP=75" {
		t.Fatalf("expected HP=75, got %q", got)
	}
	if len(app.Host.Node(app.Host.MustFind("act-btn")).Classes) != 1 {
		t.Fatal("expected ClassWhen active initially")
	}
	if _, ok := app.Host.FindByTestID("m1"); !ok {
		t.Fatal("expected Mode-1 branch mounted")
	}
	if _, ok := app.Host.FindByTestID("row-r2"); !ok {
		t.Fatal("expected For row-r2 mounted")
	}

	// Mutate reactive sources and two-way ModelText directly via signal & simulated input.
	nameSig.Set("Beta")
	activeSig.Set(false)
	hpSig.Set(120)
	modeSig.Set(2)
	itemsSig.Set([]string{"r2", "r3"})
	hideCompSig.Set(true)
	app.Flush()

	if got := app.Host.TextOf(app.Host.MustFind("txt-sig")); got != "Beta" {
		t.Fatalf("expected Beta, got %q", got)
	}
	if got := app.Host.TextOf(app.Host.MustFind("txt-fn")); got != "HP=120" {
		t.Fatalf("expected HP=120, got %q", got)
	}
	if len(app.Host.Node(app.Host.MustFind("act-btn")).Classes) != 0 {
		t.Fatal("expected ClassWhen removed when activeSig=false")
	}
	if _, ok := app.Host.FindByTestID("m2"); !ok {
		t.Fatal("expected ElseIf Mode-2 branch mounted")
	}
	if _, ok := app.Host.FindByTestID("row-r1"); ok {
		t.Fatal("expected row-r1 unmounted")
	}
	if _, ok := app.Host.FindByTestID("row-r3"); !ok {
		t.Fatal("expected row-r3 mounted")
	}
	if app.Host.Node(app.Host.MustFind("comp-card")).Visible {
		t.Fatal("expected CompView.Hidden(hideCompSig) to hide comp-card")
	}

	app.Host.TypeText(app.Host.MustFind("draft-input"), "typed-value")
	app.Flush()
	if draftSig.Get() != "typed-value" {
		t.Fatalf("expected two-way ModelText(draftSig) updated to 'typed-value', got %q", draftSig.Get())
	}
}
