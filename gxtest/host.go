package gxtest

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

const (
	// DefaultViewportWidth is the default simulated viewport width in pixels when HostOptions.Viewport is zero.
	DefaultViewportWidth float32 = 1280
	// DefaultViewportHeight is the default simulated viewport height in pixels when HostOptions.Viewport is zero.
	DefaultViewportHeight float32 = 720
	// DefaultNodeMinWidth is the fallback CombinedMinSize width assigned to newly created controls.
	DefaultNodeMinWidth float32 = 80
	// DefaultNodeMinHeight is the fallback CombinedMinSize height assigned to newly created controls.
	DefaultNodeMinHeight float32 = 28
)

// HostOptions configures deterministic geometry and runtime options for a pure-Go test Host or App.
type HostOptions struct {
	Viewport          style.Rect
	DefaultMinSize    style.Vec2
	RootScale         style.Vec2
	ExtraPortalLayers []string
	Runtime           *signals.Runtime
	Bindings          []runtime.Binding
}

type scheduledAnim struct {
	id         runtime.NodeID
	dir        anim.Direction
	isTween    bool
	infinite   bool
	channel    string
	dueAt      time.Duration
	cancelled  bool
	applyFinal func()
	onDone     func()
}

var (
	_ runtime.Host          = (*Host)(nil)
	_ runtime.LayoutFlusher = (*Host)(nil)
)

// Host implements runtime.Host deterministically in pure Go memory.
type Host struct {
	nextID          runtime.NodeID
	containerCount  int
	rootID          runtime.NodeID
	overlayID       runtime.NodeID
	extraLayers     map[string]runtime.NodeID
	extraLayerOrder []string
	focusedID       runtime.NodeID
	viewport        style.Rect
	defaultMinSize  style.Vec2
	rootScale       style.Vec2
	nodes           map[runtime.NodeID]*MockNode
	byTestID        map[string]runtime.NodeID
	now             time.Duration
	anims           []*scheduledAnim
	keyConsumed     [8]bool
	keyDepth        uint8
	onUnhandledKey  func(schema.KeyEvent) bool

	CreateCount    int
	FreeCount      int
	MoveCount      int
	PropWriteCount int

	// Optional instrumentation hooks for ordering assertions in kernel tests.
	OnSetVisible func(id runtime.NodeID, visible bool)
	OnPropWrite  func(id runtime.NodeID, prop runtime.PropID)
}

// NewHost creates a headless Host with default 1280x720 viewport and pre-allocated RootID and OverlayID containers.
func NewHost() *Host {
	return NewHostWithOptions(HostOptions{})
}

// NewHostWithOptions creates a headless Host configured with opts (defaulting Viewport to 1280x720 when zero).
func NewHostWithOptions(opts HostOptions) *Host {
	vp := opts.Viewport
	if vp.Size.X <= 0 || vp.Size.Y <= 0 {
		vp = style.Rect{
			Pos:  vp.Pos,
			Size: style.V2(DefaultViewportWidth, DefaultViewportHeight),
		}
	}
	minSz := opts.DefaultMinSize
	if minSz.X <= 0 && minSz.Y <= 0 {
		minSz = style.V2(DefaultNodeMinWidth, DefaultNodeMinHeight)
	}
	rootScale := opts.RootScale
	if rootScale.X <= 0 {
		rootScale.X = 1
	}
	if rootScale.Y <= 0 {
		rootScale.Y = 1
	}
	h := &Host{
		viewport:       vp,
		defaultMinSize: minSz,
		rootScale:      rootScale,
		nodes:          make(map[runtime.NodeID]*MockNode, 64),
		byTestID:       make(map[string]runtime.NodeID, 16),
	}
	h.rootID = h.allocContainer("Root")
	for _, rawName := range opts.ExtraPortalLayers {
		name := strings.TrimSpace(rawName)
		if name == "" || isReservedPortalLayerName(name) {
			continue
		}
		if _, dup := h.extraLayers[name]; dup {
			continue
		}
		if h.extraLayers == nil {
			h.extraLayers = make(map[string]runtime.NodeID, len(opts.ExtraPortalLayers))
		}
		h.extraLayers[name] = h.allocContainer("GXLayer_" + name)
		h.extraLayerOrder = append(h.extraLayerOrder, name)
	}
	h.overlayID = h.allocContainer("OverlayRoot")
	return h
}

func isReservedPortalLayerName(name string) bool {
	switch name {
	case "overlay", "modal", "popover", "tooltip", "toast":
		return true
	default:
		return false
	}
}

func (h *Host) allocContainer(name string) runtime.NodeID {
	h.nextID++
	h.containerCount++
	id := h.nextID
	h.nodes[id] = &MockNode{
		ID:       id,
		Widget:   runtime.WidgetDesc{Name: name},
		Children: make(map[runtime.SubSlotID][]runtime.NodeID),
		Visible:  true,
		Rect:     h.viewport,
		Opacity:  1,
		Scale:    style.V2(1, 1),
	}
	return id
}

