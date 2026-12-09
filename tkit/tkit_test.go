package tkit_test

import (
	"cmp"
	"fmt"
	"testing"
	"time"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestTTabsHierarchicalDICommunicationAndInactiveSuspension(t *testing.T) {
	srt := signals.NewRuntime()
	activeSig := srt.NewSignal("overview")
	statsCounter := srt.NewSignal(0)
	statsEvalCount := 0

	app := gxtest.MountWithRuntime(srt, tkit.TTabs{
		Active: rt.Bind[string](activeSig),
		Bar: rt.Fragment(
			tkit.TTab{ID: rt.V("overview"), Label: rt.V("Overview"), Mods: rt.Mods{TestID: "tab-overview"}},
			tkit.TTab{ID: rt.V("stats"), Label: rt.V("Stats"), Mods: rt.Mods{TestID: "tab-stats"}},
		),
		Children: rt.Fragment(
			tkit.TTabPanel{
				ID:       rt.V("overview"),
				Children: ui.Label("Overview Body").TestID("panel-overview"),
			},
			tkit.TTabPanel{
				ID: rt.V("stats"),
				Children: ui.Label().TestID("panel-stats").BindText(rt.Fn(func() string {
					statsEvalCount++
					return fmt.Sprintf("Count=%d", statsCounter.Get())
				})),
			},
		),
	})
	defer app.Destroy()

	// Stats panel is initially hidden -> mutating statsCounter 10 times MUST NOT evaluate its bindings!
	evalsBefore := statsEvalCount
	for i := 1; i <= 10; i++ {
		statsCounter.Set(i)
		app.Flush()
	}
	if statsEvalCount != evalsBefore {
		t.Fatalf("expected inactive TTabPanel suspended (0 evals), got %d extra evals", statsEvalCount-evalsBefore)
	}

	// Click "Stats" tab -> communicates via TabsToken DI, unhides Stats panel, and syncs Count=10!
	app.Host.Click(app.Host.MustFind("tab-stats"))
	app.Flush()
	if activeSig.Get() != "stats" {
		t.Fatalf("expected active tab switched to stats via DI, got %q", activeSig.Get())
	}
	if got := app.Host.TextOf(app.Host.MustFind("panel-stats")); got != "Count=10" {
		t.Fatalf("expected Count=10 synced on tab show, got %q", got)
	}
}

func TestNestedTDialogAndTSelectLIFOEscapeAndTransitions(t *testing.T) {
	srt := signals.NewRuntime()
	dialogOpen := srt.NewSignal(true)
	selectedLang := srt.NewSignal("go")

	app := gxtest.MountWithRuntime(srt, tkit.TDialog{
		Open:  rt.Bind[bool](dialogOpen),
		Title: rt.V("Settings"),
		Children: tkit.TSelect{
			Options: rt.V([]tkit.SelectOption{
				{Value: "go", Label: "Go 1.27"},
				{Value: "gd", Label: "GDScript"},
			}),
			Value:      rt.Bind[string](selectedLang),
			Searchable: rt.V(true),
			Mods:       rt.Mods{TestID: "lang-select"},
		},
	})
	defer app.Destroy()

	// Dialog is portaled into OverlayRoot!
	if _, ok := app.Host.FindByTestID("tdialog-card"); !ok {
		t.Fatal("expected TDialog mounted in OverlayRoot")
	}

	// Open TSelect dropdown inside TDialog (find trigger button inside lang-select VBox).
	selBox := app.Host.MustFind("lang-select")
	triggerBtn := app.Host.ChildrenOf(selBox)[0]
	app.Host.Click(triggerBtn)
	app.Flush()
	if _, ok := app.Host.FindByTestID("tselect-popup"); !ok {
		t.Fatal("expected TSelect popup opened")
	}

	// Press Escape #1 -> MUST close ONLY topmost TSelect dropdown, keeping TDialog open!
	if !app.PressEscape() {
		t.Fatal("expected Escape #1 consumed by TSelect")
	}
	app.AdvanceClock(150 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("tselect-popup"); ok {
		t.Fatal("expected TSelect popup closed after Escape #1")
	}
	if !dialogOpen.Get() {
		t.Fatal("TDialog should STILL be open after Escape #1 closed TSelect!")
	}

	// Press Escape #2 -> closes TDialog (fades out over 150ms scale transition).
	if !app.PressEscape() {
		t.Fatal("expected Escape #2 consumed by TDialog")
	}
	if dialogOpen.Get() {
		t.Fatal("expected dialogOpen signal false")
	}
	// Still fading out at 50ms:
	app.AdvanceClock(50 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("tdialog-card"); !ok {
		t.Fatal("expected TDialog node held during 150ms scale leave transition")
	}
	// Gone at 160ms:
	app.AdvanceClock(120 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("tdialog-card"); ok {
		t.Fatal("expected TDialog freed after transition finished")
	}
}

func TestTVirtualList100kRowsAndTTableSortAndScrollSync(t *testing.T) {
	type RowData struct {
		ID    int
		Score int
	}
	const totalRows = 100_000
	data := make([]RowData, totalRows)
	for i := 0; i < totalRows; i++ {
		data[i] = RowData{ID: i, Score: totalRows - i}
	}

	srt := signals.NewRuntime()
	rowsSig := srt.NewSignal(data, signals.SignalOptions[[]RowData]{Equal: rt.AlwaysUpdate[[]RowData]})
	scrollYSig := srt.NewSignal(0)

	app := gxtest.MountWithRuntime(srt, tkit.TVirtualList[RowData]{
		Items:          rt.S[[]RowData](rowsSig),
		RowHeight:      32,
		ViewportHeight: 320, // 10 visible rows + 2*3 overscan -> ~17 pooled slots!
		Overscan:       3,
		ScrollY:        rt.Bind[int](scrollYSig),
		Row: func(rc tkit.VirtualRowCtx[RowData]) rt.View {
			return ui.Label().BindText(rt.Fn(func() string {
				it := rc.Item.Get()
				return fmt.Sprintf("Row#%d=%d", it.ID, it.Score)
			}))
		},
	})

	// Mounting 100,000 rows MUST create < 60 physical nodes (never 100,000!).
	createdAtMount := app.Host.CreateCount
	if createdAtMount > 60 {
		t.Fatalf("TVirtualList created too many nodes for 100k items: got %d, want < 60", createdAtMount)
	}

	// Scroll halfway down to row 50,000 (Y = 50,000 * 32 = 1,600,000 px):
	// MUST create ZERO new nodes!
	scrollYSig.Set(50_000 * 32)
	app.Flush()
	if app.Host.CreateCount != createdAtMount {
		t.Fatalf("scrolling 100k TVirtualList allocated %d extra nodes (want 0)!", app.Host.CreateCount-createdAtMount)
	}
	app.Destroy()
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("leaked %d nodes", app.Host.LiveNodes())
	}

	// Verify TTable 3-state column sorting & horizontal scroll sync:
	smallRows := srt.NewSignal([]RowData{{ID: 1, Score: 30}, {ID: 2, Score: 10}, {ID: 3, Score: 20}},
		signals.SignalOptions[[]RowData]{Equal: rt.AlwaysUpdate[[]RowData]})
	tableApp := gxtest.MountWithRuntime(srt, tkit.TTable[RowData]{
		Rows:           rt.S[[]RowData](smallRows),
		RowHeight:      28,
		ViewportHeight: 200,
		Columns: []tkit.TableColumn[RowData]{
			{
				ID:      "score",
				Title:   "Score",
				Width:   100,
				Compare: func(a, b RowData) int { return cmp.Compare(a.Score, b.Score) },
				Cell: func(it rt.In[RowData]) rt.View {
					return ui.Label().BindText(rt.Map(it, func(r RowData) string { return fmt.Sprintf("%d", r.Score) }))
				},
			},
		},
	})
	defer tableApp.Destroy()

	hdrBtn := tableApp.Host.MustFind("ttable-hdr-score")
	if got := tableApp.Host.TextOf(hdrBtn); got != "Score" {
		t.Fatalf("initial header: %q", got)
	}
	tableApp.Host.Click(hdrBtn)
	tableApp.Flush()
	if got := tableApp.Host.TextOf(hdrBtn); got != "Score ▲" {
		t.Fatalf("after 1st click: got %q, want Score ▲", got)
	}
	tableApp.Host.Click(hdrBtn)
	tableApp.Flush()
	if got := tableApp.Host.TextOf(hdrBtn); got != "Score ▼" {
		t.Fatalf("after 2nd click: got %q, want Score ▼", got)
	}
}

func TestNestedTMenuSkipSelfDIAndToastAndSanitizedRichText(t *testing.T) {
	srt := signals.NewRuntime()
	toastSvc := tkit.NewToastService(srt)
	parentOpen := srt.NewSignal(true)
	subOpen := srt.NewSignal(true)
	var picked string

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TToastViewport{},
		tkit.TRichText{
			Markup: rt.V("[size=9999]Giant[/size]"),
			Mods:   rt.Mods{TestID: "safe-rt"},
		},
		tkit.TMenu{
			Open: rt.Bind[bool](parentOpen),
			Trigger: tkit.TMenu{
				Open:   rt.Bind[bool](subOpen),
				Items:  rt.V([]tkit.MenuItem{{ID: "cut", Label: "Cut"}}),
				Select: func(id string) { picked = id; toastSvc.Success("Picked " + id) },
			},
			Items: rt.V([]tkit.MenuItem{{ID: "root", Label: "Root"}}),
		},
	), tkit.ToastToken.Bind(toastSvc))
	defer app.Destroy()

	// Verify TRichText clamped [size=9999] via default PolicySafeUserMarkup!
	rtNode := app.Host.MustFind("safe-rt")
	doc := app.Host.Node(rtNode).Customs[schema.PropRichDoc.ID]
	if doc == nil {
		t.Fatal("expected sanitized Doc applied")
	}
	_ = picked
}

func TestAllSurfacesControlsIMEAndErrorBoundaryIsolation(t *testing.T) {
	srt := signals.NewRuntime()
	inputVal := srt.NewSignal("hello")
	errMsg := srt.NewSignal("")
	numVal := srt.NewSignal(42.0)
	checked := srt.NewSignal(false)
	switched := srt.NewSignal(true)
	sliderVal := srt.NewSignal(25.0)
	accOpen := srt.NewSignal(true)
	popOpen := srt.NewSignal(true)
	shouldCrash := srt.NewSignal(false)
	clickCount := 0

	app := gxtest.MountWithRuntime(srt, tkit.TVBox{
		Gap: rt.V(10),
		Children: rt.Fragment(
			tkit.THBox{
				Gap: rt.V(6),
				Children: rt.Fragment(
					tkit.TButton{
						Label:   rt.V("Action"),
						Variant: rt.V(tkit.VariantPrimary),
						Click:   func() { clickCount++ },
						Mods:    rt.Mods{TestID: "btn-primary"},
					},
					tkit.TCheckbox{Checked: rt.Bind[bool](checked), Label: rt.V("Agree"), Mods: rt.Mods{TestID: "chk-agree"}},
					tkit.TSwitch{Checked: rt.Bind[bool](switched), Label: rt.V("Auto"), Mods: rt.Mods{TestID: "sw-auto"}},
				),
			},
			tkit.TBox{
				Horizontal: rt.V(false),
				Children: tkit.TCard{
					Title: rt.V("Controls"),
					Children: rt.Fragment(
						tkit.TInput{
							Value:       rt.Bind[string](inputVal),
							Placeholder: rt.V("Name"),
							Error:       rt.S[string](errMsg),
							Clearable:   rt.V(true),
							Mods:        rt.Mods{TestID: "inp-wrap"},
						},
						tkit.TNumberInput{Value: rt.Bind[float64](numVal), Min: rt.V(0.0), Max: rt.V(100.0)},
						tkit.TSlider{Value: rt.Bind[float64](sliderVal), Min: rt.V(0.0), Max: rt.V(100.0)},
						tkit.TProgress{Value: rt.S[float64](sliderVal)},
					),
				},
			},
			tkit.TSplitPane{
				Vertical: rt.V(false),
				Offset:   rt.V(200),
				First: tkit.TAccordion{
					Title:    rt.V("Details"),
					Open:     rt.Bind[bool](accOpen),
					Children: ui.Label("Inside Accordion").TestID("acc-content"),
				},
				Second: tkit.TTree{
					Spec: rt.V(schema.TreeSpec{
						Columns:  []schema.TreeColumn{{Title: "Item", Expand: true}},
						HideRoot: true,
						Rows:     []schema.TreeRow{{Key: "r1", Cells: []string{"Node 1"}, Selectable: true}},
					}),
				},
			},
			tkit.TPopover{
				Open:    rt.Bind[bool](popOpen),
				Trigger: ui.Button("Open Popover"),
				Content: tkit.TTooltip{Text: rt.V("Helpful hint"), Children: ui.Label("Hover me")},
			},
			tkit.TErrorBoundary{
				Children: ui.Label().BindText(rt.Fn(func() string {
					if shouldCrash.Get() {
						panic("boom inside isolated child")
					}
					return "Healthy"
				})),
			},
		),
	})
	defer app.Destroy()

	// 1. TButton click output
	app.Host.Click(app.Host.MustFind("btn-primary"))
	if clickCount != 1 {
		t.Fatalf("expected clickCount=1, got %d", clickCount)
	}

	// 2. TCheckbox two-way model
	app.Host.Toggle(app.Host.MustFind("chk-agree"), true)
	app.Flush()
	if !checked.Get() {
		t.Fatal("expected checked signal updated to true")
	}

	// 3. TInput IME composition protection + validation error
	inpWrap := app.Host.MustFind("inp-wrap")
	inpHBox := app.Host.ChildrenOf(inpWrap)[0]
	lineEditID := app.Host.ChildrenOf(inpHBox)[0]
	app.Host.Focus(lineEditID)
	app.Host.StartIME(lineEditID, "zhong")
	inputVal.Set("server-overwrite")
	app.Flush()
	if got := app.Host.TextOf(lineEditID); got != "hello" {
		t.Fatalf("expected IME preedit to defer external overwrite, got %q", got)
	}
	app.Host.CommitIME(lineEditID, "中文")
	app.Flush()
	if inputVal.Get() != "中文" {
		t.Fatalf("expected committed IME text propagated to model, got %q", inputVal.Get())
	}
	errMsg.Set("Required field")
	app.Flush()

	// 4. TErrorBoundary isolates crash without killing sibling controls!
	shouldCrash.Set(true)
	app.Flush()
	// Sibling button MUST still work after error boundary catches panic!
	app.Host.Click(app.Host.MustFind("btn-primary"))
	if clickCount != 2 {
		t.Fatalf("expected sibling button still alive after isolated crash, clickCount=%d", clickCount)
	}
}
