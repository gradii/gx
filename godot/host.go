package godot

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/ButtonGroup"
	"graphics.gd/classdb/Container"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/FoldableContainer"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/ScrollContainer"
	"graphics.gd/classdb/SpinBox"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Theme"
	"graphics.gd/classdb/Viewport"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Transform2D"
	"graphics.gd/variant/Vector2"
)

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

var (
	_ runtime.Host          = (*Host)(nil)
	_ runtime.LayoutFlusher = (*Host)(nil)
)

// Host implements runtime.Host backed by real Godot 4.7 Nodes and Controls stored in
// a dense generational slot slice (zero Go pointer maps for Godot handles).
type Host struct {
	slotPool
	appRootID         Object.ID
	rootCtrl          Control.Instance
	themeCache        *ThemeCache
	themeBatchDepth   int
	textures          TextureResolver
	releaseBtnFocus   bool
	sceneShuttingDown bool
	keyConsumed       [8]bool
	keyDepth          uint8
	buttonGroups      []namedButtonGroup
	byTestID          map[string]runtime.NodeID
	byObjID           map[Object.ID]runtime.NodeID
	tweenSeq          uint64
	hoverListeners    int
	lastHoveredObjID  Object.ID
	activeHoverChain  []runtime.NodeID
	scratchHoverNext  []runtime.NodeID
}

// NewHost creates a Godot 4.8 Host with generational slot pooling and a ThemeCache.
func NewHost(opts HostOptions) *Host {
	tc := opts.ThemeCache
	if tc == nil {
		tc = NewThemeCacheWithTextures(opts.BaseTheme, opts.InitialTokens, opts.Textures)
	} else {
		if opts.Textures != nil && tc.Textures() == nil {
			tc.SetTextures(opts.Textures)
		}
		if opts.BaseTheme != Theme.Nil {
			tc.SetBaseTheme(opts.BaseTheme)
		}
	}
	return &Host{
		slotPool:        newSlotPool(128),
		themeCache:      tc,
		textures:        opts.Textures,
		releaseBtnFocus: opts.ReleaseButtonFocusOnClick,
		byTestID:        make(map[string]runtime.NodeID, 32),
		byObjID:         make(map[Object.ID]runtime.NodeID, 128),
	}
}

// ThemeCache returns the Host's shared ThemeCache.
func (h *Host) ThemeCache() *ThemeCache { return h.themeCache }

// Textures returns the Host's configured TextureResolver (may be nil).
func (h *Host) Textures() TextureResolver { return h.textures }

// LiveNodes returns the count of currently alive host-created Godot nodes.
func (h *Host) LiveNodes() int { return h.liveCount }

// SetTokens hot-swaps semantic design tokens across all cached StyleBox variations in place.
func (h *Host) SetTokens(tokens style.Tokens) {
	if h.themeCache != nil {
		h.themeCache.SetTokens(tokens)
	}
}

// SetBaseTheme merges or replaces the artist-authored base Godot Theme underneath
// gx's compiled TypeVariations and token overrides without mutating base.
func (h *Host) SetBaseTheme(base Theme.Instance) {
	if h != nil && h.themeCache != nil {
		h.themeCache.SetBaseTheme(base)
	}
}

// FindByTestID resolves an alive NodeID by its testID attribute (used in Godot integration tests).
func (h *Host) FindByTestID(testID string) (runtime.NodeID, bool) {
	id, ok := h.byTestID[testID]
	if !ok || h.resolveSlot(id) == nil {
		return 0, false
	}
	return id, true
}

// ControlOf safely unwraps the underlying Godot Control.Instance from a Ref[ControlHandle]
// or any runtime.NodeHandle, verifying slot generation so unmounted refs return (Control.Nil, false).
func ControlOf(h *Host, handle runtime.NodeHandle) (Control.Instance, bool) {
	if h == nil || handle == nil {
		return Control.Nil, false
	}
	s := h.resolveSlot(handle.NodeID())
	if s == nil || s.ctrl == Control.Nil {
		return Control.Nil, false
	}
	return s.ctrl, true
}

