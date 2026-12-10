package runtime

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// dupKey disambiguates duplicate @for track keys by 0-based occurrence ordinal (occ >= 1)
// on the NG0955 fallback slow path (modeled on Angular packages/core/src/render3/list_reconciliation.ts).
type dupKey[K comparable] struct {
	key K
	occ int
}

// forEntry is the unified per-row live record shared by both pure-Go MountRepeater (ui.For)
// and AOT-compiled .gx ForScope/SyncFor (@for).
type forEntry[T any, K comparable] struct {
	key      K
	occ      int
	itemSig  *signals.Signal[T]
	indexSig *signals.Signal[int]
	head     *BlockHead
	slot     *Slot
}

// forReconciler is the single generic @for reconciliation kernel:
// - 0 allocs/op steady-state fast paths (same-order update, append, truncate, prefix/suffix + LIS reorder)
// - Lazy index/count signals (allocated ONLY when trackIndex is true)
// - Angular NG0955 duplicate track key diagnostic + (key, occurrence) disambiguated fallback slow path.
type forReconciler[T any, K comparable] struct {
	tree       *Tree
	dirHead    *BlockHead
	dirSlot    *Slot
	trans      anim.Transition
	trackIndex bool
	countSig   *signals.Signal[int]
	emptyHead  *BlockHead
	emptyMount func(*Assembler)

	rows        []*forEntry[T, K]
	scratchRows []*forEntry[T, K]
	byKey       map[K]int
	byDup       map[dupKey[K]]int
	dupCounts   map[K]int
	occScratch  map[K]int
	seenNew     map[K]struct{}
	hasDups     bool

	keyBuf   []K
	usedBuf  []bool
	keepBuf  []bool
	seqBuf   []int
	occBuf   []int
	tailsBuf []int
	prevBuf  []int
}

func (r *forReconciler[T, K]) init(
	tree *Tree,
	dirHead *BlockHead,
	dirSlot *Slot,
	trackIndex bool,
	emptyMount func(*Assembler),
	trans anim.Transition,
) {
	r.tree = tree
	r.dirHead = dirHead
	r.dirSlot = dirSlot
	r.trackIndex = trackIndex
	r.emptyMount = emptyMount
	r.trans = trans
	r.byKey = make(map[K]int)
	if trackIndex {
		r.countSig = tree.rt.NewSignal(0)
	}
}

func (r *forReconciler[T, K]) destroyEmpty() {
	if r.emptyHead != nil {
		old := r.emptyHead
		r.emptyHead = nil
		old.scope.Destroy()
	}
}

func (r *forReconciler[T, K]) mountEmpty() {
	if r.emptyHead != nil || r.emptyMount == nil {
		return
	}
	eSlot := r.dirSlot.newChildSlot()
	eh := &BlockHead{}
	eh.init(&TViewEmpty, r.tree, r.dirHead, eSlot, r.trans.Leave)
	r.emptyHead = eh
	func() {
		subAsm, saved := r.tree.enterSubtree(eh, eSlot)
		defer r.tree.leaveSubtree(saved)
		r.emptyMount(subAsm)
	}()
	if (eh.flags & flagEffHidden) != 0 {
		eSlot.setSubtreeVisible(r.tree.host, false)
	}
}

func (r *forReconciler[T, K]) clearRows() {
	for i := len(r.rows) - 1; i >= 0; i-- {
		r.rows[i].head.scope.Destroy()
		r.rows[i] = nil
	}
	r.rows = r.rows[:0]
	clear(r.byKey)
	if r.byDup != nil {
		clear(r.byDup)
	}
	if r.dupCounts != nil {
		clear(r.dupCounts)
	}
	r.hasDups = false
}

func (r *forReconciler[T, K]) clearToEmpty() {
	if r.countSig != nil {
		r.countSig.Set(0)
	}
	if len(r.rows) > 0 {
		r.clearRows()
	}
	r.mountEmpty()
}

