package gxtest

import (
	"fmt"
	"testing"

	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestShowFirstMatchShortCircuitsAndUnchangedMatchDoesNotTouchHost(t *testing.T) {
	rt := signals.NewRuntime()
	first, second := rt.NewSignal(true), rt.NewSignal(true)
	tick := rt.NewSignal(0)
	firstReads, secondReads := 0, 0
	app := MountWithRuntime(rt, ui.Show(func() bool { firstReads++; _ = tick.Get(); return first.Get() }, ui.Label("one").TestID("one")).
		ElseIf(func() bool { secondReads++; return second.Get() }, ui.Label("two").TestID("two")).
		Else(ui.Label("fallback").TestID("fallback")))
	defer app.Destroy()
	one, two, fallback := app.Host.MustFind("one"), app.Host.MustFind("two"), app.Host.MustFind("fallback")
	if firstReads != 1 || secondReads != 0 || !app.Host.Node(one).Visible || app.Host.Node(two).Visible || app.Host.Node(fallback).Visible {
		t.Fatal("show did not choose only the first matching branch")
	}
	second.Set(false)
	app.Flush()
	if firstReads != 1 || secondReads != 0 {
		t.Fatal("show subscribed to a short-circuited condition")
	}
	visibilityWrites := 0
	app.Host.OnSetVisible = func(runtime.NodeID, bool) { visibilityWrites++ }
	writes, creates, frees := app.Host.PropWriteCount, app.Host.CreateCount, app.Host.FreeCount
	for i := 1; i <= 10; i++ {
		tick.Set(i)
		app.Flush()
	}
	if visibilityWrites != 0 || app.Host.PropWriteCount != writes || app.Host.CreateCount != creates || app.Host.FreeCount != frees {
		t.Fatal("unchanged show match caused host work")
	}
	first.Set(false)
	app.Flush()
	if !app.Host.Node(fallback).Visible || app.Host.Node(one).Visible {
		t.Fatal("show did not enter fallback")
	}
	second.Set(true)
	app.Flush()
	if !app.Host.Node(two).Visible || app.Host.Node(fallback).Visible {
		t.Fatal("show failed to track the newly reachable condition")
	}
	first.Set(true)
	app.Flush()
	beforeFirst, beforeSecond := firstReads, secondReads
	second.Set(false)
	app.Flush()
	if firstReads != beforeFirst || secondReads != beforeSecond {
		t.Fatal("show kept a stale condition subscription")
	}
}

func TestShowIndependentTreesDoNotShareRetainedState(t *testing.T) {
	for i := 0; i < 8; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			rt := signals.NewRuntime()
			on := rt.NewSignal(true)
			value := rt.NewSignal(i)
			app := MountWithRuntime(rt, ui.Show(on, ui.Text(func() string { return fmt.Sprint(value.Get()) }).TestID("value")))
			defer app.Destroy()
			id := app.Host.MustFind("value")
			for step := 0; step < 20; step++ {
				on.Set(false)
				app.Flush()
				value.Set(i*100 + step)
				app.Flush()
				on.Set(true)
				app.Flush()
				if app.Host.MustFind("value") != id || app.Host.TextOf(id) != fmt.Sprint(i*100+step) {
					t.Fatal("parallel tree lost or shared its retained state")
				}
			}
		})
	}
}

