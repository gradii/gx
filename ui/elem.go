// Package ui provides the Pure-Go (Option A) 1:1 native Godot 4 declarative
// element and control-flow constructors. Every constructor returns an immutable
// blueprint implementing rt.View (Mount(*rt.Assembler)) with zero VDOM diffing.
package ui

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

type elemOp func(m *rt.Assembler, id rt.NodeID)

type subSlotEntry struct {
	slot  rt.SubSlotID
	views []rt.View
}

// Elem is a composable zero-VDOM blueprint for a 1:1 native Godot 4 widget.
type Elem struct {
	widget   rt.WidgetDesc
	ops      []elemOp
	mods     rt.Mods
	classes  []*style.Class
	conds    []rt.CondClass
	layout   style.LayoutSpec
	ref      *rt.Ref[rt.ControlHandle]
	children []rt.View
	subSlots []subSlotEntry
}

// NewElem creates a raw 1:1 widget blueprint for any registered WidgetDesc
// (including third-party custom controls).
func NewElem(w rt.WidgetDesc, children ...rt.View) Elem {
	return Elem{widget: w, children: children}
}

func (e Elem) withOp(op elemOp) Elem {
	cp := make([]elemOp, len(e.ops)+1)
	copy(cp, e.ops)
	cp[len(e.ops)] = op
	e.ops = cp
	return e
}

// Mount implements rt.View.
func (e Elem) Mount(m *rt.Assembler) {
	id := m.ElemBegin(e.widget)
	if e.ref != nil {
		m.BindControlRef(e.ref, id)
	}
	for _, op := range e.ops {
		op(m, id)
	}
	m.ApplyStyleAndMods(id, e.widget.BaseTheme, e.layout, e.classes, e.conds, e.mods, nil)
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
	m.ElemEnd()
}

// Children appends or sets child Views on a container Elem.
func (e Elem) Children(kids ...rt.View) Elem {
	cp := make([]rt.View, len(e.children)+len(kids))
	copy(cp, e.children)
	copy(cp[len(e.children):], kids)
	e.children = cp
	return e
}

// InSubSlot mounts views into a specialized region (e.g., rt.SubSlotHeader on Foldable).
func (e Elem) InSubSlot(slot rt.SubSlotID, views ...rt.View) Elem {
	cp := make([]subSlotEntry, len(e.subSlots)+1)
	copy(cp, e.subSlots)
	cp[len(e.subSlots)] = subSlotEntry{slot: slot, views: views}
	e.subSlots = cp
	return e
}

// --- Universal Layout, Style, Ref & Lifecycle Modifiers ---

func (e Elem) Ref(r *rt.Ref[rt.ControlHandle]) Elem { e.ref = r; return e }
func (e Elem) TestID(id string) Elem                { e.mods.TestID = id; return e }
func (e Elem) WithMods(mods rt.Mods) Elem           { e.mods = e.mods.Merge(mods); return e }
func (e Elem) Transition(t anim.Transition) Elem    { e.mods.Transition = t; return e }

func (e Elem) Class(cls ...*style.Class) Elem {
	cp := make([]*style.Class, len(e.classes)+len(cls))
	copy(cp, e.classes)
	copy(cp[len(e.classes):], cls)
	e.classes = cp
	return e
}

func (e Elem) ClassWhen(cls *style.Class, cond rt.In[bool]) Elem {
	cp := make([]rt.CondClass, len(e.conds)+1)
	copy(cp, e.conds)
	cp[len(e.conds)] = rt.CondClass{Class: cls, When: cond}
	e.conds = cp
	return e
}

func (e Elem) Hidden(hidden bool) Elem                { e.mods.Hidden = rt.V(hidden); return e }
func (e Elem) BindHidden(in rt.In[bool]) Elem         { e.mods.Hidden = in; return e }
func (e Elem) Name(name string) Elem                  { return Set(e, schema.PropCustomName, name) }
func (e Elem) Variation(v string) Elem                { return Set(e, schema.PropThemeVariation, v) }
func (e Elem) BindVariation(in rt.In[string]) Elem    { return Bind(e, schema.PropThemeVariation, in) }
func (e Elem) Tooltip(tip string) Elem                { return Set(e, schema.PropTooltip, tip) }
func (e Elem) BindTooltip(in rt.In[string]) Elem      { return Bind(e, schema.PropTooltip, in) }
func (e Elem) Modulate(c style.RGBA) Elem             { return Set(e, schema.PropModulate, c) }
func (e Elem) BindModulate(in rt.In[style.RGBA]) Elem { return Bind(e, schema.PropModulate, in) }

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

