package headless

import (
	"fmt"

	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
)

// OverlayPhase represents the lifecycle state of an OverlayRef (modeled on Spartan BrnOverlayPhase).
type OverlayPhase uint8

const (
	OverlayOpen OverlayPhase = iota
	OverlayClosing
	OverlayClosed
)

// OverlayRefToken provides the nearest enclosing *OverlayRef down the DI tree so any
// deep child component inside an imperative OpenOverlay, declarative <TDialog>, or
// declarative <TPopover> can close the overlay in a single call without prop-drilling.
var OverlayRefToken = runtime.NewToken[*OverlayRef]("gx.OverlayRef")

// OverlayDataToken provides optional data passed via OverlayConfig.Data down the DI tree
// (1:1 with Spartan BRN_OVERLAY_DATA).
var OverlayDataToken = runtime.NewToken[any]("gx.OverlayData")

// CloseOverlay closes the nearest enclosing overlay resolved from inj via OverlayRefToken.
func CloseOverlay(inj runtime.Injector) bool {
	if ref, ok := OverlayRefToken.TryResolve(inj); ok && ref != nil {
		ref.Close()
		return true
	}
	return false
}

// CloseOverlayWith closes the nearest enclosing overlay resolved from inj and delivers result to OnClosed.
func CloseOverlayWith(inj runtime.Injector, result any) bool {
	if ref, ok := OverlayRefToken.TryResolve(inj); ok && ref != nil {
		ref.CloseWith(result)
		return true
	}
	return false
}

// OverlayData resolves and type-asserts OverlayDataToken from c.
func OverlayData[T any](c *runtime.Ctx) (T, bool) {
	var zero T
	raw, ok := OverlayDataToken.TryInject(c)
	if !ok || raw == nil {
		return zero, false
	}
	v, ok := raw.(T)
	return v, ok
}

type hostFocusedIDQuery interface {
	FocusedID() runtime.NodeID
}

// OverlayRef controls an active or declarative overlay instance (modeled on Spartan BrnOverlayRef
// combined with refusable dismissal guards).
type OverlayRef struct {
	id           string
	data         any
	parent       *OverlayRef
	phase        OverlayPhase
	disableClose bool
	canClose     func(OverlayDismissReason) bool
	isOpenFn     func() bool
	doClose      func(result any, hasResult bool, reason OverlayDismissReason)
	setBounds    func(func() style.Rect)
	onClosing    []func(OverlayDismissReason)
	onClosed     []func(result any, hasResult bool)
	finalResult  any
	hasResult    bool
}

// NewDeclarativeOverlayRef creates an *OverlayRef bridged to a declarative signal/model-driven
// overlay (such as <TDialog> or <TPopover>) so deep child components can call
// OverlayRefToken.Inject(c).Close() identically across declarative and imperative overlays.
func NewDeclarativeOverlayRef(closeFn func(), isOpenFn func() bool) *OverlayRef {
	return &OverlayRef{
		phase:    OverlayOpen,
		isOpenFn: isOpenFn,
		doClose: func(res any, hasRes bool, reason OverlayDismissReason) {
			if closeFn != nil {
				closeFn()
			}
		},
	}
}

func (r *OverlayRef) ID() string          { return r.id }
func (r *OverlayRef) Data() any           { return r.data }
func (r *OverlayRef) Parent() *OverlayRef { return r.parent }

// SetParent links r to an enclosing parent *OverlayRef (e.g. a Popover declared inside a TDialog)
// so multi-overlay shortcut scoping recognizes nested declarative overlays.
func (r *OverlayRef) SetParent(parent *OverlayRef) {
	if r != nil && parent != r {
		r.parent = parent
	}
}
func (r *OverlayRef) Phase() OverlayPhase {
	if r == nil {
		return OverlayClosed
	}
	if r.isOpenFn != nil {
		if r.isOpenFn() {
			return OverlayOpen
		}
		return OverlayClosed
	}
	return r.phase
}

func (r *OverlayRef) IsOpen() bool {
	return r.Phase() == OverlayOpen
}

// SetBoundsFn overrides the hit-test rectangle used for click-outside detection
// (useful when a component renders its own full-screen backdrop wrapping an inner card).
func (r *OverlayRef) SetBoundsFn(fn func() style.Rect) {
	if r != nil && r.setBounds != nil && fn != nil {
		r.setBounds(fn)
	}
}

// SetPanelRef narrows click-outside hit-testing to ref's GlobalRect().
func (r *OverlayRef) SetPanelRef(ref *runtime.Ref[runtime.ControlHandle]) {
	if ref == nil {
		return
	}
	r.SetBoundsFn(func() style.Rect {
		if h, ok := ref.Get(); ok && h != nil {
			return h.GlobalRect()
		}
		return style.Rect{}
	})
}

