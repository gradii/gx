package runtime

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// ForRow is the non-generic row handle passed into .gx-compiled @for row builders,
// allowing generated closures `func(m *runtime.Assembler, _row *runtime.ForRow)` to omit
// explicit element type names while preserving 100% static Go type inference via RowVal.
type ForRow struct {
	itemBox  any // holds *signals.Signal[T]
	indexSig *signals.Signal[int]
	countSig *signals.Signal[int]
	head     *BlockHead
	slot     *Slot
}

// RowVal reads and tracks the row's live *signals.Signal[T], inferring static type T
// from witness without requiring type names in generated .gx code.
func RowVal[T any](r *ForRow, _ T) T {
	return r.itemBox.(*signals.Signal[T]).Get()
}

func (r *ForRow) Index() int {
	if r.indexSig == nil {
		return 0
	}
	return r.indexSig.Get()
}

func (r *ForRow) Count() int {
	if r.countSig == nil {
		return 0
	}
	return r.countSig.Get()
}

func (r *ForRow) First() bool { return r.Index() == 0 }
func (r *ForRow) Last() bool  { c := r.Count(); return c > 0 && r.Index() == c-1 }
func (r *ForRow) Even() bool  { return (r.Index() & 1) == 0 }
func (r *ForRow) Odd() bool   { return (r.Index() & 1) == 1 }

type forScopeClearer interface {
	clearToEmpty()
}

// ForScope backs AOT-compiled .gx @for blocks via the unified forReconciler kernel.
type ForScope struct {
	tree       *Tree
	dirHead    *BlockHead
	dirSlot    *Slot
	trackIndex bool
	emptyFn    func(*Assembler)
	trans      anim.Transition
	emptyHead  *BlockHead
	keyBufBox  any
	stateBox   any
}

func (s *ForScope) Init(m *Assembler, trackIndex bool, emptyFn func(*Assembler), trans anim.Transition) {
	s.tree = m.tree
	s.dirSlot = m.curSlot.newChildSlot()
	s.dirHead = &BlockHead{}
	s.dirHead.init(&TViewFor, m.tree, m.curBlock, s.dirSlot, anim.TransitionSpec{})
	s.trackIndex = trackIndex
	s.emptyFn = emptyFn
	s.trans = trans
}

func (s *ForScope) Watch(fn func()) {
	s.dirHead.attachWatch(fn, false)
}

// ClearToEmpty tears down any active rows and mounts the @empty block if defined.
func (s *ForScope) ClearToEmpty() {
	s.tree.rt.UntrackDo(func() {
		if rec, ok := s.stateBox.(forScopeClearer); ok {
			rec.clearToEmpty()
			return
		}
		if s.emptyHead != nil || s.emptyFn == nil {
			return
		}
		eSlot := s.dirSlot.newChildSlot()
		eh := &BlockHead{}
		eh.init(&TViewEmpty, s.tree, s.dirHead, eSlot, s.trans.Leave)
		s.emptyHead = eh
		func() {
			subAsm, saved := s.tree.enterSubtree(eh, eSlot)
			defer s.tree.leaveSubtree(saved)
			s.emptyFn(subAsm)
		}()
		if (eh.flags & flagEffHidden) != 0 {
			eSlot.setSubtreeVisible(s.tree.host, false)
		}
	})
}

// AcquireKeyBuf returns a reusable []K slice of length n stored on s (0 allocs/op in steady state).
func AcquireKeyBuf[K comparable](s *ForScope, _ K, n int) []K {
	if buf, ok := s.keyBufBox.([]K); ok && cap(buf) >= n {
		return buf[:n]
	}
	buf := make([]K, n)
	s.keyBufBox = buf
	return buf
}

// SyncFor reconciles items and keys against scope using the unified forReconciler kernel.
func SyncFor[T any, K comparable](
	s *ForScope,
	items []T,
	keys []K,
	mountRow func(m *Assembler, row *ForRow),
) {
	rec, ok := s.stateBox.(*forReconciler[T, K])
	if !ok {
		if s.emptyHead != nil {
			old := s.emptyHead
			s.emptyHead = nil
			old.scope.Destroy()
		}
		rec = &forReconciler[T, K]{}
		rec.init(s.tree, s.dirHead, s.dirSlot, s.trackIndex, s.emptyFn, s.trans)
		s.stateBox = rec
	}

	s.tree.rt.UntrackDo(func() {
		rec.reconcile(items, keys, func(subAsm *Assembler, e *forEntry[T, K]) {
			if mountRow == nil {
				return
			}
			fr := &ForRow{
				itemBox:  e.itemSig,
				indexSig: e.indexSig,
				countSig: rec.countSig,
				head:     e.head,
				slot:     e.slot,
			}
			mountRow(subAsm, fr)
		})
	})
}