// NodeOf safely resolves an runtime.NodeID to its live Godot Node.Instance.
func (h *Host) NodeOf(id runtime.NodeID) (Node.Instance, bool) {
	s := h.resolveSlot(id)
	if s == nil || s.node == Node.Nil {
		return Node.Nil, false
	}
	return s.node, true
}

// WithSuppress executes fn while suppressing outgoing Godot signal callbacks on id,
// preventing CGo two-way feedback loops inside custom PropHandler implementations.
func (h *Host) WithSuppress(id runtime.NodeID, fn func()) {
	if fn == nil {
		return
	}
	if s := h.resolveSlot(id); s != nil && s.box != nil {
		s.box.withSuppress(fn)
		return
	}
	fn()
}

// CanFireEvent reports whether id is still mounted and not currently inside WithSuppress.
func (h *Host) CanFireEvent(id runtime.NodeID) bool {
	s := h.resolveSlot(id)
	return s != nil && s.box != nil && s.box.canFire()
}

func (h *Host) beginThemeBatch() {
	if h == nil || h.themeCache == nil {
		return
	}
	h.themeBatchDepth++
	h.themeCache.BeginUpdate()
}

func (h *Host) endThemeBatch() {
	if h == nil || h.themeCache == nil || h.themeBatchDepth == 0 {
		return
	}
	h.themeBatchDepth--
	h.themeCache.EndUpdate()
}

// FlushLayout commits any pending Host-owned ThemeCache mutations and root
// rebindings prior to AfterRender's EarlyRead phase so layout measurements
// (such as GetThemeFontSize, GetCombinedMinimumSize, and popup auto-flipping)
// observe the newly applied Theme on the same frame.
func (h *Host) FlushLayout() {
	if h == nil || h.themeCache == nil || h.themeBatchDepth == 0 {
		return
	}
	tc := h.themeCache
	if !tc.updateDirty && !tc.updateReplaced {
		return
	}
	if tc.updateDepth != h.themeBatchDepth {
		return // preserve an explicit caller-owned outer BeginUpdate transaction.
	}
	depth := h.themeBatchDepth
	for range depth {
		tc.EndUpdate()
	}
	for range depth {
		tc.BeginUpdate()
	}
}

func (h *Host) bindAppRoot(root Control.Instance) {
	if h == nil || root == Control.Nil {
		return
	}
	h.appRootID = Object.Instance(root.AsObject()).ID()
	h.rootCtrl = root
	if h.themeCache != nil {
		h.appRootID = h.themeCache.attachRoot(root)
	}
}

func (h *Host) unbindAppRoot() {
	if h == nil {
		return
	}
	if h.themeCache != nil && h.appRootID != 0 {
		h.themeCache.detachRoot(h.appRootID)
	}
	h.appRootID = 0
	h.rootCtrl = Control.Nil
}

func (h *Host) wrapAppLayer(layer Control.Instance) runtime.NodeID {
	return h.wrapParentNode(layer.AsNode(), false)
}

// WrapExternalParent registers an existing Godot Node/Control (such as a root
// scene container or overlay layer) as a valid runtime.NodeID mount target without
// taking ownership of freeing it.
func (h *Host) WrapExternalParent(parent Node.Instance) runtime.NodeID {
	return h.wrapParentNode(parent, true)
}

