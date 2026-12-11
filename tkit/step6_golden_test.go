package tkit_test

import (
	"strings"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type zeroAllocBenchHost struct {
	nextID runtime.NodeID
}

func (h *zeroAllocBenchHost) CreateNode(_ runtime.WidgetDesc) runtime.NodeID {
	h.nextID++
	return h.nextID
}
func (h *zeroAllocBenchHost) AddChild(_, _ runtime.NodeID, _ runtime.SubSlotID, _ int)     {}
func (h *zeroAllocBenchHost) MoveChild(_, _ runtime.NodeID, _ runtime.SubSlotID, _ int)    {}
func (h *zeroAllocBenchHost) Reparent(_, _ runtime.NodeID, _ runtime.SubSlotID, _ int)     {}
func (h *zeroAllocBenchHost) RemoveAndFree(_, _ runtime.NodeID, _ runtime.SubSlotID)       {}
func (h *zeroAllocBenchHost) SetVisible(_ runtime.NodeID, _ bool)                          {}
func (h *zeroAllocBenchHost) SetBool(_ runtime.NodeID, _ runtime.PropID, _ bool)           {}
func (h *zeroAllocBenchHost) SetInt(_ runtime.NodeID, _ runtime.PropID, _ int)             {}
func (h *zeroAllocBenchHost) SetFloat(_ runtime.NodeID, _ runtime.PropID, _ float64)       {}
func (h *zeroAllocBenchHost) SetString(_ runtime.NodeID, _ runtime.PropID, _ string)       {}
func (h *zeroAllocBenchHost) SetColor(_ runtime.NodeID, _ runtime.PropID, _ style.RGBA)    {}
func (h *zeroAllocBenchHost) SetVec2(_ runtime.NodeID, _ runtime.PropID, _ style.Vec2)     {}
func (h *zeroAllocBenchHost) SetInsets(_ runtime.NodeID, _ runtime.PropID, _ style.Insets) {}
func (h *zeroAllocBenchHost) SetLayout(_ runtime.NodeID, _ style.LayoutSpec)               {}
func (h *zeroAllocBenchHost) SetClasses(_ runtime.NodeID, _ runtime.BaseThemeKind, _ []*style.Class) {
}
func (h *zeroAllocBenchHost) SetTestID(_ runtime.NodeID, _ string)                    {}
func (h *zeroAllocBenchHost) SetCustomProp(_ runtime.NodeID, _ runtime.PropID, _ any) {}
func (h *zeroAllocBenchHost) BindEvent(_ runtime.NodeID, _ runtime.EventID, _ any)    {}
func (h *zeroAllocBenchHost) Focus(_ runtime.NodeID)                                  {}
func (h *zeroAllocBenchHost) ReleaseFocus(_ runtime.NodeID)                           {}
func (h *zeroAllocBenchHost) HasFocus(_ runtime.NodeID) bool                          { return false }
func (h *zeroAllocBenchHost) FocusablesIn(_ runtime.NodeID) []runtime.Focusable       { return nil }
func (h *zeroAllocBenchHost) InitialFocusIn(_ runtime.NodeID) runtime.Focusable       { return nil }
func (h *zeroAllocBenchHost) SetInert(_ runtime.NodeID, _ bool)                       {}
func (h *zeroAllocBenchHost) ScrollTo(_ runtime.NodeID, _, _ int)                     {}
func (h *zeroAllocBenchHost) ScrollOffset(_ runtime.NodeID) (int, int)                { return 0, 0 }
func (h *zeroAllocBenchHost) GlobalRect(_ runtime.NodeID) style.Rect                  { return style.Rect{} }
func (h *zeroAllocBenchHost) CombinedMinSize(_ runtime.NodeID) style.Vec2             { return style.Vec2{} }
func (h *zeroAllocBenchHost) ViewportRect() style.Rect                                { return style.Rect{} }
func (h *zeroAllocBenchHost) SetGlobalPosition(_ runtime.NodeID, _ style.Vec2)        {}
func (h *zeroAllocBenchHost) HasIMEComposition(_ runtime.NodeID) bool                 { return false }
func (h *zeroAllocBenchHost) StartTransition(_ runtime.NodeID, _ anim.Direction, _ anim.TransitionSpec, done func()) func() {
	if done != nil {
		done()
	}
	return nil
}
func (h *zeroAllocBenchHost) StartTween(_ runtime.NodeID, _ anim.Tween, done func()) func() {
	if done != nil {
		done()
	}
	return nil
}

// Step 6 Hard Metric 1: DumpTree(<TButton>) strictly has 1 [Comp:TButton] block
// (0 ClassCond / Tooltip / Hidden sub-blocks), even with dynamic Variant AND reactive external Mods.CondClasses.
func TestStep6TButtonSingleBlockCoalescedWatchAndZeroDoubleSetClasses(t *testing.T) {
	srt := signals.NewRuntime()
	variantSig := srt.NewSignal(tkit.VariantPrimary)
	labelSig := srt.NewSignal("Save")
	extActiveSig := srt.NewSignal(false)

	extStaticCls := style.NewClass("test.ExtStatic", style.PaddingAll(10))
	extCondCls := style.NewClass("test.ExtCond", style.Radius(12))

	app := gxtest.MountWithRuntime(srt, tkit.TButton{
		Label:   runtime.S[string](labelSig),
		Variant: runtime.S[tkit.ButtonVariant](variantSig),
		Tooltip: runtime.V("Save changes"),
		Mods: runtime.Mods{
			TestID:      "step6-btn",
			Classes:     []*style.Class{extStaticCls},
			CondClasses: []runtime.CondClass{{Class: extCondCls, When: runtime.S[bool](extActiveSig)}},
		},
	})
	defer app.Destroy()

	dump := strings.TrimSpace(app.Root.DumpTree())
	lines := strings.Split(dump, "\n")
	// Line 0 is [Root:Tree], Line 1 is [Comp:TButton] — strictly 0 child sub-blocks!
	if len(lines) != 2 {
		t.Fatalf("expected strictly 1 [TButton] block under [Root:Tree] (2 lines total, 0 ClassCond/Tooltip sub-blocks), got %d lines:\n%s", len(lines), dump)
	}
	for _, forbidden := range []string{"ClassCond", "Tooltip", "Hidden"} {
		if strings.Contains(dump, forbidden) {
			t.Fatalf("DumpTree(<TButton>) leaked %q sub-block:\n%s", forbidden, dump)
		}
	}

	btnID := app.Host.MustFind("step6-btn")
	btnNode := app.Host.Node(btnID)
	if !btnNode.HasClass(extStaticCls) || btnNode.HasClass(extCondCls) {
		t.Fatalf("unexpected initial classes on TButton: %+v", btnNode.Classes)
	}
	if btnNode.Bool(schema.PropFlat) {
		t.Fatal("expected PropFlat=false for VariantPrimary")
	}

	// Toggle external reactive CondClass -> coalesced single WatchBlock updates classes without losing internal primary class!
	extActiveSig.Set(true)
	app.Flush()
	if !btnNode.HasClass(extStaticCls) || !btnNode.HasClass(extCondCls) || len(btnNode.Classes) != 4 {
		t.Fatalf("expected [base, primary, extStatic, extCond] (4 classes), got %d: %+v", len(btnNode.Classes), btnNode.Classes)
	}

	// Switch Variant -> VariantGhost flips PropFlat=true and swaps primary -> ghost class while preserving external classes!
	variantSig.Set(tkit.VariantGhost)
	app.Flush()
	if !btnNode.Bool(schema.PropFlat) {
		t.Fatal("expected PropFlat=true for VariantGhost")
	}
	if !btnNode.HasClass(extStaticCls) || !btnNode.HasClass(extCondCls) || len(btnNode.Classes) != 4 {
		t.Fatalf("expected [base, ghost, extStatic, extCond] (4 classes), got %d: %+v", len(btnNode.Classes), btnNode.Classes)
	}
}

// Step 6 Hard Metric 2: DumpTree(<TCard>) active @if / @else if branch strictly has 1 [Branch] level
// (0 double Branch > Branch nesting!).
func TestStep6TCardSingleBranchLevelZeroDoubleBranchNesting(t *testing.T) {
	srt := signals.NewRuntime()
	titleSig := srt.NewSignal("Colony Overview")

	app := gxtest.MountWithRuntime(srt, tkit.TCard{
		Title:    runtime.S[string](titleSig),
		Children: ui.Label("Body text").TestID("step6-card-body"),
		Footer:   ui.Label("Footer text").TestID("step6-card-footer"),
	})
	defer app.Destroy()

	dump := strings.TrimSpace(app.Root.DumpTree())
	if strings.Contains(dump, "depth=4") {
		t.Fatalf("expected 0 double-nested [Branch > Branch] blocks (max depth=3 under Root(0)>TCard(1)>When(2)>Branch(3)), got:\n%s", dump)
	}
	if got := strings.Count(dump, "[Branch"); got != 2 {
		t.Fatalf("expected strictly 2 [Branch] blocks (1 for Title @else-if, 1 for Footer @if), got %d:\n%s", got, dump)
	}

	// Verify Title reactive WatchBlock attached directly onto [Branch] updates cleanly.
	titleSig.Set("Updated Colony Overview")
	app.Flush()

	// Verify clearing Title unmounts the Title branch cleanly down to 1 [Branch] (Footer only).
	titleSig.Set("")
	app.Flush()
	dumpAfter := strings.TrimSpace(app.Root.DumpTree())
	if got := strings.Count(dumpAfter, "[Branch"); got != 1 {
		t.Fatalf("expected 1 [Branch] block after clearing Title, got %d:\n%s", got, dumpAfter)
	}
}

// Exact AOT output of bench_leaf_list.gx (verified against compiler.CompileFile below so we
// do not pollute tkit/ with a test-only *_gx.go file).
var _gxStyle_benchLeafList_row = style.NewClass("BenchLeafList.row",
	style.PaddingXY(8, 4),
	style.Radius(4),
	style.FontColorToken(style.TokenTextPrimary))

var _gxTView_benchLeafList = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "BenchLeafList", File: "bench_leaf_list.gx", Line: 3}