func TestShowPreservesLocalDraftAndRefAcrossHiding(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(true)
	var ref runtime.Ref[runtime.ControlHandle]
	setups, mounts, shows, hides, destroys := 0, 0, 0, 0, 0
	mountedVisible := false
	app := MountWithRuntime(rt, ui.Show(on, ui.Comp("Draft", func(c *runtime.Ctx) runtime.View {
		setups++
		draft := runtime.Signal(c, "initial")
		c.OnMount(func() {
			mounts++
			h := ref.Must()
			mountedVisible = true
			h.Focus()
		})
		c.OnShow(func() { shows++ })
		c.OnHide(func() { hides++ })
		c.OnDestroy(func() { destroys++ })
		return ui.LineEdit().ModelText(draft).Ref(&ref).TestID("draft")
	})))
	id := app.Host.MustFind("draft")
	if !mountedVisible || !app.Host.HasFocus(id) || app.Host.TextOf(id) != "initial" {
		t.Fatalf("initially-active show OnMount ran while hidden or uninitialized: visible=%v focus=%v text=%q",
			mountedVisible, app.Host.HasFocus(id), app.Host.TextOf(id))
	}
	app.Host.TypeText(id, "unsaved local draft")
	app.Flush()
	app.Host.Focus(id)
	on.Set(false)
	app.Flush()
	if app.Host.HasFocus(id) || app.Host.Node(id).Visible {
		t.Fatal("hidden editor retained focus or visibility")
	}
	if handle, ok := ref.Get(); !ok || handle.NodeID() != id {
		t.Fatal("hide cleared the retained ref")
	}
	for i := 0; i < 3; i++ {
		on.Set(true)
		app.Flush()
		on.Set(false)
		app.Flush()
	}
	on.Set(true)
	app.Flush()
	if app.Host.MustFind("draft") != id || app.Host.TextOf(id) != "unsaved local draft" {
		t.Fatal("show recreated local editor state")
	}
	if setups != 1 || mounts != 1 || destroys != 0 || shows != 4 || hides != 4 {
		t.Fatalf("unexpected show lifecycle: setup=%d mount=%d show=%d hide=%d destroy=%d", setups, mounts, shows, hides, destroys)
	}
	app.Destroy()
	if destroys != 1 || app.Host.LiveNodes() != 0 {
		t.Fatal("show did not destroy the retained editor once")
	}
	if _, ok := ref.Get(); ok {
		t.Fatal("destroy left a stale ref")
	}
}

func TestShowAncestorUnmountDestroysHiddenPortalAndStopsSubscriptions(t *testing.T) {
	rt := signals.NewRuntime()
	parent, on := rt.NewSignal(true), rt.NewSignal(false)
	setups, destroys, conditionReads := 0, 0, 0
	app := MountWithRuntime(rt, ui.When(parent, ui.Show(func() bool { conditionReads++; return on.Get() },
		ui.Comp("PortalOwner", func(c *runtime.Ctx) runtime.View {
			setups++
			c.OnDestroy(func() { destroys++ })
			return ui.Portal("popover", ui.Label("popup").TestID("popup"))
		}))))
	old := app.Host.MustFind("popup")
	if app.Host.Node(old).Visible {
		t.Fatal("born-hidden portal was exposed")
	}
	parent.Set(false)
	app.Flush()
	if destroys != 1 || app.Host.LiveNodes() != 0 {
		t.Fatal("ancestor unmount leaked a hidden branch or portal")
	}
	reads := conditionReads
	on.Set(true)
	app.Flush()
	if conditionReads != reads {
		t.Fatal("destroyed show remained subscribed")
	}
	parent.Set(true)
	app.Flush()
	current := app.Host.MustFind("popup")
	if current == old || setups != 2 || !app.Host.Node(current).Visible {
		t.Fatal("ancestor remount did not create a fresh visible instance")
	}
	app.Destroy()
	app.Destroy()
	if destroys != 2 || app.Host.LiveNodes() != 0 {
		t.Fatal("show teardown was not complete and idempotent")
	}
}

func TestShowEmptyAndNilBranches(t *testing.T) {
	for _, tc := range []struct {
		name         string
		clauses      []runtime.CondClause
		fallback     runtime.View
		wantFallback bool
	}{
		{name: "empty"},
		{name: "fallback only", fallback: ui.Label("fallback").TestID("fallback"), wantFallback: true},
		{name: "nil matching view", clauses: []runtime.CondClause{{Cond: runtime.V(true)}}, fallback: ui.Label("fallback").TestID("fallback")},
		{name: "nil nonmatching view", clauses: []runtime.CondClause{{Cond: runtime.V(false)}}, fallback: ui.Label("fallback").TestID("fallback"), wantFallback: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) { m.MountShow(tc.clauses, tc.fallback) }))
			if tc.fallback != nil && app.Host.Node(app.Host.MustFind("fallback")).Visible != tc.wantFallback {
				t.Fatal("incorrect empty-branch match semantics")
			}
			app.Destroy()
			if app.Host.LiveNodes() != 0 {
				t.Fatal("empty show leaked nodes")
			}
		})
	}
}

