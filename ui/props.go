package ui

import (
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// DocVal unifies static richtext.Doc values, reactive closures, signals, and runtime.In[richtext.Doc].
type DocVal interface {
	richtext.Doc | func() richtext.Doc |
		*signals.Signal[richtext.Doc] | *signals.Computed[richtext.Doc] |
		*signals.LinkedSignal[richtext.Doc] | signals.ReadonlySignal[richtext.Doc] |
		runtime.In[richtext.Doc]
}

// RectVal unifies static style.Rect values, reactive closures, signals, and runtime.In[style.Rect].
type RectVal interface {
	style.Rect | func() style.Rect |
		*signals.Signal[style.Rect] | *signals.Computed[style.Rect] |
		*signals.LinkedSignal[style.Rect] | signals.ReadonlySignal[style.Rect] |
		runtime.In[style.Rect]
}

// --- Common Built-In Widget Properties, Two-Way Models & Event Helpers ---

func (e Elem) Name(name string) Elem { return Set(e, schema.PropCustomName, name) }
func (e Elem) Variation[V runtime.StringVal](v V) Elem {
	return Bind(e, schema.PropThemeVariation, runtime.ToInString(v))
}
func (e Elem) BindVariation(in runtime.In[string]) Elem {
	return Bind(e, schema.PropThemeVariation, in)
}
func (e Elem) Tooltip[V runtime.StringVal](tip V) Elem {
	return Bind(e, schema.PropTooltip, runtime.ToInString(tip))
}
func (e Elem) BindTooltip(in runtime.In[string]) Elem { return Bind(e, schema.PropTooltip, in) }
func (e Elem) Modulate[V runtime.ColorVal](c V) Elem {
	return Bind(e, schema.PropModulate, runtime.ToInColor(c))
}
func (e Elem) BindModulate(in runtime.In[style.RGBA]) Elem { return Bind(e, schema.PropModulate, in) }

func (e Elem) Gap[V runtime.IntVal](px V) Elem { return Bind(e, schema.PropGap, runtime.ToInInt(px)) }
func (e Elem) BindGap(in runtime.In[int]) Elem { return Bind(e, schema.PropGap, in) }
func (e Elem) Align(a style.Align) Elem        { return Set(e, schema.PropAlign, int(a)) }
func (e Elem) Columns[V runtime.IntVal](cols V) Elem {
	return Bind(e, schema.PropColumns, runtime.ToInInt(cols))
}
func (e Elem) Margins[V runtime.InsetsVal](in V) Elem {
	return Bind(e, schema.PropMargins, runtime.ToInInsets(in))
}
func (e Elem) Pos[V runtime.Vec2Val](v V) Elem {
	return Bind(e, schema.PropPos, runtime.ToInVec2(v))
}
func (e Elem) BindPos(in runtime.In[style.Vec2]) Elem {
	return Bind(e, schema.PropPos, in)
}
func (e Elem) Size[V runtime.Vec2Val](v V) Elem {
	return Bind(e, schema.PropSize, runtime.ToInVec2(v))
}
func (e Elem) BindSize(in runtime.In[style.Vec2]) Elem {
	return Bind(e, schema.PropSize, in)
}
func (e Elem) Scale[V runtime.Vec2Val](v V) Elem {
	return Bind(e, schema.PropScale, runtime.ToInVec2(v))
}
func (e Elem) BindScale(in runtime.In[style.Vec2]) Elem {
	return Bind(e, schema.PropScale, in)
}
func (e Elem) Rotation[V runtime.FloatVal](rad V) Elem {
	return Bind(e, schema.PropRotation, runtime.ToInFloat(rad))
}
func (e Elem) BindRotation(in runtime.In[float64]) Elem {
	return Bind(e, schema.PropRotation, in)
}
func (e Elem) Pivot[V runtime.Vec2Val](v V) Elem {
	return Bind(e, schema.PropPivot, runtime.ToInVec2(v))
}
func (e Elem) BindPivot(in runtime.In[style.Vec2]) Elem {
	return Bind(e, schema.PropPivot, in)
}
func (e Elem) SplitOffset[V runtime.IntVal](px V) Elem {
	return Bind(e, schema.PropSplitOffset, runtime.ToInInt(px))
}
func (e Elem) Title[V runtime.StringVal](t V) Elem {
	return Bind(e, schema.PropTitle, runtime.ToInString(t))
}
func (e Elem) BindTitle(in runtime.In[string]) Elem { return Bind(e, schema.PropTitle, in) }
func (e Elem) Folded[V runtime.BoolVal](f V) Elem {
	return Bind(e, schema.PropFolded, runtime.ToInBool(f))
}
func (e Elem) ModelFolded[M runtime.ModelVal[bool]](m M) Elem {
	return BindModel(e, schema.ModelFolded, runtime.ToModelVal[bool](m))
}

func (e Elem) Text[V runtime.StringVal](s V) Elem {
	return Bind(e, schema.PropText, runtime.ToInString(s))
}
func (e Elem) BindText(in runtime.In[string]) Elem { return Bind(e, schema.PropText, in) }
func (e Elem) ModelText[M runtime.ModelVal[string]](m M) Elem {
	return BindModel(e, schema.ModelText, runtime.ToModelVal[string](m))
}
func (e Elem) Doc[V DocVal](d V) Elem {
	return Bind(e, schema.PropRichDoc, runtime.ToIn[richtext.Doc](d))
}
func (e Elem) BindDoc(in runtime.In[richtext.Doc]) Elem { return Bind(e, schema.PropRichDoc, in) }
func (e Elem) FontSize[V runtime.IntVal](px V) Elem {
	return Bind(e, schema.PropFontSize, runtime.ToInInt(px))
}
func (e Elem) FontColor[V runtime.ColorVal](c V) Elem {
	return Bind(e, schema.PropFontColor, runtime.ToInColor(c))
}
func (e Elem) BindFontColor(in runtime.In[style.RGBA]) Elem { return Bind(e, schema.PropFontColor, in) }
func (e Elem) Placeholder[V runtime.StringVal](s V) Elem {
	return Bind(e, schema.PropPlaceholder, runtime.ToInString(s))
}
func (e Elem) BindPlaceholder(in runtime.In[string]) Elem { return Bind(e, schema.PropPlaceholder, in) }
func (e Elem) Editable[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropEditable, runtime.ToInBool(v))
}
func (e Elem) BindEditable(in runtime.In[bool]) Elem { return Bind(e, schema.PropEditable, in) }
func (e Elem) MaxLength[V runtime.IntVal](n V) Elem {
	return Bind(e, schema.PropMaxLength, runtime.ToInInt(n))
}
func (e Elem) Secret[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropSecret, runtime.ToInBool(v))
}
func (e Elem) Autowrap[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropAutowrap, runtime.ToInBool(v))
}
func (e Elem) FitContent[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropFitContent, runtime.ToInBool(v))
}
func (e Elem) ScrollActive[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropScrollActive, runtime.ToInBool(v))
}
func (e Elem) ScrollFollowing[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropScrollFollowing, runtime.ToInBool(v))
}

