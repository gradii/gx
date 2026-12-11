package runtime

import (
	"sync/atomic"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
)

// NodeID is an opaque generational handle to a host UI node (0 is invalid).
type NodeID uint32

// SubSlotID identifies specialized child attachment regions on multi-region host
// widgets (e.g., FoldableContainer title-bar vs body).
type SubSlotID uint8

const (
	SubSlotDefault SubSlotID = 0
	SubSlotHeader  SubSlotID = 1
	SubSlotSecond  SubSlotID = 2
)

// BaseThemeKind tells host ThemeCaches which Godot base control type a variation
// inherits from (e.g. "Button" normal/hover vs "PanelContainer" panel).
type BaseThemeKind uint8

const (
	BaseControl BaseThemeKind = iota
	BasePanel
	BaseButton
	BaseLabel
	BaseRichText
	BaseLineEdit
	BaseTextEdit
	BaseCheckBox
	BaseCheckButton
	BaseTabBar
	BaseTabContainer
	BaseFoldable
	BaseScroll
	BaseSplit
	BaseProgressBar
	BaseSlider
	BaseSpinBox
	BaseOptionButton
	BaseTree
	BaseItemList
	BaseSeparator
	BaseCustom
)

type (
	WidgetID uint16
	PropID   uint16
	EventID  uint16
)

// WidgetDesc identifies an open, extensible widget type (built-in or third-party).
type WidgetDesc struct {
	ID        WidgetID
	Name      string
	BaseTheme BaseThemeKind
}

// PropDesc[T] identifies a typed property descriptor with zero-reflection equality
// and zero-boxing host application.
type PropDesc[T any] struct {
	ID    PropID
	Name  string
	Equal func(a, b T) bool
	Apply func(h Host, id NodeID, val T)
}

// EventDesc[E] identifies a typed UI interaction event.
type EventDesc[E any] struct {
	ID   EventID
	Name string
}

// ModelPropDesc[T] pairs a readable/writable property with its user-interaction
// change event and optional CJK IME pre-edit composition deferral.
type ModelPropDesc[T any] struct {
	Name        string
	Prop        PropDesc[T]
	ChangeEvent EventDesc[T]
	GuardIME    bool
}

var (
	nextWidgetID     atomic.Uint32
	nextPropID       atomic.Uint32
	nextEventID      atomic.Uint32
	FocusBlurEventID EventID // Populated by schema.EvFocusChange for IME blur flush
	ResizedEventID   EventID // Populated by schema.EvResized for live popup re-anchoring
	TooltipPropID    PropID  // Populated by schema.PropTooltip for external Mods.Tooltip forwarding
)

// EqComparable is the standard equality comparator for any comparable Go type.
func EqComparable[T comparable](a, b T) bool { return a == b }

// EqFloat compares IEEE-754 float32/float64 values (including defined float types)
// treating NaN == NaN (and +0.0 == -0.0) as equal so 0.0/0.0 UI ratios never trigger
// infinite dirty re-applies (aligned with Angular bindingUpdated / defaultEquals).
func EqFloat[T ~float32 | ~float64](a, b T) bool { return a == b || (a != a && b != b) }

// EqFloat64 is the monomorphized float64 comparator used by RegisterFloatProp and AOT bindings.
func EqFloat64(a, b float64) bool { return a == b || (a != a && b != b) }

// RegisterWidget allocates a unique open WidgetDesc.
func RegisterWidget(name string, baseTheme BaseThemeKind) WidgetDesc {
	id := WidgetID(nextWidgetID.Add(1))
	return WidgetDesc{ID: id, Name: name, BaseTheme: baseTheme}
}

func allocPropID() PropID   { return PropID(nextPropID.Add(1)) }
func allocEventID() EventID { return EventID(nextEventID.Add(1)) }

func RegisterBoolProp(name string) PropDesc[bool] {
	pid := allocPropID()
	return PropDesc[bool]{
		ID:    pid,
		Name:  name,
		Equal: EqComparable[bool],
		Apply: func(h Host, id NodeID, val bool) { h.SetBool(id, pid, val) },
	}
}

func RegisterIntProp(name string) PropDesc[int] {
	pid := allocPropID()
	return PropDesc[int]{
		ID:    pid,
		Name:  name,
		Equal: EqComparable[int],
		Apply: func(h Host, id NodeID, val int) { h.SetInt(id, pid, val) },
	}
}

func RegisterFloatProp(name string) PropDesc[float64] {
	pid := allocPropID()
	return PropDesc[float64]{
		ID:    pid,
		Name:  name,
		Equal: EqFloat64,
		Apply: func(h Host, id NodeID, val float64) { h.SetFloat(id, pid, val) },
	}
}

func RegisterStringProp(name string) PropDesc[string] {
	pid := allocPropID()
	return PropDesc[string]{
		ID:    pid,
		Name:  name,
		Equal: EqComparable[string],
		Apply: func(h Host, id NodeID, val string) { h.SetString(id, pid, val) },
	}
}

