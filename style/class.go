package style

import "sync/atomic"

// PseudoState identifies interactive widget states compiled into Godot Theme StyleBoxes/colors.
type PseudoState uint8

const (
	StateBase PseudoState = iota
	StateHover
	StatePressed
	StateFocused
	StateDisabled
	StateSelected
	PseudoStateCount
)

// VisualMask tracks per-property presence so multi-class merging overrides ONLY
// explicitly specified edges/properties (1:1 tailwind-merge behavior).
type VisualMask uint32

const (
	VisHasBg VisualMask = 1 << iota
	VisHasBorderLeft
	VisHasBorderTop
	VisHasBorderRight
	VisHasBorderBottom
	VisHasBorderColor
	VisHasRadiusTL
	VisHasRadiusTR
	VisHasRadiusBR
	VisHasRadiusBL
	VisHasPadLeft
	VisHasPadTop
	VisHasPadRight
	VisHasPadBottom
	VisHasShadow
	VisHasFontColor
	VisHasFontSize
	VisHasBold
	VisHasGap
	VisHasTexture9Slice
	VisHasNineSliceCenter
	VisHasNineSliceStretch
	VisHasNineSliceTint
)

// AxisStretchMode controls how 9-slice edges and center patches scale or tile
// along an axis (1:1 with Godot 4 StyleBoxTexture / NinePatchRect AxisStretchMode).
type AxisStretchMode uint8

const (
	StretchScale AxisStretchMode = iota
	StretchTile
	StretchTileFit
)

const (
	VisHasBorderWidth = VisHasBorderLeft | VisHasBorderTop | VisHasBorderRight | VisHasBorderBottom
	VisHasRadius      = VisHasRadiusTL | VisHasRadiusTR | VisHasRadiusBR | VisHasRadiusBL
	VisHasPadding     = VisHasPadLeft | VisHasPadTop | VisHasPadRight | VisHasPadBottom
)

// CornerRadii defines per-corner border radii in pixels.
type CornerRadii struct {
	TopLeft, TopRight, BottomRight, BottomLeft int
}

// RadiiAll returns uniform corner radii.
func RadiiAll(px int) CornerRadii {
	return CornerRadii{TopLeft: px, TopRight: px, BottomRight: px, BottomLeft: px}
}

// VisualStyle describes visual surface, border, typography, and spacing rules
// for a single PseudoState, supporting fine-grained property-level merging.
type VisualStyle struct {
	Mask             VisualMask
	Bg               ColorVal
	BorderWidth      Insets
	BorderColor      ColorVal
	Radius           CornerRadii
	Padding          Insets
	ShadowColor      ColorVal
	ShadowSize       int
	ShadowOffset     Vec2
	FontColor        ColorVal
	FontSize         int
	Bold             bool
	Gap              int
	Texture9Slice    string
	PatchMargins     Insets
	HasExplicitPatch bool
	NoDrawCenter     bool
	AxisStretchH     AxisStretchMode
	AxisStretchV     AxisStretchMode
	NineSliceTint    ColorVal
}

