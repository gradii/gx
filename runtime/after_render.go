package runtime

import (
	"runtime/debug"

	"github.com/gradii/signals"
)

// LayoutFlusher is an optional extension implemented by simulated in-memory Host
// backends (such as gxtest.Host) that compute intrinsic container minimum sizes
// prior to AfterRender's EarlyRead measurement phase.
type LayoutFlusher interface {
	FlushLayout()
}

// AfterRenderSpec defines the three ordered post-render layout phases executed at the
// end of Tree.Flush() once all reactive UI Watch blocks and Effects have converged
// (1:1 aligned with Angular's afterNextRender / afterEveryRender / afterRenderEffect
// phased pipeline so layout reads never interleave with writes and cause thrashing):
//
//  1. EarlyRead: batch-read layout geometry (read-only under NG0600 in AfterRenderEffect).
//  2. Write:     batch-apply post-render geometry/scroll/signal mutations inside Runtime.Batch.
//  3. Read:      final observation pass after all Write mutations settle (read-only under NG0600 in AfterRenderEffect).
type AfterRenderSpec struct {
	EarlyRead func()
	Write     func()
	Read      func()
}

type afterRenderKind uint8

const (
	afterKindEvery  afterRenderKind = iota // afterEveryRender
	afterKindNext                          // afterNextRender (one-shot)
	afterKindEffect                        // afterRenderEffect (Signal-tracked)
)

const (
	arPhaseEarlyRead uint8 = 1 << iota
	arPhaseWrite
	arPhaseRead
)

type afterRenderEntry struct {
	owner       *BlockHead
	spec        AfterRenderSpec
	earlyWatch  *signals.Watch
	writeWatch  *signals.Watch
	readWatch   *signals.Watch
	kind        afterRenderKind
	dirtyPhases uint8
	runPhases   uint8
	ranPhases   uint8
	dead        bool
}

// AfterNextRender registers a one-shot phased post-render hook (1:1 with Angular
// afterNextRender) executed on the next completed Flush() while c's BlockHead is visible.
func (c *Ctx) AfterNextRender(spec AfterRenderSpec) (unregister func()) {
	if c == nil || c.block == nil {
		return func() {}
	}
	assertAfterRenderScope(c.block, "AfterNextRender")
	return c.block.tree.registerAfterRender(c.block, spec, afterKindNext)
}

// AfterEveryRender registers a component-scoped phased post-render hook (1:1 with Angular
// afterEveryRender) executed at the end of every Flush() that performed render work while
// c's BlockHead is visible.
func (c *Ctx) AfterEveryRender(spec AfterRenderSpec) (unregister func()) {
	if c == nil || c.block == nil {
		return func() {}
	}
	assertAfterRenderScope(c.block, "AfterEveryRender")
	return c.block.tree.registerAfterRender(c.block, spec, afterKindEvery)
}

// AfterRenderEffect registers a Signal-tracked reactive phased post-render hook (1:1 with
// Angular afterRenderEffect): EarlyRead and Read enforce NG0600 read-only Signal semantics,
// Write allows Signal mutations inside Batch, and the hook re-runs ONLY when Signals read
// inside its phases change (0 executions on unrelated UI updates).
func (c *Ctx) AfterRenderEffect(spec AfterRenderSpec) (unregister func()) {
	if c == nil || c.block == nil {
		return func() {}
	}
	assertAfterRenderScope(c.block, "AfterRenderEffect")
	return c.block.tree.registerAfterRender(c.block, spec, afterKindEffect)
}

// AfterNextRender registers a one-shot phased post-render hook scoped to m.CurrentBlock().
func (m *Assembler) AfterNextRender(spec AfterRenderSpec) (unregister func()) {
	if m == nil || m.curBlock == nil {
		return func() {}
	}
	return m.tree.registerAfterRender(m.curBlock, spec, afterKindNext)
}

