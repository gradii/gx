package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// CondClause represents one conditional branch in a When directive.
type CondClause struct {
	Cond       In[bool]
	Transition anim.Transition
	Render     View
}

// MountConditional mounts an Angular-style matching-branch-index state machine
// supporting two-phase LeaveHold transitions on outgoing branches.
func (m *Assembler) MountConditional(clauses []CondClause, elseView View, defaultTrans anim.Transition) {
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(CompMeta{Kind: "When"}, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	var (
		activeIdx  = -2
		branchHead *BlockHead
	)

	switchBranch := func(matchIdx int, target View, trans anim.Transition) {
		if branchHead != nil {
			old := branchHead
			branchHead = nil
			old.scope.Destroy()
		}
		activeIdx = matchIdx
		if matchIdx < 0 || target == nil {
			dirHead.meta.Name = "none"
			return
		}
		dirHead.meta.Name = fmt.Sprintf("#%d", matchIdx)
		bSlot := dirSlot.newChildSlot()
		bh := &BlockHead{}
		bh.init(CompMeta{Kind: "Branch", Name: dirHead.meta.Name}, m.tree, dirHead, bSlot, trans.Leave)
		branchHead = bh

		subAsm := &Assembler{
			tree:     m.tree,
			curBlock: bh,
			curSlot:  bSlot,
		}
		target.Mount(subAsm)
		if !trans.Enter.IsZero() {
			var buf [4]NodeID
			for _, id := range bSlot.collectTopRealNodes(buf[:0]) {
				m.tree.host.StartTransition(id, anim.Enter, trans.Enter, func() {})
			}
		}
		if (bh.flags & flagEffHidden) != 0 {
			bSlot.setSubtreeVisible(m.tree.host, false)
		}
	}

	dirHead.attachWatch(func() {
		matchIdx := -1
		var target View
		trans := defaultTrans
		for i := range clauses {
			if clauses[i].Cond.Get() {
				matchIdx = i
				target = clauses[i].Render
				if !clauses[i].Transition.IsZero() {
					trans = clauses[i].Transition
				}
				break
			}
		}
		if matchIdx == -1 && elseView != nil {
			matchIdx = len(clauses)
			target = elseView
		}
		if matchIdx == activeIdx {
			return
		}
		m.tree.rt.UntrackDo(func() {
			switchBranch(matchIdx, target, trans)
		})
	}, false)
}

type narrowedGetter[T any] struct {
	sig   signals.ReadonlySignal[T]
	alive *bool
	path  string
}

func (n narrowedGetter[T]) Get() T {
	if !*n.alive {
		panic(fmt.Sprintf("gx/runtime: stale read of narrowed WhenVal input after branch unmount at %s", n.path))
	}
	return n.sig.Get()
}

// MountWhenVal mounts thenFn(narrowedVal) with stale-read safety when read() returns (val, true).
func MountWhenVal[T any](
	m *Assembler,
	read func() (T, bool),
	thenFn func(val In[T]) View,
	elseView View,
	trans anim.Transition,
) {
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(CompMeta{Kind: "WhenVal"}, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	var (
		state      int8 // 0=none, 1=then, 2=else
		branchHead *BlockHead
		valSig     *signals.Signal[T]
		aliveFlag  *bool
	)

	teardown := func() {
		if aliveFlag != nil {
			*aliveFlag = false
			aliveFlag = nil
		}
		valSig = nil
		state = 0
		if branchHead != nil {
			old := branchHead
			branchHead = nil
			old.scope.Destroy()
		}
	}

	dirHead.attachWatch(func() {
		if read == nil {
			m.tree.rt.UntrackDo(teardown)
			return
		}
		val, ok := read()
		if ok {
			if state == 1 && valSig != nil {
				m.tree.rt.UntrackDo(func() { valSig.Set(val) })
				return
			}
			m.tree.rt.UntrackDo(func() {
				teardown()
				state = 1
				dirHead.meta.Name = "some"
				if thenFn == nil {
					return
				}
				bSlot := dirSlot.newChildSlot()
				bh := &BlockHead{}
				bh.init(CompMeta{Kind: "Branch", Name: "some"}, m.tree, dirHead, bSlot, trans.Leave)
				branchHead = bh
				alive := true
				aliveFlag = &alive
				sig := m.tree.rt.NewSignal(val)
				valSig = sig
				narrowed := S[T](narrowedGetter[T]{sig: sig.AsReadonly(), alive: &alive, path: bh.Path()})
				v := thenFn(narrowed)
				if v != nil {
					subAsm := &Assembler{tree: m.tree, curBlock: bh, curSlot: bSlot}
					v.Mount(subAsm)
				}
				if (bh.flags & flagEffHidden) != 0 {
					bSlot.setSubtreeVisible(m.tree.host, false)
				}
			})
			return
		}
		if state == 2 {
			return
		}
		m.tree.rt.UntrackDo(func() {
			teardown()
			state = 2
			dirHead.meta.Name = "else"
			if elseView == nil {
				return
			}
			bSlot := dirSlot.newChildSlot()
			bh := &BlockHead{}
			bh.init(CompMeta{Kind: "Branch", Name: "else"}, m.tree, dirHead, bSlot, trans.Leave)
			branchHead = bh
			subAsm := &Assembler{tree: m.tree, curBlock: bh, curSlot: bSlot}
			elseView.Mount(subAsm)
			if (bh.flags & flagEffHidden) != 0 {
				bSlot.setSubtreeVisible(m.tree.host, false)
			}
		})
	}, false)
}

// MountSwitch mounts the branch matching key.Get() (@switch).
func MountSwitch[K comparable](
	m *Assembler,
	key In[K],
	cases map[K]View,
	fallback View,
	trans anim.Transition,
) {
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(CompMeta{Kind: "Switch"}, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	var (
		hasPrev    bool
		prevKey    K
		branchHead *BlockHead
	)

	dirHead.attachWatch(func() {
		k := key.Get()
		if hasPrev && k == prevKey {
			return
		}
		hasPrev = true
		prevKey = k
		m.tree.rt.UntrackDo(func() {
			if branchHead != nil {
				old := branchHead
				branchHead = nil
				old.scope.Destroy()
			}
			dirHead.meta.Name = fmt.Sprint(k)
			target := cases[k]
			if target == nil {
				target = fallback
			}
			if target == nil {
				return
			}
			bSlot := dirSlot.newChildSlot()
			bh := &BlockHead{}
			bh.init(CompMeta{Kind: "Case", Name: dirHead.meta.Name}, m.tree, dirHead, bSlot, trans.Leave)
			branchHead = bh
			subAsm := &Assembler{tree: m.tree, curBlock: bh, curSlot: bSlot}
			target.Mount(subAsm)
			if !trans.Enter.IsZero() {
				var buf [4]NodeID
				for _, id := range bSlot.collectTopRealNodes(buf[:0]) {
					m.tree.host.StartTransition(id, anim.Enter, trans.Enter, func() {})
				}
			}
			if (bh.flags & flagEffHidden) != 0 {
				bSlot.setSubtreeVisible(m.tree.host, false)
			}
		})
	}, false)
}
