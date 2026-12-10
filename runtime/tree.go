package runtime

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// DefaultMaxFlushIterations is the circuit-breaker cap on oscillating UI Watch <-> Effect
// cycles within a single Tree.Flush() pass (modeled on Angular NG0103).
const DefaultMaxFlushIterations = 100

// FlushCycleError is panicked (or routed to an enclosing ErrorBoundary) when reactive
// UI Watch blocks and Effects continuously re-dirty each other beyond MaxFlushIterations.
type FlushCycleError struct {
	Iterations int
	Paths      []string
}

func (e *FlushCycleError) Error() string {
	if len(e.Paths) == 0 {
		return fmt.Sprintf("gx/runtime: infinite reactive flush cycle (NG0103): exceeded %d iterations", e.Iterations)
	}
	return fmt.Sprintf("gx/runtime: infinite reactive flush cycle (NG0103): exceeded %d iterations; oscillating blocks: [%s]",
		e.Iterations, strings.Join(e.Paths, ", "))
}

// Tree owns an isolated mounted UI hierarchy, its *signals.Runtime, its Host,
// and its zero-allocation depth-sorted topological render queue.
type Tree struct {
	rt             *signals.Runtime
	host           Host
	env            *Env
	root           *BlockHead
	onError        func(err any, stack []byte)
	onDiag         func(Diagnostic)
	portalTargets  map[string]NodeID
	defaultOverlay NodeID
	buckets        [][]*BlockHead
	leavingSlots   []*Slot
	asm            Assembler
	treeDebugState
	maxQueuedDepth int
	maxFlushIters  int
	forceImmediate int
	inLeaveHold    int
	flushing       bool
	strictDiag     bool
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

func (t *Tree) Runtime() *signals.Runtime { return t.rt }
func (t *Tree) Host() Host                { return t.host }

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
	if (b.flags & flagEffHidden) != 0 {
		// Zero-CPU suspension: do not enqueue or run Watch while hidden!
		b.flags |= flagDirtyWhileHidden
		return
	}
	if (b.flags & flagQueued) != 0 {
		return
	}
	b.flags |= flagQueued
	d := int(b.depth)
	for len(t.buckets) <= d {
		t.buckets = append(t.buckets, nil)
	}
	t.buckets[d] = append(t.buckets[d], b)
	if d > t.maxQueuedDepth {
		t.maxQueuedDepth = d
	}
}

func (t *Tree) drainWatchBuckets() {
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
			if (b.flags & flagEffHidden) != 0 {
				b.flags |= flagDirtyWhileHidden
				continue
			}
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
}

func (t *Tree) tripFlushCycle(limit int) (isolated bool) {
	var paths []string
	seen := make(map[string]struct{})
	var deepestEB *errorBoundaryState
	deepestDepth := -1

	for d := 0; d < len(t.buckets); d++ {
		for idx, b := range t.buckets[d] {
			t.buckets[d][idx] = nil
			if b == nil {
				continue
			}
			b.flags &^= flagQueued
			if (b.flags & flagDestroyed) != 0 {
				continue
			}
			p := b.Path()
			if _, dup := seen[p]; !dup {
				seen[p] = struct{}{}
				paths = append(paths, p)
			}
			if b.errBoundary != nil && int(b.depth) > deepestDepth {
				deepestEB = b.errBoundary
				deepestDepth = int(b.depth)
			}
		}
		t.buckets[d] = t.buckets[d][:0]
	}
	t.maxQueuedDepth = -1

	err := &FlushCycleError{
		Iterations: limit,
		Paths:      paths,
	}
	if deepestEB != nil && !deepestEB.tripped {
		deepestEB.trip(err, debug.Stack())
		return true
	}
	panic(err)
}

// Flush executes dirty UI Watch blocks strictly top-down (depth 0 -> maxDepth) FIRST
// so host controls and Refs reflect the latest signal state, and THEN flushes pending
// user Effects on Runtime (aligned 1:1 with Angular's view-refresh-before-effects order
// and NG0103 cycle protection).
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

	for {
		if t.maxQueuedDepth >= 0 {
			iterations++
			if iterations > maxIters {
				if t.tripFlushCycle(maxIters) {
					continue
				}
			}
			t.drainWatchBuckets()
			if t.maxQueuedDepth >= 0 {
				continue
			}
		}

		t.rt.Flush()
		if t.maxQueuedDepth < 0 {
			return
		}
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
func (r *RootRef) Flush()                    { r.tree.Flush() }
func (r *RootRef) SetHidden(h bool)          { r.root.setSelfHidden(h) }
func (r *RootRef) IsHidden() bool            { return r.root.IsHidden() }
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
	rootSlot := newRootSlot(hostParent, SubSlotDefault)
	rootHead := &BlockHead{}
	rootHead.init(&TViewRootBlock, tree, nil, rootSlot, anim.TransitionSpec{})
	tree.root = rootHead
	if tree.env != nil {
		tree.env.populate(rootHead.ensureProviders())
	}

	srt.Batch(func() {
		srt.UntrackDo(func() {
			if rootView != nil {
				asm, saved := tree.enterSubtree(rootHead, rootSlot)
				defer tree.leaveSubtree(saved)
				rootView.Mount(asm)
			}
		})
	})
	tree.Flush()
	return &RootRef{tree: tree, root: rootHead}
}