func (h *Host) wrapParentNode(parent Node.Instance, themeRoot bool) runtime.NodeID {
	ctrl, _ := Object.As[Control.Instance](parent)
	var defMF Control.MouseFilter
	var hasClickFoc bool
	if ctrl != Control.Nil {
		if h.rootCtrl == Control.Nil {
			h.rootCtrl = ctrl
		}
		if themeRoot && h.themeCache != nil {
			h.themeCache.attachRoot(ctrl)
		}
		defMF = ctrl.MouseFilter()
		fm := ctrl.FocusMode()
		hasClickFoc = fm == Control.FocusClick || fm == Control.FocusAll
	}
	id := h.allocSlot(nodeSlot{
		external:           true,
		hasClickFocus:      hasClickFoc,
		defaultMouseFilter: defMF,
		node:               parent,
		ctrl:               ctrl,
		box:                &trampolineBox{alive: true},
	})
	if parent != Node.Nil {
		h.byObjID[Object.Instance(parent.AsObject()).ID()] = id
	}
	return id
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

// --- runtime.Host Scene Tree & Imperative Operations ---

func (h *Host) CreateNode(desc runtime.WidgetDesc) runtime.NodeID {
	node, ctrl, custom := h.instantiateWidget(desc)
	var defMF Control.MouseFilter
	var hasClickFoc bool
	if ctrl != Control.Nil {
		if h.releaseBtnFocus {
			switch desc.BaseTheme {
			case runtime.BaseButton, runtime.BaseCheckBox, runtime.BaseCheckButton:
				ctrl.SetFocusMode(Control.FocusNone)
			}
		}
		defMF = ctrl.MouseFilter()
		fm := ctrl.FocusMode()
		hasClickFoc = fm == Control.FocusClick || fm == Control.FocusAll
	}
	id := h.allocSlot(nodeSlot{
		hasClickFocus:      hasClickFoc,
		defaultMouseFilter: defMF,
		widget:             desc,
		node:               node,
		ctrl:               ctrl,
		box:                &trampolineBox{alive: true},
		custom:             custom,
	})
	if node != Node.Nil {
		h.byObjID[Object.Instance(node.AsObject()).ID()] = id
	}
	return id
}

func (h *Host) AddChild(parent, child runtime.NodeID, subSlot runtime.SubSlotID, index int) {
	ps := h.resolveSlot(parent)
	cs := h.resolveSlot(child)
	if ps == nil || cs == nil || ps.node == Node.Nil || cs.node == Node.Nil {
		return
	}
	if subSlot == runtime.SubSlotHeader {
		if fc, ok := Object.As[FoldableContainer.Instance](ps.node); ok && cs.ctrl != Control.Nil {
			cs.titleBar = true
			cs.inPlainControl = false
			fc.AddTitleBarControl(cs.ctrl)
			return
		}
	}
	ps.node.AddChild(cs.node)
	count := ps.node.GetChildCount()
	if index >= 0 && index < count-1 {
		ps.node.MoveChild(cs.node, index)
	}
	cs.inPlainControl = ps.isPlainParent()
	h.syncNonContainerExpand(cs)
}

func (h *Host) MoveChild(parent, child runtime.NodeID, subSlot runtime.SubSlotID, toIndex int) {
	if subSlot == runtime.SubSlotHeader {
		return
	}
	ps := h.resolveSlot(parent)
	cs := h.resolveSlot(child)
	if ps == nil || cs == nil || ps.node == Node.Nil || cs.node == Node.Nil {
		return
	}
	ps.node.MoveChild(cs.node, toIndex)
}

func (h *Host) Reparent(child, newParent runtime.NodeID, subSlot runtime.SubSlotID, toIndex int) {
	_ = subSlot
	cs := h.resolveSlot(child)
	np := h.resolveSlot(newParent)
	if cs == nil || np == nil || cs.node == Node.Nil || np.node == Node.Nil {
		return
	}
	curParent := cs.node.GetParent()
	if curParent != Node.Nil && Object.Instance(curParent.AsObject()).ID() == Object.Instance(np.node.AsObject()).ID() {
		count := np.node.GetChildCount()
		if toIndex >= 0 && toIndex < count {
			np.node.MoveChild(cs.node, toIndex)
		}
		return
	}
	if curParent == Node.Nil {
		np.node.AddChild(cs.node)
	} else {
		cs.node.MoreArgs().Reparent(np.node, false)
	}
	if cs.ctrl != Control.Nil {
		if cs.hasExplicitPos {
			cs.ctrl.SetPosition(Vector2.XY{X: Float.X(cs.explicitPos.X), Y: Float.X(cs.explicitPos.Y)})
		} else {
			cs.ctrl.SetPosition(Vector2.XY{})
		}
	}
	count := np.node.GetChildCount()
	if toIndex >= 0 && toIndex < count-1 {
		np.node.MoveChild(cs.node, toIndex)
	}
	cs.inPlainControl = !cs.titleBar && np.isPlainParent()
	h.syncNonContainerExpand(cs)
}

func (h *Host) RemoveAndFree(parent, child runtime.NodeID, subSlot runtime.SubSlotID) {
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
	cs.killAllTweens()
	if cs.box != nil {
		cs.box.alive = false
	}
	if cs.hasHoverHook {
		cs.hasHoverHook = false
		cs.pointerInside = false
		if h.hoverListeners > 0 {
			h.hoverListeners--
		}
		h.removeActiveHoverID(child)
		h.lastHoveredObjID = 0
	}
	if cs.custom.Destroy != nil {
		cs.custom.Destroy()
	}
	if cs.testID != "" && h.byTestID[cs.testID] == child {
		delete(h.byTestID, cs.testID)
	}
	if cs.node != Node.Nil {
		objID := Object.Instance(cs.node.AsObject()).ID()
		if h.byObjID[objID] == child {
			delete(h.byObjID, objID)
		}
	}
	if cs.ctrl != Control.Nil && h.rootCtrl != Control.Nil &&
		Object.Instance(cs.ctrl.AsObject()).ID() == Object.Instance(h.rootCtrl.AsObject()).ID() {
		h.rootCtrl = Control.Nil
	}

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

	h.releaseSlot(child)
}

func (h *Host) SetVisible(id runtime.NodeID, visible bool) {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		s.ctrl.AsCanvasItem().SetVisible(visible)
	}
}

