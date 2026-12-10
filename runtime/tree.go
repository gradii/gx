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
	portalTargets  map[string]NodeID
	defaultOverlay NodeID
	buckets        [][]*BlockHead
	leavingSlots   []*Slot
	treeDebugState
	maxQueuedDepth int
	forceImmediate int
	inLeaveHold    int
	flushing       bool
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

// Flush drains all pending reactive Effects on Runtime and executes dirty UI Watch
// blocks strictly top-down (depth 0 -> maxDepth) so parent structural blocks always
// destroy unmounted child blocks before child expressions can evaluate stale/nil data.
func (t *Tree) Flush() {
	if t.flushing {
		return
	}
	t.flushing = true
	defer func() { t.flushing = false }()

	for {
		t.rt.Flush()
		if t.maxQueuedDepth < 0 {
			return
		}
		ranAny := false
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
				ranAny = true
				t.runWatchSafe(b)
			}
			t.buckets[d] = t.buckets[d][:0]
		}
		hasMore := false
		for d := 0; d < len(t.buckets); d++ {
			if len(t.buckets[d]) > 0 {
				hasMore = true
				break
			}
		}
		if !hasMore {
			t.maxQueuedDepth = -1
			if !ranAny {
				return
			}
		}
	}
}

func (t *Tree) runWatchSafe(b *BlockHead) {
	if b.errBoundary == nil || b.errBoundary.mounting {
		b.watch.Run()
		b.updateCount++
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			b.errBoundary.trip(rec, debug.Stack())
		}
	}()
	b.watch.Run()
	b.updateCount++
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
	rootHead.init(CompMeta{Kind: "Root", Name: "Root"}, tree, nil, rootSlot, anim.TransitionSpec{})
	tree.root = rootHead
	if tree.env != nil {
		tree.env.populate(rootHead.ensureProviders())
	}

	asm := &Assembler{
		tree:     tree,
		curBlock: rootHead,
		curSlot:  rootSlot,
	}
	srt.Batch(func() {
		srt.UntrackDo(func() {
			if rootView != nil {
				rootView.Mount(asm)
			}
		})
	})
	tree.Flush()
	return &RootRef{tree: tree, root: rootHead}
}
