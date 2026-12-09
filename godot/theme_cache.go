// Package godot implements the Godot 4.7 + graphics.gd host backend for gx,
// including generational slot pooling, stack-keyed Theme variation caching with
// live token hot-swap, IME-safe two-way bindings, native C++ Tween transitions,
// zero-flicker overlay placement, and the 4-stage UIRoot input coordinator.
package godot

import (
	"fmt"

	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/StyleBoxFlat"
	"graphics.gd/classdb/StyleBoxLine"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
)

// variationKey uniquely identifies an ordered cascade of style.Class IDs applied
// atop a BaseThemeKind. Up to 4 classes (covering >99% of UI widgets) hash in 0
// heap allocations directly on the stack.
type variationKey struct {
	baseKind  rt.BaseThemeKind
	count     uint8
	ids       [4]uint32
	extraHash uint64
}

func makeVariationKey(base rt.BaseThemeKind, classes []*style.Class) variationKey {
	var k variationKey
	k.baseKind = base
	var n int
	var h uint64 = 14695981039346656037
	for _, c := range classes {
		if c == nil {
			continue
		}
		id := c.ID()
		if n < 4 {
			k.ids[n] = id
		} else {
			h ^= uint64(id)
			h *= 1099511628211
		}
		n++
	}
	if n > 255 {
		n = 255
	}
	k.count = uint8(n)
	if n > 4 {
		k.extraHash = h
	}
	return k
}

type cachedVariation struct {
	name     string
	baseType string
	baseKind rt.BaseThemeKind
	states   [style.PseudoStateCount]style.VisualStyle
	boxes    [style.PseudoStateCount]StyleBoxFlat.Instance
}

// ThemeCache compiles cascading style.Class slices into native Godot Theme
// TypeVariations on top of a shared Theme.Instance (or artist-authored .tres
// base Theme), supporting O(K) zero-re-render token hot-swapping.
type ThemeCache struct {
	theme      Theme.Instance
	tokens     style.Tokens
	entries    map[variationKey]*cachedVariation
	list       []*cachedVariation
	nextSerial int

	// Base control StyleBoxes mutated in place on SetTokens.
	basePanelSB  StyleBoxFlat.Instance
	baseCardSB   StyleBoxFlat.Instance
	baseHeaderSB StyleBoxFlat.Instance
	baseHoverSB  StyleBoxFlat.Instance
	baseActiveSB StyleBoxFlat.Instance
	baseInputSB  StyleBoxFlat.Instance
	baseFocusSB  StyleBoxFlat.Instance
	baseHLineSB  StyleBoxLine.Instance
	baseVLineSB  StyleBoxLine.Instance
}

// NewThemeCache wraps an optional artist-supplied base Theme (or allocates a fresh
// Theme.New() when base == Theme.Nil) and seeds default native control styles from tokens.
func NewThemeCache(base Theme.Instance, tokens style.Tokens) *ThemeCache {
	if base == Theme.Nil {
		base = Theme.New()
	}
	if tokens.Name == "" {
		tokens = style.DarkTokens()
	}
	tc := &ThemeCache{
		theme:        base,
		tokens:       tokens,
		entries:      make(map[variationKey]*cachedVariation, 64),
		basePanelSB:  StyleBoxFlat.New(),
		baseCardSB:   StyleBoxFlat.New(),
		baseHeaderSB: StyleBoxFlat.New(),
		baseHoverSB:  StyleBoxFlat.New(),
		baseActiveSB: StyleBoxFlat.New(),
		baseInputSB:  StyleBoxFlat.New(),
		baseFocusSB:  StyleBoxFlat.New(),
		baseHLineSB:  StyleBoxLine.New(),
		baseVLineSB:  StyleBoxLine.New(),
	}
	tc.installBaseTheme()
	tc.syncBaseTokens()
	return tc
}

// Theme returns the underlying Godot Theme.Instance attached to the UI root.
func (tc *ThemeCache) Theme() Theme.Instance {
	if tc == nil {
		return Theme.Nil
	}
	return tc.theme
}

