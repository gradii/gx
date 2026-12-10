package gxtest

import (
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

var testStaticBadgeTView = runtime.TView{
	Type: runtime.TViewComponent,
	Kind: "Comp",
	Name: "StaticBadge",
	File: "badge.gx",
	Line: 7,
}

type testStaticBadgeBlock struct {
	runtime.BlockHead
	n0 runtime.NodeID
}

// Step 5 Acid Test 1:
// Hard-asserts BlockHead 64-bit memory footprint <= 120 bytes (104 bytes on 64-bit,
// down 50% from the 208-byte baseline / 224-byte pre-Step-5 struct).
func TestBlockHeadMemoryFootprintAndSharedTViewIdentity(t *testing.T) {
	sz := unsafe.Sizeof(runtime.BlockHead{})
	t.Logf("unsafe.Sizeof(runtime.BlockHead{}) = %d bytes", sz)
	if unsafe.Sizeof(uintptr(0)) == 8 && sz > 120 {
		t.Fatalf("BlockHead memory budget exceeded: got %d bytes, want <= 120 bytes", sz)
	}

	var blocks [32]testStaticBadgeBlock
	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		for i := range blocks {
			b := &blocks[i]
			m.EnterAOT(&b.BlockHead, &testStaticBadgeTView, runtime.Mods{}, nil)
			b.n0 = m.ElemBegin(schema.Label)
			runtime.SetStatic(m, b.n0, schema.PropText, "badge")
			m.ElemEnd()
			m.LeaveAOT()
		}
		m.ElemEnd()
	}))
	defer app.Destroy()

	for i := range blocks {
		if blocks[i].TView() != &testStaticBadgeTView {
			t.Fatalf("block %d did not share static *TView pointer", i)
		}
	}
	if got := blocks[0].Path(); got != "Root > StaticBadge" {
		t.Fatalf("unexpected TView-backed Path(): got %q, want %q", got, "Root > StaticBadge")
	}
}

