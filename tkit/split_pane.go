package tkit

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
)

// TSplitPane renders a 1:1 native HSplitContainer or VSplitContainer with full
// single-root Mods forwarding (even when mounted inside a suspended hidden tab).
type TSplitPane struct {
	Vertical runtime.In[bool]
	Offset   runtime.In[int]
	First    runtime.View
	Second   runtime.View
	Mods     runtime.Mods
}

func (u TSplitPane) WithMods(mods runtime.Mods) TSplitPane {
	u.Mods = u.Mods.Merge(mods)
	return u
}

func (u TSplitPane) Mount(m *runtime.Assembler) {
	vert := u.Vertical.WithDefault(false)
	off := u.Offset.WithDefault(240)
	mergedMods := runtime.Mods{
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
