package tkit

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/signals"
)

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
			Equal: runtime.AlwaysUpdate[[]ToastItem],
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

// ToastToken provides a *ToastService down the component hierarchy via DI.
var ToastToken = runtime.NewToken[*ToastService]("tkit.Toast")

type tToastViewportState struct {
	svc *ToastService
}

func (u *TToastViewport) Init(c *runtime.Ctx) {
	if s, ok := ToastToken.TryInject(c); ok && s != nil {
		u.svc = s
	} else {
		u.svc = NewToastService(c.Runtime())
	}
}
