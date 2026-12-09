package rt

import (
	"fmt"
	"runtime/debug"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// --- 1. Conditional Branching: When / ElseIf / Else (@if / @else if / @else) ---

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
		activeIdx   = -2
		branchHead  *BlockHead
		activeLeave anim.TransitionSpec
	)

	switchBranch := func(matchIdx int, target View, trans anim.Transition) {
		if branchHead != nil {
			old := branchHead
			branchHead = nil
			// Patch old branch's leave transition before destroying its scope so
			// Phase 1 stops watches immediately and Phase 2 fades out visual nodes!
			old.scope.Destroy()
			_ = activeLeave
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
		activeLeave = trans.Leave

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
	}, true)
}

// --- 2. Narrowed Value Conditional: MountWhenVal (stale-read protected) ---

type narrowedGetter[T any] struct {
	sig   signals.ReadonlySignal[T]
	alive *bool
	path  string
}

func (n narrowedGetter[T]) Get() T {
	if !*n.alive {
		panic(fmt.Sprintf("gx/rt: stale read of narrowed WhenVal input after branch unmount at %s", n.path))
	}
	return n.sig.Get()
}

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
	}, true)
}

// --- 3. Switch (@switch) ---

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
	}, true)
}

// --- 4. @key Instance Reset Directive (MountKeyed) ---

// MountKeyed tears down and fresh-mounts buildFn(k) whenever key.Get() changes,
// resetting all descendant component state, drafts, and scroll positions in 1 line.
func MountKeyed[K comparable](
	m *Assembler,
	key In[K],
	buildFn func(K) View,
	trans anim.Transition,
) {
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(CompMeta{Kind: "Key"}, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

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
			if buildFn == nil {
				return
			}
			target := buildFn(k)
			if target == nil {
				return
			}
			bSlot := dirSlot.newChildSlot()
			bh := &BlockHead{}
			bh.init(CompMeta{Kind: "Keyed", Name: dirHead.meta.Name}, m.tree, dirHead, bSlot, trans.Leave)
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
	}, true)
}

// --- 5. "Kite-String" <Portal> Cross-Layer Mounting ---

// MountPortal mounts child physically under the named overlay layer (escaping
// ScrollContainer clipping and z-index stacking) while keeping its logical
// BlockHead.parent tethered to m.curBlock for DI Inject, effHidden suspension,
// and automatic teardown when the owning component unmounts (zero zombie popups).
func (m *Assembler) MountPortal(layer string, child View, trans anim.Transition) {
	if child == nil {
		return
	}
	targetHostParent := m.tree.resolvePortalTarget(layer, m.curSlot.hostParent)
	portalAnchor := m.curSlot.newChildSlot()

	// Physical root slot pointing at targetHostParent, attached as child of portalAnchor
	// so ancestor immediate teardowns automatically free portaled physical nodes,
	// while pHead owns physSlot directly so <Portal @transition:...> leave animations
	// run on the portaled overlay root nodes!
	physSlot := newRootSlot(targetHostParent, SubSlotDefault)
	physSlot.isPortalRoot = true
	physSlot.parent = portalAnchor
	portalAnchor.children = append(portalAnchor.children, physSlot)

	pHead := &BlockHead{}
	pHead.init(CompMeta{Kind: "Portal", Name: layer}, m.tree, m.curBlock, physSlot, trans.Leave)

	subAsm := &Assembler{
		tree:     m.tree,
		curBlock: pHead,
		curSlot:  physSlot,
	}
	child.Mount(subAsm)
	if !trans.Enter.IsZero() {
		var buf [4]NodeID
		for _, id := range physSlot.collectTopRealNodes(buf[:0]) {
			m.tree.host.StartTransition(id, anim.Enter, trans.Enter, func() {})
		}
	}
	if (pHead.flags & flagEffHidden) != 0 {
		physSlot.setSubtreeVisible(m.tree.host, false)
	}
}

// --- 6. Subtree Crash Isolation: ErrorBoundary (<TErrorBoundary>) ---

type errorBoundaryState struct {
	tree       *Tree
	boundHead  *BlockHead
	boundSlot  *Slot
	activeHead *BlockHead
	tripped    bool
	fallback   func(err any, reset func()) View
	onError    func(err any, stack []byte)
	primary    View
}

func (eb *errorBoundaryState) mountPrimary() {
	eb.tripped = false
	if eb.activeHead != nil {
		old := eb.activeHead
		eb.activeHead = nil
		old.scope.Destroy()
	}
	if eb.primary == nil {
		return
	}
	cSlot := eb.boundSlot.newChildSlot()
	ch := &BlockHead{}
	ch.init(CompMeta{Kind: "Try"}, eb.tree, eb.boundHead, cSlot, anim.TransitionSpec{})
	ch.errBoundary = eb
	eb.activeHead = ch

	defer func() {
		if rec := recover(); rec != nil {
			eb.trip(rec, debug.Stack())
		}
	}()

	subAsm := &Assembler{
		tree:     eb.tree,
		curBlock: ch,
		curSlot:  cSlot,
	}
	eb.primary.Mount(subAsm)
	if (ch.flags & flagEffHidden) != 0 {
		cSlot.setSubtreeVisible(eb.tree.host, false)
	}
}

func (eb *errorBoundaryState) trip(rec any, stack []byte) {
	if eb.tripped {
		return
	}
	eb.tripped = true
	if eb.onError != nil {
		eb.tree.rt.UntrackDo(func() {
			eb.onError(rec, stack)
		})
	}
	// Cleanly tear down the broken primary subtree first so zero damaged nodes remain!
	if eb.activeHead != nil {
		broken := eb.activeHead
		eb.activeHead = nil
		broken.errBoundary = nil
		eb.tree.forceImmediate++
		broken.scope.Destroy()
		eb.tree.forceImmediate--
	}
	if eb.fallback == nil {
		return
	}
	eb.tree.rt.UntrackDo(func() {
		fSlot := eb.boundSlot.newChildSlot()
		fh := &BlockHead{}
		fh.init(CompMeta{Kind: "Fallback"}, eb.tree, eb.boundHead, fSlot, anim.TransitionSpec{})
		// Fallback itself inherits any OUTER error boundary above eb.boundHead, preventing infinite self-loops.
		fh.errBoundary = eb.boundHead.errBoundary
		eb.activeHead = fh

		resetFn := func() {
			eb.tree.rt.Batch(func() {
				eb.tree.rt.UntrackDo(eb.mountPrimary)
			})
			eb.tree.Flush()
		}
		fbView := eb.fallback(rec, resetFn)
		if fbView != nil {
			subAsm := &Assembler{tree: eb.tree, curBlock: fh, curSlot: fSlot}
			fbView.Mount(subAsm)
		}
		if (fh.flags & flagEffHidden) != 0 {
			fSlot.setSubtreeVisible(eb.tree.host, false)
		}
	})
}

// MountErrorBoundary isolates descendant Mount and Watch panics, tearing down
// only the faulted subtree and mounting fallback(err, reset) in place.
func (m *Assembler) MountErrorBoundary(
	primary View,
	fallback func(err any, reset func()) View,
	onError func(err any, stack []byte),
) {
	bSlot := m.curSlot.newChildSlot()
	bHead := &BlockHead{}
	bHead.init(CompMeta{Kind: "ErrorBoundary"}, m.tree, m.curBlock, bSlot, anim.TransitionSpec{})

	eb := &errorBoundaryState{
		tree:      m.tree,
		boundHead: bHead,
		boundSlot: bSlot,
		primary:   primary,
		fallback:  fallback,
		onError:   onError,
	}
	eb.mountPrimary()
}
