// Package style defines host-agnostic UI geometry, Godot 4 layout specs,
// semantic design tokens, and tailwind-merge-capable pseudo-state style classes
// shared identically by pure-Go components, .gx templates, and host backends.
package style

// RGBA represents an 8-bit sRGB color with alpha.
type RGBA struct {
	R, G, B, A uint8
}

// RGB constructs an opaque RGBA from 8-bit R, G, B channels.
func RGB(r, g, b uint8) RGBA { return RGBA{R: r, G: g, B: b, A: 0xFF} }

// Hex constructs an opaque RGBA color from a 24-bit 0xRRGGBB integer.
func Hex(rgb uint32) RGBA {
	return RGBA{
		R: uint8((rgb >> 16) & 0xFF),
		G: uint8((rgb >> 8) & 0xFF),
		B: uint8(rgb & 0xFF),
		A: 0xFF,
	}
}

// HexA constructs an RGBA color from a 32-bit 0xRRGGBBAA integer.
func HexA(rgba uint32) RGBA {
	return RGBA{
		R: uint8((rgba >> 24) & 0xFF),
		G: uint8((rgba >> 16) & 0xFF),
		B: uint8((rgba >> 8) & 0xFF),
		A: uint8(rgba & 0xFF),
	}
}

// WithAlpha scales c's alpha channel by alpha in [0, 1].
func (c RGBA) WithAlpha(alpha float32) RGBA {
	if alpha <= 0 {
		c.A = 0
		return c
	}
	if alpha >= 1 {
		return c
	}
	c.A = uint8(float32(c.A)*alpha + 0.5)
	return c
}

// Vec2 is a 2D float32 vector used for sizes, positions, scales, and pivots.
type Vec2 struct {
	X, Y float32
}

// V2 constructs a Vec2.
func V2(x, y float32) Vec2 { return Vec2{X: x, Y: y} }

func eqF32(a, b float32) bool { return a == b || (a != a && b != b) }

// EqVec2 compares two Vec2 values treating NaN == NaN as equal.
func EqVec2(a, b Vec2) bool { return eqF32(a.X, b.X) && eqF32(a.Y, b.Y) }

// Rect represents an axis-aligned 2D rectangle (top-left Pos + Size).
type Rect struct {
	Pos  Vec2
	Size Vec2
}

// EqRect compares two Rect values treating NaN == NaN as equal.
func EqRect(a, b Rect) bool { return EqVec2(a.Pos, b.Pos) && EqVec2(a.Size, b.Size) }

func (r Rect) Right() float32  { return r.Pos.X + r.Size.X }
func (r Rect) Bottom() float32 { return r.Pos.Y + r.Size.Y }
func (r Rect) Contains(pt Vec2) bool {
	return pt.X >= r.Pos.X && pt.X <= r.Right() && pt.Y >= r.Pos.Y && pt.Y <= r.Bottom()
}

// Insets specifies left, top, right, and bottom pixel edges.
type Insets struct {
	Left, Top, Right, Bottom int
}

// InsetsAll returns uniform insets on all four sides.
func InsetsAll(px int) Insets { return Insets{Left: px, Top: px, Right: px, Bottom: px} }

// InsetsXY returns symmetric horizontal (x) and vertical (y) insets.
func InsetsXY(x, y int) Insets { return Insets{Left: x, Top: y, Right: x, Bottom: y} }

// Anchors defines normalized [0..1] parent anchor ratios matching Godot 4 Control anchors.
type Anchors struct {
	Left, Top, Right, Bottom float32
}

// Offsets defines pixel offsets from a Control's anchors.
type Offsets struct {
	Left, Top, Right, Bottom float32
}

// AnchorPreset enumerates standard Godot 4 Control anchor presets.
type AnchorPreset uint8

const (
	PresetNone AnchorPreset = iota
	PresetTopLeft
	PresetTopRight
	PresetBottomLeft
	PresetBottomRight
	PresetCenterLeft
	PresetCenterTop
	PresetCenterRight
	PresetCenterBottom
	PresetCenter
	PresetLeftWide
	PresetTopWide
	PresetRightWide
	PresetBottomWide
	PresetVCenterWide
	PresetHCenterWide
	PresetFullRect
)

// SizeFlags mirrors Godot 4 Control.SizeFlags bitmasks.
type SizeFlags uint8

const (
	SizeShrinkBegin  SizeFlags = 0
	SizeFill         SizeFlags = 1
	SizeExpand       SizeFlags = 2
	SizeExpandFill   SizeFlags = SizeFill | SizeExpand
	SizeShrinkCenter SizeFlags = 4
	SizeShrinkEnd    SizeFlags = 8
)

