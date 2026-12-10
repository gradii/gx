package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// elemCursor tracks the open widget stack inside an Assembler during Mount.
type elemCursor struct {
	id        NodeID
	widget    WidgetDesc
	slot      *Slot
	savedSlot *Slot
}

type compFrame struct {
	prevBlock *BlockHead
	prevDyn   *DynamicBlock
	prevSlot  *Slot
}

type rootStyleInfo struct {
	recorded    bool
	baseTheme   BaseThemeKind
	baseLayout  style.LayoutSpec
	baseClasses []*style.Class
	baseConds   []CondClass
	condWatch   *BlockHead
}

// Assembler is the linear zero-VDOM instruction target executed by View.Mount.
type Assembler struct {
	tree      *Tree
	curBlock  *BlockHead
	curDyn    *DynamicBlock
	curSlot   *Slot
	compStack []compFrame
	elemStack []elemCursor
	rootNodes []NodeID
	rootStyle rootStyleInfo
}

func (m *Assembler) Tree() *Tree               { return m.tree }
func (m *Assembler) Host() Host                { return m.tree.host }
func (m *Assembler) Runtime() *signals.Runtime { return m.tree.rt }
func (m *Assembler) CurrentBlock() *BlockHead  { return m.curBlock }

// InitAOTBlock initializes a compiler-generated flat block struct (Option B .gx)
// and pushes it as the active component frame.
func (m *Assembler) InitAOTBlock(head *BlockHead, meta CompMeta, initFn func(*Ctx)) (*Ctx, func()) {
	compSlot := m.curSlot.newChildSlot()
	head.init(meta, m.tree, m.curBlock, compSlot, anim.TransitionSpec{})

	prevBlock, prevDyn, prevSlot := m.curBlock, m.curDyn, m.curSlot
	prevStack, prevRoots, prevStyle := m.elemStack, m.rootNodes, m.rootStyle
	m.curBlock = head
	m.curDyn = nil
	m.curSlot = compSlot
	m.elemStack = nil
	m.rootNodes = nil
	m.rootStyle = rootStyleInfo{}

	ctx := &Ctx{block: head}
	head.flags |= flagInInit
	if initFn != nil {
		initFn(ctx)
	}

	finish := func() {
		head.flags &^= flagInInit
		if (head.flags & flagEffHidden) != 0 {
			compSlot.setSubtreeVisible(m.tree.host, false)
		}
		m.curBlock, m.curDyn, m.curSlot = prevBlock, prevDyn, prevSlot
		m.elemStack, m.rootNodes, m.rootStyle = prevStack, prevRoots, prevStyle
	}
	return ctx, finish
}

// WatchBlock attaches a single coalesced CreateWatch onto a compiler-generated AOT BlockHead.
func (m *Assembler) WatchBlock(head *BlockHead, allowWrites bool, fn func()) {
	head.attachWatch(fn, allowWrites)
}

// BeginComp opens a DynamicBlock component boundary (used by inline scopes like ProvideScope).
func (m *Assembler) BeginComp(meta CompMeta) *Ctx {
	dyn := &DynamicBlock{}
	compSlot := m.curSlot.newChildSlot()
	dyn.BlockHead.init(meta, m.tree, m.curBlock, compSlot, anim.TransitionSpec{})
	m.compStack = append(m.compStack, compFrame{
		prevBlock: m.curBlock,
		prevDyn:   m.curDyn,
		prevSlot:  m.curSlot,
	})
	m.curBlock = &dyn.BlockHead
	m.curDyn = nil
	m.curSlot = compSlot
	dyn.flags |= flagInInit
	return &Ctx{block: &dyn.BlockHead}
}

func (m *Assembler) EndComp(c *Ctx) {
	if c != nil && c.block != nil {
		c.block.flags &^= flagInInit
		if (c.block.flags&flagEffHidden) != 0 && c.block.slot != nil {
			c.block.slot.setSubtreeVisible(m.tree.host, false)
		}
	}
	if n := len(m.compStack); n > 0 {
		top := m.compStack[n-1]
		m.compStack = m.compStack[:n-1]
		m.curBlock = top.prevBlock
		m.curDyn = top.prevDyn
		m.curSlot = top.prevSlot
	}
}

