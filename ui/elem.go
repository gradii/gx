// Package ui provides the Pure-Go (Option A) 1:1 native Godot 4 declarative
// element and control-flow constructors. Every constructor returns an immutable
// blueprint implementing runtime.View (Mount(*runtime.Assembler)) with zero VDOM diffing.
package ui

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
)

type elemOp func(m *runtime.Assembler, id runtime.NodeID)

type subSlotEntry struct {
	slot  runtime.SubSlotID
	views []runtime.View
}

// Elem is a composable zero-VDOM blueprint for a 1:1 native Godot 4 widget.
type Elem struct {
	widget   runtime.WidgetDesc
	ops      []elemOp
	mods     runtime.Mods
	classes  []*style.Class
	conds    []runtime.CondClass
	layout   style.LayoutSpec
	ref      *runtime.Ref[runtime.ControlHandle]
	children []runtime.View
	subSlots []subSlotEntry
}

// NewElem creates a raw 1:1 widget blueprint for any registered WidgetDesc
// (including third-party custom controls).
func NewElem(w runtime.WidgetDesc, children ...runtime.View) Elem {
	return Elem{widget: w, children: children}
}

func (e Elem) withOp(op elemOp) Elem {
	cp := make([]elemOp, len(e.ops)+1)
	copy(cp, e.ops)
	cp[len(e.ops)] = op
	e.ops = cp
	return e
}

// Mount implements runtime.View.
func (e Elem) Mount(m *runtime.Assembler) {
	id := m.ElemBegin(e.widget)
	if e.ref != nil {
		m.BindControlRef(e.ref, id)
	}
	for _, op := range e.ops {
		op(m, id)
	}
	hasChildren := len(e.children) > 0 || len(e.subSlots) > 0
	if hasChildren && e.mods.Hidden.IsSet() {
		modsNoHidden := e.mods
		modsNoHidden.Hidden = runtime.In[bool]{}
		m.ApplyStyleAndMods(id, e.widget.BaseTheme, e.layout, e.classes, e.conds, modsNoHidden, nil)
		m.MountHiddenChildren(id, e.mods.Hidden, runtime.ViewFunc(func(m *runtime.Assembler) {
			e.mountChildren(m)
		}))
		m.ElemEnd()
		return
	}
	m.ApplyStyleAndMods(id, e.widget.BaseTheme, e.layout, e.classes, e.conds, e.mods, nil)
	e.mountChildren(m)
	m.ElemEnd()
}

func (e Elem) mountChildren(m *runtime.Assembler) {
	for _, sub := range e.subSlots {
		prev := m.SubSlotBegin(sub.slot)
		for _, ch := range sub.views {
			if ch != nil {
				ch.Mount(m)
			}
		}
		m.SubSlotEnd(prev)
	}
	for _, ch := range e.children {
		if ch != nil {
			ch.Mount(m)
		}
	}
}

// Children appends child Views on a container Elem.
func (e Elem) Children(kids ...runtime.View) Elem {
	cp := make([]runtime.View, len(e.children)+len(kids))
	copy(cp, e.children)
	copy(cp[len(e.children):], kids)
	e.children = cp
	return e
}

// InSubSlot mounts views into a specialized region (e.g., runtime.SubSlotHeader on Foldable).
func (e Elem) InSubSlot(slot runtime.SubSlotID, views ...runtime.View) Elem {
	cp := make([]subSlotEntry, len(e.subSlots)+1)
	copy(cp, e.subSlots)
	cp[len(e.subSlots)] = subSlotEntry{slot: slot, views: views}
	e.subSlots = cp
	return e
}

// --- Universal Layout, Style, Ref & Lifecycle Modifiers ---

func (e Elem) Ref(r *runtime.Ref[runtime.ControlHandle]) Elem { e.ref = r; return e }
func (e Elem) TestID(id string) Elem                          { e.mods.TestID = id; return e }
func (e Elem) WithMods(mods runtime.Mods) Elem                { e.mods = e.mods.Merge(mods); return e }
func (e Elem) Transition(t anim.Transition) Elem              { e.mods.Transition = t; return e }

func (e Elem) Class(cls ...*style.Class) Elem {
	cp := make([]*style.Class, len(e.classes)+len(cls))
	copy(cp, e.classes)
	copy(cp[len(e.classes):], cls)
	e.classes = cp
	return e
}

func (e Elem) ClassWhen[V runtime.BoolVal](cls *style.Class, cond V) Elem {
	cp := make([]runtime.CondClass, len(e.conds)+1)
	copy(cp, e.conds)
	cp[len(e.conds)] = runtime.CondClass{Class: cls, When: runtime.ToInBool(cond)}
	e.conds = cp
	return e
}

func (e Elem) Hidden[V runtime.BoolVal](hidden V) Elem {
	e.mods.Hidden = runtime.ToInBool(hidden)
	return e
}
func (e Elem) BindHidden(in runtime.In[bool]) Elem { e.mods.Hidden = in; return e }

func (e Elem) MinSize(w, h float32) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasMinSize, MinSize: style.V2(w, h)})
	return e
}
func (e Elem) MinWidth(w float32) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.V2(w, 0)})
	return e
}
func (e Elem) MinHeight(h float32) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.V2(0, h)})
	return e
}
func (e Elem) ExpandH() Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasSizeFlagsH, SizeFlagsH: style.SizeExpandFill})
	return e
}
func (e Elem) ExpandV() Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasSizeFlagsV, SizeFlagsV: style.SizeExpandFill})
	return e
}
func (e Elem) ExpandBoth() Elem { return e.ExpandH().ExpandV() }
func (e Elem) SizeFlagsH(f style.SizeFlags) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasSizeFlagsH, SizeFlagsH: f})
	return e
}
func (e Elem) SizeFlagsV(f style.SizeFlags) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasSizeFlagsV, SizeFlagsV: f})
	return e
}
func (e Elem) Flex(ratio float32) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasStretchRatio, StretchRatio: ratio})
	return e
}
func (e Elem) Preset(p style.AnchorPreset) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasPreset, Preset: p})
	return e
}
func (e Elem) Anchors(a style.Anchors) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasAnchors, Anchors: a})
	return e
}
func (e Elem) Offsets(o style.Offsets) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasOffsets, Offsets: o})
	return e
}
func (e Elem) ZIndex(z int16) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasZIndex, ZIndex: z})
	return e
}
func (e Elem) Clip(clip bool) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasClip, ClipContents: clip})
	return e
}
func (e Elem) MouseFilter(f style.MouseFilter) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasMouseFilter, MouseFilter: f})
	return e
}
func (e Elem) FocusMode(m style.FocusMode) Elem {
	e.layout = e.layout.Merge(style.LayoutSpec{Mask: style.LayoutHasFocusMode, FocusMode: m})
	return e
}

// --- Generic Open Property, Model & Event Combinators ---

func Set[T any](e Elem, prop runtime.PropDesc[T], val T) Elem {
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.SetStatic(m, id, prop, val)
	})
}

func Bind[T any](e Elem, prop runtime.PropDesc[T], in runtime.In[T]) Elem {
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return Set(e, prop, lit)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.BindProp(m, id, prop, in)
	})
}

func BindModel[T any](e Elem, mp runtime.ModelPropDesc[T], model runtime.Model[T]) Elem {
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.BindModel(m, id, mp, model)
	})
}

func On[E any](e Elem, ev runtime.EventDesc[E], fn func(E)) Elem {
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.On(m, id, ev, fn)
	})
}

func OnAction(e Elem, ev runtime.EventDesc[struct{}], fn func()) Elem {
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.OnAction(m, id, ev, fn)
	})
}