func (h *Host) Focus(id runtime.NodeID) {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil || s.disabled || s.inert || s.leaving {
		return
	}
	if !s.ctrl.AsNode().IsInsideTree() {
		return
	}
	if sb, ok := Object.As[SpinBox.Instance](s.node); ok {
		if le := sb.GetLineEdit(); le != LineEdit.Nil {
			if le.AsControl().GetFocusModeWithOverride() != Control.FocusNone {
				le.AsControl().GrabFocus()
			}
			return
		}
	}
	if s.ctrl.FocusMode() == Control.FocusNone {
		// Upgrade non-tabbable containers to FocusClick (equivalent to tabindex="-1")
		// so programmatic Focus() works without polluting FocusablesIn Tab rings.
		s.ctrl.SetFocusMode(Control.FocusClick)
	}
	if s.ctrl.GetFocusModeWithOverride() == Control.FocusNone {
		return
	}
	s.ctrl.GrabFocus()
}

func (h *Host) ReleaseFocus(id runtime.NodeID) {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil {
		return
	}
	if sb, ok := Object.As[SpinBox.Instance](s.node); ok {
		if le := sb.GetLineEdit(); le != LineEdit.Nil && le.AsControl().HasFocus() {
			le.AsControl().ReleaseFocus()
			return
		}
	}
	s.ctrl.ReleaseFocus()
}

func (h *Host) HasFocus(id runtime.NodeID) bool {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil {
		return false
	}
	if s.ctrl.HasFocus() {
		return true
	}
	if sb, ok := Object.As[SpinBox.Instance](s.node); ok {
		if le := sb.GetLineEdit(); le != LineEdit.Nil {
			return le.AsControl().HasFocus()
		}
	}
	return false
}

// SetInert toggles Godot 4.8 Control.FocusBehaviorRecursive on id's subtree so background
// layers and lower modals cannot receive keyboard/gamepad/mouse focus while trapped.
func (h *Host) SetInert(id runtime.NodeID, inert bool) {
	s := h.resolveSlot(id)
	if s == nil || s.inert == inert {
		return
	}
	s.inert = inert
	h.syncFocusBehavior(s)
}

func (h *Host) syncFocusBehavior(s *nodeSlot) {
	if s == nil || s.ctrl == Control.Nil {
		return
	}
	if s.disabled || s.inert {
		h.releaseFocusWithin(s.node)
		s.ctrl.SetFocusBehaviorRecursive(Control.FocusBehaviorDisabled)
	} else {
		s.ctrl.SetFocusBehaviorRecursive(Control.FocusBehaviorInherited)
	}
}

func (h *Host) releaseFocusWithin(root Node.Instance) {
	if root == Node.Nil || !root.IsInsideTree() {
		return
	}
	vp := Viewport.Get(root)
	if vp == Viewport.Nil {
		return
	}
	foc := vp.GuiGetFocusOwner()
	if foc == Control.Nil {
		return
	}
	rootObjID := Object.Instance(root.AsObject()).ID()
	for cur := foc.AsNode(); cur != Node.Nil; cur = cur.GetParent() {
		if Object.Instance(cur.AsObject()).ID() == rootObjID {
			foc.ReleaseFocus()
			return
		}
	}
}

