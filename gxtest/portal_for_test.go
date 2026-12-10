package gxtest

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// Gap A: Hiding a parent container (hidden=true) that owns an open <Portal> immediately
// marks the physical portal subtree inside OverlayRoot Visible == false and suspends its
// reactive watches (0 runs while hidden); unhiding flushes dirty watches BEFORE restoring
// Visible == true in OverlayRoot (zero single-frame stale flash).
func TestGapAPortalInheritsParentEffectiveHiddenAndPreShowWatchSync(t *testing.T) {
	srt := signals.NewRuntime()
	tabHiddenSig := srt.NewSignal(false)
	portalTextSig := srt.NewSignal("initial-popup")
	portalWatchRuns := 0

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(
			runtime.CompMeta{Kind: "Comp", Name: "TabPanel"},
			runtime.Mods{Hidden: runtime.S[bool](tabHiddenSig), TestID: "tab-panel"},
			nil,
			func(_ *runtime.Ctx) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					box := m.ElemBegin(schema.VBox)
					m.Host().SetTestID(box, "tab-body")
					{
						// Open <Portal> physically mounted in OverlayRoot, logically owned by TabPanel.
						m.MountPortal("popover", runtime.ViewFunc(func(m *runtime.Assembler) {
							pop := m.ElemBegin(schema.Panel)
							m.Host().SetTestID(pop, "portaled-popup")
							{
								lbl := m.ElemBegin(schema.Label)
								m.Host().SetTestID(lbl, "portaled-label")
								runtime.BindProp(m, lbl, schema.PropText, runtime.Fn(func() string {
									portalWatchRuns++
									return portalTextSig.Get()
								}))
								m.ElemEnd()
							}
							m.ElemEnd()
						}), anim.Transition{})
					}
					m.ElemEnd()
				})
			},
		)
	})

	app := MountWithRuntime(srt, view)
	defer app.Destroy()

	popupID := app.Host.MustFind("portaled-popup")
	labelID := app.Host.MustFind("portaled-label")

	// Confirm popup is physically attached to OverlayRoot (NOT RootID) and initially visible.
	overlayKids := app.Host.ChildrenOf(app.Host.OverlayID())
	if len(overlayKids) != 1 || overlayKids[0] != popupID {
		t.Fatalf("expected portaled-popup physically under OverlayID, got %v", overlayKids)
	}
	if !app.Host.Node(popupID).Visible {
		t.Fatal("expected portaled-popup initially Visible == true")
	}
	if got := app.Host.TextOf(labelID); got != "initial-popup" {
		t.Fatalf("initial portal label text: got %q, want initial-popup", got)
	}

	// 1. Hide parent TabPanel -> physical node inside OverlayRoot MUST immediately flip Visible == false!
	tabHiddenSig.Set(true)
	app.Flush()

	if app.Host.Node(popupID).Visible {
		t.Fatal("Gap A violation: expected portaled-popup inside OverlayRoot marked Visible == false when parent hid")
	}

	// 2. Mutate signal bound inside <Portal> 15 times while parent is hidden -> MUST do 0 watch runs!
	runsWhileVisible := portalWatchRuns
	for i := 1; i <= 15; i++ {
		portalTextSig.Set(fmt.Sprintf("updated-while-hidden-%d", i))
		app.Flush()
	}
	if portalWatchRuns != runsWhileVisible {
		t.Fatalf("expected 0 portal watch runs while parent hidden, got %d runs", portalWatchRuns-runsWhileVisible)
	}
	if app.Host.Node(popupID).Visible {
		t.Fatal("expected portaled-popup to remain Visible == false while hidden")
	}

	// 3. Unhide parent TabPanel -> dirty portal watch MUST flush PropText BEFORE SetVisible(popupID, true)!
	var trace []string
	app.Host.OnPropWrite = func(id runtime.NodeID, prop runtime.PropID) {
		if id == labelID && prop == schema.PropText.ID {
			if app.Host.Node(popupID).Visible {
				t.Errorf("Gap A ordering violation: portal popup was already Visible == true when stale watch flushed!")
			}
			trace = append(trace, "flush-prop-text")
		}
	}
	app.Host.OnSetVisible = func(id runtime.NodeID, visible bool) {
		if id == popupID && visible {
			trace = append(trace, "show-portal-popup")
		}
	}

	tabHiddenSig.Set(false)
	app.Flush()

	app.Host.OnPropWrite = nil
	app.Host.OnSetVisible = nil

	if !app.Host.Node(popupID).Visible {
		t.Fatal("expected portaled-popup restored to Visible == true upon parent unhide")
	}
	if got := app.Host.TextOf(labelID); got != "updated-while-hidden-15" {
		t.Fatalf("expected updated-while-hidden-15 synced on unhide, got %q", got)
	}
	wantTrace := []string{"flush-prop-text", "show-portal-popup"}
	if !reflect.DeepEqual(trace, wantTrace) {
		t.Fatalf("expected pre-show watch flush before SetVisible(true): got order %v, want %v", trace, wantTrace)
	}
}

