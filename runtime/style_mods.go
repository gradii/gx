package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
)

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
	roots := m.currentRootNodes()
	recordRoot := len(roots) == 1 && roots[0] == id && !m.rootStyle.recorded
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
	if !ext.Transition.IsZero() {
		m.BindTransition(id, ext.Transition)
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
			sub.init(&TViewClassCond, m.tree, m.curBlock, nil, anim.TransitionSpec{})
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
				sub.init(&TViewTooltip, m.tree, m.curBlock, nil, anim.TransitionSpec{})
				sub.attachWatch(syncTip, false)
			}
		}
	}

	if ext.Hidden.IsSet() {
		leafSlot := m.pinNodeSlot(id)
		setHidden := func(h bool) {
			if leafSlot != nil {
				leafSlot.setNodeHidden(host, h)
				return
			}
			host.SetVisible(id, !h)
		}
		if lit, ok := ext.Hidden.Static(); ok {
			setHidden(lit)
		} else {
			var init bool
			var prev bool
			syncVis := func() {
				h := ext.Hidden.Get()
				if !init || h != prev {
					prev = h
					init = true
					setHidden(h)
				}
			}
			if dyn != nil {
				dyn.AddUpdater(syncVis)
			} else {
				sub := &BlockHead{}
				sub.init(&TViewHidden, m.tree, m.curBlock, nil, anim.TransitionSpec{})
				sub.attachWatch(syncVis, false)
			}
		}
	}
}

func (m *Assembler) applyComponentHidden(head *BlockHead, hidden In[bool]) {
	head.flags |= flagHiddenApplied
	if !hidden.IsSet() {
		return
	}
	if lit, ok := hidden.Static(); ok {
		head.setHidden(lit)
		return
	}
	parentBlock := head.parent
	if parentBlock == nil {
		parentBlock = head
	}
	ctrl := &BlockHead{}
	ctrl.init(&TViewCompHidden, m.tree, parentBlock, nil, anim.TransitionSpec{})
	head.scope.OnDestroy(ctrl.scope.Destroy)
	ctrl.attachWatch(func() {
		h := hidden.Get()
		m.tree.rt.UntrackDo(func() {
			head.setHidden(h)
		})
	}, false)
}

// ApplyExternalMods enforces zero-wrapper single-root vs multi-root component forwarding.
func (m *Assembler) ApplyExternalMods(head *BlockHead, dyn *DynamicBlock, ext Mods) {
	head.flags |= flagExtModsApplied
	if (head.flags & flagHiddenApplied) == 0 {
		m.applyComponentHidden(head, ext.Hidden)
	}

	if !ext.HasLayoutOrClass() && ext.TestID == "" && ext.Transition.IsZero() {
		return
	}
	roots := m.currentRootNodes()
	if len(roots) != 1 {
		panic(fmt.Sprintf(
			"gx/runtime: component %s has %d root nodes (multi-root fragment); external layout/class modifiers require a single root widget or explicit component inputs",
			head.Path(), len(roots),
		))
	}
	rootID := roots[0]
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
	leafSlot := m.pinNodeSlot(containerID)
	setContainerHidden := func(h bool) {
		if leafSlot != nil {
			leafSlot.setNodeHidden(m.tree.host, h)
			return
		}
		m.tree.host.SetVisible(containerID, !h)
	}
	hBlock := &BlockHead{}
	hBlock.init(&TViewHiddenScope, m.tree, m.curBlock, nil, anim.TransitionSpec{})
	if hidden.IsSet() {
		if lit, ok := hidden.Static(); ok {
			hBlock.setHidden(lit)
			setContainerHidden(lit)
		} else {
			ctrl := &BlockHead{}
			ctrl.init(&TViewHiddenCtrl, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			hBlock.scope.OnDestroy(ctrl.scope.Destroy)
			ctrl.attachWatch(func() {
				h := hidden.Get()
				m.tree.rt.UntrackDo(func() {
					hBlock.setHidden(h)
					setContainerHidden(h)
				})
			}, false)
		}
	}
	if child != nil {
		func() {
			subAsm, saved := m.tree.enterSubtree(hBlock, m.curSlot)
			defer m.tree.leaveSubtree(saved)
			child.Mount(subAsm)
		}()
	}
}
