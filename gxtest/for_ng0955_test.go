package gxtest

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

type dupRowItem struct {
	ID   int
	Text string
}

// Step 4 Acid Test 1:
// Exercises the unified @for reconciler across BOTH MountRepeater (Option A) and ForScope/SyncFor
// (Option B .gx @for) under every Angular NG0955 duplicate-key transition:
// - Initial mount with triple duplicate keys
// - Same-order update while duplicates exist (preserving per-(key, occ) component state)
// - Mixed reorder + insert + delete across duplicate keys with $index/$count/$last
// - Clean list -> duplicate transitions (tail append dup, prefix-dup, suffix-dup, double-new-dup)
// - Deduplication back to unique keys (0 NG0955 diagnostics + auto fast-path recovery)
// - Empty clear (@empty) and remount.
func TestUnifiedForReconcilerNG0955DuplicateKeyDisambiguationAndRecovery(t *testing.T) {
	runMode := func(t *testing.T, useAOTForScope bool) {
		srt := signals.NewRuntime(signals.RuntimeOptions{Scheduler: func(func()) {}})
		host := NewHost()

		itemsSig := srt.NewSignal(
			[]dupRowItem{
				{ID: 1, Text: "A1"},
				{ID: 2, Text: "B"},
				{ID: 1, Text: "A2"},
				{ID: 1, Text: "A3"},
			},
			signals.SignalOptions[[]dupRowItem]{Equal: runtime.AlwaysUpdate[[]dupRowItem]},
		)

		var diags []runtime.Diagnostic
		nextInstanceSeq := 0

		mountRowBody := func(m *runtime.Assembler, readItem func() dupRowItem, readIdx, readCnt func() int, readLast func() bool) {
			m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "StatefulDupRow"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
				nextInstanceSeq++
				instID := nextInstanceSeq // Stateful component-local identity!
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					lbl := m.ElemBegin(schema.Label)
					runtime.BindProp(m, lbl, schema.PropText, runtime.Fn(func() string {
						it := readItem()
						return fmt.Sprintf("#%d:%d:%s@%d/%d(last=%v)", instID, it.ID, it.Text, readIdx(), readCnt(), readLast())
					}))
					m.ElemEnd()
				})
			})
		}

		rootRef := runtime.MountRoot(
			srt,
			host,
			host.RootID(),
			runtime.ViewFunc(func(m *runtime.Assembler) {
				list := m.ElemBegin(schema.VBox)
				m.Host().SetTestID(list, "dup-list")
				emptyView := runtime.ViewFunc(func(m *runtime.Assembler) {
					e := m.ElemBegin(schema.Label)
					runtime.SetStatic(m, e, schema.PropText, "EMPTY")
					m.ElemEnd()
				})

				if !useAOTForScope {
					runtime.MountRepeater(m, runtime.RepeaterConfig[dupRowItem, int]{
						Items:      runtime.S[[]dupRowItem](itemsSig),
						KeyFn:      func(it dupRowItem) int { return it.ID },
						TrackIndex: true,
						Empty:      emptyView,
						Row: func(row *runtime.RowCtx[dupRowItem, int]) runtime.View {
							return runtime.ViewFunc(func(m *runtime.Assembler) {
								mountRowBody(m, row.Item, row.Index, row.Count, row.Last)
							})
						},
					})
				} else {
					var scope runtime.ForScope
					scope.Init(m, true, func(m *runtime.Assembler) { emptyView.Mount(m) }, anim.Transition{})
					scope.Watch(func() {
						list := itemsSig.Get()
						if len(list) == 0 {
							scope.ClearToEmpty()
							return
						}
						keys := runtime.AcquireKeyBuf(&scope, list[0].ID, len(list))
						for i := range list {
							keys[i] = list[i].ID
						}
						runtime.SyncFor(&scope, list, keys, func(m *runtime.Assembler, row *runtime.ForRow) {
							mountRowBody(
								m,
								func() dupRowItem { return runtime.RowVal(row, dupRowItem{}) },
								row.Index,
								row.Count,
								row.Last,
							)
						})
					})
				}
				m.ElemEnd()
			}),
			runtime.WithDiagnosticHandler(func(d runtime.Diagnostic) {
				diags = append(diags, d)
			}),
		)
		defer rootRef.Destroy()

		listID := host.MustFind("dup-list")
		readTexts := func() []string {
			var out []string
			for _, cid := range host.ChildrenOf(listID) {
				out = append(out, host.TextOf(cid))
			}
			return out
		}

		// 1. Initial mount with 3 copies of ID=1 -> exactly 1 NG0955 diagnostic, all 4 rows mounted in order!
		if len(diags) != 1 || diags[0].Code != runtime.DiagDuplicateTrackKey {
			t.Fatalf("expected 1 NG0955 diagnostic on initial mount, got %+v", diags)
		}
		want1 := []string{
			"#1:1:A1@0/4(last=false)",
			"#2:2:B@1/4(last=false)",
			"#3:1:A2@2/4(last=false)",
			"#4:1:A3@3/4(last=true)",
		}
		if got := readTexts(); !reflect.DeepEqual(got, want1) {
			t.Fatalf("step 1 initial duplicate mount mismatch:\ngot:  %v\nwant: %v", got, want1)
		}

		// 2. Same-order update while duplicates exist -> preserves #1..#4 component instances!
		diags = diags[:0]
		itemsSig.Set([]dupRowItem{
			{ID: 1, Text: "A1*"},
			{ID: 2, Text: "B*"},
			{ID: 1, Text: "A2*"},
			{ID: 1, Text: "A3*"},
		})
		rootRef.Flush()
		if len(diags) != 1 || diags[0].Code != runtime.DiagDuplicateTrackKey {
			t.Fatalf("expected 1 NG0955 diagnostic on same-order dup update, got %+v", diags)
		}
		want2 := []string{
			"#1:1:A1*@0/4(last=false)",
			"#2:2:B*@1/4(last=false)",
			"#3:1:A2*@2/4(last=false)",
			"#4:1:A3*@3/4(last=true)",
		}
		if got := readTexts(); !reflect.DeepEqual(got, want2) {
			t.Fatalf("step 2 same-order dup update mismatch:\ngot:  %v\nwant: %v", got, want2)
		}

		// 3. Reorder + delete 3rd dup + insert new ID=3 -> (1,0)=#1, (1,1)=#3, (2,0)=#2 preserved; #4 destroyed; #5 created!
		diags = diags[:0]
		itemsSig.Set([]dupRowItem{
			{ID: 3, Text: "C"},
			{ID: 1, Text: "A-first"},
			{ID: 1, Text: "A-second"},
			{ID: 2, Text: "B-end"},
		})
		rootRef.Flush()
		if len(diags) != 1 {
			t.Fatalf("expected 1 NG0955 diagnostic on shuffled dup update, got %+v", diags)
		}
		want3 := []string{
			"#5:3:C@0/4(last=false)",
			"#1:1:A-first@1/4(last=false)",
			"#3:1:A-second@2/4(last=false)",
			"#2:2:B-end@3/4(last=true)",
		}
		if got := readTexts(); !reflect.DeepEqual(got, want3) {
			t.Fatalf("step 3 shuffled dup update mismatch:\ngot:  %v\nwant: %v", got, want3)
		}

		// 4. Deduplicate back to unique keys [1, 2, 3] -> 0 NG0955 diagnostics, recovers fast path!
		diags = diags[:0]
		itemsSig.Set([]dupRowItem{
			{ID: 1, Text: "A-clean"},
			{ID: 2, Text: "B-clean"},
			{ID: 3, Text: "C-clean"},
		})
		rootRef.Flush()
		if len(diags) != 0 {
			t.Fatalf("expected 0 NG0955 diagnostics once deduplicated, got %+v", diags)
		}
		want4 := []string{
			"#1:1:A-clean@0/3(last=false)",
			"#2:2:B-clean@1/3(last=false)",
			"#5:3:C-clean@2/3(last=true)",
		}
		if got := readTexts(); !reflect.DeepEqual(got, want4) {
			t.Fatalf("step 4 clean recovery mismatch:\ngot:  %v\nwant: %v", got, want4)
		}

		// 5. Clean list -> middle window duplicating suffix [1, 3, 3], then double-new-key [1, 9, 9, 3], then tail-append dup!
		for _, tc := range []struct {
			name     string
			next     []dupRowItem
			wantDiag int
			wantLen  int
		}{
			{"MiddleDupsSuffix", []dupRowItem{{1, "A"}, {3, "C1"}, {3, "C2"}}, 1, 3},
			{"RestoreClean", []dupRowItem{{1, "A"}, {2, "B"}, {3, "C"}}, 0, 3},
			{"MiddleDupsPrefix", []dupRowItem{{1, "A1"}, {1, "A2"}, {3, "C"}}, 1, 3},
			{"RestoreClean2", []dupRowItem{{1, "A"}, {2, "B"}, {3, "C"}}, 0, 3},
			{"DoubleBrandNewKey", []dupRowItem{{1, "A"}, {9, "N1"}, {9, "N2"}, {3, "C"}}, 1, 4},
			{"RestoreClean3", []dupRowItem{{1, "A"}, {2, "B"}}, 0, 2},
			{"TailAppendDup", []dupRowItem{{1, "A"}, {2, "B"}, {1, "A-tail"}}, 1, 3},
		} {
			diags = diags[:0]
			itemsSig.Set(tc.next)
			rootRef.Flush()
			if len(diags) != tc.wantDiag {
				t.Fatalf("%s: got %d NG0955 diagnostics (%+v), want %d", tc.name, len(diags), diags, tc.wantDiag)
			}
			if got := readTexts(); len(got) != tc.wantLen {
				t.Fatalf("%s: got %d children (%v), want %d", tc.name, len(got), got, tc.wantLen)
			}
		}

		// 6. Clear to @empty and remount clean list.
		diags = diags[:0]
		itemsSig.Set(nil)
		rootRef.Flush()
		if got := readTexts(); !reflect.DeepEqual(got, []string{"EMPTY"}) {
			t.Fatalf("expected [EMPTY], got %v", got)
		}
		itemsSig.Set([]dupRowItem{{10, "X"}, {20, "Y"}})
		rootRef.Flush()
		if len(diags) != 0 || len(readTexts()) != 2 {
			t.Fatalf("expected clean remount after empty with 0 diagnostics, diags=%+v texts=%v", diags, readTexts())
		}
	}

	t.Run("MountRepeater", func(t *testing.T) { runMode(t, false) })
	t.Run("AOTForScope", func(t *testing.T) { runMode(t, true) })
}