func (r *forReconciler[T, K]) createEntry(
	item T,
	key K,
	occ int,
	idx int,
	slotInsertPos int,
	mountFn func(asm *Assembler, e *forEntry[T, K]),
) *forEntry[T, K] {
	rSlot := r.dirSlot.insertChildSlotAt(slotInsertPos)
	rh := &BlockHead{}
	rh.init(&TViewRow, r.tree, r.dirHead, rSlot, r.trans.Leave)
	setBlockDebugKey(rh, key)

	itemSig := r.tree.rt.NewSignal(item)
	var idxSig *signals.Signal[int]
	if r.trackIndex {
		idxSig = r.tree.rt.NewSignal(idx)
	}
	entry := &forEntry[T, K]{
		key:      key,
		occ:      occ,
		itemSig:  itemSig,
		indexSig: idxSig,
		head:     rh,
		slot:     rSlot,
	}
	if mountFn != nil {
		func() {
			subAsm, saved := r.tree.enterSubtree(rh, rSlot)
			defer r.tree.leaveSubtree(saved)
			mountFn(subAsm, entry)
		}()
		if !r.trans.Enter.IsZero() {
			var buf [4]NodeID
			for _, id := range rSlot.collectTopRealNodes(buf[:0]) {
				r.tree.host.StartTransition(id, anim.Enter, r.trans.Enter, func() {})
			}
		}
	}
	if (rh.flags & flagEffHidden) != 0 {
		rSlot.setSubtreeVisible(r.tree.host, false)
	}
	return entry
}

func (r *forReconciler[T, K]) syncEntry(e *forEntry[T, K], item T, idx int) {
	e.itemSig.Set(item)
	if e.indexSig != nil {
		e.indexSig.Set(idx)
	}
}