func RegisterColorProp(name string) PropDesc[style.RGBA] {
	pid := allocPropID()
	return PropDesc[style.RGBA]{
		ID:    pid,
		Name:  name,
		Equal: EqComparable[style.RGBA],
		Apply: func(h Host, id NodeID, val style.RGBA) { h.SetColor(id, pid, val) },
	}
}

func RegisterVec2Prop(name string) PropDesc[style.Vec2] {
	pid := allocPropID()
	return PropDesc[style.Vec2]{
		ID:    pid,
		Name:  name,
		Equal: EqComparable[style.Vec2],
		Apply: func(h Host, id NodeID, val style.Vec2) { h.SetVec2(id, pid, val) },
	}
}

func RegisterInsetsProp(name string) PropDesc[style.Insets] {
	pid := allocPropID()
	return PropDesc[style.Insets]{
		ID:    pid,
		Name:  name,
		Equal: EqComparable[style.Insets],
		Apply: func(h Host, id NodeID, val style.Insets) { h.SetInsets(id, pid, val) },
	}
}

// RegisterCustomProp registers an open structured/domain property (e.g. richtext.Doc,
// TreeSpec, or third-party game SparklineSpec) with a custom non-reflective equality check.
func RegisterCustomProp[T any](name string, eq func(a, b T) bool) PropDesc[T] {
	pid := allocPropID()
	return PropDesc[T]{
		ID:    pid,
		Name:  name,
		Equal: eq,
		Apply: func(h Host, id NodeID, val T) { h.SetCustomProp(id, pid, val) },
	}
}

// RegisterEvent registers a typed UI event descriptor (handler signature func(E)).
func RegisterEvent[E any](name string) EventDesc[E] {
	return EventDesc[E]{ID: allocEventID(), Name: name}
}

// RegisterActionEvent registers a zero-payload UI event descriptor (handler signature func()).
func RegisterActionEvent(name string) EventDesc[struct{}] {
	return EventDesc[struct{}]{ID: allocEventID(), Name: name}
}

// RegisterModelProp links a PropDesc[T] and EventDesc[T] into a controlled two-way descriptor.
func RegisterModelProp[T any](name string, prop PropDesc[T], ev EventDesc[T], guardIME bool) ModelPropDesc[T] {
	return ModelPropDesc[T]{
		Name:        name,
		Prop:        prop,
		ChangeEvent: ev,
		GuardIME:    guardIME,
	}
}

// Host abstracts the physical retained scene tree (gx/godot in Godot 4.7,
// gx/gxtest in pure-Go unit tests and benchmarks).
type Host interface {
	// Scene tree structure & lifecycle
	CreateNode(w WidgetDesc) NodeID
	AddChild(parent, child NodeID, subSlot SubSlotID, index int)
	MoveChild(parent, child NodeID, subSlot SubSlotID, toIndex int)
	Reparent(child, newParent NodeID, subSlot SubSlotID, toIndex int)
	RemoveAndFree(parent, child NodeID, subSlot SubSlotID)
	SetVisible(id NodeID, visible bool)

	// Zero-boxing typed scalar & style setters
	SetBool(id NodeID, prop PropID, val bool)
	SetInt(id NodeID, prop PropID, val int)
	SetFloat(id NodeID, prop PropID, val float64)
	SetString(id NodeID, prop PropID, val string)
	SetColor(id NodeID, prop PropID, val style.RGBA)
	SetVec2(id NodeID, prop PropID, val style.Vec2)
	SetInsets(id NodeID, prop PropID, val style.Insets)
	SetLayout(id NodeID, spec style.LayoutSpec)
	SetClasses(id NodeID, base BaseThemeKind, classes []*style.Class)
	SetTestID(id NodeID, testID string)

	// Open structured property & event channels
	SetCustomProp(id NodeID, prop PropID, val any)
	BindEvent(id NodeID, ev EventID, handler any)

	// Imperative capabilities, layout measurement, FocusTrap, IME guard & C++ Tween transitions
	Focus(id NodeID)
	ReleaseFocus(id NodeID)
	HasFocus(id NodeID) bool
	FocusablesIn(root NodeID) []Focusable
	InitialFocusIn(root NodeID) Focusable
	SetInert(id NodeID, inert bool)
	ScrollTo(id NodeID, x, y int)
	ScrollOffset(id NodeID) (x, y int)
	GlobalRect(id NodeID) style.Rect
	CombinedMinSize(id NodeID) style.Vec2
	ViewportRect() style.Rect
	SetGlobalPosition(id NodeID, pos style.Vec2)
	HasIMEComposition(id NodeID) bool
	StartTransition(id NodeID, dir anim.Direction, spec anim.TransitionSpec, onDone func()) (cancel func())
	StartTween(id NodeID, tw anim.Tween, onDone func()) (cancel func())
}