// Tokens returns the currently active semantic design tokens.
func (tc *ThemeCache) Tokens() style.Tokens { return tc.tokens }

// VariationCount returns the number of distinct compiled Theme TypeVariations.
func (tc *ThemeCache) VariationCount() int { return len(tc.list) }

// SetTokens hot-swaps every semantic token color across both base native controls
// and all cached TypeVariations in O(K) in-place StyleBoxFlat mutations (zero
// component tree traversal or Watch re-execution required).
func (tc *ThemeCache) SetTokens(tokens style.Tokens) {
	if tc == nil || tc.theme == Theme.Nil {
		return
	}
	tc.tokens = tokens
	tc.syncBaseTokens()
	for _, cv := range tc.list {
		tc.applyVariationTokens(cv)
	}
}

// ResolveVariation returns the cached Godot Theme TypeVariation name for (baseKind, classes),
// compiling and registering a new TypeVariation on first sight. Returns "" when classes is empty.
func (tc *ThemeCache) ResolveVariation(baseKind rt.BaseThemeKind, classes []*style.Class) (string, style.VisualStyle) {
	if tc == nil || tc.theme == Theme.Nil || len(classes) == 0 {
		return "", style.VisualStyle{}
	}
	key := makeVariationKey(baseKind, classes)
	if key.count == 0 {
		return "", style.VisualStyle{}
	}
	if hit, ok := tc.entries[key]; ok {
		return hit.name, hit.states[style.StateBase]
	}

	_, states := style.MergeClasses(classes...)
	tc.nextSerial++
	baseType := godotBaseTypeName(baseKind)
	varName := fmt.Sprintf("GX_%s_%d", baseType, tc.nextSerial)

	cv := &cachedVariation{
		name:     varName,
		baseType: baseType,
		baseKind: baseKind,
		states:   states,
	}
	tc.theme.SetTypeVariation(varName, baseType)
	tc.allocateVariationBoxes(cv)
	tc.applyVariationTokens(cv)

	tc.entries[key] = cv
	tc.list = append(tc.list, cv)
	return cv.name, cv.states[style.StateBase]
}

func godotBaseTypeName(kind rt.BaseThemeKind) string {
	switch kind {
	case rt.BasePanel:
		return "PanelContainer"
	case rt.BaseButton:
		return "Button"
	case rt.BaseCheckBox:
		return "CheckBox"
	case rt.BaseCheckButton:
		return "CheckButton"
	case rt.BaseLineEdit:
		return "LineEdit"
	case rt.BaseTextEdit:
		return "TextEdit"
	case rt.BaseLabel:
		return "Label"
	case rt.BaseRichText:
		return "RichTextLabel"
	case rt.BaseProgressBar:
		return "ProgressBar"
	case rt.BaseSlider:
		return "HSlider"
	case rt.BaseSpinBox:
		return "SpinBox"
	case rt.BaseTabBar:
		return "TabBar"
	case rt.BaseTabContainer:
		return "TabContainer"
	case rt.BaseOptionButton:
		return "OptionButton"
	case rt.BaseTree:
		return "Tree"
	case rt.BaseItemList:
		return "ItemList"
	case rt.BaseFoldable:
		return "FoldableContainer"
	case rt.BaseSplit:
		return "HSplitContainer"
	case rt.BaseScroll:
		return "ScrollContainer"
	case rt.BaseSeparator:
		return "HSeparator"
	default:
		return "Control"
	}
}

func toGDColor(c style.RGBA) Color.RGBA {
	return Color.RGBA{
		R: Float.X(c.R) / 255.0,
		G: Float.X(c.G) / 255.0,
		B: Float.X(c.B) / 255.0,
		A: Float.X(c.A) / 255.0,
	}
}

const surfaceBoxMask = style.VisHasBg | style.VisHasBorderWidth | style.VisHasBorderColor |
	style.VisHasRadius | style.VisHasPadding | style.VisHasShadow