// Step 4 Acid Test 2:
// Verifies WithStrictDiagnostics() escalates NG0955 into *runtime.DiagnosticError and leaves
// the reconciler nil-free & recoverable when caught by WithErrorHandler or ErrorBoundary.
func TestWithStrictDiagnosticsEscalatesNG0955Cleanly(t *testing.T) {
	srt := signals.NewRuntime(signals.RuntimeOptions{Scheduler: func(func()) {}})
	host := NewHost()
	itemsSig := srt.NewSignal([]int{1, 2, 1}, signals.SignalOptions[[]int]{Equal: runtime.AlwaysUpdate[[]int]})

	var caughtErr error
	rootRef := runtime.MountRoot(
		srt,
		host,
		host.RootID(),
		runtime.ViewFunc(func(m *runtime.Assembler) {
			box := m.ElemBegin(schema.VBox)
			m.Host().SetTestID(box, "strict-box")
			runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
				Items: runtime.S[[]int](itemsSig),
				KeyFn: func(v int) int { return v },
				Row: func(r *runtime.RowCtx[int, int]) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						lbl := m.ElemBegin(schema.Label)
						runtime.BindProp(m, lbl, schema.PropText, runtime.Fn(func() string {
							return fmt.Sprintf("v-%d", r.Item())
						}))
						m.ElemEnd()
					})
				},
			})
			m.ElemEnd()
		}),
		runtime.WithStrictDiagnostics(),
		runtime.WithErrorHandler(func(err any, _ []byte) {
			if e, ok := err.(error); ok {
				caughtErr = e
			}
		}),
	)
	defer rootRef.Destroy()

	var diagErr *runtime.DiagnosticError
	if !errors.As(caughtErr, &diagErr) || diagErr.Code != runtime.DiagDuplicateTrackKey {
		t.Fatalf("expected *runtime.DiagnosticError with code NG0955, got %T (%v)", caughtErr, caughtErr)
	}

	// Recover with clean unique keys -> reconciler MUST NOT nil-deref after interrupted mount!
	caughtErr = nil
	itemsSig.Set([]int{1, 2, 3})
	rootRef.Flush()
	if caughtErr != nil {
		t.Fatalf("unexpected error on subsequent clean list update: %v", caughtErr)
	}
	if got := len(host.ChildrenOf(host.MustFind("strict-box"))); got != 3 {
		t.Fatalf("expected 3 children after clean recovery, got %d", got)
	}
}