// Gap A (Mount-while-hidden): Mounting a <Portal> inside an already-hidden container
// via MountHiddenChildren starts hidden in OverlayRoot with suspended watches until shown.
func TestGapAPortalMountedInsideAlreadyHiddenContainerStartsHidden(t *testing.T) {
	srt := signals.NewRuntime()
	containerHidden := srt.NewSignal(true)
	msgSig := srt.NewSignal("v0")
	evals := 0

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		cid := m.ElemBegin(schema.VBox)
		m.MountHiddenChildren(cid, runtime.S[bool](containerHidden), runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountPortal("modal", runtime.ViewFunc(func(m *runtime.Assembler) {
				pid := m.ElemBegin(schema.Panel)
				m.Host().SetTestID(pid, "prehidden-portal")
				runtime.BindProp(m, pid, schema.PropText, runtime.Fn(func() string {
					evals++
					return msgSig.Get()
				}))
				m.ElemEnd()
			}), anim.Transition{})
		}))
		m.ElemEnd()
	}))
	defer app.Destroy()

	pid := app.Host.MustFind("prehidden-portal")
	if app.Host.Node(pid).Visible {
		t.Fatal("expected portal mounted under hidden container to start Visible == false")
	}
	if evals != 0 {
		t.Fatalf("expected 0 watch evals when mounted already hidden, got %d", evals)
	}
	msgSig.Set("v1")
	app.Flush()
	if evals != 0 {
		t.Fatalf("expected 0 watch evals while still hidden, got %d", evals)
	}

	containerHidden.Set(false)
	app.Flush()
	if !app.Host.Node(pid).Visible || app.Host.TextOf(pid) != "v1" || evals != 1 {
		t.Fatalf("expected portal shown with v1 and 1 eval, got visible=%v text=%q evals=%d",
			app.Host.Node(pid).Visible, app.Host.TextOf(pid), evals)
	}
}