// Close closes the overlay without a typed result payload.
func (r *OverlayRef) Close() {
	if r == nil || !r.IsOpen() {
		return
	}
	r.finish(nil, false, DismissProgrammatic)
}

// CloseWith closes the overlay and delivers result to all OnClosed listeners.
func (r *OverlayRef) CloseWith(result any) {
	if r == nil || !r.IsOpen() {
		return
	}
	r.finish(result, true, DismissProgrammatic)
}

// Dismiss requests dismissal for reason (e.g. Escape or outside pointer press).
// Respects DisableClose and CanClose refusable guards without tearing down content or focus.
func (r *OverlayRef) Dismiss(reason OverlayDismissReason) bool {
	if r == nil || !r.IsOpen() || r.disableClose {
		return false
	}
	if r.canClose != nil && !r.canClose(reason) {
		return false
	}
	r.finish(nil, false, reason)
	return true
}

// ForceClose closes the overlay unconditionally, bypassing DisableClose / CanClose.
func (r *OverlayRef) ForceClose() {
	if r == nil || r.Phase() == OverlayClosed {
		return
	}
	r.finish(nil, false, DismissOwnerDestroy)
}

// OnClosing registers fn to run right before the overlay transitions out of OverlayOpen.
func (r *OverlayRef) OnClosing(fn func(OverlayDismissReason)) {
	if r != nil && fn != nil && r.Phase() == OverlayOpen {
		r.onClosing = append(r.onClosing, fn)
	}
}

// OnClosedAny registers fn to run once the overlay closes (replaying immediately if already closed).
func (r *OverlayRef) OnClosedAny(fn func(result any, hasResult bool)) {
	if r == nil || fn == nil {
		return
	}
	if r.isOpenFn == nil && r.phase == OverlayClosed {
		fn(r.finalResult, r.hasResult)
		return
	}
	r.onClosed = append(r.onClosed, fn)
}

func (r *OverlayRef) finish(result any, hasResult bool, reason OverlayDismissReason) {
	if r.isOpenFn != nil {
		for _, fn := range r.onClosing {
			fn(reason)
		}
		if r.doClose != nil {
			r.doClose(result, hasResult, reason)
		}
		for _, fn := range r.onClosed {
			fn(result, hasResult)
		}
		return
	}
	if r.phase != OverlayOpen {
		return
	}
	r.phase = OverlayClosing
	closingCbs := r.onClosing
	r.onClosing = nil
	for _, fn := range closingCbs {
		fn(reason)
	}

	r.finalResult = result
	r.hasResult = hasResult
	r.phase = OverlayClosed
	if r.doClose != nil {
		closeFn := r.doClose
		r.doClose = nil
		closeFn(result, hasResult, reason)
	}
	closedCbs := r.onClosed
	r.onClosed = nil
	for _, fn := range closedCbs {
		fn(result, hasResult)
	}
}

// TypedOverlayRef wraps *OverlayRef with strongly-typed result R callbacks.
type TypedOverlayRef[R any] struct {
	raw *OverlayRef
}

func (r *TypedOverlayRef[R]) Ref() *OverlayRef                         { return r.raw }
func (r *TypedOverlayRef[R]) ID() string                               { return r.raw.ID() }
func (r *TypedOverlayRef[R]) Phase() OverlayPhase                      { return r.raw.Phase() }
func (r *TypedOverlayRef[R]) IsOpen() bool                             { return r.raw.IsOpen() }
func (r *TypedOverlayRef[R]) Close()                                   { r.raw.Close() }
func (r *TypedOverlayRef[R]) CloseWithResult(res R)                    { r.raw.CloseWith(res) }
func (r *TypedOverlayRef[R]) Dismiss(reason OverlayDismissReason) bool { return r.raw.Dismiss(reason) }
func (r *TypedOverlayRef[R]) ForceClose()                              { r.raw.ForceClose() }

// OnClosed registers a strongly-typed completion callback: ok is true when closed with a
// value of type R (via CloseWithResult or OverlayRef.CloseWith), and false on Escape/outside/Close().
func (r *TypedOverlayRef[R]) OnClosed(fn func(res R, ok bool)) {
	if r == nil || r.raw == nil || fn == nil {
		return
	}
	r.raw.OnClosedAny(func(rawRes any, hasRes bool) {
		var zero R
		if !hasRes {
			fn(zero, false)
			return
		}
		typed, ok := rawRes.(R)
		fn(typed, ok)
	})
}