func (tc *ThemeCache) allocateVariationBoxes(cv *cachedVariation) {
	base := cv.states[style.StateBase]
	hasBaseSurface := (base.Mask & surfaceBoxMask) != 0

	switch cv.baseKind {
	case rt.BasePanel:
		if hasBaseSurface {
			cv.boxes[style.StateBase] = StyleBoxFlat.New()
			tc.theme.SetStylebox("panel", cv.name, cv.boxes[style.StateBase].AsStyleBox())
		}
	case rt.BaseButton, rt.BaseCheckBox, rt.BaseCheckButton, rt.BaseOptionButton:
		if hasBaseSurface {
			for _, st := range []struct {
				ps   style.PseudoState
				slot string
			}{
				{style.StateBase, "normal"},
				{style.StateHover, "hover"},
				{style.StatePressed, "pressed"},
				{style.StateFocused, "focus"},
				{style.StateDisabled, "disabled"},
			} {
				if st.ps == style.StateBase || (cv.states[st.ps].Mask&surfaceBoxMask) != 0 || hasBaseSurface {
					sb := StyleBoxFlat.New()
					cv.boxes[st.ps] = sb
					tc.theme.SetStylebox(st.slot, cv.name, sb.AsStyleBox())
				}
			}
		}
	case rt.BaseLineEdit, rt.BaseTextEdit:
		if hasBaseSurface {
			normalSB := StyleBoxFlat.New()
			focusSB := StyleBoxFlat.New()
			readOnlySB := StyleBoxFlat.New()
			cv.boxes[style.StateBase] = normalSB
			cv.boxes[style.StateFocused] = focusSB
			cv.boxes[style.StateDisabled] = readOnlySB
			tc.theme.SetStylebox("normal", cv.name, normalSB.AsStyleBox())
			tc.theme.SetStylebox("focus", cv.name, focusSB.AsStyleBox())
			tc.theme.SetStylebox("read_only", cv.name, readOnlySB.AsStyleBox())
		}
	case rt.BaseProgressBar:
		if hasBaseSurface {
			bgSB := StyleBoxFlat.New()
			cv.boxes[style.StateBase] = bgSB
			tc.theme.SetStylebox("background", cv.name, bgSB.AsStyleBox())
		}
	}
}

func (tc *ThemeCache) populateStyleBox(sb StyleBoxFlat.Instance, vs style.VisualStyle) {
	if sb == StyleBoxFlat.Nil {
		return
	}
	tok := tc.tokens
	if (vs.Mask & style.VisHasBg) != 0 {
		sb.SetBgColor(toGDColor(vs.Bg.Resolve(tok)))
	} else {
		sb.SetBgColor(Color.RGBA{R: 0, G: 0, B: 0, A: 0})
	}

	sb.SetBorderWidthLeft(vs.BorderWidth.Left)
	sb.SetBorderWidthTop(vs.BorderWidth.Top)
	sb.SetBorderWidthRight(vs.BorderWidth.Right)
	sb.SetBorderWidthBottom(vs.BorderWidth.Bottom)
	if (vs.Mask & style.VisHasBorderColor) != 0 {
		sb.SetBorderColor(toGDColor(vs.BorderColor.Resolve(tok)))
	}

	sb.SetCornerRadiusTopLeft(vs.Radius.TopLeft)
	sb.SetCornerRadiusTopRight(vs.Radius.TopRight)
	sb.SetCornerRadiusBottomRight(vs.Radius.BottomRight)
	sb.SetCornerRadiusBottomLeft(vs.Radius.BottomLeft)

	if (vs.Mask & style.VisHasPadding) != 0 {
		asSB := sb.AsStyleBox()
		asSB.SetContentMarginLeft(Float.X(vs.Padding.Left))
		asSB.SetContentMarginTop(Float.X(vs.Padding.Top))
		asSB.SetContentMarginRight(Float.X(vs.Padding.Right))
		asSB.SetContentMarginBottom(Float.X(vs.Padding.Bottom))
	}
	if (vs.Mask & style.VisHasShadow) != 0 {
		sb.SetShadowColor(toGDColor(vs.ShadowColor.Resolve(tok)))
		sb.SetShadowSize(vs.ShadowSize)
	}
}

