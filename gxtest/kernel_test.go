package gxtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// Sample AOT-shaped flat block component (verifying dual-track equivalence with DynamicBlock).
type aotPlayerRow struct {
	Name  runtime.In[string]
	Ping  runtime.In[int]
	Ready runtime.In[bool]
	Mods  runtime.Mods
}

type aotPlayerRowBlock struct {
	runtime.BlockHead
	n0, n1, n2, n3 runtime.NodeID
	init           bool
	prev0          string
	prev1          int
	prev2          bool
}

var aotPlayerRowTView = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "AOTPlayerRow"}

func (p aotPlayerRow) Mount(m *runtime.Assembler) {
	b := &aotPlayerRowBlock{}
	m.EnterAOT(&b.BlockHead, &aotPlayerRowTView, p.Mods, nil)
	host := m.Host()

	b.n0 = m.ElemBegin(schema.HBox)
	runtime.SetStatic(m, b.n0, schema.PropGap, 6)
	{
		b.n1 = m.ElemBegin(schema.Label)
		m.ElemEnd()
		b.n2 = m.ElemBegin(schema.Label)
		m.ElemEnd()
		b.n3 = m.ElemBegin(schema.CheckBox)
		runtime.SetStatic(m, b.n3, schema.PropDisabled, true)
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
	m.LeaveAOT()
}

func TestHostOptionsViewportGlobalPositionResizeAndInteractions(t *testing.T) {
	defaultHost := NewHost()
	if got := defaultHost.ViewportRect(); got.Size != style.V2(DefaultViewportWidth, DefaultViewportHeight) {
		t.Fatalf("expected default 1280x720 viewport, got %+v", got)
	}

	var triggerRef runtime.Ref[runtime.ControlHandle]
	var popupRef runtime.Ref[runtime.ControlHandle]
	var lastKey schema.KeyEvent
	resizeEvents := 0

	customVP := style.Rect{Pos: style.V2(0, 0), Size: style.V2(800, 600)}
	app := NewAppWithOptions(runtime.ViewFunc(func(m *runtime.Assembler) {
		trig := m.ElemBegin(schema.Button)
		m.Host().SetTestID(trig, "trigger")
		m.BindControlRef(&triggerRef, trig)
		runtime.On(m, trig, schema.EvKeyDown, func(ev schema.KeyEvent) {
			lastKey = ev
		})
		m.ElemEnd()

		m.MountPortal("popover", runtime.ViewFunc(func(m *runtime.Assembler) {
			pop := m.ElemBegin(schema.Panel)
			m.Host().SetTestID(pop, "popup")
			m.BindControlRef(&popupRef, pop)
			runtime.OnAction(m, pop, schema.EvResized, func() {
				resizeEvents++
			})
			m.ElemEnd()
		}), anim.Transition{})
	}), HostOptions{Viewport: customVP})
	defer app.Destroy()

	if got := app.Host.ViewportRect(); got != customVP {
		t.Fatalf("expected custom viewport %+v, got %+v", customVP, got)
	}

	trigID := app.Host.MustFind("trigger")
	popID := app.Host.MustFind("popup")

	// Place trigger near bottom-right corner of 800x600 viewport so popup must auto-flip to TopStart & clamp X.
	trigRect := style.Rect{Pos: style.V2(700, 550), Size: style.V2(80, 32)}
	app.Host.SetMockGeometry(trigID, trigRect, trigRect.Size)
	app.Host.SetMockGeometry(popID, style.Rect{Size: style.V2(180, 140)}, style.V2(180, 140))

	cfg := headless.DefaultAnchorConfig(headless.BottomStart)
	detach := headless.BindPopupAnchor(&popupRef, &triggerRef, cfg)
	defer detach()

	wantInitial := headless.ComputePlacement(trigRect, style.V2(180, 140), customVP, cfg.Placement, cfg.Gap, cfg.ViewportMargin)
	gotRect := app.Host.GlobalRect(popID)
	if !wantInitial.Flipped || gotRect.Pos != wantInitial.Pos {
		t.Fatalf("expected flipped popup placement %+v, got rect %+v", wantInitial, gotRect)
	}

	// Dynamically resize popup via ResizeNode -> must update size, fire EvResized, and re-anchor synchronously!
	app.Host.ResizeNode(popID, style.V2(220, 200))
	if resizeEvents != 1 {
		t.Fatalf("expected ResizeNode to fire EvResized once, got %d", resizeEvents)
	}
	wantResized := headless.ComputePlacement(trigRect, style.V2(220, 200), customVP, cfg.Placement, cfg.Gap, cfg.ViewportMargin)
	if got := app.Host.GlobalRect(popID); got.Pos != wantResized.Pos || got.Size != style.V2(220, 200) {
		t.Fatalf("expected re-anchored rect {Pos:%+v Size:(220,200)}, got %+v", wantResized.Pos, got)
	}

	// Verify Focus, DispatchKey (targeting focused node when id == 0), and Blur.
	app.Host.Focus(trigID)
	if !app.Host.HasFocus(trigID) {
		t.Fatal("expected trigger focused")
	}
	app.Host.DispatchKey(0, schema.KeyEvent{Key: "ArrowDown", Shift: true})
	if lastKey.Key != "ArrowDown" || !lastKey.Shift {
		t.Fatalf("expected ArrowDown+Shift dispatched to focused node, got %+v", lastKey)
	}
	app.Host.Blur(trigID)
	if app.Host.HasFocus(trigID) {
		t.Fatal("expected trigger blurred")
	}
}

func TestTopologicalParentFirstFlushPreventsChildNilDereference(t *testing.T) {
	type User struct{ Name string }
	srt := signals.NewRuntime()
	userSig := srt.NewSignal[*User](&User{Name: "Ada"})
	tickSig := srt.NewSignal(1)

	childEvaluationsOnNil := 0
	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountConditional([]runtime.CondClause{
			{
				Cond: runtime.Fn(func() bool { return userSig.Get() != nil }),
				Render: runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "UserDetail"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							id := m.ElemBegin(schema.Label)
							runtime.BindProp(m, id, schema.PropText, runtime.Fn(func() string {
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

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(
			&runtime.TView{Kind: "Comp", Name: "Drawer"},
			runtime.Mods{Hidden: runtime.S[bool](hiddenSig), TestID: "drawer"},
			nil,
			func(_ *runtime.Ctx) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					id := m.ElemBegin(schema.Label)
					m.Host().SetTestID(id, "lbl")
					runtime.BindProp(m, id, schema.PropText, runtime.Fn(func() string {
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

func TestTwoWayModelCJKIMECompositionGuardAndKeyReset(t *testing.T) {
	srt := signals.NewRuntime()
	querySig := srt.NewSignal("init")
	entityKey := srt.NewSignal(101)
	mountCounter := 0

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		runtime.MountKeyed(m, runtime.S[int](entityKey), func(_ int) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "Editor"}, runtime.Mods{}, func(_ *runtime.Ctx) {
					mountCounter++
				}, func(_ *runtime.Ctx) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						id := m.ElemBegin(schema.LineEdit)
						m.Host().SetTestID(id, "edit")
						runtime.BindModel(m, id, schema.ModelText, runtime.Bind[string](querySig))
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
	app.Host.SetIMEComposition(editID, true, "zhong")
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
	app.Host.TypeText(editID, "hello")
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

// Gap F: Single-root component receiving external Mods.Tooltip (static string AND reactive signal)
// writes schema.PropTooltip (runtime.TooltipPropID) onto its root host node, while multi-root Fragment
// components reject external Mods.Tooltip cleanly.
func TestGapFExternalModsTooltipStaticAndReactiveForwarding(t *testing.T) {
	srt := signals.NewRuntime()
	dynTipSig := srt.NewSignal("Dynamic tooltip v1")
	aotTipSig := srt.NewSignal("Player row tip v1")
	activeClsSig := srt.NewSignal(false)

	baseCls := style.NewClass("test.Base", style.PaddingAll(4))
	activeCls := style.NewClass("test.Active", style.Radius(6))
	extCls := style.NewClass("test.Ext", style.PaddingAll(10))

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		{
			// 1. DynamicBlock single-root component with static external Mods.Tooltip
			m.MountDynamic(
				&runtime.TView{Kind: "Comp", Name: "StaticTipBadge"},
				runtime.Mods{
					TestID:  "static-tip-comp",
					Tooltip: runtime.V("Static badge tooltip"),
				},
				nil,
				func(_ *runtime.Ctx) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						pid := m.ElemBegin(schema.Panel)
						m.ApplyStyleAndMods(pid, schema.Panel.BaseTheme, style.LayoutSpec{}, []*style.Class{baseCls}, nil, runtime.Mods{}, nil)
						m.ElemEnd()
					})
				},
			)

			// 2. DynamicBlock single-root component with reactive external Mods.Tooltip + reactive internal CondClass + external Class
			m.MountDynamic(
				&runtime.TView{Kind: "Comp", Name: "ReactiveTipBadge"},
				runtime.Mods{
					TestID:  "reactive-tip-comp",
					Classes: []*style.Class{extCls},
					Tooltip: runtime.S[string](dynTipSig),
				},
				nil,
				func(_ *runtime.Ctx) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						pid := m.ElemBegin(schema.Panel)
						m.ApplyStyleAndMods(
							pid,
							schema.Panel.BaseTheme,
							style.LayoutSpec{},
							[]*style.Class{baseCls},
							[]runtime.CondClass{{Class: activeCls, When: runtime.S[bool](activeClsSig)}},
							runtime.Mods{},
							nil,
						)
						m.ElemEnd()
					})
				},
			)

			// 3. AOT-compiled single-root component receiving reactive external Mods.Tooltip
			aotPlayerRow{
				Name:  runtime.V("Ada"),
				Ping:  runtime.V(12),
				Ready: runtime.V(true),
				Mods: runtime.Mods{
					TestID:  "aot-tip-comp",
					Tooltip: runtime.S[string](aotTipSig),
				},
			}.Mount(m)
		}
		m.ElemEnd()
	})

	app := MountWithRuntime(srt, view)
	defer app.Destroy()

	if runtime.TooltipPropID == 0 || runtime.TooltipPropID != schema.PropTooltip.ID {
		t.Fatalf("expected runtime.TooltipPropID (%d) wired to schema.PropTooltip.ID (%d)", runtime.TooltipPropID, schema.PropTooltip.ID)
	}

	staticNode := app.Host.Node(app.Host.MustFind("static-tip-comp"))
	if got := staticNode.Tooltip(); got != "Static badge tooltip" {
		t.Fatalf("static Mods.Tooltip mismatch: got %q, want %q", got, "Static badge tooltip")
	}

	reactiveID := app.Host.MustFind("reactive-tip-comp")
	if got := app.Host.TooltipOf(reactiveID); got != "Dynamic tooltip v1" {
		t.Fatalf("initial reactive Mods.Tooltip mismatch: got %q", got)
	}
	if !app.Host.Node(reactiveID).HasClass(extCls) || !app.Host.Node(reactiveID).HasClass(baseCls) {
		t.Fatal("expected both baseCls and extCls present on single root")
	}

	aotID := app.Host.MustFind("aot-tip-comp")
	if got := app.Host.TooltipOf(aotID); got != "Player row tip v1" {
		t.Fatalf("initial AOT Mods.Tooltip mismatch: got %q", got)
	}

	// Update reactive tooltip signals & internal conditional class -> must preserve extCls AND update PropTooltip!
	dynTipSig.Set("Dynamic tooltip v2")
	aotTipSig.Set("Player row tip v2")
	activeClsSig.Set(true)
	app.Flush()

	if got := app.Host.TooltipOf(reactiveID); got != "Dynamic tooltip v2" {
		t.Fatalf("updated reactive Mods.Tooltip mismatch: got %q", got)
	}
	if got := app.Host.TooltipOf(aotID); got != "Player row tip v2" {
		t.Fatalf("updated AOT Mods.Tooltip mismatch: got %q", got)
	}
	if !app.Host.Node(reactiveID).HasClass(activeCls) || !app.Host.Node(reactiveID).HasClass(extCls) {
		t.Fatalf("expected merged classes [baseCls, activeCls, extCls] preserved after reactive CondClass toggle, got %+v", app.Host.Node(reactiveID).Classes)
	}

	// Verify multi-root Fragment component panics when given external Mods.Tooltip.
	func() {
		defer func() {
			rec := recover()
			if rec == nil || !strings.Contains(fmt.Sprint(rec), "multi-root fragment") {
				t.Fatalf("expected multi-root fragment panic for external Mods.Tooltip, got %v", rec)
			}
		}()
		Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountDynamic(
				&runtime.TView{Kind: "Comp", Name: "MultiRootFrag"},
				runtime.Mods{Tooltip: runtime.V("illegal on fragment")},
				nil,
				func(_ *runtime.Ctx) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						m.ElemBegin(schema.Label)
						m.ElemEnd()
						m.ElemBegin(schema.Label)
						m.ElemEnd()
					})
				},
			)
		}))
	}()
}

func BenchmarkSteadyStateAOTBlockFlushZeroAlloc(b *testing.B) {
	srt := signals.NewRuntime()
	nameSig := srt.NewSignal("PlayerOne")
	pingSig := srt.NewSignal(42)
	readySig := srt.NewSignal(false)

	app := MountWithRuntime(srt, aotPlayerRow{
		Name:  runtime.S[string](nameSig),
		Ping:  runtime.S[int](pingSig),
		Ready: runtime.S[bool](readySig),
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

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "Counter"}, runtime.Mods{}, nil, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				id := m.ElemBegin(schema.ProgressBar)
				runtime.BindProp(m, id, schema.PropScrollX, runtime.S[int](valSig))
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