// Gap B: Both MountRepeater (Option A) and ForScope/SyncFor (Option B .gx @for) with
// 150ms LeaveHold + 100ms Enter transitions executing mixed delete + append + prepend + reorder
// keep live physical child order 100% aligned while leaving rows animate out, and fire Enter
// transitions across collectTopRealNodes (even through component/fragment boundaries).
func TestGapBRepeaterAndForScopeLeaveHoldMixedDeleteAppendReorder(t *testing.T) {
	runCase := func(t *testing.T, useAOTForScope bool) {
		srt := signals.NewRuntime()
		itemsSig := srt.NewSignal([]string{"A", "B", "C", "D"}, signals.SignalOptions[[]string]{
			Equal: runtime.AlwaysUpdate[[]string],
		})

		trans := anim.Asymmetric(
			anim.Slide(100*time.Millisecond, 0, 12).Enter,
			anim.Fade(150*time.Millisecond).Leave,
		)

		enterNodes := make(map[runtime.NodeID]int)
		leavingSet := make(map[string]bool)

		view := runtime.ViewFunc(func(m *runtime.Assembler) {
			list := m.ElemBegin(schema.VBox)
			m.Host().SetTestID(list, "list")
			if !useAOTForScope {
				runtime.MountRepeater(m, runtime.RepeaterConfig[string, string]{
					Items:      runtime.S[[]string](itemsSig),
					KeyFn:      func(s string) string { return s },
					TrackIndex: true,
					Transition: trans,
					Row: func(row *runtime.RowCtx[string, string]) runtime.View {
						// Wrap each row in a DynamicBlock component to verify collectTopRealNodes
						// discovers real host nodes inside child component slots for Enter/Leave!
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "AnimatedRow"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
								return runtime.ViewFunc(func(m *runtime.Assembler) {
									id := m.ElemBegin(schema.Label)
									runtime.BindProp(m, id, schema.PropText, runtime.Fn(func() string {
										return row.Item()
									}))
									m.ElemEnd()
								})
							})
						})
					},
				})
			} else {
				var scope runtime.ForScope
				scope.Init(m, true, nil, trans)
				scope.Watch(func() {
					list := itemsSig.Get()
					if len(list) == 0 {
						scope.ClearToEmpty()
						return
					}
					keys := runtime.AcquireKeyBuf(&scope, "", len(list))
					for i, v := range list {
						keys[i] = v
					}
					runtime.SyncFor(&scope, list, keys, func(m *runtime.Assembler, row *runtime.ForRow) {
						m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "AOTAnimatedRow"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
							return runtime.ViewFunc(func(m *runtime.Assembler) {
								id := m.ElemBegin(schema.Label)
								runtime.BindProp(m, id, schema.PropText, runtime.Fn(func() string {
									return runtime.RowVal(row, "")
								}))
								m.ElemEnd()
							})
						})
					})
				})
			}
			m.ElemEnd()
		})

		app := MountWithRuntime(srt, view)
		defer app.Destroy()
		listID := app.Host.MustFind("list")

		// Verify Enter transitions were scheduled across collectTopRealNodes for all 4 initial rows.
		for _, a := range app.Host.anims {
			if a != nil && !a.cancelled && a.dir == anim.Enter {
				enterNodes[a.id]++
			}
		}
		if len(enterNodes) != 4 {
			t.Fatalf("expected 4 Enter transitions scheduled via collectTopRealNodes, got %d", len(enterNodes))
		}

		liveTexts := func() ([]string, []string) {
			var all, live []string
			for _, cid := range app.Host.ChildrenOf(listID) {
				txt := app.Host.TextOf(cid)
				all = append(all, txt)
				if !leavingSet[txt] {
					live = append(live, txt)
				}
			}
			return all, live
		}

		// Step 1 (t=0ms): Delete middle "B" + tail "D", reorder "C" before "A", and append "E", "F"
		// while "B" and "D" hold their physical nodes for 150ms!
		leavingSet["B"] = true
		leavingSet["D"] = true
		itemsSig.Set([]string{"C", "A", "E", "F"})
		app.Flush()

		all1, live1 := liveTexts()
		if len(all1) != 6 {
			t.Fatalf("expected 4 live + 2 leaving = 6 physical children during LeaveHold, got %v", all1)
		}
		if !reflect.DeepEqual(live1, []string{"C", "A", "E", "F"}) {
			t.Fatalf("live child order corrupted during Step 1 LeaveHold: got %v (all=%v), want [C A E F]", live1, all1)
		}

		// Step 2 (t=50ms, B & D still animating out!): Delete "A", prepend "Z", insert "M" in middle, append "G"!
		app.AdvanceClock(50 * time.Millisecond)
		leavingSet["A"] = true
		itemsSig.Set([]string{"Z", "C", "M", "E", "F", "G"})
		app.Flush()

		all2, live2 := liveTexts()
		if len(all2) != 9 {
			t.Fatalf("expected 6 live + 3 leaving = 9 physical children at t=50ms, got %v", all2)
		}
		wantLive2 := []string{"Z", "C", "M", "E", "F", "G"}
		if !reflect.DeepEqual(live2, wantLive2) {
			t.Fatalf("live child order corrupted during Step 2 mixed LeaveHold ops: got %v (all=%v), want %v", live2, all2, wantLive2)
		}

		// Step 3 (t=150ms): B & D finish their 150ms LeaveHold and detach; A (started at 50ms) has 50ms left!
		app.AdvanceClock(100 * time.Millisecond)
		delete(leavingSet, "B")
		delete(leavingSet, "D")
		all3, live3 := liveTexts()
		if len(all3) != 7 || !reflect.DeepEqual(live3, wantLive2) {
			t.Fatalf("at t=150ms expected 6 live + 1 leaving (A), got all=%v live=%v", all3, live3)
		}

		// Step 4 (t=210ms): A finishes leaving -> physical children MUST match wantLive2 1:1!
		app.AdvanceClock(60 * time.Millisecond)
		delete(leavingSet, "A")
		all4, _ := liveTexts()
		if !reflect.DeepEqual(all4, wantLive2) {
			t.Fatalf("final physical child order mismatch after all LeaveHold transitions finished: got %v, want %v", all4, wantLive2)
		}
	}

	t.Run("MountRepeater", func(t *testing.T) { runCase(t, false) })
	t.Run("AOTForScope", func(t *testing.T) { runCase(t, true) })
}