func (tc *ThemeCache) applyVariationTokens(cv *cachedVariation) {
	tok := tc.tokens
	base := cv.states[style.StateBase]

	for ps := style.PseudoState(0); ps < style.PseudoStateCount; ps++ {
		if cv.boxes[ps] != StyleBoxFlat.Nil {
			effective := base
			if ps != style.StateBase {
				effective = base.Merge(cv.states[ps])
			}
			tc.populateStyleBox(cv.boxes[ps], effective)
		}
	}

	// Typography & state font colors
	if (base.Mask&style.VisHasFontSize) != 0 && base.FontSize > 0 {
		if cv.baseKind == rt.BaseRichText {
			tc.theme.SetFontSize("normal_font_size", cv.name, base.FontSize)
			tc.theme.SetFontSize("bold_font_size", cv.name, base.FontSize)
		} else {
			tc.theme.SetFontSize("font_size", cv.name, base.FontSize)
		}
	}
	if (base.Mask & style.VisHasFontColor) != 0 {
		fc := toGDColor(base.FontColor.Resolve(tok))
		if cv.baseKind == rt.BaseRichText {
			tc.theme.SetColor("default_color", cv.name, fc)
		} else {
			tc.theme.SetColor("font_color", cv.name, fc)
			tc.theme.SetColor("font_focus_color", cv.name, fc)
		}
	}
	if hover := base.Merge(cv.states[style.StateHover]); (hover.Mask & style.VisHasFontColor) != 0 {
		tc.theme.SetColor("font_hover_color", cv.name, toGDColor(hover.FontColor.Resolve(tok)))
		tc.theme.SetColor("font_hover_pressed_color", cv.name, toGDColor(hover.FontColor.Resolve(tok)))
	}
	if pressed := base.Merge(cv.states[style.StatePressed]); (pressed.Mask & style.VisHasFontColor) != 0 {
		tc.theme.SetColor("font_pressed_color", cv.name, toGDColor(pressed.FontColor.Resolve(tok)))
	}
	if dis := base.Merge(cv.states[style.StateDisabled]); (dis.Mask & style.VisHasFontColor) != 0 {
		tc.theme.SetColor("font_disabled_color", cv.name, toGDColor(dis.FontColor.Resolve(tok)))
	}
}

func configureFlatBox(sb StyleBoxFlat.Instance, bg, border Color.RGBA, borderW, radius int, padX, padY float32) {
	sb.SetBgColor(bg)
	sb.SetBorderColor(border)
	sb.SetBorderWidthAll(borderW)
	sb.SetCornerRadiusAll(radius)
	asSB := sb.AsStyleBox()
	asSB.SetContentMarginLeft(Float.X(padX))
	asSB.SetContentMarginRight(Float.X(padX))
	asSB.SetContentMarginTop(Float.X(padY))
	asSB.SetContentMarginBottom(Float.X(padY))
}

