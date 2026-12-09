package godot

import (
	"sync"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/ButtonGroup"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/FoldableContainer"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/ScrollContainer"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Rect2"
	"graphics.gd/variant/Vector2"
)

const (
	slotIndexBits = 20
	slotIndexMask = (1 << slotIndexBits) - 1
	slotGenMask   = (1 << (32 - slotIndexBits)) - 1
)

func packNodeID(idx uint32, gen uint16) rt.NodeID {
	return rt.NodeID((uint32(gen)&slotGenMask)<<slotIndexBits | (idx & slotIndexMask))
}

func unpackNodeID(id rt.NodeID) (idx uint32, gen uint16) {
	v := uint32(id)
	return v & slotIndexMask, uint16((v >> slotIndexBits) & slotGenMask)
}

// CustomWidgetInstance wraps a custom Godot Control registered via DefineControl
// (such as a custom _Draw sparkline, shader canvas, or 3D SubViewport preview).
type CustomWidgetInstance struct {
	Node         Node.Instance
	SetCustom    func(prop rt.PropID, val any)
	BindCustomEv func(ev rt.EventID, handler any)
	Destroy      func()
}

// CustomWidgetFactory instantiates a CustomWidgetInstance for a registered WidgetDesc.
type CustomWidgetFactory func() CustomWidgetInstance

var (
	customMu       sync.RWMutex
	customRegistry = make(map[rt.WidgetID]CustomWidgetFactory)
)

// DefineControl registers a custom Godot Control factory into gx/rt's open widget
// registry so custom widgets can be mounted seamlessly in both pure-Go and .gx views.
func DefineControl(name string, baseTheme rt.BaseThemeKind, factory CustomWidgetFactory) rt.WidgetDesc {
	desc := rt.RegisterWidget(name, baseTheme)
	if factory != nil {
		customMu.Lock()
		customRegistry[desc.ID] = factory
		customMu.Unlock()
	}
	return desc
}

type godotSlot struct {
	gen         uint16
	alive       bool
	external    bool
	titleBar    bool
	widget      rt.WidgetDesc
	node        Node.Instance
	ctrl        Control.Instance
	box         *trampolineBox
	tree        *treeState
	custom      CustomWidgetInstance
	testID      string
	cancelTween func()
}

type namedButtonGroup struct {
	name  string
	group ButtonGroup.Instance
}

// HostOptions configures a Godot 4.7 Host.
type HostOptions struct {
	// BaseTheme optionally supplies an artist-authored .tres Theme upon which
	// ThemeCache builds TypeVariations and semantic token overrides.
	BaseTheme Theme.Instance
	// InitialTokens overrides the default DarkTokens palette.
	InitialTokens style.Tokens
	// ThemeCache allows sharing an existing ThemeCache across multiple Host instances.
	ThemeCache *ThemeCache
	// Textures resolves logical icon/image asset keys into Godot Texture2D instances.
	Textures TextureResolver
	// ReleaseButtonFocusOnClick defaults interactive non-text buttons to FocusNone
	// so mouse-clicking HUD buttons never traps Space/Enter gameplay keys.
	ReleaseButtonFocusOnClick bool
}

// Host implements rt.Host backed by real Godot 4.7 Nodes and Controls stored in
// a dense generational slot slice (zero Go pointer maps for Godot handles).
type Host struct {
	slots             []godotSlot
	freeList          []uint32
	liveCount         int
	themeCache        *ThemeCache
	textures          TextureResolver
	releaseBtnFocus   bool
	sceneShuttingDown bool
	buttonGroups      []namedButtonGroup
	byTestID          map[string]rt.NodeID
}

// NewHost creates a Godot 4.7 Host with generational slot pooling and a ThemeCache.
func NewHost(opts HostOptions) *Host {
	tc := opts.ThemeCache
	if tc == nil {
		tc = NewThemeCache(opts.BaseTheme, opts.InitialTokens)
	}
	return &Host{
		slots:           make([]godotSlot, 1, 128), // index 0 reserved for invalid NodeID(0)
		themeCache:      tc,
		textures:        opts.Textures,
		releaseBtnFocus: opts.ReleaseButtonFocusOnClick,
		byTestID:        make(map[string]rt.NodeID, 32),
	}
}

