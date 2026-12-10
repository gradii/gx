//go:build race || sigdebug

package runtime

import (
	"fmt"
	"strings"

	"github.com/gradii/gx/anim"
)

// Full-defense debug/race replacement for di.go (ngDevMode = true):
// - Enforces strict component Init/setup constructor window (flagCanProvide / flagCanInject);
// - Opens temporary flagCanInject (and forbids reverse Provide) on ownerBlock during lazy service factories;
// - Records full A -> B -> A circular factory dependency chains + requesting component hierarchy paths.

type Destroyer interface {
	Destroy()
}

type Injector struct {
	block *BlockHead
}

func (inj Injector) IsValid() bool {
	return inj.block != nil && (inj.block.flags&flagDestroyed) == 0
}

func (c *Ctx) Injector() Injector {
	assertInjectContext(c, "Ctx.Injector", "")
	return Injector{block: c.block}
}

type Token[T any] struct {
	name       string
	hasDefault bool
	defaultFn  func() T
}

func NewToken[T any](debugName string) *Token[T] {
	return &Token[T]{name: debugName}
}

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

func (e *providerEntry) resolve(ownerCtx *Ctx, reqPath, tokenName string) any {
	switch e.state {
	case provReady:
		return e.val
	case provInstantiating:
		chain := tokenName + " -> " + tokenName
		path := reqPath
		if ownerCtx != nil && ownerCtx.block != nil && ownerCtx.block.tree != nil {
			tr := ownerCtx.block.tree
			if len(tr.diOriginPath) > len(path) {
				path = tr.diOriginPath
			}
			for i, name := range tr.diStack {
				if name == tokenName {
					parts := make([]string, 0, len(tr.diStack)-i+1)
					parts = append(parts, tr.diStack[i:]...)
					parts = append(parts, tokenName)
					chain = strings.Join(parts, " -> ")
					break
				}
			}
		}
		panic(fmt.Sprintf("gx/runtime: circular DI factory dependency %s while resolving token %q at %s", chain, tokenName, path))
	default:
		var (
			tr         *Tree
			ownerBlock *BlockHead
			prevFlags  blockFlags
		)
		if ownerCtx != nil && ownerCtx.block != nil {
			ownerBlock = ownerCtx.block
			tr = ownerBlock.tree
			prevFlags = ownerBlock.flags & (flagCanInject | flagCanProvide)
			ownerBlock.flags = (ownerBlock.flags | flagCanInject) &^ flagCanProvide
		}
		if tr != nil {
			if len(tr.diStack) == 0 {
				tr.diOriginPath = reqPath
			}
			tr.diStack = append(tr.diStack, tokenName)
		}
		e.state = provInstantiating
		defer func() {
			if ownerBlock != nil {
				ownerBlock.flags = (ownerBlock.flags &^ (flagCanInject | flagCanProvide)) | prevFlags
			}
			if tr != nil && len(tr.diStack) > 0 {
				tr.diStack = tr.diStack[:len(tr.diStack)-1]
				if len(tr.diStack) == 0 {
					tr.diOriginPath = ""
				}
			}
			if e.state == provInstantiating {
				e.state = provUninitialized
			}
		}()
		v := e.factory(ownerCtx)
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

type Binding struct {
	key     any
	val     any
	factory func(c *Ctx) any
}

func (t *Token[T]) Bind(val T) Binding {
	return Binding{key: t, val: val}
}

func (t *Token[T]) BindFactory(factory func(c *Ctx) T) Binding {
	if factory == nil {
		panic(fmt.Sprintf("gx/runtime: Token(%q).BindFactory called with nil factory", t.name))
	}
	return Binding{
		key: t,
		factory: func(c *Ctx) any {
			return factory(c)
		},
	}
}

type Env struct {
	bindings []Binding
}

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

func assertProvideContext(c *Ctx, op, tokenName string) {
	if c == nil || c.block == nil {
		panic(fmt.Sprintf("gx/runtime: Token(%q).%s called with nil Ctx", tokenName, op))
	}
	if !c.block.canProvide() {
		if c.block.canInject() {
			panic(fmt.Sprintf("gx/runtime: Token(%q).%s cannot be called inside a lazy DI service factory at %s (register providers during component Init)", tokenName, op, c.Path()))
		}
		panic(fmt.Sprintf("gx/runtime: Token(%q).%s called outside component Init/Build context at %s", tokenName, op, c.Path()))
	}
}

func assertInjectContext(c *Ctx, op, tokenName string) {
	if c == nil || c.block == nil {
		panic(fmt.Sprintf("gx/runtime: %s(%q) called with nil Ctx", op, tokenName))
	}
	if !c.block.canInject() {
		panic(fmt.Sprintf("gx/runtime: Token(%q).%s called outside component Init/Build context at %s (store injected dependencies on component state fields during Init)", tokenName, op, c.Path()))
	}
}

func (t *Token[T]) Provide(c *Ctx, val T) {
	assertProvideContext(c, "Provide", t.name)
	c.block.ensureProviders().setVal(t, val)
}

func (t *Token[T]) ProvideFactory(c *Ctx, factory func(c *Ctx) T) {
	if factory == nil {
		panic(fmt.Sprintf("gx/runtime: Token(%q).ProvideFactory called with nil factory", t.name))
	}
	assertProvideContext(c, "ProvideFactory", t.name)
	c.block.ensureProviders().setFactory(t, func(ownerCtx *Ctx) any {
		return factory(ownerCtx)
	})
}

func (t *Token[T]) lookupFrom(start *BlockHead, reqPath string, selfOnly bool) (T, bool) {
	var zero T
	for cur := start; cur != nil; cur = cur.parent {
		if cur.providers != nil {
			if entry, ok := cur.providers.entries[t]; ok {
				raw := entry.resolve(&Ctx{block: cur}, reqPath, t.name)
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

func (t *Token[T]) resolveRootDefault(origin *BlockHead, reqPath string) T {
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
	raw := entry.resolve(&Ctx{block: rootBlock}, reqPath, t.name)
	typed, _ := raw.(T)
	return typed
}

func (t *Token[T]) resolveWithFallback(origin *BlockHead, reqPath string) (T, bool) {
	if val, ok := t.lookupFrom(origin, reqPath, false); ok {
		return val, true
	}
	if t.hasDefault {
		return t.resolveRootDefault(origin, reqPath), true
	}
	var zero T
	return zero, false
}

func (t *Token[T]) Inject(c *Ctx) T {
	assertInjectContext(c, "Inject", t.name)
	reqPath := c.Path()
	if val, ok := t.resolveWithFallback(c.block, reqPath); ok {
		return val
	}
	panic(fmt.Sprintf("gx/runtime: missing required DI provider for token %q at component %s", t.name, reqPath))
}

func (t *Token[T]) TryInject(c *Ctx) (T, bool) {
	assertInjectContext(c, "TryInject", t.name)
	return t.resolveWithFallback(c.block, c.Path())
}

func (t *Token[T]) InjectOr(c *Ctx, fallback T) T {
	assertInjectContext(c, "InjectOr", t.name)
	if val, ok := t.resolveWithFallback(c.block, c.Path()); ok {
		return val
	}
	return fallback
}

func (t *Token[T]) TryInjectSkipSelf(c *Ctx) (T, bool) {
	assertInjectContext(c, "TryInjectSkipSelf", t.name)
	if c.block.parent == nil {
		var zero T
		return zero, false
	}
	return t.lookupFrom(c.block.parent, c.Path(), false)
}

func (t *Token[T]) TryInjectSelf(c *Ctx) (T, bool) {
	assertInjectContext(c, "TryInjectSelf", t.name)
	return t.lookupFrom(c.block, c.Path(), true)
}

func (t *Token[T]) Resolve(inj Injector) T {
	if !inj.IsValid() {
		panic(fmt.Sprintf("gx/runtime: Token(%q).Resolve called on invalid or destroyed Injector", t.name))
	}
	reqPath := inj.block.Path()
	if val, ok := t.resolveWithFallback(inj.block, reqPath); ok {
		return val
	}
	panic(fmt.Sprintf("gx/runtime: missing required DI provider for token %q via Injector at %s", t.name, reqPath))
}

func (t *Token[T]) TryResolve(inj Injector) (T, bool) {
	if !inj.IsValid() {
		var zero T
		return zero, false
	}
	return t.resolveWithFallback(inj.block, inj.block.Path())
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

func ProvideScope(bindings []Binding, child View) View {
	return provideScopeView{bindings: bindings, child: child}
}
