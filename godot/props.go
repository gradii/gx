package godot

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/AccessibilityServer"
	"graphics.gd/classdb/AspectRatioContainer"
	"graphics.gd/classdb/BaseButton"
	"graphics.gd/classdb/BoxContainer"
	"graphics.gd/classdb/Button"
	"graphics.gd/classdb/ColorRect"
	"graphics.gd/classdb/Container"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/FoldableContainer"
	"graphics.gd/classdb/GridContainer"
	"graphics.gd/classdb/HFlowContainer"
	"graphics.gd/classdb/ItemList"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/LinkButton"
	"graphics.gd/classdb/NinePatchRect"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/OptionButton"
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
	"graphics.gd/classdb/TextureRect"
	"graphics.gd/classdb/Tree"
	"graphics.gd/classdb/TreeItem"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Rect2"
	"graphics.gd/variant/Vector2"
)

// PropHandler applies a property value onto a live Godot node. External consumers
// can call h.WithSuppress(id, ...) inside two-way handlers to prevent signal echoes.
type PropHandler func(h *Host, id runtime.NodeID, node Node.Instance, val any)

var (
	propMu    sync.Mutex
	propTable atomic.Pointer[[]PropHandler]
)

// RegisterPropHandler registers or overrides a property handler for prop so external
// open-source packages can bind custom scalar or structured properties without modifying gx/godot.
func RegisterPropHandler(prop runtime.PropID, fn PropHandler) {
	if prop == 0 || fn == nil {
		return
	}
	propMu.Lock()
	defer propMu.Unlock()

	var cur []PropHandler
	if p := propTable.Load(); p != nil {
		cur = *p
	}
	need := int(prop) + 1
	if need < len(cur) {
		need = len(cur)
	}
	next := make([]PropHandler, need)
	copy(next, cur)
	next[prop] = fn
	propTable.Store(&next)
}

func lookupPropHandler(prop runtime.PropID) PropHandler {
	p := propTable.Load()
	if p == nil {
		return nil
	}
	tbl := *p
	if int(prop) >= len(tbl) {
		return nil
	}
	return tbl[prop]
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

func (h *Host) SetClasses(id runtime.NodeID, base runtime.BaseThemeKind, classes []*style.Class) {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil || h.themeCache == nil {
		return
	}
	varName, baseVis := h.themeCache.ResolveVariation(base, classes)
	s.classVariation = varName
	s.syncThemeVariation()
	if (baseVis.Mask & style.VisHasGap) != 0 {
		applySeparationOverride(s.node, s.ctrl, baseVis.Gap)
	}
}

func (h *Host) SetTestID(id runtime.NodeID, testID string) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if s.testID != "" && h.byTestID[s.testID] == id {
		delete(h.byTestID, s.testID)
	}
	s.testID = testID
	if testID != "" {
		h.byTestID[testID] = id
		if s.node != Node.Nil {
			s.node.SetName(testID)
		}
	}
}

