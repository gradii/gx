package gxtest

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// Sample AOT-shaped flat block component (verifying dual-track equivalence with DynamicBlock).
type aotPlayerRow struct {
	Name  rt.In[string]
	Ping  rt.In[int]
	Ready rt.In[bool]
}

type aotPlayerRowBlock struct {
	rt.BlockHead
	n0, n1, n2, n3 rt.NodeID
	init           bool
	prev0          string
	prev1          int
	prev2          bool
}

func (p aotPlayerRow) Mount(m *rt.Assembler) {
	b := &aotPlayerRowBlock{}
	_, finish := m.InitAOTBlock(&b.BlockHead, rt.CompMeta{Kind: "Comp", Name: "AOTPlayerRow"}, nil)
	host := m.Host()

	b.n0 = m.ElemBegin(schema.HBox)
	rt.SetStatic(m, b.n0, schema.PropGap, 6)
	{
		b.n1 = m.ElemBegin(schema.Label)
		m.ElemEnd()
		b.n2 = m.ElemBegin(schema.Label)
		m.ElemEnd()
		b.n3 = m.ElemBegin(schema.CheckBox)
		rt.SetStatic(m, b.n3, schema.PropDisabled, true)
		m.ElemEnd()
	}
	m.ElemEnd()

	m.WatchBlock(&b.BlockHead, false, func() {
		v0 := p.Name.Get()
		v1 := p.Ping.Get()
		v2 := p.Ready.Get()
		if !b.init || v0 != b.prev0 {
			b.prev0 = v0
			host.SetString(b.n1, schema.PropText.ID, v0)
		}
		if !b.init || v1 != b.prev1 {
			b.prev1 = v1
			host.SetString(b.n2, schema.PropText.ID, fmt.Sprintf("%dms", v1))
		}
		if !b.init || v2 != b.prev2 {
			b.prev2 = v2
			host.SetBool(b.n3, schema.PropPressed.ID, v2)
		}
		b.init = true
	})
	finish()
}

func TestTopologicalParentFirstFlushPreventsChildNilDereference(t *testing.T) {
	type User struct{ Name string }
	srt := signals.NewRuntime()
	userSig := srt.NewSignal[*User](&User{Name: "Ada"})
	tickSig := srt.NewSignal(1)

	childEvaluationsOnNil := 0
	view := rt.ViewFunc(func(m *rt.Assembler) {
		m.MountConditional([]rt.CondClause{
			{
				Cond: rt.Fn(func() bool { return userSig.Get() != nil }),
				Render: rt.ViewFunc(func(m *rt.Assembler) {
					m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "UserDetail"}, rt.Mods{}, nil, func(_ *rt.Ctx) rt.View {
						return rt.ViewFunc(func(m *rt.Assembler) {
							id := m.ElemBegin(schema.Label)
							rt.BindProp(m, id, schema.PropText, rt.Fn(func() string {
								u := userSig.Get()
								_ = tickSig.Get()
								if u == nil {
									childEvaluationsOnNil++
									panic("child evaluated after parent @if turned false!")
								}
								return u.Name
							}))
							m.ElemEnd()
						})
					})
				}),
			},
		}, nil, anim.Transition{})
	})

	app := MountWithRuntime(srt, view)
	// Flip both tickSig (marking child dirty) AND userSig = nil (unmounting parent @if) in the same frame!
	tickSig.Set(2)
	userSig.Set(nil)
	app.Flush()

	if childEvaluationsOnNil != 0 {
		t.Fatalf("expected 0 child evaluations on nil, got %d", childEvaluationsOnNil)
	}
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("expected 0 live nodes after conditional unmount, got %d", app.Host.LiveNodes())
	}
}

