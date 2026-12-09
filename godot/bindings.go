package godot

import (
	"fmt"

	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/AspectRatioContainer"
	"graphics.gd/classdb/BaseButton"
	"graphics.gd/classdb/BoxContainer"
	"graphics.gd/classdb/Button"
	"graphics.gd/classdb/ButtonGroup"
	"graphics.gd/classdb/CenterContainer"
	"graphics.gd/classdb/CheckBox"
	"graphics.gd/classdb/CheckButton"
	"graphics.gd/classdb/ColorRect"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/FoldableContainer"
	"graphics.gd/classdb/GridContainer"
	"graphics.gd/classdb/HBoxContainer"
	"graphics.gd/classdb/HFlowContainer"
	"graphics.gd/classdb/HScrollBar"
	"graphics.gd/classdb/HSeparator"
	"graphics.gd/classdb/HSlider"
	"graphics.gd/classdb/HSplitContainer"
	"graphics.gd/classdb/Input"
	"graphics.gd/classdb/InputEvent"
	"graphics.gd/classdb/InputEventKey"
	"graphics.gd/classdb/InputEventMouseButton"
	"graphics.gd/classdb/ItemList"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/LinkButton"
	"graphics.gd/classdb/MarginContainer"
	"graphics.gd/classdb/NinePatchRect"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/OptionButton"
	"graphics.gd/classdb/PanelContainer"
	"graphics.gd/classdb/ProgressBar"
	"graphics.gd/classdb/Range"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/ScrollContainer"
	"graphics.gd/classdb/Slider"
	"graphics.gd/classdb/SpinBox"
	"graphics.gd/classdb/SplitContainer"
	"graphics.gd/classdb/TabBar"
	"graphics.gd/classdb/TabContainer"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/TextServer"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/classdb/TextureButton"
	"graphics.gd/classdb/TextureProgressBar"
	"graphics.gd/classdb/TextureRect"
	"graphics.gd/classdb/Tree"
	"graphics.gd/classdb/TreeItem"
	"graphics.gd/classdb/VBoxContainer"
	"graphics.gd/classdb/VScrollBar"
	"graphics.gd/classdb/VSeparator"
	"graphics.gd/classdb/VSlider"
	"graphics.gd/classdb/VSplitContainer"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
)

type trampolineBox struct {
	alive    bool
	suppress int

	boundGuiInput bool
	boundClick    bool
	boundPtrEnter bool
	boundPtrExit  bool
	boundResized  bool
	boundToggle   bool
	boundValue    bool
	boundScrollX  bool
	boundScrollY  bool
	boundText     bool
	boundSubmit   bool
	boundFocus    bool
	boundItemSel  bool
	boundTabSel   bool
	boundFold     bool
	boundMeta     bool
	boundTreeSel  bool
	boundTreeCol  bool
	boundTreeBtn  bool

	onClick        []func()
	onDoubleClick  []func()
	onRightClick   []func()
	onPtrEnter     []func()
	onPtrExit      []func()
	onResized      []func()
	onToggle       []func(bool)
	onFoldChange   []func(bool)
	onFocusChange  []func(bool)
	onValueChange  []func(float64)
	onTextChange   []func(string)
	onTextSubmit   []func(string)
	onTabSelect    []func(int)
	onItemSelect   []func(int)
	onScrollX      []func(int)
	onScrollY      []func(int)
	onKeyDown      []func(schema.KeyEvent)
	onMetaClick    []func(schema.MetaLinkEvent)
	onTreeSelect   []func(string)
	onTreeCollapse []func(schema.TreeCollapseEvent)
	onTreeButton   []func(schema.TreeButtonEvent)
}

func (b *trampolineBox) withSuppress(fn func()) {
	b.suppress++
	defer func() { b.suppress-- }()
	fn()
}

func (b *trampolineBox) canFire() bool {
	return b != nil && b.alive && b.suppress == 0
}

type treeState struct {
	rowKeys []string
}

func (ts *treeState) reset() { ts.rowKeys = ts.rowKeys[:0] }
func (ts *treeState) allocKey(key string) int64 {
	ts.rowKeys = append(ts.rowKeys, key)
	return int64(len(ts.rowKeys))
}
func (ts *treeState) lookupMeta(meta any) (string, bool) {
	var idx int
	switch v := meta.(type) {
	case int64:
		idx = int(v)
	case int32:
		idx = int(v)
	case int:
		idx = v
	case float64:
		idx = int(v)
	default:
		return "", false
	}
	if idx <= 0 || idx > len(ts.rowKeys) {
		return "", false
	}
	return ts.rowKeys[idx-1], true
}

