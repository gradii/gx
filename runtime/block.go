package runtime

import (
	"fmt"
	"strings"

	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

type blockFlags uint16

const (
	flagQueued blockFlags = 1 << iota
	flagHidden
	flagParentHidden
	flagDirtyWhileHidden
	flagCanProvide
	flagCanInject
	flagDestroyed
	flagSingleRootChecked
	flagExtModsApplied
	flagHiddenApplied
	flagStandaloneInjector

	maskHidden = flagHidden | flagParentHidden
)

type portalTether struct {
	origin *BlockHead
	fn     func()
}

func (t *portalTether) unlink() {
	if t == nil || t.origin == nil {
		return
	}
	orig := t.origin
	t.origin = nil
	t.fn = nil
	if orig.hooks == nil {
		return
	}
	list := orig.hooks.onDestroy
	for i, cur := range list {
		if cur == t {
			last := len(list) - 1
			list[i] = list[last]
			list[last] = nil
			orig.hooks.onDestroy = list[:last]
			return
		}
	}
}

type blockHooks struct {
	onMount   []func()
	onShow    []func()
	onHide    []func()
	onDestroy []*portalTether
}

// BlockHead is the universal 104-byte (64-bit) scheduling, DI, visibility-suspension,
// and lifecycle header embedded in both AOT-generated .gx block structs and pure-Go
// DynamicBlocks (modeled on Angular LView header + shared static *TView descriptor).
type BlockHead struct {
	tview       *TView
	tree        *Tree
	parent      *BlockHead
	firstChild  *BlockHead
	nextSibling *BlockHead
	slot        *Slot
	scope       *signals.DestroyRef
	watch       *signals.Watch
	providers   *diFrame
	errBoundary *errorBoundaryState
	hooks       *blockHooks
	blockDebugState
	depth       uint16
	flags       blockFlags
	ownedNodes  uint32
	updateCount uint32
}

func (b *BlockHead) init(tview *TView, tree *Tree, parent *BlockHead, slot *Slot, leaveSpec anim.TransitionSpec) {
	if tview == nil {
		tview = &TViewDynamicComp
	}
	b.tview = tview
	b.tree = tree
	b.parent = parent
	b.slot = slot
	if parent != nil {
		b.depth = parent.depth + 1
		b.errBoundary = parent.errBoundary
		if (parent.flags & maskHidden) != 0 {
			b.flags |= flagParentHidden
		}
		b.nextSibling = parent.firstChild
		parent.firstChild = b
	}
	b.scope = tree.rt.NewDestroyRef()
	b.scope.OnDestroy(func() {
		b.flags |= flagDestroyed
		if b.watch != nil {
			b.watch.Destroy()
			b.watch = nil
		}
		if b.hooks != nil && len(b.hooks.onDestroy) > 0 {
			tethers := b.hooks.onDestroy
			b.hooks.onDestroy = nil
			for _, t := range tethers {
				if t != nil && t.fn != nil {
					fn := t.fn
					t.origin = nil
					t.fn = nil
					fn()
				}
			}
		}
		willHoldVisuals := (!leaveSpec.IsZero() || b.slot.hasPendingLeave()) && tree.forceImmediate == 0
		if willHoldVisuals {
			tree.inLeaveHold++
		}
		for b.firstChild != nil {
			ch := b.firstChild
			b.firstChild = ch.nextSibling
			ch.nextSibling = nil
			ch.parent = nil
			ch.scope.Destroy()
		}
		if willHoldVisuals {
			tree.inLeaveHold--
		}
		if b.parent != nil {
			b.parent.unlinkChild(b)
			b.parent = nil
		}
		if b.slot != nil {
			s := b.slot
			b.slot = nil
			if tree.inLeaveHold > 0 && !s.isPortalRoot {
				return
			}
			s.leaveSubtree(tree, leaveSpec)
		}
	})
}

func (b *BlockHead) unlinkChild(target *BlockHead) {
	var prev *BlockHead
	for cur := b.firstChild; cur != nil; cur = cur.nextSibling {
		if cur == target {
			if prev == nil {
				b.firstChild = cur.nextSibling
			} else {
				prev.nextSibling = cur.nextSibling
			}
			cur.nextSibling = nil
			return
		}
		prev = cur
	}
}

func (b *BlockHead) TView() *TView          { return b.tview }
func (b *BlockHead) IsHidden() bool         { return (b.flags & flagHidden) != 0 }
func (b *BlockHead) IsParentHidden() bool   { return (b.flags & flagParentHidden) != 0 }
func (b *BlockHead) IsSuspended() bool      { return (b.flags & maskHidden) != 0 }
func (b *BlockHead) IsDirtySuspended() bool { return (b.flags & flagDirtyWhileHidden) != 0 }
func (b *BlockHead) UpdateCount() int       { return int(b.updateCount) }
func (b *BlockHead) OwnedNodes() int        { return int(b.ownedNodes) }

func (b *BlockHead) ensureProviders() *diFrame {
	if b.providers == nil {
		b.providers = &diFrame{}
	}
	return b.providers
}

func (b *BlockHead) ensureHooks() *blockHooks {
	if b.hooks == nil {
		b.hooks = &blockHooks{}
	}
	return b.hooks
}

func (b *BlockHead) addDestroyTether(fn func()) *portalTether {
	if b == nil || fn == nil || (b.flags&flagDestroyed) != 0 {
		return nil
	}
	t := &portalTether{origin: b, fn: fn}
	h := b.ensureHooks()
	h.onDestroy = append(h.onDestroy, t)
	return t
}

func (b *BlockHead) fireOnMount() {
	if b.hooks == nil || len(b.hooks.onMount) == 0 || (b.flags&flagDestroyed) != 0 {
		return
	}
	hooks := b.hooks.onMount
	b.hooks.onMount = nil
	for _, fn := range hooks {
		if (b.flags & flagDestroyed) != 0 {
			return
		}
		b.tree.rt.UntrackDo(fn)
	}
}

func (b *BlockHead) Path() string {
	var buf [16]string
	parts := buf[:0]
	for cur := b; cur != nil; {
		if label := cur.formatBlockLabel(false); label != "" {
			parts = append(parts, label)
		}
		if cur.parent != nil {
			cur = cur.parent
		} else if cur.providers != nil && cur.providers.hasOverride {
			cur = cur.providers.parentOverride
		} else {
			break
		}
	}
	for l, r := 0, len(parts)-1; l < r; l, r = l+1, r-1 {
		parts[l], parts[r] = parts[r], parts[l]
	}
	return strings.Join(parts, " > ")
}

func (b *BlockHead) setHidden(hidden bool) {
	if (b.flags & flagDestroyed) != 0 {
		return
	}
	wasOwn := (b.flags & flagHidden) != 0
	if wasOwn == hidden {
		return
	}
	wasSuspended := (b.flags & maskHidden) != 0
	if hidden {
		b.flags |= flagHidden
	} else {
		b.flags &^= flagHidden
	}
	nowSuspended := (b.flags & maskHidden) != 0
	if wasSuspended == nowSuspended {
		// Ancestor is already hidden (flagParentHidden != 0): update own slot flag
		// without walking descendants, since effective suspension did not change.
		if b.slot != nil && !b.slot.isPortalRoot {
			b.slot.setHidden(b.tree.host, hidden)
		}
		return
	}
	t := b.tree
	base := len(t.visHooks)
	if nowSuspended {
		b.propagateHide(true)
	} else {
		b.propagateShow(true)
	}
	end := len(t.visHooks)
	if end == base {
		return
	}
	defer func() {
		clear(t.visHooks[base:end])
		t.visHooks = t.visHooks[:base]
	}()
	if nowSuspended {
		for i := base; i < end; i++ {
			hb := t.visHooks[i]
			if (hb.flags&flagDestroyed) != 0 || hb.hooks == nil {
				continue
			}
			for _, fn := range hb.hooks.onHide {
				t.rt.UntrackDo(fn)
			}
		}
		return
	}
	for i := base; i < end; i++ {
		hb := t.visHooks[i]
		if (hb.flags&(flagDestroyed|maskHidden)) != 0 || hb.hooks == nil {
			continue
		}
		for _, fn := range hb.hooks.onShow {
			t.rt.UntrackDo(fn)
		}
	}
}

func (b *BlockHead) propagateHide(toggleOwnSlot bool) {
	if b.slot != nil {
		if b.slot.isPortalRoot {
			// Kite-string <Portal> lives in OverlayRoot, so hide it explicitly when
			// any logical ancestor becomes hidden.
			b.slot.setHidden(b.tree.host, true)
		} else if toggleOwnSlot {
			b.slot.setHidden(b.tree.host, true)
		}
	}
	if b.firstChild != nil {
		var stackKids [16]*BlockHead
		kids := stackKids[:0]
		for ch := b.firstChild; ch != nil; ch = ch.nextSibling {
			kids = append(kids, ch)
		}
		for _, ch := range kids {
			if (ch.flags&flagDestroyed) != 0 || (ch.flags&flagParentHidden) != 0 {
				continue
			}
			ch.flags |= flagParentHidden
			if (ch.flags & flagHidden) != 0 {
				// Subtree pruning: ch itself is already hidden, so descendants remain suspended.
				continue
			}
			ch.propagateHide(false)
		}
	}
	if b.hooks != nil && len(b.hooks.onHide) > 0 {
		b.tree.visHooks = append(b.tree.visHooks, b)
	}
}

func (b *BlockHead) propagateShow(toggleOwnSlot bool) {
	b.tree.markAfterRenderDirty()
	// Becoming visible: flush deferred Watch BEFORE flipping SetVisible(true)
	// so users never see a single frame of stale values!
	if (b.flags&flagDirtyWhileHidden) != 0 && b.watch != nil {
		b.flags &^= flagDirtyWhileHidden
		b.tree.runWatchSafe(b)
		if (b.flags & flagDestroyed) != 0 {
			return
		}
	}
	if b.firstChild != nil {
		var stackKids [16]*BlockHead
		kids := stackKids[:0]
		for ch := b.firstChild; ch != nil; ch = ch.nextSibling {
			kids = append(kids, ch)
		}
		for _, ch := range kids {
			if (ch.flags&flagDestroyed) != 0 || (ch.flags&flagParentHidden) == 0 {
				continue
			}
			ch.flags &^= flagParentHidden
			if (ch.flags & flagHidden) != 0 {
				// Subtree pruning: ch itself remains hidden.
				continue
			}
			ch.propagateShow(false)
		}
	}
	if b.slot != nil {
		if b.slot.isPortalRoot {
			b.slot.setHidden(b.tree.host, false)
		} else if toggleOwnSlot {
			b.slot.setHidden(b.tree.host, (b.flags&flagHidden) != 0)
		}
	}
	if b.hooks != nil && len(b.hooks.onShow) > 0 {
		b.tree.visHooks = append(b.tree.visHooks, b)
	}
}

// SetNodeHidden sets a native widget's own hidden state on its Slot so
// enclosing visibility regions (such as @show branches or hidden components)
// compose with element-level hidden instead of clobbering it.
func (b *BlockHead) SetNodeHidden(id NodeID, hidden bool) {
	if b == nil || b.tree == nil {
		return
	}
	for cur := b; cur != nil; cur = cur.parent {
		if cur.slot == nil {
			continue
		}
		if cur.slot.node == id {
			cur.slot.setNodeHidden(b.tree.host, hidden)
			return
		}
		if leaf := cur.slot.findMountedLeafSlot(id); leaf != nil {
			leaf.setNodeHidden(b.tree.host, hidden)
			return
		}
	}
	b.tree.host.SetVisible(id, !hidden)
}

func (b *BlockHead) attachWatch(fn func(), allowSignalWrites bool) {
	w := b.tree.rt.CreateWatch(fn, func(_ *signals.Watch) {
		b.tree.enqueue(b)
	}, allowSignalWrites)
	b.watch = w
	if (b.flags & maskHidden) != 0 {
		b.flags |= flagDirtyWhileHidden
		return
	}
	b.tree.runWatchSafe(b)
}

func (b *BlockHead) dump(sb *strings.Builder, prefix string, isLast, isRoot bool) {
	connector := ""
	childPrefix := prefix
	if !isRoot {
		if isLast {
			connector = "└─ "
			childPrefix = prefix + "   "
		} else {
			connector = "├─ "
			childPrefix = prefix + "│  "
		}
	}
	vis := "visible"
	if (b.flags & flagHidden) != 0 {
		vis = "HIDDEN"
	} else if (b.flags & flagParentHidden) != 0 {
		vis = "parent-hidden"
	}
	state := "active"
	if (b.flags & maskHidden) != 0 {
		state = "SUSPENDED"
	}
	label := b.formatBlockLabel(true)
	fmt.Fprintf(sb, "%s%s[%s] (depth=%d, %s, %s, nodes=%d, dirtySuspended=%v, updates=%d)\n",
		prefix, connector, label, b.depth, vis, state, b.ownedNodes, b.IsDirtySuspended(), b.updateCount)

	var kids []*BlockHead
	for ch := b.firstChild; ch != nil; ch = ch.nextSibling {
		kids = append(kids, ch)
	}
	for i := len(kids) - 1; i >= 0; i-- {
		kids[i].dump(sb, childPrefix, i == 0, false)
	}
}

// DynamicBlock is the general-purpose block backing hand-written pure-Go components
// (Option A). It embeds the exact same 104-byte BlockHead as AOT-compiled .gx blocks
// and coalesces all dynamic properties of the component into 1 single CreateWatch.
type DynamicBlock struct {
	BlockHead
	nodes    [8]NodeID
	extra    []NodeID
	updaters []func()
}

func (d *DynamicBlock) recordNode(id NodeID) {
	idx := int(d.ownedNodes)
	d.ownedNodes++
	if idx < len(d.nodes) {
		d.nodes[idx] = id
	} else {
		d.extra = append(d.extra, id)
	}
}

func (d *DynamicBlock) AddUpdater(fn func()) {
	if fn != nil {
		d.updaters = append(d.updaters, fn)
	}
}