func TestHiddenZeroCPUSuspensionAndPreShowSync(t *testing.T) {
	srt := signals.NewRuntime()
	hiddenSig := srt.NewSignal(false)
	textSig := srt.NewSignal("v1")
	getterCalls := 0

	view := rt.ViewFunc(func(m *rt.Assembler) {
		m.MountDynamic(
			rt.CompMeta{Kind: "Comp", Name: "Drawer"},
			rt.Mods{Hidden: rt.S[bool](hiddenSig), TestID: "drawer"},
			nil,
			func(_ *rt.Ctx) rt.View {
				return rt.ViewFunc(func(m *rt.Assembler) {
					id := m.ElemBegin(schema.Label)
					m.Host().SetTestID(id, "lbl")
					rt.BindProp(m, id, schema.PropText, rt.Fn(func() string {
						getterCalls++
						return textSig.Get()
					}))
					m.ElemEnd()
				})
			},
		)
	})

	app := MountWithRuntime(srt, view)
	lblID := app.Host.MustFind("lbl")
	if got := app.Host.TextOf(lblID); got != "v1" {
		t.Fatalf("initial text: got %q, want v1", got)
	}

	// Hide component -> cascades effHidden = true.
	hiddenSig.Set(true)
	app.Flush()
	callsBefore := getterCalls
	writesBefore := app.Host.PropWriteCount

	// Mutate textSig 20 times while hidden: MUST do 0 getter calls and 0 host writes!
	for i := 0; i < 20; i++ {
		textSig.Set(fmt.Sprintf("hidden-%d", i))
		app.Flush()
	}
	if getterCalls != callsBefore {
		t.Fatalf("expected 0 getter calls while hidden, delta=%d", getterCalls-callsBefore)
	}
	if app.Host.PropWriteCount != writesBefore {
		t.Fatalf("expected 0 host property writes while hidden, delta=%d", app.Host.PropWriteCount-writesBefore)
	}

	// Unhide -> flushes latest value "hidden-19" synchronously!
	hiddenSig.Set(false)
	app.Flush()
	if got := app.Host.TextOf(lblID); got != "hidden-19" {
		t.Fatalf("expected synced text hidden-19 upon unhide, got %q", got)
	}
	app.Destroy()
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("leaked %d nodes", app.Host.LiveNodes())
	}
}

type mockService struct {
	name      string
	destroyed bool
}

func (m *mockService) Destroy() { m.destroyed = true }

