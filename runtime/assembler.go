package runtime

import (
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

// Injector returns a zero-allocation DI lookup handle scoped to the currently
// assembling BlockHead (valid during View.Mount assembly).
func (m *Assembler) Injector() Injector {
	return Injector{block: m.curBlock}
}

// OnDestroy attaches a cleanup callback directly to the currently assembling BlockHead.
func (m *Assembler) OnDestroy(fn func()) {
	if fn != nil && m.curBlock != nil && m.curBlock.scope != nil {
		m.curBlock.scope.OnDestroy(fn)
	}
}

// InitAOTBlock initializes a compiler-generated flat block struct (Option B .gx)
// and pushes it as the active component frame. Note that DI Provide/Inject permissions
// are open strictly during initFn(ctx) and closed immediately before template assembly.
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
	if initFn != nil {
		runConstructorScope(head, func() {
			initFn(ctx)
		})
	}

	finish := func() {
		closeProvideScope(head)
		if (head.flags & flagEffHidden) != 0 {
			compSlot.setSubtreeVisible(m.tree.host, false)
		}
		head.fireOnMount()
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
	openProvideScope(&dyn.BlockHead)
	return &Ctx{block: &dyn.BlockHead}
}

func (m *Assembler) EndComp(c *Ctx) {
	if c != nil && c.block != nil {
		closeProvideScope(c.block)
		if (c.block.flags&flagEffHidden) != 0 && c.block.slot != nil {
			c.block.slot.setSubtreeVisible(m.tree.host, false)
		}
		c.block.fireOnMount()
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
// DI Provide/Inject permissions are open strictly while constructing the blueprint
// (initFn + buildFn) and closed BEFORE mounting the returned child View and watches.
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
	var body View
	runConstructorScope(&dyn.BlockHead, func() {
		if initFn != nil {
			initFn(ctx)
		}
		if buildFn != nil {
			body = buildFn(ctx)
		}
	})
	if body != nil {
		body.Mount(m)
	}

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
	dyn.fireOnMount()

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

// BindControlRef binds a ControlHandle Ref to id and automatically clears it when
// the owning block unmounts (unless ref was already rebound to a newer NodeID).
func (m *Assembler) BindControlRef(ref *Ref[ControlHandle], id NodeID) {
	if ref == nil {
		return
	}
	ref.bindNode(NewControlHandle(m.tree.host, id), id)
	m.OnDestroy(func() {
		ref.ClearIfNode(id)
	})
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
