package ui

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

// --- Common Built-In Widget Properties, Two-Way Models & Event Helpers ---

func (e Elem) Name(name string) Elem   { return Set(e, schema.PropCustomName, name) }
func (e Elem) Variation(v string) Elem { return Set(e, schema.PropThemeVariation, v) }
func (e Elem) BindVariation(in runtime.In[string]) Elem {
	return Bind(e, schema.PropThemeVariation, in)
}
func (e Elem) Tooltip(tip string) Elem                     { return Set(e, schema.PropTooltip, tip) }
func (e Elem) BindTooltip(in runtime.In[string]) Elem      { return Bind(e, schema.PropTooltip, in) }
func (e Elem) Modulate(c style.RGBA) Elem                  { return Set(e, schema.PropModulate, c) }
func (e Elem) BindModulate(in runtime.In[style.RGBA]) Elem { return Bind(e, schema.PropModulate, in) }

func (e Elem) Gap(px int) Elem                        { return Set(e, schema.PropGap, px) }
func (e Elem) BindGap(in runtime.In[int]) Elem        { return Bind(e, schema.PropGap, in) }
func (e Elem) Align(a style.Align) Elem               { return Set(e, schema.PropAlign, int(a)) }
func (e Elem) Columns(cols int) Elem                  { return Set(e, schema.PropColumns, cols) }
func (e Elem) Margins(in style.Insets) Elem           { return Set(e, schema.PropMargins, in) }
func (e Elem) SplitOffset(px int) Elem                { return Set(e, schema.PropSplitOffset, px) }
func (e Elem) Title(t string) Elem                    { return Set(e, schema.PropTitle, t) }
func (e Elem) BindTitle(in runtime.In[string]) Elem   { return Bind(e, schema.PropTitle, in) }
func (e Elem) Folded(f bool) Elem                     { return Set(e, schema.PropFolded, f) }
func (e Elem) ModelFolded(m runtime.Model[bool]) Elem { return BindModel(e, schema.ModelFolded, m) }

func (e Elem) Text(s string) Elem                           { return Set(e, schema.PropText, s) }
func (e Elem) BindText(in runtime.In[string]) Elem          { return Bind(e, schema.PropText, in) }
func (e Elem) ModelText(m runtime.Model[string]) Elem       { return BindModel(e, schema.ModelText, m) }
func (e Elem) Doc(d richtext.Doc) Elem                      { return Set(e, schema.PropRichDoc, d) }
func (e Elem) BindDoc(in runtime.In[richtext.Doc]) Elem     { return Bind(e, schema.PropRichDoc, in) }
func (e Elem) FontSize(px int) Elem                         { return Set(e, schema.PropFontSize, px) }
func (e Elem) FontColor(c style.RGBA) Elem                  { return Set(e, schema.PropFontColor, c) }
func (e Elem) BindFontColor(in runtime.In[style.RGBA]) Elem { return Bind(e, schema.PropFontColor, in) }
func (e Elem) Placeholder(s string) Elem                    { return Set(e, schema.PropPlaceholder, s) }
func (e Elem) BindPlaceholder(in runtime.In[string]) Elem   { return Bind(e, schema.PropPlaceholder, in) }
func (e Elem) Editable(v bool) Elem {
	e.disabled = runtime.V(!v)
	return Set(e, schema.PropEditable, v)
}
func (e Elem) BindEditable(in runtime.In[bool]) Elem {
	if in.IsSet() {
		e.disabled = runtime.Fn(func() bool { return !in.Get() })
	}
	return Bind(e, schema.PropEditable, in)
}
func (e Elem) MaxLength(n int) Elem        { return Set(e, schema.PropMaxLength, n) }
func (e Elem) Secret(v bool) Elem          { return Set(e, schema.PropSecret, v) }
func (e Elem) Autowrap(v bool) Elem        { return Set(e, schema.PropAutowrap, v) }
func (e Elem) FitContent(v bool) Elem      { return Set(e, schema.PropFitContent, v) }
func (e Elem) ScrollActive(v bool) Elem    { return Set(e, schema.PropScrollActive, v) }
func (e Elem) ScrollFollowing(v bool) Elem { return Set(e, schema.PropScrollFollowing, v) }

