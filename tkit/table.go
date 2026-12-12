package tkit

import (
	"sort"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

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
	Cell    func(item runtime.In[T]) runtime.View
}

// TTable[T] combines a synchronized horizontally scrollable sortable column header
// with TVirtualList[T] row virtualization.
type TTable[T any] struct {
	Columns        []TableColumn[T]
	Rows           runtime.In[[]T]
	RowHeight      float32
	ViewportHeight float32
	Empty          runtime.View
	Mods           runtime.Mods
}

var tableHeaderStyle = style.NewClass("tkit.TableHeader",
	style.PaddingXY(10, 6),
	style.BgToken(style.TokenSurfaceElevated),
	style.BorderToken(1, style.TokenBorderSubtle),
)

var _tviewTTable = runtime.TView{Type: runtime.TViewComponent, Kind: "Comp", Name: "TTable", File: "table.go"}

func (tb TTable[T]) Mount(m *runtime.Assembler) {
	ui.MountComp(m, &_tviewTTable, tb.Mods, nil, tb.build)
}

func (tb TTable[T]) build(c *runtime.Ctx) runtime.View {
	sortColSig := runtime.Signal(c, "")
	sortDirSig := runtime.Signal(c, SortNone)
	scrollXSig := runtime.Signal(c, 0)
	scrollXModel := runtime.Bind[int](scrollXSig)

	sortedRows := runtime.Computed(c, func() []T {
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
	}, signals.SignalOptions[[]T]{Equal: runtime.AlwaysUpdate[[]T]})

	headerCells := make([]runtime.View, 0, len(tb.Columns))
	for _, col := range tb.Columns {
		col := col
		w := col.Width
		if w <= 0 {
			w = 120
		}
		labelIn := runtime.Fn(func() string {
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

	bodyScroll := ui.Scroll(
		TVirtualList[T]{
			Items:          runtime.S[[]T](sortedRows),
			RowHeight:      tb.RowHeight,
			ViewportHeight: tb.ViewportHeight,
			Empty:          tb.Empty,
			Row: func(rc VirtualRowCtx[T]) runtime.View {
				cells := make([]runtime.View, 0, len(tb.Columns))
				for _, col := range tb.Columns {
					w := col.Width
					if w <= 0 {
						w = 120
					}
					var cellV runtime.View
					if col.Cell != nil {
						cellV = col.Cell(rc.Item)
					}
					cells = append(cells, ui.HBox(cellV).MinSize(w, 28))
				}
				return ui.HBox(cells...).Gap(4)
			},
		},
	).ScrollModes(style.ScrollAuto, style.ScrollDisabled).ModelScrollX(scrollXModel).ExpandBoth()
	if tb.ViewportHeight > 0 {
		bodyScroll = bodyScroll.MinHeight(tb.ViewportHeight)
	}

	return ui.VBox(
		ui.Scroll(
			ui.HBox(headerCells...).Gap(4),
		).Class(tableHeaderStyle).
			ScrollModes(style.ScrollDisabled, style.ScrollDisabled).
			ModelScrollX(scrollXModel).
			ExpandH(),

		bodyScroll,
	).Gap(0).ExpandBoth()
}