// ThemeCache returns the Host's shared ThemeCache.
func (h *Host) ThemeCache() *ThemeCache { return h.themeCache }

// LiveNodes returns the count of currently alive host-created Godot nodes.
func (h *Host) LiveNodes() int { return h.liveCount }

// SetTokens hot-swaps semantic design tokens across all cached StyleBox variations in place.
func (h *Host) SetTokens(tokens style.Tokens) {
	if h.themeCache != nil {
		h.themeCache.SetTokens(tokens)
	}
}

// FindByTestID resolves an alive NodeID by its testID attribute (used in Godot integration tests).
func (h *Host) FindByTestID(testID string) (rt.NodeID, bool) {
	id, ok := h.byTestID[testID]
	if !ok || h.resolveSlot(id) == nil {
		return 0, false
	}
	return id, true
}

// ControlOf safely unwraps the underlying Godot Control.Instance from a Ref[ControlHandle]
// or any rt.NodeHandle, verifying slot generation so unmounted refs return (Control.Nil, false).
func ControlOf(h *Host, handle rt.NodeHandle) (Control.Instance, bool) {
	if h == nil || handle == nil {
		return Control.Nil, false
	}
	s := h.resolveSlot(handle.NodeID())
	if s == nil || s.ctrl == Control.Nil {
		return Control.Nil, false
	}
	return s.ctrl, true
}

// NodeOf safely resolves an rt.NodeID to its live Godot Node.Instance.
func (h *Host) NodeOf(id rt.NodeID) (Node.Instance, bool) {
	s := h.resolveSlot(id)
	if s == nil || s.node == Node.Nil {
		return Node.Nil, false
	}
	return s.node, true
}

// WrapExternalParent registers an existing Godot Node/Control (such as a root
// scene container or overlay layer) as a valid rt.NodeID mount target without
// taking ownership of freeing it.
func (h *Host) WrapExternalParent(parent Node.Instance) rt.NodeID {
	ctrl, _ := Object.As[Control.Instance](parent)
	if ctrl != Control.Nil && h.themeCache != nil && h.themeCache.Theme() != Theme.Nil {
		ctrl.SetTheme(h.themeCache.Theme())
	}
	return h.allocSlot(godotSlot{
		external: true,
		node:     parent,
		ctrl:     ctrl,
		box:      &trampolineBox{alive: true},
	})
}

func (h *Host) allocSlot(slot godotSlot) rt.NodeID {
	var idx uint32
	if n := len(h.freeList); n > 0 {
		idx = h.freeList[n-1]
		h.freeList = h.freeList[:n-1]
		nextGen := h.slots[idx].gen + 1
		if nextGen == 0 {
			nextGen = 1
		}
		slot.gen = nextGen
		slot.alive = true
		h.slots[idx] = slot
	} else {
		idx = uint32(len(h.slots))
		slot.gen = 1
		slot.alive = true
		h.slots = append(h.slots, slot)
	}
	if !slot.external {
		h.liveCount++
	}
	return packNodeID(idx, slot.gen)
}

func (h *Host) resolveSlot(id rt.NodeID) *godotSlot {
	if id == 0 {
		return nil
	}
	idx, gen := unpackNodeID(id)
	if int(idx) >= len(h.slots) {
		return nil
	}
	s := &h.slots[idx]
	if !s.alive || s.gen != gen {
		return nil
	}
	return s
}

// --- rt.Host Implementation ---

func (h *Host) CreateNode(desc rt.WidgetDesc) rt.NodeID {
	node, ctrl, custom := h.instantiateWidget(desc)
	if h.releaseBtnFocus && ctrl != Control.Nil {
		switch desc.BaseTheme {
		case rt.BaseButton, rt.BaseCheckBox, rt.BaseCheckButton:
			ctrl.SetFocusMode(Control.FocusNone)
		}
	}
	return h.allocSlot(godotSlot{
		widget: desc,
		node:   node,
		ctrl:   ctrl,
		box:    &trampolineBox{alive: true},
		custom: custom,
	})
}