func Set[T any](e Elem, prop rt.PropDesc[T], val T) Elem {
	return e.withOp(func(m *rt.Assembler, id rt.NodeID) {
		rt.SetStatic(m, id, prop, val)
	})
}

func Bind[T any](e Elem, prop rt.PropDesc[T], in rt.In[T]) Elem {
	return e.withOp(func(m *rt.Assembler, id rt.NodeID) {
		rt.BindProp(m, id, prop, in)
	})
}

func BindModel[T any](e Elem, mp rt.ModelPropDesc[T], model rt.Model[T]) Elem {
	return e.withOp(func(m *rt.Assembler, id rt.NodeID) {
		rt.BindModel(m, id, mp, model)
	})
}

func On[E any](e Elem, ev rt.EventDesc[E], fn func(E)) Elem {
	return e.withOp(func(m *rt.Assembler, id rt.NodeID) {
		rt.On(m, id, ev, fn)
	})
}

func OnAction(e Elem, ev rt.EventDesc[struct{}], fn func()) Elem {
	return e.withOp(func(m *rt.Assembler, id rt.NodeID) {
		rt.OnAction(m, id, ev, fn)
	})
}

// --- Ergonomic Built-In Widget Properties & Events ---

func (e Elem) Gap(px int) Elem                   { return Set(e, schema.PropGap, px) }
func (e Elem) BindGap(in rt.In[int]) Elem        { return Bind(e, schema.PropGap, in) }
func (e Elem) Align(a style.Align) Elem          { return Set(e, schema.PropAlign, int(a)) }
func (e Elem) Columns(cols int) Elem             { return Set(e, schema.PropColumns, cols) }
func (e Elem) Margins(in style.Insets) Elem      { return Set(e, schema.PropMargins, in) }
func (e Elem) SplitOffset(px int) Elem           { return Set(e, schema.PropSplitOffset, px) }
func (e Elem) Title(t string) Elem               { return Set(e, schema.PropTitle, t) }
func (e Elem) BindTitle(in rt.In[string]) Elem   { return Bind(e, schema.PropTitle, in) }
func (e Elem) Folded(f bool) Elem                { return Set(e, schema.PropFolded, f) }
func (e Elem) ModelFolded(m rt.Model[bool]) Elem { return BindModel(e, schema.ModelFolded, m) }

func (e Elem) Text(s string) Elem                      { return Set(e, schema.PropText, s) }
func (e Elem) BindText(in rt.In[string]) Elem          { return Bind(e, schema.PropText, in) }
func (e Elem) ModelText(m rt.Model[string]) Elem       { return BindModel(e, schema.ModelText, m) }
func (e Elem) Doc(d richtext.Doc) Elem                 { return Set(e, schema.PropRichDoc, d) }
func (e Elem) BindDoc(in rt.In[richtext.Doc]) Elem     { return Bind(e, schema.PropRichDoc, in) }
func (e Elem) FontSize(px int) Elem                    { return Set(e, schema.PropFontSize, px) }
func (e Elem) FontColor(c style.RGBA) Elem             { return Set(e, schema.PropFontColor, c) }
func (e Elem) BindFontColor(in rt.In[style.RGBA]) Elem { return Bind(e, schema.PropFontColor, in) }
func (e Elem) Placeholder(s string) Elem               { return Set(e, schema.PropPlaceholder, s) }
func (e Elem) BindPlaceholder(in rt.In[string]) Elem   { return Bind(e, schema.PropPlaceholder, in) }
func (e Elem) Editable(v bool) Elem                    { return Set(e, schema.PropEditable, v) }
func (e Elem) BindEditable(in rt.In[bool]) Elem        { return Bind(e, schema.PropEditable, in) }
func (e Elem) MaxLength(n int) Elem                    { return Set(e, schema.PropMaxLength, n) }
func (e Elem) Secret(v bool) Elem                      { return Set(e, schema.PropSecret, v) }
func (e Elem) Autowrap(v bool) Elem                    { return Set(e, schema.PropAutowrap, v) }
func (e Elem) FitContent(v bool) Elem                  { return Set(e, schema.PropFitContent, v) }
func (e Elem) ScrollActive(v bool) Elem                { return Set(e, schema.PropScrollActive, v) }
func (e Elem) ScrollFollowing(v bool) Elem             { return Set(e, schema.PropScrollFollowing, v) }

