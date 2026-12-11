package gxtest

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// Step 2 Acid Test 1:
// Verifies Angular-aligned Flush order (UI Watch buckets drain BEFORE user Effects)
// combined with reactive Ref[ControlHandle] (viewChild) across @if + <Portal>.
// Note that c.Effect reads BOTH open.Get() AND inputRef.Get(): when open.Set(true) fires,
// BOTH the @if Watch and c.Effect are marked dirty simultaneously; UI Watch MUST mount
// <Portal><LineEdit ref={inputRef}/></Portal> FIRST so c.Effect sees (handle, true)
// and focuses the LineEdit on the exact same frame!
func TestFlushOrderUIBeforeEffectAndReactiveRefPortalAutoFocus(t *testing.T) {
	srt := signals.NewRuntime()
	openSig := srt.NewSignal(false)

	var (
		inputRef       runtime.Ref[runtime.ControlHandle]
		effectOpenRuns int
		missingOnOpen  bool
		mountedStates  []bool
	)

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		var head runtime.BlockHead
		m.EnterAOT(&head, &runtime.TView{Kind: "Comp", Name: "SearchModal"}, runtime.Mods{}, func(c *runtime.Ctx) {
			inputRef.Track(c)
			c.Effect("autoFocus", func() {
				isOpen := openSig.Get()
				h, ok := inputRef.Get()
				mountedStates = append(mountedStates, ok)
				if isOpen {
					effectOpenRuns++
					if !ok {
						missingOnOpen = true
						return
					}
					h.Focus()
				}
			})
		})

		m.MountConditional([]runtime.CondClause{{
			Cond: runtime.S[bool](openSig),
			Render: runtime.ViewFunc(func(m *runtime.Assembler) {
				m.MountPortal("modal", runtime.ViewFunc(func(m *runtime.Assembler) {
					inp := m.ElemBegin(schema.LineEdit)
					m.Host().SetTestID(inp, "portal-search-input")
					m.BindControlRef(&inputRef, inp)
					m.ElemEnd()
				}), anim.Transition{})
			}),
		}}, nil, anim.Transition{})

		m.LeaveAOT()
	}))
	defer app.Destroy()

	// Initial mount: openSig == false -> portal not mounted.
	if len(mountedStates) != 1 || mountedStates[0] {
		t.Fatalf("expected initial Effect run with mounted=false, got %v", mountedStates)
	}

	// Flip openSig -> true: UI Watch MUST mount portal & bind inputRef BEFORE Effect runs!
	openSig.Set(true)
	app.Flush()

	if missingOnOpen {
		t.Fatal("Effect ran BEFORE @if UI Watch mounted <Portal><LineEdit ref>! (Flush order inverted)")
	}
	if effectOpenRuns != 1 {
		t.Fatalf("expected Effect to run once when openSig became true, got %d", effectOpenRuns)
	}
	inpID := app.Host.MustFind("portal-search-input")
	if !app.Host.HasFocus(inpID) {
		t.Fatal("expected portal LineEdit focused on the exact frame openSig flipped true")
	}

	// Flip openSig -> false: portal unmounts -> ClearIfNode clears inputRef -> Effect sees ok=false!
	openSig.Set(false)
	app.Flush()

	if _, ok := inputRef.Get(); ok {
		t.Fatal("expected inputRef cleared on @if unmount")
	}
	if !mountedStates[len(mountedStates)-1] == false {
		t.Fatalf("expected final Effect observation mounted=false, got %v", mountedStates)
	}
}

// Step 2 Acid Test 2:
// Verifies ClearIfNode stale-unmount safety (an old node unmounting after a Ref was
// rebound to a newer NodeID MUST NOT clear the new handle) and 0-alloc imperative Ref ops.
func TestRefClearIfNodeStaleSafetyAndZeroAllocImperative(t *testing.T) {
	host := NewHost()
	var ref runtime.Ref[runtime.ControlHandle]

	n1 := host.CreateNode(schema.LineEdit)
	n2 := host.CreateNode(schema.LineEdit)
	h1 := runtime.NewControlHandle(host, n1)
	h2 := runtime.NewControlHandle(host, n2)

	// Simulate BindControlRef on n1, then rebind to n2 BEFORE n1's delayed teardown fires.
	ref.Set(h1)
	ref.ClearIfNode(n1)
	if _, ok := ref.Get(); ok {
		t.Fatal("expected Clear when nodeID=0")
	}

	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		id1 := m.ElemBegin(schema.LineEdit)
		m.BindControlRef(&ref, id1)
		m.ElemEnd()

		id2 := m.ElemBegin(schema.LineEdit)
		m.BindControlRef(&ref, id2)
		m.ElemEnd()

		// Simulate out-of-order stale ClearIfNode(id1): MUST preserve id2!
		ref.ClearIfNode(id1)
		if got := ref.Must().NodeID(); got != id2 {
			t.Fatalf("stale ClearIfNode(%d) wiped rebound handle %d!", id1, got)
		}
	}))
	app.Destroy()
	if _, ok := ref.Get(); ok {
		t.Fatal("expected ref cleared after final owner unmount")
	}

	// Imperative (untracked) Ref operations must allocate 0 bytes on the heap.
	var impRef runtime.Ref[runtime.ControlHandle]
	allocs := testing.AllocsPerRun(100, func() {
		impRef.Set(h2)
		if got, ok := impRef.Get(); !ok || got.NodeID() != n2 {
			t.Fatal("unexpected Get")
		}
		impRef.Clear()
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on imperative Ref, got %v", allocs)
	}
}

