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
