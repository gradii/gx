package godot

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/Container"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/Tween"
	"graphics.gd/variant/Object"
)

const (
	slotIndexBits = 20
	slotIndexMask = (1 << slotIndexBits) - 1
	slotGenMask   = (1 << (32 - slotIndexBits)) - 1
)

const (
	slotExpandH uint8 = 1 << iota
	slotExpandV
)

func packNodeID(idx uint32, gen uint16) runtime.NodeID {
	return runtime.NodeID((uint32(gen)&slotGenMask)<<slotIndexBits | (idx & slotIndexMask))
}

func unpackNodeID(id runtime.NodeID) (idx uint32, gen uint16) {
	v := uint32(id)
	return v & slotIndexMask, uint16((v >> slotIndexBits) & slotGenMask)
}

type slotTweenEntry struct {
	seq     uint64
	channel string
	cancel  func()
}

// nodeSlot stores a live or pooled Godot scene node entry inside Host's dense
// generational table so zero Go pointers ever cross into Godot C++ metadata.
type nodeSlot struct {
	gen                    uint16
	alive                  bool
	external               bool
	contChecked            bool
	isContainer            bool
	inPlainControl         bool
	titleBar               bool
	disabled               bool
	inert                  bool
	autoFocus              bool
	leaving                bool
	hasHoverHook           bool
	pointerInside          bool
	hasExplicitFocusMode   bool
	hasExplicitMouseFilter bool
	hasPointerHandler      bool
	hasTooltip             bool
	hasClickFocus          bool
	hasExplicitAnchors     bool
	hasExplicitPatch       bool
	hasExplicitPivot       bool
	hasExplicitPos         bool
	explicitPos            style.Vec2
	expandAxes             uint8
	explicitFocusMode      style.FocusMode
	defaultMouseFilter     Control.MouseFilter
	explicitMouseFilter    Control.MouseFilter
	widget                 runtime.WidgetDesc
	node                   Node.Instance
	ctrl                   Control.Instance
	box                    *trampolineBox
	tree                   *treeState
	custom                 CustomWidgetInstance
	testID                 string
	classVariation         string
	explicitVariation      string
	cancelTween            func()
	propTweens             []slotTweenEntry
	extTweens              []Tween.Instance
}

func (s *nodeSlot) isPlainParent() bool {
	if !s.contChecked {
		s.contChecked = true
		if s.node != Node.Nil {
			_, s.isContainer = Object.As[Container.Instance](s.node)
		}
	}
	return s.node != Node.Nil && !s.isContainer
}

func (s *nodeSlot) syncThemeVariation() {
	if s == nil || s.ctrl == Control.Nil {
		return
	}
	eff := s.explicitVariation
	if eff == "" {
		eff = s.classVariation
	}
	s.ctrl.SetThemeTypeVariation(eff)
}

// syncMouseFilter derives the physical Godot Control.MouseFilter from the slot's
// logical inputs. Explicit stop/pass/ignore overrides always win; otherwise logical
// auto mode starts from defaultMouseFilter and reversibly upgrades Ignore -> Pass
// only while pointer handlers, a non-empty tooltip, or click/all focus are active.
func (s *nodeSlot) syncMouseFilter() {
	if s == nil || s.ctrl == Control.Nil {
		return
	}
	if s.leaving {
		s.ctrl.SetMouseFilter(Control.MouseFilterIgnore)
		return
	}
	if s.hasExplicitMouseFilter {
		s.ctrl.SetMouseFilter(s.explicitMouseFilter)
		return
	}
	eff := s.defaultMouseFilter
	if eff == Control.MouseFilterIgnore && (s.hasPointerHandler || s.hasTooltip || s.hasClickFocus) {
		eff = Control.MouseFilterPass
	}
	s.ctrl.SetMouseFilter(eff)
}

// slotPool manages O(1) generational runtime.NodeID allocation, validation, and free-list reuse.
type slotPool struct {
	slots     []nodeSlot
	freeList  []uint32
	liveCount int
}

func newSlotPool(initialCap int) slotPool {
	if initialCap < 2 {
		initialCap = 128
	}
	return slotPool{
		slots: make([]nodeSlot, 1, initialCap), // index 0 reserved for invalid NodeID(0)
	}
}

func (p *slotPool) allocSlot(slot nodeSlot) runtime.NodeID {
	var idx uint32
	if n := len(p.freeList); n > 0 {
		idx = p.freeList[n-1]
		p.freeList = p.freeList[:n-1]
		nextGen := p.slots[idx].gen + 1
		if nextGen == 0 {
			nextGen = 1
		}
		slot.gen = nextGen
		slot.alive = true
		p.slots[idx] = slot
	} else {
		idx = uint32(len(p.slots))
		slot.gen = 1
		slot.alive = true
		p.slots = append(p.slots, slot)
	}
	if !slot.external {
		p.liveCount++
	}
	return packNodeID(idx, slot.gen)
}

func (p *slotPool) resolveSlot(id runtime.NodeID) *nodeSlot {
	if id == 0 {
		return nil
	}
	idx, gen := unpackNodeID(id)
	if int(idx) >= len(p.slots) {
		return nil
	}
	s := &p.slots[idx]
	if !s.alive || s.gen != gen {
		return nil
	}
	return s
}

func (p *slotPool) releaseSlot(id runtime.NodeID) {
	if id == 0 {
		return
	}
	idx, gen := unpackNodeID(id)
	if int(idx) >= len(p.slots) {
		return
	}
	s := &p.slots[idx]
	if !s.alive || s.gen != gen {
		return
	}
	wasExternal := s.external
	p.slots[idx] = nodeSlot{gen: gen}
	p.freeList = append(p.freeList, idx)
	if !wasExternal {
		p.liveCount--
	}
}

func (p *slotPool) firstInTreeControl() Control.Instance {
	for i := 1; i < len(p.slots); i++ {
		s := &p.slots[i]
		if s.alive && s.ctrl != Control.Nil && s.ctrl.AsNode().IsInsideTree() {
			return s.ctrl
		}
	}
	return Control.Nil
}