func TestShowPreservesDirectChildHiddenFlagsOnMountAndToggle(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(true)
	hideLeaf := rt.NewSignal(true)
	hideBox := rt.NewSignal(true)
	boxText := rt.NewSignal("v1")
	boxReads := 0

	app := MountWithRuntime(rt, ui.Show(open,
		ui.Label("always-hidden").Hidden(true).TestID("static-leaf"),
		ui.Label("dyn-leaf").Hidden(hideLeaf).TestID("dyn-leaf"),
		ui.VBox(
			ui.Text(func() string { boxReads++; return boxText.Get() }).TestID("box-text"),
		).Hidden(hideBox).TestID("dyn-box"),
		ui.Label("visible").TestID("shown-leaf"),
	))
	defer app.Destroy()

	staticLeaf := app.Host.MustFind("static-leaf")
	dynLeaf := app.Host.MustFind("dyn-leaf")
	dynBox := app.Host.MustFind("dyn-box")
	shownLeaf := app.Host.MustFind("shown-leaf")

	if app.Host.Node(staticLeaf).Visible || app.Host.Node(dynLeaf).Visible || app.Host.Node(dynBox).Visible || !app.Host.Node(shownLeaf).Visible {
		t.Fatalf("initial @show clobbered child hidden: static=%v dynLeaf=%v dynBox=%v shown=%v",
			app.Host.Node(staticLeaf).Visible, app.Host.Node(dynLeaf).Visible, app.Host.Node(dynBox).Visible, app.Host.Node(shownLeaf).Visible)
	}
	if boxReads != 0 {
		t.Fatalf("hidden VBox inside @show ran child watch: reads=%d", boxReads)
	}

	// Hide and re-show the branch: hidden children must stay hidden.
	open.Set(false)
	app.Flush()
	open.Set(true)
	app.Flush()
	if app.Host.Node(staticLeaf).Visible || app.Host.Node(dynLeaf).Visible || app.Host.Node(dynBox).Visible || !app.Host.Node(shownLeaf).Visible {
		t.Fatalf("re-shown @show clobbered child hidden: static=%v dynLeaf=%v dynBox=%v shown=%v",
			app.Host.Node(staticLeaf).Visible, app.Host.Node(dynLeaf).Visible, app.Host.Node(dynBox).Visible, app.Host.Node(shownLeaf).Visible)
	}

	// Unhide dynamic children while branch is hidden, then show branch: they should become visible with fresh text.
	open.Set(false)
	app.Flush()
	hideLeaf.Set(false)
	hideBox.Set(false)
	boxText.Set("v2")
	app.Flush()
	if app.Host.Node(dynLeaf).Visible || app.Host.Node(dynBox).Visible || boxReads != 0 {
		t.Fatal("child became visible or ran watch while enclosing @show was hidden")
	}

	open.Set(true)
	app.Flush()
	if app.Host.Node(staticLeaf).Visible || !app.Host.Node(dynLeaf).Visible || !app.Host.Node(dynBox).Visible || !app.Host.Node(shownLeaf).Visible {
		t.Fatalf("unexpected visibility after unhiding children: static=%v dynLeaf=%v dynBox=%v shown=%v",
			app.Host.Node(staticLeaf).Visible, app.Host.Node(dynLeaf).Visible, app.Host.Node(dynBox).Visible, app.Host.Node(shownLeaf).Visible)
	}
	if got := app.Host.TextOf(app.Host.MustFind("box-text")); got != "v2" {
		t.Fatalf("expected refreshed box text v2, got %q", got)
	}
}

func TestShowRecoversActiveBranchAfterOnHidePanic(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(true)
	shouldPanic := true
	errCount := 0
	host := NewHost()
	root := runtime.MountRoot(rt, host, host.RootID(),
		ui.Show(on, ui.Comp("PanicHide", func(c *runtime.Ctx) runtime.View {
			c.OnHide(func() {
				if shouldPanic {
					shouldPanic = false
					panic("onHide boom")
				}
			})
			return ui.Label("panel").TestID("panel")
		})),
		runtime.WithErrorHandler(func(any, []byte) { errCount++ }),
	)
	defer root.Destroy()

	panel := host.MustFind("panel")
	on.Set(false)
	root.Flush()
	if errCount != 1 || host.Node(panel).Visible {
		t.Fatalf("expected OnHide panic caught and panel hidden, errCount=%d visible=%v", errCount, host.Node(panel).Visible)
	}

	on.Set(true)
	root.Flush()
	if !host.Node(panel).Visible {
		t.Fatal("show left branch stuck hidden after OnHide panic")
	}
}