func (h *Host) instantiateWidget(desc rt.WidgetDesc) (Node.Instance, Control.Instance, CustomWidgetInstance) {
	switch desc.ID {
	case schema.VBox.ID:
		n := VBoxContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.HBox.ID:
		n := HBoxContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Flow.ID:
		n := HFlowContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Grid.ID:
		n := GridContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Margin.ID:
		n := MarginContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Center.ID:
		n := CenterContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Panel.ID:
		n := PanelContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Scroll.ID:
		n := ScrollContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.HSplit.ID:
		n := HSplitContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.VSplit.ID:
		n := VSplitContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Foldable.ID:
		n := FoldableContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.AspectRatio.ID:
		n := AspectRatioContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Control.ID:
		n := Control.New()
		return n.AsNode(), n, CustomWidgetInstance{}
	case schema.Label.ID:
		n := Label.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.RichText.ID:
		n := RichTextLabel.New()
		n.SetBbcodeEnabled(false)
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.TextureRect.ID:
		n := TextureRect.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.NinePatchRect.ID:
		n := NinePatchRect.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.ColorRect.ID:
		n := ColorRect.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.HSeparator.ID:
		n := HSeparator.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.VSeparator.ID:
		n := VSeparator.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.ProgressBar.ID:
		n := ProgressBar.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.TextureProgressBar.ID:
		n := TextureProgressBar.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Button.ID:
		n := Button.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.TextureButton.ID:
		n := TextureButton.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.LinkButton.ID:
		n := LinkButton.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.CheckBox.ID:
		n := CheckBox.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.CheckButton.ID:
		n := CheckButton.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.TabBar.ID:
		n := TabBar.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.TabContainer.ID:
		n := TabContainer.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.SpinBox.ID:
		n := SpinBox.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.HSlider.ID:
		n := HSlider.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.VSlider.ID:
		n := VSlider.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.LineEdit.ID:
		n := LineEdit.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.TextEdit.ID:
		n := TextEdit.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.OptionButton.ID:
		n := OptionButton.New()
		n.SetFitToLongestItem(false)
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.Tree.ID:
		n := Tree.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	case schema.ItemList.ID:
		n := ItemList.New()
		return n.AsNode(), n.AsControl(), CustomWidgetInstance{}
	default:
		customMu.RLock()
		factory := customRegistry[desc.ID]
		customMu.RUnlock()
		if factory != nil {
			ci := factory()
			ctrl, _ := Object.As[Control.Instance](ci.Node)
			return ci.Node, ctrl, ci
		}
		n := Control.New()
		return n.AsNode(), n, CustomWidgetInstance{}
	}
}

func (h *Host) HasIMEComposition(id rt.NodeID) bool {
	s := h.resolveSlot(id)
	if s == nil {
		return false
	}
	if le, ok := Object.As[LineEdit.Instance](s.node); ok {
		return le.HasImeText()
	}
	if te, ok := Object.As[TextEdit.Instance](s.node); ok {
		return te.HasImeText()
	}
	return false
}

func (h *Host) getOrCreateButtonGroup(name string) ButtonGroup.Instance {
	for i := range h.buttonGroups {
		if h.buttonGroups[i].name == name {
			return h.buttonGroups[i].group
		}
	}
	bg := ButtonGroup.New()
	h.buttonGroups = append(h.buttonGroups, namedButtonGroup{name: name, group: bg})
	return bg
}

func applySeparationOverride(node Node.Instance, ctrl Control.Instance, gap int) {
	if ctrl == Control.Nil {
		return
	}
	if _, ok := Object.As[GridContainer.Instance](node); ok {
		ctrl.AddThemeConstantOverride("h_separation", gap)
		ctrl.AddThemeConstantOverride("v_separation", gap)
	} else if _, ok := Object.As[HFlowContainer.Instance](node); ok {
		ctrl.AddThemeConstantOverride("h_separation", gap)
		ctrl.AddThemeConstantOverride("v_separation", gap)
	} else {
		ctrl.AddThemeConstantOverride("separation", gap)
	}
}

// --- Typed Property Applicators ---