// OverlayConfig configures imperative OpenOverlay attachments.
type OverlayConfig struct {
	ID             string
	Layer          string
	Kind           string
	Data           any
	Bindings       []runtime.Binding
	CloseOnEsc     bool
	CloseOnOutside bool
	TrapFocus      bool
	AutoFocus      bool
	DisableClose   bool
	CanClose       func(reason OverlayDismissReason) bool
	RestoreFocus   runtime.Focusable
	Trigger        runtime.ControlHandle
	Anchor         *AnchorConfig
	BoundsFn       func() style.Rect
}

// ModalOverlayConfig returns standard modal dialog settings (LIFO Escape, outside click,
// Tab focus ring trap, auto-focus first control, and automatic focus restoration).
func ModalOverlayConfig() OverlayConfig {
	return OverlayConfig{
		Layer:          "modal",
		Kind:           "modal",
		CloseOnEsc:     true,
		CloseOnOutside: true,
		TrapFocus:      true,
		AutoFocus:      true,
	}
}

// AlertOverlayConfig returns modal alert settings that require explicit button/Escape action
// (ignoring outside clicks, matching Spartan alert-dialog & MyGo AlertDialog).
func AlertOverlayConfig() OverlayConfig {
	cfg := ModalOverlayConfig()
	cfg.CloseOnOutside = false
	return cfg
}

// PopoverOverlayConfig returns anchored non-modal popover settings with 4-edge auto-flip
// and trigger-region click-outside exemption.
func PopoverOverlayConfig(trigger runtime.ControlHandle, placement ...Placement) OverlayConfig {
	pl := BottomStart
	if len(placement) > 0 {
		pl = placement[0]
	}
	ac := DefaultAnchorConfig(pl)
	return OverlayConfig{
		Layer:          "popover",
		Kind:           "popover",
		CloseOnEsc:     true,
		CloseOnOutside: true,
		AutoFocus:      true,
		Trigger:        trigger,
		Anchor:         &ac,
	}
}