func TestShowInitiallyFalseLifecycleAndOnShowFocus(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(false)
	text := rt.NewSignal("initial")
	var ref runtime.Ref[runtime.ControlHandle]
	mounts, shows, hides, destroys, reads := 0, 0, 0, 0, 0
	var showSawText string
	var showFocused bool
	var hideSawVisible bool

	app := MountWithRuntime(rt, ui.Show(on, ui.Comp("Modal", func(c *runtime.Ctx) runtime.View {
		c.OnMount(func() { mounts++ })
		c.OnShow(func() {
			shows++
			h := ref.Must()
			h.Focus()
			showFocused = h.HasFocus()
		})
		c.OnHide(func() {
			hides++
		})
		c.OnDestroy(func() { destroys++ })
		return ui.VBox(
			ui.LineEdit().Ref(&ref).TestID("input"),
			ui.Text(func() string { reads++; return text.Get() }).TestID("lbl"),
		).TestID("box")
	})))

	inputID := app.Host.MustFind("input")
	lblID := app.Host.MustFind("lbl")
	boxID := app.Host.MustFind("box")
	if mounts != 1 || shows != 0 || hides != 0 || reads != 0 || app.Host.Node(boxID).Visible {
		t.Fatalf("born-hidden lifecycle mismatch: mounts=%d shows=%d hides=%d reads=%d visible=%v",
			mounts, shows, hides, reads, app.Host.Node(boxID).Visible)
	}

	text.Set("fresh")
	app.Flush()
	if reads != 0 {
		t.Fatalf("hidden watch ran while false: reads=%d", reads)
	}

	on.Set(true)
	app.Flush()
	showSawText = app.Host.TextOf(lblID)
	if shows != 1 || hides != 0 || !showFocused || !app.Host.HasFocus(inputID) || showSawText != "fresh" {
		t.Fatalf("OnShow focus/refresh failed: shows=%d hides=%d focused=%v hostFocus=%v text=%q",
			shows, hides, showFocused, app.Host.HasFocus(inputID), showSawText)
	}

	on.Set(false)
	app.Flush()
	hideSawVisible = app.Host.Node(boxID).Visible
	if hides != 1 || hideSawVisible || app.Host.HasFocus(inputID) {
		t.Fatalf("OnHide state mismatch: hides=%d visible=%v focus=%v", hides, hideSawVisible, app.Host.HasFocus(inputID))
	}

	app.Destroy()
	if destroys != 1 || shows != 1 || hides != 1 || app.Host.LiveNodes() != 0 {
		t.Fatalf("destroy while hidden leaked or fired extra hooks: destroys=%d shows=%d hides=%d live=%d",
			destroys, shows, hides, app.Host.LiveNodes())
	}
}

func TestShowAfterRenderHooksSuspendWhileHiddenAndFlushOnShow(t *testing.T) {
	rt := signals.NewRuntime()
	on := rt.NewSignal(false)
	val := rt.NewSignal(1)
	nextRuns, everyRuns, effectRuns, lastEffectVal := 0, 0, 0, 0

	app := MountWithRuntime(rt, ui.Show(on, ui.Comp("AR", func(c *runtime.Ctx) runtime.View {
		c.AfterNextRender(runtime.AfterRenderSpec{Read: func() { nextRuns++ }})
		c.AfterEveryRender(runtime.AfterRenderSpec{Read: func() { everyRuns++ }})
		c.AfterRenderEffect(runtime.AfterRenderSpec{Read: func() {
			effectRuns++
			lastEffectVal = val.Get()
		}})
		return ui.Text(func() string { return fmt.Sprint(val.Get()) }).TestID("ar-lbl")
	})))
	defer app.Destroy()

	if nextRuns != 0 || everyRuns != 0 || effectRuns != 0 {
		t.Fatalf("born-hidden AfterRender hooks ran: next=%d every=%d effect=%d", nextRuns, everyRuns, effectRuns)
	}

	val.Set(2)
	app.Flush()
	if nextRuns != 0 || everyRuns != 0 || effectRuns != 0 {
		t.Fatalf("hidden AfterRender hooks ran on signal change: next=%d every=%d effect=%d", nextRuns, everyRuns, effectRuns)
	}

	on.Set(true)
	app.Flush()
	if nextRuns != 1 || everyRuns != 1 || effectRuns != 1 || lastEffectVal != 2 {
		t.Fatalf("first show AfterRender mismatch: next=%d every=%d effect=%d val=%d", nextRuns, everyRuns, effectRuns, lastEffectVal)
	}

	on.Set(false)
	app.Flush()
	val.Set(3)
	app.Flush()
	if effectRuns != 1 {
		t.Fatalf("hidden AfterRenderEffect ran while hidden: effectRuns=%d", effectRuns)
	}

	on.Set(true)
	app.Flush()
	if nextRuns != 1 || everyRuns < 2 || effectRuns != 2 || lastEffectVal != 3 {
		t.Fatalf("second show AfterRender mismatch: next=%d every=%d effect=%d val=%d", nextRuns, everyRuns, effectRuns, lastEffectVal)
	}
}

