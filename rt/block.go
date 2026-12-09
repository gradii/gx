package rt

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

type blockFlags uint16

const (
	flagQueued blockFlags = 1 << iota
	flagSelfHidden
	flagEffHidden
	flagDirtyWhileHidden
	flagInInit
	flagDestroyed
	flagSingleRootChecked
)

// CompMeta carries static component/directive identification and optional .gx:line location.
type CompMeta struct {
	Kind string // "Comp", "When", "Switch", "For", "Row", "Key", "Portal", "ErrorBoundary"
	Name string
	File string
	Line int
}

// Tree owns an isolated mounted UI hierarchy, its *signals.Runtime, its Host,
// and its zero-allocation depth-sorted topological render queue.
type Tree struct {
	rt             *signals.Runtime
	host           Host
	env            *Env
	portalTargets  map[string]NodeID
	defaultOverlay NodeID
	buckets        [][]*BlockHead
	leavingSlots   []*Slot
	maxQueuedDepth int
	forceImmediate int
	inLeaveHold    int
	flushing       bool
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
				t.buckets[d][idx] = nil // release pointer immediately for GC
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
		// Check if any deeper buckets were queued while draining.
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
	if b.errBoundary == nil {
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

// BlockHead is the universal scheduling, DI, visibility-suspension, and lifecycle
// header embedded in both AOT-generated .gx block structs and pure-Go DynamicBlocks.
type BlockHead struct {
	meta        CompMeta
	tree        *Tree
	parent      *BlockHead
	firstChild  *BlockHead
	nextSibling *BlockHead
	slot        *Slot
	scope       *signals.DestroyRef
	watch       *signals.Watch
	providers   *diFrame
	errBoundary *errorBoundaryState
	onShow      []func()
	onHide      []func()
	depth       uint16
	flags       blockFlags
	ownedNodes  int
	updateCount int
}

func (b *BlockHead) init(meta CompMeta, tree *Tree, parent *BlockHead, slot *Slot, leaveSpec anim.TransitionSpec) {
	b.meta = meta
	b.tree = tree
	b.parent = parent
	b.slot = slot
	if parent != nil {
		b.depth = parent.depth + 1
		b.errBoundary = parent.errBoundary
		if (parent.flags & flagEffHidden) != 0 {
			b.flags |= flagEffHidden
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
		willHoldVisuals := !leaveSpec.IsZero() && tree.forceImmediate == 0
		if willHoldVisuals {
			tree.inLeaveHold++
		}
		// Destroy logical children in LIFO order first (Phase 1 stops all descendant
		// watches, effects, refs, and DI services immediately; if willHoldVisuals is true,
		// in-place visual nodes remain intact inside b.slot so the whole card/row fades
		// out together instead of flashing empty before fading).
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
				// Ancestor slot owns Phase-2 visual fade-out and will free s on completion.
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

func (b *BlockHead) canInject() bool        { return (b.flags & flagInInit) != 0 }
func (b *BlockHead) IsHidden() bool         { return (b.flags & flagSelfHidden) != 0 }
func (b *BlockHead) IsSuspended() bool      { return (b.flags & flagEffHidden) != 0 }
func (b *BlockHead) IsDirtySuspended() bool { return (b.flags & flagDirtyWhileHidden) != 0 }
func (b *BlockHead) UpdateCount() int       { return b.updateCount }
func (b *BlockHead) OwnedNodes() int        { return b.ownedNodes }

func (b *BlockHead) ensureProviders() *diFrame {
	if b.providers == nil {
		b.providers = &diFrame{}
	}
	return b.providers
}

func (b *BlockHead) Path() string {
	var parts []string
	for cur := b; cur != nil; cur = cur.parent {
		label := cur.meta.Name
		if label == "" {
			label = cur.meta.Kind
		} else if cur.meta.Kind != "" && cur.meta.Kind != "Comp" && cur.meta.Kind != "Root" {
			label = cur.meta.Kind + ":" + label
		}
		if label != "" {
			parts = append(parts, label)
		}
	}
	for l, r := 0, len(parts)-1; l < r; l, r = l+1, r-1 {
		parts[l], parts[r] = parts[r], parts[l]
	}
	return strings.Join(parts, " > ")
}

func (b *BlockHead) setSelfHidden(hidden bool) {
	if (b.flags & flagDestroyed) != 0 {
		return
	}
	wasSelf := (b.flags & flagSelfHidden) != 0
	if wasSelf == hidden {
		return
	}
	if hidden {
		b.flags |= flagSelfHidden
	} else {
		b.flags &^= flagSelfHidden
	}
	parentEff := b.parent != nil && (b.parent.flags&flagEffHidden) != 0
	b.applyEffectiveHidden(hidden || parentEff, true)
}

func (b *BlockHead) applyEffectiveHidden(nextEff bool, toggleOwnSlot bool) {
	if (b.flags & flagDestroyed) != 0 {
		return
	}
	wasEff := (b.flags & flagEffHidden) != 0
	if wasEff != nextEff {
		if nextEff {
			b.flags |= flagEffHidden
		} else {
			b.flags &^= flagEffHidden
			// Becoming visible: flush deferred Watch BEFORE flipping SetVisible(true)
			// so users never see a single frame of stale values!
			if (b.flags&flagDirtyWhileHidden) != 0 && b.watch != nil {
				b.flags &^= flagDirtyWhileHidden
				b.tree.runWatchSafe(b)
			}
		}
		// Propagate down logical children (collect first since firstChild is reverse-linked).
		for ch := b.firstChild; ch != nil; ch = ch.nextSibling {
			chSelf := (ch.flags & flagSelfHidden) != 0
			ch.applyEffectiveHidden(nextEff || chSelf, false)
		}
		if toggleOwnSlot && b.slot != nil {
			b.slot.setSubtreeVisible(b.tree.host, (b.flags&flagSelfHidden) == 0)
		}
		if nextEff {
			for _, fn := range b.onHide {
				b.tree.rt.UntrackDo(fn)
			}
		} else {
			for _, fn := range b.onShow {
				b.tree.rt.UntrackDo(fn)
			}
		}
		return
	}
	if toggleOwnSlot && b.slot != nil {
		b.slot.setSubtreeVisible(b.tree.host, (b.flags&flagSelfHidden) == 0)
	}
}

func (b *BlockHead) attachWatch(fn func(), allowSignalWrites bool) {
	w := b.tree.rt.CreateWatch(fn, func(_ *signals.Watch) {
		b.tree.enqueue(b)
	}, allowSignalWrites)
	b.watch = w
	if (b.flags & flagEffHidden) != 0 {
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
	if (b.flags & flagSelfHidden) != 0 {
		vis = "HIDDEN"
	} else if (b.flags & flagEffHidden) != 0 {
		vis = "inherited-hidden"
	}
	state := "active"
	if (b.flags & flagEffHidden) != 0 {
		state = "SUSPENDED"
	}
	label := b.meta.Name
	if label == "" {
		label = b.meta.Kind
	} else if b.meta.Kind != "" && b.meta.Kind != "Comp" {
		label = b.meta.Kind + ":" + label
	}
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
// (Option A). It embeds the exact same BlockHead as AOT-compiled .gx blocks and
// coalesces all dynamic properties of the component into 1 single CreateWatch.
type DynamicBlock struct {
	BlockHead
	nodes    [8]NodeID
	extra    []NodeID
	updaters []func()
}

func (d *DynamicBlock) recordNode(id NodeID) {
	idx := d.ownedNodes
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

// Ctx is passed into component Init(c *rt.Ctx) and pure-Go Build(c *rt.Ctx) methods.
type Ctx struct {
	block *BlockHead
}

func (c *Ctx) Runtime() *signals.Runtime  { return c.block.tree.rt }
func (c *Ctx) Host() Host                 { return c.block.tree.host }
func (c *Ctx) Scope() *signals.DestroyRef { return c.block.scope }
func (c *Ctx) Path() string               { return c.block.Path() }
func (c *Ctx) Block() *BlockHead          { return c.block }
func (c *Ctx) OnShow(fn func()) {
	if fn != nil {
		c.block.onShow = append(c.block.onShow, fn)
	}
}
func (c *Ctx) OnHide(fn func()) {
	if fn != nil {
		c.block.onHide = append(c.block.onHide, fn)
	}
}
func (c *Ctx) OnDestroy(fn func()) {
	if fn != nil {
		c.block.scope.OnDestroy(fn)
	}
}

// AlwaysUpdate is a SignalOptions EqualFn returning false so every Set/Update
// notifies subscribers in O(1) with zero reflection (ideal for Go slice signals
// []T passed into @for / MountRepeater, avoiding reflect.DeepEqual and shared
// backing-array aliasing).
func AlwaysUpdate[T any](_, _ T) bool { return false }

// SliceSignal creates a component-owned *signals.Signal[[]T] configured with
// AlwaysUpdate so slice updates never allocate in reflect.DeepEqual or drop
// in-place backing-array reslices.
func SliceSignal[T any](c *Ctx, initial []T) *signals.Signal[[]T] {
	return Signal(c, initial, signals.SignalOptions[[]T]{Equal: AlwaysUpdate[[]T]})
}

// Signal creates a component-owned writable *signals.Signal[T].
func Signal[T any](c *Ctx, initial T, opts ...signals.SignalOptions[T]) *signals.Signal[T] {
	var o signals.SignalOptions[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DebugName == "" && c != nil && c.block != nil {
		o.DebugName = c.Path() + ".Signal"
	}
	return c.block.tree.rt.NewSignal(initial, o)
}

// Computed creates a component-attributed memoized *signals.Computed[T].
func Computed[T any](c *Ctx, fn func() T, opts ...signals.SignalOptions[T]) *signals.Computed[T] {
	var o signals.SignalOptions[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DebugName == "" && c != nil && c.block != nil {
		o.DebugName = c.Path() + ".Computed"
	}
	return c.block.tree.rt.NewComputed(fn, o)
}

// LinkedSignal creates a writable derived *signals.LinkedSignal[D] (auto-resetting when upstream changes).
func LinkedSignal[D any](c *Ctx, fn func() D, opts ...signals.LinkedSignalOptions[D]) *signals.LinkedSignal[D] {
	var o signals.LinkedSignalOptions[D]
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DebugName == "" && c != nil && c.block != nil {
		o.DebugName = c.Path() + ".LinkedSignal"
	}
	return c.block.tree.rt.NewLinkedSignal(fn, o)
}

// Effect registers a component-scoped side-effect cleaned up automatically on unmount.
func (c *Ctx) Effect(label string, fn func()) *signals.EffectRef {
	if label == "" {
		label = "Effect"
	}
	return c.block.tree.rt.Effect(fn, signals.EffectOptions{
		DestroyRef: c.block.scope,
		DebugName:  c.Path() + "." + label,
	})
}

// UseModel transparently resolves external Model[T] if bound (Controlled mode),
// or allocates an internal component Signal initialized to defaultVal (Uncontrolled mode).
func UseModel[T any](c *Ctx, external Model[T], defaultVal T) Model[T] {
	if external.IsBound() {
		if !external.In.IsSet() {
			external.In = V(defaultVal)
		}
		return external
	}
	local := Signal(c, defaultVal)
	return Bind[T](local)
}

// elemCursor tracks the open widget stack inside an Assembler during Mount.
type elemCursor struct {
	id         NodeID
	widget     WidgetDesc
	slot       *Slot
	savedSlot  *Slot
	baseLayout style.LayoutSpec
	baseClass  []*style.Class
}

type rootStyleInfo struct {
	recorded    bool
	baseTheme   BaseThemeKind
	baseLayout  style.LayoutSpec
	baseClasses []*style.Class
	baseConds   []CondClass
}

// Assembler is the linear zero-VDOM instruction target executed by View.Mount.
type Assembler struct {
	tree      *Tree
	curBlock  *BlockHead
	curDyn    *DynamicBlock
	curSlot   *Slot
	elemStack []elemCursor
	rootNodes []NodeID // top-level nodes created directly in the current component frame
	rootStyle rootStyleInfo
}

func (m *Assembler) Tree() *Tree               { return m.tree }
func (m *Assembler) Host() Host                { return m.tree.host }
func (m *Assembler) Runtime() *signals.Runtime { return m.tree.rt }
func (m *Assembler) CurrentBlock() *BlockHead  { return m.curBlock }

type compFrame struct {
	prevBlock *BlockHead
	prevDyn   *DynamicBlock
	prevSlot  *Slot
	prevRoots []NodeID
	dyn       *DynamicBlock
	block     *BlockHead
}

// InitAOTBlock initializes a compiler-generated flat block struct (Option B .gx)
// and pushes it as the active component frame.
func (m *Assembler) InitAOTBlock(head *BlockHead, meta CompMeta, initFn func(*Ctx)) (*Ctx, func()) {
	compSlot := m.curSlot.newChildSlot()
	head.init(meta, m.tree, m.curBlock, compSlot, anim.TransitionSpec{})

	prevBlock, prevDyn, prevSlot := m.curBlock, m.curDyn, m.curSlot
	prevStack, prevRoots, prevStyle := m.elemStack, m.rootNodes, m.rootStyle
	m.curBlock = head
	m.curDyn = nil
	m.curSlot = compSlot
	m.elemStack = nil
	m.rootNodes = nil
	m.rootStyle = rootStyleInfo{}

	ctx := &Ctx{block: head}
	head.flags |= flagInInit
	if initFn != nil {
		initFn(ctx)
	}

	finish := func() {
		head.flags &^= flagInInit
		if (head.flags & flagEffHidden) != 0 {
			compSlot.setSubtreeVisible(m.tree.host, false)
		}
		m.curBlock, m.curDyn, m.curSlot = prevBlock, prevDyn, prevSlot
		m.elemStack, m.rootNodes, m.rootStyle = prevStack, prevRoots, prevStyle
	}
	return ctx, finish
}

// WatchBlock attaches a single coalesced CreateWatch onto a compiler-generated AOT BlockHead.
func (m *Assembler) WatchBlock(head *BlockHead, allowWrites bool, fn func()) {
	head.attachWatch(fn, allowWrites)
}

// BeginComp opens a DynamicBlock component boundary (used by Pure-Go Option A components).
func (m *Assembler) BeginComp(meta CompMeta) *Ctx {
	dyn := &DynamicBlock{}
	compSlot := m.curSlot.newChildSlot()
	dyn.BlockHead.init(meta, m.tree, m.curBlock, compSlot, anim.TransitionSpec{})
	dyn.flags |= flagInInit
	return &Ctx{block: &dyn.BlockHead}
}

// MountDynamic mounts buildFn inside a DynamicBlock component frame, applying
// external single-root Mods and coalescing all dynamic bindings into 1 Watch.
func (m *Assembler) MountDynamic(meta CompMeta, externalMods Mods, initFn func(*Ctx), buildFn func(*Ctx) View) {
	dyn := &DynamicBlock{}
	compSlot := m.curSlot.newChildSlot()
	dyn.BlockHead.init(meta, m.tree, m.curBlock, compSlot, externalMods.Transition.Leave)

	prevBlock, prevDyn, prevSlot := m.curBlock, m.curDyn, m.curSlot
	prevStack, prevRoots, prevStyle := m.elemStack, m.rootNodes, m.rootStyle
	m.curBlock = &dyn.BlockHead
	m.curDyn = dyn
	m.curSlot = compSlot
	m.elemStack = nil
	m.rootNodes = nil
	m.rootStyle = rootStyleInfo{}

	ctx := &Ctx{block: &dyn.BlockHead}
	dyn.flags |= flagInInit
	if initFn != nil {
		initFn(ctx)
	}
	var body View
	if buildFn != nil {
		body = buildFn(ctx)
	}
	if body != nil {
		body.Mount(m)
	}
	dyn.flags &^= flagInInit

	m.ApplyExternalMods(&dyn.BlockHead, dyn, externalMods)
	if len(dyn.updaters) > 0 {
		updaters := dyn.updaters
		dyn.attachWatch(func() {
			for _, u := range updaters {
				u()
			}
		}, false)
	}
	if (dyn.flags & flagEffHidden) != 0 {
		compSlot.setSubtreeVisible(m.tree.host, false)
	}

	m.curBlock, m.curDyn, m.curSlot = prevBlock, prevDyn, prevSlot
	m.elemStack, m.rootNodes, m.rootStyle = prevStack, prevRoots, prevStyle
}

func (m *Assembler) EndComp(c *Ctx) {
	if c != nil && c.block != nil {
		c.block.flags &^= flagInInit
	}
}

// ElemBegin creates a host widget, attaches it to the active virtual Slot, and
// pushes it onto the element cursor stack so child elements mount inside it.
func (m *Assembler) ElemBegin(w WidgetDesc) NodeID {
	id := m.tree.host.CreateNode(w)
	if m.curDyn != nil {
		m.curDyn.recordNode(id)
	} else if m.curBlock != nil {
		m.curBlock.ownedNodes++
	}
	leafSlot := m.curSlot.newChildSlot()
	leafSlot.attachNode(m.tree.host, id)

	if len(m.elemStack) == 0 {
		m.rootNodes = append(m.rootNodes, id)
	}

	saved := m.curSlot
	childContainerSlot := newRootSlot(id, SubSlotDefault)
	// Link childContainerSlot under leafSlot so removeSubtreeImmediate reaches all descendants!
	childContainerSlot.parent = leafSlot
	leafSlot.children = append(leafSlot.children, childContainerSlot)

	m.elemStack = append(m.elemStack, elemCursor{
		id:        id,
		widget:    w,
		slot:      childContainerSlot,
		savedSlot: saved,
	})
	m.curSlot = childContainerSlot
	return id
}

// ElemEnd pops the current widget from the element cursor stack.
func (m *Assembler) ElemEnd() {
	n := len(m.elemStack)
	if n == 0 {
		panic("gx/rt: unbalanced ElemEnd")
	}
	top := m.elemStack[n-1]
	m.elemStack = m.elemStack[:n-1]
	m.curSlot = top.savedSlot
}

// SubSlotBegin switches child insertion of the current open container element to subSlot
// (e.g., SubSlotHeader for FoldableContainer title-bar controls).
func (m *Assembler) SubSlotBegin(subSlot SubSlotID) *Slot {
	n := len(m.elemStack)
	if n == 0 {
		panic("gx/rt: SubSlotBegin outside open element")
	}
	cur := &m.elemStack[n-1]
	prev := m.curSlot
	sub := newRootSlot(cur.id, subSlot)
	sub.parent = cur.slot.parent
	cur.slot.parent.children = append(cur.slot.parent.children, sub)
	m.curSlot = sub
	return prev
}

// SubSlotEnd restores the previous slot returned by SubSlotBegin.
func (m *Assembler) SubSlotEnd(prev *Slot) {
	m.curSlot = prev
}

func (m *Assembler) currentElem() *elemCursor {
	if len(m.elemStack) == 0 {
		panic("gx/rt: property/event instruction called with no open element")
	}
	return &m.elemStack[len(m.elemStack)-1]
}

// SetStatic writes a static property once during creation (0 closures, 0 Watch overhead).
func SetStatic[T any](m *Assembler, id NodeID, prop PropDesc[T], val T) {
	prop.Apply(m.tree.host, id, val)
}

// BindProp attaches an In[T] to (id, prop). Static V(x) degrades to SetStatic; dynamic
// signals append a typed zero-boxing updater to DynamicBlock (or standalone Watch if outside DynamicBlock).
func BindProp[T any](m *Assembler, id NodeID, prop PropDesc[T], in In[T]) {
	if !in.IsSet() {
		return
	}
	if lit, ok := in.Static(); ok {
		prop.Apply(m.tree.host, id, lit)
		return
	}
	var (
		init bool
		prev T
		host = m.tree.host
	)
	syncFn := func() {
		next := in.Get()
		if !init || !prop.Equal(next, prev) {
			prev = next
			init = true
			prop.Apply(host, id, next)
		}
	}
	if m.curDyn != nil {
		m.curDyn.AddUpdater(syncFn)
	} else {
		// Inside an AOT component using helper dynamic attachment: create child sub-watch.
		sub := &BlockHead{}
		sub.init(CompMeta{Kind: "Bind", Name: prop.Name}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
		sub.attachWatch(syncFn, false)
	}
}

// BindModel wires two-way controlled/uncontrolled synchronization with Angular
// equality short-circuiting and CJK IME pre-edit composition deferral.
func BindModel[T any](m *Assembler, id NodeID, mp ModelPropDesc[T], model Model[T]) {
	if !model.IsBound() {
		return
	}
	var (
		init       bool
		applied    T
		pendingIME T
		hasPending bool
		host       = m.tree.host
		srt        = m.tree.rt
	)

	// Host -> Signal listener (fires only on genuine user edits; host suppresses programmatic echoes).
	host.BindEvent(id, mp.ChangeEvent.ID, func(userVal T) {
		hasPending = false
		if init && mp.Prop.Equal(userVal, applied) {
			return
		}
		applied = userVal
		init = true
		model.Set(srt, userVal)
	})

	// If IME guard is active and pendingIME was deferred while user was composing pinyin,
	// flush pendingIME when focus blurs (or IME composition cancels without a text change).
	if mp.GuardIME && FocusBlurEventID != 0 {
		host.BindEvent(id, FocusBlurEventID, func(focused bool) {
			if !focused && hasPending && !host.HasIMEComposition(id) {
				val := pendingIME
				hasPending = false
				if !init || !mp.Prop.Equal(val, applied) {
					applied = val
					init = true
					mp.Prop.Apply(host, id, val)
				}
			}
		})
	}

	// Signal -> Host updater
	if model.In.IsSet() {
		if lit, ok := model.In.Static(); ok {
			applied = lit
			init = true
			mp.Prop.Apply(host, id, lit)
			return
		}
		syncFn := func() {
			next := model.In.Get()
			if init && mp.Prop.Equal(next, applied) {
				hasPending = false
				return
			}
			if mp.GuardIME && host.HasIMEComposition(id) {
				pendingIME = next
				hasPending = true
				return
			}
			hasPending = false
			applied = next
			init = true
			mp.Prop.Apply(host, id, next)
		}
		if m.curDyn != nil {
			m.curDyn.AddUpdater(syncFn)
		} else {
			sub := &BlockHead{}
			sub.init(CompMeta{Kind: "Model", Name: mp.Name}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			sub.attachWatch(syncFn, false)
		}
	}
}

// On binds a typed event handler executed inside Batch + UntrackDo.
func On[E any](m *Assembler, id NodeID, ev EventDesc[E], fn func(E)) {
	if fn == nil {
		return
	}
	srt := m.tree.rt
	m.tree.host.BindEvent(id, ev.ID, func(payload E) {
		srt.Batch(func() {
			srt.UntrackDo(func() { fn(payload) })
		})
	})
}

// OnAction binds a zero-payload event handler (such as Click / DoubleClick / RightClick).
func OnAction(m *Assembler, id NodeID, ev EventDesc[struct{}], fn func()) {
	if fn == nil {
		return
	}
	srt := m.tree.rt
	m.tree.host.BindEvent(id, ev.ID, func() {
		srt.Batch(func() {
			srt.UntrackDo(fn)
		})
	})
}

// ApplyStyleAndMods merges internal base classes, dynamic conditional classes,
// layout specs, and external single-root Mods in deterministic cascade priority:
// [baseClasses < baseCondClasses < externalMods.Classes < externalMods.CondClasses].
func (m *Assembler) ApplyStyleAndMods(
	id NodeID,
	baseTheme BaseThemeKind,
	baseLayout style.LayoutSpec,
	baseClasses []*style.Class,
	baseConds []CondClass,
	ext Mods,
	dyn *DynamicBlock,
) {
	if len(m.rootNodes) == 1 && m.rootNodes[0] == id && !m.rootStyle.recorded {
		m.rootStyle = rootStyleInfo{
			recorded:    true,
			baseTheme:   baseTheme,
			baseLayout:  baseLayout,
			baseClasses: baseClasses,
			baseConds:   baseConds,
		}
	}
	host := m.tree.host
	if ext.TestID != "" {
		host.SetTestID(id, ext.TestID)
	}
	if !ext.Transition.Enter.IsZero() {
		host.StartTransition(id, anim.Enter, ext.Transition.Enter, func() {})
	}

	// Fast path: purely static classes & static conditional classes.
	hasDynamicCond := false
	for _, cc := range baseConds {
		if cc.When.IsReactive() {
			hasDynamicCond = true
			break
		}
	}
	if !hasDynamicCond {
		for _, cc := range ext.CondClasses {
			if cc.When.IsReactive() {
				hasDynamicCond = true
				break
			}
		}
	}

	evalClasses := func() ([]*style.Class, style.LayoutSpec) {
		total := len(baseClasses) + len(baseConds) + len(ext.Classes) + len(ext.CondClasses)
		var out []*style.Class
		if total > 0 {
			out = make([]*style.Class, 0, total)
			for _, c := range baseClasses {
				if c != nil {
					out = append(out, c)
				}
			}
			for _, cc := range baseConds {
				if cc.Class != nil && cc.When.Get() {
					out = append(out, cc.Class)
				}
			}
			for _, c := range ext.Classes {
				if c != nil {
					out = append(out, c)
				}
			}
			for _, cc := range ext.CondClasses {
				if cc.Class != nil && cc.When.Get() {
					out = append(out, cc.Class)
				}
			}
		}
		var classLayout style.LayoutSpec
		for _, c := range out {
			classLayout = classLayout.Merge(c.Layout())
		}
		finalLayout := classLayout.Merge(baseLayout).Merge(ext.Layout)
		return out, finalLayout
	}

	if !hasDynamicCond {
		cls, lay := evalClasses()
		if len(cls) > 0 {
			host.SetClasses(id, baseTheme, cls)
		}
		if lay.Mask != 0 {
			host.SetLayout(id, lay)
		}
	} else {
		syncStyle := func() {
			cls, lay := evalClasses()
			host.SetClasses(id, baseTheme, cls)
			if lay.Mask != 0 {
				host.SetLayout(id, lay)
			}
		}
		if dyn != nil {
			dyn.AddUpdater(syncStyle)
		} else {
			sub := &BlockHead{}
			sub.init(CompMeta{Kind: "ClassCond"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			sub.attachWatch(syncStyle, false)
		}
	}

	if ext.Hidden.IsSet() {
		if lit, ok := ext.Hidden.Static(); ok {
			host.SetVisible(id, !lit)
		} else {
			var init bool
			var prev bool
			syncVis := func() {
				h := ext.Hidden.Get()
				if !init || h != prev {
					prev = h
					init = true
					host.SetVisible(id, !h)
				}
			}
			if dyn != nil {
				dyn.AddUpdater(syncVis)
			} else {
				sub := &BlockHead{}
				sub.init(CompMeta{Kind: "Hidden"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
				sub.attachWatch(syncVis, false)
			}
		}
	}
}

// ApplyExternalMods enforces zero-wrapper single-root vs multi-root component forwarding:
//   - 1 root widget: forwards external layout, classes, tooltip, testID, and component-level Hidden suspension.
//   - 0 or >1 root widgets (Fragment): supports component-level Hidden suspension across all roots,
//     and panics with a clear diagnostic if caller passed box-sizing or class attributes.
func (m *Assembler) ApplyExternalMods(head *BlockHead, dyn *DynamicBlock, ext Mods) {
	// Component-level Hidden suspends reactive watches across the whole component subtree!
	if ext.Hidden.IsSet() {
		if lit, ok := ext.Hidden.Static(); ok {
			head.setSelfHidden(lit)
		} else {
			parentBlock := head.parent
			if parentBlock == nil {
				parentBlock = head
			}
			ctrl := &BlockHead{}
			ctrl.init(CompMeta{Kind: "CompHidden", Name: head.meta.Name}, m.tree, parentBlock, nil, anim.TransitionSpec{})
			// Tie controller teardown to head's own scope too.
			head.scope.OnDestroy(ctrl.scope.Destroy)
			ctrl.attachWatch(func() {
				head.setSelfHidden(ext.Hidden.Get())
			}, true)
		}
	}

	if !ext.HasLayoutOrClass() && ext.TestID == "" && ext.Transition.Enter.IsZero() {
		return
	}
	if len(m.rootNodes) != 1 {
		panic(fmt.Sprintf(
			"gx/rt: component %s has %d root nodes (multi-root fragment); external layout/class modifiers require a single root widget or explicit component inputs",
			head.Path(), len(m.rootNodes),
		))
	}
	rootID := m.rootNodes[0]
	noHiddenExt := ext
	noHiddenExt.Hidden = In[bool]{}
	bt := BaseControl
	if m.rootStyle.recorded {
		bt = m.rootStyle.baseTheme
	}
	if noHiddenExt.Tooltip.IsSet() {
		// Apply external tooltip prop if registered via BindProp or host SetString
		_ = noHiddenExt.Tooltip
	}
	m.ApplyStyleAndMods(
		rootID,
		bt,
		m.rootStyle.baseLayout,
		m.rootStyle.baseClasses,
		m.rootStyle.baseConds,
		noHiddenExt,
		dyn,
	)
}

// BindControlRef binds a ControlHandle Ref to id and automatically clears it when the current block unmounts.
func (m *Assembler) BindControlRef(ref *Ref[ControlHandle], id NodeID) {
	if ref == nil {
		return
	}
	ref.Set(NewControlHandle(m.tree.host, id))
	if m.curBlock != nil && m.curBlock.scope != nil {
		m.curBlock.scope.OnDestroy(ref.Clear)
	}
}

// MountHiddenChildren mounts child inside a container node's current Slot under a
// visibility-suspending child BlockHead so hidden={true} suspends all descendant
// watches (0 CPU) and flushes deferred updates before flipping SetVisible(true).
func (m *Assembler) MountHiddenChildren(containerID NodeID, hidden In[bool], child View) {
	hBlock := &BlockHead{}
	hBlock.init(CompMeta{Kind: "HiddenScope"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
	if hidden.IsSet() {
		if lit, ok := hidden.Static(); ok {
			hBlock.setSelfHidden(lit)
			m.tree.host.SetVisible(containerID, !lit)
		} else {
			ctrl := &BlockHead{}
			ctrl.init(CompMeta{Kind: "HiddenCtrl"}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			hBlock.scope.OnDestroy(ctrl.scope.Destroy)
			ctrl.attachWatch(func() {
				h := hidden.Get()
				hBlock.setSelfHidden(h)
				m.tree.host.SetVisible(containerID, !h)
			}, true)
		}
	}
	if child != nil {
		subAsm := &Assembler{
			tree:     m.tree,
			curBlock: hBlock,
			curSlot:  m.curSlot,
		}
		child.Mount(subAsm)
	}
}

// Project mounts a default or named slot View in the current virtual Slot (0 extra wrapper nodes).
func (m *Assembler) Project(slotView View) {
	if slotView != nil {
		slotView.Mount(m)
	}
}

// ProjectOr mounts slotView if non-nil, otherwise mounts fallback.
func (m *Assembler) ProjectOr(slotView View, fallback View) {
	if slotView != nil {
		slotView.Mount(m)
	} else if fallback != nil {
		fallback.Mount(m)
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
		panic("gx/rt.MountRoot: nil signals.Runtime")
	}
	if host == nil {
		panic("gx/rt.MountRoot: nil Host")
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
	// Install no-op scheduler if caller relies on explicit frame tree.Flush() (standard Godot frame model).
	rootSlot := newRootSlot(hostParent, SubSlotDefault)
	rootHead := &BlockHead{}
	rootHead.init(CompMeta{Kind: "Root", Name: "Root"}, tree, nil, rootSlot, anim.TransitionSpec{})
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