// Step 2 Acid Test 3:
// Verifies NG0103 infinite UI Watch <-> Effect cycle circuit breaker:
// (A) Panics with *runtime.FlushCycleError listing oscillating block paths when unprotected;
// (B) Trips enclosing ErrorBoundary cleanly (destroying the runaway Effect and rendering Fallback)
// without crashing the application or wedging healthy siblings!
func TestFlushCycleCircuitBreakerNG0103AndErrorBoundaryIsolation(t *testing.T) {
	t.Run("UnprotectedRootCyclePanicsWithFlushCycleErrorAndPaths", func(t *testing.T) {
		srt := signals.NewRuntime(signals.RuntimeOptions{Scheduler: func(func()) {}})
		sigUI := srt.NewSignal(0)
		sigFx := srt.NewSignal(0)
		armed := false

		host := NewHost()
		rootRef := runtime.MountRoot(
			srt,
			host,
			host.RootID(),
			runtime.ViewFunc(func(m *runtime.Assembler) {
				m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "Oscillator"}, runtime.Mods{}, func(c *runtime.Ctx) {
					c.Effect("pingPong", func() {
						v := sigFx.Get()
						if armed {
							srt.UntrackDo(func() { sigUI.Set(v + 1) })
						}
					})
				}, func(_ *runtime.Ctx) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						lid := m.ElemBegin(schema.Label)
						runtime.BindProp(m, lid, schema.PropText, runtime.Fn(func() string {
							v := sigUI.Get()
							if armed {
								srt.UntrackDo(func() { sigFx.Set(v + 1) }) //gx:ignore GX1002 -- intentional NG0103 cycle test
							}
							return fmt.Sprintf("%d", v)
						}))
						m.ElemEnd()
					})
				})
			}),
			runtime.WithMaxFlushIterations(25),
		)
		defer rootRef.Destroy()

		var caught error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					if err, ok := rec.(error); ok {
						caught = err
					} else {
						t.Fatalf("expected error panic, got %T: %v", rec, rec)
					}
				}
			}()
			armed = true
			sigUI.Set(1)
			rootRef.Flush()
		}()

		var cycleErr *runtime.FlushCycleError
		if !errors.As(caught, &cycleErr) {
			t.Fatalf("expected *runtime.FlushCycleError, got %T: %v", caught, caught)
		}
		if cycleErr.Iterations != 25 || !strings.Contains(cycleErr.Error(), "NG0103") || !strings.Contains(cycleErr.Error(), "Root > Oscillator") {
			t.Fatalf("unexpected FlushCycleError diagnostic: %v", cycleErr)
		}
	})

	t.Run("ErrorBoundaryIsolatesRunawayCycleAndRecoversOnReset", func(t *testing.T) {
		srt := signals.NewRuntime()
		sigUI := srt.NewSignal(0)
		sigFx := srt.NewSignal(0)
		armed := false
		siblingClicks := 0
		var resetFn func()

		app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
			m.ElemBegin(schema.HBox)
			sib := m.ElemBegin(schema.Button)
			m.Host().SetTestID(sib, "healthy-btn")
			runtime.OnAction(m, sib, schema.EvClick, func() { siblingClicks++ })
			m.ElemEnd()

			m.MountErrorBoundary(
				runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "RunawayChild"}, runtime.Mods{}, func(c *runtime.Ctx) {
						c.Effect("runawayFx", func() {
							v := sigFx.Get()
							if armed {
								srt.UntrackDo(func() { sigUI.Set(v + 1) })
							}
						})
					}, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							lid := m.ElemBegin(schema.Label)
							m.Host().SetTestID(lid, "runaway-lbl")
							runtime.BindProp(m, lid, schema.PropText, runtime.Fn(func() string {
								v := sigUI.Get()
								if armed {
									srt.UntrackDo(func() { sigFx.Set(v + 1) }) //gx:ignore GX1002 -- intentional NG0103 cycle test
								}
								return fmt.Sprintf("v=%d", v)
							}))
							m.ElemEnd()
						})
					})
				}),
				func(err any, reset func()) runtime.View {
					resetFn = reset
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						fid := m.ElemBegin(schema.Label)
						m.Host().SetTestID(fid, "cycle-fallback")
						runtime.SetStatic(m, fid, schema.PropText, fmt.Sprint(err))
						m.ElemEnd()
					})
				},
				nil,
			)
			m.ElemEnd()
		}))
		defer app.Destroy()

		// Trigger runaway loop inside ErrorBoundary -> MUST NOT panic, MUST isolate to Fallback!
		armed = true
		sigUI.Set(1)
		app.Flush()

		fbID := app.Host.MustFind("cycle-fallback")
		if !strings.Contains(app.Host.TextOf(fbID), "NG0103") || !strings.Contains(app.Host.TextOf(fbID), "RunawayChild") {
			t.Fatalf("expected NG0103 fallback with RunawayChild path, got %q", app.Host.TextOf(fbID))
		}

		// Healthy sibling outside ErrorBoundary stays 100% responsive, and subsequent Flushes are quiescent!
		app.Host.Click(app.Host.MustFind("healthy-btn"))
		app.Flush()
		if siblingClicks != 1 {
			t.Fatalf("expected healthy sibling clickable, got %d", siblingClicks)
		}

		// Disarm bug and reset ErrorBoundary -> primary widget mounts cleanly again!
		armed = false
		resetFn()
		if _, ok := app.Host.FindByTestID("runaway-lbl"); !ok {
			t.Fatal("expected primary widget recovered after reset()")
		}
	})
}
