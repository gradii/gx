package ui_test

import (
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

func (p StatusBadge) Mount(m *runtime.Assembler) {
	ui.MountComp(m, "StatusBadge", p.Mods, nil, p.Build)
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