func (r *forReconciler[T, K]) reconcile(
	items []T,
	keys []K,
	mountFn func(asm *Assembler, e *forEntry[T, K]),
) {
	nextLen := len(items)
	if nextLen == 0 {
		r.clearToEmpty()
		return
	}
	if r.countSig != nil {
		r.countSig.Set(nextLen)
	}
	if r.emptyHead != nil {
		r.destroyEmpty()
	}

	rows := r.rows
	oldLen := len(rows)

	// Fast-path 1: Initially empty -> mount sequentially (0 MoveChild, 0 LIS).
	if oldLen == 0 {
		clear(r.byKey)
		if cap(rows) < nextLen {
			r.rows = make([]*forEntry[T, K], 0, nextLen)
		} else {
			r.rows = rows[:0]
		}
		for i := 0; i < nextLen; i++ {
			k := keys[i]
			occ := 0
			if _, exists := r.byKey[k]; exists {
				occ = r.recordDupKey(k, i)
			} else {
				r.byKey[k] = i
			}
			r.rows = append(r.rows, r.createEntry(items[i], k, occ, i, len(r.dirSlot.children), mountFn))
		}
		return
	}

	// Two-ended common prefix scan with hoisted slice headers & BCE (0 map lookups, 0 allocations!).
	minLen := oldLen
	if nextLen < minLen {
		minLen = nextLen
	}
	prefix := 0
	if minLen > 0 {
		_ = rows[minLen-1]
		_ = keys[minLen-1]
		_ = items[minLen-1]
		for prefix < minLen {
			e := rows[prefix]
			if e.key != keys[prefix] {
				break
			}
			e.itemSig.Set(items[prefix])
			if e.indexSig != nil {
				e.indexSig.Set(prefix)
			}
			prefix++
		}
	}

	// Fast-path 2: Exact same keys in exact same order (0 allocs/op!).
	if prefix == oldLen && prefix == nextLen {
		if r.hasDups && r.tree.hasDiagnostics() {
			for _, e := range r.rows {
				if e.occ == 1 {
					reportDuplicateTrackKey(r.tree, r.dirHead, e.key)
				}
			}
		}
		return
	}

	// When previous state already contained duplicate keys, delegate structural mutations
	// to the (key, occurrence) disambiguated slow path (which auto-resets hasDups when cleaned).
	if r.hasDups {
		r.reconcileWithDuplicates(items, keys, mountFn)
		return
	}

	// Fast-path 3: Pure tail append onto unique list.
	if prefix == oldLen && nextLen > oldLen {
		for i := oldLen; i < nextLen; i++ {
			k := keys[i]
			occ := 0
			if _, exists := r.byKey[k]; !exists {
				r.byKey[k] = i
			} else {
				occ = r.recordDupKey(k, i)
			}
			r.rows = append(r.rows, r.createEntry(items[i], k, occ, i, len(r.dirSlot.children), mountFn))
		}
		return
	}

	// Fast-path 4: Pure tail truncation of unique list.
	if prefix == nextLen && oldLen > nextLen {
		for i := oldLen - 1; i >= nextLen; i-- {
			delete(r.byKey, r.rows[i].key)
			r.rows[i].head.scope.Destroy()
			r.rows[i] = nil
		}
		r.rows = r.rows[:nextLen]
		return
	}

	// Two-ended common suffix scan on unique list.
	oldEnd := oldLen - 1
	nextEnd := nextLen - 1
	for oldEnd >= prefix && nextEnd >= prefix && r.rows[oldEnd].key == keys[nextEnd] {
		r.syncEntry(r.rows[oldEnd], items[nextEnd], nextEnd)
		oldEnd--
		nextEnd--
	}

	// Middle window [prefix..oldEnd] -> [prefix..nextEnd].
	winLen := nextEnd - prefix + 1
	usedOld := r.acquireUsedOld(oldEnd - prefix + 1)
	seq := r.acquireSeq(winLen)
	newCount := 0
	var firstNewKey K

	for w := 0; w < winLen; w++ {
		k := keys[prefix+w]
		if oldIdx, ok := r.byKey[k]; ok {
			if oldIdx < prefix || oldIdx > oldEnd || usedOld[oldIdx-prefix] {
				// Duplicate key against prefix, suffix, or earlier middle-window match!
				r.reconcileWithDuplicates(items, keys, mountFn)
				return
			}
			usedOld[oldIdx-prefix] = true
			seq[w] = oldIdx
		} else {
			if newCount == 1 {
				if k == firstNewKey {
					r.reconcileWithDuplicates(items, keys, mountFn)
					return
				}
				if r.seenNew == nil {
					r.seenNew = make(map[K]struct{}, 8)
				} else {
					clear(r.seenNew)
				}
				r.seenNew[firstNewKey] = struct{}{}
				r.seenNew[k] = struct{}{}
			} else if newCount > 1 {
				if _, dup := r.seenNew[k]; dup {
					r.reconcileWithDuplicates(items, keys, mountFn)
					return
				}
				r.seenNew[k] = struct{}{}
			} else {
				firstNewKey = k
			}
			newCount++
			seq[w] = -1
		}
	}

	nextRows := r.acquireScratchRows(nextLen)
	copy(nextRows[:prefix], r.rows[:prefix])
	if nextEnd+1 < nextLen {
		copy(nextRows[nextEnd+1:], r.rows[oldEnd+1:])
	}
	for w := 0; w < winLen; w++ {
		if oldIdx := seq[w]; oldIdx >= 0 {
			ni := prefix + w
			e := r.rows[oldIdx]
			r.syncEntry(e, items[ni], ni)
			nextRows[ni] = e
		}
	}

	for oi := oldEnd; oi >= prefix; oi-- {
		if !usedOld[oi-prefix] {
			r.rows[oi].head.scope.Destroy()
		}
	}

	var keep []bool
	keep, r.tailsBuf, r.prevBuf = computeLISInto(seq, r.keepBuf, r.tailsBuf, r.prevBuf)
	r.keepBuf = keep

	var nextAnchorSlot *Slot
	if nextEnd+1 < nextLen {
		nextAnchorSlot = nextRows[nextEnd+1].slot
	}

	for w := winLen - 1; w >= 0; w-- {
		ni := prefix + w
		if seq[w] < 0 {
			insIdx := slotIndexBefore(r.dirSlot, nextAnchorSlot)
			created := r.createEntry(items[ni], keys[ni], 0, ni, insIdx, mountFn)
			nextRows[ni] = created
			nextAnchorSlot = created.slot
		} else {
			e := nextRows[ni]
			if !keep[w] {
				moveSlotBefore(r.dirSlot, e.slot, nextAnchorSlot)
				e.slot.moveRealNodesTo(r.tree.host, e.slot.startIndex())
			}
			nextAnchorSlot = e.slot
		}
	}

	clear(r.rows)
	r.rows, r.scratchRows = nextRows, r.rows[:0]
	clear(r.byKey)
	for i, e := range r.rows {
		r.byKey[e.key] = i
	}
}