// AfterEveryRender registers a phased post-render hook scoped to m.CurrentBlock()
// (used by floating popup anchors that must also track external layout shifts).
func (m *Assembler) AfterEveryRender(spec AfterRenderSpec) (unregister func()) {
	if m == nil || m.curBlock == nil {
		return func() {}
	}
	return m.tree.registerAfterRender(m.curBlock, spec, afterKindEvery)
}

// AfterRenderEffect registers a Signal-tracked reactive phased post-render hook scoped to m.CurrentBlock().
func (m *Assembler) AfterRenderEffect(spec AfterRenderSpec) (unregister func()) {
	if m == nil || m.curBlock == nil {
		return func() {}
	}
	return m.tree.registerAfterRender(m.curBlock, spec, afterKindEffect)
}

// RequestAfterRender marks the tree so the current or next Flush() executes active
// AfterEveryRender / AfterNextRender hooks after an imperative host geometry mutation.
func (t *Tree) RequestAfterRender() {
	t.markAfterRenderDirty()
}

func (t *Tree) markAfterRenderDirty() {
	if t == nil {
		return
	}
	wasPending := t.HasPendingWork()
	t.afterRenderDirty = true
	if !wasPending && len(t.afterRender) > 0 {
		t.notifyWakeup()
	}
}

func (e *afterRenderEntry) destroyWatches() {
	if e.earlyWatch != nil {
		e.earlyWatch.Destroy()
		e.earlyWatch = nil
	}
	if e.writeWatch != nil {
		e.writeWatch.Destroy()
		e.writeWatch = nil
	}
	if e.readWatch != nil {
		e.readWatch.Destroy()
		e.readWatch = nil
	}
}

func (t *Tree) registerAfterRender(owner *BlockHead, spec AfterRenderSpec, kind afterRenderKind) func() {
	if t == nil || owner == nil || (owner.flags&flagDestroyed) != 0 {
		return func() {}
	}
	if spec.EarlyRead == nil && spec.Write == nil && spec.Read == nil {
		return func() {}
	}
	entry := &afterRenderEntry{
		owner: owner,
		spec:  spec,
		kind:  kind,
	}
	if kind == afterKindEffect {
		if spec.EarlyRead != nil {
			entry.dirtyPhases |= arPhaseEarlyRead
			fn := spec.EarlyRead
			entry.earlyWatch = t.rt.CreateWatch(func() {
				entry.ranPhases |= arPhaseEarlyRead
				fn()
			}, func(_ *signals.Watch) {
				entry.dirtyPhases |= arPhaseEarlyRead
				t.markAfterRenderDirty()
			}, false) // NG0600: read-only phase
		}
		if spec.Write != nil {
			entry.dirtyPhases |= arPhaseWrite
			fn := spec.Write
			entry.writeWatch = t.rt.CreateWatch(func() {
				entry.ranPhases |= arPhaseWrite
				fn()
			}, func(_ *signals.Watch) {
				entry.dirtyPhases |= arPhaseWrite
				t.markAfterRenderDirty()
			}, true) // Write phase permits Signal writes
		}
		if spec.Read != nil {
			entry.dirtyPhases |= arPhaseRead
			fn := spec.Read
			entry.readWatch = t.rt.CreateWatch(func() {
				entry.ranPhases |= arPhaseRead
				fn()
			}, func(_ *signals.Watch) {
				entry.dirtyPhases |= arPhaseRead
				t.markAfterRenderDirty()
			}, false) // NG0600: read-only phase
		}
	}

	t.afterRender = append(t.afterRender, entry)
	t.markAfterRenderDirty()

	unreg := func() {
		if !entry.dead {
			entry.dead = true
			entry.destroyWatches()
		}
	}
	if owner.scope != nil {
		owner.scope.OnDestroy(unreg)
	}
	return unreg
}