func (h *Host) isSlotTabbable(s *nodeSlot) bool {
	if s == nil || s.ctrl == Control.Nil || s.disabled || s.inert || s.leaving {
		return false
	}
	if !s.ctrl.AsCanvasItem().Visible() {
		return false
	}
	if s.widget.BaseTheme == runtime.BaseSpinBox {
		if s.hasExplicitFocusMode && s.explicitFocusMode != style.FocusAll {
			return false
		}
		return true
	}
	return s.ctrl.FocusMode() == Control.FocusAll
}

// FocusablesIn returns all visible, enabled, non-inert keyboard-tabbable (FocusAll)
// controls inside root's live Godot scene subtree in pre-order (Angular CDK FocusTrap).
func (h *Host) FocusablesIn(root runtime.NodeID) []runtime.Focusable {
	rs := h.resolveSlot(root)
	if rs == nil || rs.node == Node.Nil || rs.disabled || rs.inert || rs.leaving {
		return nil
	}
	if rs.ctrl != Control.Nil && !rs.ctrl.AsCanvasItem().Visible() {
		return nil
	}
	var out []runtime.Focusable
	var walk func(node Node.Instance)
	walk = func(node Node.Instance) {
		cnt := node.MoreArgs().GetChildCount(true)
		for i := 0; i < cnt; i++ {
			ch := node.MoreArgs().GetChild(i, true)
			if ch == Node.Nil {
				continue
			}
			if cid, ok := h.byObjID[Object.Instance(ch.AsObject()).ID()]; ok {
				cs := h.resolveSlot(cid)
				if cs == nil || cs.disabled || cs.inert || cs.leaving {
					continue
				}
				if cs.ctrl != Control.Nil && !cs.ctrl.AsCanvasItem().Visible() {
					continue
				}
				if h.isSlotTabbable(cs) {
					out = append(out, runtime.NewControlHandle(h, cid))
				}
				walk(ch)
				continue
			}
			// Unmanaged internal Godot container (e.g. FoldableContainer title-bar HBox):
			if ic, ok := Object.As[Control.Instance](ch); ok && !ic.AsCanvasItem().Visible() {
				continue
			}
			walk(ch)
		}
	}
	if h.isSlotTabbable(rs) {
		out = append(out, runtime.NewControlHandle(h, root))
	}
	walk(rs.node)
	return out
}

// InitialFocusIn resolves the initial focus target inside root: first visible enabled
// descendant marked with PropAutoFocus, otherwise first FocusablesIn(root), otherwise root.
func (h *Host) InitialFocusIn(root runtime.NodeID) runtime.Focusable {
	rs := h.resolveSlot(root)
	if rs == nil || rs.node == Node.Nil || rs.disabled || rs.inert || rs.leaving {
		return nil
	}
	if rs.ctrl != Control.Nil && !rs.ctrl.AsCanvasItem().Visible() {
		return nil
	}
	if rs.autoFocus && rs.ctrl != Control.Nil {
		return runtime.NewControlHandle(h, root)
	}
	var findAuto func(node Node.Instance) runtime.NodeID
	findAuto = func(node Node.Instance) runtime.NodeID {
		cnt := node.MoreArgs().GetChildCount(true)
		for i := 0; i < cnt; i++ {
			ch := node.MoreArgs().GetChild(i, true)
			if ch == Node.Nil {
				continue
			}
			if cid, ok := h.byObjID[Object.Instance(ch.AsObject()).ID()]; ok {
				cs := h.resolveSlot(cid)
				if cs == nil || cs.disabled || cs.inert || cs.leaving {
					continue
				}
				if cs.ctrl != Control.Nil && !cs.ctrl.AsCanvasItem().Visible() {
					continue
				}
				if cs.autoFocus && cs.ctrl != Control.Nil {
					return cid
				}
				if found := findAuto(ch); found != 0 {
					return found
				}
				continue
			}
			if ic, ok := Object.As[Control.Instance](ch); ok && !ic.AsCanvasItem().Visible() {
				continue
			}
			if found := findAuto(ch); found != 0 {
				return found
			}
		}
		return 0
	}
	if autoID := findAuto(rs.node); autoID != 0 {
		return runtime.NewControlHandle(h, autoID)
	}
	if list := h.FocusablesIn(root); len(list) > 0 {
		return list[0]
	}
	if rs.ctrl != Control.Nil {
		return runtime.NewControlHandle(h, root)
	}
	return nil
}