// Align specifies cross-axis or horizontal text alignment.
type Align uint8

const (
	AlignStart Align = iota
	AlignCenter
	AlignEnd
	AlignFill
)

// MouseFilter represents gx's logical pointer hit-test policy.
// MouseStop (0), MousePass (1), and MouseIgnore (2) map 1:1 to Godot 4
// Control.MouseFilter, while MouseAuto (3) defers to the widget's logical
// default (auto-upgrading Ignore -> Pass while pointer handlers, non-empty
// tooltips, or click/all focus modes are active).
type MouseFilter uint8

const (
	MouseStop MouseFilter = iota
	MousePass
	MouseIgnore
	MouseAuto
)

// FocusMode mirrors Godot 4 Control.FocusMode values.
type FocusMode uint8

const (
	FocusNone FocusMode = iota
	FocusClick
	FocusAll
)

// ScrollMode mirrors Godot 4 ScrollContainer.ScrollMode values.
type ScrollMode uint8

const (
	ScrollDisabled ScrollMode = iota
	ScrollAuto
	ScrollShowAlways
	ScrollReserve
)

// LayoutFieldMask tracks which optional fields in LayoutSpec are explicitly set.
type LayoutFieldMask uint16

const (
	LayoutHasMinWidth LayoutFieldMask = 1 << iota
	LayoutHasMinHeight
	LayoutHasSizeFlagsH
	LayoutHasSizeFlagsV
	LayoutHasStretchRatio
	LayoutHasPreset
	LayoutHasAnchors
	LayoutHasOffsets
	LayoutHasZIndex
	LayoutHasClip
	LayoutHasRotation
	LayoutHasScale
	LayoutHasPivot
	LayoutHasMouseFilter
	LayoutHasFocusMode
)

const LayoutHasMinSize = LayoutHasMinWidth | LayoutHasMinHeight

// LayoutSpec captures full Godot 4 Control layout, anchor, flex-ratio, clipping,
// transform, and hit-test geometry with fine-grained property-level Merge.
type LayoutSpec struct {
	Mask         LayoutFieldMask
	MinSize      Vec2
	SizeFlagsH   SizeFlags
	SizeFlagsV   SizeFlags
	StretchRatio float32 // Godot size_flags_stretch_ratio (CSS flex-grow weight)
	Preset       AnchorPreset
	Anchors      Anchors
	Offsets      Offsets
	ZIndex       int16
	ClipContents bool
	RotationRad  float32
	Scale        Vec2
	Pivot        Vec2
	MouseFilter  MouseFilter
	FocusMode    FocusMode
}

// Merge overlays explicitly set fields from other onto l (property-level override).
func (l LayoutSpec) Merge(other LayoutSpec) LayoutSpec {
	m := other.Mask
	if m == 0 {
		return l
	}
	l.Mask |= m
	if m&LayoutHasMinWidth != 0 {
		l.MinSize.X = other.MinSize.X
	}
	if m&LayoutHasMinHeight != 0 {
		l.MinSize.Y = other.MinSize.Y
	}
	if m&LayoutHasSizeFlagsH != 0 {
		l.SizeFlagsH = other.SizeFlagsH
	}
	if m&LayoutHasSizeFlagsV != 0 {
		l.SizeFlagsV = other.SizeFlagsV
	}
	if m&LayoutHasStretchRatio != 0 {
		l.StretchRatio = other.StretchRatio
	}
	if m&LayoutHasPreset != 0 {
		l.Preset = other.Preset
	}
	if m&LayoutHasAnchors != 0 {
		l.Anchors = other.Anchors
	}
	if m&LayoutHasOffsets != 0 {
		l.Offsets = other.Offsets
	}
	if m&LayoutHasZIndex != 0 {
		l.ZIndex = other.ZIndex
	}
	if m&LayoutHasClip != 0 {
		l.ClipContents = other.ClipContents
	}
	if m&LayoutHasRotation != 0 {
		l.RotationRad = other.RotationRad
	}
	if m&LayoutHasScale != 0 {
		l.Scale = other.Scale
	}
	if m&LayoutHasPivot != 0 {
		l.Pivot = other.Pivot
	}
	if m&LayoutHasMouseFilter != 0 {
		l.MouseFilter = other.MouseFilter
	}
	if m&LayoutHasFocusMode != 0 {
		l.FocusMode = other.FocusMode
	}
	return l
}