// Merge overlays ONLY the explicitly set properties of other onto v (tailwind-merge semantics:
// e.g., PadX overrides Left & Right while preserving existing Top & Bottom padding!).
func (v VisualStyle) Merge(other VisualStyle) VisualStyle {
	m := other.Mask
	if m == 0 {
		return v
	}
	v.Mask |= m
	if m&VisHasBg != 0 {
		v.Bg = other.Bg
	}
	if m&VisHasBorderLeft != 0 {
		v.BorderWidth.Left = other.BorderWidth.Left
	}
	if m&VisHasBorderTop != 0 {
		v.BorderWidth.Top = other.BorderWidth.Top
	}
	if m&VisHasBorderRight != 0 {
		v.BorderWidth.Right = other.BorderWidth.Right
	}
	if m&VisHasBorderBottom != 0 {
		v.BorderWidth.Bottom = other.BorderWidth.Bottom
	}
	if m&VisHasBorderColor != 0 {
		v.BorderColor = other.BorderColor
	}
	if m&VisHasRadiusTL != 0 {
		v.Radius.TopLeft = other.Radius.TopLeft
	}
	if m&VisHasRadiusTR != 0 {
		v.Radius.TopRight = other.Radius.TopRight
	}
	if m&VisHasRadiusBR != 0 {
		v.Radius.BottomRight = other.Radius.BottomRight
	}
	if m&VisHasRadiusBL != 0 {
		v.Radius.BottomLeft = other.Radius.BottomLeft
	}
	if m&VisHasPadLeft != 0 {
		v.Padding.Left = other.Padding.Left
	}
	if m&VisHasPadTop != 0 {
		v.Padding.Top = other.Padding.Top
	}
	if m&VisHasPadRight != 0 {
		v.Padding.Right = other.Padding.Right
	}
	if m&VisHasPadBottom != 0 {
		v.Padding.Bottom = other.Padding.Bottom
	}
	if m&VisHasShadow != 0 {
		v.ShadowColor = other.ShadowColor
		v.ShadowSize = other.ShadowSize
		v.ShadowOffset = other.ShadowOffset
	}
	if m&VisHasFontColor != 0 {
		v.FontColor = other.FontColor
	}
	if m&VisHasFontSize != 0 {
		v.FontSize = other.FontSize
	}
	if m&VisHasBold != 0 {
		v.Bold = other.Bold
	}
	if m&VisHasGap != 0 {
		v.Gap = other.Gap
	}
	if m&VisHasTexture9Slice != 0 {
		v.Texture9Slice = other.Texture9Slice
		v.PatchMargins = other.PatchMargins
		v.HasExplicitPatch = other.HasExplicitPatch
	}
	if m&VisHasNineSliceCenter != 0 {
		v.NoDrawCenter = other.NoDrawCenter
	}
	if m&VisHasNineSliceStretch != 0 {
		v.AxisStretchH = other.AxisStretchH
		v.AxisStretchV = other.AxisStretchV
	}
	if m&VisHasNineSliceTint != 0 {
		v.NineSliceTint = other.NineSliceTint
	}
	return v
}

var nextClassID atomic.Uint32

// Class is an immutable, AOT-compiled style descriptor shared identically by
// Pure-Go `style.NewClass(...)` declarations and `.gx` `<style>` blocks.
type Class struct {
	id     uint32
	name   string
	layout LayoutSpec
	states [PseudoStateCount]VisualStyle
}

// Rule mutates a Class during construction.
type Rule func(*Class)

// StateRule mutates a single PseudoState's VisualStyle.
type StateRule func(*VisualStyle)

// NewClass constructs an immutable uniquely-ID'd style Class.
func NewClass(name string, rules ...Rule) *Class {
	id := nextClassID.Add(1)
	c := &Class{
		id:   id,
		name: name,
	}
	for _, r := range rules {
		if r != nil {
			r(c)
		}
	}
	return c
}

func (c *Class) ID() uint32                      { return c.id }
func (c *Class) Name() string                    { return c.name }
func (c *Class) Layout() LayoutSpec              { return c.layout }
func (c *Class) State(s PseudoState) VisualStyle { return c.states[s] }
func (c *Class) Base() VisualStyle               { return c.states[StateBase] }
func (c *Class) HasState(s PseudoState) bool     { return c.states[s].Mask != 0 }

// MergeClasses combines classes in deterministic cascade order (later classes override
// conflicting properties of earlier classes while preserving non-conflicting properties).
func MergeClasses(classes ...*Class) (LayoutSpec, [PseudoStateCount]VisualStyle) {
	var layout LayoutSpec
	var states [PseudoStateCount]VisualStyle
	for _, cls := range classes {
		if cls == nil {
			continue
		}
		layout = layout.Merge(cls.layout)
		for s := PseudoState(0); s < PseudoStateCount; s++ {
			states[s] = states[s].Merge(cls.states[s])
		}
	}
	return layout, states
}

// --- Declarative Style Rules ---

func Bg(col RGBA) Rule {
	return func(c *Class) { c.states[StateBase].Mask |= VisHasBg; c.states[StateBase].Bg = LiteralColor(col) }
}

