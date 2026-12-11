package gxtest

import (
	"strings"
	"testing"

	"github.com/gradii/gx/gxtest/internal/portalprobe"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

func collectTextsUnder(h *Host, root runtime.NodeID) string {
	var parts []string
	var walk func(id runtime.NodeID)
	walk = func(id runtime.NodeID) {
		n := h.Node(id)
		if n == nil {
			return
		}
		if txt := strings.TrimSpace(n.Text()); txt != "" {
			parts = append(parts, txt)
		}
		for _, ch := range h.ChildrenOf(id) {
			walk(ch)
		}
	}
	walk(root)
	return strings.Join(parts, " | ")
}

func TestGXPortalTemplateAndPortalOutletEndToEnd(t *testing.T) {
	srt := signals.NewRuntime()
	titleSig := srt.NewSignal("Kitchen")
	fruitSig := srt.NewSignal("Banana")
	rowsSig := srt.NewSignal([]portalprobe.RowItem{
		{ID: "r1", Name: "Espresso"},
		{ID: "r2", Name: "Matcha"},
	}, signals.SignalOptions[[]portalprobe.RowItem]{
		Equal: runtime.AlwaysUpdate[[]portalprobe.RowItem],
	})

	extCls := style.NewClass("ext-workbench")
	hook := &portalprobe.WorkbenchHandle{}

	wb := (portalprobe.PortalWorkbench{
		Title: runtime.S(titleSig),
		Fruit: runtime.S(fruitSig),
		Rows:  runtime.S(rowsSig),
	}).WithMods(runtime.Mods{
		Classes: []*style.Class{extCls},
	})
	wb.Hook = hook

	app := MountWithRuntime(srt, wb)

	// 0. Top-level <PortalTemplate>s emit 0 physical inline nodes AND preserve single-root Mods on <VBox>!
	rootID := app.Host.MustFind("workbench-root")
	hasExtCls := false
	for _, c := range app.Host.Node(rootID).Classes {
		if c == extCls {
			hasExtCls = true
		}
	}
	if !hasExtCls {
		t.Fatalf("expected external Mods class applied to single-root <VBox> despite top-level <PortalTemplate>s")
	}

	mainOutBoxID := app.Host.MustFind("main-outlet-box")
	altOutBoxID := app.Host.MustFind("alt-outlet-box")
	badgeHomeID := app.Host.MustFind("badge-home")

	if hook.Comp.CakePortal == nil || hook.Comp.SnackPortal == nil || hook.Comp.MainOutlet == nil {
		t.Fatal("expected CakePortal, SnackPortal, and MainOutlet bound during .gx Mount")
	}
	altOut := hook.Comp.AltOutletRef.Must()

	// 1. Switch <PortalOutlet portal={u.Selected.Get()} @Attached={...} /> to <PortalTemplate ref={&u.CakePortal}>:
	hook.Selected.Set(hook.Comp.CakePortal)
	app.Flush()

	if got := collectTextsUnder(app.Host, mainOutBoxID); got != "[Kitchen] Banana Cake" {
		t.Fatalf("expected '[Kitchen] Banana Cake', got %q", got)
	}
	if len(hook.AttachedRefs) != 1 {
		t.Fatalf("expected @Attached callback invoked once, got %d", len(hook.AttachedRefs))
	}
	// Outer @let titlePrefix and signal Fruit update live inside projected <PortalTemplate>:
	titleSig.Set("Bakery")
	fruitSig.Set("Mango")
	app.Flush()
	if got := collectTextsUnder(app.Host, mainOutBoxID); got != "[Bakery] Mango Cake" {
		t.Fatalf("expected live reactive update '[Bakery] Mango Cake', got %q", got)
	}

	// 2. Switch to <PortalTemplate[SnackCtx] ref={&u.SnackPortal} context={SnackCtx{Status: "fresh"}} let:data>:
	hook.Selected.Set(hook.Comp.SnackPortal)
	app.Flush()
	if got := collectTextsUnder(app.Host, mainOutBoxID); got != "Mango - fresh | Pizza:Cheese:OriginChoc" {
		t.Fatalf("expected default context 'fresh' and Origin DI 'OriginChoc', got %q", got)
	}
	// Programmatic AttachWithContext onto unbound <PortalOutlet ref={&u.AltOutletRef} /> (auto-detaches from MainOutlet!):
	hook.Selected.Set(nil)
	app.Flush()
	hook.Comp.SnackPortal.AttachWithContext(altOut, portalprobe.SnackCtx{Status: "crispy"})
	if got := collectTextsUnder(app.Host, altOutBoxID); got != "Mango - crispy | Pizza:Cheese:OriginChoc" {
		t.Fatalf("expected override context 'crispy' in altOut, got %q", got)
	}
	altOut.Detach()

	// 3. Switch to ComponentPortal[portalprobe.PizzaCard] with custom child Injector:
	spicyInj := runtime.NewInjector(app.Root.Injector(), portalprobe.SnackFlavorToken.Bind("SpicySriracha"))
	defer spicyInj.Destroy()
	toppingSig := srt.NewSignal("Pepperoni")
	compP := portal.NewComponentPortal(
		portalprobe.PizzaCard{Topping: runtime.S(toppingSig)},
		portal.WithInjector(spicyInj),
	)
	hook.Selected.Set(compP)
	app.Flush()
	if got := collectTextsUnder(app.Host, mainOutBoxID); got != "Pizza:Pepperoni:SpicySriracha" {
		t.Fatalf("expected ComponentPortal 'Pizza:Pepperoni:SpicySriracha', got %q", got)
	}
	toppingSig.Set("Mushroom")
	app.Flush()
	if got := collectTextsUnder(app.Host, mainOutBoxID); got != "Pizza:Mushroom:SpicySriracha" {
		t.Fatalf("expected reactive ComponentPortal update, got %q", got)
	}

	// 4. Switch to NodePortal(&u.BadgeRef): physically moves middle badge into MainOutlet, keeps @Click + signal live, and restores to exact middle index!
	badgeID := hook.Comp.BadgeRef.Must().NodeID()
	nodeP := portal.NewNodePortal(&hook.Comp.BadgeRef)
	hook.Selected.Set(nodeP)
	app.Flush()

	if got := collectTextsUnder(app.Host, mainOutBoxID); !strings.Contains(got, "Badge:1") {
		t.Fatalf("expected moved Badge:1 inside mainOutBox, got %q", got)
	}
	if len(app.Host.ChildrenOf(badgeHomeID)) != 2 {
		t.Fatalf("expected 2 siblings left in badgeHome while borrowed")
	}
	app.Host.Click(app.Host.MustFind("badge-inc-btn"))
	app.Flush()
	if got := collectTextsUnder(app.Host, mainOutBoxID); !strings.Contains(got, "Badge:2") {
		t.Fatalf("expected live @Click & signal update while NodePortal attached, got %q", got)
	}
	hook.Selected.Set(nil)
	app.Flush()
	restoredKids := app.Host.ChildrenOf(badgeHomeID)
	if len(restoredKids) != 3 ||
		restoredKids[0] != app.Host.MustFind("badge-left") ||
		restoredKids[1] != badgeID ||
		restoredKids[2] != app.Host.MustFind("badge-right") {
		t.Fatalf("expected badge restored strictly between Left and Right, got %v", restoredKids)
	}

	// 5. Per-row <PortalTemplate[SnackCtx] ref={u.bindRowPortal(row.ID)} let:data> inside @for:
	r2Portal := hook.RowPortals["r2"]
	if r2Portal == nil {
		t.Fatal("expected @for row portal r2 registered")
	}
	r2Portal.AttachWithContext(altOut, portalprobe.SnackCtx{Status: "iced"})
	if got := collectTextsUnder(app.Host, altOutBoxID); got != "Row:Matcha:iced" {
		t.Fatalf("expected 'Row:Matcha:iced' from @for <PortalTemplate>, got %q", got)
	}

	// Unmounting the whole app clears direct pointer & Ref targets and leaves 0 live nodes:
	app.Destroy()
	if hook.Comp.CakePortal != nil || hook.Comp.SnackPortal != nil || hook.Comp.MainOutlet != nil {
		t.Fatal("expected BindTemplateRef and BindOutletRef pointer targets cleared on unmount")
	}
	if _, ok := hook.Comp.AltOutletRef.Get(); ok {
		t.Fatal("expected AltOutletRef cleared on unmount")
	}
	if live := app.Host.LiveNodes(); live != 0 {
		t.Fatalf("expected 0 live nodes after Destroy(), got %d", live)
	}
}