func TestShowSuspendsNestedStructuralDirectivesAndReconcilesOnShow(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(false)
	whenOn := rt.NewSignal(true)
	items := rt.NewSignal([]int{1, 2}, signals.SignalOptions[[]int]{Equal: runtime.AlwaysUpdate[[]int]})
	mode := rt.NewSignal("a")
	key := rt.NewSignal(10)

	app := MountWithRuntime(rt, ui.Show(open,
		ui.VBox(
			ui.When(whenOn, ui.Label("when-yes").TestID("when-yes")).Else(ui.Label("when-no").TestID("when-no")),
			ui.VBox(
				ui.For(items, func(v int) int { return v }, func(r *runtime.RowCtx[int, int]) runtime.View {
					return ui.Label(fmt.Sprint(r.Item())).TestID(fmt.Sprintf("row-%d", r.Item()))
				}),
			).TestID("for-list"),
			ui.Switch(runtime.S[string](mode), map[string]runtime.View{
				"a": ui.Label("sw-a").TestID("sw-a"),
				"b": ui.Label("sw-b").TestID("sw-b"),
			}),
			ui.Keyed(runtime.S[int](key), func(k int) runtime.View {
				return ui.Label(fmt.Sprint(k)).TestID("key-lbl")
			}),
		).TestID("inner-root"),
	))
	defer app.Destroy()

	creates0, frees0 := app.Host.CreateCount, app.Host.FreeCount
	whenOn.Set(false)
	items.Set([]int{3, 4, 5})
	mode.Set("b")
	key.Set(20)
	app.Flush()
	if app.Host.CreateCount != creates0 || app.Host.FreeCount != frees0 {
		t.Fatalf("nested directives reconciled while @show hidden: creates %d->%d frees %d->%d",
			creates0, app.Host.CreateCount, frees0, app.Host.FreeCount)
	}

	open.Set(true)
	app.Flush()
	if _, ok := app.Host.FindByTestID("when-no"); !ok {
		t.Fatal("nested When did not reconcile on show")
	}
	if _, ok := app.Host.FindByTestID("sw-b"); !ok {
		t.Fatal("nested Switch did not reconcile on show")
	}
	if got := app.Host.TextOf(app.Host.MustFind("key-lbl")); got != "20" {
		t.Fatalf("nested Keyed did not reconcile on show: got %q", got)
	}
	if kids := app.Host.ChildrenOf(app.Host.MustFind("for-list")); len(kids) != 3 {
		t.Fatalf("nested For did not reconcile on show: got %d kids", len(kids))
	}
}

