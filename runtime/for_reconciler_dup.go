package runtime

func (r *forReconciler[T, K]) acquireKeys(n int) []K {
	if cap(r.keyBuf) < n {
		r.keyBuf = make([]K, n)
	}
	return r.keyBuf[:n]
}

func (r *forReconciler[T, K]) acquireScratchRows(n int) []*forEntry[T, K] {
	if cap(r.scratchRows) < n {
		r.scratchRows = make([]*forEntry[T, K], n)
	}
	return r.scratchRows[:n]
}

func (r *forReconciler[T, K]) acquireUsedOld(n int) []bool {
	if cap(r.usedBuf) < n {
		r.usedBuf = make([]bool, n)
	} else {
		r.usedBuf = r.usedBuf[:n]
		clear(r.usedBuf)
	}
	return r.usedBuf
}

func (r *forReconciler[T, K]) acquireSeq(n int) []int {
	if cap(r.seqBuf) < n {
		r.seqBuf = make([]int, n)
	}
	return r.seqBuf[:n]
}

func (r *forReconciler[T, K]) recordDupKey(k K, rowIdx int) int {
	if r.dupCounts == nil {
		r.dupCounts = make(map[K]int, 4)
	}
	if r.byDup == nil {
		r.byDup = make(map[dupKey[K]]int, 4)
	}
	occ := r.dupCounts[k] + 1
	if occ == 1 {
		reportDuplicateTrackKey(r.tree, r.dirHead, k)
	}
	r.dupCounts[k] = occ
	r.byDup[dupKey[K]{key: k, occ: occ}] = rowIdx
	r.hasDups = true
	return occ
}

// reconcileWithDuplicates is the Angular NG0955 slow-path reconciler invoked ONLY when
// duplicate track keys are present in either the previous live rows or the incoming list.
// It disambiguates identical keys deterministically by 0-based occurrence ordinal (key, occ),
// emits structured NG0955 diagnostics once per duplicated key, and automatically resets
// r.hasDups = false as soon as a subsequent update restores unique keys.
func (r *forReconciler[T, K]) reconcileWithDuplicates(
	items []T,
	keys []K,
	mountFn func(asm *Assembler, e *forEntry[T, K]),
) {
	nextLen := len(items)
	oldLen := len(r.rows)

	if r.occScratch == nil {
		r.occScratch = make(map[K]int, nextLen)
	} else {
		clear(r.occScratch)
	}
	if r.byDup == nil {
		r.byDup = make(map[dupKey[K]]int, 4)
	}
	if r.dupCounts == nil {
		r.dupCounts = make(map[K]int, 4)
	}

	if cap(r.occBuf) < nextLen {
		r.occBuf = make([]int, nextLen)
	}
	nextOccs := r.occBuf[:nextLen]
	usedOld := r.acquireUsedOld(oldLen)
	seq := r.acquireSeq(nextLen)
	hasAnyDup := false

	// Pass 1 (side-effect-free): assign occurrence ordinals, fire NG0955 diagnostics,
	// and match (key, occ) against live rows before mutating any state or DOM slots.
	for ni := 0; ni < nextLen; ni++ {
		k := keys[ni]
		occ := r.occScratch[k]
		r.occScratch[k] = occ + 1
		nextOccs[ni] = occ
		if occ == 1 {
			hasAnyDup = true
			reportDuplicateTrackKey(r.tree, r.dirHead, k)
		}

		var (
			oldIdx int
			ok     bool
		)
		if occ == 0 {
			oldIdx, ok = r.byKey[k]
		} else {
			oldIdx, ok = r.byDup[dupKey[K]{key: k, occ: occ}]
		}
		if ok && oldIdx >= 0 && oldIdx < oldLen && !usedOld[oldIdx] {
			usedOld[oldIdx] = true
			seq[ni] = oldIdx
		} else {
			seq[ni] = -1
		}
	}

	// Pass 2: sync surviving rows, destroy removed rows, and apply minimal LIS moves.
	nextRows := r.acquireScratchRows(nextLen)
	for ni := 0; ni < nextLen; ni++ {
		if oldIdx := seq[ni]; oldIdx >= 0 {
			e := r.rows[oldIdx]
			e.occ = nextOccs[ni]
			r.syncEntry(e, items[ni], ni)
			nextRows[ni] = e
		}
	}

	for oi := oldLen - 1; oi >= 0; oi-- {
		if !usedOld[oi] {
			r.rows[oi].head.scope.Destroy()
		}
	}

	var keep []bool
	keep, r.tailsBuf, r.prevBuf = computeLISInto(seq, r.keepBuf, r.tailsBuf, r.prevBuf)
	r.keepBuf = keep

	var nextAnchorSlot *Slot
	for ni := nextLen - 1; ni >= 0; ni-- {
		if seq[ni] < 0 {
			insIdx := slotIndexBefore(r.dirSlot, nextAnchorSlot)
			created := r.createEntry(items[ni], keys[ni], nextOccs[ni], ni, insIdx, mountFn)
			nextRows[ni] = created
			nextAnchorSlot = created.slot
		} else {
			e := nextRows[ni]
			if !keep[ni] {
				moveSlotBefore(r.dirSlot, e.slot, nextAnchorSlot)
				e.slot.moveRealNodesTo(r.tree.host, e.slot.startIndex())
			}
			nextAnchorSlot = e.slot
		}
	}

	clear(r.rows)
	r.rows, r.scratchRows = nextRows, r.rows[:0]
	clear(r.byKey)
	clear(r.byDup)
	clear(r.dupCounts)
	r.hasDups = hasAnyDup
	for i, e := range r.rows {
		if e.occ == 0 {
			r.byKey[e.key] = i
		} else {
			r.byDup[dupKey[K]{key: e.key, occ: e.occ}] = i
			r.dupCounts[e.key] = e.occ
		}
	}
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
	copy(parent.children[curIdx:], parent.children[curIdx+1:])
	parent.children = parent.children[:len(parent.children)-1]

	insIdx := slotIndexBefore(parent, anchor)
	parent.children = append(parent.children, nil)
	copy(parent.children[insIdx+1:], parent.children[insIdx:])
	parent.children[insIdx] = target
}