func (h *Host) AddChild(parent, child rt.NodeID, subSlot rt.SubSlotID, index int) {
	ps := h.resolveSlot(parent)
	cs := h.resolveSlot(child)
	if ps == nil || cs == nil || ps.node == Node.Nil || cs.node == Node.Nil {
		return
	}
	if subSlot == rt.SubSlotHeader {
		if fc, ok := Object.As[FoldableContainer.Instance](ps.node); ok && cs.ctrl != Control.Nil {
			cs.titleBar = true
			fc.AddTitleBarControl(cs.ctrl)
			return
		}
	}
	ps.node.AddChild(cs.node)
	count := ps.node.GetChildCount()
	if index >= 0 && index < count-1 {
		ps.node.MoveChild(cs.node, index)
	}
}

func (h *Host) MoveChild(parent, child rt.NodeID, subSlot rt.SubSlotID, toIndex int) {
	if subSlot == rt.SubSlotHeader {
		return
	}
	ps := h.resolveSlot(parent)
	cs := h.resolveSlot(child)
	if ps == nil || cs == nil || ps.node == Node.Nil || cs.node == Node.Nil {
		return
	}
	ps.node.MoveChild(cs.node, toIndex)
}

func (h *Host) Reparent(child, newParent rt.NodeID, subSlot rt.SubSlotID, toIndex int) {
	cs := h.resolveSlot(child)
	np := h.resolveSlot(newParent)
	if cs == nil || np == nil || cs.node == Node.Nil || np.node == Node.Nil {
		return
	}
	cs.node.Reparent(np.node)
	count := np.node.GetChildCount()
	if toIndex >= 0 && toIndex < count-1 {
		np.node.MoveChild(cs.node, toIndex)
	}
}

func (h *Host) RemoveAndFree(parent, child rt.NodeID, subSlot rt.SubSlotID) {
	_ = subSlot
	cs := h.resolveSlot(child)
	if cs == nil {
		return
	}
	if cs.cancelTween != nil {
		cancel := cs.cancelTween
		cs.cancelTween = nil
		cancel()
	}
	if cs.box != nil {
		cs.box.alive = false
	}
	if cs.custom.Destroy != nil {
		cs.custom.Destroy()
	}
	if cs.testID != "" && h.byTestID[cs.testID] == child {
		delete(h.byTestID, cs.testID)
	}

	// Recursively clear any descendant slots tracked in h.slots? Note: gx/rt Slot.removeSubtreeImmediate
	// always frees descendant Slots bottom-up before freeing parent, so cs has zero live gx children left.
	if !h.sceneShuttingDown {
		if ps := h.resolveSlot(parent); ps != nil && ps.node != Node.Nil && cs.node != Node.Nil {
			if cs.titleBar {
				if fc, ok := Object.As[FoldableContainer.Instance](ps.node); ok && cs.ctrl != Control.Nil {
					fc.RemoveTitleBarControl(cs.ctrl)
				}
			} else {
				ps.node.RemoveChild(cs.node)
			}
		}
		if !cs.external && cs.node != Node.Nil {
			cs.node.QueueFree()
		}
	}

	idx, _ := unpackNodeID(child)
	wasExternal := cs.external
	gen := cs.gen
	h.slots[idx] = godotSlot{gen: gen}
	h.freeList = append(h.freeList, idx)
	if !wasExternal {
		h.liveCount--
	}
}

func (h *Host) SetVisible(id rt.NodeID, visible bool) {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		s.ctrl.AsCanvasItem().SetVisible(visible)
	}
}

func (h *Host) SetClasses(id rt.NodeID, base rt.BaseThemeKind, classes []*style.Class) {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil || h.themeCache == nil {
		return
	}
	varName, baseVis := h.themeCache.ResolveVariation(base, classes)
	s.ctrl.SetThemeTypeVariation(varName)
	if (baseVis.Mask & style.VisHasGap) != 0 {
		applySeparationOverride(s.node, s.ctrl, baseVis.Gap)
	}
}