func TestShowDeepNestingInsideContainerAndPortal(t *testing.T) {
	rt := signals.NewRuntime()
	outer, mid, inner := rt.NewSignal(false), rt.NewSignal(true), rt.NewSignal(true)
	text := rt.NewSignal("t0")
	reads := 0

	app := MountWithRuntime(rt, ui.Show(outer,
		ui.VBox(
			ui.Show(mid,
				ui.VBox(
					ui.Show(inner,
						ui.Text(func() string { reads++; return text.Get() }).TestID("deep-lbl"),
						ui.Portal("popover", ui.Text(func() string { reads++; return text.Get() }).TestID("deep-portal")),
					),
				).TestID("mid-box"),
			),
		).TestID("outer-box"),
	))
	defer app.Destroy()

	deepLbl := app.Host.MustFind("deep-lbl")
	deepPortal := app.Host.MustFind("deep-portal")
	if reads != 0 || app.Host.Node(deepPortal).Visible {
		t.Fatalf("deep hidden show ran or exposed portal: reads=%d portalVis=%v", reads, app.Host.Node(deepPortal).Visible)
	}

	text.Set("t1")
	app.Flush()
	if reads != 0 {
		t.Fatalf("deep hidden show ran on text update: reads=%d", reads)
	}

	outer.Set(true)
	app.Flush()
	if reads != 2 || !app.Host.Node(deepLbl).Visible || !app.Host.Node(deepPortal).Visible ||
		app.Host.TextOf(deepLbl) != "t1" || app.Host.TextOf(deepPortal) != "t1" {
		t.Fatalf("deep show failed to reveal/refresh: reads=%d lbl=%q portal=%q",
			reads, app.Host.TextOf(deepLbl), app.Host.TextOf(deepPortal))
	}

	// Hide mid, mutate inner & text, re-show mid: inner false must stay hidden.
	mid.Set(false)
	app.Flush()
	if app.Host.Node(deepPortal).Visible {
		t.Fatal("hiding middle @show did not hide nested portal")
	}
	inner.Set(false)
	text.Set("t2")
	app.Flush()
	mid.Set(true)
	app.Flush()
	if app.Host.Node(deepLbl).Visible || app.Host.Node(deepPortal).Visible || reads != 2 {
		t.Fatalf("inner false branch leaked visibility or reads: lblVis=%v portalVis=%v reads=%d",
			app.Host.Node(deepLbl).Visible, app.Host.Node(deepPortal).Visible, reads)
	}

	inner.Set(true)
	app.Flush()
	if !app.Host.Node(deepLbl).Visible || !app.Host.Node(deepPortal).Visible || app.Host.TextOf(deepPortal) != "t2" {
		t.Fatal("re-enabling inner @show did not refresh deep portal")
	}
}

func TestShowViewBuilderImmutability(t *testing.T) {
	rt := signals.NewRuntime()
	a, b, c := rt.NewSignal(false), rt.NewSignal(true), rt.NewSignal(true)
	base := ui.Show(a, ui.Label("A").TestID("A"))
	left := base.ElseIf(b, ui.Label("B").TestID("B"))
	right := base.ElseIf(c, ui.Label("C").TestID("C"))

	app := MountWithRuntime(rt, ui.VBox(left, right))
	defer app.Destroy()
	if !app.Host.Node(app.Host.MustFind("B")).Visible || !app.Host.Node(app.Host.MustFind("C")).Visible {
		t.Fatal("ShowView.ElseIf aliased shared clause slice")
	}
}

func TestShowSingleLeafHiddenPromotedSiblingAndComponentHiddenMatrix(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(true)
	compHide := rt.NewSignal(true)
	compText := rt.NewSignal("c1")
	compReads := 0

	app := MountWithRuntime(rt, ui.VBox(
		// Single inline leaf node (no sibling promotion).
		ui.Show(open, ui.Label("solo").Hidden(true).TestID("solo-hidden")),
		// Hidden leaf followed by sibling (triggers promoteOwnNode).
		ui.Show(open,
			ui.Label("first").Hidden(true).TestID("promo-hidden"),
			ui.Label("second").TestID("promo-visible"),
		),
		// Component with own Hidden(compHide) inside @show.
		ui.Show(open, ui.Comp("Sub", func(c *runtime.Ctx) runtime.View {
			return ui.Text(func() string { compReads++; return compText.Get() }).TestID("comp-lbl")
		}).Hidden(compHide)),
	))
	defer app.Destroy()

	solo := app.Host.MustFind("solo-hidden")
	promoHidden := app.Host.MustFind("promo-hidden")
	promoVisible := app.Host.MustFind("promo-visible")
	compLbl := app.Host.MustFind("comp-lbl")

	if app.Host.Node(solo).Visible || app.Host.Node(promoHidden).Visible || !app.Host.Node(promoVisible).Visible ||
		app.Host.Node(compLbl).Visible || compReads != 0 {
		t.Fatalf("initial hidden composition failed: solo=%v promoH=%v promoV=%v comp=%v reads=%d",
			app.Host.Node(solo).Visible, app.Host.Node(promoHidden).Visible, app.Host.Node(promoVisible).Visible,
			app.Host.Node(compLbl).Visible, compReads)
	}

	// Toggle @show false -> true: solo/promoHidden/compLbl stay hidden.
	open.Set(false)
	app.Flush()
	open.Set(true)
	app.Flush()
	if app.Host.Node(solo).Visible || app.Host.Node(promoHidden).Visible || !app.Host.Node(promoVisible).Visible ||
		app.Host.Node(compLbl).Visible || compReads != 0 {
		t.Fatal("toggle clobbered solo/promoted/component hidden flags")
	}

	// Unhide component while @show is true -> flushes text and shows.
	compText.Set("c2")
	compHide.Set(false)
	app.Flush()
	if !app.Host.Node(compLbl).Visible || app.Host.TextOf(compLbl) != "c2" || compReads != 1 {
		t.Fatalf("unhiding component inside @show failed: vis=%v text=%q reads=%d",
			app.Host.Node(compLbl).Visible, app.Host.TextOf(compLbl), compReads)
	}

	// Hide @show while component is unhidden -> hides component and suspends watches.
	open.Set(false)
	app.Flush()
	compText.Set("c3")
	app.Flush()
	if app.Host.Node(compLbl).Visible || compReads != 1 {
		t.Fatal("hiding @show did not hide/suspend unhidden child component")
	}

	// Re-hide component while @show is false, then show @show -> component must stay hidden.
	compHide.Set(true)
	app.Flush()
	open.Set(true)
	app.Flush()
	if app.Host.Node(compLbl).Visible || compReads != 1 {
		t.Fatal("component hidden while @show was false leaked visible on @show reopen")
	}
}

