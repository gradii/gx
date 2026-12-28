package gxtest

import (
	"fmt"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestShowRetainsBranchesSuspendsUpdatesAndRefreshesBeforeVisible(t *testing.T) {
	rt := signals.NewRuntime()
	selected := rt.NewSignal(0)
	text := rt.NewSignal("initial")
	setups, destroys, reads := 0, 0, 0
	branch := func(id string) runtime.View {
		return ui.Comp(id, func(c *runtime.Ctx) runtime.View {
			setups++
			c.OnDestroy(func() { destroys++ })
			return ui.Text(func() string { reads++; return text.Get() }).TestID(id)
		})
	}
	app := MountWithRuntime(rt, ui.VBox(
		ui.Label("before").TestID("before"),
		ui.Show(func() bool { return selected.Get() == 1 }, branch("one")).
			ElseIf(func() bool { return selected.Get() == 2 }, branch("two")).Else(branch("fallback")),
		ui.Label("after").TestID("after"),
	))
	ids := []runtime.NodeID{app.Host.MustFind("one"), app.Host.MustFind("two"), app.Host.MustFind("fallback")}
	if setups != 3 || reads != 1 || app.Host.Node(ids[0]).Visible || app.Host.Node(ids[1]).Visible {
		t.Fatalf("initial show state: setups=%d reads=%d", setups, reads)
	}
	created, freed := app.Host.CreateCount, app.Host.FreeCount
	if created != 6 {
		t.Fatalf("show added native wrappers: created=%d, want the six declared widgets", created)
	}
	app.Host.OnSetVisible = func(id runtime.NodeID, visible bool) {
		if visible && (id == ids[0] || id == ids[1] || id == ids[2]) && app.Host.TextOf(id) != text.Get() {
			t.Errorf("show exposed stale value %q", app.Host.TextOf(id))
		}
	}
	for _, next := range []int{1, 2, 0, 1, 0, 2} {
		text.Set(fmt.Sprintf("value-%d", next))
		selected.Set(next)
		app.Flush()
		for i, id := range ids {
			wantVisible := (next == 1 && i == 0) || (next == 2 && i == 1) || (next == 0 && i == 2)
			if app.Host.Node(id).Visible != wantVisible {
				t.Fatalf("branch %d visibility for selection %d", i, next)
			}
		}
	}
	if setups != 3 || destroys != 0 || app.Host.CreateCount != created || app.Host.FreeCount != freed {
		t.Fatal("show recreated or destroyed branch instances")
	}
	if allocs := testing.AllocsPerRun(100, func() { selected.Set(1); app.Flush(); selected.Set(2); app.Flush() }); allocs != 0 {
		t.Fatalf("show switching allocated %.1f objects", allocs)
	}
	app.Destroy()
	if destroys != 3 || app.Host.LiveNodes() != 0 {
		t.Fatal("show leaked branch scopes or nodes")
	}
}

func TestShowNoMatchNestedHidingAndPortalOwnership(t *testing.T) {
	rt := signals.NewRuntime()
	outer, inner := rt.NewSignal(false), rt.NewSignal(true)
	text := rt.NewSignal("old")
	reads := 0
	app := MountWithRuntime(rt, ui.Show(outer,
		ui.Show(inner, ui.Text(func() string { reads++; return text.Get() }).TestID("nested")),
		ui.Portal("popover", ui.Text(func() string { reads++; return text.Get() }).TestID("portal")),
	))
	nested, portal := app.Host.MustFind("nested"), app.Host.MustFind("portal")
	if reads != 0 || app.Host.Node(nested).Visible || app.Host.Node(portal).Visible {
		t.Fatal("born-hidden show evaluated or exposed children")
	}
	for i := 0; i < 10; i++ {
		text.Set(fmt.Sprint(i))
		app.Flush()
	}
	if reads != 0 {
		t.Fatal("hidden show ran child watches")
	}
	outer.Set(true)
	app.Flush()
	if reads != 2 || app.Host.TextOf(nested) != "9" || app.Host.TextOf(portal) != "9" {
		t.Fatal("show failed to refresh nested and portaled children")
	}
	outer.Set(false)
	inner.Set(false)
	text.Set("new")
	app.Flush()
	outer.Set(true)
	app.Flush()
	if app.Host.Node(nested).Visible || !app.Host.Node(portal).Visible || app.Host.TextOf(portal) != "new" {
		t.Fatal("nested hidden state or portal suspension lost")
	}
	app.Destroy()
	if app.Host.LiveNodes() != 0 {
		t.Fatal("show leaked portal nodes")
	}
}

func TestShowInsideRepeaterPreservesTrackingAndSiblingOrder(t *testing.T) {
	rt := signals.NewRuntime()
	items := rt.NewSignal([]int{1, 2, 3}, signals.SignalOptions[[]int]{Equal: runtime.AlwaysUpdate[[]int]})
	visible := rt.NewSignal(true)
	app := MountWithRuntime(rt, ui.VBox(
		ui.For(items, func(i int) int { return i }, func(row *runtime.RowCtx[int, int]) runtime.View {
			id := fmt.Sprint(row.Item())
			return ui.Show(visible, ui.Label(id).TestID(id))
		}),
	).TestID("list"))
	list := app.Host.MustFind("list")
	ids := []runtime.NodeID{app.Host.MustFind("1"), app.Host.MustFind("2"), app.Host.MustFind("3")}
	visible.Set(false)
	items.Set([]int{3, 1, 2})
	app.Flush()
	visible.Set(true)
	app.Flush()
	kids := app.Host.ChildrenOf(list)
	if len(kids) != 3 || kids[0] != ids[2] || kids[1] != ids[0] || kids[2] != ids[1] {
		t.Fatalf("show changed repeater identity/order: %v", kids)
	}
	app.Destroy()
}

func TestShowConditionRejectsTrackedWrites(t *testing.T) {
	rt := signals.NewRuntime()
	victim := rt.NewSignal(0)
	defer func() {
		if recover() == nil {
			t.Fatal("show condition allowed tracked signal write")
		}
	}()
	_ = MountWithRuntime(rt, ui.Show(func() bool {
		victim.Set(1) //gx:ignore GX1002 -- intentional read-only condition panic test
		return true
	}, ui.Label("bad")))
}

func TestShowDoesNotStartStructuralTransitions(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(true)
	app := MountWithRuntime(rt, runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountShow([]runtime.CondClause{{Cond: runtime.S[bool](on), Transition: anim.Fade(100), Render: ui.Label("kept").TestID("kept")}}, nil)
	}))
	on.Set(false)
	app.Flush()
	if app.Animating() {
		t.Fatal("show started structural leave hold")
	}
	app.Destroy()
}
