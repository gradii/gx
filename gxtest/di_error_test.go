package gxtest

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

type mockService struct {
	name         string
	destroyed    bool
	destroyCount int
}

func (m *mockService) Destroy() {
	m.destroyed = true
	m.destroyCount++
}

func TestHierarchicalDIThroughPortalAndSkipSelf(t *testing.T) {
	svcToken := runtime.NewToken[*mockService]("test.Service")
	menuToken := runtime.NewToken[string]("test.Menu")

	var (
		createdSvc      *mockService
		injectedInPopup *mockService
		outerParentMenu string
		innerParentMenu string
	)

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "Page"}, runtime.Mods{}, func(c *runtime.Ctx) {
			svcToken.ProvideFactory(c, func(_ *runtime.Ctx) *mockService {
				createdSvc = &mockService{name: "lazy-singleton"}
				return createdSvc
			})
			menuToken.Provide(c, "RootMenu")
			if p, ok := menuToken.TryInjectSkipSelf(c); ok {
				outerParentMenu = p
			}
		}, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				// Mount inside a Portal (physically under OverlayRoot, logically tethered to Page!).
				m.MountPortal("modal", runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "SubMenuDialog"}, runtime.Mods{}, func(c *runtime.Ctx) {
						menuToken.Provide(c, "SubMenu")
						if p, ok := menuToken.TryInjectSkipSelf(c); ok {
							innerParentMenu = p
						}
						injectedInPopup = svcToken.Inject(c)
					}, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							id := m.ElemBegin(schema.Panel)
							m.Host().SetTestID(id, "modal-panel")
							m.ElemEnd()
						})
					})
				}), anim.Transition{})
			})
		})
	})

	app := Mount(view)
	if createdSvc == nil || injectedInPopup != createdSvc {
		t.Fatalf("expected lazy factory singleton injected across Portal, got %+v", injectedInPopup)
	}
	if outerParentMenu != "" || innerParentMenu != "RootMenu" {
		t.Fatalf("TryInjectSkipSelf mismatch: outer=%q inner=%q", outerParentMenu, innerParentMenu)
	}
	if len(app.Host.ChildrenOf(app.Host.OverlayID())) != 1 {
		t.Fatalf("expected 1 physical node in OverlayRoot, got %d", len(app.Host.ChildrenOf(app.Host.OverlayID())))
	}
	// Kite-string guarantee: destroying Page MUST destroy the portaled modal AND call mockService.Destroy()!
	app.Destroy()
	if !createdSvc.destroyed || createdSvc.destroyCount != 1 {
		t.Fatalf("expected ProvideFactory service Destroy() called once on unmount, count=%d", createdSvc.destroyCount)
	}
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("zombie portal leak: %d nodes remaining", app.Host.LiveNodes())
	}
}

// Phase 4 DI: ProvideFactory cycle A -> B -> A panics with BOTH component hierarchy path
// ("Root > AppShell > FeatureWidget") AND exact cycle chain ("A -> B -> A").
func TestDIFactoryCyclePanicsWithHierarchyPathAndChain(t *testing.T) {
	tokenA := runtime.NewToken[*mockService]("A")
	tokenB := runtime.NewToken[*mockService]("B")

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "AppShell"}, runtime.Mods{}, func(c *runtime.Ctx) {
				tokenA.ProvideFactory(c, func(fc *runtime.Ctx) *mockService {
					_ = tokenB.Inject(fc)
					return &mockService{name: "A"}
				})
				tokenB.ProvideFactory(c, func(fc *runtime.Ctx) *mockService {
					_ = tokenA.Inject(fc)
					return &mockService{name: "B"}
				})
			}, func(_ *runtime.Ctx) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "FeatureWidget"}, runtime.Mods{}, func(c *runtime.Ctx) {
						_ = tokenA.Inject(c)
					}, nil)
				})
			})
		}))
	}()

	if panicMsg == "" {
		t.Fatal("expected circular DI factory dependency panic, got none")
	}
	if !strings.Contains(panicMsg, "A -> B -> A") {
		t.Fatalf("expected cycle chain 'A -> B -> A' in panic diagnostic, got: %s", panicMsg)
	}
	if !strings.Contains(panicMsg, "Root > AppShell > FeatureWidget") {
		t.Fatalf("expected component hierarchy path 'Root > AppShell > FeatureWidget' in panic diagnostic, got: %s", panicMsg)
	}
}