func (e Elem) Color[V runtime.ColorVal](c V) Elem {
	return Bind(e, schema.PropColor, runtime.ToInColor(c))
}
func (e Elem) BindColor(in runtime.In[style.RGBA]) Elem { return Bind(e, schema.PropColor, in) }
func (e Elem) Texture[V runtime.StringVal](key V) Elem {
	return Bind(e, schema.PropTexture, runtime.ToInString(key))
}
func (e Elem) BindTexture(in runtime.In[string]) Elem { return Bind(e, schema.PropTexture, in) }
func (e Elem) Icon[V runtime.StringVal](key V) Elem {
	return Bind(e, schema.PropIcon, runtime.ToInString(key))
}
func (e Elem) BindIcon(in runtime.In[string]) Elem { return Bind(e, schema.PropIcon, in) }
func (e Elem) ExpandIcon[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropExpandIcon, runtime.ToInBool(v))
}
func (e Elem) PatchMargins[V runtime.InsetsVal](in V) Elem {
	return Bind(e, schema.PropPatchMargins, runtime.ToInInsets(in))
}
func (e Elem) BindPatchMargins(in runtime.In[style.Insets]) Elem {
	return Bind(e, schema.PropPatchMargins, in)
}
func (e Elem) RegionRect[V RectVal](r V) Elem {
	return Bind(e, schema.PropRegionRect, runtime.ToIn[style.Rect](r))
}
func (e Elem) BindRegionRect(in runtime.In[style.Rect]) Elem {
	return Bind(e, schema.PropRegionRect, in)
}
func (e Elem) DrawCenter[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropDrawCenter, runtime.ToInBool(v))
}
func (e Elem) BindDrawCenter(in runtime.In[bool]) Elem {
	return Bind(e, schema.PropDrawCenter, in)
}
func (e Elem) AxisStretchH[V runtime.IntVal](mode V) Elem {
	return Bind(e, schema.PropAxisStretchH, runtime.ToInInt(mode))
}
func (e Elem) AxisStretchV[V runtime.IntVal](mode V) Elem {
	return Bind(e, schema.PropAxisStretchV, runtime.ToInInt(mode))
}
func (e Elem) AxisStretch(h, v style.AxisStretchMode) Elem {
	hm, vm := int(h), int(v)
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.SetStatic(m, id, schema.PropAxisStretchH, hm)
		runtime.SetStatic(m, id, schema.PropAxisStretchV, vm)
	})
}

