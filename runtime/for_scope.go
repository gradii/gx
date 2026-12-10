package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// ForRow is the non-generic row handle passed into .gx-compiled @for row builders,
// allowing generated closures `func(m *runtime.Assembler, _row *runtime.ForRow)` to omit
// explicit element type names while preserving 100% static Go type inference via RowVal.
type ForRow struct {
	itemBox  any // holds *signals.Signal[T]
	indexSig *signals.Signal[int]
	countSig *signals.Signal[int]
	head     *BlockHead
	slot     *Slot
}

// RowVal reads and tracks the row's live *signals.Signal[T], inferring static type T
// from witness without requiring type names in generated .gx code.
func RowVal[T any](r *ForRow, _ T) T {
	return r.itemBox.(*signals.Signal[T]).Get()
}

func (r *ForRow) Index() int {
	if r.indexSig == nil {
		return 0
	}
	return r.indexSig.Get()
}

func (r *ForRow) Count() int {
	if r.countSig == nil {
		return 0
	}
	return r.countSig.Get()
}

func (r *ForRow) First() bool { return r.Index() == 0 }
func (r *ForRow) Last() bool  { c := r.Count(); return c > 0 && r.Index() == c-1 }
func (r *ForRow) Even() bool  { return (r.Index() & 1) == 0 }
func (r *ForRow) Odd() bool   { return (r.Index() & 1) == 1 }

// ForScope backs AOT-compiled .gx @for blocks with zero-allocation key buffer reuse
// and type-inferred SyncFor reconciliation.
type ForScope struct {
	tree       *Tree
	dirHead    *BlockHead
	dirSlot    *Slot
	trackIndex bool
	emptyFn    func(*Assembler)
	trans      anim.Transition
	countSig   *signals.Signal[int]
	emptyHead  *BlockHead
	keyBufBox  any
	stateBox   any
}

func (s *ForScope) Init(m *Assembler, trackIndex bool, emptyFn func(*Assembler), trans anim.Transition) {
	s.tree = m.tree
	s.dirSlot = m.curSlot.newChildSlot()
	s.dirHead = &BlockHead{}
	s.dirHead.init(CompMeta{Kind: "For"}, m.tree, m.curBlock, s.dirSlot, anim.TransitionSpec{})
	s.trackIndex = trackIndex
	s.emptyFn = emptyFn
	s.trans = trans
	if trackIndex {
		s.countSig = m.tree.rt.NewSignal(0)
	}
}

func (s *ForScope) Watch(fn func()) {
	s.dirHead.attachWatch(fn, false)
}

func (s *ForScope) destroyEmpty() {
	if s.emptyHead != nil {
		old := s.emptyHead
		s.emptyHead = nil
		old.scope.Destroy()
	}
}

func (s *ForScope) mountEmpty() {
	if s.emptyHead != nil || s.emptyFn == nil {
		return
	}
	eSlot := s.dirSlot.newChildSlot()
	eh := &BlockHead{}
	eh.init(CompMeta{Kind: "Empty"}, s.tree, s.dirHead, eSlot, s.trans.Leave)
	s.emptyHead = eh
	subAsm := &Assembler{tree: s.tree, curBlock: eh, curSlot: eSlot}
	s.emptyFn(subAsm)
	if (eh.flags & flagEffHidden) != 0 {
		eSlot.setSubtreeVisible(s.tree.host, false)
	}
}

// ClearToEmpty tears down any active rows and mounts the @empty block if defined.
func (s *ForScope) ClearToEmpty() {
	s.tree.rt.UntrackDo(func() {
		if s.countSig != nil {
			s.countSig.Set(0)
		}
		if clearer, ok := s.stateBox.(interface{ clearAll() }); ok {
			clearer.clearAll()
		}
		s.mountEmpty()
	})
}

// AcquireKeyBuf returns a reusable []K slice of length n stored on s (0 allocs/op in steady state).
func AcquireKeyBuf[K comparable](s *ForScope, _ K, n int) []K {
	if buf, ok := s.keyBufBox.([]K); ok && cap(buf) >= n {
		return buf[:n]
	}
	buf := make([]K, n)
	s.keyBufBox = buf
	return buf
}

type typedForEntry[K comparable] struct {
	key K
	row *ForRow
}

type typedForState[T any, K comparable] struct {
	rows  []*typedForEntry[K]
	byKey map[K]int
}

func (st *typedForState[T, K]) clearAll() {
	for i := len(st.rows) - 1; i >= 0; i-- {
		st.rows[i].row.head.scope.Destroy()
		st.rows[i] = nil
	}
	st.rows = st.rows[:0]
	clear(st.byKey)
}

