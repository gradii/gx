// Package gxtest provides a pure-Go (CGO_ENABLED=0) deterministic Host,
// simulated clock for Enter/Leave transitions, CJK IME composition simulator,
// interaction helpers, and zero-allocation / zero-leak test assertions.
package gxtest

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

// MockNode stores the in-memory retained state of a single simulated UI control.
type MockNode struct {
	ID           runtime.NodeID
	Widget       runtime.WidgetDesc
	Parent       runtime.NodeID
	SubSlot      runtime.SubSlotID
	Children     map[runtime.SubSlotID][]runtime.NodeID
	Visible      bool
	Inert        bool
	TestID       string
	Layout       style.LayoutSpec
	BaseTheme    runtime.BaseThemeKind
	Classes      []*style.Class
	Bools        map[runtime.PropID]bool
	Ints         map[runtime.PropID]int
	Floats       map[runtime.PropID]float64
	Strings      map[runtime.PropID]string
	Colors       map[runtime.PropID]style.RGBA
	Vec2s        map[runtime.PropID]style.Vec2
	Insets       map[runtime.PropID]style.Insets
	Customs      map[runtime.PropID]any
	Events       map[runtime.EventID][]any
	ScrollX      int
	ScrollY      int
	Rect         style.Rect
	MinSize      style.Vec2
	Opacity      float32
	Scale        style.Vec2
	Pivot        style.Vec2
	RotationDeg  float32
	RotationRad  float32
	TweenProps   map[string]any
	ExplicitSize bool
	IMEActive    bool
	IMEPreedit   string
}

// Node aliases MockNode for callers inspecting retained host nodes.
type Node = MockNode

// EffectiveRect resolves the node's global rectangle, falling back to MinSize
// when an explicit layout rectangle size has not been assigned yet.
func (n *MockNode) EffectiveRect() style.Rect {
	if n == nil {
		return style.Rect{}
	}
	if n.Rect.Size.X == 0 && n.Rect.Size.Y == 0 {
		return style.Rect{Pos: n.Rect.Pos, Size: n.MinSize}
	}
	return n.Rect
}

// Text returns the plain-text representation of the node (either PropRichDoc or PropText).
func (n *MockNode) Text() string {
	if n == nil {
		return ""
	}
	if doc, ok := n.Customs[schema.PropRichDoc.ID].(richtext.Doc); ok {
		return richtext.PlainText(doc)
	}
	return n.Strings[schema.PropText.ID]
}

// Tooltip returns the tooltip text written via schema.PropTooltip (runtime.TooltipPropID).
func (n *MockNode) Tooltip() string {
	if n == nil {
		return ""
	}
	return n.Strings[schema.PropTooltip.ID]
}

// AriaLabel returns the accessibility name written via schema.PropAriaLabel.
func (n *MockNode) AriaLabel() string {
	if n == nil {
		return ""
	}
	return n.Strings[schema.PropAriaLabel.ID]
}

// AriaDescription returns the accessibility description written via schema.PropAriaDescription.
func (n *MockNode) AriaDescription() string {
	if n == nil {
		return ""
	}
	return n.Strings[schema.PropAriaDescription.ID]
}

// AriaLive returns the live-region mode written via schema.PropAriaLive.
func (n *MockNode) AriaLive() string {
	if n == nil {
		return ""
	}
	return n.Strings[schema.PropAriaLive.ID]
}

// Bool reads a typed boolean property from the node.
func (n *MockNode) Bool(prop runtime.PropDesc[bool]) bool {
	if n == nil {
		return false
	}
	return n.Bools[prop.ID]
}

// Int reads a typed integer property from the node.
func (n *MockNode) Int(prop runtime.PropDesc[int]) int {
	if n == nil {
		return 0
	}
	return n.Ints[prop.ID]
}

// Float reads a typed float64 property from the node.
func (n *MockNode) Float(prop runtime.PropDesc[float64]) float64 {
	if n == nil {
		return 0
	}
	return n.Floats[prop.ID]
}

// String reads a typed string property from the node.
func (n *MockNode) String(prop runtime.PropDesc[string]) string {
	if n == nil {
		return ""
	}
	return n.Strings[prop.ID]
}

// Color reads a typed RGBA color property from the node.
func (n *MockNode) Color(prop runtime.PropDesc[style.RGBA]) style.RGBA {
	if n == nil {
		return style.RGBA{}
	}
	return n.Colors[prop.ID]
}

// Vec2 reads a typed Vec2 property from the node.
func (n *MockNode) Vec2(prop runtime.PropDesc[style.Vec2]) style.Vec2 {
	if n == nil {
		return style.Vec2{}
	}
	return n.Vec2s[prop.ID]
}

// InsetsOf reads a typed Insets property from the node.
func (n *MockNode) InsetsOf(prop runtime.PropDesc[style.Insets]) style.Insets {
	if n == nil {
		return style.Insets{}
	}
	return n.Insets[prop.ID]
}

// Custom reads an arbitrary structured property value by PropID.
func (n *MockNode) Custom(propID runtime.PropID) any {
	if n == nil {
		return nil
	}
	return n.Customs[propID]
}

// RegionRect reads the NinePatchRect atlas sub-region written via schema.PropRegionRect.
func (n *MockNode) RegionRect() style.Rect {
	if n == nil {
		return style.Rect{}
	}
	if r, ok := n.Customs[schema.PropRegionRect.ID].(style.Rect); ok {
		return r
	}
	return style.Rect{}
}

// HasClass reports whether cls is currently attached to the node's style class list.
func (n *MockNode) HasClass(cls *style.Class) bool {
	if n == nil || cls == nil {
		return false
	}
	for _, c := range n.Classes {
		if c == cls {
			return true
		}
	}
	return false
}