// Step 4 Acid Test 3:
// Verifies pure-Go MountRepeater KeyFn tracks reactive Signal reads just like .gx @for track
// expressions (aligned with Angular list_reconciliation.ts reactiveConsumer).
func TestRepeaterKeyFnReactiveSignalTracking(t *testing.T) {
	srt := signals.NewRuntime()
	epochSig := srt.NewSignal("v1")
	mounts := 0

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		runtime.MountRepeater(m, runtime.RepeaterConfig[int, string]{
			Items: runtime.V([]int{1, 2}),
			KeyFn: func(v int) string {
				return fmt.Sprintf("%s-%d", epochSig.Get(), v)
			},
			Row: func(r *runtime.RowCtx[int, string]) runtime.View {
				mounts++
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					id := m.ElemBegin(schema.Label)
					runtime.SetStatic(m, id, schema.PropText, r.Key())
					m.ElemEnd()
				})
			},
		})
		m.ElemEnd()
	}))
	defer app.Destroy()

	if mounts != 2 {
		t.Fatalf("expected 2 initial row mounts, got %d", mounts)
	}
	epochSig.Set("v2")
	app.Flush()
	if mounts != 4 {
		t.Fatalf("expected changing Signal inside KeyFn to re-key and remount 2 rows (total 4), got %d", mounts)
	}
}

