package gxtest

import (
	"errors"
	"testing"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type trackedDestroySvc struct {
	name string
	log  *[]string
}

func (s *trackedDestroySvc) Destroy() {
	*s.log = append(*s.log, s.name)
}

func TestStep1StandaloneNewInjectorHierarchyDestroyerLIFOAndRootDefaultSharing(t *testing.T) {
	var (
		orderTok   = runtime.NewToken[string]("Order")
		snackTok   = runtime.NewToken[string]("Snack")
		svcATok    = runtime.NewToken[*trackedDestroySvc]("SvcA")
		svcBTok    = runtime.NewToken[*trackedDestroySvc]("SvcB")
		rootDefCnt = 0
		rootDefTok = runtime.NewTokenWithDefault[*int]("RootCounter", func() *int {
			rootDefCnt++
			v := 777
			return &v
		})
	)

	// 1. Rootless standalone NewInjector works without any UI Tree.
	var standaloneLog []string
	rootless := runtime.NewInjector(runtime.Injector{},
		snackTok.Bind("Pretzel"),
		svcATok.BindFactory(func(_ *runtime.Ctx) *trackedDestroySvc {
			return &trackedDestroySvc{name: "rootless-A", log: &standaloneLog}
		}),
	)
	if !rootless.IsValid() {
		t.Fatal("expected rootless NewInjector to be valid")
	}
	if got := snackTok.Resolve(rootless); got != "Pretzel" {
		t.Fatalf("expected Pretzel, got %q", got)
	}
	_ = svcATok.Resolve(rootless)
	rootless.Destroy()
	if rootless.IsValid() {
		t.Fatal("expected rootless.IsValid() == false after Destroy()")
	}
	if len(standaloneLog) != 1 || standaloneLog[0] != "rootless-A" {
		t.Fatalf("expected rootless Destroyer invoked once, got %v", standaloneLog)
	}
	if _, ok := snackTok.TryResolve(rootless); ok {
		t.Fatal("expected TryResolve on destroyed injector to return false")
	}

	// 2. Multi-level NewInjector chained to a live component's c.Injector():
	var (
		compInj    runtime.Injector
		compDefPtr *int
	)
	app := Mount(ui.Comp("OrderRow", func(c *runtime.Ctx) runtime.View {
		orderTok.Provide(c, "Order#42")
		snackTok.Provide(c, "Apple")
		compInj = c.Injector()
		compDefPtr = rootDefTok.Inject(c)
		return ui.Label("row")
	}))
	defer app.Destroy()

	// Calling Destroy() on a component-owned Injector MUST be a safe no-op!
	compInj.Destroy()
	if !compInj.IsValid() {
		t.Fatal("component-owned Injector must ignore standalone Destroy()")
	}

	var destroyLog []string
	child1 := runtime.NewInjector(compInj,
		snackTok.Bind("Chocolate"),
		svcATok.BindFactory(func(c *runtime.Ctx) *trackedDestroySvc {
			if ord := orderTok.Inject(c); ord != "Order#42" {
				t.Fatalf("expected factory to resolve parent Order#42, got %q", ord)
			}
			return &trackedDestroySvc{name: "A", log: &destroyLog}
		}),
	)
	child2 := runtime.NewInjector(child1,
		svcBTok.BindFactory(func(c *runtime.Ctx) *trackedDestroySvc {
			_ = svcATok.Inject(c)
			return &trackedDestroySvc{name: "B", log: &destroyLog}
		}),
	)

	if got := snackTok.Resolve(child2); got != "Chocolate" {
		t.Fatalf("expected child override Chocolate, got %q", got)
	}
	if got := orderTok.Resolve(child2); got != "Order#42" {
		t.Fatalf("expected ancestor Order#42, got %q", got)
	}
	// Root default resolved through derived NewInjector MUST share Tree.root's single instance!
	if gotPtr := rootDefTok.Resolve(child2); gotPtr != compDefPtr || rootDefCnt != 1 {
		t.Fatalf("expected shared Tree.root default singleton (cnt=1), got same=%v cnt=%d", gotPtr == compDefPtr, rootDefCnt)
	}

	_ = svcBTok.Resolve(child2)
	child2.Destroy()
	if child2.IsValid() || !child1.IsValid() {
		t.Fatalf("expected child2 destroyed and child1 still valid (c2=%v c1=%v)", child2.IsValid(), child1.IsValid())
	}
	if len(destroyLog) != 1 || destroyLog[0] != "B" {
		t.Fatalf("expected only child2's Destroyer B to run on child2.Destroy(), got %v", destroyLog)
	}
	child1.Destroy()
	if len(destroyLog) != 2 || destroyLog[1] != "A" {
		t.Fatalf("expected child1's Destroyer A to run on child1.Destroy(), got %v", destroyLog)
	}
}

func TestStep1PortalAnchorDISingleChainPriorityInlineOrderAndOriginTeardown(t *testing.T) {
	var (
		orderTok   = runtime.NewToken[string]("Order")
		sidebarTok = runtime.NewToken[string]("Sidebar")
		sharedTok  = runtime.NewToken[string]("Shared")
		snackTok   = runtime.NewToken[string]("Snack")
		refTok     = runtime.NewToken[*trackedDestroySvc]("PerMountRef")
	)

	srt := signals.NewRuntime()
	showOrderSig := srt.NewSignal(true)

	var (
		orderOrigin  runtime.Origin
		inlineAnchor *runtime.PortalAnchor
	)

	app := MountWithRuntime(srt, ui.VBox(
		ui.When(runtime.S(showOrderSig),
			ui.Comp("OrderRow", func(c *runtime.Ctx) runtime.View {
				orderTok.Provide(c, "Order#42")
				sharedTok.Provide(c, "from-origin")
				orderOrigin = c.Origin()
				return ui.Label("order-row").TestID("order-row")
			}),
		),
		ui.Comp("Sidebar", func(c *runtime.Ctx) runtime.View {
			sidebarTok.Provide(c, "Compact")
			sharedTok.Provide(c, "from-outlet")
			return ui.VBox(
				ui.Label("Before").TestID("sib-before"),
				runtime.ViewFunc(func(m *runtime.Assembler) {
					inlineAnchor = m.NewInlinePortalAnchor(nil)
				}),
				ui.Label("After").TestID("sib-after"),
			).TestID("sidebar-box")
		}),
	))
	defer app.Destroy()

	sidebarBoxID := app.Host.MustFind("sidebar-box")
	beforeID := app.Host.MustFind("sib-before")
	afterID := app.Host.MustFind("sib-after")

	type probeReadout struct {
		order, sidebar, shared, snack string
		hasOrder, hasSidebar          bool
	}
	var got probeReadout
	probeView := ui.Comp("PortalProbe", func(c *runtime.Ctx) runtime.View {
		got = probeReadout{}
		got.order, got.hasOrder = orderTok.TryInject(c)
		got.sidebar, got.hasSidebar = sidebarTok.TryInject(c)
		got.shared = sharedTok.InjectOr(c, "")
		got.snack = snackTok.InjectOr(c, "")
		_ = refTok.InjectOr(c, nil)
		return ui.Label("Portaled").TestID("portaled-node")
	})

	// Case 1: Neither Injector nor Origin -> inherits Outlet's Sidebar DI chain, inserted strictly between Before and After!
	m1 := inlineAnchor.MountView(runtime.PortalMountConfig{View: probeView})
	if got.hasOrder || !got.hasSidebar || got.sidebar != "Compact" || got.shared != "from-outlet" {
		t.Fatalf("Case 1 (Outlet default DI) mismatch: %+v", got)
	}
	kids := app.Host.ChildrenOf(sidebarBoxID)
	if len(kids) != 3 || kids[0] != beforeID || kids[2] != afterID {
		t.Fatalf("expected inline portal mounted strictly between Before and After, got %v", kids)
	}
	m1.Unmount()
	if len(app.Host.ChildrenOf(sidebarBoxID)) != 2 {
		t.Fatalf("expected 2 children after m1.Unmount(), got %v", app.Host.ChildrenOf(sidebarBoxID))
	}

	// Case 2: Origin = OrderRow (no explicit Injector) -> strict single-chain resolves OrderRow's DI (NOT Sidebar's)!
	var bindDestroyLog []string
	m2 := inlineAnchor.MountView(runtime.PortalMountConfig{
		View:   probeView,
		Origin: orderOrigin,
		Bindings: []runtime.Binding{
			refTok.BindFactory(func(_ *runtime.Ctx) *trackedDestroySvc {
				return &trackedDestroySvc{name: "per-mount", log: &bindDestroyLog}
			}),
		},
	})
	if !got.hasOrder || got.order != "Order#42" || got.hasSidebar || got.shared != "from-origin" {
		t.Fatalf("Case 2 (Origin single-chain DI) mismatch: %+v", got)
	}
	m2.Unmount()
	if len(bindDestroyLog) != 1 || bindDestroyLog[0] != "per-mount" {
		t.Fatalf("expected per-mount Binding Destroyer cleaned up on Unmount, got %v", bindDestroyLog)
	}

	// Case 3: Explicit Injector > Origin > Outlet, plus automatic teardown when Origin unmounts!
	chocInj := runtime.NewInjector(orderOrigin.Injector(), snackTok.Bind("Chocolate"))
	defer chocInj.Destroy()

	extDestroyed := false
	m3 := inlineAnchor.MountView(runtime.PortalMountConfig{
		View:     probeView,
		Origin:   orderOrigin,
		Injector: chocInj,
	})
	m3.OnExternalDestroy(func() { extDestroyed = true })
	if got.snack != "Chocolate" || got.order != "Order#42" || got.hasSidebar {
		t.Fatalf("Case 3 (Explicit Injector > Origin) mismatch: %+v", got)
	}

	// Unmounting OrderRow (Origin) MUST tear down m3 in Sidebar and fire OnExternalDestroy!
	showOrderSig.Set(false)
	app.Flush()
	if !extDestroyed {
		t.Fatal("expected OnExternalDestroy to fire when Origin unmounts")
	}
	if _, alive := app.Host.FindByTestID("portaled-node"); alive {
		t.Fatal("expected portaled-node unmounted from Sidebar when Origin unmounted")
	}
}

func TestStep1BorrowNodeBookmarkSiblingIndexLiveBindingsAndDestroyedParentSafety(t *testing.T) {
	srt := signals.NewRuntime()
	prependExtraSig := srt.NewSignal(false)
	videoTextSig := srt.NewSignal("Frame-1")
	showSourceBoxSig := srt.NewSignal(true)

	var (
		videoRef     runtime.Ref[runtime.ControlHandle]
		inlineAnchor *runtime.PortalAnchor
	)

	app := MountWithRuntime(srt, ui.VBox(
		ui.When(runtime.S(showSourceBoxSig),
			ui.HBox(
				ui.When(runtime.S(prependExtraSig),
					ui.Label("BtnPre").TestID("src-pre"),
				),
				ui.Label("BtnA").TestID("src-a"),
				ui.Label("").BindText(runtime.S(videoTextSig)).Ref(&videoRef).TestID("live-video"),
				ui.Label("BtnB").TestID("src-b"),
			).TestID("src-box"),
		),
		ui.HBox(
			ui.Label("OutBefore").TestID("out-before"),
			runtime.ViewFunc(func(m *runtime.Assembler) {
				inlineAnchor = m.NewInlinePortalAnchor(nil)
			}),
			ui.Label("OutAfter").TestID("out-after"),
		).TestID("out-box"),
	))

	// Unattached NodeID (999999) MUST return ErrNodePortalNoParent.
	if _, err := inlineAnchor.BorrowNode(999999); !errors.Is(err, runtime.ErrNodePortalNoParent) {
		t.Fatalf("expected ErrNodePortalNoParent for unattached node, got %v", err)
	}

	srcBoxID := app.Host.MustFind("src-box")
	outBoxID := app.Host.MustFind("out-box")
	videoID := videoRef.Must().NodeID()

	// 1. Borrow live-video from [BtnA, live-video, BtnB] into [OutBefore, <Anchor>, OutAfter]:
	borrowed, err := inlineAnchor.BorrowNode(videoID)
	if err != nil {
		t.Fatalf("BorrowNode failed: %v", err)
	}
	if len(app.Host.ChildrenOf(srcBoxID)) != 2 {
		t.Fatalf("expected 2 children remaining in src-box while borrowed, got %v", app.Host.ChildrenOf(srcBoxID))
	}
	outKids := app.Host.ChildrenOf(outBoxID)
	if len(outKids) != 3 || outKids[0] != app.Host.MustFind("out-before") || outKids[1] != videoID || outKids[2] != app.Host.MustFind("out-after") {
		t.Fatalf("expected borrowed node inserted strictly between OutBefore and OutAfter, got %v", outKids)
	}

	// 2. Reactive signal bindings on borrowed node MUST keep updating live while reparented!
	videoTextSig.Set("Frame-2-Teleported")
	app.Flush()
	if got := app.Host.TextOf(videoID); got != "Frame-2-Teleported" {
		t.Fatalf("expected live signal update while borrowed, got %q", got)
	}

	// 3. Dynamically prepend BtnPre in src-box while videoID is away -> Restore() MUST insert at index 2 ([BtnPre, BtnA, live-video, BtnB])!
	prependExtraSig.Set(true)
	app.Flush()
	borrowed.Restore()

	if len(app.Host.ChildrenOf(outBoxID)) != 2 {
		t.Fatalf("expected out-box back to 2 children after Restore, got %v", app.Host.ChildrenOf(outBoxID))
	}
	srcKids := app.Host.ChildrenOf(srcBoxID)
	if len(srcKids) != 4 ||
		srcKids[0] != app.Host.MustFind("src-pre") ||
		srcKids[1] != app.Host.MustFind("src-a") ||
		srcKids[2] != videoID ||
		srcKids[3] != app.Host.MustFind("src-b") {
		t.Fatalf("expected exact bookmarked sibling order [BtnPre, BtnA, live-video, BtnB], got %v", srcKids)
	}

	// 4. Borrow again, then destroy source parent container before Restore() -> MUST NOT panic and MUST NOT leak!
	borrowed2, err := inlineAnchor.BorrowNode(videoID)
	if err != nil {
		t.Fatalf("second BorrowNode failed: %v", err)
	}
	showSourceBoxSig.Set(false)
	app.Flush()
	borrowed2.Restore() // source parent already destroyed -> must clean up safely without panic!

	app.Destroy()
	if live := app.Host.LiveNodes(); live != 0 {
		t.Fatalf("expected 0 leaked nodes after Destroy(), got %d", live)
	}
}
