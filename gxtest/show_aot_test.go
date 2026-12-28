package gxtest

import (
	"testing"

	"github.com/gradii/gx/gxtest/internal/showprobe"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

func TestShowAOTRetainsLabelsAndLexicalLetUpdates(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(false)
	value := rt.NewSignal("initial")
	app := MountWithRuntime(rt, showprobe.Probe{}.WithVisible(on).WithValue(value))
	id := app.Host.MustFind("show-value")
	created := app.Host.CreateCount
	value.Set("latest")
	app.Flush()
	on.Set(true)
	app.Flush()
	if app.Host.MustFind("show-value") != id || app.Host.TextOf(id) != "latest" || !app.Host.Node(id).Visible {
		t.Fatal("AOT show recreated or failed to refresh its lexical let")
	}
	on.Set(false)
	app.Flush()
	on.Set(true)
	app.Flush()
	if app.Host.CreateCount != created {
		t.Fatal("AOT show recreated labels on toggle")
	}
	app.Destroy()
}

func TestShowAOTRepeaterCapturesRemainTracked(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(true)
	values := rt.NewSignal([]int{1, 2}, signals.SignalOptions[[]int]{Equal: runtime.AlwaysUpdate[[]int]})
	app := MountWithRuntime(rt, showprobe.Rows{}.WithVisible(on).WithValues(values))
	list := app.Host.MustFind("rows")
	ids := app.Host.ChildrenOf(list)
	if len(ids) != 2 {
		t.Fatalf("expected two AOT rows, got %v", ids)
	}
	one, two := ids[0], ids[1]
	on.Set(false)
	app.Flush()
	values.Set([]int{2, 1})
	app.Flush()
	on.Set(true)
	app.Flush()
	if app.Host.ChildrenOf(list)[0] != two || app.Host.ChildrenOf(list)[1] != one || app.Host.TextOf(one) != "1:1" || app.Host.TextOf(two) != "0:2" {
		t.Fatal("AOT show lost tracked row captures")
	}
	app.Destroy()
}

func TestShowAOTPreservesChildHiddenAttributes(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(true)
	hideLeaf := rt.NewSignal(true)
	hideBox := rt.NewSignal(true)
	text := rt.NewSignal("v1")
	app := MountWithRuntime(rt, showprobe.HiddenChild{}.
		WithOpen(open).
		WithHideLeaf(hideLeaf).
		WithHideBox(hideBox).
		WithLabelText(text))
	defer app.Destroy()

	staticHidden := app.Host.MustFind("aot-static-hidden")
	dynHidden := app.Host.MustFind("aot-dyn-hidden")
	boxHidden := app.Host.MustFind("aot-box-hidden")
	boxLabel := app.Host.MustFind("aot-box-label")
	shown := app.Host.MustFind("aot-shown")

	if app.Host.Node(staticHidden).Visible || app.Host.Node(dynHidden).Visible || app.Host.Node(boxHidden).Visible || !app.Host.Node(shown).Visible {
		t.Fatalf("initial AOT @show clobbered child hidden: static=%v dyn=%v box=%v shown=%v",
			app.Host.Node(staticHidden).Visible, app.Host.Node(dynHidden).Visible, app.Host.Node(boxHidden).Visible, app.Host.Node(shown).Visible)
	}

	open.Set(false)
	app.Flush()
	open.Set(true)
	app.Flush()
	if app.Host.Node(staticHidden).Visible || app.Host.Node(dynHidden).Visible || app.Host.Node(boxHidden).Visible || !app.Host.Node(shown).Visible {
		t.Fatalf("toggled AOT @show clobbered child hidden: static=%v dyn=%v box=%v shown=%v",
			app.Host.Node(staticHidden).Visible, app.Host.Node(dynHidden).Visible, app.Host.Node(boxHidden).Visible, app.Host.Node(shown).Visible)
	}

	hideLeaf.Set(false)
	hideBox.Set(false)
	text.Set("v2")
	app.Flush()
	if app.Host.Node(staticHidden).Visible || !app.Host.Node(dynHidden).Visible || !app.Host.Node(boxHidden).Visible ||
		app.Host.TextOf(dynHidden) != "v2" || app.Host.TextOf(boxLabel) != "v2" {
		t.Fatalf("unhiding AOT @show children failed: static=%v dyn=%v box=%v leafText=%q boxText=%q",
			app.Host.Node(staticHidden).Visible, app.Host.Node(dynHidden).Visible, app.Host.Node(boxHidden).Visible,
			app.Host.TextOf(dynHidden), app.Host.TextOf(boxLabel))
	}
}

func TestShowAOTOnlyHiddenLeafAndChainedOuterLet(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(true)
	hide := rt.NewSignal(true)
	app := MountWithRuntime(rt, showprobe.OnlyHiddenLeaf{}.WithOpen(open).WithHide(hide))
	onlyID := app.Host.MustFind("aot-only-hidden")
	if app.Host.Node(onlyID).Visible {
		t.Fatal("single-leaf dynamic hidden in AOT @show started visible")
	}
	open.Set(false)
	app.Flush()
	open.Set(true)
	app.Flush()
	if app.Host.Node(onlyID).Visible {
		t.Fatal("single-leaf dynamic hidden became visible on @show toggle")
	}
	hide.Set(false)
	app.Flush()
	if !app.Host.Node(onlyID).Visible {
		t.Fatal("single-leaf dynamic hidden did not unhide when Hide=false")
	}
	app.Destroy()

	tab := rt.NewSignal(0)
	prefix := rt.NewSignal("a")
	chainApp := MountWithRuntime(rt, showprobe.ChainedShow{}.WithTab(tab).WithPrefix(prefix))
	defer chainApp.Destroy()
	c1 := chainApp.Host.MustFind("aot-chain-1")
	c2 := chainApp.Host.MustFind("aot-chain-2")
	ce := chainApp.Host.MustFind("aot-chain-else")
	if chainApp.Host.Node(c1).Visible || chainApp.Host.Node(c2).Visible || !chainApp.Host.Node(ce).Visible || chainApp.Host.TextOf(ce) != "a:else" {
		t.Fatal("unexpected initial ChainedShow state")
	}
	prefix.Set("b")
	tab.Set(2)
	chainApp.Flush()
	if chainApp.Host.Node(c1).Visible || !chainApp.Host.Node(c2).Visible || chainApp.Host.Node(ce).Visible || chainApp.Host.TextOf(c2) != "b:two" {
		t.Fatalf("ChainedShow @else if did not refresh outer @let: vis=%v text=%q", chainApp.Host.Node(c2).Visible, chainApp.Host.TextOf(c2))
	}
	tab.Set(1)
	chainApp.Flush()
	if !chainApp.Host.Node(c1).Visible || chainApp.Host.TextOf(c1) != "b:one" {
		t.Fatalf("ChainedShow first branch did not refresh outer @let: vis=%v text=%q", chainApp.Host.Node(c1).Visible, chainApp.Host.TextOf(c1))
	}

	pOpen := rt.NewSignal(true)
	pHide := rt.NewSignal(true)
	pApp := MountWithRuntime(rt, showprobe.PortalHiddenLeaf{}.WithOpen(pOpen).WithHide(pHide))
	defer pApp.Destroy()
	pID := pApp.Host.MustFind("aot-portal-hidden")
	if pApp.Host.Node(pID).Visible {
		t.Fatal("portal leaf with hidden=true started visible")
	}
	pOpen.Set(false)
	pApp.Flush()
	pOpen.Set(true)
	pApp.Flush()
	if pApp.Host.Node(pID).Visible {
		t.Fatal("portal leaf with hidden=true became visible after @show hide/show toggle")
	}
	pHide.Set(false)
	pApp.Flush()
	if !pApp.Host.Node(pID).Visible {
		t.Fatal("portal leaf did not become visible when Hide=false")
	}

	// NodePortal BorrowNode / ReborrowTo / Restore must forward dynamic hidden updates on pinned homeSlot.
	bHide := rt.NewSignal(false)
	bApp := MountWithRuntime(rt, showprobe.OnlyHiddenLeaf{}.WithOpen(true).WithHide(bHide))
	defer bApp.Destroy()
	bID := bApp.Host.MustFind("aot-only-hidden")
	if !bApp.Host.Node(bID).Visible {
		t.Fatal("borrowed leaf expected initially visible")
	}
	outletA := bApp.Host.CreateNode(runtime.WidgetDesc{Name: "OutletA"})
	bApp.Host.AddChild(bApp.Host.RootID(), outletA, runtime.SubSlotDefault, -1)
	outletB := bApp.Host.CreateNode(runtime.WidgetDesc{Name: "OutletB"})
	bApp.Host.AddChild(bApp.Host.RootID(), outletB, runtime.SubSlotDefault, -1)

	anchorA := bApp.Root.Tree().NewHostPortalAnchor(outletA, runtime.SubSlotDefault)
	anchorB := bApp.Root.Tree().NewHostPortalAnchor(outletB, runtime.SubSlotDefault)
	borrowed, err := anchorA.BorrowNode(bID)
	if err != nil {
		t.Fatalf("BorrowNode failed: %v", err)
	}
	bHide.Set(true)
	bApp.Flush()
	if bApp.Host.Node(bID).Visible {
		t.Fatal("dynamic hidden=true did not hide node while borrowed via NodePortal")
	}
	if err := borrowed.ReborrowTo(anchorB); err != nil {
		t.Fatalf("ReborrowTo failed: %v", err)
	}
	if bApp.Host.Node(bID).Visible {
		t.Fatal("reborrowed node unexpectedly became visible")
	}
	bHide.Set(false)
	bApp.Flush()
	if !bApp.Host.Node(bID).Visible {
		t.Fatal("dynamic hidden=false did not unhide node after ReborrowTo")
	}
	bHide.Set(true)
	bApp.Flush()
	borrowed.Restore()
	if bApp.Host.Node(bID).Visible {
		t.Fatal("restored node did not retain hidden=true set while borrowed")
	}
}