func BgToken(tok TokenColorID) Rule {
	return func(c *Class) { c.states[StateBase].Mask |= VisHasBg; c.states[StateBase].Bg = TokenColor(tok) }
}

func Border(widthPx int, col RGBA) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasBorderWidth | VisHasBorderColor
		c.states[StateBase].BorderWidth = InsetsAll(widthPx)
		c.states[StateBase].BorderColor = LiteralColor(col)
	}
}

func BorderToken(widthPx int, tok TokenColorID) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasBorderWidth | VisHasBorderColor
		c.states[StateBase].BorderWidth = InsetsAll(widthPx)
		c.states[StateBase].BorderColor = TokenColor(tok)
	}
}

func Radius(px int) Rule {
	return func(c *Class) { c.states[StateBase].Mask |= VisHasRadius; c.states[StateBase].Radius = RadiiAll(px) }
}

func Padding(in Insets) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasPadding
		c.states[StateBase].Padding = in
	}
}

func PaddingAll(px int) Rule { return Padding(InsetsAll(px)) }
func PaddingXY(x, y int) Rule {
	return Padding(InsetsXY(x, y))
}
func PaddingX(px int) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasPadLeft | VisHasPadRight
		c.states[StateBase].Padding.Left = px
		c.states[StateBase].Padding.Right = px
	}
}
func PaddingY(px int) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasPadTop | VisHasPadBottom
		c.states[StateBase].Padding.Top = px
		c.states[StateBase].Padding.Bottom = px
	}
}

func Shadow(col RGBA, size int, offset Vec2) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasShadow
		c.states[StateBase].ShadowColor = LiteralColor(col)
		c.states[StateBase].ShadowSize = size
		c.states[StateBase].ShadowOffset = offset
	}
}

func FontColor(col RGBA) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasFontColor
		c.states[StateBase].FontColor = LiteralColor(col)
	}
}

func FontColorToken(tok TokenColorID) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasFontColor
		c.states[StateBase].FontColor = TokenColor(tok)
	}
}

func FontSize(px int) Rule {
	return func(c *Class) { c.states[StateBase].Mask |= VisHasFontSize; c.states[StateBase].FontSize = px }
}

func Bold() Rule {
	return func(c *Class) { c.states[StateBase].Mask |= VisHasBold; c.states[StateBase].Bold = true }
}

func Gap(px int) Rule {
	return func(c *Class) { c.states[StateBase].Mask |= VisHasGap; c.states[StateBase].Gap = px }
}

// NineSlice configures a 9-slice texture surface on the base state. When margins is omitted,
// hosts implementing NineSliceTextureResolver use the sprite's intrinsic 9-slice border.
func NineSlice(tex string, margins ...Insets) Rule {
	return func(c *Class) {
		applyNineSlice(&c.states[StateBase], tex, margins)
	}
}

// NineSliceStretch configures horizontal and vertical 9-slice patch stretch/tile modes.
func NineSliceStretch(h, v AxisStretchMode) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasNineSliceStretch
		c.states[StateBase].AxisStretchH = h
		c.states[StateBase].AxisStretchV = v
	}
}

// NineSliceDrawCenter controls whether the center patch of a 9-slice StyleBoxTexture is drawn (default true).
func NineSliceDrawCenter(draw bool) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasNineSliceCenter
		c.states[StateBase].NoDrawCenter = !draw
	}
}

// NineSliceTint sets a literal color multiplier for 9-slice StyleBoxTexture surfaces
// (decoupled from Bg, which fills StyleBoxFlat fallback surfaces when textures are absent).
func NineSliceTint(col RGBA) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasNineSliceTint
		c.states[StateBase].NineSliceTint = LiteralColor(col)
	}
}

// NineSliceTintToken sets a reactive theme-token color multiplier for 9-slice StyleBoxTexture surfaces
// (decoupled from BgToken, which fills StyleBoxFlat fallback surfaces when textures are absent).
func NineSliceTintToken(tok TokenColorID) Rule {
	return func(c *Class) {
		c.states[StateBase].Mask |= VisHasNineSliceTint
		c.states[StateBase].NineSliceTint = TokenColor(tok)
	}
}