func (h *Host) RootID() runtime.NodeID    { return h.rootID }
func (h *Host) OverlayID() runtime.NodeID { return h.overlayID }
func (h *Host) FocusedID() runtime.NodeID { return h.focusedID }

// PortalLayerID returns the container NodeID registered for a named portal layer.
func (h *Host) PortalLayerID(name string) (runtime.NodeID, bool) {
	if id, ok := h.extraLayers[name]; ok && id != 0 {
		return id, true
	}
	if isReservedPortalLayerName(name) && h.overlayID != 0 {
		return h.overlayID, true
	}
	return 0, false
}

// ExtraPortalLayers returns the ordered custom portal layer names configured via HostOptions.ExtraPortalLayers.
func (h *Host) ExtraPortalLayers() []string {
	if len(h.extraLayerOrder) == 0 {
		return nil
	}
	cp := make([]string, len(h.extraLayerOrder))
	copy(cp, h.extraLayerOrder)
	return cp
}

// ExtraPortalLayerIDs returns the ordered container NodeIDs for custom portal layers.
func (h *Host) ExtraPortalLayerIDs() []runtime.NodeID {
	if len(h.extraLayerOrder) == 0 {
		return nil
	}
	out := make([]runtime.NodeID, 0, len(h.extraLayerOrder))
	for _, name := range h.extraLayerOrder {
		out = append(out, h.extraLayers[name])
	}
	return out
}

// RootScale returns the simulated root canvas scale factor (defaults to 1, 1).
func (h *Host) RootScale() style.Vec2 { return h.rootScale }

// SetRootScale updates the simulated root canvas scale factor used by GlobalMinSize.
func (h *Host) SetRootScale(scale style.Vec2) {
	if scale.X <= 0 {
		scale.X = 1
	}
	if scale.Y <= 0 {
		scale.Y = 1
	}
	h.rootScale = scale
}

// ViewportRect returns the current simulated viewport rectangle.
func (h *Host) ViewportRect() style.Rect { return h.viewport }

// SetViewportRect updates the simulated viewport rectangle (for testing edge-collision popup auto-flip).
func (h *Host) SetViewportRect(r style.Rect) {
	h.viewport = r
	if root := h.nodes[h.rootID]; root != nil {
		root.Rect = r
	}
	for _, id := range h.extraLayers {
		if layer := h.nodes[id]; layer != nil {
			layer.Rect = r
		}
	}
	if ov := h.nodes[h.overlayID]; ov != nil {
		ov.Rect = r
	}
}

// LiveNodes returns the number of non-root allocated nodes still alive (must return 0 after RootRef.Destroy()).
func (h *Host) LiveNodes() int {
	n := len(h.nodes) - h.containerCount
	if n < 0 {
		return 0
	}
	return n
}

func (h *Host) Node(id runtime.NodeID) *MockNode { return h.nodes[id] }

func (h *Host) ChildrenOf(parent runtime.NodeID, sub ...runtime.SubSlotID) []runtime.NodeID {
	slot := runtime.SubSlotDefault
	if len(sub) > 0 {
		slot = sub[0]
	}
	n := h.nodes[parent]
	if n == nil {
		return nil
	}
	return n.Children[slot]
}

func (h *Host) FindByTestID(testID string) (runtime.NodeID, bool) {
	id, ok := h.byTestID[testID]
	if !ok {
		return 0, false
	}
	if _, alive := h.nodes[id]; !alive {
		return 0, false
	}
	return id, true
}

func (h *Host) MustFind(testID string) runtime.NodeID {
	id, ok := h.FindByTestID(testID)
	if !ok {
		panic(fmt.Sprintf("gxtest: node with testID %q not found", testID))
	}
	return id
}

func (h *Host) CreateNode(w runtime.WidgetDesc) runtime.NodeID {
	h.nextID++
	id := h.nextID
	h.CreateCount++
	minSz := h.defaultMinSize
	if w.Name == schema.Control.Name || w.Name == schema.Margin.Name {
		minSz = style.Vec2{}
	}
	h.nodes[id] = &MockNode{
		ID:       id,
		Widget:   w,
		Children: make(map[runtime.SubSlotID][]runtime.NodeID),
		Visible:  true,
		Bools:    make(map[runtime.PropID]bool),
		Ints:     make(map[runtime.PropID]int),
		Floats:   make(map[runtime.PropID]float64),
		Strings:  make(map[runtime.PropID]string),
		Colors:   make(map[runtime.PropID]style.RGBA),
		Vec2s:    make(map[runtime.PropID]style.Vec2),
		Insets:   make(map[runtime.PropID]style.Insets),
		Customs:  make(map[runtime.PropID]any),
		Events:   make(map[runtime.EventID][]any),
		MinSize:  minSz,
		Opacity:  1,
		Scale:    style.V2(1, 1),
	}
	return id
}

