package gxtest

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// Step 3 Acid Test 1:
// Verifies that panics inside @Click / @Event and two-way BindModel callbacks are
// isolated by an enclosing ErrorBoundary (immediately force-freeing any open <Portal>
// overlays and rendering Fallback with reset() recovery), or routed to WithErrorHandler
// when outside any ErrorBoundary.
func TestEventAndModelPanicsIsolatedByErrorBoundaryAndGlobalHandler(t *testing.T) {
	t.Run("ClickAndModelPanicInsideErrorBoundaryWithOpenPortal", func(t *testing.T) {
		srt := signals.NewRuntime()
		crashOnClick := true
		crashOnInput := false
		siblingClicks := 0
		var resetFn func()

		app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
			m.ElemBegin(schema.HBox)
			sib := m.ElemBegin(schema.Button)
			m.Host().SetTestID(sib, "healthy-sib")
			runtime.OnAction(m, sib, schema.EvClick, func() { siblingClicks++ })
			m.ElemEnd()

			m.MountErrorBoundary(
				runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountPortal("popover", runtime.ViewFunc(func(m *runtime.Assembler) {
						pid := m.ElemBegin(schema.Panel)
						m.Host().SetTestID(pid, "click-fault-portal")
						m.ElemEnd()
					}), anim.Transition{Leave: anim.Fade(250 * time.Millisecond).Leave})

					btn := m.ElemBegin(schema.Button)
					m.Host().SetTestID(btn, "boom-btn")
					runtime.OnAction(m, btn, schema.EvClick, func() {
						if crashOnClick {
							panic("click-callback-boom")
						}
					})
					m.ElemEnd()

					inp := m.ElemBegin(schema.LineEdit)
					m.Host().SetTestID(inp, "boom-input")
					runtime.BindModel(m, inp, schema.ModelText, runtime.Controlled(runtime.V("ok"), func(next string) {
						if crashOnInput {
							panic("model-write-boom:" + next)
						}
					}))
					m.ElemEnd()
				}),
				func(err any, reset func()) runtime.View {
					resetFn = reset
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						fid := m.ElemBegin(schema.Label)
						m.Host().SetTestID(fid, "ev-fallback")
						runtime.SetStatic(m, fid, schema.PropText, fmt.Sprint(err))
						m.ElemEnd()
					})
				},
				nil,
			)
			m.ElemEnd()
		}))
		defer app.Destroy()

		if len(app.Host.ChildrenOf(app.Host.OverlayID())) != 1 {
			t.Fatal("expected 1 open portal before click crash")
		}

		// 1. Trigger @Click panic -> MUST NOT escape Host.Click, MUST immediately free portal and show fallback!
		app.Host.Click(app.Host.MustFind("boom-btn"))
		if gotOverlay := len(app.Host.ChildrenOf(app.Host.OverlayID())); gotOverlay != 0 {
			t.Fatalf("expected 0 leaked portals after @Click panic, got %d", gotOverlay)
		}
		fb := app.Host.MustFind("ev-fallback")
		if !strings.Contains(app.Host.TextOf(fb), "click-callback-boom") {
			t.Fatalf("unexpected fallback message: %q", app.Host.TextOf(fb))
		}

		// Sibling outside ErrorBoundary remains healthy.
		app.Host.Click(app.Host.MustFind("healthy-sib"))
		if siblingClicks != 1 {
			t.Fatalf("expected healthy sibling click=1, got %d", siblingClicks)
		}

		// 2. Recover via reset(), then test BindModel write callback panic isolation!
		crashOnClick = false
		crashOnInput = true
		resetFn()
		app.Host.Click(app.Host.MustFind("boom-btn")) // now safe
		app.Host.TypeText(app.Host.MustFind("boom-input"), "bad")
		fb2 := app.Host.MustFind("ev-fallback")
		if !strings.Contains(app.Host.TextOf(fb2), "model-write-boom:bad") {
			t.Fatalf("expected BindModel panic caught by ErrorBoundary, got %q", app.Host.TextOf(fb2))
		}
	})

	t.Run("GlobalWithErrorHandlerCatchesUncaughtEventAndWatchPanicsAndFlushesToastSignal", func(t *testing.T) {
		srt := signals.NewRuntime(signals.RuntimeOptions{Scheduler: func(func()) {}})
		host := NewHost()
		var stackLen int
		toastSig := srt.NewSignal("none")
		badWatchSig := srt.NewSignal(false)

		rootRef := runtime.MountRoot(
			srt,
			host,
			host.RootID(),
			runtime.ViewFunc(func(m *runtime.Assembler) {
				m.ElemBegin(schema.VBox)
				toast := m.ElemBegin(schema.Label)
				m.Host().SetTestID(toast, "global-err-toast")
				runtime.BindProp(m, toast, schema.PropText, runtime.S[string](toastSig))
				m.ElemEnd()

				watchLbl := m.ElemBegin(schema.Label)
				runtime.BindProp(m, watchLbl, schema.PropText, runtime.Fn(func() string {
					if badWatchSig.Get() {
						panic("root-watch-boom")
					}
					return "ok"
				}))
				m.ElemEnd()

				btn := m.ElemBegin(schema.Button)
				m.Host().SetTestID(btn, "global-boom-btn")
				runtime.OnAction(m, btn, schema.EvClick, func() {
					panic("root-handler-boom")
				})
				m.ElemEnd()
				m.ElemEnd()
			}),
			runtime.WithErrorHandler(func(err any, stack []byte) {
				stackLen = len(stack)
				toastSig.Set(fmt.Sprintf("ERR:%v", err))
			}),
		)
		defer rootRef.Destroy()

		// 1) Event panic routed to WithErrorHandler and immediately flushes toastSig UI update!
		host.Click(host.MustFind("global-boom-btn"))
		if got := host.TextOf(host.MustFind("global-err-toast")); got != "ERR:root-handler-boom" || stackLen == 0 {
			t.Fatalf("expected WithErrorHandler to catch event panic & flush toast UI, got text=%q stackLen=%d", got, stackLen)
		}

		// 2) Watch refresh panic routed to WithErrorHandler (1:1 with Angular refreshView -> handleError)!
		stackLen = 0
		badWatchSig.Set(true)
		rootRef.Flush()
		rootRef.Flush()
		if got := host.TextOf(host.MustFind("global-err-toast")); got != "ERR:root-watch-boom" || stackLen == 0 {
			t.Fatalf("expected WithErrorHandler to catch watch panic, got text=%q stackLen=%d", got, stackLen)
		}
	})

	t.Run("DestroyedBlockIgnoresSynchronousTeardownAndStaleEvents", func(t *testing.T) {
		srt := signals.NewRuntime()
		showInput := srt.NewSignal(true)
		staleEventCalls := 0
		var inputID runtime.NodeID

		app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountConditional([]runtime.CondClause{{
				Cond: runtime.S[bool](showInput),
				Render: runtime.ViewFunc(func(m *runtime.Assembler) {
					inputID = m.ElemBegin(schema.LineEdit)
					runtime.On(m, inputID, schema.EvFocusChange, func(bool) { staleEventCalls++ })
					runtime.BindModel(m, inputID, schema.ModelText, runtime.Controlled(runtime.V("hi"), func(string) {
						staleEventCalls++
					}))
					m.ElemEnd()
				}),
			}}, nil, anim.Transition{Leave: anim.Fade(200 * time.Millisecond).Leave})
		}))
		defer app.Destroy()

		// Unmount branch with active leave-transition hold so host node still exists temporarily,
		// while owning BlockHead is already flagDestroyed (mirrors Angular wrapListener isDestroyed(lView)).
		showInput.Set(false)
		app.Flush()

		app.Host.Focus(inputID)
		app.Host.Blur(inputID)
		app.Host.TypeText(inputID, "stale-after-destroy")
		if staleEventCalls != 0 {
			t.Fatalf("destroyed block must ignore stale/teardown events, got %d calls", staleEventCalls)
		}
	})
}