// SyncFor reconciles items and keys against scope using two-ended 0-alloc fast paths
// and right-anchored O(W log W) LIS minimal MoveChild reordering.
func SyncFor[T any, K comparable](
	s *ForScope,
	items []T,
	keys []K,
	mountRow func(m *Assembler, row *ForRow),
) {
	nextLen := len(items)
	st, ok := s.stateBox.(*typedForState[T, K])
	if !ok {
		st = &typedForState[T, K]{byKey: make(map[K]int, nextLen)}
		s.stateBox = st
	}

	createOne := func(item T, key K, idx, slotInsertPos int) *typedForEntry[K] {
		rSlot := s.dirSlot.insertChildSlotAt(slotInsertPos)
		rh := &BlockHead{}
		rh.init(CompMeta{Kind: "Row", Name: fmt.Sprint(key)}, s.tree, s.dirHead, rSlot, s.trans.Leave)

		itemSig := s.tree.rt.NewSignal(item)
		var idxSig *signals.Signal[int]
		if s.trackIndex {
			idxSig = s.tree.rt.NewSignal(idx)
		}
		fr := &ForRow{
			itemBox:  itemSig,
			indexSig: idxSig,
			countSig: s.countSig,
			head:     rh,
			slot:     rSlot,
		}
		if mountRow != nil {
			subAsm := &Assembler{tree: s.tree, curBlock: rh, curSlot: rSlot}
			mountRow(subAsm, fr)
			if !s.trans.Enter.IsZero() {
				var buf [4]NodeID
				for _, id := range rSlot.collectTopRealNodes(buf[:0]) {
					s.tree.host.StartTransition(id, anim.Enter, s.trans.Enter, func() {})
				}
			}
		}
		if (rh.flags & flagEffHidden) != 0 {
			rSlot.setSubtreeVisible(s.tree.host, false)
		}
		return &typedForEntry[K]{key: key, row: fr}
	}

	syncOne := func(e *typedForEntry[K], item T, idx int) {
		e.row.itemBox.(*signals.Signal[T]).Set(item)
		if e.row.indexSig != nil {
			e.row.indexSig.Set(idx)
		}
	}

	rebuildMap := func() {
		clear(st.byKey)
		for i, r := range st.rows {
			if _, dup := st.byKey[r.key]; dup {
				panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", r.key, s.dirHead.Path()))
			}
			st.byKey[r.key] = i
		}
	}

	s.tree.rt.UntrackDo(func() {
		if s.countSig != nil {
			s.countSig.Set(nextLen)
		}
		s.destroyEmpty()
		oldLen := len(st.rows)

		if oldLen == 0 {
			st.rows = make([]*typedForEntry[K], nextLen)
			for i := 0; i < nextLen; i++ {
				k := keys[i]
				if _, dup := st.byKey[k]; dup {
					panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", k, s.dirHead.Path()))
				}
				st.byKey[k] = i
				st.rows[i] = createOne(items[i], k, i, len(s.dirSlot.children))
			}
			return
		}

		prefix := 0
		for prefix < oldLen && prefix < nextLen && st.rows[prefix].key == keys[prefix] {
			syncOne(st.rows[prefix], items[prefix], prefix)
			prefix++
		}
		if prefix == oldLen && prefix == nextLen {
			return
		}
		if prefix == oldLen && nextLen > oldLen {
			for i := oldLen; i < nextLen; i++ {
				k := keys[i]
				if _, dup := st.byKey[k]; dup {
					panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", k, s.dirHead.Path()))
				}
				st.byKey[k] = i
				st.rows = append(st.rows, createOne(items[i], k, i, len(s.dirSlot.children)))
			}
			return
		}
		if prefix == nextLen && oldLen > nextLen {
			for i := oldLen - 1; i >= nextLen; i-- {
				delete(st.byKey, st.rows[i].key)
				st.rows[i].row.head.scope.Destroy()
				st.rows[i] = nil
			}
			st.rows = st.rows[:nextLen]
			return
		}

		oldEnd := oldLen - 1
		nextEnd := nextLen - 1
		for oldEnd >= prefix && nextEnd >= prefix && st.rows[oldEnd].key == keys[nextEnd] {
			syncOne(st.rows[oldEnd], items[nextEnd], nextEnd)
			oldEnd--
			nextEnd--
		}

		winLen := nextEnd - prefix + 1
		nextRows := make([]*typedForEntry[K], nextLen)
		copy(nextRows[:prefix], st.rows[:prefix])
		if nextEnd+1 < nextLen {
			copy(nextRows[nextEnd+1:], st.rows[oldEnd+1:])
		}

		usedOld := make([]bool, oldEnd-prefix+1)
		seq := make([]int, winLen)
		seenWin := make(map[K]struct{}, winLen)

		for w := 0; w < winLen; w++ {
			ni := prefix + w
			k := keys[ni]
			if _, dup := seenWin[k]; dup {
				panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", k, s.dirHead.Path()))
			}
			seenWin[k] = struct{}{}
			if oldIdx, ok := st.byKey[k]; ok && oldIdx >= prefix && oldIdx <= oldEnd {
				usedOld[oldIdx-prefix] = true
				seq[w] = oldIdx
				e := st.rows[oldIdx]
				syncOne(e, items[ni], ni)
				nextRows[ni] = e
			} else {
				seq[w] = -1
			}
		}

		for oi := oldEnd; oi >= prefix; oi-- {
			if !usedOld[oi-prefix] {
				st.rows[oi].row.head.scope.Destroy()
			}
		}

		keep := longestIncreasingSubsequence(seq)
		var nextAnchorSlot *Slot
		if nextEnd+1 < nextLen {
			nextAnchorSlot = nextRows[nextEnd+1].row.slot
		}

		for w := winLen - 1; w >= 0; w-- {
			ni := prefix + w
			if seq[w] < 0 {
				insIdx := slotIndexBefore(s.dirSlot, nextAnchorSlot)
				created := createOne(items[ni], keys[ni], ni, insIdx)
				nextRows[ni] = created
				nextAnchorSlot = created.row.slot
			} else {
				e := nextRows[ni]
				if !keep[w] {
					moveSlotBefore(s.dirSlot, e.row.slot, nextAnchorSlot)
					e.row.slot.moveRealNodesTo(s.tree.host, e.row.slot.startIndex())
				}
				nextAnchorSlot = e.row.slot
			}
		}

		st.rows = nextRows
		rebuildMap()
	})
}