func (e Elem) Disabled[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropDisabled, runtime.ToInBool(v))
}
func (e Elem) BindDisabled(in runtime.In[bool]) Elem { return Bind(e, schema.PropDisabled, in) }
func (e Elem) AutoFocus[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropAutoFocus, runtime.ToInBool(v))
}
func (e Elem) BindAutoFocus(in runtime.In[bool]) Elem { return Bind(e, schema.PropAutoFocus, in) }
func (e Elem) AriaLabel[V runtime.StringVal](s V) Elem {
	return Bind(e, schema.PropAriaLabel, runtime.ToInString(s))
}
func (e Elem) BindAriaLabel(in runtime.In[string]) Elem { return Bind(e, schema.PropAriaLabel, in) }
func (e Elem) AriaDescription[V runtime.StringVal](s V) Elem {
	return Bind(e, schema.PropAriaDescription, runtime.ToInString(s))
}
func (e Elem) BindAriaDescription(in runtime.In[string]) Elem {
	return Bind(e, schema.PropAriaDescription, in)
}
func (e Elem) AriaLive[V runtime.StringVal](mode V) Elem {
	return Bind(e, schema.PropAriaLive, runtime.ToInString(mode))
}
func (e Elem) BindAriaLive(in runtime.In[string]) Elem { return Bind(e, schema.PropAriaLive, in) }
func (e Elem) Flat[V runtime.BoolVal](v V) Elem        { return Bind(e, schema.PropFlat, runtime.ToInBool(v)) }
func (e Elem) ToggleMode[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropToggleMode, runtime.ToInBool(v))
}
func (e Elem) Pressed[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropPressed, runtime.ToInBool(v))
}
func (e Elem) BindPressed(in runtime.In[bool]) Elem { return Bind(e, schema.PropPressed, in) }
func (e Elem) ModelPressed[M runtime.ModelVal[bool]](m M) Elem {
	return BindModel(e, schema.ModelPressed, runtime.ToModelVal[bool](m))
}

func (e Elem) Value[V runtime.FloatVal](v V) Elem {
	return Bind(e, schema.PropValue, runtime.ToInFloat(v))
}
func (e Elem) BindValue(in runtime.In[float64]) Elem { return Bind(e, schema.PropValue, in) }
func (e Elem) ModelValue[M runtime.ModelVal[float64]](m M) Elem {
	return BindModel(e, schema.ModelValue, runtime.ToModelVal[float64](m))
}
func (e Elem) Range[V1, V2, V3 runtime.FloatVal](minV V1, maxV V2, step V3) Elem {
	minIn := runtime.ToInFloat(minV)
	maxIn := runtime.ToInFloat(maxV)
	stepIn := runtime.ToInFloat(step)
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.BindProp(m, id, schema.PropMinValue, minIn)
		runtime.BindProp(m, id, schema.PropMaxValue, maxIn)
		runtime.BindProp(m, id, schema.PropStep, stepIn)
	})
}
func (e Elem) ShowPercentage[V runtime.BoolVal](v V) Elem {
	return Bind(e, schema.PropShowPercentage, runtime.ToInBool(v))
}

func (e Elem) ScrollModes(h, v style.ScrollMode) Elem {
	hm, vm := int(h), int(v)
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		runtime.SetStatic(m, id, schema.PropHScrollMode, hm)
		runtime.SetStatic(m, id, schema.PropVScrollMode, vm)
	})
}
func (e Elem) ModelScrollX[M runtime.ModelVal[int]](m M) Elem {
	return BindModel(e, schema.ModelScrollX, runtime.ToModelVal[int](m))
}
func (e Elem) ModelScrollY[M runtime.ModelVal[int]](m M) Elem {
	return BindModel(e, schema.ModelScrollY, runtime.ToModelVal[int](m))
}

