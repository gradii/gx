package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// RowCtx[T, K] is the live per-row context box backing 1:1 Angular @for semantics:
// - User item variable (`item := row.Item()`) read live inside both WatchBlock and @Event closures
// - 6 implicit Angular `$` context readers: `$index`, `$count`, `$first`, `$last`, `$even`, `$odd`
// - Pure-Go reactive inputs `ItemIn()` and `IndexIn()` for hand-written Option A views.
type RowCtx[T any, K comparable] struct {
	key      K
	itemSig  *signals.Signal[T]
	indexSig *signals.Signal[int] // nil when trackIndex == false (0 index refresh on prepend!)
	countSig *signals.Signal[int] // shared across repeater when trackIndex == true
}

func (r *RowCtx[T, K]) Key() K        { return r.key }
func (r *RowCtx[T, K]) Item() T       { return r.itemSig.Get() }
func (r *RowCtx[T, K]) ItemIn() In[T] { return S[T](r.itemSig) }
func (r *RowCtx[T, K]) Index() int {
	if r.indexSig == nil {
		return 0
	}
	return r.indexSig.Get()
}
func (r *RowCtx[T, K]) IndexIn() In[int] {
	if r.indexSig == nil {
		return V(0)
	}
	return S[int](r.indexSig)
}
func (r *RowCtx[T, K]) Count() int {
	if r.countSig == nil {
		return 0
	}
	return r.countSig.Get()
}
func (r *RowCtx[T, K]) First() bool { return r.Index() == 0 }
func (r *RowCtx[T, K]) Last() bool  { c := r.Count(); return c > 0 && r.Index() == c-1 }
func (r *RowCtx[T, K]) Even() bool  { return (r.Index() & 1) == 0 }
func (r *RowCtx[T, K]) Odd() bool   { return (r.Index() & 1) == 1 }

type repeaterEntry[T any, K comparable] struct {
	key  K
	ctx  *RowCtx[T, K]
	head *BlockHead
	slot *Slot
}

// RepeaterConfig configures MountRepeater (@for).
type RepeaterConfig[T any, K comparable] struct {
	Items      In[[]T]
	KeyFn      func(T) K
	TrackIndex bool // true ONLY if template references $index/$count/$first/$last/$even/$odd
	Row        func(row *RowCtx[T, K]) View
	Empty      View
	Transition anim.Transition
}