func (h *Host) SetLayout(id runtime.NodeID, spec style.LayoutSpec) {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil {
		return
	}
	c := s.ctrl
	m := spec.Mask
	if (m & style.LayoutHasMinSize) != 0 {
		cur := c.CustomMinimumSize()
		if (m & style.LayoutHasMinWidth) != 0 {
			cur.X = Float.X(spec.MinSize.X)
		}
		if (m & style.LayoutHasMinHeight) != 0 {
			cur.Y = Float.X(spec.MinSize.Y)
		}
		c.SetCustomMinimumSize(cur)
	}
	if (m & style.LayoutHasSizeFlagsH) != 0 {
		if (spec.SizeFlagsH & style.SizeExpand) != 0 {
			s.expandAxes |= slotExpandH
		} else {
			s.expandAxes &^= slotExpandH
		}
		c.SetSizeFlagsHorizontal(Control.SizeFlags(spec.SizeFlagsH))
	}
	if (m & style.LayoutHasSizeFlagsV) != 0 {
		if (spec.SizeFlagsV & style.SizeExpand) != 0 {
			s.expandAxes |= slotExpandV
		} else {
			s.expandAxes &^= slotExpandV
		}
		c.SetSizeFlagsVertical(Control.SizeFlags(spec.SizeFlagsV))
	}
	if (m & style.LayoutHasStretchRatio) != 0 {
		c.SetSizeFlagsStretchRatio(Float.X(spec.StretchRatio))
	}
	if (m&style.LayoutHasPreset) != 0 && spec.Preset != style.PresetNone {
		s.hasExplicitAnchors = true
		applyGDPreset(c, spec.Preset)
	}
	if (m & style.LayoutHasAnchors) != 0 {
		s.hasExplicitAnchors = true
		c.SetAnchor(Rect2.SideLeft, Float.X(spec.Anchors.Left))
		c.SetAnchor(Rect2.SideTop, Float.X(spec.Anchors.Top))
		c.SetAnchor(Rect2.SideRight, Float.X(spec.Anchors.Right))
		c.SetAnchor(Rect2.SideBottom, Float.X(spec.Anchors.Bottom))
	}
	if (m & style.LayoutHasOffsets) != 0 {
		s.hasExplicitAnchors = true
		c.SetOffsetLeft(Float.X(spec.Offsets.Left))
		c.SetOffsetTop(Float.X(spec.Offsets.Top))
		c.SetOffsetRight(Float.X(spec.Offsets.Right))
		c.SetOffsetBottom(Float.X(spec.Offsets.Bottom))
	}
	if (m & style.LayoutHasZIndex) != 0 {
		z := int(spec.ZIndex)
		if z < -4096 {
			z = -4096
		} else if z > 4096 {
			z = 4096
		}
		ci := c.AsCanvasItem()
		ci.SetZAsRelative(false)
		ci.SetZIndex(z)
	}
	if (m & style.LayoutHasClip) != 0 {
		c.SetClipContents(spec.ClipContents)
	}
	if (m & style.LayoutHasRotation) != 0 {
		c.SetRotation(Float.X(spec.RotationRad))
	}
	if (m & style.LayoutHasScale) != 0 {
		c.SetScale(Vector2.XY{X: Float.X(spec.Scale.X), Y: Float.X(spec.Scale.Y)})
	}
	if (m & style.LayoutHasPivot) != 0 {
		s.hasExplicitPivot = true
		c.SetPivotOffset(Vector2.XY{X: Float.X(spec.Pivot.X), Y: Float.X(spec.Pivot.Y)})
	}
	if (m & style.LayoutHasMouseFilter) != 0 {
		if spec.MouseFilter >= style.MouseAuto {
			s.hasExplicitMouseFilter = false
		} else {
			s.hasExplicitMouseFilter = true
			s.explicitMouseFilter = Control.MouseFilter(spec.MouseFilter)
		}
	}
	if (m & style.LayoutHasFocusMode) != 0 {
		s.hasExplicitFocusMode = true
		s.explicitFocusMode = spec.FocusMode
		c.SetFocusMode(Control.FocusMode(spec.FocusMode))
		s.hasClickFocus = spec.FocusMode == style.FocusClick || spec.FocusMode == style.FocusAll
	}
	if (m & (style.LayoutHasMouseFilter | style.LayoutHasFocusMode)) != 0 {
		s.syncMouseFilter()
	}
	h.syncNonContainerExpand(s)
}

// syncNonContainerExpand translates SizeExpand flags on direct children of plain
// non-Container Controls (such as GXContent, GXModals, GXToasts, or artist root stages)
// into matching 0..1 anchors with zeroed offsets so `expand="both"` / `.ExpandBoth()`
// fills its parent Control identically whether mounted inside a Container or at a layer root,
// without corrupting offsets when mounted detached prior to SceneTree attachment.
func (h *Host) syncNonContainerExpand(s *nodeSlot) {
	if s == nil || s.ctrl == Control.Nil || s.titleBar || s.hasExplicitAnchors || s.expandAxes == 0 {
		return
	}
	parent := s.ctrl.AsNode().GetParent()
	if parent == Node.Nil {
		return
	}
	if _, isContainer := Object.As[Container.Instance](parent); isContainer {
		return
	}
	c := s.ctrl
	expH := (s.expandAxes & slotExpandH) != 0
	expV := (s.expandAxes & slotExpandV) != 0
	c.SetAnchor(Rect2.SideLeft, 0)
	c.SetAnchor(Rect2.SideTop, 0)
	if expH {
		c.SetAnchor(Rect2.SideRight, 1)
		c.SetOffsetLeft(0)
		c.SetOffsetRight(0)
		c.SetGrowHorizontal(Control.GrowDirectionBoth)
	} else {
		c.SetAnchor(Rect2.SideRight, 0)
	}
	if expV {
		c.SetAnchor(Rect2.SideBottom, 1)
		c.SetOffsetTop(0)
		c.SetOffsetBottom(0)
		c.SetGrowVertical(Control.GrowDirectionBoth)
	} else {
		c.SetAnchor(Rect2.SideBottom, 0)
	}
}

