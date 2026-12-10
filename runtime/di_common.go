package runtime

import "github.com/gradii/gx/anim"

// Destroyer is optionally implemented by services instantiated via Token.ProvideFactory,
// BindFactory, or NewTokenWithDefault so they automatically clean up on unmount or
// standalone Injector.Destroy().
type Destroyer interface {
	Destroy()
}

// Injector is an immutable 8-byte handle to a hierarchical DI lookup frame, captured
// during component Init/setup via c.Injector(), during assembly via m.Injector(),
// from Tree.Injector() / RootRef.Injector(), or derived via NewInjector(parent, bindings...).
type Injector struct {
	block *BlockHead
}

// IsValid reports whether inj points to a live, non-destroyed DI frame.
func (inj Injector) IsValid() bool {
	return inj.block != nil && (inj.block.flags&flagDestroyed) == 0
}

// NewInjector derives a standalone child Injector chained to parent (modeled on
// Angular Injector.create({ providers, parent }) / createEnvironmentInjector).
// Passing an empty Injector{} creates a root-less standalone Injector.
// Call Destroy() on the returned Injector to clean up any lazy Destroyer services
// instantiated within its own bindings.
func NewInjector(parent Injector, bindings ...Binding) Injector {
	assertValidParentInjector(parent)
	var tr *Tree
	if parent.block != nil {
		tr = parent.block.tree
	}
	head := &BlockHead{
		tview: &TViewInjector,
		tree:  tr,
		flags: flagStandaloneInjector,
	}
	frame := head.ensureProviders()
	frame.parentOverride = parent.block
	frame.hasOverride = true
	populateBindings(frame, bindings)
	return Injector{block: head}
}

// Destroy tears down a standalone Injector created via NewInjector, invoking
// Destroyer.Destroy() in LIFO reverse order on any lazy factory singletons
// instantiated in this frame and marking IsValid() false. Calling Destroy() on
// a component-owned Injector captured from Ctx.Injector() is a safe no-op.
func (inj Injector) Destroy() {
	b := inj.block
	if b == nil || (b.flags&flagStandaloneInjector) == 0 || (b.flags&flagDestroyed) != 0 {
		return
	}
	b.flags |= flagDestroyed
	if b.providers != nil {
		list := b.providers.destroyers
		b.providers.destroyers = nil
		for i := len(list) - 1; i >= 0; i-- {
			if list[i] != nil {
				list[i]()
			}
		}
	}
}

// Token[T] is a zero-reflection, strongly typed hierarchical DI key (modeled on
// Angular InjectionToken<T>). Pointer identity of *Token[T] is the lookup key.
type Token[T any] struct {
	name       string
	hasDefault bool
	defaultFn  func() T
}

// NewToken creates a required/optional DI token with the given debug name.
func NewToken[T any](debugName string) *Token[T] {
	return &Token[T]{name: debugName}
}

// NewTokenWithDefault creates a DI token whose defaultFn() is lazily instantiated
// once per Tree on the root frame when no explicit provider overrides it (modeled
// on Angular InjectionToken({ providedIn: 'root', factory })).
func NewTokenWithDefault[T any](debugName string, defaultFn func() T) *Token[T] {
	return &Token[T]{
		name:       debugName,
		hasDefault: defaultFn != nil,
		defaultFn:  defaultFn,
	}
}

func (t *Token[T]) Name() string { return t.name }

type providerState uint8

const (
	provUninitialized providerState = iota
	provInstantiating
	provReady
)

type providerEntry struct {
	state   providerState
	val     any
	factory func(c *Ctx) any
}

type diFrame struct {
	entries        map[any]*providerEntry
	parentOverride *BlockHead
	destroyers     []func()
	hasOverride    bool
}

func (f *diFrame) setVal(key any, val any) {
	if f.entries == nil {
		f.entries = make(map[any]*providerEntry, 2)
	}
	f.entries[key] = &providerEntry{state: provReady, val: val}
}