func TestShowNodePortalPreservesNodeHiddenAndRegionVisibility(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(false)
	var hiddenRef runtime.Ref[runtime.ControlHandle]
	var shownRef runtime.Ref[runtime.ControlHandle]

	app := MountWithRuntime(rt, ui.VBox(
		ui.Label("hidden-src").Hidden(true).Ref(&hiddenRef).TestID("hidden-src"),
		ui.Show(open, ui.Label("branch-src").Ref(&shownRef).TestID("branch-src")),
	))
	defer app.Destroy()

	outletA := portal.NewHostOutlet(app.Root.Tree(), app.Host.OverlayID())
	outletB := portal.NewHostOutlet(app.Root.Tree(), app.Host.OverlayID())

	// 1. Borrowing/reborrowing/restoring a node with nodeHidden=true must keep it hidden.
	hiddenID := app.Host.MustFind("hidden-src")
	hiddenPortal := portal.NewNodePortal(&hiddenRef)
	if outletA.Attach(hiddenPortal) == nil {
		t.Fatal("failed to attach hidden-src to outletA")
	}
	if app.Host.Node(hiddenID).Visible {
		t.Fatal("borrowing nodeHidden node into visible outlet made it visible")
	}
	if outletB.Attach(hiddenPortal) == nil {
		t.Fatal("failed to reborrow hidden-src to outletB")
	}
	if app.Host.Node(hiddenID).Visible {
		t.Fatal("reborrowing nodeHidden node made it visible")
	}
	outletB.Detach()
	if app.Host.Node(hiddenID).Visible {
		t.Fatal("restoring nodeHidden node made it visible")
	}

	// 2. Borrowing a visible node from a hidden @show branch makes it visible in outlet, then re-hides on restore.
	branchID := app.Host.MustFind("branch-src")
	if app.Host.Node(branchID).Visible {
		t.Fatal("branch-src should start hidden")
	}
	if outletA.Attach(portal.NewNodePortal(&shownRef)) == nil {
		t.Fatal("failed to attach branch-src to outletA")
	}
	if !app.Host.Node(branchID).Visible {
		t.Fatal("borrowing branch-src into visible outlet should make it visible")
	}
	outletA.Detach()
	if app.Host.Node(branchID).Visible {
		t.Fatal("restoring branch-src back into hidden @show branch should re-hide it")
	}
}

func TestShowFocusablesInAndInitialFocusSkipHiddenBranches(t *testing.T) {
	rt := signals.NewRuntime()
	tab := rt.NewSignal(0)
	app := MountWithRuntime(rt, ui.VBox(
		ui.Show(func() bool { return tab.Get() == 0 },
			ui.Button("A1").TestID("a1"),
			ui.Button("A2").AutoFocus(true).TestID("a2"),
		).Else(
			ui.Button("B1").AutoFocus(true).TestID("b1"),
		),
	).TestID("root-box"))
	defer app.Destroy()

	rootBox := app.Host.MustFind("root-box")
	a1, a2, b1 := app.Host.MustFind("a1"), app.Host.MustFind("a2"), app.Host.MustFind("b1")

	focs := app.Host.FocusablesIn(rootBox)
	if len(focs) != 2 || focs[0].NodeID() != a1 || focs[1].NodeID() != a2 {
		t.Fatalf("unexpected focusables for tab 0: %d", len(focs))
	}
	if init := app.Host.InitialFocusIn(rootBox); init == nil || init.NodeID() != a2 {
		t.Fatalf("unexpected initial focus for tab 0: %v", init)
	}

	tab.Set(1)
	app.Flush()
	focs = app.Host.FocusablesIn(rootBox)
	if len(focs) != 1 || focs[0].NodeID() != b1 {
		t.Fatalf("unexpected focusables for tab 1: %d", len(focs))
	}
	if init := app.Host.InitialFocusIn(rootBox); init == nil || init.NodeID() != b1 {
		t.Fatalf("unexpected initial focus for tab 1: %v", init)
	}
}