// MountDynamic mounts buildFn inside a DynamicBlock component frame, applying
// external single-root Mods and coalescing all dynamic bindings into 1 Watch.
func (m *Assembler) MountDynamic(meta CompMeta, externalMods Mods, initFn func(*Ctx), buildFn func(*Ctx) View) {
	dyn := &DynamicBlock{}
	compSlot := m.curSlot.newChildSlot()
	dyn.BlockHead.init(meta, m.tree, m.curBlock, compSlot, externalMods.Transition.Leave)

	prevBlock, prevDyn, prevSlot := m.curBlock, m.curDyn, m.curSlot
	prevStack, prevRoots, prevStyle := m.elemStack, m.rootNodes, m.rootStyle
	m.curBlock = &dyn.BlockHead
	m.curDyn = dyn
	m.curSlot = compSlot
	m.elemStack = nil
	m.rootNodes = nil
	m.rootStyle = rootStyleInfo{}

	ctx := &Ctx{block: &dyn.BlockHead}
	dyn.flags |= flagInInit
	if initFn != nil {
		initFn(ctx)
	}
	var body View
	if buildFn != nil {
		body = buildFn(ctx)
	}
	if body != nil {
		body.Mount(m)
	}
	dyn.flags &^= flagInInit

	m.ApplyExternalMods(&dyn.BlockHead, dyn, externalMods)
	if len(dyn.updaters) > 0 {
		updaters := dyn.updaters
		dyn.attachWatch(func() {
			for _, u := range updaters {
				u()
			}
		}, false)
	}
	if (dyn.flags & flagEffHidden) != 0 {
		compSlot.setSubtreeVisible(m.tree.host, false)
	}

	m.curBlock, m.curDyn, m.curSlot = prevBlock, prevDyn, prevSlot
	m.elemStack, m.rootNodes, m.rootStyle = prevStack, prevRoots, prevStyle
}

// ElemBegin creates a host widget, attaches it to the active virtual Slot, and
// pushes it onto the element cursor stack so child elements mount inside it.
func (m *Assembler) ElemBegin(w WidgetDesc) NodeID {
	id := m.tree.host.CreateNode(w)
	if m.curDyn != nil {
		m.curDyn.recordNode(id)
	} else if m.curBlock != nil {
		m.curBlock.ownedNodes++
	}
	leafSlot := m.curSlot.newChildSlot()
	leafSlot.attachNode(m.tree.host, id)

	if len(m.elemStack) == 0 {
		m.rootNodes = append(m.rootNodes, id)
	}

	saved := m.curSlot
	childContainerSlot := newRootSlot(id, SubSlotDefault)
	childContainerSlot.parent = leafSlot
	leafSlot.children = append(leafSlot.children, childContainerSlot)

	m.elemStack = append(m.elemStack, elemCursor{
		id:        id,
		widget:    w,
		slot:      childContainerSlot,
		savedSlot: saved,
	})
	m.curSlot = childContainerSlot
	return id
}

// ElemEnd pops the current widget from the element cursor stack.
func (m *Assembler) ElemEnd() {
	n := len(m.elemStack)
	if n == 0 {
		panic("gx/runtime: unbalanced ElemEnd")
	}
	top := m.elemStack[n-1]
	m.elemStack = m.elemStack[:n-1]
	m.curSlot = top.savedSlot
}

// SubSlotBegin switches child insertion of the current open container element to subSlot.
func (m *Assembler) SubSlotBegin(subSlot SubSlotID) *Slot {
	n := len(m.elemStack)
	if n == 0 {
		panic("gx/runtime: SubSlotBegin outside open element")
	}
	cur := &m.elemStack[n-1]
	prev := m.curSlot
	sub := newRootSlot(cur.id, subSlot)
	sub.parent = cur.slot.parent
	cur.slot.parent.children = append(cur.slot.parent.children, sub)
	m.curSlot = sub
	return prev
}

// SubSlotEnd restores the previous slot returned by SubSlotBegin.
func (m *Assembler) SubSlotEnd(prev *Slot) {
	m.curSlot = prev
}