type floatWriteCounterHost struct {
	*Host
	floatWrites int
	lastFloat   float64
}

func (f *floatWriteCounterHost) SetFloat(id runtime.NodeID, prop runtime.PropID, val float64) {
	f.floatWrites++
	f.lastFloat = val
	f.Host.SetFloat(id, prop, val)
}

// Step 3 Acid Test 2:
// Verifies EqFloat64(NaN, NaN) == true short-circuits redundant SetFloat host calls
// when sibling bindings in the same component block re-run while a ratio is 0.0 / 0.0.
func TestEqFloat64NaNShortCircuitsRedundantHostWrites(t *testing.T) {
	srt := signals.NewRuntime(signals.RuntimeOptions{Scheduler: func(func()) {}})
	baseHost := NewHost()
	host := &floatWriteCounterHost{Host: baseHost}

	tickSig := srt.NewSignal(1)
	doneSig := srt.NewSignal(0.0)
	totalSig := srt.NewSignal(0.0)

	rootRef := runtime.MountRoot(srt, host, host.RootID(), runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "TankCard"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				lbl := m.ElemBegin(schema.Label)
				runtime.BindProp(m, lbl, schema.PropText, runtime.Fn(func() string {
					return fmt.Sprintf("tick-%d", tickSig.Get())
				}))
				m.ElemEnd()

				bar := m.ElemBegin(schema.ProgressBar)
				runtime.BindProp(m, bar, schema.PropValue, runtime.Fn(func() float64 {
					return doneSig.Get() / totalSig.Get() // 0.0 / 0.0 == NaN initially!
				}))
				m.ElemEnd()
			})
		})
	}))
	defer rootRef.Destroy()

	// Initial mount writes NaN once.
	if host.floatWrites != 1 || !math.IsNaN(host.lastFloat) {
		t.Fatalf("expected 1 initial NaN write, writes=%d val=%v", host.floatWrites, host.lastFloat)
	}

	// Update sibling tickSig 10 times while ratio remains 0.0 / 0.0 (NaN):
	// EqFloat64(NaN, NaN) MUST short-circuit all 10 flushes (0 extra SetFloat calls!).
	for i := 2; i <= 11; i++ {
		tickSig.Set(i)
		rootRef.Flush()
	}
	if host.floatWrites != 1 {
		t.Fatalf("NaN != NaN leaked %d redundant SetFloat calls (want 1 total)!", host.floatWrites)
	}

	// Transition from NaN -> 0.75 writes once.
	doneSig.Set(75)
	totalSig.Set(100)
	rootRef.Flush()
	if host.floatWrites != 2 || host.lastFloat != 0.75 {
		t.Fatalf("expected transition from NaN -> 0.75 to write once, writes=%d val=%v", host.floatWrites, host.lastFloat)
	}
}