func (h *Host) SetBool(id rt.NodeID, prop rt.PropID, v bool) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	node, box := s.node, s.box
	switch prop {
	case schema.PropFolded.ID:
		if fc, ok := Object.As[FoldableContainer.Instance](node); ok {
			box.withSuppress(func() {
				fc.SetFolded(v)
				_ = fc.Folded()
			})
		}
	case schema.PropFitContent.ID:
		if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
			rtl.SetFitContent(v)
		}
	case schema.PropScrollActive.ID:
		if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
			rtl.SetScrollActive(v)
		}
	case schema.PropScrollFollowing.ID:
		if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
			rtl.SetScrollFollowing(v)
		}
	case schema.PropAutowrap.ID:
		mode := TextServer.AutowrapOff
		if v {
			mode = TextServer.AutowrapWordSmart
		}
		if lbl, ok := Object.As[Label.Instance](node); ok {
			lbl.SetAutowrapMode(mode)
		} else if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
			rtl.SetAutowrapMode(mode)
		} else if te, ok := Object.As[TextEdit.Instance](node); ok {
			te.SetAutowrapMode(mode)
		}
	case schema.PropEditable.ID:
		if le, ok := Object.As[LineEdit.Instance](node); ok {
			le.SetEditable(v)
		} else if te, ok := Object.As[TextEdit.Instance](node); ok {
			te.SetEditable(v)
		} else if sb, ok := Object.As[SpinBox.Instance](node); ok {
			sb.SetEditable(v)
		} else if sl, ok := Object.As[Slider.Instance](node); ok {
			sl.SetEditable(v)
		}
	case schema.PropSecret.ID:
		if le, ok := Object.As[LineEdit.Instance](node); ok {
			le.SetSecret(v)
		}
	case schema.PropDisabled.ID:
		if bb, ok := Object.As[BaseButton.Instance](node); ok {
			bb.SetDisabled(v)
		}
	case schema.PropToggleMode.ID:
		if bb, ok := Object.As[BaseButton.Instance](node); ok {
			bb.SetToggleMode(v)
		}
	case schema.PropPressed.ID:
		if bb, ok := Object.As[BaseButton.Instance](node); ok {
			box.withSuppress(func() {
				bb.SetPressedNoSignal(v)
				_ = bb.ButtonPressed()
			})
		}
	case schema.PropFlat.ID:
		if btn, ok := Object.As[Button.Instance](node); ok {
			btn.SetFlat(v)
		}
	case schema.PropExpandIcon.ID:
		if btn, ok := Object.As[Button.Instance](node); ok {
			btn.SetExpandIcon(v)
		}
	case schema.PropShowPercentage.ID:
		if pb, ok := Object.As[ProgressBar.Instance](node); ok {
			pb.SetShowPercentage(v)
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetInt(id rt.NodeID, prop rt.PropID, v int) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	node, ctrl, box := s.node, s.ctrl, s.box
	switch prop {
	case schema.PropGap.ID:
		applySeparationOverride(node, ctrl, v)
	case schema.PropAlign.ID:
		align := style.Align(v)
		if lbl, ok := Object.As[Label.Instance](node); ok {
			lbl.SetHorizontalAlignment(toGDHorizAlign(align))
		} else if btn, ok := Object.As[Button.Instance](node); ok {
			btn.SetAlignment(toGDHorizAlign(align))
		} else if fc, ok := Object.As[FoldableContainer.Instance](node); ok {
			fc.SetTitleAlignment(toGDHorizAlign(align))
		} else if bc, ok := Object.As[BoxContainer.Instance](node); ok {
			switch align {
			case style.AlignCenter:
				bc.SetAlignment(1)
			case style.AlignEnd:
				bc.SetAlignment(2)
			default:
				bc.SetAlignment(0)
			}
		}
	case schema.PropColumns.ID:
		if g, ok := Object.As[GridContainer.Instance](node); ok && v > 0 {
			g.SetColumns(v)
		}
	case schema.PropSplitOffset.ID:
		if sp, ok := Object.As[SplitContainer.Instance](node); ok {
			box.withSuppress(func() {
				sp.SetSplitOffset(v)
				_ = sp.SplitOffset()
			})
		}
	case schema.PropScrollX.ID:
		if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
			box.withSuppress(func() {
				sc.SetScrollHorizontal(v)
				_ = sc.ScrollHorizontal()
			})
		}
	case schema.PropScrollY.ID:
		if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
			box.withSuppress(func() {
				sc.SetScrollVertical(v)
				_ = sc.ScrollVertical()
			})
		}
	case schema.PropHScrollMode.ID:
		if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
			sc.SetHorizontalScrollMode(ScrollContainer.ScrollMode(v))
		}
	case schema.PropVScrollMode.ID:
		if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
			sc.SetVerticalScrollMode(ScrollContainer.ScrollMode(v))
		}
	case schema.PropFontSize.ID:
		if v > 0 && ctrl != Control.Nil {
			if s.widget.ID == schema.RichText.ID {
				ctrl.AddThemeFontSizeOverride("normal_font_size", v)
				ctrl.AddThemeFontSizeOverride("bold_font_size", v)
				ctrl.AddThemeFontSizeOverride("italics_font_size", v)
				ctrl.AddThemeFontSizeOverride("bold_italics_font_size", v)
				ctrl.AddThemeFontSizeOverride("mono_font_size", v)
			} else {
				ctrl.AddThemeFontSizeOverride("font_size", v)
			}
		}
	case schema.PropMaxLength.ID:
		if le, ok := Object.As[LineEdit.Instance](node); ok {
			le.SetMaxLength(v)
		}
	case schema.PropStretchMode.ID:
		if tr, ok := Object.As[TextureRect.Instance](node); ok {
			tr.SetStretchMode(TextureRect.StretchMode(v))
		}
	case schema.PropCurrentTab.ID:
		if tb, ok := Object.As[TabBar.Instance](node); ok {
			box.withSuppress(func() {
				tb.SetCurrentTab(v)
				_ = tb.CurrentTab()
			})
		} else if tc, ok := Object.As[TabContainer.Instance](node); ok {
			box.withSuppress(func() {
				tc.SetCurrentTab(v)
				_ = tc.CurrentTab()
			})
		}
	case schema.PropSelectedIndex.ID:
		if ob, ok := Object.As[OptionButton.Instance](node); ok {
			box.withSuppress(func() {
				ob.Select(v)
				_ = ob.Selected()
			})
		} else if il, ok := Object.As[ItemList.Instance](node); ok {
			box.withSuppress(func() {
				if v >= 0 {
					il.Select(v)
				} else {
					il.DeselectAll()
				}
				_ = il.IsAnythingSelected()
			})
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetFloat(id rt.NodeID, prop rt.PropID, v float64) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if prop == schema.PropRatio.ID {
		if ar, ok := Object.As[AspectRatioContainer.Instance](s.node); ok && v > 0 {
			ar.SetRatio(Float.X(v))
		}
		return
	}
	if rg, ok := Object.As[Range.Instance](s.node); ok {
		box := s.box
		switch prop {
		case schema.PropMinValue.ID:
			box.withSuppress(func() {
				rg.SetMinValue(Float.X(v))
				_ = rg.Value()
			})
		case schema.PropMaxValue.ID:
			box.withSuppress(func() {
				rg.SetMaxValue(Float.X(v))
				_ = rg.Value()
			})
		case schema.PropStep.ID:
			box.withSuppress(func() {
				rg.SetStep(Float.X(v))
				_ = rg.Value()
			})
		case schema.PropValue.ID:
			box.withSuppress(func() {
				rg.SetValueNoSignal(Float.X(v))
				_ = rg.Value()
			})
		}
		return
	}
	if s.custom.SetCustom != nil {
		s.custom.SetCustom(prop, v)
	}
}