func (e Elem) Color(c style.RGBA) Elem                  { return Set(e, schema.PropColor, c) }
func (e Elem) BindColor(in runtime.In[style.RGBA]) Elem { return Bind(e, schema.PropColor, in) }
func (e Elem) Texture(key string) Elem                  { return Set(e, schema.PropTexture, key) }
func (e Elem) BindTexture(in runtime.In[string]) Elem   { return Bind(e, schema.PropTexture, in) }
func (e Elem) Icon(key string) Elem                     { return Set(e, schema.PropIcon, key) }
func (e Elem) BindIcon(in runtime.In[string]) Elem      { return Bind(e, schema.PropIcon, in) }
func (e Elem) ExpandIcon(v bool) Elem                   { return Set(e, schema.PropExpandIcon, v) }

func (e Elem) Disabled(v bool) Elem {
	e.disabled = runtime.V(v)
	return Set(e, schema.PropDisabled, v)
}
func (e Elem) BindDisabled(in runtime.In[bool]) Elem {
	e.disabled = in
	return Bind(e, schema.PropDisabled, in)
}
func (e Elem) Flat(v bool) Elem                        { return Set(e, schema.PropFlat, v) }
func (e Elem) ToggleMode(v bool) Elem                  { return Set(e, schema.PropToggleMode, v) }
func (e Elem) Pressed(v bool) Elem                     { return Set(e, schema.PropPressed, v) }
func (e Elem) BindPressed(in runtime.In[bool]) Elem    { return Bind(e, schema.PropPressed, in) }
func (e Elem) ModelPressed(m runtime.Model[bool]) Elem { return BindModel(e, schema.ModelPressed, m) }

func (e Elem) Value(v float64) Elem                     { return Set(e, schema.PropValue, v) }
func (e Elem) BindValue(in runtime.In[float64]) Elem    { return Bind(e, schema.PropValue, in) }
func (e Elem) ModelValue(m runtime.Model[float64]) Elem { return BindModel(e, schema.ModelValue, m) }
func (e Elem) Range(minV, maxV, step float64) Elem {
	return Set(Set(Set(e, schema.PropMinValue, minV), schema.PropMaxValue, maxV), schema.PropStep, step)
}
func (e Elem) ShowPercentage(v bool) Elem { return Set(e, schema.PropShowPercentage, v) }

func (e Elem) ScrollModes(h, v style.ScrollMode) Elem {
	return Set(Set(e, schema.PropHScrollMode, int(h)), schema.PropVScrollMode, int(v))
}
func (e Elem) ModelScrollX(m runtime.Model[int]) Elem { return BindModel(e, schema.ModelScrollX, m) }
func (e Elem) ModelScrollY(m runtime.Model[int]) Elem { return BindModel(e, schema.ModelScrollY, m) }

func (e Elem) BindTabs(in runtime.In[[]string]) Elem           { return Bind(e, schema.PropTabs, in) }
func (e Elem) ModelTab(m runtime.Model[int]) Elem              { return BindModel(e, schema.ModelTab, m) }
func (e Elem) BindOptions(in runtime.In[[]string]) Elem        { return Bind(e, schema.PropOptions, in) }
func (e Elem) ModelSelected(m runtime.Model[int]) Elem         { return BindModel(e, schema.ModelSelected, m) }
func (e Elem) BindItems(in runtime.In[[]schema.ListItem]) Elem { return Bind(e, schema.PropItems, in) }
func (e Elem) BindTreeSpec(in runtime.In[schema.TreeSpec]) Elem {
	return Bind(e, schema.PropTreeSpec, in)
}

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
func (e Elem) OnTreeButton(fn func(schema.TreeButtonEvent)) Elem {
	return On(e, schema.EvTreeButton, fn)
}