// Gap B: Prepending/inserting/deleting in a @for / Repeater configured with TrackIndex: false
// (WithIndex: false) allocates 0 index signals and causes 0 watch re-runs on existing surviving rows.
func TestGapBPrependWithoutTrackIndexRunsZeroExistingRowWatches(t *testing.T) {
	runCase := func(t *testing.T, useAOTForScope bool) {
		srt := signals.NewRuntime()
		itemsSig := srt.NewSignal([]int{10, 20, 30}, signals.SignalOptions[[]int]{
			Equal: runtime.AlwaysUpdate[[]int],
		})
		rowEvalCount := make(map[int]int)

		view := runtime.ViewFunc(func(m *runtime.Assembler) {
			list := m.ElemBegin(schema.VBox)
			m.Host().SetTestID(list, "list")
			if !useAOTForScope {
				runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
					Items:      runtime.S[[]int](itemsSig),
					KeyFn:      func(v int) int { return v },
					TrackIndex: false, // WithIndex: false!
					Row: func(row *runtime.RowCtx[int, int]) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							id := m.ElemBegin(schema.Label)
							runtime.BindProp(m, id, schema.PropText, runtime.Fn(func() string {
								v := row.Item()
								// Even if row.Index() is called, indexSig is nil (0 signal subscription).
								_ = row.Index()
								rowEvalCount[v]++
								return fmt.Sprintf("item-%d", v)
							}))
							m.ElemEnd()
						})
					},
				})
			} else {
				var scope runtime.ForScope
				scope.Init(m, false /* WithIndex: false */, nil, anim.Transition{})
				scope.Watch(func() {
					list := itemsSig.Get()
					keys := runtime.AcquireKeyBuf(&scope, 0, len(list))
					copy(keys, list)
					runtime.SyncFor(&scope, list, keys, func(m *runtime.Assembler, row *runtime.ForRow) {
						id := m.ElemBegin(schema.Label)
						runtime.BindProp(m, id, schema.PropText, runtime.Fn(func() string {
							v := runtime.RowVal(row, 0)
							_ = row.Index()
							rowEvalCount[v]++
							return fmt.Sprintf("item-%d", v)
						}))
						m.ElemEnd()
					})
				})
			}
			m.ElemEnd()
		})

		app := MountWithRuntime(srt, view)
		defer app.Destroy()
		listID := app.Host.MustFind("list")

		for _, k := range []int{10, 20, 30} {
			if rowEvalCount[k] != 1 {
				t.Fatalf("expected initial mount eval=1 for key %d, got %d", k, rowEvalCount[k])
			}
		}

		// Prepend [1, 2, 5] ahead of [10, 20, 30] and insert 15 in the middle!
		itemsSig.Set([]int{1, 2, 5, 10, 15, 20, 30})
		app.Flush()

		// Existing rows 10, 20, 30 shifted indices (+3/+4), yet MUST have 0 watch re-runs!
		for _, existingKey := range []int{10, 20, 30} {
			if rowEvalCount[existingKey] != 1 {
				t.Fatalf("Gap B violation: existing row %d watch re-ran on prepend (got %d runs, want 1)", existingKey, rowEvalCount[existingKey])
			}
		}

		var gotOrder []string
		for _, cid := range app.Host.ChildrenOf(listID) {
			gotOrder = append(gotOrder, app.Host.TextOf(cid))
		}
		wantOrder := []string{"item-1", "item-2", "item-5", "item-10", "item-15", "item-20", "item-30"}
		if !reflect.DeepEqual(gotOrder, wantOrder) {
			t.Fatalf("physical order after prepend mismatch: got %v, want %v", gotOrder, wantOrder)
		}
	}

	t.Run("MountRepeater", func(t *testing.T) { runCase(t, false) })
	t.Run("AOTForScope", func(t *testing.T) { runCase(t, true) })
}

func TestAngularRepeaterRandomizedFuzzAndLiveClickCapture(t *testing.T) {
	type Item struct {
		ID    int
		Price int
	}
	srt := signals.NewRuntime()
	itemsSig := srt.NewSignal([]Item{{ID: 1, Price: 100}, {ID: 2, Price: 200}}, signals.SignalOptions[[]Item]{
		Equal: runtime.AlwaysUpdate[[]Item],
	})

	var lastClicked Item
	var lastClickedIdx int

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		box := m.ElemBegin(schema.VBox)
		m.Host().SetTestID(box, "list")
		runtime.MountRepeater(m, runtime.RepeaterConfig[Item, int]{
			Items:      runtime.S[[]Item](itemsSig),
			KeyFn:      func(it Item) int { return it.ID },
			TrackIndex: true,
			Empty: runtime.ViewFunc(func(m *runtime.Assembler) {
				eid := m.ElemBegin(schema.Label)
				runtime.SetStatic(m, eid, schema.PropText, "EMPTY")
				m.ElemEnd()
			}),
			Row: func(row *runtime.RowCtx[Item, int]) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "ItemRow"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							btn := m.ElemBegin(schema.Button)
							m.Host().SetTestID(btn, fmt.Sprintf("item-%d", row.Key()))
							runtime.BindProp(m, btn, schema.PropText, runtime.Fn(func() string {
								it := row.Item()
								return fmt.Sprintf("%d:%d@%d(odd=%v,last=%v)", it.ID, it.Price, row.Index(), row.Odd(), row.Last())
							}))
							runtime.OnAction(m, btn, schema.EvClick, func() {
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
			if len(next) > 0 && rng.Intn(2) == 0 {
				del := rng.Intn(len(next))
				next = append(next[:del], next[del+1:]...)
			}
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