func (h *Host) SetTestID(id rt.NodeID, testID string) {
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

func (h *Host) SetLayout(id rt.NodeID, spec style.LayoutSpec) {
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
		c.SetSizeFlagsHorizontal(Control.SizeFlags(spec.SizeFlagsH))
	}
	if (m & style.LayoutHasSizeFlagsV) != 0 {
		c.SetSizeFlagsVertical(Control.SizeFlags(spec.SizeFlagsV))
	}
	if (m & style.LayoutHasStretchRatio) != 0 {
		c.SetSizeFlagsStretchRatio(Float.X(spec.StretchRatio))
	}
	if (m&style.LayoutHasPreset) != 0 && spec.Preset != style.PresetNone {
		c.SetAnchorsAndOffsetsPreset(toGDPreset(spec.Preset))
	}
	if (m & style.LayoutHasAnchors) != 0 {
		c.SetAnchor(Rect2.SideLeft, Float.X(spec.Anchors.Left))
		c.SetAnchor(Rect2.SideTop, Float.X(spec.Anchors.Top))
		c.SetAnchor(Rect2.SideRight, Float.X(spec.Anchors.Right))
		c.SetAnchor(Rect2.SideBottom, Float.X(spec.Anchors.Bottom))
	}
	if (m & style.LayoutHasOffsets) != 0 {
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
		c.SetPivotOffset(Vector2.XY{X: Float.X(spec.Pivot.X), Y: Float.X(spec.Pivot.Y)})
	}
	if (m & style.LayoutHasMouseFilter) != 0 {
		c.SetMouseFilter(Control.MouseFilter(spec.MouseFilter))
	}
	if (m & style.LayoutHasFocusMode) != 0 {
		c.SetFocusMode(Control.FocusMode(spec.FocusMode))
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

func (h *Host) Focus(id rt.NodeID) {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		if s.ctrl.FocusMode() == Control.FocusNone {
			s.ctrl.SetFocusMode(Control.FocusAll)
		}
		s.ctrl.GrabFocus()
	}
}

func (h *Host) ReleaseFocus(id rt.NodeID) {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		s.ctrl.ReleaseFocus()
	}
}

func (h *Host) HasFocus(id rt.NodeID) bool {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		return s.ctrl.HasFocus()
	}
	return false
}

func (h *Host) ScrollTo(id rt.NodeID, x, y int) {
	s := h.resolveSlot(id)
	if s == nil {
		return
	}
	if sc, ok := Object.As[ScrollContainer.Instance](s.node); ok {
		s.box.withSuppress(func() {
			sc.SetScrollHorizontal(x)
			sc.SetScrollVertical(y)
			_ = sc.ScrollHorizontal()
			_ = sc.ScrollVertical()
		})
	}
}

func (h *Host) ScrollOffset(id rt.NodeID) (int, int) {
	s := h.resolveSlot(id)
	if s == nil {
		return 0, 0
	}
	if sc, ok := Object.As[ScrollContainer.Instance](s.node); ok {
		return sc.ScrollHorizontal(), sc.ScrollVertical()
	}
	return 0, 0
}

func (h *Host) GlobalRect(id rt.NodeID) style.Rect {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		return fromGDRect(s.ctrl.GetGlobalRect())
	}
	return style.Rect{}
}

func (h *Host) CombinedMinSize(id rt.NodeID) style.Vec2 {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		return fromGDVec2(s.ctrl.GetCombinedMinimumSize())
	}
	return style.Vec2{}
}

func (h *Host) StartTransition(id rt.NodeID, dir anim.Direction, spec anim.TransitionSpec, onDone func()) func() {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	if s.cancelTween != nil {
		prev := s.cancelTween
		s.cancelTween = nil
		prev()
	}
	cancel := runControlTween(s.ctrl, dir, spec, func() {
		if cur := h.resolveSlot(id); cur != nil {
			cur.cancelTween = nil
		}
		if onDone != nil {
			onDone()
		}
	})
	s.cancelTween = cancel
	return cancel
}