func applyGDPreset(c Control.Instance, p style.AnchorPreset) {
	if p == style.PresetFullRect {
		c.SetAnchor(Rect2.SideLeft, 0)
		c.SetAnchor(Rect2.SideTop, 0)
		c.SetAnchor(Rect2.SideRight, 1)
		c.SetAnchor(Rect2.SideBottom, 1)
		c.SetOffsetLeft(0)
		c.SetOffsetTop(0)
		c.SetOffsetRight(0)
		c.SetOffsetBottom(0)
		c.SetGrowHorizontal(Control.GrowDirectionBoth)
		c.SetGrowVertical(Control.GrowDirectionBoth)
		return
	}
	c.SetAnchorsAndOffsetsPreset(toGDPreset(p))
	switch p {
	case style.PresetTopRight, style.PresetCenterRight, style.PresetBottomRight, style.PresetRightWide:
		c.SetGrowHorizontal(Control.GrowDirectionBegin)
	case style.PresetCenter, style.PresetCenterTop, style.PresetCenterBottom, style.PresetTopWide, style.PresetBottomWide, style.PresetHCenterWide:
		c.SetGrowHorizontal(Control.GrowDirectionBoth)
	default:
		c.SetGrowHorizontal(Control.GrowDirectionEnd)
	}
	switch p {
	case style.PresetBottomLeft, style.PresetCenterBottom, style.PresetBottomRight, style.PresetBottomWide:
		c.SetGrowVertical(Control.GrowDirectionBegin)
	case style.PresetCenter, style.PresetCenterLeft, style.PresetCenterRight, style.PresetLeftWide, style.PresetRightWide, style.PresetVCenterWide:
		c.SetGrowVertical(Control.GrowDirectionBoth)
	default:
		c.SetGrowVertical(Control.GrowDirectionEnd)
	}
}

func toGDPreset(p style.AnchorPreset) Control.LayoutPreset {
	switch p {
	case style.PresetTopLeft:
		return Control.PresetTopLeft
	case style.PresetTopRight:
		return Control.PresetTopRight
	case style.PresetBottomLeft:
		return Control.PresetBottomLeft
	case style.PresetBottomRight:
		return Control.PresetBottomRight
	case style.PresetCenterLeft:
		return Control.PresetCenterLeft
	case style.PresetCenterTop:
		return Control.PresetCenterTop
	case style.PresetCenterRight:
		return Control.PresetCenterRight
	case style.PresetCenterBottom:
		return Control.PresetCenterBottom
	case style.PresetCenter:
		return Control.PresetCenter
	case style.PresetLeftWide:
		return Control.PresetLeftWide
	case style.PresetTopWide:
		return Control.PresetTopWide
	case style.PresetRightWide:
		return Control.PresetRightWide
	case style.PresetBottomWide:
		return Control.PresetBottomWide
	case style.PresetVCenterWide:
		return Control.PresetVcenterWide
	case style.PresetHCenterWide:
		return Control.PresetHcenterWide
	case style.PresetFullRect:
		return Control.PresetFullRect
	default:
		return Control.PresetTopLeft
	}
}

func toGDAriaLive(v string) AccessibilityServer.AccessibilityLiveMode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "polite":
		return AccessibilityServer.LivePolite
	case "assertive":
		return AccessibilityServer.LiveAssertive
	default:
		return AccessibilityServer.LiveOff
	}
}

// --- Typed Scalar & Structured Property Applicators ---