func applyNineSlice(v *VisualStyle, tex string, margins []Insets) {
	v.Mask |= VisHasTexture9Slice
	v.Texture9Slice = tex
	if len(margins) > 0 {
		v.PatchMargins = margins[0]
		v.HasExplicitPatch = true
	} else {
		v.PatchMargins = Insets{}
		v.HasExplicitPatch = false
	}
}

func Layout(spec LayoutSpec) Rule {
	return func(c *Class) { c.layout = c.layout.Merge(spec) }
}

func ExpandH() Rule {
	return Layout(LayoutSpec{Mask: LayoutHasSizeFlagsH, SizeFlagsH: SizeExpandFill})
}

func ExpandV() Rule {
	return Layout(LayoutSpec{Mask: LayoutHasSizeFlagsV, SizeFlagsV: SizeExpandFill})
}

func ExpandBoth() Rule {
	return Layout(LayoutSpec{Mask: LayoutHasSizeFlagsH | LayoutHasSizeFlagsV, SizeFlagsH: SizeExpandFill, SizeFlagsV: SizeExpandFill})
}

func MinSize(w, h float32) Rule {
	return Layout(LayoutSpec{Mask: LayoutHasMinSize, MinSize: V2(w, h)})
}

// --- Pseudo-State Rules ---

func StateBg(col RGBA) StateRule {
	return func(v *VisualStyle) { v.Mask |= VisHasBg; v.Bg = LiteralColor(col) }
}
func StateBgToken(tok TokenColorID) StateRule {
	return func(v *VisualStyle) { v.Mask |= VisHasBg; v.Bg = TokenColor(tok) }
}
func StateBorderColor(col RGBA) StateRule {
	return func(v *VisualStyle) { v.Mask |= VisHasBorderColor; v.BorderColor = LiteralColor(col) }
}
func StateBorderToken(tok TokenColorID) StateRule {
	return func(v *VisualStyle) { v.Mask |= VisHasBorderColor; v.BorderColor = TokenColor(tok) }
}
func StateFontColor(col RGBA) StateRule {
	return func(v *VisualStyle) { v.Mask |= VisHasFontColor; v.FontColor = LiteralColor(col) }
}
func StateFontToken(tok TokenColorID) StateRule {
	return func(v *VisualStyle) { v.Mask |= VisHasFontColor; v.FontColor = TokenColor(tok) }
}
func StateNineSlice(tex string, margins ...Insets) StateRule {
	return func(v *VisualStyle) { applyNineSlice(v, tex, margins) }
}
func StateNineSliceStretch(h, v AxisStretchMode) StateRule {
	return func(vs *VisualStyle) {
		vs.Mask |= VisHasNineSliceStretch
		vs.AxisStretchH = h
		vs.AxisStretchV = v
	}
}
func StateNineSliceDrawCenter(draw bool) StateRule {
	return func(vs *VisualStyle) {
		vs.Mask |= VisHasNineSliceCenter
		vs.NoDrawCenter = !draw
	}
}
func StateNineSliceTint(col RGBA) StateRule {
	return func(vs *VisualStyle) {
		vs.Mask |= VisHasNineSliceTint
		vs.NineSliceTint = LiteralColor(col)
	}
}
func StateNineSliceTintToken(tok TokenColorID) StateRule {
	return func(vs *VisualStyle) {
		vs.Mask |= VisHasNineSliceTint
		vs.NineSliceTint = TokenColor(tok)
	}
}

func applyState(state PseudoState, rules []StateRule) Rule {
	return func(c *Class) {
		for _, r := range rules {
			if r != nil {
				r(&c.states[state])
			}
		}
	}
}

func OnHover(rules ...StateRule) Rule    { return applyState(StateHover, rules) }
func OnPressed(rules ...StateRule) Rule  { return applyState(StatePressed, rules) }
func OnFocused(rules ...StateRule) Rule  { return applyState(StateFocused, rules) }
func OnDisabled(rules ...StateRule) Rule { return applyState(StateDisabled, rules) }
func OnSelected(rules ...StateRule) Rule { return applyState(StateSelected, rules) }