// Step 3 Acid Test 3:
// Verifies applyEffectiveHidden snapshots sibling blocks before running deferred unhide
// watches so a child unmounting/mutating siblings during unhide never skips trailing siblings.
func TestUnhideSiblingUnmountDoesNotSkipTrailingSiblings(t *testing.T) {
	srt := signals.NewRuntime()
	hiddenSig := srt.NewSignal(false)
	showMiddleSig := srt.NewSignal(true)
	labelTextSig := srt.NewSignal("v1")

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(
			&runtime.TView{Kind: "Comp", Name: "TabPane"},
			runtime.Mods{Hidden: runtime.S[bool](hiddenSig)},
			nil,
			func(_ *runtime.Ctx) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					m.ElemBegin(schema.VBox)
					// Sibling A
					a := m.ElemBegin(schema.Label)
					m.Host().SetTestID(a, "sib-a")
					runtime.BindProp(m, a, schema.PropText, runtime.S[string](labelTextSig))
					m.ElemEnd()

					// Sibling B (@if unmounts its branch child during unhide!)
					m.MountConditional([]runtime.CondClause{{
						Cond: runtime.S[bool](showMiddleSig),
						Render: runtime.ViewFunc(func(m *runtime.Assembler) {
							b := m.ElemBegin(schema.Label)
							m.Host().SetTestID(b, "sib-b")
							m.ElemEnd()
						}),
					}}, nil, anim.Transition{})

					// Sibling C (trailing child block that MUST still unhide and flush!)
					m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "TrailingChild"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							c := m.ElemBegin(schema.Label)
							m.Host().SetTestID(c, "sib-c")
							runtime.BindProp(m, c, schema.PropText, runtime.S[string](labelTextSig))
							m.ElemEnd()
						})
					})
					m.ElemEnd()
				})
			},
		)
	}))
	defer app.Destroy()

	// Hide TabPane while sib-b is mounted, mutate both signals while hidden, then unhide!
	hiddenSig.Set(true)
	app.Flush()
	showMiddleSig.Set(false)
	labelTextSig.Set("v2-synced")
	app.Flush()

	hiddenSig.Set(false)
	app.Flush()

	if _, stillMounted := app.Host.FindByTestID("sib-b"); stillMounted {
		t.Fatal("expected sib-b unmounted upon unhide")
	}
	if gotA := app.Host.TextOf(app.Host.MustFind("sib-a")); gotA != "v2-synced" {
		t.Fatalf("expected sib-a synced to v2-synced, got %q", gotA)
	}
	sibC := app.Host.MustFind("sib-c")
	if !app.Host.Node(sibC).Visible || app.Host.TextOf(sibC) != "v2-synced" {
		t.Fatalf("trailing sibling sib-c skipped during unhide! visible=%v text=%q", app.Host.Node(sibC).Visible, app.Host.TextOf(sibC))
	}
}
