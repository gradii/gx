package tkit

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// VirtualRowCtx[T] is passed into TVirtualList's scoped Row builder.
// Because Item and Index are reactive In[...] signals, the ~25 pooled physical
// slots mount ONCE and update signals in O(1) during 100k-row scrolling (0 AddChild/QueueFree).
type VirtualRowCtx[T any] struct {
	Item       runtime.In[T]
	Index      runtime.In[int]
	ReportSize func(heightPx float32) // Optional callback for variable-height rows
}

// TVirtualList[T] renders 100,000+ rows at 60/120 FPS by recycling a fixed pool of
// viewport-sized row slots backed by headless.HeightTree (supporting both O(1) fixed
// rowHeight and the 16-way Variable-Height Block Hierarchy Tree).
type TVirtualList[T any] struct {
	Items          runtime.In[[]T]
	RowHeight      float32 // Default/estimated row height (default 32px)
	VariableHeight bool    // Enables 16-way HeightTree variable height measurement
	ViewportHeight float32 // Visible viewport height (default 480px)
	Overscan       int     // Extra buffer rows above/below viewport (default 3)
	ScrollY        runtime.Model[int]
	Row            func(VirtualRowCtx[T]) runtime.View
	Empty          runtime.View
	Mods           runtime.Mods
}

type virtualSlot[T any] struct {
	assignedIdx int
	visibleSig  *signals.Signal[bool]
	topYSig     *signals.Signal[float32]
	heightSig   *signals.Signal[float32]
	itemSig     *signals.Signal[T]
	indexSig    *signals.Signal[int]
	rowRef      runtime.Ref[runtime.ControlHandle]
}

var (
	_tviewTVirtualList  = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "TVirtualList", File: "virtual_list.go"}
	_tviewVirtualSlot   = runtime.TView{Type: runtime.TViewEmbedded, Kind: "VirtualSlot"}
	_tviewVirtualCanvas = runtime.TView{Type: runtime.TViewEmbedded, Kind: "VirtualCanvas"}
)

func (vl TVirtualList[T]) Mount(m *runtime.Assembler) {
	ui.MountComp(m, &_tviewTVirtualList, vl.Mods, nil, vl.build)
}