// ContainsNode reports whether target is root or a live scene-tree descendant of root.
func (h *Host) ContainsNode(root, target runtime.NodeID) bool {
	if root == 0 || target == 0 {
		return false
	}
	if root == target {
		return true
	}
	rs := h.resolveSlot(root)
	ts := h.resolveSlot(target)
	if rs == nil || ts == nil || rs.node == Node.Nil || ts.node == Node.Nil {
		return false
	}
	return isNodeOrDescendant(rs.node, ts.node)
}

func isNodeOrDescendant(root, target Node.Instance) bool {
	if root == Node.Nil || target == Node.Nil {
		return false
	}
	rootObjID := Object.Instance(root.AsObject()).ID()
	for cur := target; cur != Node.Nil; cur = cur.GetParent() {
		if Object.Instance(cur.AsObject()).ID() == rootObjID {
			return true
		}
	}
	return false
}

// HasHoverListeners reports whether any mounted node has bound EvPointerEnter or EvPointerExit.
func (h *Host) HasHoverListeners() bool {
	return h != nil && h.hoverListeners > 0
}

func (h *Host) removeActiveHoverID(id runtime.NodeID) {
	for i, cur := range h.activeHoverChain {
		if cur == id {
			h.activeHoverChain = append(h.activeHoverChain[:i], h.activeHoverChain[i+1:]...)
			return
		}
	}
}

func (h *Host) enterPointerSlot(id runtime.NodeID) {
	s := h.resolveSlot(id)
	if s == nil || s.pointerInside || s.disabled || s.inert || s.leaving || s.box == nil || !s.box.canFire() {
		return
	}
	s.pointerInside = true
	inChain := false
	for _, cur := range h.activeHoverChain {
		if cur == id {
			inChain = true
			break
		}
	}
	if !inChain {
		h.activeHoverChain = append(h.activeHoverChain, id)
	}
	for _, cb := range s.box.onPtrEnter {
		cb()
	}
}

func (h *Host) exitPointerSlot(id runtime.NodeID) {
	s := h.resolveSlot(id)
	if s == nil || !s.pointerInside {
		return
	}
	s.pointerInside = false
	h.removeActiveHoverID(id)
	if s.box != nil && s.box.canFire() {
		for _, cb := range s.box.onPtrExit {
			cb()
		}
	}
}

// SyncHoveredControl reconciles DOM-style subtree pointer-enter / pointer-exit state
// from Viewport.GuiGetHoveredControl() in O(depth) with 0 heap allocations, ensuring
// container hover listeners (like TTooltip wrapping a MOUSE_FILTER_STOP Button) fire
// reliably without flickering across child controls or leaking through modal backdrops.
func (h *Host) SyncHoveredControl(hovered Control.Instance) {
	if h == nil {
		return
	}
	var curObjID Object.ID
	if hovered != Control.Nil {
		curObjID = Object.Instance(hovered.AsObject()).ID()
	}
	if curObjID == h.lastHoveredObjID && (curObjID != 0 || len(h.activeHoverChain) == 0) {
		return
	}
	h.lastHoveredObjID = curObjID

	next := h.scratchHoverNext[:0]
	if hovered != Control.Nil {
		for cur := hovered.AsNode(); cur != Node.Nil; cur = cur.GetParent() {
			if cid, ok := h.byObjID[Object.Instance(cur.AsObject()).ID()]; ok {
				if cs := h.resolveSlot(cid); cs != nil && cs.hasHoverHook && !cs.disabled && !cs.inert && !cs.leaving {
					if cs.ctrl == Control.Nil || cs.ctrl.AsCanvasItem().Visible() {
						next = append(next, cid)
					}
				}
			}
		}
	}

	// 1. Fire PointerExit on previously-hovered subtrees no longer containing hovered.
	for i := len(h.activeHoverChain) - 1; i >= 0; i-- {
		prevID := h.activeHoverChain[i]
		stillInside := false
		for _, nid := range next {
			if nid == prevID {
				stillInside = true
				break
			}
		}
		if !stillInside {
			if ps := h.resolveSlot(prevID); ps != nil {
				ps.pointerInside = false
				if ps.box != nil && ps.box.canFire() {
					for _, cb := range ps.box.onPtrExit {
						cb()
					}
				}
			}
		}
	}

	// 2. Fire PointerEnter outer-to-inner on newly-entered subtrees.
	for i := len(next) - 1; i >= 0; i-- {
		nid := next[i]
		if ns := h.resolveSlot(nid); ns != nil && !ns.pointerInside {
			ns.pointerInside = true
			if ns.box != nil && ns.box.canFire() {
				for _, cb := range ns.box.onPtrEnter {
					cb()
				}
			}
		}
	}

	h.activeHoverChain = append(h.activeHoverChain[:0], next...)
	h.scratchHoverNext = next[:0]
}