func (e Elem) Tabs[V runtime.SliceVal[string]](v V) Elem {
	return Bind(e, schema.PropTabs, runtime.ToInSlice[string](v))
}
func (e Elem) BindTabs(in runtime.In[[]string]) Elem { return Bind(e, schema.PropTabs, in) }
func (e Elem) ModelTab[M runtime.ModelVal[int]](m M) Elem {
	return BindModel(e, schema.ModelTab, runtime.ToModelVal[int](m))
}
func (e Elem) Options[V runtime.SliceVal[string]](v V) Elem {
	return Bind(e, schema.PropOptions, runtime.ToInSlice[string](v))
}
func (e Elem) BindOptions(in runtime.In[[]string]) Elem { return Bind(e, schema.PropOptions, in) }
func (e Elem) ModelSelected[M runtime.ModelVal[int]](m M) Elem {
	return BindModel(e, schema.ModelSelected, runtime.ToModelVal[int](m))
}
func (e Elem) Items[V runtime.SliceVal[schema.ListItem]](v V) Elem {
	return Bind(e, schema.PropItems, runtime.ToInSlice[schema.ListItem](v))
}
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
func (e Elem) OnKeyUp(fn func(schema.KeyEvent)) Elem          { return On(e, schema.EvKeyUp, fn) }
func (e Elem) OnMetaClick(fn func(schema.MetaLinkEvent)) Elem { return On(e, schema.EvMetaClick, fn) }
func (e Elem) OnTreeSelect(fn func(string)) Elem              { return On(e, schema.EvTreeSelect, fn) }
func (e Elem) OnTreeCollapse(fn func(schema.TreeCollapseEvent)) Elem {
	return On(e, schema.EvTreeCollapse, fn)
}
func (e Elem) OnTreeButton(fn func(schema.TreeButtonEvent)) Elem {
	return On(e, schema.EvTreeButton, fn)
}
func (e Elem) OnPointerMove(fn func(schema.PointerEvent)) Elem {
	return On(e, schema.EvPointerMove, fn)
}
func (e Elem) OnWheel(fn func(schema.WheelEvent)) Elem {
	return On(e, schema.EvWheel, fn)
}

// --- Native C++ PropertyTweener Live Property Modifiers (0 Go Interpolation) ---

func applyOptTrans(tw anim.Tween, trans []anim.TransType) anim.Tween {
	if len(trans) > 0 {
		return tw.Trans(trans[0])
	}
	return tw
}

// TweenValue binds PropValue so initial mount applies statically and subsequent
// reactive changes interpolate via Godot C++ PropertyTweener over dur.
func (e Elem) TweenValue[V runtime.FloatVal](v V, dur time.Duration, trans ...anim.TransType) Elem {
	in := runtime.ToInFloat(v)
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return Set(e, schema.PropValue, lit)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		initApplied := false
		runtime.BindProp(m, id, runtime.PropDesc[float64]{
			ID:    schema.PropValue.ID,
			Name:  schema.PropValue.Name,
			Equal: schema.PropValue.Equal,
			Apply: func(h runtime.Host, id runtime.NodeID, next float64) {
				if !initApplied {
					initApplied = true
					h.SetFloat(id, schema.PropValue.ID, next)
					return
				}
				h.StartTween(id, applyOptTrans(anim.ValueTo(next, dur), trans), nil)
			},
		}, in)
	})
}

// TweenModulate binds PropModulate so initial mount applies statically and subsequent
// reactive changes interpolate via Godot C++ PropertyTweener over dur.
func (e Elem) TweenModulate[V runtime.ColorVal](c V, dur time.Duration, trans ...anim.TransType) Elem {
	in := runtime.ToInColor(c)
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return Set(e, schema.PropModulate, lit)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		initApplied := false
		runtime.BindProp(m, id, runtime.PropDesc[style.RGBA]{
			ID:    schema.PropModulate.ID,
			Name:  schema.PropModulate.Name,
			Equal: schema.PropModulate.Equal,
			Apply: func(h runtime.Host, id runtime.NodeID, next style.RGBA) {
				if !initApplied {
					initApplied = true
					h.SetColor(id, schema.PropModulate.ID, next)
					return
				}
				h.StartTween(id, applyOptTrans(anim.ModulateTo(next, dur), trans), nil)
			},
		}, in)
	})
}