// Step 5 Acid Test 2:
// Verifies EnterAOT / EnterAOTSub / LeaveAOT across deep nesting (> inline aotBuf[8]),
// lazy blockHooks (OnMount / OnShow / OnHide), initially-hidden suspension before WatchBlock,
// and external u.Mods.Transition.Leave hold on AOT components.
func TestEnterAOTDeepStackLazyHooksInitialHiddenAndLeaveTransition(t *testing.T) {
	srt := signals.NewRuntime()
	hiddenSig := srt.NewSignal(true)
	textSig := srt.NewSignal("v1")
	showSubSig := srt.NewSignal(true)

	var (
		watchRuns int
		mounted   int
		shown     int
		hiddenCnt int
	)

	var mountRecursive func(depth int) runtime.View
	mountRecursive = func(depth int) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			var b testStaticBadgeBlock
			if depth < 12 {
				m.EnterAOT(&b.BlockHead, &testStaticBadgeTView, runtime.Mods{}, nil)
				b.n0 = m.ElemBegin(schema.VBox)
				mountRecursive(depth + 1).Mount(m)
				m.ElemEnd()
				m.LeaveAOT()
				return
			}

			// Leaf AOT component inside @if at depth 12: exercises upfront Mods (Hidden + TestID + Leave) + lazy hooks!
			m.MountConditional([]runtime.CondClause{{
				Cond: runtime.S[bool](showSubSig),
				Render: runtime.ViewFunc(func(m *runtime.Assembler) {
					var leaf testStaticBadgeBlock
					m.EnterAOT(
						&leaf.BlockHead,
						&testStaticBadgeTView,
						runtime.Mods{
							TestID:     "deep-aot-leaf",
							Hidden:     runtime.S[bool](hiddenSig),
							Transition: anim.Transition{Leave: anim.Fade(150 * time.Millisecond).Leave},
						},
						func(c *runtime.Ctx) {
							c.OnMount(func() { mounted++ })
							c.OnShow(func() { shown++ })
							c.OnHide(func() { hiddenCnt++ })
						},
					)
					leaf.n0 = m.ElemBegin(schema.Label)
					m.ElemEnd()
					m.WatchBlock(&leaf.BlockHead, false, func() {
						watchRuns++
						m.Host().SetString(leaf.n0, schema.PropText.ID, textSig.Get())
					})
					m.LeaveAOT()
				}),
			}}, nil, anim.Transition{})
		})
	}

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		box := m.ElemBegin(schema.VBox)
		m.Host().SetTestID(box, "outer-box")
		mountRecursive(0).Mount(m)
		m.ElemEnd()
	}))
	defer app.Destroy()

	if mounted != 1 {
		t.Fatalf("expected lazy OnMount fired once, got %d", mounted)
	}
	// Because WatchBlock applies pending EnterAOT extMods BEFORE attachWatch,
	// mounting with hiddenSig=true suspends even the initial WatchBlock pass (0 runs)!
	if watchRuns != 0 {
		t.Fatalf("expected initially-hidden EnterAOT WatchBlock to run 0 times while hidden, got %d", watchRuns)
	}

	textSig.Set("v2-while-hidden")
	app.Flush()
	if watchRuns != 0 {
		t.Fatalf("expected 0 WatchBlock runs while hidden, got %d", watchRuns)
	}

	// Unhide -> flushes WatchBlock once and fires lazy OnShow!
	hiddenSig.Set(false)
	app.Flush()
	if watchRuns != 1 || shown != 1 {
		t.Fatalf("expected watchRuns=1 shown=1 after unhide, got watchRuns=%d shown=%d", watchRuns, shown)
	}
	leafID := app.Host.MustFind("deep-aot-leaf")
	if got := app.Host.TextOf(leafID); got != "v2-while-hidden" {
		t.Fatalf("expected synced text v2-while-hidden, got %q", got)
	}

	// Hide again -> fires lazy OnHide once (initial birth hidden=true does not spuriously fire OnHide)!
	hiddenSig.Set(true)
	app.Flush()
	if hiddenCnt != 1 {
		t.Fatalf("expected hiddenCnt=1, got %d", hiddenCnt)
	}
	hiddenSig.Set(false)
	app.Flush()

	// Unmount conditional branch -> EnterAOT upfront Mods.Transition.Leave holds physical node for 150ms!
	showSubSig.Set(false)
	app.Flush()
	if _, stillHeld := app.Host.FindByTestID("deep-aot-leaf"); !stillHeld {
		t.Fatal("expected EnterAOT upfront Mods.Transition.Leave to hold node during 150ms leave transition")
	}
	app.AdvanceClock(160 * time.Millisecond)
	if _, stillHeld := app.Host.FindByTestID("deep-aot-leaf"); stillHeld {
		t.Fatal("expected node removed after 150ms leave transition completed")
	}
}

// Step 5 Acid Test 3:
// Verifies shared immutable *TView descriptors are 100% data-race-free across concurrent Trees.
func TestSharedTViewConcurrentTreesRaceSafe(t *testing.T) {
	cls := style.NewClass("shared-cls", style.PaddingAll(4))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			srt := signals.NewRuntime()
			flagSig := srt.NewSignal(true)
			listSig := srt.NewSignal([]int{1, 2, 3}, signals.SignalOptions[[]int]{
				Equal: runtime.AlwaysUpdate[[]int],
			})
			app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
				var b testStaticBadgeBlock
				m.EnterAOT(&b.BlockHead, &testStaticBadgeTView, runtime.Mods{Classes: []*style.Class{cls}}, nil)
				b.n0 = m.ElemBegin(schema.VBox)
				m.MountConditional([]runtime.CondClause{{
					Cond: runtime.S[bool](flagSig),
					Render: runtime.ViewFunc(func(m *runtime.Assembler) {
						var sb runtime.BlockHead
						m.EnterAOTSub(&sb, &runtime.TViewBranch)
						runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
							Items: runtime.S[[]int](listSig),
							KeyFn: func(v int) int { return v },
							Row: func(r *runtime.RowCtx[int, int]) runtime.View {
								return runtime.ViewFunc(func(m *runtime.Assembler) {
									id := m.ElemBegin(schema.Label)
									runtime.BindProp(m, id, schema.PropScrollX, r.ItemIn())
									m.ElemEnd()
								})
							},
						})
						m.LeaveAOT()
					}),
				}}, nil, anim.Transition{})
				m.ElemEnd()
				m.LeaveAOT()
			}))
			listSig.Set([]int{3, 1, 2})
			app.Flush()
			flagSig.Set(false)
			app.Flush()
			_ = app.Root.DumpTree()
			app.Destroy()
		}()
	}
	wg.Wait()
}

