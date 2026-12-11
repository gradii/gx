package portal_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

var snackToken = runtime.NewToken[string]("Snack")

type snackCtx struct {
	Status string
}

type pizzaMsg struct {
	Flavor   runtime.In[string]
	Children runtime.View
	Mods     runtime.Mods

	InjectedSnack  string
	ObservedFlavor string
}

func (v pizzaMsg) WithMods(m runtime.Mods) pizzaMsg {
	v.Mods = v.Mods.Merge(m)
	return v
}

func (v pizzaMsg) Mount(m *runtime.Assembler) {
	ui.MountComp(m, &runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "PizzaMsg"}, v.Mods, nil, func(c *runtime.Ctx) runtime.View {
		snack, _ := snackToken.TryInject(c)
		return ui.VBox(
			ui.Label("Pizza"),
			ui.Label(snack),
			ui.Label("").BindText(runtime.Fn(func() string {
				if v.Flavor.IsSet() {
					return "flavor:" + v.Flavor.Get()
				}
				return ""
			})),
			v.Children,
		).TestID("pizza-root")
	})
}

func collectSubtreeTexts(h *gxtest.Host, root runtime.NodeID) string {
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

func TestOutletViewComponentTemplateAndContextPrecedence(t *testing.T) {
	srt := signals.NewRuntime()
	selectedSig := srt.NewSignal[portal.Any](nil)
	fruitSig := srt.NewSignal("Banana")
	fruitsSig := srt.NewSignal([]string{"Apple", "Pineapple", "Durian"}, signals.SignalOptions[[]string]{
		Equal: runtime.AlwaysUpdate[[]string],
	})

	var (
		outletRef     runtime.Ref[*portal.InlineOutlet]
		appOrigin     runtime.Origin
		appInj        runtime.Injector
		attachedCount int
		lastAttached  portal.AttachedRef
	)

	app := gxtest.MountWithRuntime(srt, ui.Comp("PortalTestApp", func(c *runtime.Ctx) runtime.View {
		appOrigin = c.Origin()
		appInj = c.Injector()
		return ui.VBox(
			ui.VBox(
				portal.NewOutletView(runtime.S(selectedSig)).
					BindRef(&outletRef).
					Attached(func(ref portal.AttachedRef) {
						attachedCount++
						lastAttached = ref
					}),
			).TestID("portal-container"),
		)
	}))
	defer app.Destroy()

	containerID := app.Host.MustFind("portal-container")
	outlet := outletRef.Must()

	// 1. ComponentPortal into OutletView (portal.spec.ts:29-47)
	compP := portal.NewComponentPortal(pizzaMsg{})
	selectedSig.Set(compP)
	app.Flush()

	text := collectSubtreeTexts(app.Host, containerID)
	if !strings.Contains(text, "Pizza") || strings.Contains(text, "Chocolate") {
		t.Fatalf("expected Pizza without Chocolate, got %q", text)
	}
	if outlet.Portal() != compP || !compP.IsAttached() || !outlet.HasAttached() {
		t.Fatal("expected ComponentPortal attached to InlineOutlet")
	}
	if _, ok := outlet.AttachedRef().(*portal.ComponentRef[pizzaMsg]); !ok || lastAttached != outlet.AttachedRef() || attachedCount != 1 {
		t.Fatalf("expected *ComponentRef[pizzaMsg] emitted to Attached callback, got %T (count=%d)", outlet.AttachedRef(), attachedCount)
	}

	// 2. TemplatePortal with reactive bindings + custom Injector (portal.spec.ts:49-102, 321-346)
	chocInj := runtime.NewInjector(appInj, snackToken.Bind("Chocolate"))
	defer chocInj.Destroy()

	tmplWithInj := portal.NewTemplatePortal(func(ctx snackCtx) runtime.View {
		return ui.VBox(
			ui.Label("").BindText(runtime.Fn(func() string {
				return fmt.Sprintf("%s - %s!", fruitSig.Get(), ctx.Status)
			})),
			pizzaMsg{},
		)
	}, appOrigin, portal.WithInjector(chocInj))

	selectedSig.Set(tmplWithInj)
	app.Flush()

	if compP.IsAttached() {
		t.Fatal("previous ComponentPortal must detach when selectedPortal switches")
	}
	text = collectSubtreeTexts(app.Host, containerID)
	if !strings.Contains(text, "Banana - !") || !strings.Contains(text, "Pizza") || !strings.Contains(text, "Chocolate") {
		t.Fatalf("expected Banana, Pizza, and Chocolate in TemplatePortal with custom Injector, got %q", text)
	}
	// Reactive signal update propagates live into attached TemplatePortal:
	fruitSig.Set("Mango")
	app.Flush()
	if !strings.Contains(collectSubtreeTexts(app.Host, containerID), "Mango - !") {
		t.Fatalf("expected reactive Mango update inside attached TemplatePortal")
	}

	// 3. Context precedence: constructor defaultContext vs AttachWithContext override (portal.spec.ts:210-254)
	selectedSig.Set(nil)
	app.Flush()
	if outlet.HasAttached() || outlet.Portal() != nil {
		t.Fatal("expected outlet detached when selectedPortal set to nil")
	}

	fruitSig.Set("Banana")
	tmplDefaultFresh := portal.NewTemplatePortalWithContext(func(ctx snackCtx) runtime.View {
		return ui.Text(func() string {
			return fmt.Sprintf("%s - %s!", fruitSig.Get(), ctx.Status)
		})
	}, appOrigin, snackCtx{Status: "fresh"})

	selectedSig.Set(tmplDefaultFresh)
	app.Flush()
	if got := collectSubtreeTexts(app.Host, containerID); !strings.Contains(got, "Banana - fresh!") {
		t.Fatalf("expected constructor default context 'fresh', got %q", got)
	}

	selectedSig.Set(nil)
	app.Flush()
	tmplDefaultFresh.AttachWithContext(outlet, snackCtx{Status: "rotten"})
	app.Flush()
	if got := collectSubtreeTexts(app.Host, containerID); !strings.Contains(got, "Banana - rotten!") {
		t.Fatalf("expected AttachWithContext 'rotten' to override constructor default 'fresh', got %q", got)
	}
	// Detach resets temporary context override back to constructor default 'fresh':
	tmplDefaultFresh.Detach()
	tmplDefaultFresh.Attach(outlet)
	if got := collectSubtreeTexts(app.Host, containerID); !strings.Contains(got, "Banana - fresh!") {
		t.Fatalf("expected Detach() to reset override back to default 'fresh', got %q", got)
	}
	outlet.Detach()

	// 4. TemplatePortal containing an inner dynamic ui.For list (portal.spec.ts:348-371)
	listPortal := portal.NewViewPortal(
		ui.For(runtime.S(fruitsSig), func(s string) string { return s }, func(row *runtime.RowCtx[string, string]) runtime.View {
			return ui.Label("").BindText(runtime.Fn(row.Item))
		}),
		appOrigin,
	)
	selectedSig.Set(listPortal)
	app.Flush()
	if got := collectSubtreeTexts(app.Host, containerID); !strings.Contains(got, "Pineapple") {
		t.Fatalf("expected Pineapple in inner repeater, got %q", got)
	}
	fruitsSig.Set([]string{"Mangosteen"})
	app.Flush()
	if got := collectSubtreeTexts(app.Host, containerID); !strings.Contains(got, "Mangosteen") || strings.Contains(got, "Pineapple") {
		t.Fatalf("expected updated inner repeater Mangosteen, got %q", got)
	}
}

func TestOutletViewNodePortalExactMiddleSiblingRestoreAndProgrammaticInitGuard(t *testing.T) {
	srt := signals.NewRuntime()
	portalSig := srt.NewSignal[portal.Any](nil)
	showDomParentSig := srt.NewSignal(true)

	var (
		domSourceRef   runtime.Ref[runtime.ControlHandle]
		boundOutletRef runtime.Ref[*portal.InlineOutlet]
		unboundRef     runtime.Ref[*portal.InlineOutlet]
	)

	// Unbound OutletView mounts a programmatic ComponentPortal inside Parent.OnMount
	// AND bound OutletView sits between SiblingBefore and SiblingAfter (portal.spec.ts:146-176, 449-461).
	app := gxtest.MountWithRuntime(srt, ui.Comp("DomAndUnboundTest", func(c *runtime.Ctx) runtime.View {
		c.OnMount(func() {
			unboundRef.Must().Attach(portal.NewComponentPortal(pizzaMsg{}))
		})
		return ui.VBox(
			ui.HBox(
				ui.Label("Before").TestID("sib-before"),
				portal.NewOutletView(runtime.S(portalSig)).BindRef(&boundOutletRef),
				ui.Label("After").TestID("sib-after"),
			).TestID("inline-container"),
			ui.VBox(
				portal.NewOutletView().BindRef(&unboundRef),
			).TestID("unbound-container"),
			ui.When(runtime.S(showDomParentSig),
				ui.HBox(
					ui.Label("SrcLeft").TestID("src-left"),
					ui.VBox(ui.Label("DOM Portal Content")).Ref(&domSourceRef).TestID("dom-source"),
					ui.Label("SrcRight").TestID("src-right"),
				).TestID("dom-source-parent"),
			),
		)
	}))

	// 1. Unbound OutletView MUST NOT clear programmatically-attached portals across flushes!
	app.Flush()
	if !unboundRef.Must().HasAttached() || !strings.Contains(collectSubtreeTexts(app.Host, app.Host.MustFind("unbound-container")), "Pizza") {
		t.Fatal("expected unbound OutletView to preserve programmatically-attached ComponentPortal")
	}

	// 2. NodePortal inserts strictly between SiblingBefore and SiblingAfter (not at end) and restores to exact middle index!
	inlineContID := app.Host.MustFind("inline-container")
	srcParentID := app.Host.MustFind("dom-source-parent")
	domNodeID := domSourceRef.Must().NodeID()
	nodeP := portal.NewNodePortal(&domSourceRef)

	portalSig.Set(nodeP)
	app.Flush()

	inlineKids := app.Host.ChildrenOf(inlineContID)
	if len(inlineKids) != 3 ||
		inlineKids[0] != app.Host.MustFind("sib-before") ||
		inlineKids[1] != domNodeID ||
		inlineKids[2] != app.Host.MustFind("sib-after") {
		t.Fatalf("expected NodePortal inserted between Before and After, got %v", inlineKids)
	}
	if len(app.Host.ChildrenOf(srcParentID)) != 2 {
		t.Fatal("expected dom-source moved out of initial parent")
	}

	portalSig.Set(nil)
	app.Flush()
	if nodeP.IsAttached() || boundOutletRef.Must().HasAttached() {
		t.Fatal("expected NodePortal detached when signal set to nil")
	}
	srcKids := app.Host.ChildrenOf(srcParentID)
	if len(srcKids) != 3 ||
		srcKids[0] != app.Host.MustFind("src-left") ||
		srcKids[1] != domNodeID ||
		srcKids[2] != app.Host.MustFind("src-right") {
		t.Fatalf("expected NodePortal restored strictly between SrcLeft and SrcRight, got %v", srcKids)
	}

	// 3. Clearing/unmounting initial parent while NodePortal is attached MUST NOT panic on detach (portal.spec.ts:191-208)
	portalSig.Set(nodeP)
	app.Flush()
	showDomParentSig.Set(false)
	app.Flush()
	portalSig.Set(nil)
	app.Flush()

	// 4. ComponentPortal with projected Children, reactive bindings, and WithMods classes, then app.Destroy() clears references (portal.spec.ts:256-268, 434-447, 497-545)
	flavorSig := srt.NewSignal("pepperoni")
	yellowCls := style.NewClass("highlight-yellow")
	richCompP := portal.NewComponentPortal(
		pizzaMsg{
			Flavor:   runtime.S(flavorSig),
			Children: ui.Label("Projectable node"),
		},
		portal.WithMods(runtime.Mods{Classes: []*style.Class{yellowCls}}),
	)
	portalSig.Set(richCompP)
	app.Flush()

	txt := collectSubtreeTexts(app.Host, inlineContID)
	if !strings.Contains(txt, "Projectable node") || !strings.Contains(txt, "flavor:pepperoni") {
		t.Fatalf("expected projected slot and pepperoni binding, got %q", txt)
	}
	flavorSig.Set("cheese")
	app.Flush()
	if !strings.Contains(collectSubtreeTexts(app.Host, inlineContID), "flavor:cheese") {
		t.Fatalf("expected reactive flavor update to cheese")
	}
	pizzaNode := app.Host.Node(app.Host.MustFind("pizza-root"))
	if len(pizzaNode.Classes) != 1 || pizzaNode.Classes[0] != yellowCls {
		t.Fatalf("expected WithMods highlight class applied to component root, got %v", pizzaNode.Classes)
	}

	outletBeforeDestroy := boundOutletRef.Must()
	app.Destroy()
	if richCompP.IsAttached() || outletBeforeDestroy.Portal() != nil || outletBeforeDestroy.HasAttached() {
		t.Fatal("expected app.Destroy() to detach portal and clear outlet references")
	}
	if live := app.Host.LiveNodes(); live != 0 {
		t.Fatalf("expected 0 live nodes after Destroy(), got %d", live)
	}
}

func TestHostOutletComponentTemplateNodePortalsChildInjectorAndDispose(t *testing.T) {
	srt := signals.NewRuntime()
	fruitSig := srt.NewSignal("Banana")

	var (
		appOrigin       runtime.Origin
		appInj          runtime.Injector
		domRef          runtime.Ref[runtime.ControlHandle]
		extBoxRef       runtime.Ref[runtime.ControlHandle]
		parentOnMountID runtime.NodeID
	)

	app := gxtest.MountWithRuntime(srt, ui.Comp("HostOutletHarness", func(c *runtime.Ctx) runtime.View {
		appOrigin = c.Origin()
		appInj = c.Injector()
		return ui.VBox(
			ui.HBox(
				ui.Label("Hello there").Ref(&domRef).TestID("host-dom-src"),
			).TestID("host-dom-parent"),
			ui.VBox().Ref(&extBoxRef).TestID("host-outlet-target"),
		)
	}))
	defer app.Destroy()

	targetID := extBoxRef.Must().NodeID()
	hostOut := portal.NewHostOutlet(app.Root.Tree(), targetID, appInj)

	// 1. ComponentPortal attach/detach + child NewInjector (portal.spec.ts:573-618, 686-734)
	childEnvInj := runtime.NewInjector(appInj, snackToken.Bind("Chocolate"))
	defer childEnvInj.Destroy()

	compP := portal.NewComponentPortal(pizzaMsg{}, portal.WithInjector(childEnvInj))
	cRef := compP.Attach(hostOut)
	if cRef == nil || cRef.Instance == nil || !hostOut.HasAttached() || !compP.IsAttached() {
		t.Fatal("expected ComponentPortal attached to HostOutlet")
	}
	if got := collectSubtreeTexts(app.Host, targetID); !strings.Contains(got, "Pizza") || !strings.Contains(got, "Chocolate") {
		t.Fatalf("expected Pizza & Chocolate in HostOutlet, got %q", got)
	}
	hostOut.Detach()
	if len(app.Host.ChildrenOf(targetID)) != 0 || hostOut.HasAttached() || compP.IsAttached() {
		t.Fatal("expected HostOutlet empty after Detach()")
	}

	// 2. Nodes must already reside under targetID when component OnMount runs (portal.spec.ts:586-598)
	parentProbe := portal.NewViewPortal(ui.Comp("SaveParentOnMount", func(c *runtime.Ctx) runtime.View {
		var selfRef runtime.Ref[runtime.ControlHandle]
		c.OnMount(func() {
			n := app.Host.Node(selfRef.Must().NodeID())
			if n != nil {
				parentOnMountID = n.Parent
			}
		})
		return ui.Label("probe").Ref(&selfRef)
	}), appOrigin)
	portal.AttachTemplate(hostOut, parentProbe)
	if parentOnMountID != targetID {
		t.Fatalf("expected node already inside HostOutlet target (%d) during OnMount, got %d", targetID, parentOnMountID)
	}
	hostOut.Detach()

	// 3. TemplatePortal with context & reactive binding on HostOutlet (portal.spec.ts:638-667)
	tmplP := portal.NewTemplatePortal(func(ctx snackCtx) runtime.View {
		return ui.Label("").BindText(runtime.Fn(func() string {
			return fmt.Sprintf("%s - %s", fruitSig.Get(), ctx.Status)
		}))
	}, appOrigin)
	tmplP.AttachWithContext(hostOut, snackCtx{Status: "fresh"})
	if got := collectSubtreeTexts(app.Host, targetID); got != "Banana - fresh" {
		t.Fatalf("expected 'Banana - fresh', got %q", got)
	}
	fruitSig.Set("Mango")
	app.Flush()
	if got := collectSubtreeTexts(app.Host, targetID); got != "Mango - fresh" {
		t.Fatalf("expected 'Mango - fresh', got %q", got)
	}
	hostOut.Detach()

	// 4. NodePortal on HostOutlet + clearing target container externally must not panic on Detach (portal.spec.ts:749-784)
	nodeP := portal.NewNodePortal(&domRef)
	portal.AttachNode(hostOut, nodeP)
	if !hostOut.HasAttached() || collectSubtreeTexts(app.Host, targetID) != "Hello there" {
		t.Fatal("expected NodePortal moved into HostOutlet")
	}
	hostOut.Detach()
	if collectSubtreeTexts(app.Host, targetID) != "" || collectSubtreeTexts(app.Host, app.Host.MustFind("host-dom-parent")) != "Hello there" {
		t.Fatal("expected NodePortal restored to host-dom-parent")
	}

	// Re-attach and externally clear HostOutlet's children before Detach():
	nodeP.Attach(hostOut)
	if targetNode := app.Host.Node(targetID); targetNode != nil {
		targetNode.Children[runtime.SubSlotDefault] = nil
	}
	hostOut.Detach() // must not panic

	// 5. SetDisposeFn & OnHostDispose called even when HostOutlet has no attached content (portal.spec.ts:736-747)
	disposeSpy := 0
	hostCloseSpy := 0
	if hostOut.HasAttached() {
		t.Fatal("expected HostOutlet unattached before empty Dispose test")
	}
	hostOut.SetDisposeFn(func() { disposeSpy++ })
	hostOut.OnHostDispose(func() { hostCloseSpy++ })
	hostOut.Dispose()
	if disposeSpy != 1 || hostCloseSpy != 1 || !hostOut.IsDisposed() {
		t.Fatalf("expected SetDisposeFn (1) and OnHostDispose (1) invoked on empty Dispose(), got %d / %d", disposeSpy, hostCloseSpy)
	}

	// 6. NewLayerOutlet resolves WithOverlayRoot and attaches/disposes cleanly:
	layerOut := portal.NewLayerOutlet(app.Root.Tree(), "overlay")
	if layerOut.TargetNode() != app.Host.OverlayID() {
		t.Fatalf("expected NewLayerOutlet target %d, got %d", app.Host.OverlayID(), layerOut.TargetNode())
	}
	portal.AttachComponent(layerOut, portal.NewComponentPortal(pizzaMsg{}))
	if !layerOut.HasAttached() {
		t.Fatal("expected NewLayerOutlet attachment to succeed")
	}
	layerOut.Dispose()
}

type trackedAttachmentSvc struct {
	name      string
	destroyed *int
}

func (s *trackedAttachmentSvc) Destroy() {
	if s.destroyed != nil {
		*s.destroyed++
	}
}

var trackedSvcToken = runtime.NewToken[*trackedAttachmentSvc]("TrackedAttachmentSvc")

func TestPortalDIPriorityChainBindingsTeardownAndLiveNodePortalEvents(t *testing.T) {
	srt := signals.NewRuntime()
	counterSig := srt.NewSignal(10)
	clicks := 0

	var (
		originBranchOrigin runtime.Origin
		outletRef          runtime.Ref[*portal.InlineOutlet]
		liveWidgetRef      runtime.Ref[runtime.ControlHandle]
		btnRef             runtime.Ref[runtime.ControlHandle]
	)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.Comp("OriginBranch", func(c *runtime.Ctx) runtime.View {
			snackToken.Provide(c, "FromOrigin")
			originBranchOrigin = c.Origin()
			return ui.VBox(
				ui.VBox(
					ui.Label("").BindText(runtime.Fn(func() string {
						return fmt.Sprintf("count=%d", counterSig.Get())
					})),
					ui.Button("Inc").Ref(&btnRef).OnClick(func() {
						clicks++
						counterSig.Set(counterSig.Get() + 1)
					}),
				).Ref(&liveWidgetRef).TestID("live-movable"),
			).TestID("origin-home")
		}),
		ui.Comp("OutletBranch", func(c *runtime.Ctx) runtime.View {
			snackToken.Provide(c, "FromOutlet")
			return ui.VBox(
				portal.NewOutletView().BindRef(&outletRef),
			).TestID("outlet-zone")
		}),
	))
	defer app.Destroy()

	inlineOut := outletRef.Must()
	outletZoneID := app.Host.MustFind("outlet-zone")

	// 1. Tier 3 fallback: no WithInjector, no WithOrigin -> inherits FromOutlet
	pOutletDI := portal.NewComponentPortal(pizzaMsg{})
	pOutletDI.Attach(inlineOut)
	if got := collectSubtreeTexts(app.Host, outletZoneID); !strings.Contains(got, "FromOutlet") {
		t.Fatalf("expected Outlet DI fallback 'FromOutlet', got %q", got)
	}
	inlineOut.Detach()

	// 2. Tier 2: WithOrigin overrides Outlet DI -> inherits FromOrigin
	pOriginDI := portal.NewComponentPortal(pizzaMsg{}, portal.WithOrigin(originBranchOrigin))
	pOriginDI.Attach(inlineOut)
	if got := collectSubtreeTexts(app.Host, outletZoneID); !strings.Contains(got, "FromOrigin") {
		t.Fatalf("expected Origin DI 'FromOrigin' > Outlet DI, got %q", got)
	}
	inlineOut.Detach()

	// 3. Tier 1: WithInjector overrides both WithOrigin and Outlet DI, plus WithBindings Destroyer teardown on Detach
	explicitInj := runtime.NewInjector(app.Root.Injector(), snackToken.Bind("FromExplicitInjector"))
	defer explicitInj.Destroy()

	destroyedCount := 0
	pExplicit := portal.NewComponentPortalFunc(
		func() runtime.View {
			return ui.Comp("BindingsConsumer", func(c *runtime.Ctx) runtime.View {
				snack := snackToken.Inject(c)
				svc := trackedSvcToken.Inject(c)
				return ui.Label(snack + "+" + svc.name)
			})
		},
		portal.WithOrigin(originBranchOrigin),
		portal.WithInjector(explicitInj),
		portal.WithBindings(trackedSvcToken.BindFactory(func(*runtime.Ctx) *trackedAttachmentSvc {
			return &trackedAttachmentSvc{name: "PerAttach", destroyed: &destroyedCount}
		})),
	)
	cRef := pExplicit.Attach(inlineOut)
	if got := collectSubtreeTexts(app.Host, outletZoneID); got != "FromExplicitInjector+PerAttach" {
		t.Fatalf("expected 'FromExplicitInjector+PerAttach', got %q", got)
	}
	if destroyedCount != 0 {
		t.Fatalf("expected Destroyer not run while attached, got %d", destroyedCount)
	}
	cRef.Detach()
	if destroyedCount != 1 {
		t.Fatalf("expected per-attachment BindFactory Destroyer run on Detach, got %d", destroyedCount)
	}

	// 4. NodePortal preserves 100% live Signal Watch and @Pressed callbacks while reparented & after restore,
	// AND works even when borrowing a node mounted inside a HostOutlet!
	nodeP := portal.NewNodePortal(&liveWidgetRef)
	nRef := nodeP.Attach(inlineOut)
	if got := collectSubtreeTexts(app.Host, outletZoneID); !strings.Contains(got, "count=10") {
		t.Fatalf("expected moved widget count=10 inside outlet, got %q", got)
	}
	app.Host.Click(btnRef.Must().NodeID())
	app.Flush()
	if clicks != 1 || !strings.Contains(collectSubtreeTexts(app.Host, outletZoneID), "count=11") {
		t.Fatalf("expected live button click & signal Watch while reparented (clicks=%d, text=%q)", clicks, collectSubtreeTexts(app.Host, outletZoneID))
	}
	nRef.Detach()
	originHomeID := app.Host.MustFind("origin-home")
	if !strings.Contains(collectSubtreeTexts(app.Host, originHomeID), "count=11") {
		t.Fatalf("expected restored widget in origin-home with count=11, got %q", collectSubtreeTexts(app.Host, originHomeID))
	}

	// Borrow a widget originally mounted inside a HostOutlet into inlineOut and restore:
	var hostInnerRef runtime.Ref[runtime.ControlHandle]
	hostOut := portal.NewLayerOutlet(app.Root.Tree(), "overlay", app.Root.Injector())
	defer hostOut.Dispose()
	portal.NewViewPortal(
		ui.VBox(ui.Label("FromHostLayer").Ref(&hostInnerRef)).TestID("host-layer-box"),
		app.Root,
	).Attach(hostOut)

	hostNodeP := portal.NewNodePortal(&hostInnerRef)
	hostNodeP.Attach(inlineOut)
	if !strings.Contains(collectSubtreeTexts(app.Host, outletZoneID), "FromHostLayer") {
		t.Fatalf("expected NodePortal from HostOutlet to attach into inlineOut")
	}
	hostNodeP.Detach()
	if !strings.Contains(collectSubtreeTexts(app.Host, app.Host.MustFind("host-layer-box")), "FromHostLayer") {
		t.Fatalf("expected NodePortal restored back into HostOutlet container")
	}
}

