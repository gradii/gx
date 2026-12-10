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
	if !ext.Transition.Enter.IsZero() {
		host.StartTransition(id, anim.Enter, ext.Transition.Enter, func() {})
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

// ExtCondMask evaluates external Mods.CondClasses into bits 16..31 of a packed uint32
// class bitmask (returning 0 immediately in 1 branch when ext.CondClasses is empty).
func ExtCondMask(ext Mods) uint32 {
	if len(ext.CondClasses) == 0 {
		return 0
	}
	return evalExtCondMask(ext.CondClasses)
}

func evalExtCondMask(conds []CondClass) uint32 {
	var mask uint32
	limit := len(conds)
	if limit > 16 {
		limit = 16
	}
	for i := 0; i < limit; i++ {
		if conds[i].Class != nil && conds[i].When.Get() {
			mask |= uint32(1) << (16 + uint(i))
		}
	}
	return mask
}

// SyncClasses merges baseClasses and active condClasses (selected by mask) on a stack
// buffer and writes SetClasses / SetLayout to host with zero heap allocations.
func SyncClasses(
	host Host,
	id NodeID,
	baseTheme BaseThemeKind,
	baseClasses []*style.Class,
	condClasses []*style.Class,
	mask uint64,
	baseLayout style.LayoutSpec,
	isUpdate bool,
) {
	var buf [12]*style.Class
	out := buf[:0]
	var classLayout style.LayoutSpec
	for _, c := range baseClasses {
		if c != nil {
			out = append(out, c)
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	for i, c := range condClasses {
		if c != nil && (mask&(uint64(1)<<uint(i))) != 0 {
			out = append(out, c)
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	if isUpdate || len(out) > 0 {
		host.SetClasses(id, baseTheme, out)
	}
	finalLayout := classLayout.Merge(baseLayout)
	if finalLayout.Mask != 0 {
		host.SetLayout(id, finalLayout)
	}
}

// SyncRootClasses merges baseClasses, active internal condClasses (bits 0..15 of mask),
// external Mods.Classes, and active external Mods.CondClasses (bits 16..31 of mask) on
// a stack buffer in deterministic cascade order with zero heap allocations.
func SyncRootClasses(
	host Host,
	id NodeID,
	baseTheme BaseThemeKind,
	baseClasses []*style.Class,
	condClasses []*style.Class,
	mask uint32,
	baseLayout style.LayoutSpec,
	ext Mods,
	isUpdate bool,
) {
	var buf [12]*style.Class
	out := buf[:0]
	var classLayout style.LayoutSpec
	for _, c := range baseClasses {
		if c != nil {
			out = append(out, c)
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	for i, c := range condClasses {
		if c != nil && (mask&(uint32(1)<<uint(i))) != 0 {
			out = append(out, c)
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	for _, c := range ext.Classes {
		if c != nil {
			out = append(out, c)
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	for i := range ext.CondClasses {
		c := ext.CondClasses[i].Class
		if c == nil {
			continue
		}
		var active bool
		if i < 16 {
			active = (mask & (uint32(1) << (16 + uint(i)))) != 0
		} else {
			active = ext.CondClasses[i].When.Get()
		}
		if active {
			out = append(out, c)
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	if isUpdate || len(out) > 0 {
		host.SetClasses(id, baseTheme, out)
	}
	finalLayout := classLayout.Merge(baseLayout).Merge(ext.Layout)
	if finalLayout.Mask != 0 {
		host.SetLayout(id, finalLayout)
	}
}
