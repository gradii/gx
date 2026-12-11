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
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/Theme"
	"graphics.gd/classdb/Viewport"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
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

var _ runtime.Host = (*Host)(nil)

// Host implements runtime.Host backed by real Godot 4.7 Nodes and Controls stored in
// a dense generational slot slice (zero Go pointer maps for Godot handles).
type Host struct {
	slotPool
	rootCtrl          Control.Instance
	themeCache        *ThemeCache
	textures          TextureResolver
	releaseBtnFocus   bool
	sceneShuttingDown bool
	buttonGroups      []namedButtonGroup
	byTestID          map[string]runtime.NodeID
	tweenSeq          uint64
}

// NewHost creates a Godot 4.7 Host with generational slot pooling and a ThemeCache.
func NewHost(opts HostOptions) *Host {
	tc := opts.ThemeCache
	if tc == nil {
		tc = NewThemeCache(opts.BaseTheme, opts.InitialTokens)
	} else if opts.BaseTheme != Theme.Nil {
		tc.SetBaseTheme(opts.BaseTheme)
	}
	return &Host{
		slotPool:        newSlotPool(128),
		themeCache:      tc,
		textures:        opts.Textures,
		releaseBtnFocus: opts.ReleaseButtonFocusOnClick,
		byTestID:        make(map[string]runtime.NodeID, 32),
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
	var prevTheme Theme.Instance
	if h.themeCache != nil {
		prevTheme = h.themeCache.Theme()
		h.themeCache.SetBaseTheme(base)
	} else {
		h.themeCache = NewThemeCache(base, style.DarkTokens())
	}
	th := h.themeCache.Theme()
	if th == Theme.Nil {
		return
	}
	if h.rootCtrl != Control.Nil {
		h.rootCtrl.SetTheme(th)
	}
	for i := 1; i < len(h.slots); i++ {
		s := &h.slots[i]
		if s.alive && s.external && s.ctrl != Control.Nil {
			s.ctrl.SetTheme(th)
			if p := s.ctrl.AsNode().GetParent(); p != Node.Nil {
				if pc, ok := Object.As[Control.Instance](p); ok {
					curTh := pc.Theme()
					if prevTheme == Theme.Nil || (curTh != Theme.Nil && Object.Instance(curTh.AsObject()).ID() == Object.Instance(prevTheme.AsObject()).ID()) {
						pc.SetTheme(th)
					}
				}
			}
		}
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

// WrapExternalParent registers an existing Godot Node/Control (such as a root
// scene container or overlay layer) as a valid runtime.NodeID mount target without
// taking ownership of freeing it.
func (h *Host) WrapExternalParent(parent Node.Instance) runtime.NodeID {
	ctrl, _ := Object.As[Control.Instance](parent)
	if ctrl != Control.Nil {
		if h.rootCtrl == Control.Nil {
			h.rootCtrl = ctrl
		}
		if h.themeCache != nil && h.themeCache.Theme() != Theme.Nil {
			ctrl.SetTheme(h.themeCache.Theme())
		}
	}
	return h.allocSlot(nodeSlot{
		external: true,
		node:     parent,
		ctrl:     ctrl,
		box:      &trampolineBox{alive: true},
	})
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
	if h.releaseBtnFocus && ctrl != Control.Nil {
		switch desc.BaseTheme {
		case runtime.BaseButton, runtime.BaseCheckBox, runtime.BaseCheckButton:
			ctrl.SetFocusMode(Control.FocusNone)
		}
	}
	return h.allocSlot(nodeSlot{
		widget: desc,
		node:   node,
		ctrl:   ctrl,
		box:    &trampolineBox{alive: true},
		custom: custom,
	})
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
		cs.ctrl.SetPosition(Vector2.XY{})
	}
	count := np.node.GetChildCount()
	if toIndex >= 0 && toIndex < count-1 {
		np.node.MoveChild(cs.node, toIndex)
	}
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
	if cs.custom.Destroy != nil {
		cs.custom.Destroy()
	}
	if cs.testID != "" && h.byTestID[cs.testID] == child {
		delete(h.byTestID, cs.testID)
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
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		if !s.ctrl.AsNode().IsInsideTree() {
			return
		}
		if s.ctrl.FocusMode() == Control.FocusNone {
			s.ctrl.SetFocusMode(Control.FocusAll)
		}
		s.ctrl.GrabFocus()
	}
}

func (h *Host) ReleaseFocus(id runtime.NodeID) {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		s.ctrl.ReleaseFocus()
	}
}

func (h *Host) HasFocus(id runtime.NodeID) bool {
	if s := h.resolveSlot(id); s != nil && s.ctrl != Control.Nil {
		return s.ctrl.HasFocus()
	}
	return false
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
	focObjID := Object.Instance(foc.AsObject()).ID()
	for i := 1; i < len(h.slots); i++ {
		s := &h.slots[i]
		if s.alive && s.ctrl != Control.Nil && Object.Instance(s.ctrl.AsObject()).ID() == focObjID {
			return packNodeID(uint32(i), s.gen)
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
	cancel := runNodePropTween(s.node, s.ctrl, tw, func() {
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