func TestShowDIProvideIsolationAndInheritance(t *testing.T) {
	parentTok := runtime.NewToken[string]("parentTok")
	branchTok := runtime.NewToken[string]("branchTok")
	rt := signals.NewRuntime()
	on := rt.NewSignal(true)
	var gotParentA, gotParentB string
	var leakedB bool

	app := MountWithRuntime(rt, ui.Comp("Parent", func(c *runtime.Ctx) runtime.View {
		parentTok.Provide(c, "shared")
		return ui.Show(on,
			ui.Comp("BranchA", func(c *runtime.Ctx) runtime.View {
				gotParentA = parentTok.Inject(c)
				branchTok.Provide(c, "secret-a")
				return ui.Label("A")
			}),
		).Else(
			ui.Comp("BranchB", func(c *runtime.Ctx) runtime.View {
				gotParentB = parentTok.Inject(c)
				_, leakedB = branchTok.TryInject(c)
				return ui.Label("B")
			}),
		)
	}))
	defer app.Destroy()

	if gotParentA != "shared" || gotParentB != "shared" || leakedB {
		t.Fatalf("DI mismatch across @show branches: a=%q b=%q leaked=%v", gotParentA, gotParentB, leakedB)
	}
}

func TestShowInsideErrorBoundaryFallsBackCleanly(t *testing.T) {
	rt := signals.NewRuntime()
	boom := rt.NewSignal(false)
	var caught any

	app := MountWithRuntime(rt, ui.ErrorBoundary(
		func(err any, _ func()) runtime.View {
			caught = err
			return ui.Label("recovered").TestID("recovered")
		},
		nil,
		ui.Show(func() bool {
			if boom.Get() {
				panic("cond boom")
			}
			return true
		}, ui.Label("branch-0").TestID("b0")).Else(ui.Label("branch-1").TestID("b1")),
	))
	defer app.Destroy()

	boom.Set(true)
	app.Flush()
	if caught != "cond boom" {
		t.Fatalf("expected cond boom caught, got %v", caught)
	}
	if _, ok := app.Host.FindByTestID("recovered"); !ok {
		t.Fatal("missing error boundary fallback")
	}
	if _, ok := app.Host.FindByTestID("b0"); ok {
		t.Fatal("leaked branch-0 after error boundary trip")
	}
	if _, ok := app.Host.FindByTestID("b1"); ok {
		t.Fatal("leaked hidden sibling branch-1 after error boundary trip")
	}
}

func TestShowDynamicClassWhenSuspendsWhileHidden(t *testing.T) {
	rt := signals.NewRuntime()
	open := rt.NewSignal(false)
	active := rt.NewSignal(false)
	activeCls := style.NewClass("show.active", style.BgToken(style.TokenAccentPrimary))
	condReads := 0

	app := MountWithRuntime(rt, ui.Show(open,
		ui.Panel(ui.Label("x")).ClassWhen(activeCls, func() bool { condReads++; return active.Get() }).TestID("cls-panel"),
	))
	defer app.Destroy()

	panelID := app.Host.MustFind("cls-panel")
	if condReads != 0 {
		t.Fatalf("ClassWhen evaluated while @show born hidden: reads=%d", condReads)
	}

	active.Set(true)
	app.Flush()
	if condReads != 0 {
		t.Fatalf("ClassWhen evaluated while @show remained hidden: reads=%d", condReads)
	}

	open.Set(true)
	app.Flush()
	if condReads != 1 || len(app.Host.Node(panelID).Classes) != 1 || app.Host.Node(panelID).Classes[0] != activeCls {
		t.Fatalf("ClassWhen did not refresh on @show reveal: reads=%d classes=%v", condReads, app.Host.Node(panelID).Classes)
	}
}