func (h *Host) AddChild(parent, child runtime.NodeID, subSlot runtime.SubSlotID, index int) {
	p := h.nodes[parent]
	c := h.nodes[child]
	if p == nil || c == nil {
		return
	}
	c.Parent = parent
	c.SubSlot = subSlot
	list := p.Children[subSlot]
	if index < 0 || index >= len(list) {
		p.Children[subSlot] = append(list, child)
		return
	}
	list = append(list, 0)
	copy(list[index+1:], list[index:])
	list[index] = child
	p.Children[subSlot] = list
}

func (h *Host) MoveChild(parent, child runtime.NodeID, subSlot runtime.SubSlotID, toIndex int) {
	p := h.nodes[parent]
	if p == nil {
		return
	}
	list := p.Children[subSlot]
	cur := -1
	for i, id := range list {
		if id == child {
			cur = i
			break
		}
	}
	if cur < 0 {
		return
	}
	if toIndex < 0 {
		toIndex = 0
	}
	if toIndex >= len(list) {
		toIndex = len(list) - 1
	}
	if cur == toIndex {
		return
	}
	h.MoveCount++
	if cur < toIndex {
		copy(list[cur:toIndex], list[cur+1:toIndex+1])
	} else {
		copy(list[toIndex+1:cur+1], list[toIndex:cur])
	}
	list[toIndex] = child
}

