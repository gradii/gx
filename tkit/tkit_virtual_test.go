package tkit_test

import (
	"cmp"
	"fmt"
	"sort"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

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
	rowsSig := srt.NewSignal(data, signals.SignalOptions[[]RowData]{Equal: runtime.AlwaysUpdate[[]RowData]})
	scrollYSig := srt.NewSignal(0)

	app := gxtest.MountWithRuntime(srt, tkit.TVirtualList[RowData]{
		Items:          runtime.S[[]RowData](rowsSig),
		RowHeight:      32,
		ViewportHeight: 320, // 10 visible rows + 2*3 overscan -> ~17 pooled slots
		Overscan:       3,
		ScrollY:        runtime.Bind[int](scrollYSig),
		Row: func(rc tkit.VirtualRowCtx[RowData]) runtime.View {
			return ui.Label().BindText(runtime.Fn(func() string {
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
		t.Fatalf("scrolling 100k TVirtualList allocated %d extra nodes (want 0)", app.Host.CreateCount-createdAtMount)
	}
	app.Destroy()
	if app.Host.LiveNodes() != 0 {
		t.Fatalf("leaked %d nodes", app.Host.LiveNodes())
	}

	// Verify TTable 3-state column sorting & horizontal scroll sync:
	smallRows := srt.NewSignal([]RowData{{ID: 1, Score: 30}, {ID: 2, Score: 10}, {ID: 3, Score: 20}},
		signals.SignalOptions[[]RowData]{Equal: runtime.AlwaysUpdate[[]RowData]})
	tableApp := gxtest.MountWithRuntime(srt, tkit.TTable[RowData]{
		Rows:           runtime.S[[]RowData](smallRows),
		RowHeight:      28,
		ViewportHeight: 200,
		Mods:           runtime.Mods{TestID: "table-root"},
		Columns: []tkit.TableColumn[RowData]{
			{
				ID:      "score",
				Title:   "Score",
				Width:   100,
				Compare: func(a, b RowData) int { return cmp.Compare(a.Score, b.Score) },
				Cell: func(it runtime.In[RowData]) runtime.View {
					return ui.Label().BindText(runtime.Map(it, func(r RowData) string { return fmt.Sprintf("%d", r.Score) }))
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

	// Horizontal scroll on body Scroll syncs header Scroll via shared ModelScrollX!
	tableVBox := tableApp.Host.MustFind("table-root")
	hdrScroll := tableApp.Host.ChildrenOf(tableVBox)[0]
	bodyScroll := tableApp.Host.ChildrenOf(tableVBox)[1]
	tableApp.Host.UserScrollX(bodyScroll, 145)
	tableApp.Flush()
	if gotX, _ := tableApp.Host.ScrollOffset(hdrScroll); gotX != 145 {
		t.Fatalf("expected header ScrollX synced to 145, got %d", gotX)
	}
}

func TestTVirtualList100kVariableHeightDynamicMeasurementAndNonOverlappingOffsets(t *testing.T) {
	const totalRows = 100_000
	const estRowH float32 = 32
	items := make([]int, totalRows)
	for i := range items {
		items[i] = i
	}

	srt := signals.NewRuntime()
	itemsSig := srt.NewSignal(items, signals.SignalOptions[[]int]{Equal: runtime.AlwaysUpdate[[]int]})
	scrollYSig := srt.NewSignal(0)

	app := gxtest.MountWithRuntime(srt, tkit.TVirtualList[int]{
		Items:          runtime.S[[]int](itemsSig),
		RowHeight:      estRowH,
		VariableHeight: true,
		ViewportHeight: 240,
		Overscan:       2,
		ScrollY:        runtime.Bind[int](scrollYSig),
		Row: func(rc tkit.VirtualRowCtx[int]) runtime.View {
			return ui.Label().BindText(runtime.Fn(func() string {
				return fmt.Sprintf("VarRow#%d", rc.Item.Get())
			}))
		},
	})
	defer app.Destroy()

	createdAtMount := app.Host.CreateCount
	if createdAtMount > 90 {
		t.Fatalf("variable-height 100k TVirtualList allocated too many nodes: %d", createdAtMount)
	}

	canvasID := app.Host.MustFind("tvirtuallist-canvas")
	if gotH := app.Host.Node(canvasID).MinSize.Y; gotH != float32(totalRows)*estRowH {
		t.Fatalf("initial canvas height=%v, want %v", gotH, float32(totalRows)*estRowH)
	}

	type visibleSlot struct {
		slotID runtime.NodeID
		text   string
		top    float32
		bottom float32
	}
	collectVisibleSlots := func() []visibleSlot {
		var out []visibleSlot
		for _, slotID := range app.Host.ChildrenOf(canvasID) {
			n := app.Host.Node(slotID)
			if !n.Visible {
				continue
			}
			lblID := app.Host.ChildrenOf(slotID)[0]
			out = append(out, visibleSlot{
				slotID: slotID,
				text:   app.Host.TextOf(lblID),
				top:    n.Layout.Offsets.Top,
				bottom: n.Layout.Offsets.Bottom,
			})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].top < out[j].top })
		return out
	}

	findSlotByText := func(want string) runtime.NodeID {
		for _, s := range collectVisibleSlots() {
			if s.text == want {
				return s.slotID
			}
		}
		t.Fatalf("visible slot %q not found", want)
		return 0
	}

	// Report dynamic measured heights on rows 0, 1, 2 via ResizeNode (40px, 96px, 24px),
	// also verifying shrinking row 2 from 96px -> 24px works cleanly without clamping!
	app.Host.ResizeNode(findSlotByText("VarRow#0"), style.V2(300, 40))
	app.Flush()
	app.Host.ResizeNode(findSlotByText("VarRow#1"), style.V2(300, 96))
	app.Flush()
	slot2 := findSlotByText("VarRow#2")
	app.Host.ResizeNode(slot2, style.V2(300, 96))
	app.Flush()
	app.Host.ResizeNode(slot2, style.V2(300, 24))
	app.Flush()

	// Total height MUST equal 100,000*32 + (40-32) + (96-32) + (24-32) = 3,200,064 px!
	wantTotalH := float32(totalRows)*estRowH + (40 - estRowH) + (96 - estRowH) + (24 - estRowH)
	if gotH := app.Host.Node(canvasID).MinSize.Y; gotH != wantTotalH {
		t.Fatalf("measured canvas total height=%v, want %v", gotH, wantTotalH)
	}

	// Verify exact non-overlapping Offsets.Top / Offsets.Bottom across all visible slots!
	vis := collectVisibleSlots()
	if len(vis) < 5 {
		t.Fatalf("expected >= 5 visible slots, got %d", len(vis))
	}
	wantTops := []struct {
		text   string
		top    float32
		bottom float32
	}{
		{"VarRow#0", 0, 40},
		{"VarRow#1", 40, 136},
		{"VarRow#2", 136, 160},
		{"VarRow#3", 160, 192},
	}
	for i, w := range wantTops {
		if vis[i].text != w.text || vis[i].top != w.top || vis[i].bottom != w.bottom {
			t.Fatalf("slot[%d] got {%s [%.1f..%.1f]}, want {%s [%.1f..%.1f]}",
				i, vis[i].text, vis[i].top, vis[i].bottom, w.text, w.top, w.bottom)
		}
	}
	for i := 1; i < len(vis); i++ {
		if vis[i].top < vis[i-1].bottom {
			t.Fatalf("overlapping slots detected at %d: prev=[%.1f..%.1f] cur=[%.1f..%.1f]",
				i, vis[i-1].top, vis[i-1].bottom, vis[i].top, vis[i].bottom)
		}
		if vis[i].top != vis[i-1].bottom {
			t.Fatalf("unexpected vertical gap between contiguous visible rows at %d: prev.Bottom=%.1f cur.Top=%.1f",
				i, vis[i-1].bottom, vis[i].top)
		}
	}

	// Scroll to Y=140px (inside VarRow#2 [136..160), overscan=2 keeps VarRow#0.. in view;
	// scroll to Y=300px where first visible row at 300px is VarRow#7 because 40+96+24+4*32 = 288 <= 300 < 320,
	// so with overscan=2 VisibleRange starts at VarRow#5 at exact Top = 160 + 2*32 = 224px!).
	scrollYSig.Set(300)
	app.Flush()
	visScrolled := collectVisibleSlots()
	if len(visScrolled) == 0 || visScrolled[0].text != "VarRow#5" || visScrolled[0].top != 224 {
		t.Fatalf("at scrollY=300 expected first overscan slot VarRow#5 at Top=224, got %+v", visScrolled[0])
	}
	for i := 1; i < len(visScrolled); i++ {
		if visScrolled[i].top != visScrolled[i-1].bottom {
			t.Fatalf("non-contiguous slot offsets after scroll at %d: %+v vs %+v", i, visScrolled[i-1], visScrolled[i])
		}
	}

	// Scroll deep to row 75,000 -> 0 extra node allocations!
	scrollYSig.Set(2_400_064)
	app.Flush()
	if app.Host.CreateCount != createdAtMount {
		t.Fatalf("scrolling variable-height 100k list allocated %d extra nodes (want 0)", app.Host.CreateCount-createdAtMount)
	}
}