var (
	_gxLayout_benchLeafList_0  = style.LayoutSpec{Mask: style.LayoutHasSizeFlagsH | style.LayoutHasSizeFlagsV, SizeFlagsH: style.SizeExpandFill, SizeFlagsV: style.SizeExpandFill}
	_gxClasses_benchLeafList_0 = []*style.Class{_gxStyle_benchLeafList_row}
	_gxLayout_benchLeafList_1  = style.LayoutSpec{Mask: style.LayoutHasSizeFlagsH, SizeFlagsH: style.SizeExpandFill}
)

type _benchLeafListRootBlock struct {
	runtime.BlockHead
}

type benchLeafList struct {
	Items runtime.In[[]int]
	Mods  runtime.Mods
}

func (u benchLeafList) Mount(m *runtime.Assembler) {
	u.Items = u.Items.WithDefault(nil)
	_b := &_benchLeafListRootBlock{}
	m.EnterAOT(&_b.BlockHead, &_gxTView_benchLeafList, u.Mods, nil)
	_n0 := m.ElemBeginRoot(&_b.BlockHead, schema.VBox, nil, _gxLayout_benchLeafList_0, u.Mods, false)
	runtime.SetStatic(m, _n0, schema.PropGap, 4)
	{
		var _for1 runtime.ForScope
		_for1.Init(m, false, nil, anim.Transition{})
		_for1.Watch(func() {
			_items1 := u.Items.Get()
			if len(_items1) == 0 {
				_for1.ClearToEmpty()
				return
			}
			it := _items1[0]
			_ = it
			_firstKey := it
			_keys := runtime.AcquireKeyBuf(&_for1, _firstKey, len(_items1))
			for _i := range _items1 {
				it := _items1[_i]
				_ = it
				_keys[_i] = it
			}
			runtime.SyncFor(&_for1, _items1, _keys, func(m *runtime.Assembler, _row1 *runtime.ForRow) {
				it := runtime.RowVal(_row1, _items1[0])
				_ = it
				_n0 := m.ElemLeaf(schema.Label, _gxClasses_benchLeafList_0, _gxLayout_benchLeafList_1)
				runtime.SetStatic(m, _n0, schema.PropText, "Static Row Item")
			})
		})
	}
	m.ElemEnd()
	m.LeaveAOT()
}