func TestGrillMeSameFrameCrossOutletSwapDirectNodeHandoffContextAndVisibility(t *testing.T) {
	srt := signals.NewRuntime()
	leftSig := srt.NewSignal[portal.Any](nil)
	rightSig := srt.NewSignal[portal.Any](nil)
	drawerHiddenSig := srt.NewSignal(true) // Origin starts HIDDEN!
	bgTabHiddenSig := srt.NewSignal(true)  // Background tab starts HIDDEN!
	showDrawerSig := srt.NewSignal(true)
	liveTextSig := srt.NewSignal("v1")
	showNodeSrcSig := srt.NewSignal(true)

	var (
		drawerOrigin   runtime.Origin
		leftOutRef     runtime.Ref[*portal.InlineOutlet]
		rightOutRef    runtime.Ref[*portal.InlineOutlet]
		toolbarOutRef  runtime.Ref[*portal.InlineOutlet]
		bgTabOutRef    runtime.Ref[*portal.InlineOutlet]
		movableNodeRef runtime.Ref[runtime.ControlHandle]
	)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		// 1. Two sibling outlets (left mounts BEFORE right, so left flushes BEFORE right!):
		ui.HBox(
			ui.VBox(portal.NewOutletView(runtime.S(leftSig)).BindRef(&leftOutRef)).TestID("left-box"),
			ui.VBox(portal.NewOutletView(runtime.S(rightSig)).BindRef(&rightOutRef)).TestID("right-box"),
		),
		// 2. Hidden drawer Origin:
		ui.When(runtime.S(showDrawerSig),
			ui.Comp("HiddenDrawerOrigin", func(c *runtime.Ctx) runtime.View {
				drawerOrigin = c.Origin()
				return ui.VBox(ui.Label("drawer-internal"))
			}).BindHidden(runtime.S(drawerHiddenSig)),
		),
		// 3. Visible top toolbar InlineOutlet:
		ui.VBox(
			portal.NewOutletView().BindRef(&toolbarOutRef),
		).TestID("visible-toolbar"),
		// 4. Hidden background tab component containing an InlineOutlet:
		ui.Comp("HiddenBgTab", func(_ *runtime.Ctx) runtime.View {
			return ui.VBox(
				portal.NewOutletView().BindRef(&bgTabOutRef),
			).TestID("hidden-bg-tab")
		}).BindHidden(runtime.S(bgTabHiddenSig)),
		// 5. Movable NodePortal source between two siblings:
		ui.When(runtime.S(showNodeSrcSig),
			ui.HBox(
				ui.Label("HomeL").TestID("home-l"),
				ui.Label("MovableVideo").Ref(&movableNodeRef).TestID("movable-video"),
				ui.Label("HomeR").TestID("home-r"),
			).TestID("movable-home"),
		),
	))
	defer app.Destroy()

	leftBoxID := app.Host.MustFind("left-box")
	rightBoxID := app.Host.MustFind("right-box")
	leftOut := leftOutRef.Must()
	rightOut := rightOutRef.Must()

	// --- A. Same-frame reactive swap from rightOutlet -> leftOutlet (ComponentPortal & TemplatePortal) ---
	compP := portal.NewComponentPortal(pizzaMsg{})
	rightSig.Set(compP)
	app.Flush()
	if !compP.IsAttached() || compP.AttachedOutlet() != rightOut || !strings.Contains(collectSubtreeTexts(app.Host, rightBoxID), "Pizza") {
		t.Fatal("expected ComponentPortal initially attached to rightOut")
	}

	// Batch swap: leftOut flushes BEFORE rightOut! Auto-detach must keep compP attached to leftOut!
	srt.Batch(func() {
		leftSig.Set(compP)
		rightSig.Set(nil)
	})
	app.Flush()
	if !compP.IsAttached() || compP.AttachedOutlet() != leftOut || !leftOut.HasAttached() || rightOut.HasAttached() {
		t.Fatalf("expected clean handoff to leftOut (attached=%v host=%v rightHas=%v)", compP.IsAttached(), compP.AttachedOutlet() == leftOut, rightOut.HasAttached())
	}
	if !strings.Contains(collectSubtreeTexts(app.Host, leftBoxID), "Pizza") || collectSubtreeTexts(app.Host, rightBoxID) != "" {
		t.Fatalf("expected Pizza only in leftBox, got left=%q right=%q", collectSubtreeTexts(app.Host, leftBoxID), collectSubtreeTexts(app.Host, rightBoxID))
	}
	leftSig.Set(nil)
	app.Flush()

	// --- B. NodePortal direct 1-step handoff across outlets + original homeSlot bookmark preservation ---
	videoID := movableNodeRef.Must().NodeID()
	nodeP := portal.NewNodePortal(&movableNodeRef)
	rightSig.Set(nodeP)
	app.Flush()

	// Batch swap NodePortal from rightOut -> leftOut:
	srt.Batch(func() {
		leftSig.Set(nodeP)
		rightSig.Set(nil)
	})
	app.Flush()
	if !nodeP.IsAttached() || nodeP.AttachedOutlet() != leftOut || rightOut.HasAttached() {
		t.Fatal("expected NodePortal handed off directly to leftOut")
	}
	if collectSubtreeTexts(app.Host, leftBoxID) != "MovableVideo" || collectSubtreeTexts(app.Host, rightBoxID) != "" {
		t.Fatalf("expected MovableVideo in leftBox, got left=%q right=%q", collectSubtreeTexts(app.Host, leftBoxID), collectSubtreeTexts(app.Host, rightBoxID))
	}
	// Detaching from leftOut MUST restore directly back between HomeL and HomeR!
	leftSig.Set(nil)
	app.Flush()
	homeKids := app.Host.ChildrenOf(app.Host.MustFind("movable-home"))
	if len(homeKids) != 3 || homeKids[0] != app.Host.MustFind("home-l") || homeKids[1] != videoID || homeKids[2] != app.Host.MustFind("home-r") {
		t.Fatalf("expected NodePortal restored strictly between HomeL and HomeR after multi-outlet handoff, got %v", homeKids)
	}

	// Even if source home unmounts while NodePortal is in rightOut, handing off rightOut -> leftOut keeps node alive!
	rightSig.Set(nodeP)
	app.Flush()
	showNodeSrcSig.Set(false)
	app.Flush()
	srt.Batch(func() {
		leftSig.Set(nodeP)
		rightSig.Set(nil)
	})
	app.Flush()
	if collectSubtreeTexts(app.Host, leftBoxID) != "MovableVideo" {
		t.Fatalf("expected NodePortal still alive in leftBox after source parent unmounted, got %q", collectSubtreeTexts(app.Host, leftBoxID))
	}
	leftSig.Set(nil)
	app.Flush()

	// --- C. TemplatePortal direct p.Context assignment preserved across Detach & AttachWithContext ---
	ctxP := portal.NewTemplatePortal(func(c snackCtx) runtime.View {
		return ui.Label("status:" + c.Status)
	}, drawerOrigin)
	ctxP.Context = snackCtx{Status: "user-assigned"}
	ctxP.Attach(leftOut)
	if got := collectSubtreeTexts(app.Host, leftBoxID); got != "status:user-assigned" {
		t.Fatalf("expected user-assigned context, got %q", got)
	}
	leftOut.Detach()
	if ctxP.Context.Status != "user-assigned" {
		t.Fatalf("Detach() must not wipe user-assigned p.Context, got %q", ctxP.Context.Status)
	}
	ctxP.AttachWithContext(leftOut, snackCtx{Status: "temp-override"})
	if got := collectSubtreeTexts(app.Host, leftBoxID); got != "status:temp-override" {
		t.Fatalf("expected temp-override, got %q", got)
	}
	// Handoff AttachWithContext directly from leftOut -> rightOut:
	ctxP.AttachWithContext(rightOut, snackCtx{Status: "handoff-override"})
	if leftOut.HasAttached() || collectSubtreeTexts(app.Host, rightBoxID) != "status:handoff-override" {
		t.Fatalf("expected handoff AttachWithContext on rightOut, got %q", collectSubtreeTexts(app.Host, rightBoxID))
	}
	rightOut.Detach()
	ctxP.Attach(leftOut)
	if got := collectSubtreeTexts(app.Host, leftBoxID); got != "status:user-assigned" {
		t.Fatalf("expected fallback back to preserved p.Context 'user-assigned', got %q", got)
	}
	leftOut.Detach()

	// --- D. Cross-container effHidden: Hidden Origin -> Visible InlineOutlet & Visible Origin -> Hidden InlineOutlet ---
	toolbarOut := toolbarOutRef.Must()
	toolbarID := app.Host.MustFind("visible-toolbar")
	toolbarWatchRuns := 0
	fromHiddenOriginP := portal.NewViewPortal(
		ui.Label("").TestID("toolbar-projected-lbl").BindText(runtime.Fn(func() string {
			toolbarWatchRuns++
			return "toolbar:" + liveTextSig.Get()
		})),
		drawerOrigin, // drawerOrigin is currently HIDDEN!
	)
	fromHiddenOriginP.Attach(toolbarOut)
	projNode := app.Host.Node(app.Host.MustFind("toolbar-projected-lbl"))
	if !projNode.Visible || collectSubtreeTexts(app.Host, toolbarID) != "toolbar:v1" {
		t.Fatalf("expected portal from hidden Origin into visible InlineOutlet to be visible & active (visible=%v text=%q)", projNode.Visible, collectSubtreeTexts(app.Host, toolbarID))
	}
	liveTextSig.Set("v2")
	app.Flush()
	if collectSubtreeTexts(app.Host, toolbarID) != "toolbar:v2" || toolbarWatchRuns < 2 {
		t.Fatalf("expected live signal updates in visible InlineOutlet despite hidden Origin")
	}

	// Visible Root Origin -> Hidden background tab InlineOutlet MUST suspend Watch at 0 CPU while hidden!
	bgOut := bgTabOutRef.Must()
	bgID := app.Host.MustFind("hidden-bg-tab")
	bgWatchRuns := 0
	toHiddenTabP := portal.NewViewPortal(
		ui.Label("").BindText(runtime.Fn(func() string {
			bgWatchRuns++
			return "bg:" + liveTextSig.Get()
		})),
		app.Root, // app.Root is VISIBLE!
	)
	toHiddenTabP.Attach(bgOut)
	runsAfterMount := bgWatchRuns
	liveTextSig.Set("v3")
	app.Flush()
	if bgWatchRuns != runsAfterMount {
		t.Fatalf("expected 0 Watch runs while InlineOutlet's enclosing tab is hidden (got %d -> %d)", runsAfterMount, bgWatchRuns)
	}
	bgTabHiddenSig.Set(false)
	app.Flush()
	if bgWatchRuns <= runsAfterMount || collectSubtreeTexts(app.Host, bgID) != "bg:v3" {
		t.Fatalf("expected deferred Watch flushed immediately upon tab unhide, got %q (runs=%d)", collectSubtreeTexts(app.Host, bgID), bgWatchRuns)
	}
	bgOut.Detach()

	// Repeated attach/detach cycles onto drawerOrigin then destroying drawerOrigin tears down toolbarOut cleanly:
	for range 200 {
		toolbarOut.Detach()
		fromHiddenOriginP.Attach(toolbarOut)
	}
	if !toolbarOut.HasAttached() || !fromHiddenOriginP.IsAttached() {
		t.Fatal("expected attached after 200 cycles")
	}
	showDrawerSig.Set(false)
	app.Flush()
	if toolbarOut.HasAttached() || fromHiddenOriginP.IsAttached() || collectSubtreeTexts(app.Host, toolbarID) != "" {
		t.Fatal("expected unmounting Origin to auto-unmount InlineOutlet portal via tether")
	}
}