func (h *Host) Reparent(child, newParent runtime.NodeID, subSlot runtime.SubSlotID, toIndex int) {
	c := h.nodes[child]
	if c == nil {
		return
	}
	if oldP := h.nodes[c.Parent]; oldP != nil {
		list := oldP.Children[c.SubSlot]
		for i, id := range list {
			if id == child {
				oldP.Children[c.SubSlot] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	h.AddChild(newParent, child, subSlot, toIndex)
}

func (h *Host) RemoveAndFree(parent, child runtime.NodeID, subSlot runtime.SubSlotID) {
	if p := h.nodes[parent]; p != nil {
		list := p.Children[subSlot]
		for i, id := range list {
			if id == child {
				p.Children[subSlot] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	h.freeSubtree(child)
}

func (h *Host) freeSubtree(id runtime.NodeID) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	for _, list := range n.Children {
		cp := append([]runtime.NodeID(nil), list...)
		for _, ch := range cp {
			h.freeSubtree(ch)
		}
	}
	if n.TestID != "" && h.byTestID[n.TestID] == id {
		delete(h.byTestID, n.TestID)
	}
	if h.focusedID == id {
		h.focusedID = 0
	}
	for _, a := range h.anims {
		if a != nil && a.id == id {
			a.cancelled = true
		}
	}
	delete(h.nodes, id)
	h.FreeCount++
}

func (h *Host) SetVisible(id runtime.NodeID, visible bool) {
	if n := h.nodes[id]; n != nil {
		n.Visible = visible
		if !visible && h.isDescendantOrSelf(h.focusedID, id) {
			h.ReleaseFocus(h.focusedID)
		}
		if h.OnSetVisible != nil {
			h.OnSetVisible(id, visible)
		}
	}
}

// SetInert marks id's subtree inert (1:1 with Godot 4.8 FocusBehaviorDisabled),
// releasing focus immediately if a node inside id currently holds focus.
func (h *Host) SetInert(id runtime.NodeID, inert bool) {
	n := h.nodes[id]
	if n == nil || n.Inert == inert {
		return
	}
	n.Inert = inert
	if inert && h.isDescendantOrSelf(h.focusedID, id) {
		h.ReleaseFocus(h.focusedID)
	}
}

func (h *Host) isDescendantOrSelf(id, ancestor runtime.NodeID) bool {
	if id == 0 || ancestor == 0 {
		return false
	}
	for cur := id; cur != 0; {
		if cur == ancestor {
			return true
		}
		n := h.nodes[cur]
		if n == nil {
			return false
		}
		cur = n.Parent
	}
	return false
}

func (h *Host) canReceiveFocus(id runtime.NodeID) bool {
	if id == 0 {
		return false
	}
	n := h.nodes[id]
	if n == nil || h.isLeavingNode(id) {
		return false
	}
	for cur := id; cur != 0; {
		cn := h.nodes[cur]
		if cn == nil || !cn.Visible || cn.Inert || cn.Bools[schema.PropDisabled.ID] {
			return false
		}
		cur = cn.Parent
	}
	return true
}

func (h *Host) isLeavingNode(id runtime.NodeID) bool {
	for _, a := range h.anims {
		if a != nil && !a.cancelled && !a.isTween && a.dir == anim.Leave && a.id == id {
			return true
		}
	}
	return false
}

func defaultMockFocusMode(w runtime.WidgetDesc) style.FocusMode {
	if w.ID == schema.LinkButton.ID {
		return style.FocusNone
	}
	switch w.BaseTheme {
	case runtime.BaseButton, runtime.BaseCheckBox, runtime.BaseCheckButton,
		runtime.BaseTabBar, runtime.BaseFoldable, runtime.BaseSpinBox,
		runtime.BaseSlider, runtime.BaseLineEdit, runtime.BaseTextEdit,
		runtime.BaseOptionButton, runtime.BaseTree, runtime.BaseItemList:
		return style.FocusAll
	default:
		return style.FocusNone
	}
}

func (h *Host) effectiveFocusMode(n *MockNode) style.FocusMode {
	if n == nil {
		return style.FocusNone
	}
	if (n.Layout.Mask & style.LayoutHasFocusMode) != 0 {
		return n.Layout.FocusMode
	}
	return defaultMockFocusMode(n.Widget)
}

func (h *Host) orderedChildren(n *MockNode) []runtime.NodeID {
	if n == nil || len(n.Children) == 0 {
		return nil
	}
	var out []runtime.NodeID
	for _, sub := range []runtime.SubSlotID{runtime.SubSlotHeader, runtime.SubSlotDefault, runtime.SubSlotSecond} {
		out = append(out, n.Children[sub]...)
	}
	return out
}

// FocusablesIn returns all visible, enabled, non-inert keyboard-tabbable (FocusAll)
// controls inside root's subtree in pre-order (1:1 with Godot Host.FocusablesIn).
func (h *Host) FocusablesIn(root runtime.NodeID) []runtime.Focusable {
	rn := h.nodes[root]
	if rn == nil || !h.canReceiveFocus(root) {
		return nil
	}
	var out []runtime.Focusable
	var walk func(id runtime.NodeID)
	walk = func(id runtime.NodeID) {
		n := h.nodes[id]
		if n == nil || !n.Visible || n.Inert || n.Bools[schema.PropDisabled.ID] || h.isLeavingNode(id) {
			return
		}
		if h.effectiveFocusMode(n) == style.FocusAll {
			out = append(out, runtime.NewControlHandle(h, id))
		}
		for _, ch := range h.orderedChildren(n) {
			walk(ch)
		}
	}
	walk(root)
	return out
}

// InitialFocusIn resolves the initial focus target inside root: first visible enabled
// descendant with PropAutoFocus, otherwise first FocusablesIn(root), otherwise root.
func (h *Host) InitialFocusIn(root runtime.NodeID) runtime.Focusable {
	rn := h.nodes[root]
	if rn == nil || !h.canReceiveFocus(root) {
		return nil
	}
	var findAuto func(id runtime.NodeID) runtime.NodeID
	findAuto = func(id runtime.NodeID) runtime.NodeID {
		n := h.nodes[id]
		if n == nil || !n.Visible || n.Inert || n.Bools[schema.PropDisabled.ID] || h.isLeavingNode(id) {
			return 0
		}
		if n.Bools[schema.PropAutoFocus.ID] {
			return id
		}
		for _, ch := range h.orderedChildren(n) {
			if found := findAuto(ch); found != 0 {
				return found
			}
		}
		return 0
	}
	if autoID := findAuto(root); autoID != 0 {
		return runtime.NewControlHandle(h, autoID)
	}
	if list := h.FocusablesIn(root); len(list) > 0 {
		return list[0]
	}
	return runtime.NewControlHandle(h, root)
}

func (h *Host) IsTyping() bool {
	if h.focusedID == 0 {
		return false
	}
	n := h.nodes[h.focusedID]
	if n == nil {
		return false
	}
	switch n.Widget.BaseTheme {
	case runtime.BaseLineEdit, runtime.BaseTextEdit, runtime.BaseSpinBox:
		return true
	default:
		return false
	}
}

// ContainsNode reports whether target is root or a live descendant of root.
func (h *Host) ContainsNode(root, target runtime.NodeID) bool {
	return h.isDescendantOrSelf(target, root)
}

// WalkNodesIn visits live NodeIDs inside root's subtree in pre-order.
func (h *Host) WalkNodesIn(root runtime.NodeID, visit func(runtime.NodeID)) {
	if visit == nil {
		return
	}
	var walk func(id runtime.NodeID)
	walk = func(id runtime.NodeID) {
		n := h.nodes[id]
		if n == nil {
			return
		}
		visit(id)
		for _, ch := range h.orderedChildren(n) {
			walk(ch)
		}
	}
	walk(root)
}

func (h *Host) recordPropWrite(id runtime.NodeID, prop runtime.PropID) {
	h.PropWriteCount++
	if h.OnPropWrite != nil {
		h.OnPropWrite(id, prop)
	}
}

func (h *Host) SetBool(id runtime.NodeID, prop runtime.PropID, val bool) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Bools[prop] = val
		if prop == schema.PropDisabled.ID && val && h.isDescendantOrSelf(h.focusedID, id) {
			h.ReleaseFocus(h.focusedID)
		}
	}
}

func (h *Host) SetInt(id runtime.NodeID, prop runtime.PropID, val int) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Ints[prop] = val
		if prop == schema.PropScrollX.ID {
			n.ScrollX = val
		} else if prop == schema.PropScrollY.ID {
			n.ScrollY = val
		}
	}
}

func (h *Host) SetFloat(id runtime.NodeID, prop runtime.PropID, val float64) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Floats[prop] = val
		if prop == schema.PropRotation.ID {
			n.RotationRad = float32(val)
			n.RotationDeg = float32(val * 180.0 / math.Pi)
		}
	}
}