// Phase 4 DI: Calling Token.Inject (or TryInject / Provide) outside Init (e.g. inside an @Click
// event callback) panics with a clear diagnostic instructing callers to inject during Init.
func TestDIInjectOutsideInitPanicsWithClearDiagnostic(t *testing.T) {
	cfgToken := runtime.NewToken[string]("app.Endpoint")
	var leakedCtx *runtime.Ctx

	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "Toolbar"}, runtime.Mods{}, func(c *runtime.Ctx) {
			cfgToken.Provide(c, "https://api.local")
			leakedCtx = c
		}, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				btn := m.ElemBegin(schema.Button)
				m.Host().SetTestID(btn, "late-inject-btn")
				runtime.OnAction(m, btn, schema.EvClick, func() {
					// Illegal post-Init injection inside an event callback!
					_ = cfgToken.Inject(leakedCtx)
				})
				m.ElemEnd()
			})
		})
	}))
	defer app.Destroy()

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		app.Host.Click(app.Host.MustFind("late-inject-btn"))
	}()

	if panicMsg == "" {
		t.Fatal("expected Token.Inject outside Init to panic, got none")
	}
	if !strings.Contains(panicMsg, "outside component Init/Build context") || !strings.Contains(panicMsg, "Root > Toolbar") {
		t.Fatalf("unexpected post-Init Inject panic diagnostic: %s", panicMsg)
	}
}

// Phase 4 DI: ProvideScope overrides ancestor/root bindings strictly within its subtree,
// instantiates lazy BindFactory singletons once across multiple descendants, and runs
// Destroyer.Destroy() the exact number of times upon scope unmount vs root unmount.
func TestDIProvideScopeSubtreeOverrideAndExactDestroyCount(t *testing.T) {
	srt := signals.NewRuntime()
	showScopedSig := srt.NewSignal(true)
	svcToken := runtime.NewToken[*mockService]("theme.Store")

	var (
		rootInstantiations   int
		scopedInstantiations int
		rootSvc              *mockService
		scopedSvc            *mockService
		gotOutside           *mockService
		gotInsideA           *mockService
		gotInsideB           *mockService
	)

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		{
			// Sibling outside ProvideScope -> must resolve root Env binding.
			m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "OutsideReader"}, runtime.Mods{}, func(c *runtime.Ctx) {
				gotOutside = svcToken.Inject(c)
			}, func(_ *runtime.Ctx) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					m.ElemBegin(schema.Label)
					m.ElemEnd()
				})
			})

			// Conditional subtree wrapped in ProvideScope overriding svcToken.
			m.MountConditional([]runtime.CondClause{
				{
					Cond: runtime.S[bool](showScopedSig),
					Render: runtime.ProvideScope(
						[]runtime.Binding{
							svcToken.BindFactory(func(_ *runtime.Ctx) *mockService {
								scopedInstantiations++
								scopedSvc = &mockService{name: "scoped-override"}
								return scopedSvc
							}),
						},
						runtime.Fragment(
							runtime.ViewFunc(func(m *runtime.Assembler) {
								m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "ScopedChildA"}, runtime.Mods{}, func(c *runtime.Ctx) {
									gotInsideA = svcToken.Inject(c)
								}, nil)
							}),
							runtime.ViewFunc(func(m *runtime.Assembler) {
								m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "ScopedChildB"}, runtime.Mods{}, func(c *runtime.Ctx) {
									gotInsideB = svcToken.Inject(c)
								}, nil)
							}),
						),
					),
				},
			}, nil, anim.Transition{})
		}
		m.ElemEnd()
	})

	app := MountWithRuntime(srt, view, svcToken.BindFactory(func(_ *runtime.Ctx) *mockService {
		rootInstantiations++
		rootSvc = &mockService{name: "root-default"}
		return rootSvc
	}))

	if rootInstantiations != 1 || scopedInstantiations != 1 {
		t.Fatalf("expected 1 root and 1 scoped factory instantiation, got root=%d scoped=%d", rootInstantiations, scopedInstantiations)
	}
	if gotOutside == nil || gotOutside.name != "root-default" {
		t.Fatalf("expected OutsideReader to inject root-default, got %+v", gotOutside)
	}
	if gotInsideA == nil || gotInsideA.name != "scoped-override" || gotInsideB != gotInsideA {
		t.Fatalf("expected ScopedChildA & ScopedChildB to share scoped-override singleton, got A=%+v B=%+v", gotInsideA, gotInsideB)
	}

	// Unmount ONLY the ProvideScope branch -> scopedSvc.Destroy() MUST run exactly once, rootSvc stays alive!
	showScopedSig.Set(false)
	app.Flush()
	if scopedSvc.destroyCount != 1 {
		t.Fatalf("expected scopedSvc.Destroy() called exactly 1 time on ProvideScope unmount, got %d", scopedSvc.destroyCount)
	}
	if rootSvc.destroyCount != 0 {
		t.Fatalf("expected rootSvc still alive (destroyCount=0), got %d", rootSvc.destroyCount)
	}

	// Destroy root -> rootSvc.Destroy() runs exactly once, scopedSvc is NOT double-destroyed!
	app.Destroy()
	if rootSvc.destroyCount != 1 || scopedSvc.destroyCount != 1 {
		t.Fatalf("exact Destroy() counts violated: root=%d (want 1), scoped=%d (want 1)", rootSvc.destroyCount, scopedSvc.destroyCount)
	}
}