func (f *diFrame) setFactory(key any, fn func(c *Ctx) any) {
	if f.entries == nil {
		f.entries = make(map[any]*providerEntry, 2)
	}
	f.entries[key] = &providerEntry{state: provUninitialized, factory: fn}
}

func (b *BlockHead) setDIParent(diParent *BlockHead) {
	if diParent == b.parent {
		return
	}
	frame := b.ensureProviders()
	frame.parentOverride = diParent
	frame.hasOverride = true
}

func nextDIParent(cur *BlockHead) *BlockHead {
	if cur == nil {
		return nil
	}
	if cur.providers != nil && cur.providers.hasOverride {
		p := cur.providers.parentOverride
		if p == nil || (p.flags&flagDestroyed) != 0 {
			return nil
		}
		return p
	}
	return cur.parent
}

func resolveRootDIBlock(origin *BlockHead) *BlockHead {
	if origin == nil {
		return nil
	}
	if origin.tree != nil && origin.tree.root != nil {
		return origin.tree.root
	}
	cur := origin
	for {
		next := nextDIParent(cur)
		if next == nil {
			return cur
		}
		cur = next
		if cur.tree != nil && cur.tree.root != nil {
			return cur.tree.root
		}
	}
}

func registerProviderDestroyer(ownerBlock *BlockHead, v any) {
	d, ok := v.(Destroyer)
	if !ok || ownerBlock == nil {
		return
	}
	if ownerBlock.scope != nil {
		ownerBlock.scope.OnDestroy(d.Destroy)
		return
	}
	if ownerBlock.providers != nil {
		ownerBlock.providers.destroyers = append(ownerBlock.providers.destroyers, d.Destroy)
	}
}

// Binding captures a type-erased Token value or factory binding for NewEnv, NewInjector, or ProvideScope.
type Binding struct {
	key     any
	val     any
	factory func(c *Ctx) any
}

// Bind creates a static value Binding for NewEnv, NewInjector, or ProvideScope.
func (t *Token[T]) Bind(val T) Binding {
	return Binding{key: t, val: val}
}

// BindFactory creates a lazy singleton factory Binding for NewEnv, NewInjector, or ProvideScope.
func (t *Token[T]) BindFactory(factory func(c *Ctx) T) Binding {
	assertValidFactory(t.name, factory == nil)
	return Binding{
		key: t,
		factory: func(c *Ctx) any {
			return factory(c)
		},
	}
}

func populateBindings(frame *diFrame, bindings []Binding) {
	for _, b := range bindings {
		if b.key == nil {
			continue
		}
		if b.factory != nil {
			frame.setFactory(b.key, b.factory)
		} else {
			frame.setVal(b.key, b.val)
		}
	}
}

// Env holds root application-level or unit-test DI bindings passed to MountRoot.
type Env struct {
	bindings []Binding
}

// NewEnv constructs a root DI environment from bindings.
func NewEnv(bindings ...Binding) *Env {
	cp := make([]Binding, len(bindings))
	copy(cp, bindings)
	return &Env{bindings: cp}
}

func (e *Env) populate(frame *diFrame) {
	if e == nil {
		return
	}
	populateBindings(frame, e.bindings)
}

type provideScopeView struct {
	bindings []Binding
	child    View
}

func (p provideScopeView) Mount(m *Assembler) {
	if p.child == nil {
		return
	}
	head := &BlockHead{}
	slot := m.curSlot.newChildSlot()
	head.init(&TViewProvideScope, m.tree, m.curBlock, slot, anim.TransitionSpec{})
	populateBindings(head.ensureProviders(), p.bindings)
	prevBlock, prevSlot := m.curBlock, m.curSlot
	m.curBlock, m.curSlot = head, slot
	p.child.Mount(m)
	if (head.flags & flagEffHidden) != 0 {
		slot.setSubtreeVisible(m.tree.host, false)
	}
	m.curBlock, m.curSlot = prevBlock, prevSlot
}

// ProvideScope wraps child in an inline DI scope overriding bindings for its subtree.
func ProvideScope(bindings []Binding, child View) View {
	return provideScopeView{bindings: bindings, child: child}
}