func (h *Host) SetString(id runtime.NodeID, prop runtime.PropID, val string) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Strings[prop] = val
	}
}

func (h *Host) SetColor(id runtime.NodeID, prop runtime.PropID, val style.RGBA) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Colors[prop] = val
	}
}

func (h *Host) SetVec2(id runtime.NodeID, prop runtime.PropID, val style.Vec2) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Vec2s[prop] = val
		switch prop {
		case schema.PropPos.ID:
			n.Rect.Pos = val
		case schema.PropSize.ID:
			n.Rect.Size = val
			n.MinSize = val
			n.ExplicitSize = true
		case schema.PropScale.ID:
			n.Scale = val
		case schema.PropPivot.ID:
			n.Pivot = val
		}
	}
}

func (h *Host) SetInsets(id runtime.NodeID, prop runtime.PropID, val style.Insets) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Insets[prop] = val
	}
}

func (h *Host) SetLayout(id runtime.NodeID, spec style.LayoutSpec) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Layout = n.Layout.Merge(spec)
		if (spec.Mask & style.LayoutHasMinSize) != 0 {
			if (spec.Mask & style.LayoutHasMinWidth) != 0 {
				n.MinSize.X = spec.MinSize.X
			}
			if (spec.Mask & style.LayoutHasMinHeight) != 0 {
				n.MinSize.Y = spec.MinSize.Y
			}
		}
	}
}

func (h *Host) SetClasses(id runtime.NodeID, base runtime.BaseThemeKind, classes []*style.Class) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.BaseTheme = base
		clear(n.Classes)
		n.Classes = append(n.Classes[:0], classes...)
	}
}

func (h *Host) SetTestID(id runtime.NodeID, testID string) {
	if n := h.nodes[id]; n != nil {
		n.TestID = testID
		if testID != "" {
			h.byTestID[testID] = id
		}
	}
}

func (h *Host) SetCustomProp(id runtime.NodeID, prop runtime.PropID, val any) {
	if n := h.nodes[id]; n != nil {
		h.recordPropWrite(id, prop)
		n.Customs[prop] = val
	}
}

func (h *Host) BindEvent(id runtime.NodeID, ev runtime.EventID, handler any) {
	if n := h.nodes[id]; n != nil && handler != nil {
		n.Events[ev] = append(n.Events[ev], handler)
	}
}

func (h *Host) HasFocus(id runtime.NodeID) bool { return h.focusedID == id && id != 0 }

func (h *Host) ScrollTo(id runtime.NodeID, x, y int) {
	if n := h.nodes[id]; n != nil {
		n.ScrollX = x
		n.ScrollY = y
	}
}

func (h *Host) ScrollOffset(id runtime.NodeID) (int, int) {
	if n := h.nodes[id]; n != nil {
		return n.ScrollX, n.ScrollY
	}
	return 0, 0
}

func (h *Host) GlobalRect(id runtime.NodeID) style.Rect {
	return h.nodes[id].EffectiveRect()
}

func (h *Host) CombinedMinSize(id runtime.NodeID) style.Vec2 {
	if n := h.nodes[id]; n != nil {
		return n.MinSize
	}
	return style.Vec2{}
}

// GlobalMinSize returns node id's CombinedMinSize multiplied by the simulated root canvas scale.
func (h *Host) GlobalMinSize(id runtime.NodeID) style.Vec2 {
	ms := h.CombinedMinSize(id)
	return style.V2(ms.X*h.rootScale.X, ms.Y*h.rootScale.Y)
}

// FlushLayout propagates intrinsic multi-line text and explicit child MinSizes
// bottom-up across simulated containers before AfterRender EarlyRead executes.
func (h *Host) FlushLayout() {
	if h.rootID != 0 {
		h.measureMockSubtree(h.rootID)
	}
	for _, name := range h.extraLayerOrder {
		if id := h.extraLayers[name]; id != 0 {
			h.measureMockSubtree(id)
		}
	}
	if h.overlayID != 0 {
		h.measureMockSubtree(h.overlayID)
	}
}

