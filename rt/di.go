package rt

import "fmt"

// Destroyer is optionally implemented by services instantiated via Token.ProvideFactory
// so they automatically clean up when the providing component unmounts.
type Destroyer interface {
	Destroy()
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

// NewTokenWithDefault creates a DI token that falls back to defaultFn() when no
// ancestor component or root Env provides an explicit binding.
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
	provInstantiating               // detects A -> B -> A circular factory dependencies
	provReady
)

type providerEntry struct {
	state   providerState
	val     any
	factory func(c *Ctx) any
}

func (e *providerEntry) resolve(c *Ctx, tokenName string) any {
	switch e.state {
	case provReady:
		return e.val
	case provInstantiating:
		panic(fmt.Sprintf("gx/rt: circular DI factory dependency detected while resolving token %q at %s", tokenName, c.Path()))
	default:
		e.state = provInstantiating
		v := e.factory(c)
		e.val = v
		e.state = provReady
		if d, ok := v.(Destroyer); ok && c != nil && c.block != nil && c.block.scope != nil {
			c.block.scope.OnDestroy(d.Destroy)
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

func assertInitContext(c *Ctx, op, tokenName string) {
	if c == nil || c.block == nil {
		panic(fmt.Sprintf("gx/rt: Token(%q).%s called with nil Ctx", tokenName, op))
	}
	if !c.block.canInject() {
		panic(fmt.Sprintf("gx/rt: Token(%q).%s called outside component Init/Build context at %s (store injected dependencies on component state fields during Init)", tokenName, op, c.Path()))
	}
}

// Provide registers val on c's component boundary for all descendants (including
// across <Portal> boundaries). Must be called during Init / Build.
func (t *Token[T]) Provide(c *Ctx, val T) {
	assertInitContext(c, "Provide", t.name)
	c.block.ensureProviders().setVal(t, val)
}

// ProvideFactory registers a lazy singleton factory on c's component boundary.
// Instantiated at most once upon first descendant Inject; if T implements Destroyer,
// Destroy() runs automatically when c's component unmounts.
func (t *Token[T]) ProvideFactory(c *Ctx, factory func(c *Ctx) T) {
	if factory == nil {
		panic(fmt.Sprintf("gx/rt: Token(%q).ProvideFactory called with nil factory", t.name))
	}
	assertInitContext(c, "ProvideFactory", t.name)
	c.block.ensureProviders().setFactory(t, func(ownerCtx *Ctx) any {
		return factory(ownerCtx)
	})
}

func (t *Token[T]) lookup(c *Ctx, start *BlockHead, selfOnly bool) (T, bool) {
	var zero T
	for cur := start; cur != nil; cur = cur.parent {
		if cur.providers != nil {
			if entry, ok := cur.providers.entries[t]; ok {
				ownerCtx := &Ctx{block: cur}
				raw := entry.resolve(ownerCtx, t.name)
				typed, _ := raw.(T)
				return typed, true
			}
		}
		if selfOnly {
			break
		}
	}
	return zero, false
}

// Inject resolves t from the nearest providing component (or t's defaultFn if
// created with NewTokenWithDefault), panicking with the exact component path if missing.
func (t *Token[T]) Inject(c *Ctx) T {
	assertInitContext(c, "Inject", t.name)
	if val, ok := t.lookup(c, c.block, false); ok {
		return val
	}
	if t.hasDefault {
		return t.defaultFn()
	}
	panic(fmt.Sprintf("gx/rt: missing required DI provider for token %q at component %s", t.name, c.Path()))
}

// TryInject resolves t from the nearest providing component (or t's defaultFn),
// returning (zero, false) without panicking when absent.
func (t *Token[T]) TryInject(c *Ctx) (T, bool) {
	assertInitContext(c, "TryInject", t.name)
	if val, ok := t.lookup(c, c.block, false); ok {
		return val, true
	}
	if t.hasDefault {
		return t.defaultFn(), true
	}
	var zero T
	return zero, false
}

// InjectOr resolves t from the nearest providing component or returns fallback.
func (t *Token[T]) InjectOr(c *Ctx, fallback T) T {
	assertInitContext(c, "InjectOr", t.name)
	if val, ok := t.lookup(c, c.block, false); ok {
		return val
	}
	if t.hasDefault {
		return t.defaultFn()
	}
	return fallback
}

// TryInjectSkipSelf resolves t strictly from ancestor components above c
// (essential for nested <TMenu> submenus and recursive <TTreeItem> nodes).
func (t *Token[T]) TryInjectSkipSelf(c *Ctx) (T, bool) {
	assertInitContext(c, "TryInjectSkipSelf", t.name)
	if c.block.parent == nil {
		var zero T
		return zero, false
	}
	return t.lookup(c, c.block.parent, false)
}

// TryInjectSelf checks only c's own component frame without walking ancestors.
func (t *Token[T]) TryInjectSelf(c *Ctx) (T, bool) {
	assertInitContext(c, "TryInjectSelf", t.name)
	return t.lookup(c, c.block, true)
}

type provideScopeView struct {
	bindings []Binding
	child    View
}

func (p provideScopeView) Mount(m *Assembler) {
	if p.child == nil {
		return
	}
	c := m.BeginComp(CompMeta{Kind: "Provide", Name: "Scope"})
	frame := c.block.ensureProviders()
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
	p.child.Mount(m)
	m.EndComp(c)
}

// ProvideScope wraps child in an inline DI scope overriding bindings for its subtree.
func ProvideScope(bindings []Binding, child View) View {
	return provideScopeView{bindings: bindings, child: child}
}