func (h *Host) SetBool(id runtime.NodeID, prop runtime.PropID, v bool) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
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
		s.disabled = v
		if bb, ok := Object.As[BaseButton.Instance](node); ok {
			bb.SetDisabled(v)
		}
		h.syncFocusBehavior(s)
	case schema.PropAutoFocus.ID:
		s.autoFocus = v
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
	case schema.PropDrawCenter.ID:
		if np, ok := Object.As[NinePatchRect.Instance](node); ok {
			np.SetDrawCenter(v)
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetInt(id runtime.NodeID, prop runtime.PropID, v int) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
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
	case schema.PropAxisStretchH.ID:
		if np, ok := Object.As[NinePatchRect.Instance](node); ok {
			np.SetAxisStretchHorizontal(NinePatchRect.AxisStretchMode(v))
		}
	case schema.PropAxisStretchV.ID:
		if np, ok := Object.As[NinePatchRect.Instance](node); ok {
			np.SetAxisStretchVertical(NinePatchRect.AxisStretchMode(v))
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

func (h *Host) SetFloat(id runtime.NodeID, prop runtime.PropID, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
		return
	}
	if prop == schema.PropRatio.ID {
		if ar, ok := Object.As[AspectRatioContainer.Instance](s.node); ok && v > 0 {
			ar.SetRatio(Float.X(v))
		}
		return
	}
	if prop == schema.PropRotation.ID {
		if s.ctrl != Control.Nil {
			s.ctrl.SetRotation(Float.X(v))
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
			return
		case schema.PropMaxValue.ID:
			box.withSuppress(func() {
				rg.SetMaxValue(Float.X(v))
				_ = rg.Value()
			})
			return
		case schema.PropStep.ID:
			box.withSuppress(func() {
				rg.SetStep(Float.X(v))
				_ = rg.Value()
			})
			return
		case schema.PropValue.ID:
			box.withSuppress(func() {
				rg.SetValueNoSignal(Float.X(v))
				_ = rg.Value()
			})
			return
		}
	}
	if s.custom.SetCustom != nil {
		s.custom.SetCustom(prop, v)
	}
}

func (h *Host) SetString(id runtime.NodeID, prop runtime.PropID, v string) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
		return
	}
	node, ctrl, box := s.node, s.ctrl, s.box
	switch prop {
	case schema.PropCustomName.ID:
		if node != Node.Nil && v != "" {
			node.SetName(v)
		}
	case schema.PropThemeVariation.ID:
		s.explicitVariation = v
		s.syncThemeVariation()
	case schema.PropTooltip.ID:
		if ctrl != Control.Nil {
			ctrl.SetTooltipText(v)
			wantTip := v != ""
			if s.hasTooltip != wantTip {
				s.hasTooltip = wantTip
				s.syncMouseFilter()
			}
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
			// Equal-string guard preserves LineEdit CaretColumn & active text selection.
			if le.Text() != v {
				box.withSuppress(func() {
					le.SetText(v)
					_ = le.Text()
				})
			}
		} else if te, ok := Object.As[TextEdit.Instance](node); ok {
			// Equal-string guard preserves TextEdit multi-line CaretLine & CaretColumn.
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
		if np, ok := Object.As[NinePatchRect.Instance](node); ok {
			tex, border, hasBorder, found := resolveNineSliceAsset(h.textures, v)
			np.SetTexture(tex)
			if found && hasBorder && !s.hasExplicitPatch {
				np.SetPatchMarginLeft(border.Left)
				np.SetPatchMarginTop(border.Top)
				np.SetPatchMarginRight(border.Right)
				np.SetPatchMarginBottom(border.Bottom)
			}
			return
		}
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
	case schema.PropAriaLabel.ID:
		if ctrl != Control.Nil {
			ctrl.SetAccessibilityName(v)
		}
	case schema.PropAriaDescription.ID:
		if ctrl != Control.Nil {
			ctrl.SetAccessibilityDescription(v)
		}
	case schema.PropAriaLive.ID:
		if ctrl != Control.Nil {
			ctrl.SetAccessibilityLive(toGDAriaLive(v))
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetColor(id runtime.NodeID, prop runtime.PropID, v style.RGBA) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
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

func (h *Host) SetVec2(id runtime.NodeID, prop runtime.PropID, v style.Vec2) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
		return
	}
	vec := Vector2.XY{X: Float.X(v.X), Y: Float.X(v.Y)}
	switch prop {
	case schema.PropPos.ID:
		s.hasExplicitPos = true
		s.explicitPos = v
		if s.ctrl != Control.Nil {
			s.ctrl.SetPosition(vec)
		}
	case schema.PropSize.ID:
		if s.ctrl != Control.Nil {
			s.ctrl.SetSize(vec)
		}
	case schema.PropScale.ID:
		if s.ctrl != Control.Nil {
			s.ctrl.SetScale(vec)
		}
	case schema.PropPivot.ID:
		s.hasExplicitPivot = true
		if s.ctrl != Control.Nil {
			s.ctrl.SetPivotOffset(vec)
		}
	default:
		if s.custom.SetCustom != nil {
			s.custom.SetCustom(prop, v)
		}
	}
}

func (h *Host) SetInsets(id runtime.NodeID, prop runtime.PropID, v style.Insets) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, v)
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
		s.hasExplicitPatch = true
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