func (h *Host) measureMockSubtree(id runtime.NodeID) (style.Vec2, bool) {
	n := h.nodes[id]
	if n == nil || !n.Visible {
		return style.Vec2{}, false
	}
	if n.ExplicitSize {
		return n.MinSize, true
	}

	applyLayoutMinFloor := func(sz style.Vec2) (style.Vec2, bool) {
		hasFloor := false
		if (n.Layout.Mask & style.LayoutHasMinWidth) != 0 {
			if n.Layout.MinSize.X > sz.X {
				sz.X = n.Layout.MinSize.X
			}
			hasFloor = true
		}
		if (n.Layout.Mask & style.LayoutHasMinHeight) != 0 {
			if n.Layout.MinSize.Y > sz.Y {
				sz.Y = n.Layout.MinSize.Y
			}
			hasFloor = true
		}
		return sz, hasFloor
	}

	if n.Widget.Name == "Root" || n.Widget.Name == "OverlayRoot" || strings.HasPrefix(n.Widget.Name, "GXLayer_") || n.Widget.Name == schema.Control.Name {
		for _, list := range n.Children {
			for _, ch := range list {
				h.measureMockSubtree(ch)
			}
		}
		sz, hasFloor := applyLayoutMinFloor(style.Vec2{})
		if n.Widget.Name == schema.Control.Name {
			n.MinSize = sz
		}
		return sz, hasFloor
	}

	switch n.Widget.Name {
	case schema.Label.Name, schema.RichText.Name:
		txt := n.Text()
		if strings.Contains(txt, "\n") {
			lines := float32(strings.Count(txt, "\n") + 1)
			sz, _ := applyLayoutMinFloor(style.V2(h.defaultMinSize.X, lines*h.defaultMinSize.Y))
			n.MinSize = sz
			return sz, true
		}
		sz, hasFloor := applyLayoutMinFloor(h.defaultMinSize)
		n.MinSize = sz
		return sz, hasFloor

	case schema.Panel.Name, schema.Margin.Name, schema.VBox.Name, schema.HBox.Name:
		var (
			anyChildMeasured bool
			visCount         int
			sumX, sumY       float32
			maxX, maxY       float32
		)
		for _, list := range n.Children {
			for _, ch := range list {
				csz, cm := h.measureMockSubtree(ch)
				cn := h.nodes[ch]
				if cn == nil || !cn.Visible {
					continue
				}
				visCount++
				if cm {
					anyChildMeasured = true
				}
				sumX += csz.X
				sumY += csz.Y
				if csz.X > maxX {
					maxX = csz.X
				}
				if csz.Y > maxY {
					maxY = csz.Y
				}
			}
		}
		baseFallback := h.defaultMinSize
		if n.Widget.Name == schema.Margin.Name {
			baseFallback = style.Vec2{}
		}
		if !anyChildMeasured {
			sz, hasFloor := applyLayoutMinFloor(baseFallback)
			n.MinSize = sz
			return sz, hasFloor
		}

		gap := float32(n.Ints[schema.PropGap.ID])
		var vis style.VisualStyle
		for _, cls := range n.Classes {
			if cls != nil {
				vis = vis.Merge(cls.Base())
			}
		}
		if (vis.Mask&style.VisHasGap) != 0 && gap == 0 {
			gap = float32(vis.Gap)
		}
		padX := float32(vis.Padding.Left + vis.Padding.Right + n.Insets[schema.PropMargins.ID].Left + n.Insets[schema.PropMargins.ID].Right)
		padY := float32(vis.Padding.Top + vis.Padding.Bottom + n.Insets[schema.PropMargins.ID].Top + n.Insets[schema.PropMargins.ID].Bottom)

		var agg style.Vec2
		switch n.Widget.Name {
		case schema.VBox.Name:
			extra := float32(0)
			if visCount > 1 {
				extra = gap * float32(visCount-1)
			}
			agg = style.V2(maxX+padX, sumY+extra+padY)
		case schema.HBox.Name:
			extra := float32(0)
			if visCount > 1 {
				extra = gap * float32(visCount-1)
			}
			agg = style.V2(sumX+extra+padX, maxY+padY)
		default:
			agg = style.V2(maxX+padX, maxY+padY)
		}
		agg, _ = applyLayoutMinFloor(agg)
		n.MinSize = agg
		return agg, true
	}

	for _, list := range n.Children {
		for _, ch := range list {
			h.measureMockSubtree(ch)
		}
	}
	sz, hasFloor := applyLayoutMinFloor(n.MinSize)
	n.MinSize = sz
	return sz, hasFloor
}

// SetGlobalPosition updates the node's global position so GlobalRect(id) reflects
// floating popup placement solved by headless.BindPopupAnchor / PositionMeasurableNow.
func (h *Host) SetGlobalPosition(id runtime.NodeID, pos style.Vec2) {
	if n := h.nodes[id]; n != nil {
		n.Rect.Pos = pos
	}
}

// SetMockGeometry assigns both the node's explicit global Rect and CombinedMinSize.
func (h *Host) SetMockGeometry(id runtime.NodeID, rect style.Rect, minSize style.Vec2) {
	if n := h.nodes[id]; n != nil {
		n.Rect = rect
		n.MinSize = minSize
		n.ExplicitSize = true
	}
}

func (h *Host) HasIMEComposition(id runtime.NodeID) bool {
	if n := h.nodes[id]; n != nil {
		return n.IMEActive
	}
	return false
}

