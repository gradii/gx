//go:build !race && !sigdebug

package runtime

import "fmt"

// Production DI implementation (ngDevMode = false):
// Zero context-flag assertions, zero Path() string allocations on hot lookups,
// and zero diStack trace-slice overhead on factory resolution.

func assertValidFactory(_ string, _ bool)      {}
func assertValidParentInjector(_ Injector)     {}

// Injector captures a DI lookup handle bound to c's component frame.
func (c *Ctx) Injector() Injector {
	return Injector{block: c.block}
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
		registerProviderDestroyer(ownerBlock, v)
		return v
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
	for cur := start; cur != nil; cur = nextDIParent(cur) {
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
	rootBlock := resolveRootDIBlock(origin)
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

// TryInjectSkipSelf resolves t strictly from ancestor DI frames above c.
func (t *Token[T]) TryInjectSkipSelf(c *Ctx) (T, bool) {
	parent := nextDIParent(c.block)
	if parent == nil {
		var zero T
		return zero, false
	}
	return t.lookupFrom(parent, false)
}

// TryInjectSelf checks only c's own component frame without walking ancestors.
func (t *Token[T]) TryInjectSelf(c *Ctx) (T, bool) {
	return t.lookupFrom(c.block, true)
}

// Resolve resolves t against a captured or derived Injector handle.
func (t *Token[T]) Resolve(inj Injector) T {
	if !inj.IsValid() {
		panic(fmt.Sprintf("gx/runtime: Token(%q).Resolve called on invalid or destroyed Injector", t.name))
	}
	if val, ok := t.resolveWithFallback(inj.block); ok {
		return val
	}
	panic(fmt.Sprintf("gx/runtime: missing required DI provider for token %q via Injector at %s", t.name, inj.block.Path()))
}

// TryResolve resolves t against a captured or derived Injector handle without panicking when absent.
func (t *Token[T]) TryResolve(inj Injector) (T, bool) {
	if !inj.IsValid() {
		var zero T
		return zero, false
	}
	return t.resolveWithFallback(inj.block)
}