// Phase 4 ErrorBoundary: Isolates initial Mount-phase panics (both direct Init/Build panics
// AND synchronous initial Watch panics), async Watch-phase panics, and faulted subtrees
// containing open <Portal> overlays (guaranteeing 0 leaked children in OverlayRoot even
// when <Portal> configured a Leave transition), plus clean reset() recovery.
func TestErrorBoundaryInitialMountWatchAndPortalFaultZeroLeakAndReset(t *testing.T) {
	t.Run("InitialMountDirectAndWatchPanicWithOpenPortalAndReset", func(t *testing.T) {
		srt := signals.NewRuntime()
		failInMount := true
		failInInitialWatch := true
		var caughtErr any
		var caughtStack []byte
		var resetFn func()
		siblingClicks := 0

		app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
			m.ElemBegin(schema.HBox)
			{
				// Healthy sibling outside ErrorBoundary MUST stay interactive!
				sib := m.ElemBegin(schema.Button)
				m.Host().SetTestID(sib, "healthy-sibling")
				runtime.OnAction(m, sib, schema.EvClick, func() { siblingClicks++ })
				m.ElemEnd()

				m.MountErrorBoundary(
					runtime.ViewFunc(func(m *runtime.Assembler) {
						// Mount an open <Portal> with a 200ms Leave transition BEFORE panicking during Mount!
						m.MountPortal("modal", runtime.ViewFunc(func(m *runtime.Assembler) {
							pid := m.ElemBegin(schema.Panel)
							m.Host().SetTestID(pid, "faulty-portal")
							m.ElemEnd()
						}), anim.Transition{Leave: anim.Fade(200 * time.Millisecond).Leave})

						if failInMount {
							panic("mount-phase init explosion")
						}

						// Second fault mode: initial synchronous Watch panic followed by a trailing sibling portal!
						lid := m.ElemBegin(schema.Label)
						m.Host().SetTestID(lid, "recovered-primary-label")
						runtime.BindProp(m, lid, schema.PropText, runtime.Fn(func() string {
							if failInInitialWatch {
								panic("mount-phase initial-watch explosion")
							}
							return "Primary Recovered!"
						}))
						m.ElemEnd()

						// Trailing portal after the panicking Watch MUST NOT mount onto a tripped Try block!
						m.MountPortal("tooltip", runtime.ViewFunc(func(m *runtime.Assembler) {
							tid := m.ElemBegin(schema.Panel)
							m.Host().SetTestID(tid, "trailing-portal")
							m.ElemEnd()
						}), anim.Transition{})
					}),
					func(err any, reset func()) runtime.View {
						resetFn = reset
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							fid := m.ElemBegin(schema.Label)
							m.Host().SetTestID(fid, "mount-fallback")
							runtime.SetStatic(m, fid, schema.PropText, fmt.Sprintf("Fallback: %v", err))
							m.ElemEnd()
						})
					},
					func(err any, stack []byte) {
						caughtErr = err
						caughtStack = stack
					},
				)
			}
			m.ElemEnd()
		}))
		defer app.Destroy()

		// 1. Direct Mount-phase panic isolated: 0 leaked children in OverlayRoot!
		if caughtErr != "mount-phase init explosion" || len(caughtStack) == 0 {
			t.Fatalf("expected initial Mount panic caught with stack, got err=%v stackLen=%d", caughtErr, len(caughtStack))
		}
		if gotOverlay := len(app.Host.ChildrenOf(app.Host.OverlayID())); gotOverlay != 0 {
			t.Fatalf("leaked %d portal nodes in OverlayRoot after initial Mount panic!", gotOverlay)
		}
		fbID := app.Host.MustFind("mount-fallback")
		if !strings.Contains(app.Host.TextOf(fbID), "mount-phase init explosion") {
			t.Fatalf("unexpected fallback text: %q", app.Host.TextOf(fbID))
		}

		// Healthy sibling outside ErrorBoundary still works!
		app.Host.Click(app.Host.MustFind("healthy-sibling"))
		if siblingClicks != 1 {
			t.Fatalf("expected sibling button functional (clicks=1), got %d", siblingClicks)
		}

		// 2. Clear direct panic, trigger initial Watch panic via reset() -> trailing portal MUST NOT leak!
		failInMount = false
		resetFn()
		if caughtErr != "mount-phase initial-watch explosion" {
			t.Fatalf("expected initial Watch panic caught on reset, got %v", caughtErr)
		}
		if gotOverlay := len(app.Host.ChildrenOf(app.Host.OverlayID())); gotOverlay != 0 {
			t.Fatalf("leaked %d portal nodes in OverlayRoot after initial Watch panic!", gotOverlay)
		}

		// 3. Clear initial Watch panic and call reset() -> primary view + both portals mount cleanly!
		failInInitialWatch = false
		resetFn()
		if _, hasFallback := app.Host.FindByTestID("mount-fallback"); hasFallback {
			t.Fatal("expected fallback unmounted after clean reset()")
		}
		if got := app.Host.TextOf(app.Host.MustFind("recovered-primary-label")); got != "Primary Recovered!" {
			t.Fatalf("expected recovered primary label, got %q", got)
		}
		if gotOverlay := len(app.Host.ChildrenOf(app.Host.OverlayID())); gotOverlay != 2 {
			t.Fatalf("expected 2 healthy portals mounted in OverlayRoot after recovery, got %d", gotOverlay)
		}
	})

	t.Run("AsyncWatchPanicForceFreesOpenPortalImmediatelyAndRecovers", func(t *testing.T) {
		srt := signals.NewRuntime()
		crashAsync := srt.NewSignal(false)
		var resetFn func()

		app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountErrorBoundary(
				runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "PopoverOwner"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							m.MountPortal("popover", runtime.ViewFunc(func(m *runtime.Assembler) {
								pid := m.ElemBegin(schema.Panel)
								m.Host().SetTestID(pid, "live-portal")
								m.ElemEnd()
							}), anim.Transition{Leave: anim.Fade(300 * time.Millisecond).Leave})

							lid := m.ElemBegin(schema.Label)
							m.Host().SetTestID(lid, "live-label")
							runtime.BindProp(m, lid, schema.PropText, runtime.Fn(func() string {
								if crashAsync.Get() {
									panic("async watch crash with open portal")
								}
								return "All Good"
							}))
							m.ElemEnd()
						})
					})
				}),
				func(err any, reset func()) runtime.View {
					resetFn = reset
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						fid := m.ElemBegin(schema.Label)
						m.Host().SetTestID(fid, "async-fallback")
						runtime.SetStatic(m, fid, schema.PropText, fmt.Sprint(err))
						m.ElemEnd()
					})
				},
				nil,
			)
		}))

		if len(app.Host.ChildrenOf(app.Host.OverlayID())) != 1 {
			t.Fatal("expected 1 open portal before crash")
		}

		// Trigger async Watch crash -> forceImmediate MUST synchronously destroy the portal (0 children in OverlayRoot)
		// without waiting 300ms for the Leave transition!
		crashAsync.Set(true)
		app.Flush()
		if gotOverlay := len(app.Host.ChildrenOf(app.Host.OverlayID())); gotOverlay != 0 {
			t.Fatalf("expected 0 leaked portals in OverlayRoot immediately on fault frame, got %d", gotOverlay)
		}
		if _, ok := app.Host.FindByTestID("async-fallback"); !ok {
			t.Fatal("expected async-fallback rendered")
		}

		// Recover via reset()
		crashAsync.Set(false)
		resetFn()
		if len(app.Host.ChildrenOf(app.Host.OverlayID())) != 1 {
			t.Fatal("expected portal restored after reset()")
		}

		app.Destroy()
		if app.Host.LiveNodes() != 0 {
			t.Fatalf("expected 0 live nodes after Destroy(), got %d", app.Host.LiveNodes())
		}
	})
}

