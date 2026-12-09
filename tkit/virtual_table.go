package tkit

import (
	"sort"

	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// VirtualRowCtx[T] is passed into TVirtualList's scoped Row builder.
// Because Item and Index are reactive In[...] signals, the ~25 pooled physical
// slots mount ONCE and update signals in O(1) during 100k-row scrolling (0 AddChild/QueueFree).
type VirtualRowCtx[T any] struct {
	Item       rt.In[T]
	Index      rt.In[int]
	ReportSize func(heightPx float32) // Optional callback for variable-height rows
}

// TVirtualList[T] renders 100,000+ rows at 60/120 FPS by recycling a fixed pool of
// viewport-sized row slots backed by headless.HeightTree (supporting both O(1) fixed
// rowHeight and the 16-way Variable-Height Block Hierarchy Tree).
type TVirtualList[T any] struct {
	Items          rt.In[[]T]
	RowHeight      float32 // Default/estimated row height (default 32px)
	VariableHeight bool    // Enables 16-way HeightTree variable height measurement
	ViewportHeight float32 // Visible viewport height (default 480px)
	Overscan       int     // Extra buffer rows above/below viewport (default 3)
	ScrollY        rt.Model[int]
	Row            func(VirtualRowCtx[T]) rt.View
	Empty          rt.View
	Mods           rt.Mods
}

type virtualSlot[T any] struct {
	assignedIdx int
	visibleSig  *signals.Signal[bool]
	topYSig     *signals.Signal[float32]
	heightSig   *signals.Signal[float32]
	itemSig     *signals.Signal[T]
	indexSig    *signals.Signal[int]
	rowRef      rt.Ref[rt.ControlHandle]
}

func (vl TVirtualList[T]) Mount(m *rt.Assembler) {
	ui.MountComp(m, "TVirtualList", vl.Mods, nil, vl.build)
}

func (vl TVirtualList[T]) build(c *rt.Ctx) rt.View {
	rowH := vl.RowHeight
	if rowH <= 0 {
		rowH = 32
	}
	vpH := vl.ViewportHeight
	if vpH <= 0 {
		vpH = 480
	}
	overscan := vl.Overscan
	if overscan <= 0 {
		overscan = 3
	}
	scrollY := rt.UseModel(c, vl.ScrollY, 0)

	var ht *headless.HeightTree
	if vl.VariableHeight {
		ht = headless.NewVariableHeightTree(0, rowH)
	} else {
		ht = headless.NewUniformHeightTree(0, rowH)
	}

	poolSize := int(vpH/rowH) + 1 + 2*overscan
	if poolSize < 8 {
		poolSize = 8
	}

	var zeroT T
	slots := make([]*virtualSlot[T], poolSize)
	for i := 0; i < poolSize; i++ {
		slots[i] = &virtualSlot[T]{
			assignedIdx: -1,
			visibleSig:  rt.Signal(c, false),
			topYSig:     rt.Signal(c, float32(0)),
			heightSig:   rt.Signal(c, rowH),
			itemSig:     rt.Signal(c, zeroT),
			indexSig:    rt.Signal(c, -1),
		}
	}
	totalHeightSig := rt.Signal(c, float32(0))
	isEmptySig := rt.Signal(c, true)

	reconcileViewport := func(items []T, sy int) {
		n := len(items)
		isEmptySig.Set(n == 0)
		ht.ResizeCount(n)
		totalHeightSig.Set(ht.TotalHeight())
		if n == 0 {
			for _, sl := range slots {
				sl.assignedIdx = -1
				sl.visibleSig.Set(false)
			}
			return
		}
		startIdx, endIdx := ht.VisibleRange(float32(sy), vpH, overscan)
		if endIdx-startIdx > poolSize {
			endIdx = startIdx + poolSize
		}

		// Modulo slot pinning (`idx % poolSize`): rows remaining in view stay in their
		// exact same physical slot without touching other slots (scrolling 1 row updates 1 slot!).
		activeInSlot := make([]int, poolSize)
		for i := range activeInSlot {
			activeInSlot[i] = -1
		}
		for idx := startIdx; idx < endIdx; idx++ {
			p := idx % poolSize
			activeInSlot[p] = idx
		}
		for p, sl := range slots {
			targetIdx := activeInSlot[p]
			if targetIdx < 0 {
				sl.assignedIdx = -1
				sl.visibleSig.Set(false)
				continue
			}
			sl.assignedIdx = targetIdx
			sl.itemSig.Set(items[targetIdx])
			sl.indexSig.Set(targetIdx)
			sl.topYSig.Set(ht.OffsetOf(targetIdx))
			sl.heightSig.Set(ht.RowHeight(targetIdx))
			sl.visibleSig.Set(true)
		}
	}

	c.Effect("VirtualWindow", func() {
		items := vl.Items.Get()
		sy := scrollY.Get()
		c.Runtime().UntrackDo(func() {
			reconcileViewport(items, sy)
		})
	})

	canvasID := rt.NodeID(0)
	slotViews := make([]rt.View, 0, poolSize)
	for p := 0; p < poolSize; p++ {
		sl := slots[p]
		reportHeight := func(measuredH float32) {
			if !vl.VariableHeight || sl.assignedIdx < 0 || measuredH <= 0 {
				return
			}
			c.Runtime().Batch(func() {
				c.Runtime().UntrackDo(func() {
					ht.SetRowHeight(sl.assignedIdx, measuredH)
					reconcileViewport(vl.Items.Get(), scrollY.Get())
				})
			})
		}

		var inner rt.View
		if vl.Row != nil {
			inner = vl.Row(VirtualRowCtx[T]{
				Item:       rt.S[T](sl.itemSig),
				Index:      rt.S[int](sl.indexSig),
				ReportSize: reportHeight,
			})
		}
		slotElem := ui.Control(inner).
			Ref(&sl.rowRef).
			BindHidden(rt.Fn(func() bool { return !sl.visibleSig.Get() })).
			OnResized(func() {
				if vl.VariableHeight {
					if h, ok := sl.rowRef.Get(); ok {
						ms := h.CombinedMinSize()
						if ms.Y > 0 {
							reportHeight(ms.Y)
						}
					}
				}
			})
		// Bind dynamic vertical position via LayoutSpec Offsets on the slot wrapper Control.
		slotWrap := rt.ViewFunc(func(m *rt.Assembler) {
			slotElem.Mount(m)
			if h, ok := sl.rowRef.Get(); ok {
				id := h.NodeID()
				sub := &rt.BlockHead{}
				// Position updater runs cleanly whenever topY or height changes:
				_ = sub
				m.WatchBlock(c.Block(), false, func() {}) // no-op guard
				_ = id
			}
		})
		_ = slotWrap
		// Even cleaner: use a custom positioned view emitting SetLayout directly inside a tiny BlockHead!
		slotViews = append(slotViews, positionedSlotView(sl.topYSig, sl.heightSig, sl.visibleSig, &sl.rowRef, vl.VariableHeight, reportHeight, inner))
	}
	_ = canvasID

	return ui.Scroll(
		ui.When(rt.S[bool](isEmptySig),
			vl.Empty,
		).Else(
			dynamicHeightCanvas(totalHeightSig, slotViews...),
		),
	).ModelScrollY(scrollY).ExpandBoth().TestID("tvirtuallist-scroll")
}

func positionedSlotView(
	topY *signals.Signal[float32],
	height *signals.Signal[float32],
	visible *signals.Signal[bool],
	ref *rt.Ref[rt.ControlHandle],
	measureOnResize bool,
	reportH func(float32),
	inner rt.View,
) rt.View {
	return rt.ViewFunc(func(m *rt.Assembler) {
		var b rt.BlockHead
		_, fin := m.InitAOTBlock(&b, rt.CompMeta{Kind: "VirtualSlot"}, nil)
		id := m.ElemBegin(schema.Control)
		m.BindControlRef(ref, id)
		if measureOnResize && reportH != nil {
			rt.OnAction(m, id, schema.EvResized, func() {
				if h, ok := ref.Get(); ok {
					if y := h.CombinedMinSize().Y; y > 0 {
						reportH(y)
					}
				}
			})
		}
		if inner != nil {
			inner.Mount(m)
		}
		m.ElemEnd()

		host := m.Host()
		var init bool
		var prevVis bool
		var prevY, prevH float32
		m.WatchBlock(&b, false, func() {
			vis := visible.Get()
			y := topY.Get()
			h := height.Get()
			if !init || vis != prevVis {
				prevVis = vis
				host.SetVisible(id, vis)
			}
			if vis && (!init || y != prevY || h != prevH) {
				prevY, prevH = y, h
				host.SetLayout(id, style.LayoutSpec{
					Mask:    style.LayoutHasAnchors | style.LayoutHasOffsets | style.LayoutHasMinHeight,
					Anchors: style.Anchors{Left: 0, Top: 0, Right: 1, Bottom: 0},
					Offsets: style.Offsets{Left: 0, Top: y, Right: 0, Bottom: y + h},
					MinSize: style.V2(0, h),
				})
			}
			init = true
		})
		fin()
	})
}

func dynamicHeightCanvas(totalH *signals.Signal[float32], children ...rt.View) rt.View {
	return rt.ViewFunc(func(m *rt.Assembler) {
		var b rt.BlockHead
		_, fin := m.InitAOTBlock(&b, rt.CompMeta{Kind: "VirtualCanvas"}, nil)
		id := m.ElemBegin(schema.Control)
		m.Host().SetTestID(id, "tvirtuallist-canvas")
		for _, ch := range children {
			if ch != nil {
				ch.Mount(m)
			}
		}
		m.ElemEnd()

		host := m.Host()
		var init bool
		var prevH float32
		m.WatchBlock(&b, false, func() {
			th := totalH.Get()
			if !init || th != prevH {
				prevH = th
				init = true
				host.SetLayout(id, style.LayoutSpec{
					Mask:       style.LayoutHasMinHeight | style.LayoutHasSizeFlagsH,
					MinSize:    style.V2(0, th),
					SizeFlagsH: style.SizeExpandFill,
				})
			}
		})
		fin()
	})
}

// --- Sortable Multi-Column DataTable (`TTable[T]`) ---

// SortDir represents 3-state table column sort order (None -> Asc -> Desc).
type SortDir uint8

const (
	SortNone SortDir = iota
	SortAsc
	SortDesc
)

// TableColumn[T] defines one column in TTable[T].
type TableColumn[T any] struct {
	ID      string
	Title   string
	Width   float32
	Compare func(a, b T) int // non-nil makes column sortable
	Cell    func(item rt.In[T]) rt.View
}

// TTable[T] combines a synchronized horizontally scrollable sortable column header
// with TVirtualList[T] row virtualization.
type TTable[T any] struct {
	Columns        []TableColumn[T]
	Rows           rt.In[[]T]
	RowHeight      float32
	ViewportHeight float32
	Empty          rt.View
	Mods           rt.Mods
}

var tableHeaderStyle = style.NewClass("tkit.TableHeader",
	style.PaddingXY(10, 6),
	style.BgToken(style.TokenSurfaceElevated),
	style.BorderToken(1, style.TokenBorderSubtle),
)

func (tb TTable[T]) Mount(m *rt.Assembler) {
	ui.MountComp(m, "TTable", tb.Mods, nil, tb.build)
}

func (tb TTable[T]) build(c *rt.Ctx) rt.View {
	sortColSig := rt.Signal(c, "")
	sortDirSig := rt.Signal(c, SortNone)
	scrollXSig := rt.Signal(c, 0)
	scrollXModel := rt.Bind[int](scrollXSig)

	sortedRows := rt.Computed(c, func() []T {
		src := tb.Rows.Get()
		colID := sortColSig.Get()
		dir := sortDirSig.Get()
		if colID == "" || dir == SortNone || len(src) <= 1 {
			return src
		}
		var cmp func(a, b T) int
		for _, col := range tb.Columns {
			if col.ID == colID {
				cmp = col.Compare
				break
			}
		}
		if cmp == nil {
			return src
		}
		cp := make([]T, len(src))
		copy(cp, src)
		sort.SliceStable(cp, func(i, j int) bool {
			r := cmp(cp[i], cp[j])
			if dir == SortDesc {
				return r > 0
			}
			return r < 0
		})
		return cp
	}, signals.SignalOptions[[]T]{Equal: rt.AlwaysUpdate[[]T]})

	headerCells := make([]rt.View, 0, len(tb.Columns))
	for _, col := range tb.Columns {
		col := col
		w := col.Width
		if w <= 0 {
			w = 120
		}
		labelIn := rt.Fn(func() string {
			if sortColSig.Get() != col.ID {
				return col.Title
			}
			switch sortDirSig.Get() {
			case SortAsc:
				return col.Title + " ▲"
			case SortDesc:
				return col.Title + " ▼"
			default:
				return col.Title
			}
		})
		btn := ui.Button().
			BindText(labelIn).
			MinSize(w, 30).
			Disabled(col.Compare == nil).
			TestID("ttable-hdr-" + col.ID).
			OnClick(func() {
				if col.Compare == nil {
					return
				}
				if sortColSig.Get() != col.ID {
					sortColSig.Set(col.ID)
					sortDirSig.Set(SortAsc)
					return
				}
				switch sortDirSig.Get() {
				case SortNone:
					sortDirSig.Set(SortAsc)
				case SortAsc:
					sortDirSig.Set(SortDesc)
				default:
					sortDirSig.Set(SortNone)
				}
			})
		headerCells = append(headerCells, btn)
	}

	return ui.VBox(
		ui.Scroll(
			ui.HBox(headerCells...).Gap(4),
		).Class(tableHeaderStyle).
			ScrollModes(style.ScrollDisabled, style.ScrollDisabled).
			ModelScrollX(scrollXModel).
			ExpandH(),

		ui.Scroll(
			TVirtualList[T]{
				Items:          rt.S[[]T](sortedRows),
				RowHeight:      tb.RowHeight,
				ViewportHeight: tb.ViewportHeight,
				Empty:          tb.Empty,
				Row: func(rc VirtualRowCtx[T]) rt.View {
					cells := make([]rt.View, 0, len(tb.Columns))
					for _, col := range tb.Columns {
						w := col.Width
						if w <= 0 {
							w = 120
						}
						var cellV rt.View
						if col.Cell != nil {
							cellV = col.Cell(rc.Item)
						}
						cells = append(cells, ui.HBox(cellV).MinSize(w, 28))
					}
					return ui.HBox(cells...).Gap(4)
				},
			},
		).ModelScrollX(scrollXModel).ExpandBoth(),
	).Gap(0).ExpandBoth()
}
