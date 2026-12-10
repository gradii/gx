package runtime

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/signals"
)

// MountKeyed tears down and fresh-mounts buildFn(k) whenever key.Get() changes,
// resetting all descendant component state, drafts, and scroll positions in 1 line.
func MountKeyed[K comparable](
	m *Assembler,
	key In[K],
	buildFn func(K) View,
	trans anim.Transition,
) {
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(&TViewKey, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	var (
		hasPrev    bool
		prevKey    K
		branchHead *BlockHead
	)

	dirHead.attachWatch(func() {
		k := key.Get()
		if hasPrev && k == prevKey {
			return
		}
		hasPrev = true
		prevKey = k
		m.tree.rt.UntrackDo(func() {
			if branchHead != nil {
				old := branchHead
				branchHead = nil
				old.scope.Destroy()
			}
			setBlockDebugKey(dirHead, k)
			if buildFn == nil {
				return
			}
			target := buildFn(k)
			if target == nil {
				return
			}
			bSlot := dirSlot.newChildSlot()
			bh := &BlockHead{}
			bh.init(&TViewKeyed, m.tree, dirHead, bSlot, trans.Leave)
			setBlockDebugKey(bh, k)
			branchHead = bh
			func() {
				subAsm, saved := m.tree.enterSubtree(bh, bSlot)
				defer m.tree.leaveSubtree(saved)
				target.Mount(subAsm)
			}()
			if !trans.Enter.IsZero() {
				var buf [4]NodeID
				for _, id := range bSlot.collectTopRealNodes(buf[:0]) {
					m.tree.host.StartTransition(id, anim.Enter, trans.Enter, func() {})
				}
			}
			if (bh.flags & flagEffHidden) != 0 {
				bSlot.setSubtreeVisible(m.tree.host, false)
			}
		})
	}, false)
}

// KeyScope backs AOT-compiled .gx `@key expr { ... }` blocks without requiring
// explicit key type names in generated Go code.
type KeyScope struct {
	tree       *Tree
	dirHead    *BlockHead
	dirSlot    *Slot
	trans      anim.Transition
	branchHead *BlockHead
	hasPrev    bool
	prevBox    any
}

func (k *KeyScope) Init(m *Assembler, trans anim.Transition) {
	k.tree = m.tree
	k.dirSlot = m.curSlot.newChildSlot()
	k.dirHead = &BlockHead{}
	k.dirHead.init(&TViewKey, m.tree, m.curBlock, k.dirSlot, anim.TransitionSpec{})
	k.trans = trans
}

func (k *KeyScope) Watch(fn func()) {
	k.dirHead.attachWatch(fn, false)
}

// SyncKey compares key against the previous key of comparable type K and fresh-mounts
// buildFn() whenever key changes.
func SyncKey[K comparable](k *KeyScope, key K, buildFn func() View) {
	if k.hasPrev {
		if prev, ok := k.prevBox.(K); ok && prev == key {
			return
		}
	}
	k.hasPrev = true
	k.prevBox = key
	k.tree.rt.UntrackDo(func() {
		if k.branchHead != nil {
			old := k.branchHead
			k.branchHead = nil
			old.scope.Destroy()
		}
		if buildFn == nil {
			return
		}
		target := buildFn()
		if target == nil {
			return
		}
		setBlockDebugKey(k.dirHead, key)
		bSlot := k.dirSlot.newChildSlot()
		bh := &BlockHead{}
		bh.init(&TViewKeyed, k.tree, k.dirHead, bSlot, k.trans.Leave)
		setBlockDebugKey(bh, key)
		k.branchHead = bh
		func() {
			subAsm, saved := k.tree.enterSubtree(bh, bSlot)
			defer k.tree.leaveSubtree(saved)
			target.Mount(subAsm)
		}()
		if !k.trans.Enter.IsZero() {
			var buf [4]NodeID
			for _, id := range bSlot.collectTopRealNodes(buf[:0]) {
				k.tree.host.StartTransition(id, anim.Enter, k.trans.Enter, func() {})
			}
		}
		if (bh.flags & flagEffHidden) != 0 {
			bSlot.setSubtreeVisible(k.tree.host, false)
		}
	})
}

// ToModel converts any ReadWriter[T] (*signals.Signal[T] / *signals.LinkedSignal[T]) into a Model[T].
func ToModel[T any](rw ReadWriter[T]) Model[T] {
	return Bind[T](rw)
}

// LazyProp wraps a derived template expression in a lazy, memoized Computed[T]
// In[T] input (0 evaluations while the receiving child component is hidden/suspended,
// memoized across multiple .Get() reads, and read-only under NG0600).
func LazyProp[T any](m *Assembler, fn func() T) In[T] {
	return S[T](m.tree.rt.NewComputed(fn))
}

// NewLiveProp allocates a type-inferred *signals.Signal[T] initialized to initial,
// retained as a fallback when compiling .gx calls to external third-party components
// whose Go struct types cannot be resolved locally.
func NewLiveProp[T any](m *Assembler, initial T) *signals.Signal[T] {
	return m.tree.rt.NewSignal(initial)
}
