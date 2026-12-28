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

// aotFrame stores a pushed component or embedded sub-block frame on Assembler's
// preallocated value-slice stack (modeled on Angular LFrame enterView/leaveView
// in packages/core/src/render3/state.ts, eliminating heap-escaping _finish closures).
type aotFrame struct {
	head              *BlockHead
	compSlot          *Slot
	extMods           Mods
	deferredRootWatch func()
	prevBlock         *BlockHead
	prevDyn           *DynamicBlock
	prevSlot          *Slot
	prevStyle         rootStyleInfo
	prevElemBase      int
	prevRootBase      int
	hasExtMods        bool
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
	aotStack  []aotFrame
	elemStack []elemCursor
	rootNodes []NodeID
	elemBase  int
	rootBase  int
	rootStyle rootStyleInfo

	aotBuf  [8]aotFrame
	elemBuf [16]elemCursor
	rootBuf [16]NodeID
}

func (m *Assembler) ensureScratchSlices() {
	if m.aotStack == nil {
		m.aotStack = m.aotBuf[:0]
	}
	if m.elemStack == nil {
		m.elemStack = m.elemBuf[:0]
	}
	if m.rootNodes == nil {
		m.rootNodes = m.rootBuf[:0]
	}
}

func (m *Assembler) currentRootNodes() []NodeID {
	return m.rootNodes[m.rootBase:]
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

// Origin returns the logical parent Origin scoped to the currently assembling BlockHead.
func (m *Assembler) Origin() Origin       { return Origin{block: m.curBlock} }
func (m *Assembler) PortalOrigin() Origin { return Origin{block: m.curBlock} }

// OnDestroy attaches a cleanup callback directly to the currently assembling BlockHead.
func (m *Assembler) OnDestroy(fn func()) {
	if fn != nil && m.curBlock != nil && m.curBlock.scope != nil {
		m.curBlock.scope.OnDestroy(fn)
	}
}

// EnterAOT initializes a compiler-generated flat component block struct (Option B .gx)
// and pushes its frame onto Assembler's value-slice stack (zero _finish closure allocation).
// DI Provide/Inject permissions are open strictly during initFn and closed before template assembly.
func (m *Assembler) EnterAOT(head *BlockHead, tview *TView, extMods Mods, initFn func(*Ctx)) {
	m.ensureScratchSlices()
	compSlot := m.curSlot.newChildSlot()
	compSlot.setDefaultLeave(extMods.Transition.Leave)
	head.init(tview, m.tree, m.curBlock, compSlot, extMods.Transition.Leave)
	m.applyComponentHidden(head, extMods.Hidden)

	m.aotStack = append(m.aotStack, aotFrame{
		head:         head,
		compSlot:     compSlot,
		extMods:      extMods,
		prevBlock:    m.curBlock,
		prevDyn:      m.curDyn,
		prevSlot:     m.curSlot,
		prevStyle:    m.rootStyle,
		prevElemBase: m.elemBase,
		prevRootBase: m.rootBase,
		hasExtMods:   true,
	})
	m.curBlock = head
	m.curDyn = nil
	m.curSlot = compSlot
	m.elemBase = len(m.elemStack)
	m.rootBase = len(m.rootNodes)
	m.rootStyle = rootStyleInfo{}

	if initFn != nil {
		ctx := Ctx{block: head}
		runConstructorScope(head, func() {
			initFn(&ctx)
		})
	}
}

// EnterAOTSub initializes a compiler-generated embedded branch/row sub-block without
// external component Mods or constructor hooks.
func (m *Assembler) EnterAOTSub(head *BlockHead, tview *TView) {
	m.ensureScratchSlices()
	compSlot := m.curSlot.newChildSlot()
	head.init(tview, m.tree, m.curBlock, compSlot, anim.TransitionSpec{})

	m.aotStack = append(m.aotStack, aotFrame{
		head:         head,
		compSlot:     compSlot,
		prevBlock:    m.curBlock,
		prevDyn:      m.curDyn,
		prevSlot:     m.curSlot,
		prevStyle:    m.rootStyle,
		prevElemBase: m.elemBase,
		prevRootBase: m.rootBase,
	})
	m.curBlock = head
	m.curDyn = nil
	m.curSlot = compSlot
	m.elemBase = len(m.elemStack)
	m.rootBase = len(m.rootNodes)
	m.rootStyle = rootStyleInfo{}
}

// LeaveAOT finalizes the active AOT frame, applying external single-root Mods (if not
// already applied prior to WatchBlock), syncing initial effective hidden state, firing
// OnMount hooks, and restoring the parent frame in O(1).
func (m *Assembler) LeaveAOT() {
	n := len(m.aotStack)
	if n == 0 {
		panic("gx/runtime: unbalanced LeaveAOT")
	}
	f := m.aotStack[n-1]
	m.aotStack[n-1] = aotFrame{}
	m.aotStack = m.aotStack[:n-1]

	head := f.head
	if f.deferredRootWatch != nil {
		if head.watch == nil {
			head.attachWatch(f.deferredRootWatch, false)
		} else {
			sub := &BlockHead{}
			sub.init(&TViewTooltip, m.tree, head, nil, anim.TransitionSpec{})
			sub.attachWatch(f.deferredRootWatch, false)
		}
	}
	if f.hasExtMods && (head.flags&flagExtModsApplied) == 0 {
		m.ApplyExternalMods(head, nil, f.extMods)
	}
	closeProvideScope(head)
	if (head.flags & flagHidden) != 0 {
		f.compSlot.setHidden(m.tree.host, true)
	}
	head.fireOnMount()

	if len(m.elemStack) > m.elemBase {
		clear(m.elemStack[m.elemBase:])
		m.elemStack = m.elemStack[:m.elemBase]
	}
	m.rootNodes = m.rootNodes[:m.rootBase]
	m.curBlock = f.prevBlock
	m.curDyn = f.prevDyn
	m.curSlot = f.prevSlot
	m.rootStyle = f.prevStyle
	m.elemBase = f.prevElemBase
	m.rootBase = f.prevRootBase
}

// WatchBlock attaches a single coalesced CreateWatch onto a compiler-generated AOT BlockHead.
func (m *Assembler) WatchBlock(head *BlockHead, allowWrites bool, fn func()) {
	head.attachWatch(fn, allowWrites)
}

// MountDynamic mounts buildFn inside a DynamicBlock component frame using a shared *TView descriptor.
func (m *Assembler) MountDynamic(tview *TView, externalMods Mods, initFn func(*Ctx), buildFn func(*Ctx) View) {
	m.ensureScratchSlices()
	dyn := &DynamicBlock{}
	compSlot := m.curSlot.newChildSlot()
	compSlot.setDefaultLeave(externalMods.Transition.Leave)
	dyn.BlockHead.init(tview, m.tree, m.curBlock, compSlot, externalMods.Transition.Leave)
	m.applyComponentHidden(&dyn.BlockHead, externalMods.Hidden)

	prevBlock, prevDyn, prevSlot := m.curBlock, m.curDyn, m.curSlot
	prevElemBase, prevRootBase, prevStyle := m.elemBase, m.rootBase, m.rootStyle
	curElemBase, curRootBase := len(m.elemStack), len(m.rootNodes)
	m.curBlock = &dyn.BlockHead
	m.curDyn = dyn
	m.curSlot = compSlot
	m.elemBase = curElemBase
	m.rootBase = curRootBase
	m.rootStyle = rootStyleInfo{}

	ctx := Ctx{block: &dyn.BlockHead}
	var body View
	runConstructorScope(&dyn.BlockHead, func() {
		if initFn != nil {
			initFn(&ctx)
		}
		if buildFn != nil {
			body = buildFn(&ctx)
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
	if (dyn.flags & flagHidden) != 0 {
		compSlot.setHidden(m.tree.host, true)
	}
	dyn.fireOnMount()

	if len(m.elemStack) > curElemBase {
		clear(m.elemStack[curElemBase:])
		m.elemStack = m.elemStack[:curElemBase]
	}
	m.rootNodes = m.rootNodes[:curRootBase]
	m.curBlock, m.curDyn, m.curSlot = prevBlock, prevDyn, prevSlot
	m.elemBase, m.rootBase, m.rootStyle = prevElemBase, prevRootBase, prevStyle
}

// ElemBegin creates a host widget, attaches it to the active virtual Slot, and
// pushes it onto the element cursor stack so child elements mount inside it.
func (m *Assembler) ElemBegin(w WidgetDesc) NodeID {
	m.ensureScratchSlices()
	id := m.tree.host.CreateNode(w)
	if m.curDyn != nil {
		m.curDyn.recordNode(id)
	} else if m.curBlock != nil {
		m.curBlock.ownedNodes++
	}
	leafSlot := m.curSlot.newChildSlot()
	leafSlot.attachNode(m.tree.host, id)

	if len(m.elemStack) == m.elemBase {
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
	if n <= m.elemBase {
		panic("gx/runtime: unbalanced ElemEnd")
	}
	top := m.elemStack[n-1]
	m.elemStack[n-1] = elemCursor{}
	m.elemStack = m.elemStack[:n-1]
	m.curSlot = top.savedSlot
}

// SubSlotBegin switches child insertion of the current open container element to subSlot.
func (m *Assembler) SubSlotBegin(subSlot SubSlotID) *Slot {
	n := len(m.elemStack)
	if n <= m.elemBase {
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

// PinNodeSlot resolves id's dedicated leaf Slot in O(1) during assembly,
// promoting an inline single-leaf Slot when needed so subsequent siblings
// cannot relocate id to a different Slot.
func (m *Assembler) PinNodeSlot(id NodeID) *Slot {
	if n := len(m.elemStack); n > m.elemBase && m.elemStack[n-1].id == id && m.elemStack[n-1].slot != nil {
		return m.elemStack[n-1].slot.parent
	}
	if m.curSlot != nil {
		if m.curSlot.node == id {
			m.curSlot.promoteOwnNode()
			return m.curSlot.children[0]
		}
		if cs := m.curSlot.children; len(cs) > 0 && cs[len(cs)-1].node == id {
			return cs[len(cs)-1]
		}
		return m.curSlot.findMountedLeafSlot(id)
	}
	return nil
}

// SetNodeHidden records a native widget's own hidden state on its Slot so
// enclosing @show / hidden regions never overwrite element-level hidden.
func (m *Assembler) SetNodeHidden(id NodeID, hidden bool) {
	if leaf := m.PinNodeSlot(id); leaf != nil {
		leaf.SetNodeHidden(m.tree.host, hidden)
		return
	}
	m.tree.host.SetVisible(id, !hidden)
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