// ApplyStyleAndMods merges internal base classes, dynamic conditional classes,
// layout specs, and external single-root Mods in deterministic cascade priority:
// [baseClasses < baseCondClasses < externalMods.Classes < externalMods.CondClasses].
func (m *Assembler) ApplyStyleAndMods(
	id NodeID,
	baseTheme BaseThemeKind,
	baseLayout style.LayoutSpec,
	baseClasses []*style.Class,
	baseConds []CondClass,
	ext Mods,
	dyn *DynamicBlock,
) {
	recordRoot := len(m.rootNodes) == 1 && m.rootNodes[0] == id && !m.rootStyle.recorded
	if recordRoot {
		m.rootStyle = rootStyleInfo{
			recorded:    true,
			baseTheme:   baseTheme,
			baseLayout:  baseLayout,
			baseClasses: baseClasses,
			baseConds:   baseConds,
		}
	}
	host := m.tree.host
	if ext.TestID != "" {
		host.SetTestID(id, ext.TestID)
	}
	if !ext.Transition.Enter.IsZero() {
		host.StartTransition(id, anim.Enter, ext.Transition.Enter, func() {})
	}

	hasDynamicCond := false
	for _, cc := range baseConds {
		if cc.When.IsReactive() {
			hasDynamicCond = true
			break
		}
	}
	if !hasDynamicCond {
		for _, cc := range ext.CondClasses {
			if cc.When.IsReactive() {
				hasDynamicCond = true
				break
			}
		}
	}

	evalClasses := func() ([]*style.Class, style.LayoutSpec) {
		total := len(baseClasses) + len(baseConds) + len(ext.Classes) + len(ext.CondClasses)
		var out []*style.Class
		if total > 0 {
			out = make([]*style.Class, 0, total)
			for _, c := range baseClasses {
				if c != nil {
					out = append(out, c)
				}
			}
			for _, cc := range baseConds {
				if cc.Class != nil && cc.When.Get() {
					out = append(out, cc.Class)
				}
			}
			for _, c := range ext.Classes {
				if c != nil {
					out = append(out, c)
				}
			}
			for _, cc := range ext.CondClasses {
				if cc.Class != nil && cc.When.Get() {
					out = append(out, cc.Class)
				}
			}
		}
		var classLayout style.LayoutSpec
		for _, c := range out {
			classLayout = classLayout.Merge(c.Layout())
		}
		finalLayout := classLayout.Merge(baseLayout).Merge(ext.Layout)
		return out, finalLayout
	}

	if !hasDynamicCond {
		cls, lay := evalClasses()
		if len(cls) > 0 {
			host.SetClasses(id, baseTheme, cls)
		}
		if lay.Mask != 0 {
			host.SetLayout(id, lay)
		}
	} else {
		syncStyle := func() {
			cls, lay := evalClasses()
			host.SetClasses(id, baseTheme, cls)
			if lay.Mask != 0 {
				host.SetLayout(id, lay)
			}
		}
		if dyn != nil {
			dyn.AddUpdater(syncStyle)
		} else {
			sub := &BlockHead{}
			sub.init(CompMeta{Kind: "ClassCond"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			sub.attachWatch(syncStyle, false)
			if recordRoot {
				m.rootStyle.condWatch = sub
			}
		}
	}

	if ext.Tooltip.IsSet() && TooltipPropID != 0 {
		if lit, ok := ext.Tooltip.Static(); ok {
			host.SetString(id, TooltipPropID, lit)
		} else {
			var init bool
			var prev string
			syncTip := func() {
				tip := ext.Tooltip.Get()
				if !init || tip != prev {
					prev = tip
					init = true
					host.SetString(id, TooltipPropID, tip)
				}
			}
			if dyn != nil {
				dyn.AddUpdater(syncTip)
			} else {
				sub := &BlockHead{}
				sub.init(CompMeta{Kind: "Tooltip"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
				sub.attachWatch(syncTip, false)
			}
		}
	}

	if ext.Hidden.IsSet() {
		if lit, ok := ext.Hidden.Static(); ok {
			host.SetVisible(id, !lit)
		} else {
			var init bool
			var prev bool
			syncVis := func() {
				h := ext.Hidden.Get()
				if !init || h != prev {
					prev = h
					init = true
					host.SetVisible(id, !h)
				}
			}
			if dyn != nil {
				dyn.AddUpdater(syncVis)
			} else {
				sub := &BlockHead{}
				sub.init(CompMeta{Kind: "Hidden"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
				sub.attachWatch(syncVis, false)
			}
		}
	}
}

// ApplyExternalMods enforces zero-wrapper single-root vs multi-root component forwarding.
func (m *Assembler) ApplyExternalMods(head *BlockHead, dyn *DynamicBlock, ext Mods) {
	if ext.Hidden.IsSet() {
		if lit, ok := ext.Hidden.Static(); ok {
			head.setSelfHidden(lit)
		} else {
			parentBlock := head.parent
			if parentBlock == nil {
				parentBlock = head
			}
			ctrl := &BlockHead{}
			ctrl.init(CompMeta{Kind: "CompHidden", Name: head.meta.Name}, m.tree, parentBlock, nil, anim.TransitionSpec{})
			head.scope.OnDestroy(ctrl.scope.Destroy)
			ctrl.attachWatch(func() {
				head.setSelfHidden(ext.Hidden.Get())
			}, true)
		}
	}

	if !ext.HasLayoutOrClass() && ext.TestID == "" && ext.Transition.Enter.IsZero() {
		return
	}
	if len(m.rootNodes) != 1 {
		panic(fmt.Sprintf(
			"gx/runtime: component %s has %d root nodes (multi-root fragment); external layout/class modifiers require a single root widget or explicit component inputs",
			head.Path(), len(m.rootNodes),
		))
	}
	rootID := m.rootNodes[0]
	noHiddenExt := ext
	noHiddenExt.Hidden = In[bool]{}
	hasStyleOrLayout := noHiddenExt.Layout.Mask != 0 || len(noHiddenExt.Classes) > 0 || len(noHiddenExt.CondClasses) > 0
	if !hasStyleOrLayout {
		// Fast path: external Mods only sets Tooltip, TestID, and/or Enter Transition,
		// so forward those onto rootID without re-applying or duplicating base classes.
		m.ApplyStyleAndMods(rootID, BaseControl, style.LayoutSpec{}, nil, nil, noHiddenExt, dyn)
		return
	}
	if m.rootStyle.condWatch != nil {
		m.rootStyle.condWatch.scope.Destroy()
		m.rootStyle.condWatch = nil
	}
	bt := BaseControl
	if m.rootStyle.recorded {
		bt = m.rootStyle.baseTheme
	}
	m.ApplyStyleAndMods(
		rootID,
		bt,
		m.rootStyle.baseLayout,
		m.rootStyle.baseClasses,
		m.rootStyle.baseConds,
		noHiddenExt,
		dyn,
	)
}

// MountHiddenChildren mounts child inside a container node's current Slot under a
// visibility-suspending child BlockHead so hidden={true} suspends all descendant
// watches (0 CPU) and flushes deferred updates before flipping SetVisible(true).
func (m *Assembler) MountHiddenChildren(containerID NodeID, hidden In[bool], child View) {
	hBlock := &BlockHead{}
	hBlock.init(CompMeta{Kind: "HiddenScope"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
	if hidden.IsSet() {
		if lit, ok := hidden.Static(); ok {
			hBlock.setSelfHidden(lit)
			m.tree.host.SetVisible(containerID, !lit)
		} else {
			ctrl := &BlockHead{}
			ctrl.init(CompMeta{Kind: "HiddenCtrl"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			hBlock.scope.OnDestroy(ctrl.scope.Destroy)
			ctrl.attachWatch(func() {
				h := hidden.Get()
				hBlock.setSelfHidden(h)
				m.tree.host.SetVisible(containerID, !h)
			}, true)
		}
	}
	if child != nil {
		subAsm := &Assembler{
			tree:     m.tree,
			curBlock: hBlock,
			curSlot:  m.curSlot,
		}
		child.Mount(subAsm)
	}
}

// BindControlRef binds a ControlHandle Ref to id and automatically clears it when the current block unmounts.
func (m *Assembler) BindControlRef(ref *Ref[ControlHandle], id NodeID) {
	if ref == nil {
		return
	}
	ref.Set(NewControlHandle(m.tree.host, id))
	if m.curBlock != nil && m.curBlock.scope != nil {
		m.curBlock.scope.OnDestroy(ref.Clear)
	}
}

// Project mounts a default or named slot View in the current virtual Slot (0 extra wrapper nodes).
func (m *Assembler) Project(slotView View) {
	if slotView != nil {
		slotView.Mount(m)
	}
}

// ProjectOr mounts slotView if non-nil, otherwise mounts fallback.
func (m *Assembler) ProjectOr(slotView View, fallback View) {
	if slotView != nil {
		slotView.Mount(m)
	} else if fallback != nil {
		fallback.Mount(m)
	}
}