// TweenMinSize binds custom_minimum_size so initial mount applies statically and subsequent
// reactive changes interpolate via Godot C++ PropertyTweener over dur.
func (e Elem) TweenMinSize[V runtime.Vec2Val](sz V, dur time.Duration, trans ...anim.TransType) Elem {
	in := runtime.ToInVec2(sz)
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return e.MinSize(lit.X, lit.Y)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		initApplied := false
		runtime.BindProp(m, id, runtime.PropDesc[style.Vec2]{
			Name:  "custom_minimum_size",
			Equal: runtime.EqComparable[style.Vec2],
			Apply: func(h runtime.Host, id runtime.NodeID, next style.Vec2) {
				if !initApplied {
					initApplied = true
					h.SetLayout(id, style.LayoutSpec{Mask: style.LayoutHasMinSize, MinSize: next})
					return
				}
				h.StartTween(id, applyOptTrans(anim.MinSizeTo(next.X, next.Y, dur), trans), nil)
			},
		}, in)
	})
}

// TweenPos binds PropPos so initial mount applies statically and subsequent
// reactive changes interpolate via Godot C++ PropertyTweener over dur.
func (e Elem) TweenPos[V runtime.Vec2Val](pos V, dur time.Duration, trans ...anim.TransType) Elem {
	in := runtime.ToInVec2(pos)
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return Set(e, schema.PropPos, lit)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		initApplied := false
		runtime.BindProp(m, id, runtime.PropDesc[style.Vec2]{
			ID:    schema.PropPos.ID,
			Name:  schema.PropPos.Name,
			Equal: schema.PropPos.Equal,
			Apply: func(h runtime.Host, id runtime.NodeID, next style.Vec2) {
				if !initApplied {
					initApplied = true
					h.SetVec2(id, schema.PropPos.ID, next)
					return
				}
				h.StartTween(id, applyOptTrans(anim.PositionTo(next.X, next.Y, dur), trans), nil)
			},
		}, in)
	})
}

// TweenScale binds PropScale so initial mount applies statically and subsequent
// reactive changes interpolate via Godot C++ PropertyTweener over dur.
func (e Elem) TweenScale[V runtime.Vec2Val](sc V, dur time.Duration, trans ...anim.TransType) Elem {
	in := runtime.ToInVec2(sc)
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return Set(e, schema.PropScale, lit)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		initApplied := false
		runtime.BindProp(m, id, runtime.PropDesc[style.Vec2]{
			ID:    schema.PropScale.ID,
			Name:  schema.PropScale.Name,
			Equal: schema.PropScale.Equal,
			Apply: func(h runtime.Host, id runtime.NodeID, next style.Vec2) {
				if !initApplied {
					initApplied = true
					h.SetVec2(id, schema.PropScale.ID, next)
					return
				}
				h.StartTween(id, applyOptTrans(anim.ScaleTo(next.X, next.Y, dur), trans), nil)
			},
		}, in)
	})
}

// TweenSize binds PropSize so initial mount applies statically and subsequent
// reactive changes interpolate via Godot C++ PropertyTweener over dur.
func (e Elem) TweenSize[V runtime.Vec2Val](sz V, dur time.Duration, trans ...anim.TransType) Elem {
	in := runtime.ToInVec2(sz)
	if !in.IsSet() {
		return e
	}
	if lit, ok := in.Static(); ok {
		return Set(e, schema.PropSize, lit)
	}
	return e.withOp(func(m *runtime.Assembler, id runtime.NodeID) {
		initApplied := false
		runtime.BindProp(m, id, runtime.PropDesc[style.Vec2]{
			ID:    schema.PropSize.ID,
			Name:  schema.PropSize.Name,
			Equal: schema.PropSize.Equal,
			Apply: func(h runtime.Host, id runtime.NodeID, next style.Vec2) {
				if !initApplied {
					initApplied = true
					h.SetVec2(id, schema.PropSize.ID, next)
					return
				}
				h.StartTween(id, applyOptTrans(anim.SizeTo(next.X, next.Y, dur), trans), nil)
			},
		}, in)
	})
}