// Step 5 Acid Test 4 (from deep review):
// Verifies that if an AOT component panics MID-ASSEMBLY (after EnterAOT and ElemBegin,
// before ElemEnd and LeaveAOT) inside an ErrorBoundary, Tree.leaveSubtree cleanly unwinds
// the shared Assembler's aotStack/elemStack/rootNodes so Fallback and trailing siblings
// on the outer frame mount with zero stack corruption.
func TestMidEnterAOTPanicInsideErrorBoundaryUnwindsSharedAssemblerCleanly(t *testing.T) {
	shouldCrash := true
	var resetFn func()

	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		var outer testStaticBadgeBlock
		m.EnterAOT(&outer.BlockHead, &testStaticBadgeTView, runtime.Mods{TestID: "outer-survivor"}, nil)
		outer.n0 = m.ElemBegin(schema.VBox)

		m.MountErrorBoundary(
			runtime.ViewFunc(func(m *runtime.Assembler) {
				var broken testStaticBadgeBlock
				m.EnterAOT(&broken.BlockHead, &testStaticBadgeTView, runtime.Mods{}, nil)
				broken.n0 = m.ElemBegin(schema.HBox)
				if shouldCrash {
					panic("mid-enter-aot-boom")
				}
				m.ElemEnd()
				m.LeaveAOT()
			}),
			func(_ any, reset func()) runtime.View {
				resetFn = reset
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					var fb testStaticBadgeBlock
					m.EnterAOT(&fb.BlockHead, &testStaticBadgeTView, runtime.Mods{TestID: "aot-fallback"}, nil)
					fb.n0 = m.ElemBegin(schema.Label)
					runtime.SetStatic(m, fb.n0, schema.PropText, "recovered")
					m.ElemEnd()
					m.LeaveAOT()
				})
			},
			nil,
		)

		// Trailing sibling on outer's shared Assembler MUST mount & close cleanly!
		var trailing testStaticBadgeBlock
		m.EnterAOT(&trailing.BlockHead, &testStaticBadgeTView, runtime.Mods{TestID: "trailing-survivor"}, nil)
		trailing.n0 = m.ElemBegin(schema.Label)
		runtime.SetStatic(m, trailing.n0, schema.PropText, "alive")
		m.ElemEnd()
		m.LeaveAOT()

		m.ElemEnd()
		m.LeaveAOT()
	}))
	defer app.Destroy()

	if _, ok := app.Host.FindByTestID("outer-survivor"); !ok {
		t.Fatal("expected outer-survivor intact after inner mid-EnterAOT panic")
	}
	if got := app.Host.TextOf(app.Host.MustFind("aot-fallback")); got != "recovered" {
		t.Fatalf("expected aot-fallback=recovered, got %q", got)
	}
	if got := app.Host.TextOf(app.Host.MustFind("trailing-survivor")); got != "alive" {
		t.Fatalf("expected trailing-survivor=alive, got %q", got)
	}

	shouldCrash = false
	resetFn()
	if _, ok := app.Host.FindByTestID("aot-fallback"); ok {
		t.Fatal("expected fallback replaced by primary after reset()")
	}
}