func TestTwoPhaseLeaveHoldTransitionAndErrorBoundary(t *testing.T) {
	srt := signals.NewRuntime()
	showModal := srt.NewSignal(true)
	triggerCrash := srt.NewSignal(false)

	var recoveredErr any
	var resetBoundary func()

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		id := m.ElemBegin(schema.VBox)
		m.Host().SetTestID(id, "root-vbox")
		{
			// Child 0: Leaving conditional with 200ms fade-out
			m.MountConditional([]runtime.CondClause{
				{
					Cond:       runtime.S[bool](showModal),
					Transition: anim.Fade(200 * time.Millisecond),
					Render: runtime.ViewFunc(func(m *runtime.Assembler) {
						bid := m.ElemBegin(schema.Panel)
						m.Host().SetTestID(bid, "fading-banner")
						m.ElemEnd()
					}),
				},
			}, nil, anim.Transition{})

			// Child 1: ErrorBoundary isolating a crash-prone widget
			m.MountErrorBoundary(
				runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "Risky"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							lid := m.ElemBegin(schema.Label)
							runtime.BindProp(m, lid, schema.PropText, runtime.Fn(func() string {
								if triggerCrash.Get() {
									panic("boom in risky widget")
								}
								return "ok"
							}))
							m.ElemEnd()
						})
					})
				}),
				func(err any, reset func()) runtime.View {
					recoveredErr = err
					resetBoundary = reset
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						fid := m.ElemBegin(schema.Label)
						m.Host().SetTestID(fid, "err-card")
						runtime.SetStatic(m, fid, schema.PropText, fmt.Sprintf("recovered: %v", err))
						m.ElemEnd()
					})
				},
				nil,
			)
		}
		m.ElemEnd()
	})

	app := MountWithRuntime(srt, view)
	vbox := app.Host.MustFind("root-vbox")

	showModal.Set(false)
	app.Flush()
	if _, stillVisible := app.Host.FindByTestID("fading-banner"); !stillVisible {
		t.Fatal("expected fading-banner physical node kept alive during 200ms leave transition")
	}
	app.AdvanceClock(100 * time.Millisecond)
	if _, stillVisible := app.Host.FindByTestID("fading-banner"); !stillVisible {
		t.Fatal("expected fading-banner still alive at 100ms")
	}
	app.AdvanceClock(100 * time.Millisecond)
	if _, stillVisible := app.Host.FindByTestID("fading-banner"); stillVisible {
		t.Fatal("expected fading-banner freed at 200ms completion")
	}

	triggerCrash.Set(true)
	app.Flush()
	if recoveredErr != "boom in risky widget" {
		t.Fatalf("expected ErrorBoundary to catch panic, got %v", recoveredErr)
	}
	errCard := app.Host.MustFind("err-card")
	if !strings.Contains(app.Host.TextOf(errCard), "boom in risky widget") {
		t.Fatalf("unexpected fallback text: %q", app.Host.TextOf(errCard))
	}
	if len(app.Host.ChildrenOf(vbox)) != 1 {
		t.Fatalf("expected broken Risky node cleaned up leaving only 1 fallback node, got %d", len(app.Host.ChildrenOf(vbox)))
	}

	triggerCrash.Set(false)
	resetBoundary()
	if _, hasErr := app.Host.FindByTestID("err-card"); hasErr {
		t.Fatal("expected fallback unmounted after ErrorBoundary reset")
	}
	app.Destroy()
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("leaked %d nodes", app.Host.LiveNodes())
	}
}