func (t *Tree) invokeAfterRenderSafe(owner *BlockHead, fn func(), watch *signals.Watch) {
	if owner == nil || (owner.flags&flagDestroyed) != 0 {
		return
	}
	run := func() {
		if watch != nil {
			watch.Run()
		} else if fn != nil {
			t.rt.UntrackDo(fn)
		}
	}
	eb := owner.errBoundary
	if (eb == nil || eb.mounting) && t.onError == nil {
		run()
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			stack := debug.Stack()
			if eb != nil && !eb.mounting && !eb.tripped {
				eb.trip(rec, stack)
			} else if t.onError != nil {
				t.rt.UntrackDo(func() {
					t.onError(rec, stack)
				})
			} else {
				panic(rec)
			}
		}
	}()
	run()
}

func (t *Tree) compactAfterRender() {
	w := 0
	for i, e := range t.afterRender {
		t.afterRender[i] = nil
		if e != nil && !e.dead && e.owner != nil && (e.owner.flags&flagDestroyed) == 0 {
			t.afterRender[w] = e
			w++
		} else if e != nil {
			e.destroyWatches()
		}
	}
	t.afterRender = t.afterRender[:w]
}

// runAfterRender executes eligible, visible AfterNextRender / AfterEveryRender /
// AfterRenderEffect entries strictly in EarlyRead -> Write -> Read phase order.
func (t *Tree) runAfterRender() {
	t.afterRenderDirty = false
	if len(t.afterRender) == 0 {
		return
	}

	active := t.afterRenderBuf[:0]
	hasDead := false
	snapshotLen := len(t.afterRender)
	for i := 0; i < snapshotLen; i++ {
		e := t.afterRender[i]
		if e == nil || e.dead || e.owner == nil || (e.owner.flags&flagDestroyed) != 0 {
			hasDead = true
			continue
		}
		if (e.owner.flags & flagEffHidden) != 0 {
			continue
		}
		var mask uint8
		if e.kind == afterKindEffect {
			if e.dirtyPhases == 0 {
				continue
			}
			mask = e.dirtyPhases
			e.dirtyPhases = 0
		} else {
			mask = arPhaseEarlyRead | arPhaseWrite | arPhaseRead
		}
		e.runPhases = mask
		e.ranPhases = 0
		active = append(active, e)
	}
	t.afterRenderBuf = active[:0]

	if len(active) == 0 {
		if hasDead {
			t.compactAfterRender()
		}
		return
	}

	if lf, ok := t.host.(LayoutFlusher); ok {
		lf.FlushLayout()
	}

	// Phase 1: EarlyRead
	for _, e := range active {
		if !e.dead && (e.runPhases&arPhaseEarlyRead) != 0 && e.spec.EarlyRead != nil {
			t.invokeAfterRenderSafe(e.owner, e.spec.EarlyRead, e.earlyWatch)
		}
	}

	// Phase 2: Write (coalesced inside Runtime.Batch)
	t.rt.Batch(func() {
		for _, e := range active {
			if e.dead || e.spec.Write == nil {
				continue
			}
			shouldRun := (e.runPhases & arPhaseWrite) != 0
			if e.writeWatch != nil && (e.ranPhases&arPhaseEarlyRead) != 0 {
				shouldRun = true
				prevDirty := t.afterRenderDirty
				e.writeWatch.Notify()
				e.dirtyPhases &^= arPhaseWrite
				t.afterRenderDirty = prevDirty
			}
			if shouldRun {
				t.invokeAfterRenderSafe(e.owner, e.spec.Write, e.writeWatch)
			}
		}
	})

	// Phase 3: Read
	for _, e := range active {
		if !e.dead && e.spec.Read != nil {
			shouldRun := (e.runPhases & arPhaseRead) != 0
			if e.readWatch != nil && (e.ranPhases&(arPhaseEarlyRead|arPhaseWrite)) != 0 {
				shouldRun = true
				prevDirty := t.afterRenderDirty
				e.readWatch.Notify()
				e.dirtyPhases &^= arPhaseRead
				t.afterRenderDirty = prevDirty
			}
			if shouldRun {
				t.invokeAfterRenderSafe(e.owner, e.spec.Read, e.readWatch)
			}
		}
		if e.kind == afterKindNext {
			e.dead = true
			hasDead = true
		}
	}

	clear(active)
	if hasDead {
		t.compactAfterRender()
	}
}