func (h *Host) SetString(id rt.NodeID, prop rt.PropID, v string) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	node, ctrl, box := s.node, s.ctrl, s.box
	switch prop {
	case schema.PropCustomName.ID:
		if node != Node.Nil && v != "" {
			node.SetName(v)
		}
	case schema.PropThemeVariation.ID:
		if ctrl != Control.Nil {
			ctrl.SetThemeTypeVariation(v)
		}
	case schema.PropTooltip.ID:
		if ctrl != Control.Nil {
			ctrl.SetTooltipText(v)
		}
	case schema.PropTitle.ID:
		if fc, ok := Object.As[FoldableContainer.Instance](node); ok {
			fc.SetTitle(v)
		}
	case schema.PropText.ID:
		if lbl, ok := Object.As[Label.Instance](node); ok {
			lbl.SetText(v)
		} else if btn, ok := Object.As[Button.Instance](node); ok {
			btn.SetText(v)
		} else if lb, ok := Object.As[LinkButton.Instance](node); ok {
			lb.SetText(v)
		} else if le, ok := Object.As[LineEdit.Instance](node); ok {
			// Angular pre-write equality short-circuit: preserves user caret position!
			if le.Text() != v {
				box.withSuppress(func() {
					le.SetText(v)
					_ = le.Text()
				})
			}
		} else if te, ok := Object.As[TextEdit.Instance](node); ok {
			if te.Text() != v {
				box.withSuppress(func() {
					te.SetText(v)
					_ = te.Text()
				})
			}
		}
	case schema.PropPlaceholder.ID:
		if le, ok := Object.As[LineEdit.Instance](node); ok {
			le.SetPlaceholderText(v)
		} else if te, ok := Object.As[TextEdit.Instance](node); ok {
			te.SetPlaceholderText(v)
		}
	case schema.PropTexture.ID, schema.PropIcon.ID:
		var tex Texture2D.Instance
		if v != "" && h.textures != nil {
			if resolved, ok := h.textures.ResolveTexture(v); ok {
				tex = resolved
			}
		}
		if btn, ok := Object.As[Button.Instance](node); ok {
			btn.SetIcon(tex)
		} else if tr, ok := Object.As[TextureRect.Instance](node); ok {
			tr.SetTexture(tex)
		} else if np, ok := Object.As[NinePatchRect.Instance](node); ok {
			np.SetTexture(tex)
		} else if tb, ok := Object.As[TextureButton.Instance](node); ok {
			tb.SetTextureNormal(tex)
		}
	case schema.PropButtonGroup.ID:
		if v != "" {
			if bb, ok := Object.As[BaseButton.Instance](node); ok {
				bb.SetToggleMode(true)
				Object.Call(bb, "set_button_group", h.getOrCreateButtonGroup(v))
			}
		}
	case schema.PropURI.ID:
		if lb, ok := Object.As[LinkButton.Instance](node); ok {
			lb.SetUri(v)
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetColor(id rt.NodeID, prop rt.PropID, v style.RGBA) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	switch prop {
	case schema.PropModulate.ID:
		if s.ctrl != Control.Nil {
			s.ctrl.AsCanvasItem().SetModulate(toGDColor(v))
		}
	case schema.PropFontColor.ID:
		if s.ctrl != Control.Nil {
			key := "font_color"
			if s.widget.ID == schema.RichText.ID {
				key = "default_color"
			}
			if v == (style.RGBA{}) {
				s.ctrl.RemoveThemeColorOverride(key)
			} else {
				s.ctrl.AddThemeColorOverride(key, toGDColor(v))
			}
		}
	case schema.PropColor.ID:
		if cr, ok := Object.As[ColorRect.Instance](s.node); ok {
			cr.SetColor(toGDColor(v))
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetVec2(id rt.NodeID, prop rt.PropID, v style.Vec2) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if s.ctrl != Control.Nil {
		s.ctrl.SetCustomMinimumSize(Vector2.XY{X: Float.X(v.X), Y: Float.X(v.Y)})
	}
	if s.custom.SetCustom != nil {
		s.custom.SetCustom(prop, v)
	}
}

func (h *Host) SetInsets(id rt.NodeID, prop rt.PropID, v style.Insets) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	switch prop {
	case schema.PropMargins.ID:
		if s.ctrl != Control.Nil {
			s.ctrl.AddThemeConstantOverride("margin_left", v.Left)
			s.ctrl.AddThemeConstantOverride("margin_top", v.Top)
			s.ctrl.AddThemeConstantOverride("margin_right", v.Right)
			s.ctrl.AddThemeConstantOverride("margin_bottom", v.Bottom)
		}
	case schema.PropPatchMargins.ID:
		if np, ok := Object.As[NinePatchRect.Instance](s.node); ok {
			np.SetPatchMarginLeft(v.Left)
			np.SetPatchMarginTop(v.Top)
			np.SetPatchMarginRight(v.Right)
			np.SetPatchMarginBottom(v.Bottom)
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetCustomProp(id rt.NodeID, prop rt.PropID, val any) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	node, box := s.node, s.box
	switch prop {
	case schema.PropRichDoc.ID:
		if doc, ok := val.(richtext.Doc); ok {
			if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
				RenderRichText(rtl, doc, h.textures)
			}
		}
	case schema.PropTabs.ID:
		if titles, ok := val.([]string); ok {
			if tb, ok := Object.As[TabBar.Instance](node); ok {
				box.withSuppress(func() {
					tb.ClearTabs()
					for _, t := range titles {
						tb.MoreArgs().AddTab(t, Texture2D.Nil)
					}
					_ = tb.TabCount()
				})
			}
		}
	case schema.PropOptions.ID:
		if opts, ok := val.([]string); ok {
			if ob, ok := Object.As[OptionButton.Instance](node); ok {
				box.withSuppress(func() {
					ob.Clear()
					for _, lbl := range opts {
						ob.AddItem(lbl)
					}
					_ = ob.Selected()
				})
			}
		}
	case schema.PropItems.ID:
		if items, ok := val.([]schema.ListItem); ok {
			if il, ok := Object.As[ItemList.Instance](node); ok {
				box.withSuppress(func() {
					il.Clear()
					for _, it := range items {
						idx := il.AddItem(it.Text)
						if it.Disabled {
							il.SetItemDisabled(idx, true)
						}
						if it.Tooltip != "" {
							il.SetItemTooltip(idx, it.Tooltip)
						}
					}
					_ = il.IsAnythingSelected()
				})
			}
		}
	case schema.PropTreeSpec.ID:
		if spec, ok := val.(schema.TreeSpec); ok {
			if tree, ok := Object.As[Tree.Instance](node); ok {
				if s.tree == nil {
					s.tree = &treeState{}
				}
				h.applyNativeTreeSpec(tree, s.tree, box, spec)
			}
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, val)
		}
	}
}

func (h *Host) applyNativeTreeSpec(tree Tree.Instance, ts *treeState, box *trampolineBox, spec schema.TreeSpec) {
	if tree == Tree.Nil {
		return
	}
	box.withSuppress(func() {
		ts.reset()
		tree.Clear()

		colCount := len(spec.Columns)
		if colCount <= 0 {
			colCount = 1
		}
		tree.SetColumns(colCount)
		tree.SetHideRoot(spec.HideRoot)
		tree.SetColumnTitlesVisible(spec.ColumnTitlesVisible)
		for i, col := range spec.Columns {
			tree.SetColumnTitle(i, col.Title)
			tree.SetColumnExpand(i, col.Expand)
			if col.MinWidth > 0 {
				tree.SetColumnCustomMinimumWidth(i, col.MinWidth)
			}
		}

		root := tree.CreateItem()
		var toSelect TreeItem.Instance
		var populate func(parent TreeItem.Instance, rows []schema.TreeRow)
		populate = func(parent TreeItem.Instance, rows []schema.TreeRow) {
			for i := range rows {
				r := &rows[i]
				item := tree.MoreArgs().CreateItem(parent, -1)
				metaID := ts.allocKey(r.Key)
				item.SetMetadata(0, metaID)
				for c := 0; c < len(r.Cells) && c < colCount; c++ {
					item.SetText(c, r.Cells[c])
					if r.Tooltip != "" {
						item.SetTooltipText(c, r.Tooltip)
					}
					if !r.Selectable && len(r.Children) > 0 {
						item.SetSelectable(c, false)
					}
				}
				if r.Icon != "" && h.textures != nil {
					if tex, ok := h.textures.ResolveTexture(r.Icon); ok && tex != Texture2D.Nil {
						item.SetIcon(0, tex)
					}
				}
				if r.Collapsed {
					item.SetCollapsed(true)
				}
				for _, btn := range r.Buttons {
					if btn.Icon != "" && h.textures != nil {
						if tex, ok := h.textures.ResolveTexture(btn.Icon); ok && tex != Texture2D.Nil {
							item.MoreArgs().AddButton(colCount-1, tex, btn.ID, btn.Disabled, btn.Tooltip, "")
						}
					}
				}
				if spec.SelectedKey != "" && r.Key == spec.SelectedKey {
					toSelect = item
				}
				if len(r.Children) > 0 {
					populate(item, r.Children)
				}
			}
		}
		populate(root, spec.Rows)
		if toSelect != TreeItem.Nil {
			toSelect.Select(0)
		}
		_ = tree.GetSelected() // flush graphics.gd CGo ring buffer synchronously while suppress > 0
	})
}

// --- Event Binding & Normalization ---

func (h *Host) ensureGuiInputHook(s *godotSlot) {
	box := s.box
	if box.boundGuiInput || s.ctrl == Control.Nil {
		return
	}
	box.boundGuiInput = true
	ctrl := s.ctrl
	_, isBaseButton := Object.As[BaseButton.Instance](s.node)

	ctrl.OnGuiInput(func(ev InputEvent.Instance) {
		if !box.canFire() || ev == InputEvent.Nil {
			return
		}
		if mb, ok := Object.As[InputEventMouseButton.Instance](ev); ok {
			switch mb.ButtonIndex() {
			case Input.MouseButtonLeft:
				if mb.AsInputEvent().IsPressed() {
					if mb.DoubleClick() && len(box.onDoubleClick) > 0 {
						ctrl.AcceptEvent()
						for _, fn := range box.onDoubleClick {
							fn()
						}
						return
					}
					if !isBaseButton && len(box.onClick) > 0 {
						ctrl.AcceptEvent()
						for _, fn := range box.onClick {
							fn()
						}
					}
				}
			case Input.MouseButtonRight:
				if len(box.onRightClick) > 0 {
					// Consume RMB on both press and release so context menus never leak to game camera.
					ctrl.AcceptEvent()
					if mb.AsInputEvent().IsPressed() {
						for _, fn := range box.onRightClick {
							fn()
						}
					}
				}
			}
			return
		}
		if ke, ok := Object.As[InputEventKey.Instance](ev); ok && len(box.onKeyDown) > 0 {
			if ke.AsInputEvent().IsPressed() {
				keyName := normalizeKeycode(ke.Keycode())
				if keyName != "" {
					mods := ke.AsInputEventWithModifiers()
					kev := schema.KeyEvent{
						Key:   keyName,
						Shift: mods.ShiftPressed(),
						Ctrl:  mods.CtrlPressed(),
						Alt:   mods.AltPressed(),
						Meta:  mods.MetaPressed(),
					}
					for _, fn := range box.onKeyDown {
						fn(kev)
					}
				}
			}
		}
	})
}

func normalizeKeycode(k Input.Key) string {
	switch k {
	case Input.KeyEscape:
		return "Escape"
	case Input.KeyEnter, Input.KeyKpEnter:
		return "Enter"
	case Input.KeyUp:
		return "ArrowUp"
	case Input.KeyDown:
		return "ArrowDown"
	case Input.KeyLeft:
		return "ArrowLeft"
	case Input.KeyRight:
		return "ArrowRight"
	case Input.KeyHome:
		return "Home"
	case Input.KeyEnd:
		return "End"
	case Input.KeyPageup:
		return "PageUp"
	case Input.KeyPagedown:
		return "PageDown"
	case Input.KeyTab:
		return "Tab"
	case Input.KeyBackspace:
		return "Backspace"
	case Input.KeyDelete:
		return "Delete"
	case Input.KeySpace:
		return "Space"
	default:
		return ""
	}
}

func (h *Host) BindEvent(id rt.NodeID, ev rt.EventID, handler any) {
	s := h.resolveSlot(id)
	if s == nil || handler == nil {
		return
	}
	box := s.box
	switch ev {
	case schema.EvClick.ID:
		fn, ok := handler.(func())
		if !ok {
			return
		}
		box.onClick = append(box.onClick, fn)
		if bb, ok := Object.As[BaseButton.Instance](s.node); ok {
			if !box.boundClick {
				box.boundClick = true
				bb.OnPressed(func() {
					if box.canFire() {
						for _, cb := range box.onClick {
							cb()
						}
					}
				})
			}
		} else {
			h.ensureGuiInputHook(s)
		}

	case schema.EvDoubleClick.ID:
		if fn, ok := handler.(func()); ok {
			box.onDoubleClick = append(box.onDoubleClick, fn)
			h.ensureGuiInputHook(s)
		}

	case schema.EvRightClick.ID:
		if fn, ok := handler.(func()); ok {
			box.onRightClick = append(box.onRightClick, fn)
			h.ensureGuiInputHook(s)
		}

	case schema.EvPointerEnter.ID:
		if fn, ok := handler.(func()); ok && s.ctrl != Control.Nil {
			box.onPtrEnter = append(box.onPtrEnter, fn)
			if !box.boundPtrEnter {
				box.boundPtrEnter = true
				s.ctrl.OnMouseEntered(func() {
					if box.canFire() {
						for _, cb := range box.onPtrEnter {
							cb()
						}
					}
				})
			}
		}

	case schema.EvPointerExit.ID:
		if fn, ok := handler.(func()); ok && s.ctrl != Control.Nil {
			box.onPtrExit = append(box.onPtrExit, fn)
			if !box.boundPtrExit {
				box.boundPtrExit = true
				s.ctrl.OnMouseExited(func() {
					if box.canFire() {
						for _, cb := range box.onPtrExit {
							cb()
						}
					}
				})
			}
		}

	case schema.EvResized.ID:
		if fn, ok := handler.(func()); ok && s.ctrl != Control.Nil {
			box.onResized = append(box.onResized, fn)
			if !box.boundResized {
				box.boundResized = true
				s.ctrl.OnResized(func() {
					if box.canFire() {
						for _, cb := range box.onResized {
							cb()
						}
					}
				})
			}
		}

	case schema.EvToggle.ID:
		if fn, ok := handler.(func(bool)); ok {
			box.onToggle = append(box.onToggle, fn)
			if !box.boundToggle {
				if bb, ok := Object.As[BaseButton.Instance](s.node); ok {
					box.boundToggle = true
					bb.OnToggled(func(pressed bool) {
						if box.canFire() {
							for _, cb := range box.onToggle {
								cb(pressed)
							}
						}
					})
				}
			}
		}

	case schema.EvFoldChange.ID:
		if fn, ok := handler.(func(bool)); ok {
			box.onFoldChange = append(box.onFoldChange, fn)
			if !box.boundFold {
				if fc, ok := Object.As[FoldableContainer.Instance](s.node); ok {
					box.boundFold = true
					fc.OnFoldingChanged(func(folded bool) {
						if box.canFire() {
							for _, cb := range box.onFoldChange {
								cb(folded)
							}
						}
					})
				}
			}
		}

	case schema.EvFocusChange.ID:
		if fn, ok := handler.(func(bool)); ok && s.ctrl != Control.Nil {
			box.onFocusChange = append(box.onFocusChange, fn)
			if !box.boundFocus {
				box.boundFocus = true
				s.ctrl.OnFocusEntered(func() {
					if box.canFire() {
						for _, cb := range box.onFocusChange {
							cb(true)
						}
					}
				})
				s.ctrl.OnFocusExited(func() {
					if box.canFire() {
						for _, cb := range box.onFocusChange {
							cb(false)
						}
					}
				})
			}
		}

	case schema.EvValueChange.ID:
		if fn, ok := handler.(func(float64)); ok {
			box.onValueChange = append(box.onValueChange, fn)
			if !box.boundValue {
				if rg, ok := Object.As[Range.Instance](s.node); ok {
					box.boundValue = true
					rg.OnValueChanged(func(v Float.X) {
						if box.canFire() {
							fv := float64(v)
							for _, cb := range box.onValueChange {
								cb(fv)
							}
						}
					})
				}
			}
		}

	case schema.EvScrollX.ID:
		if fn, ok := handler.(func(int)); ok {
			box.onScrollX = append(box.onScrollX, fn)
			if !box.boundScrollX {
				if sc, ok := Object.As[ScrollContainer.Instance](s.node); ok {
					if hb := sc.GetHScrollBar(); hb != HScrollBar.Nil {
						box.boundScrollX = true
						hb.AsRange().OnValueChanged(func(v Float.X) {
							if box.canFire() {
								iv := int(v)
								for _, cb := range box.onScrollX {
									cb(iv)
								}
							}
						})
					}
				}
			}
		}

	case schema.EvScrollY.ID:
		if fn, ok := handler.(func(int)); ok {
			box.onScrollY = append(box.onScrollY, fn)
			if !box.boundScrollY {
				if sc, ok := Object.As[ScrollContainer.Instance](s.node); ok {
					if vb := sc.GetVScrollBar(); vb != VScrollBar.Nil {
						box.boundScrollY = true
						vb.AsRange().OnValueChanged(func(v Float.X) {
							if box.canFire() {
								iv := int(v)
								for _, cb := range box.onScrollY {
									cb(iv)
								}
							}
						})
					}
				}
			}
		}

	case schema.EvTextChange.ID:
		if fn, ok := handler.(func(string)); ok {
			box.onTextChange = append(box.onTextChange, fn)
			if !box.boundText {
				if le, ok := Object.As[LineEdit.Instance](s.node); ok {
					box.boundText = true
					le.OnTextChanged(func(txt string) {
						if box.canFire() {
							for _, cb := range box.onTextChange {
								cb(txt)
							}
						}
					})
				} else if te, ok := Object.As[TextEdit.Instance](s.node); ok {
					box.boundText = true
					te.OnTextChanged(func() {
						if box.canFire() {
							txt := te.Text()
							for _, cb := range box.onTextChange {
								cb(txt)
							}
						}
					})
				}
			}
		}

	case schema.EvTextSubmit.ID:
		if fn, ok := handler.(func(string)); ok {
			box.onTextSubmit = append(box.onTextSubmit, fn)
			if !box.boundSubmit {
				if le, ok := Object.As[LineEdit.Instance](s.node); ok {
					box.boundSubmit = true
					le.OnTextSubmitted(func(txt string) {
						if box.canFire() {
							for _, cb := range box.onTextSubmit {
								cb(txt)
							}
						}
					})
				}
			}
		}

	case schema.EvTabSelect.ID:
		if fn, ok := handler.(func(int)); ok {
			box.onTabSelect = append(box.onTabSelect, fn)
			if !box.boundTabSel {
				if tb, ok := Object.As[TabBar.Instance](s.node); ok {
					box.boundTabSel = true
					tb.OnTabSelected(func(idx int) {
						if box.canFire() {
							for _, cb := range box.onTabSelect {
								cb(idx)
							}
						}
					})
				} else if tc, ok := Object.As[TabContainer.Instance](s.node); ok {
					box.boundTabSel = true
					tc.OnTabSelected(func(idx int) {
						if box.canFire() {
							for _, cb := range box.onTabSelect {
								cb(idx)
							}
						}
					})
				}
			}
		}

	case schema.EvItemSelect.ID:
		if fn, ok := handler.(func(int)); ok {
			box.onItemSelect = append(box.onItemSelect, fn)
			if !box.boundItemSel {
				if ob, ok := Object.As[OptionButton.Instance](s.node); ok {
					box.boundItemSel = true
					ob.OnItemSelected(func(idx int) {
						if box.canFire() {
							for _, cb := range box.onItemSelect {
								cb(idx)
							}
						}
					})
				} else if il, ok := Object.As[ItemList.Instance](s.node); ok {
					box.boundItemSel = true
					il.OnItemSelected(func(idx int) {
						if box.canFire() {
							for _, cb := range box.onItemSelect {
								cb(idx)
							}
						}
					})
				}
			}
		}

	case schema.EvKeyDown.ID:
		if fn, ok := handler.(func(schema.KeyEvent)); ok {
			box.onKeyDown = append(box.onKeyDown, fn)
			if s.ctrl != Control.Nil && s.ctrl.FocusMode() == Control.FocusNone {
				s.ctrl.SetFocusMode(Control.FocusAll)
			}
			h.ensureGuiInputHook(s)
		}

	case schema.EvMetaClick.ID:
		if fn, ok := handler.(func(schema.MetaLinkEvent)); ok {
			box.onMetaClick = append(box.onMetaClick, fn)
			if !box.boundMeta {
				if rtl, ok := Object.As[RichTextLabel.Instance](s.node); ok {
					box.boundMeta = true
					rtl.OnMetaClicked(func(meta any) {
						if box.canFire() {
							kind, payload := splitMetaLinkPayload(fmt.Sprint(meta))
							ev := schema.MetaLinkEvent{Kind: kind, Payload: payload}
							for _, cb := range box.onMetaClick {
								cb(ev)
							}
						}
					})
				}
			}
		}

	case schema.EvTreeSelect.ID:
		if fn, ok := handler.(func(string)); ok {
			box.onTreeSelect = append(box.onTreeSelect, fn)
			if !box.boundTreeSel {
				if tree, ok := Object.As[Tree.Instance](s.node); ok {
					if s.tree == nil {
						s.tree = &treeState{}
					}
					ts := s.tree
					box.boundTreeSel = true
					tree.OnItemSelected(func() {
						if !box.canFire() {
							return
						}
						sel := tree.GetSelected()
						if sel == TreeItem.Nil {
							return
						}
						if key, ok := ts.lookupMeta(sel.GetMetadata(0)); ok {
							for _, cb := range box.onTreeSelect {
								cb(key)
							}
						}
					})
				}
			}
		}

	case schema.EvTreeCollapse.ID:
		if fn, ok := handler.(func(schema.TreeCollapseEvent)); ok {
			box.onTreeCollapse = append(box.onTreeCollapse, fn)
			if !box.boundTreeCol {
				if tree, ok := Object.As[Tree.Instance](s.node); ok {
					if s.tree == nil {
						s.tree = &treeState{}
					}
					ts := s.tree
					box.boundTreeCol = true
					tree.OnItemCollapsed(func(item TreeItem.Instance) {
						if !box.canFire() || item == TreeItem.Nil {
							return
						}
						if key, ok := ts.lookupMeta(item.GetMetadata(0)); ok {
							ev := schema.TreeCollapseEvent{Key: key, Collapsed: item.Collapsed()}
							for _, cb := range box.onTreeCollapse {
								cb(ev)
							}
						}
					})
				}
			}
		}

	case schema.EvTreeButton.ID:
		if fn, ok := handler.(func(schema.TreeButtonEvent)); ok {
			box.onTreeButton = append(box.onTreeButton, fn)
			if !box.boundTreeBtn {
				if tree, ok := Object.As[Tree.Instance](s.node); ok {
					if s.tree == nil {
						s.tree = &treeState{}
					}
					ts := s.tree
					box.boundTreeBtn = true
					tree.OnButtonClicked(func(item TreeItem.Instance, col int, btnID int, _ int) {
						if !box.canFire() || item == TreeItem.Nil {
							return
						}
						if key, ok := ts.lookupMeta(item.GetMetadata(0)); ok {
							ev := schema.TreeButtonEvent{Key: key, Column: col, ButtonID: btnID}
							for _, cb := range box.onTreeButton {
								cb(ev)
							}
						}
					})
				}
			}
		}

	default:
		if s.custom.BindCustomEv != nil {
			s.custom.BindCustomEv(ev, handler)
		}
	}
}
