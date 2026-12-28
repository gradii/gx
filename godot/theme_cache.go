// Package godot implements the Godot 4.7 + graphics.gd host backend for gx,
// including generational slot pooling, stack-keyed Theme variation caching with
// live token hot-swap, IME-safe two-way bindings, native C++ Tween transitions,
// zero-flicker overlay placement, open extension registries, and UIRootNode input routing.
package godot

import (
	"fmt"
	"maps"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/StyleBox"
	"graphics.gd/classdb/StyleBoxFlat"
	"graphics.gd/classdb/StyleBoxLine"
	"graphics.gd/classdb/StyleBoxTexture"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
)

// variationKey uniquely identifies an ordered cascade of style.Class IDs applied
// atop a BaseThemeKind. Up to 4 classes (covering >99% of UI widgets) hash in 0
// heap allocations directly on the stack.
type variationKey struct {
	baseKind  runtime.BaseThemeKind
	count     uint8
	ids       [4]uint32
	extraHash uint64
}

func makeVariationKey(base runtime.BaseThemeKind, classes []*style.Class) variationKey {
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
	baseKind runtime.BaseThemeKind
	states   [style.PseudoStateCount]style.VisualStyle
	boxes    [style.PseudoStateCount]StyleBoxFlat.Instance
	texBoxes [style.PseudoStateCount]StyleBoxTexture.Instance
}

