package tkit

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

type styleRectAlias = style.Rect

// DialogToken exposes close capability to any descendant inside a TDialog (even inside slots).
var DialogToken = rt.NewToken[func()]("tkit.DialogClose")

type tDialogState struct {
	srt        *signals.Runtime
	overlays   *headless.OverlayStack
	dialogRef  rt.Ref[rt.ControlHandle]
	popOverlay func()
}

func (u *TDialog) Init(c *rt.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	DialogToken.Provide(c, u.dismiss)

	c.Effect("OverlaySync", func() {
		isOpen := u.Open.Get()
		c.Runtime().UntrackDo(func() {
			if isOpen && u.popOverlay == nil {
				u.popOverlay = u.overlays.Push(headless.OverlayEntry{
					Kind:           "modal",
					CloseOnEsc:     u.CloseOnEsc.Get(),
					CloseOnOutside: u.CloseOnBackdrop.Get(),
					TrapFocus:      true,
					OnDismiss:      u.dismiss,
					BoundsFn: func() style.Rect {
						if h, ok := u.dialogRef.Get(); ok {
							return h.GlobalRect()
						}
						return style.Rect{}
					},
				})
			} else if !isOpen && u.popOverlay != nil {
				fn := u.popOverlay
				u.popOverlay = nil
				fn()
			}
		})
	})
	c.OnDestroy(func() {
		if u.popOverlay != nil {
			fn := u.popOverlay
			u.popOverlay = nil
			fn()
		}
	})
}

func (u *TDialog) dismiss() {
	u.Open.Set(u.srt, false)
}

type tPopoverState struct {
	srt        *signals.Runtime
	overlays   *headless.OverlayStack
	triggerRef rt.Ref[rt.ControlHandle]
	popupRef   rt.Ref[rt.ControlHandle]
	popOverlay func()
}

func (u *TPopover) Init(c *rt.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	c.Effect("OverlaySync", func() {
		isOpen := u.Open.Get()
		c.Runtime().UntrackDo(func() {
			if isOpen && u.popOverlay == nil {
				u.popOverlay = u.overlays.Push(headless.OverlayEntry{
					Kind:           "popover",
					CloseOnEsc:     true,
					CloseOnOutside: true,
					OnDismiss:      func() { u.Open.Set(u.srt, false) },
					BoundsFn: func() style.Rect {
						if h, ok := u.popupRef.Get(); ok {
							return h.GlobalRect()
						}
						return style.Rect{}
					},
					TriggerBounds: func() style.Rect {
						if h, ok := u.triggerRef.Get(); ok {
							return h.GlobalRect()
						}
						return style.Rect{}
					},
				})
			} else if !isOpen && u.popOverlay != nil {
				fn := u.popOverlay
				u.popOverlay = nil
				fn()
			}
		})
	})
	c.OnDestroy(func() {
		if u.popOverlay != nil {
			fn := u.popOverlay
			u.popOverlay = nil
			fn()
		}
	})
}

// MenuItem describes one command or separator in TMenu.
type MenuItem struct {
	ID        string
	Label     string
	Disabled  bool
	Separator bool
}

// MenuToken allows nested submenus (<TMenu> inside <TMenu>) to discover their parent menu via TryInjectSkipSelf!
var MenuToken = rt.NewToken[*TMenuController]("tkit.Menu")

type TMenuController struct {
	CloseTree func()
	Depth     int
}

type tMenuState struct {
	srt        *signals.Runtime
	overlays   *headless.OverlayStack
	parentMenu *TMenuController
	ctrl       *TMenuController
	menuRef    rt.Ref[rt.ControlHandle]
	popOverlay func()
}

func (u *TMenu) Init(c *rt.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	if pm, ok := MenuToken.TryInjectSkipSelf(c); ok {
		u.parentMenu = pm
	}
	depth := 0
	if u.parentMenu != nil {
		depth = u.parentMenu.Depth + 1
	}
	u.ctrl = &TMenuController{
		Depth: depth,
		CloseTree: func() {
			u.Open.Set(u.srt, false)
			if u.parentMenu != nil && u.parentMenu.CloseTree != nil {
				u.parentMenu.CloseTree()
			}
		},
	}
	MenuToken.Provide(c, u.ctrl)

	c.Effect("OverlaySync", func() {
		isOpen := u.Open.Get()
		c.Runtime().UntrackDo(func() {
			if isOpen && u.popOverlay == nil {
				u.popOverlay = u.overlays.Push(headless.OverlayEntry{
					Kind:           "dropdown",
					CloseOnEsc:     true,
					CloseOnOutside: true,
					OnDismiss:      func() { u.Open.Set(u.srt, false) },
					BoundsFn: func() style.Rect {
						if h, ok := u.menuRef.Get(); ok {
							return h.GlobalRect()
						}
						return style.Rect{}
					},
				})
			} else if !isOpen && u.popOverlay != nil {
				fn := u.popOverlay
				u.popOverlay = nil
				fn()
			}
		})
	})
	c.OnDestroy(func() {
		if u.popOverlay != nil {
			fn := u.popOverlay
			u.popOverlay = nil
			fn()
		}
	})
}

func (u *TMenu) pick(id string) {
	u.Select.Emit(u.srt, id)
	u.ctrl.CloseTree()
}

type tTooltipState struct {
	hovered *signals.Signal[bool]
}

func (u *TTooltip) Init(c *rt.Ctx) {
	u.hovered = rt.Signal(c, false)
}

// ToastKind categorizes toast notifications.
type ToastKind uint8

const (
	ToastInfo ToastKind = iota
	ToastSuccess
	ToastDanger
)

// ToastItem represents one active notification in ToastService.
type ToastItem struct {
	ID      uint64
	Kind    ToastKind
	Message string
}

// ToastService is injected via ToastToken so any component can push notifications without prop drilling.
type ToastService struct {
	nextID uint64
	Items  *signals.Signal[[]ToastItem]
}

func NewToastService(srt *signals.Runtime) *ToastService {
	return &ToastService{
		Items: srt.NewSignal([]ToastItem(nil), signals.SignalOptions[[]ToastItem]{
			Equal: rt.AlwaysUpdate[[]ToastItem],
		}),
	}
}

func (s *ToastService) Push(kind ToastKind, msg string) uint64 {
	s.nextID++
	id := s.nextID
	cur := s.Items.Get()
	next := make([]ToastItem, len(cur)+1)
	copy(next, cur)
	next[len(cur)] = ToastItem{ID: id, Kind: kind, Message: msg}
	s.Items.Set(next)
	return id
}

func (s *ToastService) Info(msg string) uint64    { return s.Push(ToastInfo, msg) }
func (s *ToastService) Success(msg string) uint64 { return s.Push(ToastSuccess, msg) }
func (s *ToastService) Danger(msg string) uint64  { return s.Push(ToastDanger, msg) }

func (s *ToastService) Dismiss(id uint64) {
	cur := s.Items.Get()
	out := make([]ToastItem, 0, len(cur))
	for _, it := range cur {
		if it.ID != id {
			out = append(out, it)
		}
	}
	s.Items.Set(out)
}

var ToastToken = rt.NewToken[*ToastService]("tkit.Toast")

type tToastViewportState struct {
	svc *ToastService
}

func (u *TToastViewport) Init(c *rt.Ctx) {
	if s, ok := ToastToken.TryInject(c); ok && s != nil {
		u.svc = s
	} else {
		u.svc = NewToastService(c.Runtime())
	}
}