// WalkNodesIn visits managed NodeIDs inside root's live Godot scene subtree in pre-order.
func (h *Host) WalkNodesIn(root runtime.NodeID, visit func(runtime.NodeID)) {
	if visit == nil {
		return
	}
	rs := h.resolveSlot(root)
	if rs == nil || rs.node == Node.Nil {
		return
	}
	visit(root)
	var walk func(node Node.Instance)
	walk = func(node Node.Instance) {
		cnt := node.MoreArgs().GetChildCount(true)
		for i := 0; i < cnt; i++ {
			ch := node.MoreArgs().GetChild(i, true)
			if ch == Node.Nil {
				continue
			}
			if cid, ok := h.byObjID[Object.Instance(ch.AsObject()).ID()]; ok {
				if h.resolveSlot(cid) != nil {
					visit(cid)
					walk(ch)
				}
				continue
			}
			walk(ch)
		}
	}
	walk(rs.node)
}

func (h *Host) ScrollTo(id runtime.NodeID, x, y int) {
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

func (h *Host) ScrollOffset(id runtime.NodeID) (int, int) {
	s := h.resolveSlot(id)
	if s == nil {
		return 0, 0
	}
	if sc, ok := Object.As[ScrollContainer.Instance](s.node); ok {
		return sc.ScrollHorizontal(), sc.ScrollVertical()
	}
	return 0, 0
}

func (h *Host) GlobalRect(id runtime.NodeID) style.Rect {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		return fromGDRect(s.ctrl.GetGlobalRect())
	}
	return style.Rect{}
}

func (h *Host) CombinedMinSize(id runtime.NodeID) style.Vec2 {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		return fromGDVec2(s.ctrl.GetCombinedMinimumSize())
	}
	return style.Vec2{}
}

// GlobalMinSize returns id's combined minimum size scaled into global canvas/viewport
// coordinates so popup 4-edge auto-flip is pixel-exact under scaled ancestor Controls.
func (h *Host) GlobalMinSize(id runtime.NodeID) style.Vec2 {
	s := h.resolveSlot(id)
	if s == nil || s.ctrl == Control.Nil {
		return style.Vec2{}
	}
	minSize := fromGDVec2(s.ctrl.GetCombinedMinimumSize())
	scale := fromGDVec2(Transform2D.Scale(s.ctrl.AsCanvasItem().GetGlobalTransformWithCanvas()))
	if scale.X > 0 {
		minSize.X *= scale.X
	} else if scale.X < 0 {
		minSize.X *= -scale.X
	}
	if scale.Y > 0 {
		minSize.Y *= scale.Y
	} else if scale.Y < 0 {
		minSize.Y *= -scale.Y
	}
	return minSize
}

// FocusedID returns the runtime.NodeID of the currently focused Godot Control
// (if managed by this Host), enabling automatic modal RestoreFocus capture.
func (h *Host) FocusedID() runtime.NodeID {
	ctrl := h.rootCtrl
	if ctrl == Control.Nil || !ctrl.AsNode().IsInsideTree() {
		ctrl = h.firstInTreeControl()
	}
	if ctrl == Control.Nil {
		return 0
	}
	vp := Viewport.Get(ctrl.AsNode())
	if vp == Viewport.Nil {
		return 0
	}
	foc := vp.GuiGetFocusOwner()
	if foc == Control.Nil {
		return 0
	}
	for cur := foc.AsNode(); cur != Node.Nil; cur = cur.GetParent() {
		if id, ok := h.byObjID[Object.Instance(cur.AsObject()).ID()]; ok {
			if s := h.resolveSlot(id); s != nil && !s.external {
				return id
			}
		}
	}
	return 0
}