func (h *Host) SetCustomProp(id runtime.NodeID, prop runtime.PropID, val any) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if fn := lookupPropHandler(prop); fn != nil {
		fn(h, id, s.node, val)
		return
	}
	if s.custom.SetCustom != nil {
		s.custom.SetCustom(prop, val)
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

func init() {
	RegisterPropHandler(schema.PropRichDoc.ID, func(h *Host, _ runtime.NodeID, node Node.Instance, val any) {
		if doc, ok := val.(richtext.Doc); ok {
			if rtl, ok := Object.As[RichTextLabel.Instance](node); ok {
				RenderRichText(rtl, doc, h.textures)
			}
		}
	})
	RegisterPropHandler(schema.PropRegionRect.ID, func(_ *Host, _ runtime.NodeID, node Node.Instance, val any) {
		if r, ok := val.(style.Rect); ok {
			if np, ok := Object.As[NinePatchRect.Instance](node); ok {
				np.SetRegionRect(Rect2.PositionSize{
					Position: Vector2.XY{X: Float.X(r.Pos.X), Y: Float.X(r.Pos.Y)},
					Size:     Vector2.XY{X: Float.X(r.Size.X), Y: Float.X(r.Size.Y)},
				})
			}
		}
	})
	RegisterPropHandler(schema.PropTabs.ID, func(h *Host, id runtime.NodeID, node Node.Instance, val any) {
		if titles, ok := val.([]string); ok {
			if tb, ok := Object.As[TabBar.Instance](node); ok {
				h.WithSuppress(id, func() {
					tb.ClearTabs()
					for _, t := range titles {
						tb.MoreArgs().AddTab(t, Texture2D.Nil)
					}
					_ = tb.TabCount()
				})
			}
		}
	})
	RegisterPropHandler(schema.PropOptions.ID, func(h *Host, id runtime.NodeID, node Node.Instance, val any) {
		if opts, ok := val.([]string); ok {
			if ob, ok := Object.As[OptionButton.Instance](node); ok {
				h.WithSuppress(id, func() {
					ob.Clear()
					for _, lbl := range opts {
						ob.AddItem(lbl)
					}
					_ = ob.Selected()
				})
			}
		}
	})
	RegisterPropHandler(schema.PropItems.ID, func(h *Host, id runtime.NodeID, node Node.Instance, val any) {
		if items, ok := val.([]schema.ListItem); ok {
			if il, ok := Object.As[ItemList.Instance](node); ok {
				h.WithSuppress(id, func() {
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
	})
	RegisterPropHandler(schema.PropTreeSpec.ID, func(h *Host, id runtime.NodeID, node Node.Instance, val any) {
		if spec, ok := val.(schema.TreeSpec); ok {
			if tree, ok := Object.As[Tree.Instance](node); ok {
				s := h.resolveSlot(id)
				if s == nil {
					return
				}
				if s.tree == nil {
					s.tree = &treeState{}
				}
				h.applyNativeTreeSpec(tree, s.tree, s.box, spec)
			}
		}
	})
}