// OpenOverlay mounts content into a top-level HostOutlet on origin's Tree, automatically
// injecting OverlayRefToken (and FocusScopeToken / OverlayDataToken), registering LIFO
// Escape / click-outside / Tab focus-trapping on OverlayStack, and returning a *TypedOverlayRef[R].
func OpenOverlay[R any](origin runtime.OriginSource, content portal.Any, cfg ...OverlayConfig) *TypedOverlayRef[R] {
	var opt OverlayConfig
	if len(cfg) > 0 {
		opt = cfg[0]
	} else {
		opt = ModalOverlayConfig()
	}
	if opt.Kind == "" {
		if opt.TrapFocus {
			opt.Kind = "modal"
		} else {
			opt.Kind = "popover"
		}
	}
	if opt.Layer == "" {
		opt.Layer = opt.Kind
	}

	rawRef := &OverlayRef{
		id:           opt.ID,
		data:         opt.Data,
		phase:        OverlayOpen,
		disableClose: opt.DisableClose,
		canClose:     opt.CanClose,
	}
	typedRef := &TypedOverlayRef[R]{raw: rawRef}

	if origin == nil || content == nil {
		rawRef.phase = OverlayClosed
		return typedRef
	}
	orig := origin.PortalOrigin()
	tree := orig.Tree()
	if tree == nil {
		rawRef.phase = OverlayClosed
		return typedRef
	}
	inj := orig.Injector()
	parentOv, _ := OverlayRefToken.TryResolve(inj)
	rawRef.SetParent(parentOv)
	stack := OverlayToken.Resolve(inj)
	if rawRef.id == "" {
		rawRef.id = fmt.Sprintf("gx-overlay-%d", stack.nextID+1)
	}

	// Capture previously focused control BEFORE mounting overlay content so auto-focus inside
	// content never clobbers RestoreFocus.
	restoreFocus := opt.RestoreFocus
	if restoreFocus == nil {
		if fq, ok := tree.Host().(hostFocusedIDQuery); ok {
			if fid := fq.FocusedID(); fid != 0 {
				restoreFocus = runtime.NewControlHandle(tree.Host(), fid)
			}
		}
	}

	bindings := make([]runtime.Binding, 0, 2+len(opt.Bindings))
	bindings = append(bindings, OverlayRefToken.Bind(rawRef))
	if opt.Data != nil {
		bindings = append(bindings, OverlayDataToken.Bind(opt.Data))
	}
	bindings = append(bindings, opt.Bindings...)

	hostOut := portal.NewLayerOutlet(tree, opt.Layer, inj)
	hostOut.OnExternalDetach(rawRef.ForceClose)
	var (
		popStack     func()
		detachAnchor func()
		customBounds = opt.BoundsFn
	)
	rawRef.setBounds = func(fn func() style.Rect) {
		customBounds = fn
	}
	rawRef.doClose = func(_ any, _ bool, _ OverlayDismissReason) {
		if detachAnchor != nil {
			fn := detachAnchor
			detachAnchor = nil
			fn()
		}
		// Immediately release from OverlayStack & restore focus BEFORE disposing HostOutlet
		// so rapid consecutive Escape presses reach underlying overlays without waiting on Leave animations.
		if popStack != nil {
			fn := popStack
			popStack = nil
			fn()
		}
		if !hostOut.IsDisposed() {
			hostOut.Dispose()
		}
	}

	attached := portal.AttachWithBindings(hostOut, content, bindings...)
	if attached == nil {
		hostOut.Dispose()
		rawRef.phase = OverlayClosed
		return typedRef
	}

	rootNodes := attached.RootNodes()
	if opt.Trigger != nil && len(rootNodes) > 0 {
		ac := DefaultAnchorConfig(BottomStart)
		if opt.Anchor != nil {
			ac = *opt.Anchor
		}
		var popRef, trigRef runtime.Ref[runtime.ControlHandle]
		popRef.Set(runtime.NewControlHandle(tree.Host(), rootNodes[0]))
		trigRef.Set(opt.Trigger)
		detachAnchor = BindPopupAnchor(&popRef, &trigRef, ac)
	}

	boundsFn := func() style.Rect {
		if customBounds != nil {
			return customBounds()
		}
		nodes := attached.RootNodes()
		var union style.Rect
		hasAny := false
		for _, id := range nodes {
			r := tree.Host().GlobalRect(id)
			if r.Size.X <= 0 && r.Size.Y <= 0 {
				continue
			}
			if !hasAny {
				union = r
				hasAny = true
			} else {
				minX := min(union.Pos.X, r.Pos.X)
				minY := min(union.Pos.Y, r.Pos.Y)
				maxX := max(union.Right(), r.Right())
				maxY := max(union.Bottom(), r.Bottom())
				union = style.Rect{Pos: style.V2(minX, minY), Size: style.V2(maxX-minX, maxY-minY)}
			}
		}
		return union
	}

	var trigBoundsFn func() style.Rect
	if opt.Trigger != nil {
		trig := opt.Trigger
		trigBoundsFn = func() style.Rect {
			return trig.GlobalRect()
		}
	}

	focusablesFn := func() []runtime.Focusable {
		nodes := attached.RootNodes()
		if len(nodes) == 1 {
			return tree.Host().FocusablesIn(nodes[0])
		}
		var all []runtime.Focusable
		for _, id := range nodes {
			all = append(all, tree.Host().FocusablesIn(id)...)
		}
		return all
	}

	// Verify restoreFocus does not point inside the newly mounted overlay itself:
	list := focusablesFn()
	if restoreFocus != nil {
		for _, id := range rootNodes {
			if id == restoreFocus.NodeID() {
				restoreFocus = nil
				break
			}
		}
	}
	if restoreFocus != nil {
		for _, f := range list {
			if f != nil && f.NodeID() == restoreFocus.NodeID() {
				restoreFocus = nil
				break
			}
		}
	}

	popStack = stack.Push(OverlayEntry{
		Kind:                opt.Kind,
		Ref:                 rawRef,
		ContainerIDs:        rootNodes,
		CloseOnEsc:          opt.CloseOnEsc,
		CloseOnOutside:      opt.CloseOnOutside,
		TrapFocus:           opt.TrapFocus,
		BoundsFn:            boundsFn,
		TriggerBounds:       trigBoundsFn,
		OnDismissWithReason: rawRef.Dismiss,
		FocusablesFn:        focusablesFn,
		RestoreFocus:        restoreFocus,
	})

	if opt.AutoFocus {
		alreadyFocused := false
		for _, f := range list {
			if f != nil && f.HasFocus() {
				alreadyFocused = true
				break
			}
		}
		if !alreadyFocused {
			var initTarget runtime.Focusable
			if opt.TrapFocus {
				if len(rootNodes) == 1 {
					initTarget = tree.Host().InitialFocusIn(rootNodes[0])
				} else if len(list) > 0 {
					initTarget = list[0]
				} else if len(rootNodes) > 0 {
					initTarget = tree.Host().InitialFocusIn(rootNodes[0])
				}
			} else {
				// Non-modal Popover (1:1 Spartan BrnOverlayService._focusInitialElement):
				// focus an explicit autofocus target or first tabbable control; if the popover
				// has 0 tabbable controls, leave focus untouched on the trigger!
				if len(rootNodes) == 1 {
					cand := tree.Host().InitialFocusIn(rootNodes[0])
					if cand != nil && (cand.NodeID() != rootNodes[0] || len(list) > 0) {
						initTarget = cand
					}
				} else if len(list) > 0 {
					initTarget = list[0]
				}
			}
			if initTarget != nil {
				initTarget.Focus()
			}
		}
	}

	return typedRef
}