func (h *Host) StartTransition(id runtime.NodeID, dir anim.Direction, spec anim.TransitionSpec, onDone func()) func() {
	if spec.IsZero() {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	sa := &scheduledAnim{
		id:     id,
		dir:    dir,
		dueAt:  h.now + spec.TotalDuration(),
		onDone: onDone,
	}
	h.anims = append(h.anims, sa)
	return func() {
		sa.cancelled = true
	}
}

func (h *Host) StartTween(id runtime.NodeID, tw anim.Tween, onDone func()) func() {
	if _, alive := h.nodes[id]; !alive || tw.IsZero() {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	ch := tw.Channel()
	if ch != "" {
		for _, a := range h.anims {
			if a != nil && !a.cancelled && a.isTween && a.id == id &&
				(ch == "*" || a.channel == "*" || a.channel == ch) {
				a.cancelled = true
			}
		}
	}
	if !tw.IsInfinite() && tw.TotalDuration() <= 0 {
		h.applyTweenFinal(id, tw)
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	// Apply explicit From starting state immediately so pre-completion assertions see From values.
	h.applyTweenFrom(id, tw)
	sa := &scheduledAnim{
		id:         id,
		isTween:    true,
		infinite:   tw.IsInfinite(),
		channel:    ch,
		dueAt:      h.now + tw.TotalDuration(),
		applyFinal: func() { h.applyTweenFinal(id, tw) },
		onDone:     onDone,
	}
	h.anims = append(h.anims, sa)
	return func() {
		sa.cancelled = true
	}
}

func (h *Host) applyTweenFrom(id runtime.NodeID, tw anim.Tween) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	for _, s := range tw.Steps() {
		if s.Kind == anim.StepSubtween {
			h.applyTweenFrom(id, s.Sub)
			continue
		}
		if s.Kind != anim.StepProperty || !s.HasFrom {
			continue
		}
		switch s.Target {
		case anim.TargetOpacity:
			n.Opacity = float32(s.FloatFrom)
		case anim.TargetModulate:
			n.Colors[schema.PropModulate.ID] = s.ColorFrom
			n.Opacity = float32(s.ColorFrom.A) / 255.0
		case anim.TargetColor:
			n.Colors[schema.PropColor.ID] = s.ColorFrom
		case anim.TargetScale:
			n.Scale = s.Vec2From
			n.Vec2s[schema.PropScale.ID] = s.Vec2From
		case anim.TargetPosition:
			n.Rect.Pos = s.Vec2From
			n.Vec2s[schema.PropPos.ID] = s.Vec2From
		case anim.TargetSize:
			n.Rect.Size = s.Vec2From
			n.MinSize = s.Vec2From
			n.ExplicitSize = true
			n.Vec2s[schema.PropSize.ID] = s.Vec2From
		case anim.TargetRotationDeg:
			n.RotationDeg = float32(s.FloatFrom)
		case anim.TargetMinSize:
			n.MinSize = s.Vec2From
		case anim.TargetMinWidth:
			n.MinSize.X = float32(s.FloatFrom)
		case anim.TargetMinHeight:
			n.MinSize.Y = float32(s.FloatFrom)
		case anim.TargetValue:
			n.Floats[schema.PropValue.ID] = s.FloatFrom
		case anim.TargetRatio:
			n.Floats[schema.PropRatio.ID] = s.FloatFrom
		case anim.TargetSplitOffset:
			n.Ints[schema.PropSplitOffset.ID] = s.IntFrom
		case anim.TargetScrollX:
			n.Ints[schema.PropScrollX.ID] = s.IntFrom
			n.ScrollX = s.IntFrom
		case anim.TargetScrollY:
			n.Ints[schema.PropScrollY.ID] = s.IntFrom
			n.ScrollY = s.IntFrom
		case anim.TargetRawProperty:
			if n.TweenProps == nil {
				n.TweenProps = make(map[string]any)
			}
			n.TweenProps[s.Path] = s.RawFrom
		}
	}
}

func (h *Host) applyTweenFinal(id runtime.NodeID, tw anim.Tween) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	reps := 1
	if tw.LoopCount() > 1 {
		reps = tw.LoopCount()
	}
	for rep := 0; rep < reps; rep++ {
		for _, s := range tw.Steps() {
			switch s.Kind {
			case anim.StepSubtween:
				h.applyTweenFinal(id, s.Sub)
			case anim.StepProperty:
				switch s.Target {
				case anim.TargetOpacity:
					if s.Relative {
						n.Opacity += float32(s.FloatTo)
					} else {
						n.Opacity = float32(s.FloatTo)
					}
				case anim.TargetModulate:
					h.recordPropWrite(id, schema.PropModulate.ID)
					n.Colors[schema.PropModulate.ID] = s.ColorTo
					n.Opacity = float32(s.ColorTo.A) / 255.0
				case anim.TargetColor:
					h.recordPropWrite(id, schema.PropColor.ID)
					n.Colors[schema.PropColor.ID] = s.ColorTo
				case anim.TargetScale:
					if s.Relative {
						n.Scale = style.V2(n.Scale.X+s.Vec2To.X, n.Scale.Y+s.Vec2To.Y)
					} else {
						n.Scale = s.Vec2To
					}
					n.Vec2s[schema.PropScale.ID] = n.Scale
				case anim.TargetPosition:
					if s.Relative {
						n.Rect.Pos = style.V2(n.Rect.Pos.X+s.Vec2To.X, n.Rect.Pos.Y+s.Vec2To.Y)
					} else {
						n.Rect.Pos = s.Vec2To
					}
					n.Vec2s[schema.PropPos.ID] = n.Rect.Pos
				case anim.TargetSize:
					if s.Relative {
						n.Rect.Size = style.V2(n.Rect.Size.X+s.Vec2To.X, n.Rect.Size.Y+s.Vec2To.Y)
					} else {
						n.Rect.Size = s.Vec2To
					}
					n.MinSize = n.Rect.Size
					n.ExplicitSize = true
					n.Vec2s[schema.PropSize.ID] = n.Rect.Size
				case anim.TargetRotationDeg:
					if s.Relative {
						n.RotationDeg += float32(s.FloatTo)
					} else {
						n.RotationDeg = float32(s.FloatTo)
					}
				case anim.TargetMinSize:
					n.MinSize = s.Vec2To
				case anim.TargetMinWidth:
					n.MinSize.X = float32(s.FloatTo)
				case anim.TargetMinHeight:
					n.MinSize.Y = float32(s.FloatTo)
				case anim.TargetValue:
					h.recordPropWrite(id, schema.PropValue.ID)
					n.Floats[schema.PropValue.ID] = s.FloatTo
				case anim.TargetRatio:
					h.recordPropWrite(id, schema.PropRatio.ID)
					n.Floats[schema.PropRatio.ID] = s.FloatTo
				case anim.TargetSplitOffset:
					h.recordPropWrite(id, schema.PropSplitOffset.ID)
					n.Ints[schema.PropSplitOffset.ID] = s.IntTo
				case anim.TargetScrollX:
					h.recordPropWrite(id, schema.PropScrollX.ID)
					n.Ints[schema.PropScrollX.ID] = s.IntTo
					n.ScrollX = s.IntTo
				case anim.TargetScrollY:
					h.recordPropWrite(id, schema.PropScrollY.ID)
					n.Ints[schema.PropScrollY.ID] = s.IntTo
					n.ScrollY = s.IntTo
				case anim.TargetRawProperty:
					if n.TweenProps == nil {
						n.TweenProps = make(map[string]any)
					}
					n.TweenProps[s.Path] = s.RawTo
				}
			}
		}
	}
}

// Animating reports whether any transition or tween is currently active in the simulated clock.
func (h *Host) Animating() bool {
	for _, a := range h.anims {
		if a != nil && !a.cancelled {
			return true
		}
	}
	return false
}

// AdvanceClock advances the simulated transition clock by dt and completes any due animations.
func (h *Host) AdvanceClock(dt time.Duration) {
	if dt <= 0 {
		return
	}
	h.now += dt
	for i := 0; i < len(h.anims); i++ {
		a := h.anims[i]
		if a == nil || a.cancelled || a.infinite {
			continue
		}
		if a.dueAt <= h.now {
			a.cancelled = true
			if a.applyFinal != nil {
				a.applyFinal()
			}
			if a.onDone != nil {
				a.onDone()
			}
		}
	}
	kept := h.anims[:0]
	for _, a := range h.anims {
		if a != nil && !a.cancelled {
			kept = append(kept, a)
		}
	}
	h.anims = kept
}

// TextOf returns the plain-text content of node id.
func (h *Host) TextOf(id runtime.NodeID) string {
	return h.nodes[id].Text()
}

// TooltipOf returns the tooltip string applied to node id.
func (h *Host) TooltipOf(id runtime.NodeID) string {
	return h.nodes[id].Tooltip()
}

// DumpScene formats the live physical widget hierarchy under RootID, any ExtraPortalLayers, and OverlayID.
func (h *Host) DumpScene() string {
	var sb strings.Builder
	h.dumpNode(&sb, h.rootID, "", true, true)
	for _, name := range h.extraLayerOrder {
		id := h.extraLayers[name]
		if len(h.ChildrenOf(id)) > 0 {
			h.dumpNode(&sb, id, "", true, true)
		}
	}
	if len(h.ChildrenOf(h.overlayID)) > 0 {
		h.dumpNode(&sb, h.overlayID, "", true, true)
	}
	return sb.String()
}

func (h *Host) dumpNode(sb *strings.Builder, id runtime.NodeID, prefix string, isLast, isRoot bool) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	conn := ""
	nextPref := prefix
	if !isRoot {
		if isLast {
			conn = "└─ "
			nextPref = prefix + "   "
		} else {
			conn = "├─ "
			nextPref = prefix + "│  "
		}
	}
	vis := ""
	if !n.Visible {
		vis = " [hidden]"
	}
	tid := ""
	if n.TestID != "" {
		tid = " #" + n.TestID
	}
	txt := h.TextOf(id)
	if txt != "" {
		txt = fmt.Sprintf(" %q", txt)
	}
	fmt.Fprintf(sb, "%s%s%s%s%s%s\n", prefix, conn, n.Widget.Name, tid, txt, vis)
	kids := n.Children[runtime.SubSlotDefault]
	for i, ch := range kids {
		h.dumpNode(sb, ch, nextPref, i == len(kids)-1, false)
	}
}