func TestHierarchicalDIThroughPortalAndSkipSelf(t *testing.T) {
	svcToken := rt.NewToken[*mockService]("test.Service")
	menuToken := rt.NewToken[string]("test.Menu")

	var (
		createdSvc      *mockService
		injectedInPopup *mockService
		outerParentMenu string
		innerParentMenu string
	)

	view := rt.ViewFunc(func(m *rt.Assembler) {
		m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "Page"}, rt.Mods{}, func(c *rt.Ctx) {
			svcToken.ProvideFactory(c, func(_ *rt.Ctx) *mockService {
				createdSvc = &mockService{name: " lazy-singleton "}
				return createdSvc
			})
			menuToken.Provide(c, "RootMenu")
			if p, ok := menuToken.TryInjectSkipSelf(c); ok {
				outerParentMenu = p
			}
		}, func(_ *rt.Ctx) rt.View {
			return rt.ViewFunc(func(m *rt.Assembler) {
				// Mount inside a Portal (physically under OverlayRoot, logically tethered to Page!).
				m.MountPortal("modal", rt.ViewFunc(func(m *rt.Assembler) {
					m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "SubMenuDialog"}, rt.Mods{}, func(c *rt.Ctx) {
						menuToken.Provide(c, "SubMenu")
						if p, ok := menuToken.TryInjectSkipSelf(c); ok {
							innerParentMenu = p
						}
						injectedInPopup = svcToken.Inject(c)
					}, func(_ *rt.Ctx) rt.View {
						return rt.ViewFunc(func(m *rt.Assembler) {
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
	// Verify modal physically mounted in OverlayID, NOT RootID!
	if len(app.Host.ChildrenOf(app.Host.OverlayID())) != 1 {
		t.Fatalf("expected 1 physical node in OverlayRoot, got %d", len(app.Host.ChildrenOf(app.Host.OverlayID())))
	}
	// Kite-string guarantee: destroying Page MUST destroy the portaled modal AND call mockService.Destroy()!
	app.Destroy()
	if !createdSvc.destroyed {
		t.Fatal("expected ProvideFactory service Destroy() called on unmount")
	}
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("zombie portal leak: %d nodes remaining", app.Host.LiveNodes())
	}
}

func TestTwoWayModelCJKIMECompositionGuardAndKeyReset(t *testing.T) {
	srt := signals.NewRuntime()
	querySig := srt.NewSignal("init")
	entityKey := srt.NewSignal(101)
	mountCounter := 0

	view := rt.ViewFunc(func(m *rt.Assembler) {
		rt.MountKeyed(m, rt.S[int](entityKey), func(_ int) rt.View {
			return rt.ViewFunc(func(m *rt.Assembler) {
				m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "Editor"}, rt.Mods{}, func(_ *rt.Ctx) {
					mountCounter++
				}, func(_ *rt.Ctx) rt.View {
					return rt.ViewFunc(func(m *rt.Assembler) {
						id := m.ElemBegin(schema.LineEdit)
						m.Host().SetTestID(id, "edit")
						rt.BindModel(m, id, schema.ModelText, rt.Bind[string](querySig))
						m.ElemEnd()
					})
				})
			})
		}, anim.Transition{})
	})

	app := MountWithRuntime(srt, view)
	editID := app.Host.MustFind("edit")
	app.Host.Focus(editID)

	// Start CJK IME pre-edit ("zhong"): external signal push MUST be deferred so pinyin isn't interrupted!
	app.Host.StartIME(editID, "zhong")
	querySig.Set("external-interrupt")
	app.Flush()
	if got := app.Host.TextOf(editID); got != "init" {
		t.Fatalf("IME composition interrupted by external signal write: got %q, want init", got)
	}

	// User cancels IME and blurs -> deferred external value flushes cleanly!
	app.Host.CancelIMEAndBlur(editID)
	if got := app.Host.TextOf(editID); got != "external-interrupt" {
		t.Fatalf("expected deferred value flushed after IME blur, got %q", got)
	}

	// User types "hello" -> two-way signal updates without redundant feedback loop write.
	app.Host.InputText(editID, "hello")
	if querySig.Get() != "hello" {
		t.Fatalf("expected signal updated to hello, got %q", querySig.Get())
	}

	// @key change cleanly destroys old Editor and mounts fresh instance!
	entityKey.Set(102)
	app.Flush()
	if mountCounter != 2 {
		t.Fatalf("expected @key change to remount fresh component (count=2), got %d", mountCounter)
	}
	app.Destroy()
}

func TestTwoPhaseLeaveHoldTransitionAndErrorBoundary(t *testing.T) {
	srt := signals.NewRuntime()
	showModal := srt.NewSignal(true)
	triggerCrash := srt.NewSignal(false)

	var recoveredErr any
	var resetBoundary func()

	view := rt.ViewFunc(func(m *rt.Assembler) {
		id := m.ElemBegin(schema.VBox)
		m.Host().SetTestID(id, "root-vbox")
		{
			// Child 0: Leaving conditional with 200ms fade-out
			m.MountConditional([]rt.CondClause{
				{
					Cond:       rt.S[bool](showModal),
					Transition: anim.Fade(200 * time.Millisecond),
					Render: rt.ViewFunc(func(m *rt.Assembler) {
						bid := m.ElemBegin(schema.Panel)
						m.Host().SetTestID(bid, "fading-banner")
						m.ElemEnd()
					}),
				},
			}, nil, anim.Transition{})

			// Child 1: ErrorBoundary isolating a crash-prone widget
			m.MountErrorBoundary(
				rt.ViewFunc(func(m *rt.Assembler) {
					m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "Risky"}, rt.Mods{}, nil, func(_ *rt.Ctx) rt.View {
						return rt.ViewFunc(func(m *rt.Assembler) {
							lid := m.ElemBegin(schema.Label)
							rt.BindProp(m, lid, schema.PropText, rt.Fn(func() string {
								if triggerCrash.Get() {
									panic("boom in risky widget")
								}
								return "ok"
							}))
							m.ElemEnd()
						})
					})
				}),
				func(err any, reset func()) rt.View {
					recoveredErr = err
					resetBoundary = reset
					return rt.ViewFunc(func(m *rt.Assembler) {
						fid := m.ElemBegin(schema.Label)
						m.Host().SetTestID(fid, "err-card")
						rt.SetStatic(m, fid, schema.PropText, fmt.Sprintf("recovered: %v", err))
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

	// 1. Trigger leave transition on Child 0: logical scope stops immediately,
	//    but physical node remains during the 200ms fade-out!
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

	// 2. Trigger reactive panic inside ErrorBoundary -> game stays alive, fallback renders!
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

	// 3. Clear crash cause and call reset() -> primary view recovers cleanly!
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

func TestAngularRepeaterRandomizedFuzzAndLiveClickCapture(t *testing.T) {
	type Item struct {
		ID    int
		Price int
	}
	srt := signals.NewRuntime()
	itemsSig := srt.NewSignal([]Item{{ID: 1, Price: 100}, {ID: 2, Price: 200}}, signals.SignalOptions[[]Item]{
		Equal: rt.AlwaysUpdate[[]Item],
	})

	var lastClicked Item
	var lastClickedIdx int

	view := rt.ViewFunc(func(m *rt.Assembler) {
		box := m.ElemBegin(schema.VBox)
		m.Host().SetTestID(box, "list")
		rt.MountRepeater(m, rt.RepeaterConfig[Item, int]{
			Items:      rt.S[[]Item](itemsSig),
			KeyFn:      func(it Item) int { return it.ID },
			TrackIndex: true,
			Empty: rt.ViewFunc(func(m *rt.Assembler) {
				eid := m.ElemBegin(schema.Label)
				rt.SetStatic(m, eid, schema.PropText, "EMPTY")
				m.ElemEnd()
			}),
			Row: func(row *rt.RowCtx[Item, int]) rt.View {
				return rt.ViewFunc(func(m *rt.Assembler) {
					m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "ItemRow"}, rt.Mods{}, nil, func(_ *rt.Ctx) rt.View {
						return rt.ViewFunc(func(m *rt.Assembler) {
							btn := m.ElemBegin(schema.Button)
							m.Host().SetTestID(btn, fmt.Sprintf("item-%d", row.Key()))
							rt.BindProp(m, btn, schema.PropText, rt.Fn(func() string {
								it := row.Item()
								return fmt.Sprintf("%d:%d@%d(odd=%v,last=%v)", it.ID, it.Price, row.Index(), row.Odd(), row.Last())
							}))
							// Simulated generated @Click reading _row.Item() & _row.Index() live at click time!
							rt.OnAction(m, btn, schema.EvClick, func() {
								lastClicked = row.Item()
								lastClickedIdx = row.Index()
							})
							m.ElemEnd()
						})
					})
				})
			},
		})
		m.ElemEnd()
	})

	app := MountWithRuntime(srt, view)
	listID := app.Host.MustFind("list")

	// Update ID=1's Price from 100 -> 999 and move ID=1 to index 1 (after ID=2):
	itemsSig.Set([]Item{{ID: 2, Price: 200}, {ID: 1, Price: 999}})
	app.Flush()

	// Click ID=1's button -> MUST observe latest Price=999 and latest Index=1 (zero stale mount snapshot!).
	app.Host.Click(app.Host.MustFind("item-1"))
	if lastClicked.Price != 999 || lastClickedIdx != 1 {
		t.Fatalf("stale @for event capture! got (%+v, idx=%d), want (Price=999, idx=1)", lastClicked, lastClickedIdx)
	}

	// Run 150 randomized insert / delete / shuffle / empty cycles and assert exact physical DOM order!
	rng := rand.New(rand.NewSource(2026))
	nextID := 10
	cur := []Item{{ID: 2, Price: 200}, {ID: 1, Price: 999}}
	for step := 0; step < 150; step++ {
		if rng.Intn(12) == 0 {
			cur = nil
		} else {
			next := append([]Item(nil), cur...)
			// Randomly delete
			if len(next) > 0 && rng.Intn(2) == 0 {
				del := rng.Intn(len(next))
				next = append(next[:del], next[del+1:]...)
			}
			// Randomly insert
			if len(next) < 25 && rng.Intn(2) == 0 {
				nextID++
				ins := rng.Intn(len(next) + 1)
				it := Item{ID: nextID, Price: rng.Intn(500)}
				withIns := make([]Item, 0, len(next)+1)
				withIns = append(withIns, next[:ins]...)
				withIns = append(withIns, it)
				withIns = append(withIns, next[ins:]...)
				next = withIns
			}
			// Randomly mutate prices & shuffle
			for i := range next {
				if rng.Intn(3) == 0 {
					next[i].Price = rng.Intn(1000)
				}
			}
			rng.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
			cur = next
		}
		itemsSig.Set(cur)
		app.Flush()

		physKids := app.Host.ChildrenOf(listID)
		if len(cur) == 0 {
			if len(physKids) != 1 || app.Host.TextOf(physKids[0]) != "EMPTY" {
				t.Fatalf("step %d: expected @empty placeholder, got %d kids", step, len(physKids))
			}
			continue
		}
		if len(physKids) != len(cur) {
			t.Fatalf("step %d: child count mismatch: got %d, want %d", step, len(physKids), len(cur))
		}
		for i, want := range cur {
			wantText := fmt.Sprintf("%d:%d@%d(odd=%v,last=%v)", want.ID, want.Price, i, (i&1) == 1, i == len(cur)-1)
			gotText := app.Host.TextOf(physKids[i])
			if gotText != wantText {
				t.Fatalf("step %d idx %d mismatch (cur=%+v, dump=\n%s): got %q, want %q", step, i, cur, app.Host.DumpScene(), gotText, wantText)
			}
		}
	}

	app.Destroy()
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("leaked %d nodes after repeater fuzz", app.Host.LiveNodes())
	}
}

func BenchmarkSteadyStateAOTBlockFlushZeroAlloc(b *testing.B) {
	srt := signals.NewRuntime()
	nameSig := srt.NewSignal("PlayerOne")
	pingSig := srt.NewSignal(42)
	readySig := srt.NewSignal(false)

	app := MountWithRuntime(srt, aotPlayerRow{
		Name:  rt.S[string](nameSig),
		Ping:  rt.S[int](pingSig),
		Ready: rt.S[bool](readySig),
	})
	defer app.Destroy()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		readySig.Set((i & 1) == 0)
		app.Flush()
	}
}

func BenchmarkSteadyStateDynamicBlockFlushZeroAlloc(b *testing.B) {
	srt := signals.NewRuntime()
	valSig := srt.NewSignal(0)

	app := MountWithRuntime(srt, rt.ViewFunc(func(m *rt.Assembler) {
		m.MountDynamic(rt.CompMeta{Kind: "Comp", Name: "Counter"}, rt.Mods{}, nil, func(_ *rt.Ctx) rt.View {
			return rt.ViewFunc(func(m *rt.Assembler) {
				id := m.ElemBegin(schema.ProgressBar)
				rt.BindProp(m, id, schema.PropScrollX, rt.S[int](valSig))
				m.ElemEnd()
			})
		})
	}))
	defer app.Destroy()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		valSig.Set(i)
		app.Flush()
	}
}

func BenchmarkRepeater100RowsSameOrderZeroAlloc(b *testing.B) {
	srt := signals.NewRuntime()
	rowsA := make([]int, 100)
	rowsB := make([]int, 100)
	for i := 0; i < 100; i++ {
		rowsA[i] = i
		rowsB[i] = i
	}
	listSig := srt.NewSignal(rowsA, signals.SignalOptions[[]int]{
		Equal: rt.AlwaysUpdate[[]int],
	})

	app := MountWithRuntime(srt, rt.ViewFunc(func(m *rt.Assembler) {
		m.ElemBegin(schema.VBox)
		rt.MountRepeater(m, rt.RepeaterConfig[int, int]{
			Items:      rt.S[[]int](listSig),
			KeyFn:      func(v int) int { return v },
			TrackIndex: false,
			Row: func(r *rt.RowCtx[int, int]) rt.View {
				return rt.ViewFunc(func(m *rt.Assembler) {
					id := m.ElemBegin(schema.ProgressBar)
					rt.BindProp(m, id, schema.PropScrollX, r.ItemIn())
					m.ElemEnd()
				})
			},
		})
		m.ElemEnd()
	}))
	defer app.Destroy()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if (i & 1) == 0 {
			listSig.Set(rowsB)
		} else {
			listSig.Set(rowsA)
		}
		app.Flush()
	}
}
