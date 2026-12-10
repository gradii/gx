package gxtest

import (
	"testing"
	"time"

	"github.com/gradii/gx/gxtest/internal/letprobe"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// Step 10 Acid Test: A single .gx template block referencing `@let stats = u.Calc()`
// across 4 bindings MUST invoke u.Calc() strictly 1 time per flush (0 times while
// born hidden) and execute steady-state flushes at 0 B/op, 0 allocs/op.
func TestStep10LetFourBindingsSingleEvalPerFlushZeroAllocAndHiddenSuspension(t *testing.T) {
	titles := [4]string{"Cycle-0", "Cycle-1", "Cycle-2", "Cycle-3"}
	hints := [4]string{"Hint-0", "Hint-1", "Hint-2", "Hint-3"}
	footers := [4]string{"Foot-0", "Foot-1", "Foot-2", "Foot-3"}

	// 1. Born hidden -> 0 initial evaluations of @let stats = u.Calc()!
	{
		srt := signals.NewRuntime()
		idxSig := srt.NewSignal(0)
		hiddenCalls := 0
		hiddenApp := MountWithRuntime(srt, (letprobe.StatsFourBindings{}).WithMods(runtime.Mods{
			Hidden: runtime.V(true),
		}))
		_ = idxSig
		if hiddenCalls != 0 {
			t.Fatalf("expected 0 Calc() calls while born hidden, got %d", hiddenCalls)
		}
		hiddenApp.Destroy()
	}

	// Verify born-hidden with real CalcFn wired:
	{
		srt := signals.NewRuntime()
		idxSig := srt.NewSignal(0)
		hiddenCalls := 0
		comp := letprobe.StatsFourBindings{}
		comp.CalcFn = func() letprobe.DerivedStats {
			hiddenCalls++
			i := idxSig.Get() & 3
			return letprobe.DerivedStats{Title: titles[i]}
		}
		hiddenApp := MountWithRuntime(srt, comp.WithMods(runtime.Mods{Hidden: runtime.V(true)}))
		idxSig.Set(1)
		hiddenApp.Flush()
		if hiddenCalls != 0 {
			t.Fatalf("expected 0 Calc() calls while hidden across mount + update, got %d", hiddenCalls)
		}
		hiddenApp.Destroy()
	}

	// 2. Visible mount & updates: 4 bindings -> strictly 1 Calc() call per flush & 0 allocs/op!
	srt := signals.NewRuntime()
	stepSig := srt.NewSignal(0)
	calcCalls := 0

	comp := letprobe.StatsFourBindings{}
	comp.CalcFn = func() letprobe.DerivedStats {
		calcCalls++
		s := stepSig.Get()
		i := s & 3
		return letprobe.DerivedStats{
			Version: s,
			Title:   titles[i],
			Tooltip: hints[i],
			Footer:  footers[i],
			Alert:   (s & 1) == 1,
		}
	}

	app := MountWithRuntime(srt, comp)
	defer app.Destroy()

	if calcCalls != 1 {
		t.Fatalf("expected strictly 1 Calc() call on initial mount across 4 bindings, got %d", calcCalls)
	}
	titleNode := app.Host.Node(app.Host.MustFind("let4-title"))
	footerNode := app.Host.Node(app.Host.MustFind("let4-footer"))
	if titleNode.Text() != "Cycle-0" || titleNode.Tooltip() != "Hint-0" || footerNode.Text() != "Foot-0" {
		t.Fatalf("initial @let 4-binding values mismatch: title=%q tip=%q footer=%q",
			titleNode.Text(), titleNode.Tooltip(), footerNode.Text())
	}

	for step := 1; step <= 10; step++ {
		stepSig.Set(step)
		app.Flush()
		if calcCalls != step+1 {
			t.Fatalf("step %d expected strictly 1 Calc() call per flush (total %d), got %d",
				step, step+1, calcCalls)
		}
	}
	if titleNode.Text() != "Cycle-2" || footerNode.Text() != "Foot-2" {
		t.Fatalf("final @let 4-binding values mismatch: title=%q footer=%q", titleNode.Text(), footerNode.Text())
	}

	nextStep := 11
	allocs := testing.AllocsPerRun(200, func() {
		nextStep++
		stepSig.Set(nextStep)
		app.Flush()
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on steady-state @let 4-binding flush, got %.2f", allocs)
	}
}

func TestStep10LetCrossScopeMemoizedAcrossIfForChildLazyPropAndClick(t *testing.T) {
	codesA := []string{"C-1", "C-2"}
	codesB := []string{"D-1", "D-2", "D-3"}

	// 1. Born hidden -> Tier-2 lazy NewComputed runs 0 times!
	{
		srt := signals.NewRuntime()
		verSig := srt.NewSignal(1)
		hiddenCalls := 0
		comp := letprobe.CrossScopePanel{}
		comp.CalcFn = func() letprobe.DerivedStats {
			hiddenCalls++
			return letprobe.DerivedStats{Version: verSig.Get()}
		}
		hiddenApp := MountWithRuntime(srt, comp.WithMods(runtime.Mods{Hidden: runtime.V(true)}))
		verSig.Set(2)
		hiddenApp.Flush()
		if hiddenCalls != 0 {
			t.Fatalf("expected 0 Tier-2 Calc() calls while born hidden, got %d", hiddenCalls)
		}
		hiddenApp.Destroy()
	}

	// 2. Visible mount: WatchBlock + MiniBadge(LazyProp) + @if + @for + @Click share 1 single Calc() run!
	srt := signals.NewRuntime()
	verSig := srt.NewSignal(10)
	calcCalls := 0
	exportedVer := 0

	comp := letprobe.CrossScopePanel{}
	comp.CalcFn = func() letprobe.DerivedStats {
		calcCalls++
		v := verSig.Get()
		if v == 10 {
			return letprobe.DerivedStats{
				Version:   10,
				Title:     "Order-10",
				Badge:     "ACTIVE",
				Footer:    "Ready",
				ShowExtra: true,
				Codes:     codesA,
			}
		}
		return letprobe.DerivedStats{
			Version:   v,
			Title:     "Order-20",
			Badge:     "DONE",
			Footer:    "Archived",
			ShowExtra: false,
			Codes:     codesB,
		}
	}
	comp.ExportFn = func(v int) {
		exportedVer = v
	}

	app := MountWithRuntime(srt, comp)
	defer app.Destroy()

	if calcCalls != 1 {
		t.Fatalf("expected strictly 1 memoized Calc() call across 5 scopes on mount, got %d", calcCalls)
	}
	if got := app.Host.Node(app.Host.MustFind("cross-title")).Text(); got != "Order-10" {
		t.Fatalf("unexpected cross-title %q", got)
	}
	if got := app.Host.Node(app.Host.MustFind("let-mini-badge")).Text(); got != "ACTIVE" {
		t.Fatalf("unexpected child LazyProp badge %q", got)
	}
	if got := app.Host.Node(app.Host.MustFind("cross-extra")).Text(); got != "Ready!" {
		t.Fatalf("unexpected nested @if @let extra %q", got)
	}

	// Clicking @Click reads memoized @let value with 0 extra Calc() calls!
	app.Host.Click(app.Host.MustFind("cross-export-btn"))
	app.Flush()
	if exportedVer != 10 || calcCalls != 1 {
		t.Fatalf("expected @Click export ver=10 with 0 extra Calc() calls, got ver=%d calls=%d", exportedVer, calcCalls)
	}

	// Reactive update to ver=20 -> strictly 1 Calc() call (total 2), hides @if branch, updates badge & @Click!
	verSig.Set(20)
	app.Flush()
	if calcCalls != 2 {
		t.Fatalf("expected strictly 1 Calc() call on update (total 2), got %d", calcCalls)
	}
	if got := app.Host.Node(app.Host.MustFind("let-mini-badge")).Text(); got != "DONE" {
		t.Fatalf("unexpected updated badge %q", got)
	}
	if _, exists := app.Host.FindByTestID("cross-extra"); exists {
		t.Fatal("expected @if ShowExtra=false branch unmounted")
	}
	app.Host.Click(app.Host.MustFind("cross-export-btn"))
	app.Flush()
	if exportedVer != 20 || calcCalls != 2 {
		t.Fatalf("expected @Click export ver=20 with 0 extra Calc() calls, got ver=%d calls=%d", exportedVer, calcCalls)
	}
}

func TestStep10LetLexicalBlockScopingResetAndTypedBinaryInference(t *testing.T) {
	srt := signals.NewRuntime()
	widthSig := srt.NewSignal(float32(80))
	timeoutSig := srt.NewSignal(500 * time.Millisecond)
	shiftSig := srt.NewSignal(uint(3))
	showSig := srt.NewSignal(true)

	app := MountWithRuntime(srt, letprobe.LexicalScopeAndTypedPanel{
		Width:     runtime.S(widthSig),
		Timeout:   runtime.S(timeoutSig),
		Shift:     runtime.S(shiftSig),
		ShowInner: runtime.S(showSig),
	})
	defer app.Destroy()

	// 1. Sibling <HBox> blocks reuse `@let tag` and `@let aux` (even with different types int vs string),
	//    `<HBox 1>` reads outer `tag` in `@let tag = tag + "-left"`, and after `</HBox>` `tag` resets to `"root"`!
	if got := app.Host.Node(app.Host.MustFind("scope-left")).Text(); got != "root-left#7" {
		t.Fatalf("expected first <HBox> scoped @let to equal 'root-left#7', got %q", got)
	}
	if got := app.Host.Node(app.Host.MustFind("scope-right")).Text(); got != "right#ok" {
		t.Fatalf("expected second <HBox> scoped @let to equal 'right#ok', got %q", got)
	}
	if got := app.Host.Node(app.Host.MustFind("scope-reset-after")).Text(); got != "root" {
		t.Fatalf("expected @let tag after </HBox> to reset back to outer 'root', got %q", got)
	}
	if got := app.Host.Node(app.Host.MustFind("scope-typed-inner")).Text(); got != "right/ok/40/1s/2s/3s/8" {
		t.Fatalf("unexpected typed/binary @let inner output: %q", got)
	}

	// 2. Reactive updates propagate through float32, time.Duration, and uint64 shift Computed[T]s!
	widthSig.Set(250)
	timeoutSig.Set(1500 * time.Millisecond)
	shiftSig.Set(5)
	app.Flush()

	if got := app.Host.Node(app.Host.MustFind("scope-typed-inner")).Text(); got != "right/ok/125/3s/2s/3s/32" {
		t.Fatalf("unexpected updated typed/binary @let inner output: %q", got)
	}
}

// zeroCopyRetainingHost wraps *Host and retains the exact []*style.Class slice reference
// passed to SetClasses WITHOUT copying, verifying that neither K<=4 static combo tables
// nor K>4 / external-Mods dynamic slices ever alias, clear, or corrupt previously handed slices.
type zeroCopyRetainingHost struct {
	*Host
	retained map[runtime.NodeID][]*style.Class
	history  [][]*style.Class
}

func (z *zeroCopyRetainingHost) SetClasses(id runtime.NodeID, base runtime.BaseThemeKind, classes []*style.Class) {
	z.retained[id] = classes
	z.history = append(z.history, classes)
	z.Host.SetClasses(id, base, classes)
}

func TestStep10ClassComboAndFallbackZeroAliasingForRetainingHost(t *testing.T) {
	rawHost := NewHost()
	retHost := &zeroCopyRetainingHost{
		Host:     rawHost,
		retained: make(map[runtime.NodeID][]*style.Class),
	}
	srt := signals.NewRuntime()

	alertSig := srt.NewSignal(true)
	extCondSig := srt.NewSignal(true)
	fiveMaskSig := srt.NewSignal(0b10101)
	extCls := style.NewClass("ext-static")
	extCondCls := style.NewClass("ext-cond")

	cardPlain := letprobe.StatsFourBindings{}
	cardPlain.CalcFn = func() letprobe.DerivedStats {
		return letprobe.DerivedStats{Title: "plain", Alert: alertSig.Get()}
	}
	cardWithExt := letprobe.StatsFourBindings{}
	cardWithExt.CalcFn = func() letprobe.DerivedStats {
		return letprobe.DerivedStats{Title: "ext", Alert: alertSig.Get()}
	}

	root := runtime.MountRoot(srt, retHost, rawHost.RootID(), runtime.ViewFunc(func(m *runtime.Assembler) {
		cardPlain.Mount(m)
		cardWithExt.WithMods(runtime.Mods{
			Classes: []*style.Class{extCls},
			CondClasses: []runtime.CondClass{
				{Class: extCondCls, When: runtime.Fn(func() bool { return extCondSig.Get() })},
			},
		}).Mount(m)
		(letprobe.FiveCondFallbackCard{Mask: runtime.S(fiveMaskSig)}).Mount(m)
	}))
	defer root.Destroy()

	// Flip classes across multiple flushes so any shared scratch buffer or clear() would corrupt earlier slices!
	for step := 0; step < 6; step++ {
		alertSig.Set(step%2 == 0)
		extCondSig.Set(step%3 != 0)
		fiveMaskSig.Set((step * 7) & 0x1f)
		root.Flush()
	}

	if len(retHost.history) < 10 {
		t.Fatalf("expected >= 10 SetClasses invocations recorded in zero-copy history, got %d", len(retHost.history))
	}
	for hi, sl := range retHost.history {
		for ci, c := range sl {
			if c == nil {
				t.Fatalf("slice aliasing corruption detected: history[%d][%d] was wiped to nil!", hi, ci)
			}
		}
	}
	nodeA := rawHost.MustFind("five-cond-a")
	nodeB := rawHost.MustFind("five-cond-b")
	if len(retHost.retained[nodeA]) == 0 || len(retHost.retained[nodeB]) == 0 {
		t.Fatalf("expected non-empty retained slices on five-cond nodes")
	}
	if &retHost.retained[nodeA][0] == &retHost.retained[nodeB][0] {
		t.Fatalf("expected independent backing arrays for K=5 dynamic fallback slices across sibling widgets")
	}
}

func BenchmarkSteadyStateAOTLet4BindingsZeroAlloc(b *testing.B) {
	titles := [4]string{"A", "B", "C", "D"}
	hints := [4]string{"H0", "H1", "H2", "H3"}
	footers := [4]string{"F0", "F1", "F2", "F3"}

	srt := signals.NewRuntime()
	stepSig := srt.NewSignal(0)
	comp := letprobe.StatsFourBindings{}
	comp.CalcFn = func() letprobe.DerivedStats {
		s := stepSig.Get()
		i := s & 3
		return letprobe.DerivedStats{
			Version: s,
			Title:   titles[i],
			Tooltip: hints[i],
			Footer:  footers[i],
			Alert:   (s & 1) == 1,
		}
	}

	app := MountWithRuntime(srt, comp)
	defer app.Destroy()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 1; i <= b.N; i++ {
		stepSig.Set(i)
		app.Flush()
	}
}
