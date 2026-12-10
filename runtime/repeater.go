package runtime

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// RowCtx[T, K] is the live per-row context box backing 1:1 Angular @for semantics:
// - User item variable (`item := row.Item()`) read live inside both WatchBlock and @Event closures
// - 6 implicit Angular `$` context readers: `$index`, `$count`, `$first`, `$last`, `$even`, `$odd`
// - Pure-Go reactive inputs `ItemIn()` and `IndexIn()` for hand-written Option A views.
type RowCtx[T any, K comparable] struct {
	key      K
	itemSig  *signals.Signal[T]
	indexSig *signals.Signal[int] // nil when trackIndex == false (0 index refresh on prepend!)
	countSig *signals.Signal[int] // shared across repeater when trackIndex == true
}

func (r *RowCtx[T, K]) Key() K        { return r.key }
func (r *RowCtx[T, K]) Item() T       { return r.itemSig.Get() }
func (r *RowCtx[T, K]) ItemIn() In[T] { return S[T](r.itemSig) }
func (r *RowCtx[T, K]) Index() int {
	if r.indexSig == nil {
		return 0
	}
	return r.indexSig.Get()
}
func (r *RowCtx[T, K]) IndexIn() In[int] {
	if r.indexSig == nil {
		return V(0)
	}
	return S[int](r.indexSig)
}
func (r *RowCtx[T, K]) Count() int {
	if r.countSig == nil {
		return 0
	}
	return r.countSig.Get()
}
func (r *RowCtx[T, K]) First() bool { return r.Index() == 0 }
func (r *RowCtx[T, K]) Last() bool  { c := r.Count(); return c > 0 && r.Index() == c-1 }
func (r *RowCtx[T, K]) Even() bool  { return (r.Index() & 1) == 0 }
func (r *RowCtx[T, K]) Odd() bool   { return (r.Index() & 1) == 1 }

// RepeaterConfig configures MountRepeater (pure-Go ui.For).
type RepeaterConfig[T any, K comparable] struct {
	Items      In[[]T]
	KeyFn      func(T) K
	TrackIndex bool // true ONLY if template references $index/$count/$first/$last/$even/$odd
	Row        func(row *RowCtx[T, K]) View
	Empty      View
	Transition anim.Transition
}

// MountRepeater mounts a pure-Go keyed list backed by the unified forReconciler kernel.
func MountRepeater[T any, K comparable](m *Assembler, cfg RepeaterConfig[T, K]) {
	if cfg.KeyFn == nil {
		panic("gx/runtime.MountRepeater: nil KeyFn (track expression required)")
	}
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(CompMeta{Kind: "For"}, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	var emptyMount func(*Assembler)
	if cfg.Empty != nil {
		emptyView := cfg.Empty
		emptyMount = func(subAsm *Assembler) { emptyView.Mount(subAsm) }
	}

	var rec forReconciler[T, K]
	rec.init(m.tree, dirHead, dirSlot, cfg.TrackIndex, emptyMount, cfg.Transition)

	mountFn := func(subAsm *Assembler, e *forEntry[T, K]) {
		if cfg.Row == nil {
			return
		}
		rc := &RowCtx[T, K]{
			key:      e.key,
			itemSig:  e.itemSig,
			indexSig: e.indexSig,
			countSig: rec.countSig,
		}
		if v := cfg.Row(rc); v != nil {
			v.Mount(subAsm)
		}
	}

	dirHead.attachWatch(func() {
		nextItems := cfg.Items.Get()
		var keys []K
		if n := len(nextItems); n > 0 {
			keys = rec.acquireKeys(n)
			_ = keys[n-1]
			for i := 0; i < n; i++ {
				keys[i] = cfg.KeyFn(nextItems[i])
			}
		}
		m.tree.rt.UntrackDo(func() {
			rec.reconcile(nextItems, keys, mountFn)
		})
	}, false)
}