func (e Elem) Color(c style.RGBA) Elem             { return Set(e, schema.PropColor, c) }
func (e Elem) BindColor(in rt.In[style.RGBA]) Elem { return Bind(e, schema.PropColor, in) }
func (e Elem) Texture(key string) Elem             { return Set(e, schema.PropTexture, key) }
func (e Elem) BindTexture(in rt.In[string]) Elem   { return Bind(e, schema.PropTexture, in) }
func (e Elem) Icon(key string) Elem                { return Set(e, schema.PropIcon, key) }
func (e Elem) BindIcon(in rt.In[string]) Elem      { return Bind(e, schema.PropIcon, in) }
func (e Elem) ExpandIcon(v bool) Elem              { return Set(e, schema.PropExpandIcon, v) }

func (e Elem) Disabled(v bool) Elem               { return Set(e, schema.PropDisabled, v) }
func (e Elem) BindDisabled(in rt.In[bool]) Elem   { return Bind(e, schema.PropDisabled, in) }
func (e Elem) Flat(v bool) Elem                   { return Set(e, schema.PropFlat, v) }
func (e Elem) ToggleMode(v bool) Elem             { return Set(e, schema.PropToggleMode, v) }
func (e Elem) Pressed(v bool) Elem                { return Set(e, schema.PropPressed, v) }
func (e Elem) BindPressed(in rt.In[bool]) Elem    { return Bind(e, schema.PropPressed, in) }
func (e Elem) ModelPressed(m rt.Model[bool]) Elem { return BindModel(e, schema.ModelPressed, m) }

func (e Elem) Value(v float64) Elem                { return Set(e, schema.PropValue, v) }
func (e Elem) BindValue(in rt.In[float64]) Elem    { return Bind(e, schema.PropValue, in) }
func (e Elem) ModelValue(m rt.Model[float64]) Elem { return BindModel(e, schema.ModelValue, m) }
func (e Elem) Range(minV, maxV, step float64) Elem {
	return Set(Set(Set(e, schema.PropMinValue, minV), schema.PropMaxValue, maxV), schema.PropStep, step)
}
func (e Elem) ShowPercentage(v bool) Elem { return Set(e, schema.PropShowPercentage, v) }

func (e Elem) ScrollModes(h, v style.ScrollMode) Elem {
	return Set(Set(e, schema.PropHScrollMode, int(h)), schema.PropVScrollMode, int(v))
}
func (e Elem) ModelScrollX(m rt.Model[int]) Elem { return BindModel(e, schema.ModelScrollX, m) }
func (e Elem) ModelScrollY(m rt.Model[int]) Elem { return BindModel(e, schema.ModelScrollY, m) }

func (e Elem) BindTabs(in rt.In[[]string]) Elem            { return Bind(e, schema.PropTabs, in) }
func (e Elem) ModelTab(m rt.Model[int]) Elem               { return BindModel(e, schema.ModelTab, m) }
func (e Elem) BindOptions(in rt.In[[]string]) Elem         { return Bind(e, schema.PropOptions, in) }
func (e Elem) ModelSelected(m rt.Model[int]) Elem          { return BindModel(e, schema.ModelSelected, m) }
func (e Elem) BindItems(in rt.In[[]schema.ListItem]) Elem  { return Bind(e, schema.PropItems, in) }
func (e Elem) BindTreeSpec(in rt.In[schema.TreeSpec]) Elem { return Bind(e, schema.PropTreeSpec, in) }

func (e Elem) OnClick(fn func()) Elem                         { return OnAction(e, schema.EvClick, fn) }
func (e Elem) OnDoubleClick(fn func()) Elem                   { return OnAction(e, schema.EvDoubleClick, fn) }
func (e Elem) OnRightClick(fn func()) Elem                    { return OnAction(e, schema.EvRightClick, fn) }
func (e Elem) OnPointerEnter(fn func()) Elem                  { return OnAction(e, schema.EvPointerEnter, fn) }
func (e Elem) OnPointerExit(fn func()) Elem                   { return OnAction(e, schema.EvPointerExit, fn) }
func (e Elem) OnResized(fn func()) Elem                       { return OnAction(e, schema.EvResized, fn) }
func (e Elem) OnToggle(fn func(bool)) Elem                    { return On(e, schema.EvToggle, fn) }
func (e Elem) OnValueChange(fn func(float64)) Elem            { return On(e, schema.EvValueChange, fn) }
func (e Elem) OnTextChange(fn func(string)) Elem              { return On(e, schema.EvTextChange, fn) }
func (e Elem) OnSubmit(fn func(string)) Elem                  { return On(e, schema.EvTextSubmit, fn) }
func (e Elem) OnFocusChange(fn func(bool)) Elem               { return On(e, schema.EvFocusChange, fn) }
func (e Elem) OnKeyDown(fn func(schema.KeyEvent)) Elem        { return On(e, schema.EvKeyDown, fn) }
func (e Elem) OnMetaClick(fn func(schema.MetaLinkEvent)) Elem { return On(e, schema.EvMetaClick, fn) }
func (e Elem) OnTreeSelect(fn func(string)) Elem              { return On(e, schema.EvTreeSelect, fn) }
func (e Elem) OnTreeCollapse(fn func(schema.TreeCollapseEvent)) Elem {
	return On(e, schema.EvTreeCollapse, fn)
}