func (tc *ThemeCache) installBaseTheme() {
	th := tc.theme
	tc.baseHLineSB.SetThickness(1)
	tc.baseHLineSB.SetVertical(false)
	tc.baseVLineSB.SetThickness(1)
	tc.baseVLineSB.SetVertical(true)

	th.SetStylebox("panel", "PanelContainer", tc.baseCardSB.AsStyleBox())
	th.SetStylebox("normal", "Button", tc.baseHeaderSB.AsStyleBox())
	th.SetStylebox("hover", "Button", tc.baseHoverSB.AsStyleBox())
	th.SetStylebox("pressed", "Button", tc.baseActiveSB.AsStyleBox())
	th.SetStylebox("focus", "Button", tc.baseFocusSB.AsStyleBox())

	th.SetStylebox("normal", "LineEdit", tc.baseInputSB.AsStyleBox())
	th.SetStylebox("focus", "LineEdit", tc.baseFocusSB.AsStyleBox())
	th.SetStylebox("normal", "TextEdit", tc.baseInputSB.AsStyleBox())
	th.SetStylebox("focus", "TextEdit", tc.baseFocusSB.AsStyleBox())

	th.SetStylebox("background", "ProgressBar", tc.baseInputSB.AsStyleBox())
	th.SetStylebox("fill", "ProgressBar", tc.baseActiveSB.AsStyleBox())

	th.SetStylebox("panel", "Tree", tc.basePanelSB.AsStyleBox())
	th.SetStylebox("selected", "Tree", tc.baseActiveSB.AsStyleBox())
	th.SetStylebox("selected_focus", "Tree", tc.baseActiveSB.AsStyleBox())

	th.SetStylebox("panel", "ItemList", tc.basePanelSB.AsStyleBox())
	th.SetStylebox("selected", "ItemList", tc.baseActiveSB.AsStyleBox())
	th.SetStylebox("selected_focus", "ItemList", tc.baseActiveSB.AsStyleBox())

	th.SetStylebox("tab_unselected", "TabBar", tc.baseHeaderSB.AsStyleBox())
	th.SetStylebox("tab_hovered", "TabBar", tc.baseHoverSB.AsStyleBox())
	th.SetStylebox("tab_selected", "TabBar", tc.baseActiveSB.AsStyleBox())

	th.SetStylebox("title_panel", "FoldableContainer", tc.baseHeaderSB.AsStyleBox())
	th.SetStylebox("title_hover_panel", "FoldableContainer", tc.baseHoverSB.AsStyleBox())
	th.SetStylebox("title_collapsed_panel", "FoldableContainer", tc.baseHeaderSB.AsStyleBox())
	th.SetStylebox("panel", "FoldableContainer", tc.baseCardSB.AsStyleBox())

	th.SetStylebox("separator", "HSeparator", tc.baseHLineSB.AsStyleBox())
	th.SetStylebox("separator", "VSeparator", tc.baseVLineSB.AsStyleBox())
	th.SetConstant("separation", "HSplitContainer", 6)
	th.SetConstant("separation", "VSplitContainer", 6)
}

func (tc *ThemeCache) syncBaseTokens() {
	tok := tc.tokens
	th := tc.theme

	canvas := toGDColor(tok.SurfaceCanvas)
	card := toGDColor(tok.SurfaceCard)
	elevated := toGDColor(tok.SurfaceElevated)
	input := toGDColor(tok.SurfaceInput)
	hover := toGDColor(tok.SurfaceHover)
	accent := toGDColor(tok.AccentPrimary)
	borderSub := toGDColor(tok.BorderSubtle)
	borderDef := toGDColor(tok.BorderDefault)
	borderFoc := toGDColor(tok.BorderFocus)
	txtPri := toGDColor(tok.TextPrimary)
	txtSec := toGDColor(tok.TextSecondary)
	txtInv := toGDColor(tok.TextInverse)

	r := tok.RadiusMD
	if r <= 0 {
		r = 6
	}
	configureFlatBox(tc.basePanelSB, canvas, borderSub, 1, r, 10, 8)
	configureFlatBox(tc.baseCardSB, card, borderSub, 1, r, 12, 10)
	configureFlatBox(tc.baseHeaderSB, elevated, borderDef, 1, r, 12, 6)
	configureFlatBox(tc.baseHoverSB, hover, borderFoc, 1, r, 12, 6)
	configureFlatBox(tc.baseActiveSB, accent, accent, 1, r, 12, 6)
	configureFlatBox(tc.baseInputSB, input, borderDef, 1, r, 10, 6)
	configureFlatBox(tc.baseFocusSB, input, borderFoc, 1, r, 10, 6)
	tc.baseHLineSB.SetColor(borderSub)
	tc.baseVLineSB.SetColor(borderSub)

	for _, t := range []string{"Label", "Button", "CheckBox", "CheckButton", "LineEdit", "TextEdit", "Tree", "ItemList", "OptionButton", "FoldableContainer"} {
		th.SetColor("font_color", t, txtPri)
	}
	th.SetColor("default_color", "RichTextLabel", txtPri)
	th.SetColor("font_placeholder_color", "LineEdit", txtSec)
	th.SetColor("font_placeholder_color", "TextEdit", txtSec)
	th.SetColor("font_selected_color", "TabBar", txtInv)
	th.SetColor("font_unselected_color", "TabBar", txtSec)
}