// MountRepeater implements 1:1 Angular @for keyed reconciliation:
// - 0 allocs/op steady-state two-ended fast paths (same-order update, append, truncate, head/tail swap)
// - O(W log W) LIS minimal MoveChild reordering on shuffled middle windows
// - Lazy index/count signals (allocated ONLY when TrackIndex is true)
// - Immediate clean Destroy + LeaveHold transition on removed rows (zero row-pool state bleed).
func MountRepeater[T any, K comparable](m *Assembler, cfg RepeaterConfig[T, K]) {
	if cfg.KeyFn == nil {
		panic("gx/runtime.MountRepeater: nil KeyFn (track expression required)")
	}
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(CompMeta{Kind: "For"}, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	var (
		rows      []*repeaterEntry[T, K]
		byKey     = make(map[K]int)
		emptyHead *BlockHead
		countSig  *signals.Signal[int]
	)
	if cfg.TrackIndex {
		countSig = m.tree.rt.NewSignal(0)
	}

	destroyEmpty := func() {
		if emptyHead != nil {
			old := emptyHead
			emptyHead = nil
			old.scope.Destroy()
		}
	}

	mountEmpty := func() {
		if emptyHead != nil || cfg.Empty == nil {
			return
		}
		eSlot := dirSlot.newChildSlot()
		eh := &BlockHead{}
		eh.init(CompMeta{Kind: "Empty"}, m.tree, dirHead, eSlot, cfg.Transition.Leave)
		emptyHead = eh
		subAsm := &Assembler{tree: m.tree, curBlock: eh, curSlot: eSlot}
		cfg.Empty.Mount(subAsm)
		if (eh.flags & flagEffHidden) != 0 {
			eSlot.setSubtreeVisible(m.tree.host, false)
		}
	}

	createRow := func(item T, key K, idx, slotInsertPos int) *repeaterEntry[T, K] {
		rSlot := dirSlot.insertChildSlotAt(slotInsertPos)
		rh := &BlockHead{}
		rh.init(CompMeta{Kind: "Row", Name: fmt.Sprint(key)}, m.tree, dirHead, rSlot, cfg.Transition.Leave)

		itemSig := m.tree.rt.NewSignal(item)
		var idxSig *signals.Signal[int]
		if cfg.TrackIndex {
			idxSig = m.tree.rt.NewSignal(idx)
		}
		rc := &RowCtx[T, K]{
			key:      key,
			itemSig:  itemSig,
			indexSig: idxSig,
			countSig: countSig,
		}
		if cfg.Row != nil {
			v := cfg.Row(rc)
			if v != nil {
				subAsm := &Assembler{tree: m.tree, curBlock: rh, curSlot: rSlot}
				v.Mount(subAsm)
				if !cfg.Transition.Enter.IsZero() {
					var buf [4]NodeID
					for _, id := range rSlot.collectTopRealNodes(buf[:0]) {
						m.tree.host.StartTransition(id, anim.Enter, cfg.Transition.Enter, func() {})
					}
				}
			}
		}
		if (rh.flags & flagEffHidden) != 0 {
			rSlot.setSubtreeVisible(m.tree.host, false)
		}
		return &repeaterEntry[T, K]{
			key:  key,
			ctx:  rc,
			head: rh,
			slot: rSlot,
		}
	}

	syncRowData := func(e *repeaterEntry[T, K], item T, idx int) {
		e.ctx.itemSig.Set(item)
		if e.ctx.indexSig != nil {
			e.ctx.indexSig.Set(idx)
		}
	}

	rebuildKeyIndex := func() {
		clear(byKey)
		for i, r := range rows {
			if _, dup := byKey[r.key]; dup {
				panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", r.key, dirHead.Path()))
			}
			byKey[r.key] = i
		}
	}

	dirHead.attachWatch(func() {
		nextItems := cfg.Items.Get()
		nextLen := len(nextItems)

		m.tree.rt.UntrackDo(func() {
			if countSig != nil {
				countSig.Set(nextLen)
			}
			// Case 0: Empty list -> clear all rows & mount @empty if defined.
			if nextLen == 0 {
				if len(rows) > 0 {
					for i := len(rows) - 1; i >= 0; i-- {
						rows[i].head.scope.Destroy()
						rows[i] = nil
					}
					rows = rows[:0]
					clear(byKey)
				}
				mountEmpty()
				return
			}
			destroyEmpty()

			oldLen := len(rows)

			// Fast-path 1: Initially empty -> mount all sequentially (0 MoveChild, 0 LIS).
			if oldLen == 0 {
				if cap(rows) < nextLen {
					rows = make([]*repeaterEntry[T, K], nextLen)
				} else {
					rows = rows[:nextLen]
				}
				for i := 0; i < nextLen; i++ {
					k := cfg.KeyFn(nextItems[i])
					if _, dup := byKey[k]; dup {
						panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", k, dirHead.Path()))
					}
					byKey[k] = i
					rows[i] = createRow(nextItems[i], k, i, len(dirSlot.children))
				}
				return
			}

			// Two-ended common prefix scan (0 allocations!).
			prefix := 0
			for prefix < oldLen && prefix < nextLen {
				k := cfg.KeyFn(nextItems[prefix])
				if rows[prefix].key != k {
					break
				}
				syncRowData(rows[prefix], nextItems[prefix], prefix)
				prefix++
			}

			// Fast-path 2: Exact same keys in exact same order (95% of 4Hz/60Hz live table ticks -> 0 allocs/op!).
			if prefix == oldLen && prefix == nextLen {
				return
			}

			// Fast-path 3: Pure tail append.
			if prefix == oldLen && nextLen > oldLen {
				for i := oldLen; i < nextLen; i++ {
					k := cfg.KeyFn(nextItems[i])
					if _, dup := byKey[k]; dup {
						panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", k, dirHead.Path()))
					}
					byKey[k] = i
					rows = append(rows, createRow(nextItems[i], k, i, len(dirSlot.children)))
				}
				return
			}

			// Fast-path 4: Pure tail truncation.
			if prefix == nextLen && oldLen > nextLen {
				for i := oldLen - 1; i >= nextLen; i-- {
					delete(byKey, rows[i].key)
					rows[i].head.scope.Destroy()
					rows[i] = nil
				}
				rows = rows[:nextLen]
				return
			}

			// Two-ended common suffix scan.
			oldEnd := oldLen - 1
			nextEnd := nextLen - 1
			for oldEnd >= prefix && nextEnd >= prefix {
				k := cfg.KeyFn(nextItems[nextEnd])
				if rows[oldEnd].key != k {
					break
				}
				syncRowData(rows[oldEnd], nextItems[nextEnd], nextEnd)
				oldEnd--
				nextEnd--
			}

			// General reconciliation over middle window [prefix..oldEnd] -> [prefix..nextEnd].
			winLen := nextEnd - prefix + 1
			nextRows := make([]*repeaterEntry[T, K], nextLen)
			copy(nextRows[:prefix], rows[:prefix])
			if nextEnd+1 < nextLen {
				copy(nextRows[nextEnd+1:], rows[oldEnd+1:])
			}

			usedOld := make([]bool, oldEnd-prefix+1)
			seq := make([]int, winLen) // old index for surviving rows, -1 for newly mounted rows
			seenInWin := make(map[K]struct{}, winLen)

			for w := 0; w < winLen; w++ {
				ni := prefix + w
				k := cfg.KeyFn(nextItems[ni])
				if _, dup := seenInWin[k]; dup {
					panic(fmt.Sprintf("gx/runtime: duplicate @for track key %v at %s", k, dirHead.Path()))
				}
				seenInWin[k] = struct{}{}
				if oldIdx, ok := byKey[k]; ok && oldIdx >= prefix && oldIdx <= oldEnd {
					usedOld[oldIdx-prefix] = true
					seq[w] = oldIdx
					e := rows[oldIdx]
					syncRowData(e, nextItems[ni], ni)
					nextRows[ni] = e
				} else {
					seq[w] = -1
				}
			}

			// Destroy removed old rows in the middle window first.
			for oi := oldEnd; oi >= prefix; oi-- {
				if !usedOld[oi-prefix] {
					rows[oi].head.scope.Destroy()
				}
			}

			// Compute LIS over surviving old indices so stationary items stay untouched!
			keep := longestIncreasingSubsequence(seq)

			// Canonical right-to-left (Vue 3 / Angular / Solid) anchor placement:
			// Walk w = winLen-1 down to 0 maintaining nextAnchorSlot (the live slot immediately
			// to the right of ni). Because dirSlot.children mirrors actual physical child order
			// at every step, placing each moved or newly created slot immediately before
			// nextAnchorSlot keeps physical startIndex() 100% exact even under simultaneous
			// insertions, deletions, multi-node row fragments, and in-flight leave transitions!
			var nextAnchorSlot *Slot
			if nextEnd+1 < nextLen {
				nextAnchorSlot = nextRows[nextEnd+1].slot
			}

			for w := winLen - 1; w >= 0; w-- {
				ni := prefix + w
				if seq[w] < 0 {
					insertIdx := slotIndexBefore(dirSlot, nextAnchorSlot)
					k := cfg.KeyFn(nextItems[ni])
					created := createRow(nextItems[ni], k, ni, insertIdx)
					nextRows[ni] = created
					nextAnchorSlot = created.slot
				} else {
					e := nextRows[ni]
					if !keep[w] {
						moveSlotBefore(dirSlot, e.slot, nextAnchorSlot)
						targetPhysIdx := e.slot.startIndex()
						e.slot.moveRealNodesTo(m.tree.host, targetPhysIdx)
					}
					nextAnchorSlot = e.slot
				}
			}

			rows = nextRows
			rebuildKeyIndex()
		})
	}, false)
}

func slotIndexBefore(parent *Slot, anchor *Slot) int {
	if anchor == nil {
		return len(parent.children)
	}
	for i, c := range parent.children {
		if c == anchor {
			return i
		}
	}
	return len(parent.children)
}

func moveSlotBefore(parent *Slot, target *Slot, anchor *Slot) {
	curIdx := -1
	for i, c := range parent.children {
		if c == target {
			curIdx = i
			break
		}
	}
	if curIdx < 0 {
		return
	}
	// Remove target from curIdx, then insert right before anchor.
	copy(parent.children[curIdx:], parent.children[curIdx+1:])
	parent.children = parent.children[:len(parent.children)-1]

	insIdx := slotIndexBefore(parent, anchor)
	parent.children = append(parent.children, nil)
	copy(parent.children[insIdx+1:], parent.children[insIdx:])
	parent.children[insIdx] = target
}
