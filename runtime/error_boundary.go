package runtime

import (
	"runtime/debug"

	"github.com/gradii/gx/anim"
)

type errorBoundaryState struct {
	tree       *Tree
	boundHead  *BlockHead
	boundSlot  *Slot
	activeHead *BlockHead
	mounting   bool
	tripped    bool
	fallback   func(err any, reset func()) View
	onError    func(err any, stack []byte)
	primary    View
}

func (eb *errorBoundaryState) mountPrimary() {
	eb.tripped = false
	if eb.activeHead != nil {
		old := eb.activeHead
		eb.activeHead = nil
		old.scope.Destroy()
	}
	if eb.primary == nil {
		return
	}
	cSlot := eb.boundSlot.newChildSlot()
	ch := &BlockHead{}
	ch.init(&TViewTry, eb.tree, eb.boundHead, cSlot, anim.TransitionSpec{})
	ch.errBoundary = eb
	eb.activeHead = ch

	eb.mounting = true
	subAsm, saved := eb.tree.enterSubtree(ch, cSlot)
	defer func() {
		eb.tree.leaveSubtree(saved)
		eb.mounting = false
		if rec := recover(); rec != nil {
			eb.trip(rec, debug.Stack())
		}
	}()

	eb.primary.Mount(subAsm)
	if (ch.flags & flagEffHidden) != 0 {
		cSlot.setSubtreeVisible(eb.tree.host, false)
	}
}

func (eb *errorBoundaryState) trip(rec any, stack []byte) {
	if eb.tripped {
		return
	}
	eb.tripped = true
	if eb.onError != nil {
		eb.tree.rt.UntrackDo(func() {
			eb.onError(rec, stack)
		})
	}
	if eb.activeHead != nil {
		broken := eb.activeHead
		eb.activeHead = nil
		broken.errBoundary = nil
		eb.tree.forceImmediate++
		broken.scope.Destroy()
		eb.tree.forceImmediate--
	}
	if eb.fallback == nil {
		return
	}
	eb.tree.rt.UntrackDo(func() {
		fSlot := eb.boundSlot.newChildSlot()
		fh := &BlockHead{}
		fh.init(&TViewFallback, eb.tree, eb.boundHead, fSlot, anim.TransitionSpec{})
		fh.errBoundary = eb.boundHead.errBoundary
		eb.activeHead = fh

		resetFn := func() {
			eb.tree.rt.Batch(func() {
				eb.tree.rt.UntrackDo(eb.mountPrimary)
			})
			eb.tree.Flush()
		}
		fbView := eb.fallback(rec, resetFn)
		if fbView != nil {
			func() {
				subAsm, saved := eb.tree.enterSubtree(fh, fSlot)
				defer eb.tree.leaveSubtree(saved)
				fbView.Mount(subAsm)
			}()
		}
		if (fh.flags & flagEffHidden) != 0 {
			fSlot.setSubtreeVisible(eb.tree.host, false)
		}
	})
}

// MountErrorBoundary isolates descendant Mount and Watch panics, tearing down
// only the faulted subtree and mounting fallback(err, reset) in place.
func (m *Assembler) MountErrorBoundary(
	primary View,
	fallback func(err any, reset func()) View,
	onError func(err any, stack []byte),
) {
	bSlot := m.curSlot.newChildSlot()
	bHead := &BlockHead{}
	bHead.init(&TViewErrorBoundary, m.tree, m.curBlock, bSlot, anim.TransitionSpec{})

	eb := &errorBoundaryState{
		tree:      m.tree,
		boundHead: bHead,
		boundSlot: bSlot,
		primary:   primary,
		fallback:  fallback,
		onError:   onError,
	}
	eb.mountPrimary()
}
