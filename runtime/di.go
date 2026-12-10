//go:build !race && !sigdebug

package runtime

import (
	"fmt"

	"github.com/gradii/gx/anim"
)

// Production DI implementation (ngDevMode = false):
// Zero context-flag assertions, zero Path() string allocations on hot lookups,
// and zero diStack trace-slice overhead on factory resolution.

// Destroyer is optionally implemented by services instantiated via Token.ProvideFactory,
// BindFactory, or NewTokenWithDefault so they automatically clean up on unmount.
type Destroyer interface {
	Destroy()
}

// Injector is an immutable handle to a component's hierarchical DI lookup frame,
// captured during Init/setup via c.Injector() (or during assembly via m.Injector()).
type Injector struct {
	block *BlockHead
}

func (inj Injector) IsValid() bool {
	return inj.block != nil && (inj.block.flags&flagDestroyed) == 0
}

// Injector captures a DI lookup handle bound to c's component frame.
func (c *Ctx) Injector() Injector {
	return Injector{block: c.block}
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

func (e *providerEntry) resolve(ownerBlock *BlockHead, tokenName string) any {
	switch e.state {
	case provReady:
		return e.val
	case provInstantiating:
		panic("gx/runtime: circular DI factory dependency on token " + tokenName)
	default:
		e.state = provInstantiating
		v := e.factory(&Ctx{block: ownerBlock})
		e.val = v
		e.state = provReady
		if d, ok := v.(Destroyer); ok && ownerBlock != nil && ownerBlock.scope != nil {
			ownerBlock.scope.OnDestroy(d.Destroy)
		}
		return v
	}
}

type diFrame struct {
	entries map[any]*providerEntry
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

// Binding captures a type-erased Token value or factory binding for NewEnv or ProvideScope.
type Binding struct {
	key     any
	val     any
	factory func(c *Ctx) any
}

// Bind creates a static value Binding for NewEnv or ProvideScope.
func (t *Token[T]) Bind(val T) Binding {
	return Binding{key: t, val: val}
}

// BindFactory creates a lazy singleton factory Binding for NewEnv or ProvideScope.
func (t *Token[T]) BindFactory(factory func(c *Ctx) T) Binding {
	return Binding{
		key: t,
		factory: func(c *Ctx) any {
			return factory(c)
		},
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
	for _, b := range e.bindings {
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

// Provide registers val on c's component boundary for all descendants (including across <Portal>).
func (t *Token[T]) Provide(c *Ctx, val T) {
	c.block.ensureProviders().setVal(t, val)
}

// ProvideFactory registers a lazy singleton factory on c's component boundary.
func (t *Token[T]) ProvideFactory(c *Ctx, factory func(c *Ctx) T) {
	c.block.ensureProviders().setFactory(t, func(ownerCtx *Ctx) any {
		return factory(ownerCtx)
	})
}

func (t *Token[T]) lookupFrom(start *BlockHead, selfOnly bool) (T, bool) {
	var zero T
	for cur := start; cur != nil; cur = cur.parent {
		if cur.providers != nil {
			if entry, ok := cur.providers.entries[t]; ok {
				typed, _ := entry.resolve(cur, t.name).(T)
				return typed, true
			}
		}
		if selfOnly {
			break
		}
	}
	return zero, false
}

func (t *Token[T]) resolveRootDefault(origin *BlockHead) T {
	rootBlock := origin
	if origin != nil && origin.tree != nil && origin.tree.root != nil {
		rootBlock = origin.tree.root
	} else {
		for rootBlock != nil && rootBlock.parent != nil {
			rootBlock = rootBlock.parent
		}
	}
	if rootBlock == nil {
		return t.defaultFn()
	}
	frame := rootBlock.ensureProviders()
	entry, ok := frame.entries[t]
	if !ok {
		frame.setFactory(t, func(_ *Ctx) any {
			return t.defaultFn()
		})
		entry = frame.entries[t]
	}
	typed, _ := entry.resolve(rootBlock, t.name).(T)
	return typed
}

func (t *Token[T]) resolveWithFallback(origin *BlockHead) (T, bool) {
	if val, ok := t.lookupFrom(origin, false); ok {
		return val, true
	}
	if t.hasDefault {
		return t.resolveRootDefault(origin), true
	}
	var zero T
	return zero, false
}

// Inject resolves t from the nearest providing component (or caches t's defaultFn singleton on Tree.root).
func (t *Token[T]) Inject(c *Ctx) T {
	if val, ok := t.resolveWithFallback(c.block); ok {
		return val
	}
	panic(fmt.Sprintf("gx/runtime: missing required DI provider for token %q at component %s", t.name, c.Path()))
}

// TryInject resolves t from the nearest providing component (or caches t's defaultFn singleton on Tree.root).
func (t *Token[T]) TryInject(c *Ctx) (T, bool) {
	return t.resolveWithFallback(c.block)
}

// InjectOr resolves t from the nearest providing component or returns fallback.
func (t *Token[T]) InjectOr(c *Ctx, fallback T) T {
	if val, ok := t.resolveWithFallback(c.block); ok {
		return val
	}
	return fallback
}

// TryInjectSkipSelf resolves t strictly from ancestor components above c.
func (t *Token[T]) TryInjectSkipSelf(c *Ctx) (T, bool) {
	if c.block.parent == nil {
		var zero T
		return zero, false
	}
	return t.lookupFrom(c.block.parent, false)
}

// TryInjectSelf checks only c's own component frame without walking ancestors.
func (t *Token[T]) TryInjectSelf(c *Ctx) (T, bool) {
	return t.lookupFrom(c.block, true)
}

// Resolve resolves t against a captured Injector handle.
func (t *Token[T]) Resolve(inj Injector) T {
	if !inj.IsValid() {
		panic(fmt.Sprintf("gx/runtime: Token(%q).Resolve called on invalid or destroyed Injector", t.name))
	}
	if val, ok := t.resolveWithFallback(inj.block); ok {
		return val
	}
	panic(fmt.Sprintf("gx/runtime: missing required DI provider for token %q via Injector at %s", t.name, inj.block.Path()))
}

// TryResolve resolves t against a captured Injector handle without panicking when absent.
func (t *Token[T]) TryResolve(inj Injector) (T, bool) {
	if !inj.IsValid() {
		var zero T
		return zero, false
	}
	return t.resolveWithFallback(inj.block)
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
	frame := head.ensureProviders()
	for _, b := range p.bindings {
		if b.key == nil {
			continue
		}
		if b.factory != nil {
			frame.setFactory(b.key, b.factory)
		} else {
			frame.setVal(b.key, b.val)
		}
	}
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
