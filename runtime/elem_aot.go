package runtime

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
)

func applyStaticClassesAndLayout(host Host, id NodeID, baseTheme BaseThemeKind, classes []*style.Class, layout style.LayoutSpec) {
	var classLayout style.LayoutSpec
	hasClass := false
	for _, c := range classes {
		if c != nil {
			hasClass = true
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	if hasClass {
		host.SetClasses(id, baseTheme, classes)
	}
	finalLayout := classLayout.Merge(layout)
	if finalLayout.Mask != 0 {
		host.SetLayout(id, finalLayout)
	}
}

// ElemLeaf creates and attaches a childless native widget without pushing an element
// container frame or allocating a child-container Slot (modeled on Angular Ivy ɵɵelement).
func (m *Assembler) ElemLeaf(w WidgetDesc, classes []*style.Class, layout style.LayoutSpec) NodeID {
	m.ensureScratchSlices()
	host := m.tree.host
	id := host.CreateNode(w)
	if m.curDyn != nil {
		m.curDyn.recordNode(id)
	} else if m.curBlock != nil {
		m.curBlock.ownedNodes++
	}
	m.curSlot.attachLeafNode(host, id)
	if len(m.elemStack) == m.elemBase {
		m.rootNodes = append(m.rootNodes, id)
	}
	if len(classes) > 0 || layout.Mask != 0 {
		applyStaticClassesAndLayout(host, id, w.BaseTheme, classes, layout)
	}
	return id
}

// ElemBeginStyled creates and pushes a container widget and applies its static classes
// and folded layout in a single pass.
func (m *Assembler) ElemBeginStyled(w WidgetDesc, classes []*style.Class, layout style.LayoutSpec) NodeID {
	id := m.ElemBegin(w)
	if len(classes) > 0 || layout.Mask != 0 {
		applyStaticClassesAndLayout(m.tree.host, id, w.BaseTheme, classes, layout)
	}
	return id
}

// ElemLeafRoot creates a childless single-root native widget for an AOT component and
// fuses external Mods (Classes, CondClasses, Layout, TestID, Tooltip, Enter Transition)
// into a single pass without redundant SetClasses calls.
func (m *Assembler) ElemLeafRoot(
	head *BlockHead,
	w WidgetDesc,
	classes []*style.Class,
	layout style.LayoutSpec,
	ext Mods,
	deferClassSync bool,
) NodeID {
	m.ensureScratchSlices()
	host := m.tree.host
	id := host.CreateNode(w)
	if m.curDyn != nil {
		m.curDyn.recordNode(id)
	} else if m.curBlock != nil {
		m.curBlock.ownedNodes++
	}
	m.curSlot.attachLeafNode(host, id)
	if len(m.elemStack) == m.elemBase {
		m.rootNodes = append(m.rootNodes, id)
	}
	m.applyRootMods(head, id, w.BaseTheme, classes, layout, ext, deferClassSync)
	return id
}

// ElemBeginRoot creates and pushes a container single-root native widget for an AOT
// component and fuses external Mods into a single pass.
func (m *Assembler) ElemBeginRoot(
	head *BlockHead,
	w WidgetDesc,
	classes []*style.Class,
	layout style.LayoutSpec,
	ext Mods,
	deferClassSync bool,
) NodeID {
	id := m.ElemBegin(w)
	m.applyRootMods(head, id, w.BaseTheme, classes, layout, ext, deferClassSync)
	return id
}

func hasReactiveConds(conds []CondClass) bool {
	for i := range conds {
		if conds[i].When.IsReactive() {
			return true
		}
	}
	return false
}

func (m *Assembler) deferRootUpdater(head *BlockHead, tview *TView, fn func()) {
	n := len(m.aotStack)
	if n == 0 || m.aotStack[n-1].head != head {
		sub := &BlockHead{}
		sub.init(tview, m.tree, head, nil, anim.TransitionSpec{})
		sub.attachWatch(fn, false)
		return
	}
	prev := m.aotStack[n-1].deferredRootWatch
	if prev == nil {
		m.aotStack[n-1].deferredRootWatch = fn
	} else {
		m.aotStack[n-1].deferredRootWatch = func() {
			prev()
			fn()
		}
	}
}

func (m *Assembler) applyRootMods(
	head *BlockHead,
	id NodeID,
	baseTheme BaseThemeKind,
	classes []*style.Class,
	layout style.LayoutSpec,
	ext Mods,
	deferClassSync bool,
) {
	head.flags |= flagExtModsApplied
	host := m.tree.host
	if ext.TestID != "" {
		host.SetTestID(id, ext.TestID)
	}
	if !ext.Transition.IsZero() {
		m.BindTransition(id, ext.Transition)
	}
	if !deferClassSync {
		if !hasReactiveConds(ext.CondClasses) {
			SyncRootClasses(host, id, baseTheme, classes, nil, ExtCondMask(ext), layout, ext, false)
		} else {
			var init bool
			var prevMask uint32
			m.deferRootUpdater(head, &TViewClassCond, func() {
				mask := ExtCondMask(ext)
				if !init || mask != prevMask {
					prevMask = mask
					SyncRootClasses(host, id, baseTheme, classes, nil, mask, layout, ext, init)
					init = true
				}
			})
		}
	}
	if ext.Tooltip.IsSet() && TooltipPropID != 0 {
		if lit, ok := ext.Tooltip.Static(); ok {
			host.SetString(id, TooltipPropID, lit)
		} else {
			var init bool
			var prev string
			m.deferRootUpdater(head, &TViewTooltip, func() {
				tip := ext.Tooltip.Get()
				if !init || tip != prev {
					prev = tip
					init = true
					host.SetString(id, TooltipPropID, tip)
				}
			})
		}
	}
}

// SetDefaultTestID sets testID on id unless an external Mods.TestID already overrode it.
func (m *Assembler) SetDefaultTestID(id NodeID, testID string, ext Mods) {
	if testID != "" && ext.TestID == "" {
		m.tree.host.SetTestID(id, testID)
	}
}

// StartEnterTransition starts an enter transition on id if enter is non-zero.
func (m *Assembler) StartEnterTransition(id NodeID, enter anim.TransitionSpec) {
	if !enter.IsZero() {
		m.tree.host.StartTransition(id, anim.Enter, enter, func() {})
	}
}

// BindTransition starts trans.Enter on id and binds trans.Leave onto id's virtual leaf Slot
// so structural branch/row unmounts play two-phase LeaveHold without double-evaluating trans.
func (m *Assembler) BindTransition(id NodeID, trans anim.Transition) {
	if !trans.Enter.IsZero() {
		m.tree.host.StartTransition(id, anim.Enter, trans.Enter, func() {})
	}
	if !trans.Leave.IsZero() {
		var leaf *Slot
		if n := len(m.elemStack); n > m.elemBase && m.elemStack[n-1].id == id && m.elemStack[n-1].slot != nil {
			leaf = m.elemStack[n-1].slot.parent
		} else if s := m.curSlot; s != nil {
			if s.node == id {
				leaf = s
			} else if cs := s.children; len(cs) > 0 && cs[len(cs)-1].node == id {
				leaf = cs[len(cs)-1]
			} else {
				leaf = s.findMountedLeafSlot(id)
			}
		}
		leaf.setDefaultLeave(trans.Leave)
	}
}