func (vl TVirtualList[T]) build(c *runtime.Ctx) runtime.View {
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
	scrollY := runtime.UseModel(c, vl.ScrollY, 0)

	var ht *headless.HeightTree
	if vl.VariableHeight {
		ht = headless.NewVariableHeightTree(0, rowH)
	} else {
		ht = headless.NewUniformHeightTree(0, rowH)
	}

	poolSize := int(vpH/rowH) + 1 + 2*overscan
	// In variable-height mode rows may shrink below the initial estimate (e.g. 24px vs 32px),
	// fitting more rows simultaneously inside vpH; allocate headroom so shorter rows never clip.
	if vl.VariableHeight {
		minRowH := rowH * 0.5
		if minRowH < 16 {
			minRowH = 16
		}
		if alt := int(vpH/minRowH) + 1 + 2*overscan; alt > poolSize {
			poolSize = alt
		}
	}
	if poolSize < 8 {
		poolSize = 8
	}

	var zeroT T
	slots := make([]*virtualSlot[T], poolSize)
	for i := 0; i < poolSize; i++ {
		slots[i] = &virtualSlot[T]{
			assignedIdx: -1,
			visibleSig:  runtime.Signal(c, false),
			topYSig:     runtime.Signal(c, float32(0)),
			heightSig:   runtime.Signal(c, rowH),
			itemSig:     runtime.Signal(c, zeroT),
			indexSig:    runtime.Signal(c, -1),
		}
	}
	totalHeightSig := runtime.Signal(c, float32(0))
	isEmptySig := runtime.Signal(c, true)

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

	if vl.VariableHeight {
		measuredHeights := make([]float32, poolSize)
		c.AfterRenderEffect(runtime.AfterRenderSpec{
			EarlyRead: func() {
				// Track list items, scroll offset, and visible slot items so unrelated
				// HUD updates (e.g. 60Hz FPS counters) trigger 0 row measurements.
				_ = vl.Items.Get()
				_ = scrollY.Get()
				for p, sl := range slots {
					measuredHeights[p] = 0
					if !sl.visibleSig.Get() || sl.assignedIdx < 0 {
						continue
					}
					_ = sl.itemSig.Get()
					if h, ok := sl.rowRef.Get(); ok {
						if y := h.CombinedMinSize().Y; y > 0 {
							measuredHeights[p] = y
						}
					}
				}
			},
			Write: func() {
				anyChanged := false
				for p, sl := range slots {
					mh := measuredHeights[p]
					if sl.assignedIdx < 0 || mh <= 0 {
						continue
					}
					if ht.RowHeight(sl.assignedIdx) != mh {
						ht.SetRowHeight(sl.assignedIdx, mh)
						anyChanged = true
					}
				}
				if anyChanged {
					reconcileViewport(vl.Items.Get(), scrollY.Get())
				}
			},
		})
	}

	slotViews := make([]runtime.View, 0, poolSize)
	for p := 0; p < poolSize; p++ {
		sl := slots[p]
		reportHeight := func(measuredH float32) {
			if !vl.VariableHeight || sl.assignedIdx < 0 || measuredH <= 0 {
				return
			}
			if ht.RowHeight(sl.assignedIdx) == measuredH {
				return
			}
			c.Runtime().Batch(func() {
				c.Runtime().UntrackDo(func() {
					ht.SetRowHeight(sl.assignedIdx, measuredH)
					reconcileViewport(vl.Items.Get(), scrollY.Get())
				})
			})
		}

		var inner runtime.View
		if vl.Row != nil {
			inner = vl.Row(VirtualRowCtx[T]{
				Item:       runtime.S[T](sl.itemSig),
				Index:      runtime.S[int](sl.indexSig),
				ReportSize: reportHeight,
			})
		}
		slotViews = append(slotViews, positionedSlotView(
			sl.topYSig,
			sl.heightSig,
			sl.visibleSig,
			&sl.rowRef,
			vl.VariableHeight,
			reportHeight,
			inner,
		))
	}

	scrollElem := ui.Scroll(
		ui.When(runtime.S[bool](isEmptySig),
			vl.Empty,
		).Else(
			dynamicHeightCanvas(totalHeightSig, slotViews...),
		),
	).ModelScrollY(scrollY).ExpandBoth().TestID("tvirtuallist-scroll")
	if vl.ViewportHeight > 0 {
		scrollElem = scrollElem.MinHeight(vl.ViewportHeight)
	}
	return scrollElem
}

func positionedSlotView(
	topY *signals.Signal[float32],
	height *signals.Signal[float32],
	visible *signals.Signal[bool],
	ref *runtime.Ref[runtime.ControlHandle],
	measureOnResize bool,
	reportH func(float32),
	inner runtime.View,
) runtime.View {
	return runtime.ViewFunc(func(m *runtime.Assembler) {
		var b runtime.BlockHead
		m.EnterAOTSub(&b, &_tviewVirtualSlot)
		slotWidget := schema.Control
		if measureOnResize {
			slotWidget = schema.Margin
		}
		id := m.ElemBegin(slotWidget)
		m.BindControlRef(ref, id)
		if measureOnResize && reportH != nil {
			runtime.OnAction(m, id, schema.EvResized, func() {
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
				mask := style.LayoutHasAnchors | style.LayoutHasOffsets
				var minSz style.Vec2
				if !measureOnResize {
					mask |= style.LayoutHasMinHeight
					minSz = style.V2(0, h)
				}
				host.SetLayout(id, style.LayoutSpec{
					Mask:    mask,
					Anchors: style.Anchors{Left: 0, Top: 0, Right: 1, Bottom: 0},
					Offsets: style.Offsets{Left: 0, Top: y, Right: 0, Bottom: y + h},
					MinSize: minSz,
				})
			}
			init = true
		})
		m.LeaveAOT()
	})
}

func dynamicHeightCanvas(totalH *signals.Signal[float32], children ...runtime.View) runtime.View {
	return runtime.ViewFunc(func(m *runtime.Assembler) {
		var b runtime.BlockHead
		m.EnterAOTSub(&b, &_tviewVirtualCanvas)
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
		m.LeaveAOT()
	})
}
