package runtime

import (
	"runtime/debug"
	"strings"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// Tree owns an isolated mounted UI hierarchy, its *signals.Runtime, its Host,
// and its zero-allocation depth-sorted topological render queue.
type Tree struct {
	rt             *signals.Runtime
	host           Host
	env            *Env
	root           *BlockHead
	onError        func(err any, stack []byte)
	onDiag         func(Diagnostic)
	onWakeup       func()
	portalTargets  map[string]NodeID
	hostRootSlots  map[hostSlotKey]*Slot
	defaultOverlay NodeID
	buckets        [][]*BlockHead
	leavingSlots   []*Slot
	afterRender    []*afterRenderEntry
	afterRenderBuf []*afterRenderEntry
	visHooks       []*BlockHead
	asm            Assembler
	treeDebugState
	maxQueuedDepth   int
	maxFlushIters    int
	forceImmediate   int
	inLeaveHold      int
	flushing         bool
	mounting         bool
	afterRenderDirty bool
	strictDiag       bool
}

// MountOption configures MountRoot.
type MountOption func(*Tree)

// WithEnv attaches a root DI Env to a mounted Tree.
func WithEnv(env *Env) MountOption {
	return func(t *Tree) { t.env = env }
}

// WithOverlayRoot configures the default top-level overlay container NodeID for <Portal>.
func WithOverlayRoot(overlayParent NodeID) MountOption {
	return func(t *Tree) { t.defaultOverlay = overlayParent }
}

// WithPortalLayer maps a named portal layer (e.g. "modal", "popover", "tooltip", "toast")
// to a specific physical host container NodeID.
func WithPortalLayer(layer string, hostParent NodeID) MountOption {
	return func(t *Tree) {
		if t.portalTargets == nil {
			t.portalTargets = make(map[string]NodeID, 4)
		}
		t.portalTargets[layer] = hostParent
	}
}

// WithMaxFlushIterations overrides DefaultMaxFlushIterations for NG0103 cycle detection.
func WithMaxFlushIterations(limit int) MountOption {
	return func(t *Tree) { t.maxFlushIters = limit }
}

// WithErrorHandler registers a root error handler invoked when an @Event callback
// panics outside any enclosing ErrorBoundary (modeled on Angular ErrorHandler).
func WithErrorHandler(fn func(err any, stack []byte)) MountOption {
	return func(t *Tree) { t.onError = fn }
}

// WithWakeup registers an edge-triggered host scheduler callback (modeled on Angular
// Zoneless ChangeDetectionScheduler.notify) invoked strictly on 0 -> 1 dirty transitions
// outside MountRoot / Flush so event-driven hosts sleep at 0 CPU/CGo across idle frames.
func WithWakeup(fn func()) MountOption {
	return func(t *Tree) { t.onWakeup = fn }
}

func (t *Tree) Runtime() *signals.Runtime { return t.rt }
func (t *Tree) Host() Host                { return t.host }
func (t *Tree) Injector() Injector        { return Injector{block: t.root} }

// ResolvePortalLayer returns the physical host container NodeID registered for layer
// (falling back to WithOverlayRoot, or 0 if neither is configured).
func (t *Tree) ResolvePortalLayer(layer string) NodeID {
	if t == nil {
		return 0
	}
	return t.resolvePortalTarget(layer, 0)
}

// HasPendingWork reports whether dirty UI Watch blocks or phased AfterRender hooks
// await execution on the next Flush().
func (t *Tree) HasPendingWork() bool {
	return t != nil && (t.maxQueuedDepth >= 0 || (t.afterRenderDirty && len(t.afterRender) > 0))
}

func (t *Tree) notifyWakeup() {
	if t != nil && !t.flushing && !t.mounting && t.onWakeup != nil {
		t.onWakeup()
	}
}

func (t *Tree) registerLeavingSlot(s *Slot) {
	t.leavingSlots = append(t.leavingSlots, s)
}

func (t *Tree) unregisterLeavingSlot(s *Slot) {
	for i, cur := range t.leavingSlots {
		if cur == s {
			last := len(t.leavingSlots) - 1
			t.leavingSlots[i] = t.leavingSlots[last]
			t.leavingSlots[last] = nil
			t.leavingSlots = t.leavingSlots[:last]
			return
		}
	}
}

type hostSlotKey struct {
	hostParent NodeID
	subSlot    SubSlotID
}

// hostContainerSlot returns the shared root virtual Slot tracking child insertion
// indices inside (hostParent, subSlot), ensuring multiple <Portal> instances and
// HostOutlets targeting the same overlay layer stack in chronological LIFO order
// (newly opened portals append on top of earlier portals rather than at index 0).
func (t *Tree) hostContainerSlot(hostParent NodeID, subSlot SubSlotID) *Slot {
	if t == nil {
		return newRootSlot(hostParent, subSlot)
	}
	key := hostSlotKey{hostParent: hostParent, subSlot: subSlot}
	if s, ok := t.hostRootSlots[key]; ok {
		return s
	}
	if t.hostRootSlots == nil {
		t.hostRootSlots = make(map[hostSlotKey]*Slot, 8)
	}
	s := newRootSlot(hostParent, subSlot)
	t.hostRootSlots[key] = s
	return s
}

func (t *Tree) resolvePortalTarget(layer string, fallback NodeID) NodeID {
	if t.portalTargets != nil {
		if id, ok := t.portalTargets[layer]; ok && id != 0 {
			return id
		}
	}
	if t.defaultOverlay != 0 {
		return t.defaultOverlay
	}
	return fallback
}

func (t *Tree) enqueue(b *BlockHead) {
	if b == nil || (b.flags&flagDestroyed) != 0 {
		return
	}
	if (b.flags & maskHidden) != 0 {
		// Zero-CPU suspension: do not enqueue or run Watch while hidden or parent-hidden!
		b.flags |= flagDirtyWhileHidden
		return
	}
	if (b.flags & flagQueued) != 0 {
		return
	}
	wasPending := t.HasPendingWork()
	b.flags |= flagQueued
	d := int(b.depth)
	for len(t.buckets) <= d {
		t.buckets = append(t.buckets, nil)
	}
	t.buckets[d] = append(t.buckets[d], b)
	if d > t.maxQueuedDepth {
		t.maxQueuedDepth = d
	}
	if !wasPending {
		t.notifyWakeup()
	}
}

func (t *Tree) drainWatchBuckets() (ranAny bool) {
	for d := 0; d <= t.maxQueuedDepth; d++ {
		for idx := 0; idx < len(t.buckets[d]); idx++ {
			b := t.buckets[d][idx]
			t.buckets[d][idx] = nil
			if b == nil {
				continue
			}
			b.flags &^= flagQueued
			if (b.flags&flagDestroyed) != 0 || b.watch == nil {
				continue
			}
			if (b.flags & maskHidden) != 0 {
				b.flags |= flagDirtyWhileHidden
				continue
			}
			ranAny = true
			t.runWatchSafe(b)
		}
		t.buckets[d] = t.buckets[d][:0]
	}

	nextMax := -1
	for d := len(t.buckets) - 1; d >= 0; d-- {
		if len(t.buckets[d]) > 0 {
			nextMax = d
			break
		}
	}
	t.maxQueuedDepth = nextMax
	return ranAny
}

// Flush executes dirty UI Watch blocks strictly top-down (depth 0 -> maxDepth) FIRST
// so host controls and Refs reflect the latest signal state, flushes pending user
// Effects on Runtime SECOND, and runs phased AfterRender layout hooks (EarlyRead ->
// Write -> Read) THIRD, guarded by NG0103 cycle protection.
func (t *Tree) Flush() {
	if t.flushing {
		return
	}
	t.flushing = true
	defer func() { t.flushing = false }()

	maxIters := t.maxFlushIters
	if maxIters <= 0 {
		maxIters = DefaultMaxFlushIterations
	}
	iterations := 0
	needAfterRender := t.afterRenderDirty

	for {
		if t.maxQueuedDepth >= 0 {
			iterations++
			if iterations > maxIters {
				if t.tripFlushCycle(maxIters) {
					continue
				}
			}
			if t.drainWatchBuckets() {
				needAfterRender = true
			}
			if t.maxQueuedDepth >= 0 {
				continue
			}
		}

		t.rt.Flush()
		if t.maxQueuedDepth >= 0 {
			continue
		}

		if (needAfterRender || t.afterRenderDirty) && len(t.afterRender) > 0 {
			iterations++
			if iterations > maxIters {
				if t.tripFlushCycle(maxIters) {
					continue
				}
			}
			needAfterRender = false
			t.runAfterRender()
			t.rt.Flush()
			if t.maxQueuedDepth >= 0 || t.afterRenderDirty {
				continue
			}
		} else {
			t.afterRenderDirty = false
		}
		return
	}
}

func (t *Tree) runWatchSafe(b *BlockHead) {
	eb := b.errBoundary
	if (eb == nil || eb.mounting) && t.onError == nil {
		b.watch.Run()
		b.updateCount++
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			stack := debug.Stack()
			if eb != nil && !eb.mounting {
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
	b.watch.Run()
	b.updateCount++
}

func (t *Tree) runEventSafe(owner *BlockHead, fn func()) {
	if owner != nil && (owner.flags&flagDestroyed) != 0 {
		return
	}
	var eb *errorBoundaryState
	if owner != nil {
		eb = owner.errBoundary
	}
	if eb == nil && t.onError == nil {
		t.rt.Batch(func() {
			t.rt.UntrackDo(fn)
		})
		return
	}
	var (
		tripped  bool
		panicVal any
		stack    []byte
	)
	t.rt.Batch(func() {
		t.rt.UntrackDo(func() {
			defer func() {
				if rec := recover(); rec != nil {
					tripped = true
					panicVal = rec
					stack = debug.Stack()
				}
			}()
			fn()
		})
	})
	if !tripped {
		return
	}
	if eb != nil && !eb.tripped {
		eb.trip(panicVal, stack)
		t.Flush()
	} else if t.onError != nil {
		t.rt.Batch(func() {
			t.rt.UntrackDo(func() {
				t.onError(panicVal, stack)
			})
		})
		t.Flush()
	}
}

// RootRef represents a mounted top-level application or component tree.
type RootRef struct {
	tree *Tree
	root *BlockHead
}

func (r *RootRef) Tree() *Tree               { return r.tree }
func (r *RootRef) Runtime() *signals.Runtime { return r.tree.rt }
func (r *RootRef) Injector() Injector        { return Injector{block: r.root} }
func (r *RootRef) Origin() Origin            { return Origin{block: r.root} }
func (r *RootRef) PortalOrigin() Origin      { return Origin{block: r.root} }
func (r *RootRef) Flush()                    { r.tree.Flush() }
func (r *RootRef) SetHidden(h bool)          { r.root.setHidden(h) }
func (r *RootRef) IsHidden() bool            { return r.root.IsHidden() }
func (r *RootRef) IsParentHidden() bool      { return r.root.IsParentHidden() }
func (r *RootRef) IsSuspended() bool         { return r.root.IsSuspended() }

func (r *RootRef) Destroy() {
	r.tree.forceImmediate++
	r.root.scope.Destroy()
	for len(r.tree.leavingSlots) > 0 {
		s := r.tree.leavingSlots[len(r.tree.leavingSlots)-1]
		s.removeSubtreeImmediate(r.tree.host)
	}
}

func (r *RootRef) DumpTree() string {
	var sb strings.Builder
	r.root.dump(&sb, "", true, true)
	return sb.String()
}

// MountRoot mounts rootView into hostParent on an isolated Tree and performs the initial render synchronously.
func MountRoot(srt *signals.Runtime, host Host, hostParent NodeID, rootView View, opts ...MountOption) *RootRef {
	if srt == nil {
		panic("gx/runtime.MountRoot: nil signals.Runtime")
	}
	if host == nil {
		panic("gx/runtime.MountRoot: nil Host")
	}
	tree := &Tree{
		rt:             srt,
		host:           host,
		maxQueuedDepth: -1,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(tree)
		}
	}
	rootSlot := tree.hostContainerSlot(hostParent, SubSlotDefault)
	rootHead := &BlockHead{}
	rootHead.init(&TViewRootBlock, tree, nil, rootSlot, anim.TransitionSpec{})
	tree.root = rootHead
	if tree.env != nil {
		tree.env.populate(rootHead.ensureProviders())
	}

	tree.mounting = true
	srt.Batch(func() {
		srt.UntrackDo(func() {
			if rootView != nil {
				asm, saved := tree.enterSubtree(rootHead, rootSlot)
				defer tree.leaveSubtree(saved)
				rootView.Mount(asm)
			}
		})
	})
	tree.mounting = false
	tree.Flush()
	return &RootRef{tree: tree, root: rootHead}
}
