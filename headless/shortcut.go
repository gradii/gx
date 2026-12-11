package headless

import (
	stdruntime "runtime"
	"strconv"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// ShortcutToken provides the application-level *ShortcutRegistry down the DI hierarchy.
var ShortcutToken = runtime.NewTokenWithDefault[*ShortcutRegistry]("gx.Shortcuts", NewShortcutRegistry)

type shortcutConfig struct {
	allowInInput bool
	allowRepeat  bool
	global       bool
}

// ShortcutOption customizes a BindShortcut registration.
type ShortcutOption func(*shortcutConfig)

// WithAllowInInput permits a shortcut to fire even when keyboard focus is inside a
// text-editing widget (LineEdit, TextEdit, or SpinBox), including bare-character chords.
func WithAllowInInput() ShortcutOption {
	return func(c *shortcutConfig) { c.allowInInput = true }
}

// WithAllowRepeat permits a shortcut to fire repeatedly on OS key-repeat (echo) events.
func WithAllowRepeat() ShortcutOption {
	return func(c *shortcutConfig) { c.allowRepeat = true }
}

// WithGlobalShortcut permits a shortcut to fire even when a TrapFocus modal overlay
// is open above the registering component.
func WithGlobalShortcut() ShortcutOption {
	return func(c *shortcutConfig) { c.global = true }
}

type shortcutEntry struct {
	id         uint64
	chord      schema.ShortcutChord
	fn         func()
	srt        *signals.Runtime
	block      *runtime.BlockHead
	overlayRef *OverlayRef
	cfg        shortcutConfig
	alive      bool
}

// ShortcutRegistry manages component-scoped keyboard shortcuts with automatic unmount
// cleanup, hidden-subtree suspension, modal focus-trap isolation, and text-input guards.
type ShortcutRegistry struct {
	nextID  uint64
	goos    string
	entries []*shortcutEntry
}

// NewShortcutRegistry creates an empty ShortcutRegistry targeting runtime.GOOS.
func NewShortcutRegistry() *ShortcutRegistry {
	return &ShortcutRegistry{goos: stdruntime.GOOS}
}

// OS returns the target GOOS used for CmdOrCtrl shortcut matching.
func (r *ShortcutRegistry) OS() string {
	if r == nil || r.goos == "" {
		return stdruntime.GOOS
	}
	return r.goos
}

// SetOS overrides the target GOOS used for CmdOrCtrl matching (useful for cross-OS unit tests).
func (r *ShortcutRegistry) SetOS(goos string) {
	if r != nil {
		if goos == "" {
			goos = stdruntime.GOOS
		}
		r.goos = goos
	}
}

// Len returns the number of currently active (non-destroyed) shortcut registrations.
func (r *ShortcutRegistry) Len() int {
	if r == nil {
		return 0
	}
	return len(r.entries)
}

// BindShortcut registers chord ("CmdOrCtrl+K", "Ctrl+Shift+S", "F5", "/", etc.) for the
// lifetime of component c. The shortcut automatically suspends while c lies inside a
// hidden container (e.g. inactive <TTabPanel>), yields to active modal dialogs mounted
// above c, and unregisters on c.OnDestroy.
func BindShortcut(c *runtime.Ctx, chord string, fn func(), opts ...ShortcutOption) {
	if c == nil || fn == nil {
		return
	}
	parsed := schema.MustParseShortcut(chord)
	reg := ShortcutToken.Inject(c)
	if reg == nil {
		return
	}
	var cfg shortcutConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	ovRef, _ := OverlayRefToken.TryResolve(c.Injector())
	unregister := reg.register(parsed, fn, c.Runtime(), c.Block(), ovRef, cfg)
	c.OnDestroy(unregister)
}

func (r *ShortcutRegistry) register(
	chord schema.ShortcutChord,
	fn func(),
	srt *signals.Runtime,
	block *runtime.BlockHead,
	ovRef *OverlayRef,
	cfg shortcutConfig,
) func() {
	r.nextID++
	ent := &shortcutEntry{
		id:         r.nextID,
		chord:      chord,
		fn:         fn,
		srt:        srt,
		block:      block,
		overlayRef: ovRef,
		cfg:        cfg,
		alive:      true,
	}
	r.entries = append(r.entries, ent)
	return func() {
		if !ent.alive {
			return
		}
		ent.alive = false
		ent.fn = nil
		ent.block = nil
		ent.overlayRef = nil
		for i := len(r.entries) - 1; i >= 0; i-- {
			if r.entries[i].id == ent.id {
				copy(r.entries[i:], r.entries[i+1:])
				r.entries[len(r.entries)-1] = nil
				r.entries = r.entries[:len(r.entries)-1]
				return
			}
		}
	}
}

// Dispatch matches ev against active shortcuts in LIFO order, respecting key-repeat,
// hidden-block suspension, modal isolation, and text-input focus guards.
func (r *ShortcutRegistry) Dispatch(ev schema.KeyEvent, isTyping bool, topModal *OverlayEntry) bool {
	return r.dispatch(ev, isTyping, func(ov *OverlayRef) bool {
		if topModal == nil {
			return true
		}
		if topModal.Ref != nil {
			for cur := ov; cur != nil; cur = cur.Parent() {
				if cur == topModal.Ref {
					return true
				}
			}
			return false
		}
		return ov != nil
	})
}

// DispatchWithOverlays matches ev against active shortcuts using stack.AllowsShortcutOverlay
// so shortcuts registered inside popovers stacked above the topmost modal also fire cleanly.
func (r *ShortcutRegistry) DispatchWithOverlays(ev schema.KeyEvent, isTyping bool, stack *OverlayStack) bool {
	return r.dispatch(ev, isTyping, func(ov *OverlayRef) bool {
		if stack == nil {
			return true
		}
		return stack.AllowsShortcutOverlay(ov)
	})
}

func (r *ShortcutRegistry) dispatch(ev schema.KeyEvent, isTyping bool, allowOverlay func(*OverlayRef) bool) bool {
	if r == nil || len(r.entries) == 0 || ev.IsConsumed() {
		return false
	}
	targetOS := r.OS()
	for i := len(r.entries) - 1; i >= 0; i-- {
		ent := r.entries[i]
		if ent == nil || !ent.alive || ent.fn == nil {
			continue
		}
		if ent.block != nil && (ent.block.IsHidden() || ent.block.IsSuspended()) {
			continue
		}
		if ev.Repeat && !ent.cfg.allowRepeat {
			continue
		}
		if !ent.cfg.global && allowOverlay != nil && !allowOverlay(ent.overlayRef) {
			continue
		}
		if isTyping && !ent.cfg.allowInInput && !isAllowedWhileTyping(ev, ent.chord) {
			continue
		}
		if !ent.chord.MatchForOS(ev, targetOS) {
			continue
		}
		ev.Consume()
		fn := ent.fn
		if ent.srt != nil {
			ent.srt.Batch(func() {
				ent.srt.UntrackDo(fn)
			})
		} else {
			fn()
		}
		return true
	}
	return false
}

func isAllowedWhileTyping(ev schema.KeyEvent, chord schema.ShortcutChord) bool {
	if ev.Ctrl || ev.Meta {
		return true
	}
	if chord.Key == "Escape" {
		return true
	}
	return isFunctionKeyName(chord.Key)
}

func isFunctionKeyName(k string) bool {
	if len(k) < 2 || k[0] != 'F' {
		return false
	}
	n, err := strconv.Atoi(k[1:])
	return err == nil && n >= 1 && n <= 35
}
