package runtime

import "github.com/gradii/gx/anim"

// SetStatic writes a static property once during creation (0 closures, 0 Watch overhead).
func SetStatic[T any](m *Assembler, id NodeID, prop PropDesc[T], val T) {
	prop.Apply(m.tree.host, id, val)
}

// BindProp attaches an In[T] to (id, prop). Static V(x) degrades to SetStatic; dynamic
// signals append a typed zero-boxing updater to DynamicBlock (or standalone Watch if outside DynamicBlock).
func BindProp[T any](m *Assembler, id NodeID, prop PropDesc[T], in In[T]) {
	if !in.IsSet() {
		return
	}
	if lit, ok := in.Static(); ok {
		prop.Apply(m.tree.host, id, lit)
		return
	}
	var (
		init bool
		prev T
		host = m.tree.host
	)
	syncFn := func() {
		next := in.Get()
		if !init || !prop.Equal(next, prev) {
			prev = next
			init = true
			prop.Apply(host, id, next)
		}
	}
	if m.curDyn != nil {
		m.curDyn.AddUpdater(syncFn)
	} else {
		sub := &BlockHead{}
		sub.init(CompMeta{Kind: "Bind", Name: prop.Name}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
		sub.attachWatch(syncFn, false)
	}
}

// BindModel wires two-way controlled/uncontrolled synchronization with Angular
// equality short-circuiting and CJK IME pre-edit composition deferral.
func BindModel[T any](m *Assembler, id NodeID, mp ModelPropDesc[T], model Model[T]) {
	if !model.IsBound() {
		return
	}
	var (
		init       bool
		applied    T
		pendingIME T
		hasPending bool
		host       = m.tree.host
		srt        = m.tree.rt
	)

	host.BindEvent(id, mp.ChangeEvent.ID, func(userVal T) {
		hasPending = false
		if init && mp.Prop.Equal(userVal, applied) {
			return
		}
		applied = userVal
		init = true
		model.Set(srt, userVal)
	})

	if mp.GuardIME && FocusBlurEventID != 0 {
		host.BindEvent(id, FocusBlurEventID, func(focused bool) {
			if !focused && hasPending && !host.HasIMEComposition(id) {
				val := pendingIME
				hasPending = false
				if !init || !mp.Prop.Equal(val, applied) {
					applied = val
					init = true
					mp.Prop.Apply(host, id, val)
				}
			}
		})
	}

	if model.In.IsSet() {
		if lit, ok := model.In.Static(); ok {
			applied = lit
			init = true
			mp.Prop.Apply(host, id, lit)
			return
		}
		syncFn := func() {
			next := model.In.Get()
			if init && mp.Prop.Equal(next, applied) {
				hasPending = false
				return
			}
			if mp.GuardIME && host.HasIMEComposition(id) {
				pendingIME = next
				hasPending = true
				return
			}
			hasPending = false
			applied = next
			init = true
			mp.Prop.Apply(host, id, next)
		}
		if m.curDyn != nil {
			m.curDyn.AddUpdater(syncFn)
		} else {
			sub := &BlockHead{}
			sub.init(CompMeta{Kind: "Model", Name: mp.Name}, m.tree, m.curBlock, nil, anim.TransitionSpec{})
			sub.attachWatch(syncFn, false)
		}
	}
}

// On binds a typed event handler executed inside Batch + UntrackDo.
func On[E any](m *Assembler, id NodeID, ev EventDesc[E], fn func(E)) {
	if fn == nil {
		return
	}
	srt := m.tree.rt
	m.tree.host.BindEvent(id, ev.ID, func(payload E) {
		srt.Batch(func() {
			srt.UntrackDo(func() { fn(payload) })
		})
	})
}

// OnAction binds a zero-payload event handler (such as Click / DoubleClick / RightClick).
func OnAction(m *Assembler, id NodeID, ev EventDesc[struct{}], fn func()) {
	if fn == nil {
		return
	}
	srt := m.tree.rt
	m.tree.host.BindEvent(id, ev.ID, func() {
		srt.Batch(func() {
			srt.UntrackDo(fn)
		})
	})
}