// ThemeCache compiles cascading style.Class slices into native Godot Theme
// TypeVariations on top of a shared Theme.Instance merged with an optional
// artist-authored base Theme, supporting O(K) zero-re-render token hot-swapping.
type ThemeCache struct {
	theme          Theme.Instance
	baseTheme      Theme.Instance
	tokens         style.Tokens
	textures       TextureResolver
	entries        map[variationKey]int
	list           []*cachedVariation
	nextSerial     int
	updateDepth    int
	updateDirty    bool
	updateBlocked  bool
	updateReplaced bool
	updateTheme    Theme.Instance
	retiredThemes  []savedThemeBlock
	roots          []Object.ID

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

// NewThemeCache creates a shared Theme.Instance seeded with token-driven control
// styles and non-destructively merged with an optional artist base Theme.
func NewThemeCache(base Theme.Instance, tokens style.Tokens) *ThemeCache {
	return NewThemeCacheWithTextures(base, tokens, nil)
}

// NewThemeCacheWithTextures creates a shared Theme.Instance configured with an optional
// TextureResolver / NineSliceTextureResolver for 9-slice StyleBoxTexture compilation.
func NewThemeCacheWithTextures(base Theme.Instance, tokens style.Tokens, textures TextureResolver) *ThemeCache {
	if tokens.Name == "" {
		tokens = style.DarkTokens()
	}
	tokens.Custom = maps.Clone(tokens.Custom)
	tc := &ThemeCache{
		theme:        Theme.New(),
		baseTheme:    base,
		tokens:       tokens,
		textures:     textures,
		entries:      make(map[variationKey]int, 64),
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
	tc.rebuildTheme()
	return tc
}

// Textures returns the TextureResolver attached to tc (may be nil).
func (tc *ThemeCache) Textures() TextureResolver {
	if tc == nil {
		return nil
	}
	return tc.textures
}

// SetTextures attaches or replaces the TextureResolver used for 9-slice StyleBoxTexture
// resolution, re-allocating variation boxes so missing-asset StyleBoxFlat fallbacks
// upgrade cleanly (and vice versa).
func (tc *ThemeCache) SetTextures(textures TextureResolver) {
	if tc == nil {
		return
	}
	tc.BeginUpdate()
	defer tc.EndUpdate()
	tc.textures = textures
	for _, cv := range tc.list {
		tc.allocateVariationBoxes(cv)
	}
	if tc.theme != Theme.Nil {
		tc.replaceTheme(Theme.New())
		tc.rebuildTheme()
	}
}

// Theme returns the underlying Godot Theme.Instance attached to the UI root.
func (tc *ThemeCache) Theme() Theme.Instance {
	if tc == nil {
		return Theme.Nil
	}
	return tc.theme
}

// BaseTheme returns the artist-supplied base Theme merged into Theme(), or Theme.Nil.
func (tc *ThemeCache) BaseTheme() Theme.Instance {
	if tc == nil {
		return Theme.Nil
	}
	return tc.baseTheme
}

// SetBaseTheme replaces or attaches an artist-authored base Theme underneath all
// compiled TypeVariations and semantic token defaults without mutating base.
func (tc *ThemeCache) SetBaseTheme(base Theme.Instance) {
	if tc == nil || tc.theme == Theme.Nil {
		return
	}
	tc.BeginUpdate()
	defer tc.EndUpdate()
	tc.baseTheme = base
	tc.replaceTheme(Theme.New())
	tc.rebuildTheme()
}

func (tc *ThemeCache) rebuildTheme() {
	tc.BeginUpdate()
	defer tc.EndUpdate()
	tc.updateDirty = true
	tc.theme.Clear()
	tc.installBaseTheme()
	tc.syncBaseTokens()
	if tc.baseTheme != Theme.Nil {
		if tc.baseTheme.HasDefaultBaseScale() {
			tc.theme.SetDefaultBaseScale(tc.baseTheme.DefaultBaseScale())
		}
		if tc.baseTheme.HasDefaultFont() {
			tc.theme.SetDefaultFont(tc.baseTheme.DefaultFont())
		}
		if tc.baseTheme.HasDefaultFontSize() {
			tc.theme.SetDefaultFontSize(tc.baseTheme.DefaultFontSize())
		}
		tc.theme.MergeWith(tc.baseTheme)
	}
	for _, cv := range tc.list {
		tc.theme.SetTypeVariation(cv.name, cv.baseType)
		tc.bindVariationBoxes(cv)
		tc.applyVariationTokens(cv)
	}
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
	if tc.tokens.Equal(tokens) {
		return
	}
	tc.BeginUpdate()
	defer tc.EndUpdate()
	tc.updateDirty = true
	tokens.Custom = maps.Clone(tokens.Custom)
	tc.tokens = tokens
	tc.syncBaseTokens()
	for _, cv := range tc.list {
		tc.applyVariationTokens(cv)
	}
}

// ResolveVariation returns the cached Godot Theme TypeVariation name for (baseKind, classes),
// compiling and registering a new TypeVariation on first sight. Returns "" when classes is empty.
func (tc *ThemeCache) ResolveVariation(baseKind runtime.BaseThemeKind, classes []*style.Class) (string, style.VisualStyle) {
	if tc == nil || tc.theme == Theme.Nil || len(classes) == 0 {
		return "", style.VisualStyle{}
	}
	key := makeVariationKey(baseKind, classes)
	if key.count == 0 {
		return "", style.VisualStyle{}
	}
	if idx, ok := tc.entries[key]; ok {
		hit := tc.list[idx]
		return hit.name, hit.states[style.StateBase]
	}
	tc.BeginUpdate()
	defer tc.EndUpdate()
	tc.updateDirty = true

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
	tc.bindVariationBoxes(cv)
	tc.applyVariationTokens(cv)

	tc.entries[key] = len(tc.list)
	tc.list = append(tc.list, cv)
	return cv.name, cv.states[style.StateBase]
}

func godotBaseTypeName(kind runtime.BaseThemeKind) string {
	switch kind {
	case runtime.BasePanel:
		return "PanelContainer"
	case runtime.BaseButton:
		return "Button"
	case runtime.BaseCheckBox:
		return "CheckBox"
	case runtime.BaseCheckButton:
		return "CheckButton"
	case runtime.BaseLineEdit:
		return "LineEdit"
	case runtime.BaseTextEdit:
		return "TextEdit"
	case runtime.BaseLabel:
		return "Label"
	case runtime.BaseRichText:
		return "RichTextLabel"
	case runtime.BaseProgressBar:
		return "ProgressBar"
	case runtime.BaseSlider:
		return "HSlider"
	case runtime.BaseSpinBox:
		return "SpinBox"
	case runtime.BaseTabBar:
		return "TabBar"
	case runtime.BaseTabContainer:
		return "TabContainer"
	case runtime.BaseOptionButton:
		return "OptionButton"
	case runtime.BaseTree:
		return "Tree"
	case runtime.BaseItemList:
		return "ItemList"
	case runtime.BaseFoldable:
		return "FoldableContainer"
	case runtime.BaseSplit:
		return "HSplitContainer"
	case runtime.BaseScroll:
		return "ScrollContainer"
	case runtime.BaseSeparator:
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
	style.VisHasRadius | style.VisHasPadding | style.VisHasShadow | style.VisHasTexture9Slice | style.VisHasNineSliceTint

func (tc *ThemeCache) activeStatesForBase(kind runtime.BaseThemeKind) []style.PseudoState {
	switch kind {
	case runtime.BasePanel, runtime.BaseProgressBar:
		return []style.PseudoState{style.StateBase}
	case runtime.BaseButton, runtime.BaseCheckBox, runtime.BaseCheckButton, runtime.BaseOptionButton:
		return []style.PseudoState{
			style.StateBase,
			style.StateHover,
			style.StatePressed,
			style.StateFocused,
			style.StateDisabled,
		}
	case runtime.BaseLineEdit, runtime.BaseTextEdit:
		return []style.PseudoState{
			style.StateBase,
			style.StateFocused,
			style.StateDisabled,
		}
	case runtime.BaseTabBar:
		return []style.PseudoState{
			style.StateBase,
			style.StateHover,
			style.StateSelected,
			style.StateFocused,
			style.StateDisabled,
		}
	default:
		return nil
	}
}

func (tc *ThemeCache) allocateStateBox(cv *cachedVariation, ps style.PseudoState, effective style.VisualStyle) {
	cv.boxes[ps] = StyleBoxFlat.Nil
	cv.texBoxes[ps] = StyleBoxTexture.Nil
	if (effective.Mask&style.VisHasTexture9Slice) != 0 && effective.Texture9Slice != "" {
		if tex, intrinsicBorder, _, ok := resolveNineSliceAsset(tc.textures, effective.Texture9Slice); ok {
			tb := StyleBoxTexture.New()
			tc.configureStyleBoxTexture(tb, tex, intrinsicBorder, effective)
			cv.texBoxes[ps] = tb
			return
		}
	}
	cv.boxes[ps] = StyleBoxFlat.New()
}

func (tc *ThemeCache) configureStyleBoxTexture(
	tb StyleBoxTexture.Instance,
	tex Texture2D.Instance,
	intrinsicBorder style.Insets,
	vs style.VisualStyle,
) {
	if tb == StyleBoxTexture.Nil {
		return
	}
	tb.SetTexture(tex)
	margins := intrinsicBorder
	if vs.HasExplicitPatch {
		margins = vs.PatchMargins
	}
	tb.SetTextureMarginLeft(Float.X(margins.Left))
	tb.SetTextureMarginTop(Float.X(margins.Top))
	tb.SetTextureMarginRight(Float.X(margins.Right))
	tb.SetTextureMarginBottom(Float.X(margins.Bottom))

	asSB := tb.AsStyleBox()
	if (vs.Mask & style.VisHasPadLeft) != 0 {
		asSB.SetContentMarginLeft(Float.X(vs.Padding.Left))
	} else {
		asSB.SetContentMarginLeft(-1)
	}
	if (vs.Mask & style.VisHasPadTop) != 0 {
		asSB.SetContentMarginTop(Float.X(vs.Padding.Top))
	} else {
		asSB.SetContentMarginTop(-1)
	}
	if (vs.Mask & style.VisHasPadRight) != 0 {
		asSB.SetContentMarginRight(Float.X(vs.Padding.Right))
	} else {
		asSB.SetContentMarginRight(-1)
	}
	if (vs.Mask & style.VisHasPadBottom) != 0 {
		asSB.SetContentMarginBottom(Float.X(vs.Padding.Bottom))
	} else {
		asSB.SetContentMarginBottom(-1)
	}

	tb.SetDrawCenter(!vs.NoDrawCenter)
	tb.SetAxisStretchHorizontal(StyleBoxTexture.AxisStretchMode(vs.AxisStretchH))
	tb.SetAxisStretchVertical(StyleBoxTexture.AxisStretchMode(vs.AxisStretchV))
}

func (tc *ThemeCache) allocateVariationBoxes(cv *cachedVariation) {
	states := tc.activeStatesForBase(cv.baseKind)
	if len(states) == 0 {
		return
	}
	base := cv.states[style.StateBase]
	hasAnySurface := (base.Mask & surfaceBoxMask) != 0
	if !hasAnySurface {
		for _, ps := range states {
			if (cv.states[ps].Mask & surfaceBoxMask) != 0 {
				hasAnySurface = true
				break
			}
		}
	}
	if !hasAnySurface {
		for ps := style.PseudoState(0); ps < style.PseudoStateCount; ps++ {
			cv.boxes[ps] = StyleBoxFlat.Nil
			cv.texBoxes[ps] = StyleBoxTexture.Nil
		}
		return
	}
	for _, ps := range states {
		effective := base
		if ps != style.StateBase {
			effective = base.Merge(cv.states[ps])
		}
		tc.allocateStateBox(cv, ps, effective)
	}
}

func (cv *cachedVariation) styleBoxForState(ps style.PseudoState) (StyleBox.Instance, bool) {
	if tb := cv.texBoxes[ps]; tb != StyleBoxTexture.Nil {
		return tb.AsStyleBox(), true
	}
	if sb := cv.boxes[ps]; sb != StyleBoxFlat.Nil {
		return sb.AsStyleBox(), true
	}
	return StyleBox.Nil, false
}

func (tc *ThemeCache) bindVariationBoxes(cv *cachedVariation) {
	switch cv.baseKind {
	case runtime.BasePanel:
		if sb, ok := cv.styleBoxForState(style.StateBase); ok {
			tc.theme.SetStylebox("panel", cv.name, sb)
		}
	case runtime.BaseButton, runtime.BaseCheckBox, runtime.BaseCheckButton, runtime.BaseOptionButton:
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
			if sb, ok := cv.styleBoxForState(st.ps); ok {
				tc.theme.SetStylebox(st.slot, cv.name, sb)
			}
		}
	case runtime.BaseLineEdit, runtime.BaseTextEdit:
		if sb, ok := cv.styleBoxForState(style.StateBase); ok {
			tc.theme.SetStylebox("normal", cv.name, sb)
		}
		if sb, ok := cv.styleBoxForState(style.StateFocused); ok {
			tc.theme.SetStylebox("focus", cv.name, sb)
		}
		if sb, ok := cv.styleBoxForState(style.StateDisabled); ok {
			tc.theme.SetStylebox("read_only", cv.name, sb)
		}
	case runtime.BaseProgressBar:
		if sb, ok := cv.styleBoxForState(style.StateBase); ok {
			tc.theme.SetStylebox("background", cv.name, sb)
		}
	case runtime.BaseTabBar:
		for _, st := range []struct {
			ps   style.PseudoState
			slot string
		}{
			{style.StateBase, "tab_unselected"},
			{style.StateHover, "tab_hovered"},
			{style.StateSelected, "tab_selected"},
			{style.StateFocused, "tab_focus"},
			{style.StateDisabled, "tab_disabled"},
		} {
			if sb, ok := cv.styleBoxForState(st.ps); ok {
				tc.theme.SetStylebox(st.slot, cv.name, sb)
			}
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
		if cv.texBoxes[ps] != StyleBoxTexture.Nil {
			effective := base
			if ps != style.StateBase {
				effective = base.Merge(cv.states[ps])
			}
			if (effective.Mask & style.VisHasNineSliceTint) != 0 {
				cv.texBoxes[ps].SetModulateColor(toGDColor(effective.NineSliceTint.Resolve(tok)))
			} else {
				cv.texBoxes[ps].SetModulateColor(Color.RGBA{R: 1, G: 1, B: 1, A: 1})
			}
			continue
		}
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
		if cv.baseKind == runtime.BaseRichText {
			tc.theme.SetFontSize("normal_font_size", cv.name, base.FontSize)
			tc.theme.SetFontSize("bold_font_size", cv.name, base.FontSize)
		} else {
			tc.theme.SetFontSize("font_size", cv.name, base.FontSize)
		}
	}
	if (base.Mask & style.VisHasFontColor) != 0 {
		fc := toGDColor(base.FontColor.Resolve(tok))
		if cv.baseKind == runtime.BaseRichText {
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

func (tc *ThemeCache) setDefaultColorIfUnsetByBase(name, themeType string, col Color.RGBA) {
	if tc.baseTheme != Theme.Nil && tc.baseTheme.HasColor(name, themeType) {
		return
	}
	tc.theme.SetColor(name, themeType, col)
}

func (tc *ThemeCache) syncBaseTokens() {
	tok := tc.tokens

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
		tc.setDefaultColorIfUnsetByBase("font_color", t, txtPri)
	}
	tc.setDefaultColorIfUnsetByBase("default_color", "RichTextLabel", txtPri)
	tc.setDefaultColorIfUnsetByBase("font_placeholder_color", "LineEdit", txtSec)
	tc.setDefaultColorIfUnsetByBase("font_placeholder_color", "TextEdit", txtSec)
	tc.setDefaultColorIfUnsetByBase("font_selected_color", "TabBar", txtInv)
	tc.setDefaultColorIfUnsetByBase("font_unselected_color", "TabBar", txtSec)
}
