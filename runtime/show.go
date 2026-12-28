package runtime

import "github.com/gradii/gx/anim"

// MountShow mounts all branch views once and retains their host nodes until the
// enclosing scope is destroyed. Only the first matching branch is visible; all
// inactive branches suspend their watches and refresh before becoming visible.
// It adds virtual slots, never layout/container nodes. Unlike MountConditional,
// branch switches neither destroy scopes nor run structural enter/leave holds.
func (m *Assembler) MountShow(clauses []CondClause, elseView View) {
	dirSlot := m.curSlot.newChildSlot()
	dirHead := &BlockHead{}
	dirHead.init(&TViewShow, m.tree, m.curBlock, dirSlot, anim.TransitionSpec{})

	count := len(clauses)
	if elseView != nil {
		count++
	}
	branches := make([]*BlockHead, count)
	mounted := false
	mountBranches := func(initialActive int) {
		if mounted {
			return
		}
		mounted = true
		for i := range branches {
			branchSlot := dirSlot.newChildSlot()
			branch := &BlockHead{}
			branch.init(&TViewBranch, m.tree, dirHead, branchSlot, anim.TransitionSpec{})
			setBlockDebugIndex(branch, i)
			if i != initialActive {
				branch.setHidden(true)
			}
			branches[i] = branch
			view := elseView
			if i < len(clauses) {
				view = clauses[i].Render
			}
			if view != nil {
				func() {
					subAsm, saved := m.tree.enterSubtree(branch, branchSlot)
					defer m.tree.leaveSubtree(saved)
					view.Mount(subAsm)
				}()
			}
		}
	}

	active := -2
	dirHead.attachWatch(func() {
		match := -1
		for i := range clauses {
			if clauses[i].Cond.Get() {
				match = i
				break
			}
		}
		if match < 0 && elseView != nil {
			match = len(clauses)
		}
		if match == active {
			return
		}
		m.tree.rt.UntrackDo(func() {
			if !mounted {
				mountBranches(match)
				active = match
				if active >= 0 {
					copyBlockDebugLabel(dirHead, branches[active])
				} else {
					setBlockDebugName(dirHead, "none")
				}
				return
			}
			if prev := active; prev >= 0 {
				active = -1
				branches[prev].setHidden(true)
			}
			active = match
			if active >= 0 {
				copyBlockDebugLabel(dirHead, branches[active])
				branches[active].setHidden(false)
			} else {
				setBlockDebugName(dirHead, "none")
			}
		})
	}, false)

	// When dirHead is born inside a hidden ancestor, its watch is deferred;
	// eagerly mount all branches hidden now so retained nodes exist immediately.
	if !mounted {
		mountBranches(-1)
		active = -1
		setBlockDebugName(dirHead, "none")
	}
}