func BenchmarkRepeater100RowsShuffleZeroAlloc(b *testing.B) {
	srt := signals.NewRuntime()
	rowsFwd := make([]int, 100)
	rowsRev := make([]int, 100)
	for i := 0; i < 100; i++ {
		rowsFwd[i] = i
		rowsRev[i] = 99 - i
	}
	// Warm up both directions once before ResetTimer so scratch buffers reach steady-state capacity.
	listSig := srt.NewSignal(rowsFwd, signals.SignalOptions[[]int]{
		Equal: runtime.AlwaysUpdate[[]int],
	})

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
			Items:      runtime.S[[]int](listSig),
			KeyFn:      func(v int) int { return v },
			TrackIndex: false,
			Row: func(r *runtime.RowCtx[int, int]) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					id := m.ElemBegin(schema.ProgressBar)
					runtime.BindProp(m, id, schema.PropScrollX, r.ItemIn())
					m.ElemEnd()
				})
			},
		})
		m.ElemEnd()
	}))
	defer app.Destroy()

	listSig.Set(rowsRev)
	app.Flush()
	listSig.Set(rowsFwd)
	app.Flush()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if (i & 1) == 0 {
			listSig.Set(rowsRev)
		} else {
			listSig.Set(rowsFwd)
		}
		app.Flush()
	}
}