// --- 1:1 Native Godot 4 Constructors ---

func VBox(children ...rt.View) Elem           { return NewElem(schema.VBox, children...) }
func HBox(children ...rt.View) Elem           { return NewElem(schema.HBox, children...) }
func Flow(children ...rt.View) Elem           { return NewElem(schema.Flow, children...) }
func Grid(cols int, children ...rt.View) Elem { return NewElem(schema.Grid, children...).Columns(cols) }
func Margin(in style.Insets, children ...rt.View) Elem {
	return NewElem(schema.Margin, children...).Margins(in)
}
func Center(children ...rt.View) Elem   { return NewElem(schema.Center, children...) }
func Panel(children ...rt.View) Elem    { return NewElem(schema.Panel, children...) }
func Scroll(child ...rt.View) Elem      { return NewElem(schema.Scroll, child...) }
func HSplit(first, second rt.View) Elem { return NewElem(schema.HSplit, first, second) }
func VSplit(first, second rt.View) Elem { return NewElem(schema.VSplit, first, second) }
func Foldable(title string, children ...rt.View) Elem {
	return NewElem(schema.Foldable, children...).Title(title)
}
func AspectRatio(ratio float64, child ...rt.View) Elem {
	return Set(NewElem(schema.AspectRatio, child...), schema.PropRatio, ratio)
}
func Control(children ...rt.View) Elem { return NewElem(schema.Control, children...) }
func Spacer() Elem                     { return Control().ExpandBoth().MouseFilter(style.MouseIgnore) }

func Label(text ...string) Elem {
	e := NewElem(schema.Label)
	if len(text) > 0 {
		e = e.Text(text[0])
	}
	return e
}
func RichText(doc ...richtext.Doc) Elem {
	e := NewElem(schema.RichText).FitContent(true).ScrollActive(false)
	if len(doc) > 0 {
		e = e.Doc(doc[0])
	}
	return e
}
func TextureRect(tex ...string) Elem {
	e := NewElem(schema.TextureRect)
	if len(tex) > 0 {
		e = e.Texture(tex[0])
	}
	return e
}
func NinePatchRect(tex string, patch style.Insets) Elem {
	return Set(NewElem(schema.NinePatchRect).Texture(tex), schema.PropPatchMargins, patch)
}
func ColorRect(col style.RGBA) Elem { return NewElem(schema.ColorRect).Color(col) }
func HSeparator() Elem              { return NewElem(schema.HSeparator) }
func VSeparator() Elem              { return NewElem(schema.VSeparator) }
func ProgressBar() Elem             { return NewElem(schema.ProgressBar) }

func Button(label ...string) Elem {
	e := NewElem(schema.Button)
	if len(label) > 0 {
		e = e.Text(label[0])
	}
	return e
}
func TextureButton() Elem          { return NewElem(schema.TextureButton) }
func LinkButton(label string) Elem { return NewElem(schema.LinkButton).Text(label) }
func CheckBox(label ...string) Elem {
	e := NewElem(schema.CheckBox)
	if len(label) > 0 {
		e = e.Text(label[0])
	}
	return e
}
func CheckButton(label ...string) Elem {
	e := NewElem(schema.CheckButton)
	if len(label) > 0 {
		e = e.Text(label[0])
	}
	return e
}
func TabBar() Elem                          { return NewElem(schema.TabBar) }
func TabContainer(children ...rt.View) Elem { return NewElem(schema.TabContainer, children...) }
func SpinBox() Elem                         { return NewElem(schema.SpinBox) }
func HSlider() Elem                         { return NewElem(schema.HSlider) }
func VSlider() Elem                         { return NewElem(schema.VSlider) }
func LineEdit() Elem                        { return NewElem(schema.LineEdit) }
func TextEdit() Elem                        { return NewElem(schema.TextEdit) }
func OptionButton() Elem                    { return NewElem(schema.OptionButton) }
func Tree() Elem                            { return NewElem(schema.Tree) }
func ItemList() Elem                        { return NewElem(schema.ItemList) }