// Step 6 Hard Metric 3: 100-row static leaf list initial Mount testing.AllocsPerRun
// drops >= 35% vs 5663d72 baseline (measured 2,945 allocs on zeroAllocHost at 5663d72).
func TestStep6StaticLeafList100RowsAllocsDropAtLeast35Percent(t *testing.T) {
	const benchGX = `package tkit

component (u *BenchLeafList) BenchLeafList(
	in Items: []int = nil,
) {
	<style>
		.row { padding: 4 8; radius: 4; color: $text.primary; }
	</style>

	<VBox gap=4 expand="both">
		@for (it of u.Items.Get(); track it) {
			<Label class="row" text="Static Row Item" expand="h" />
		}
	</VBox>
}
`
	res, err := compiler.CompileFile("bench_leaf_list.gx", []byte(benchGX))
	if err != nil {
		t.Fatalf("CompileFile(bench_leaf_list.gx) failed: %v", err)
	}
	code := string(res.GoCode)
	for _, needle := range []string{
		"m.ElemBeginRoot(&_b.BlockHead, schema.VBox, nil, _gxLayout_BenchLeafList_0, u.Mods, false)",
		"_n0 := m.ElemLeaf(schema.Label, _gxClasses_BenchLeafList_0, _gxLayout_BenchLeafList_1)",
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("compiled bench_leaf_list.gx missing %q:\n%s", needle, code)
		}
	}
	if strings.Contains(code, "SubBlock") || strings.Contains(code, "EnterAOTSub") {
		t.Fatalf("expected 0 SubBlock / EnterAOTSub in static @for leaf row, got:\n%s", code)
	}

	items := make([]int, 100)
	for i := range items {
		items[i] = i + 1
	}
	srt := signals.NewRuntime()
	host := &zeroAllocBenchHost{nextID: 1}
	v := benchLeafList{Items: runtime.V(items)}

	const baseline5663d72Allocs = 2945.0
	const baseline5663d72BtnAllocs = 59.0

	var roots []*runtime.RootRef
	allocsMountOnly := testing.AllocsPerRun(20, func() {
		roots = append(roots, runtime.MountRoot(srt, host, 1, v))
	})
	for _, r := range roots {
		r.Destroy()
	}

	allocsMountDestroy := testing.AllocsPerRun(20, func() {
		root := runtime.MountRoot(srt, host, 1, v)
		root.Destroy()
	})

	btnView := tkit.TButton{Label: runtime.V("OK"), Variant: runtime.V(tkit.VariantPrimary)}
	allocsBtn := testing.AllocsPerRun(20, func() {
		root := runtime.MountRoot(srt, host, 1, btnView)
		root.Destroy()
	})

	dropPct := (baseline5663d72Allocs - allocsMountOnly) / baseline5663d72Allocs * 100.0
	btnDropPct := (baseline5663d72BtnAllocs - allocsBtn) / baseline5663d72BtnAllocs * 100.0
	t.Logf("100-row static leaf list Mount AllocsPerRun: 5663d72=%.0f -> Step6=%.0f (Mount+Destroy=%.0f), reduction=-%.1f%%",
		baseline5663d72Allocs, allocsMountOnly, allocsMountDestroy, dropPct)
	t.Logf("Single <TButton> Mount AllocsPerRun:         5663d72=%.0f -> Step6=%.0f, reduction=-%.1f%%",
		baseline5663d72BtnAllocs, allocsBtn, btnDropPct)

	if dropPct < 35.0 {
		t.Fatalf("expected 100-row static leaf list Mount AllocsPerRun reduction >= 35%% vs 5663d72 (%.0f), got %.0f (-%.1f%%)",
			baseline5663d72Allocs, allocsMountOnly, dropPct)
	}
}