// ViewportRect queries the active viewport's visible rectangle via GetViewportRect(),
// falling back cleanly to the root control's bounding size or project viewport dimensions.
func (h *Host) ViewportRect() style.Rect {
	ctrl := Control.Nil
	if h.rootCtrl != Control.Nil && h.rootCtrl.AsNode().IsInsideTree() {
		ctrl = h.rootCtrl
	} else {
		ctrl = h.firstInTreeControl()
	}
	return resolveViewportRect(ctrl, h.rootCtrl)
}

// SetGlobalPosition positions a mounted floating Control in global viewport coordinates
// (used by headless.BindPopupAnchor for zero-flicker 4-edge auto-flip overlays) and
// resets free-positioned Container boxes to their fresh GetCombinedMinimumSize() so
// shrunk popup content never lingers at an oversized bounding box.
func (h *Host) SetGlobalPosition(id runtime.NodeID, pos style.Vec2) {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		if _, isCont := Object.As[Container.Instance](s.node); isCont {
			s.ctrl.SetSize(Vector2.XY{})
		}
		s.ctrl.SetGlobalPosition(Vector2.XY{
			X: Float.X(pos.X),
			Y: Float.X(pos.Y),
		})
	}
}

func (h *Host) HasIMEComposition(id runtime.NodeID) bool {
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

func disableSubtreeMouseHitTest(n Node.Instance) {
	if n == Node.Nil {
		return
	}
	if ctrl, ok := Object.As[Control.Instance](n); ok && ctrl != Control.Nil {
		ctrl.SetMouseFilter(Control.MouseFilterIgnore)
	}
	count := n.MoreArgs().GetChildCount(false)
	for i := 0; i < count; i++ {
		disableSubtreeMouseHitTest(n.MoreArgs().GetChild(i, false))
	}
}

func (h *Host) StartTransition(id runtime.NodeID, dir anim.Direction, spec anim.TransitionSpec, onDone func()) func() {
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
	s.leaving = dir == anim.Leave
	if s.leaving {
		// Leaving subtrees are irreversibly unmounting; disable pointer hit-testing and
		// focus immediately so exit animations never swallow clicks on underlying dialogs or world.
		h.releaseFocusWithin(s.node)
		s.ctrl.SetFocusBehaviorRecursive(Control.FocusBehaviorDisabled)
		disableSubtreeMouseHitTest(s.node)
	}
	cancel := runControlTween(s.ctrl, dir, spec, func() {
		if cur := h.resolveSlot(id); cur != nil {
			cur.cancelTween = nil
			if dir != anim.Leave {
				cur.leaving = false
			}
		}
		if onDone != nil {
			onDone()
		}
	})
	s.cancelTween = cancel
	return cancel
}

func (h *Host) StartTween(id runtime.NodeID, tw anim.Tween, onDone func()) func() {
	s := h.resolveSlot(id)
	if s == nil || s.node == Node.Nil {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	ch := tw.Channel()
	if ch != "" {
		s.preemptChannelTweens(ch)
	}
	h.tweenSeq++
	seq := h.tweenSeq
	cancel := runNodePropTween(s.node, s.ctrl, s.hasExplicitPivot, tw, func() {
		if cur := h.resolveSlot(id); cur != nil {
			cur.removeTweenSeq(seq)
		}
		if onDone != nil {
			onDone()
		}
	})
	if !tw.IsZero() && (tw.IsInfinite() || tw.TotalDuration() > 0) && s.node.IsInsideTree() {
		s.propTweens = append(s.propTweens, slotTweenEntry{seq: seq, channel: ch, cancel: cancel})
	}
	return func() {
		if cur := h.resolveSlot(id); cur != nil {
			cur.removeTweenSeq(seq)
		}
		cancel()
	}
}