// Step 5 Acid Test 5 (Birth Deep Suspension — /grill-me Decision 2):
// Verifies that mounting a component with hidden=true sets flagEffHidden AT ENTRY before
// children mount, so BOTH the parent AND all descendant child components / @if / @for
// execute 0 initial Watches while hidden, and evaluate synchronously upon first unhide.
func TestBirthHiddenDeepSubtreeZeroInitialWatchesUntilUnhide(t *testing.T) {
	srt := signals.NewRuntime()
	hiddenSig := srt.NewSignal(true)
	labelSig := srt.NewSignal("hello")

	parentWatchRuns := 0
	childWatchRuns := 0
	ifCondRuns := 0
	forItemsRuns := 0

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		var parent testStaticBadgeBlock
		m.EnterAOT(&parent.BlockHead, &testStaticBadgeTView, runtime.Mods{Hidden: runtime.S[bool](hiddenSig)}, nil)
		parent.n0 = m.ElemBegin(schema.VBox)

		// Child DynamicBlock component
		m.MountDynamic(&testStaticBadgeTView, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				cid := m.ElemBegin(schema.Label)
				m.Host().SetTestID(cid, "birth-hidden-child")
				runtime.BindProp(m, cid, schema.PropText, runtime.Fn(func() string {
					childWatchRuns++
					return labelSig.Get()
				}))
				m.ElemEnd()
			})
		})

		// Nested @if
		m.MountConditional([]runtime.CondClause{{
			Cond: runtime.Fn(func() bool {
				ifCondRuns++
				return true
			}),
			Render: runtime.ViewFunc(func(m *runtime.Assembler) {
				bid := m.ElemBegin(schema.Label)
				m.Host().SetTestID(bid, "birth-hidden-if")
				m.ElemEnd()
			}),
		}}, nil, anim.Transition{})

		// Nested @for
		runtime.MountRepeater(m, runtime.RepeaterConfig[string, string]{
			Items: runtime.Fn(func() []string {
				forItemsRuns++
				return []string{"row-1"}
			}),
			KeyFn: func(s string) string { return s },
			Row: func(r *runtime.RowCtx[string, string]) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					rid := m.ElemBegin(schema.Label)
					m.Host().SetTestID(rid, "birth-hidden-row")
					runtime.SetStatic(m, rid, schema.PropText, r.Key())
					m.ElemEnd()
				})
			},
		})

		m.ElemEnd()
		m.WatchBlock(&parent.BlockHead, false, func() {
			parentWatchRuns++
		})
		m.LeaveAOT()
	}))
	defer app.Destroy()

	// ALL watches across parent, child component, @if, and @for MUST have 0 runs at birth!
	if parentWatchRuns != 0 || childWatchRuns != 0 || ifCondRuns != 0 || forItemsRuns != 0 {
		t.Fatalf("expected 0 initial watches across hidden subtree, got parent=%d child=%d if=%d for=%d",
			parentWatchRuns, childWatchRuns, ifCondRuns, forItemsRuns)
	}

	labelSig.Set("activated")
	app.Flush()
	if parentWatchRuns != 0 || childWatchRuns != 0 || ifCondRuns != 0 || forItemsRuns != 0 {
		t.Fatal("expected 0 watch runs while still hidden")
	}

	// Unhide -> evaluates parent + child + @if + @for watches synchronously before showing!
	hiddenSig.Set(false)
	app.Flush()
	if parentWatchRuns != 1 || childWatchRuns != 1 || ifCondRuns != 1 || forItemsRuns != 1 {
		t.Fatalf("expected 1 watch run each upon unhide, got parent=%d child=%d if=%d for=%d",
			parentWatchRuns, childWatchRuns, ifCondRuns, forItemsRuns)
	}
	if got := app.Host.TextOf(app.Host.MustFind("birth-hidden-child")); got != "activated" {
		t.Fatalf("expected child synced to 'activated', got %q", got)
	}
	if _, ok := app.Host.FindByTestID("birth-hidden-if"); !ok {
		t.Fatal("expected @if branch mounted upon unhide")
	}
	if _, ok := app.Host.FindByTestID("birth-hidden-row"); !ok {
		t.Fatal("expected @for row mounted upon unhide")
	}
}
