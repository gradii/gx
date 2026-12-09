package tkit

import (
	"fmt"

	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
)

// TSplitPane renders a 1:1 native HSplitContainer or VSplitContainer with full
// single-root Mods forwarding (even when mounted inside a suspended hidden tab).
type TSplitPane struct {
	Vertical rt.In[bool]
	Offset   rt.In[int]
	First    rt.View
	Second   rt.View
	Mods     rt.Mods
}

func (u TSplitPane) WithMods(mods rt.Mods) TSplitPane {
	u.Mods = u.Mods.Merge(mods)
	return u
}

func (u TSplitPane) Mount(m *rt.Assembler) {
	vert := u.Vertical.WithDefault(false)
	off := u.Offset.WithDefault(240)
	mergedMods := rt.Mods{
		Layout: style.LayoutSpec{
			Mask:       style.LayoutHasSizeFlagsH | style.LayoutHasSizeFlagsV,
			SizeFlagsH: style.SizeExpandFill,
			SizeFlagsV: style.SizeExpandFill,
		},
	}.Merge(u.Mods)

	if lit, ok := vert.Static(); ok {
		w := schema.HSplit
		if lit {
			w = schema.VSplit
		}
		ui.Bind(ui.NewElem(w, u.First, u.Second), schema.PropSplitOffset, off).WithMods(mergedMods).Mount(m)
		return
	}
	ui.When(vert,
		ui.Bind(ui.NewElem(schema.VSplit, u.First, u.Second), schema.PropSplitOffset, off).WithMods(mergedMods),
	).Else(
		ui.Bind(ui.NewElem(schema.HSplit, u.First, u.Second), schema.PropSplitOffset, off).WithMods(mergedMods),
	).Mount(m)
}

type tAccordionState struct {
	srt interface{ Flush() }
}

func (u *TAccordion) Init(c *rt.Ctx) {
	_ = c
}

func (u *TAccordion) headerText() string {
	arrow := "▸ "
	if u.Open.Get() {
		arrow = "▾ "
	}
	return arrow + u.Title.Get()
}

func (u *TAccordion) toggle() {
	u.Open.Set(nil, !u.Open.Get())
}

var errBoundaryStyle = style.NewClass("tkit.ErrorBoundary",
	style.PaddingAll(12),
	style.Radius(6),
	style.BgToken(style.TokenSurfaceCard),
	style.BorderToken(1, style.TokenDanger),
)

// TErrorBoundary isolates descendant Mount and Watch panics so a broken widget
// never crashes the host game/application process.
type TErrorBoundary struct {
	Fallback func(err any, reset func()) rt.View
	OnError  func(err any, stack []byte)
	Children rt.View
}

func (eb TErrorBoundary) Mount(m *rt.Assembler) {
	fb := eb.Fallback
	if fb == nil {
		fb = func(err any, reset func()) rt.View {
			return ui.Panel(
				ui.HBox(
					ui.Label(fmt.Sprintf("Widget Error: %v", err)).
						FontColor(style.Hex(0xEF4444)).
						ExpandH(),
					ui.Button("Retry").OnClick(reset),
				).Gap(8),
			).Class(errBoundaryStyle).TestID("gx-error-fallback")
		}
	}
	m.MountErrorBoundary(eb.Children, fb, eb.OnError)
}
