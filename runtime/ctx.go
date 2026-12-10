package runtime

import "github.com/gradii/signals"

// Ctx is passed into component Init(c *runtime.Ctx) and pure-Go Build(c *runtime.Ctx) methods.
type Ctx struct {
	block *BlockHead
}

func (c *Ctx) Runtime() *signals.Runtime  { return c.block.tree.rt }
func (c *Ctx) Host() Host                 { return c.block.tree.host }
func (c *Ctx) Scope() *signals.DestroyRef { return c.block.scope }
func (c *Ctx) Path() string               { return c.block.Path() }
func (c *Ctx) Block() *BlockHead          { return c.block }
func (c *Ctx) Origin() Origin             { return Origin{block: c.block} }
func (c *Ctx) PortalOrigin() Origin       { return Origin{block: c.block} }

// OnMount registers a one-shot callback invoked synchronously right after the
// component's template and static refs finish mounting (equivalent to Angular ngAfterViewInit).
func (c *Ctx) OnMount(fn func()) {
	if fn != nil {
		h := c.block.ensureHooks()
		h.onMount = append(h.onMount, fn)
	}
}

func (c *Ctx) OnShow(fn func()) {
	if fn != nil {
		h := c.block.ensureHooks()
		h.onShow = append(h.onShow, fn)
	}
}

func (c *Ctx) OnHide(fn func()) {
	if fn != nil {
		h := c.block.ensureHooks()
		h.onHide = append(h.onHide, fn)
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
	if o.DebugName == "" {
		o.DebugName = formatDebugSignalName(c, "Signal")
	}
	return c.block.tree.rt.NewSignal(initial, o)
}

// Computed creates a component-attributed memoized *signals.Computed[T].
func Computed[T any](c *Ctx, fn func() T, opts ...signals.SignalOptions[T]) *signals.Computed[T] {
	var o signals.SignalOptions[T]
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DebugName == "" {
		o.DebugName = formatDebugSignalName(c, "Computed")
	}
	return c.block.tree.rt.NewComputed(fn, o)
}

// LinkedSignal creates a writable derived *signals.LinkedSignal[D] (auto-resetting when upstream changes).
func LinkedSignal[D any](c *Ctx, fn func() D, opts ...signals.LinkedSignalOptions[D]) *signals.LinkedSignal[D] {
	var o signals.LinkedSignalOptions[D]
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.DebugName == "" {
		o.DebugName = formatDebugSignalName(c, "LinkedSignal")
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
		DebugName:  formatDebugSignalName(c, label),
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
