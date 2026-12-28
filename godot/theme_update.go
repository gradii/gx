package godot

import (
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Object"
)

type savedThemeBlock struct {
	theme   Theme.Instance
	blocked bool
}

// BeginUpdate coalesces ThemeCache mutations until the matching EndUpdate. It
// supports nesting and preserves a caller's signal-blocking state. All calls
// must run on the Godot main thread. Cache hits do not enter an update batch.
func (tc *ThemeCache) BeginUpdate() {
	if tc == nil || tc.theme == Theme.Nil {
		return
	}
	if tc.updateDepth == 0 {
		tc.updateTheme = tc.theme
		obj := Object.Instance(tc.theme.AsObject())
		tc.updateBlocked = obj.SignalsBlocked()
		tc.updateDirty = false
		tc.updateReplaced = false
		tc.retiredThemes = tc.retiredThemes[:0]
		obj.SetSignalsBlocked(true)
	}
	tc.updateDepth++
}

// EndUpdate restores signal delivery, emits one changed notification on the
// active Theme when cached styles changed, rebinds all registered mounted roots
// when the Theme instance was replaced, and finally restores retired Themes'
// original signal-blocking states. Pair it with defer to restore state on panic.
func (tc *ThemeCache) EndUpdate() {
	if tc == nil || tc.theme == Theme.Nil {
		return
	}
	if tc.updateDepth == 0 {
		panic("gx/godot: EndUpdate without BeginUpdate")
	}
	tc.updateDepth--
	if tc.updateDepth != 0 {
		return
	}
	theme := tc.updateTheme
	blocked := tc.updateBlocked
	dirty := tc.updateDirty
	replaced := tc.updateReplaced
	var stackRetired [2]savedThemeBlock
	retired := append(stackRetired[:0], tc.retiredThemes...)

	tc.updateTheme = Theme.Nil
	tc.updateDirty = false
	tc.updateReplaced = false
	clear(tc.retiredThemes)
	tc.retiredThemes = tc.retiredThemes[:0]

	obj := Object.Instance(theme.AsObject())
	// Drain queued void mutations while both old and new themes are still blocked.
	_ = obj.SignalsBlocked()

	// 1. Complete new Theme's single EmitChanged() before attaching mounted roots.
	obj.SetSignalsBlocked(blocked)
	if dirty && !blocked {
		theme.AsResource().EmitChanged()
	}

	// 2. Rebind all registered mounted Control roots that still own this cache's Theme.
	if replaced {
		tc.rebindRoots(theme, retired)
	}

	// 3. Restore original signal-blocking states on retired Theme instances.
	for _, prev := range retired {
		if prev.theme != Theme.Nil {
			Object.Instance(prev.theme.AsObject()).SetSignalsBlocked(prev.blocked)
		}
	}
	_ = obj.SignalsBlocked()
}

func (tc *ThemeCache) replaceTheme(next Theme.Instance) {
	if tc.updateDepth > 0 {
		if tc.updateTheme != Theme.Nil {
			tc.retiredThemes = append(tc.retiredThemes, savedThemeBlock{
				theme:   tc.updateTheme,
				blocked: tc.updateBlocked,
			})
		}
		tc.updateTheme = next
		obj := Object.Instance(next.AsObject())
		tc.updateBlocked = obj.SignalsBlocked()
		obj.SetSignalsBlocked(true)
		tc.updateReplaced = true
	}
	tc.theme = next
}

func (tc *ThemeCache) hasRoot(id Object.ID) bool {
	for _, existing := range tc.roots {
		if existing == id {
			return true
		}
	}
	return false
}

func (tc *ThemeCache) attachRoot(ctrl Control.Instance) Object.ID {
	if tc == nil || ctrl == Control.Nil {
		return 0
	}
	id := Object.Instance(ctrl.AsObject()).ID()
	if id == 0 {
		return 0
	}
	if !tc.hasRoot(id) {
		tc.roots = append(tc.roots, id)
	}
	if tc.theme != Theme.Nil {
		ctrl.SetTheme(tc.theme)
	}
	return id
}

func (tc *ThemeCache) detachRoot(id Object.ID) {
	if tc == nil || id == 0 {
		return
	}
	dst := 0
	for _, existing := range tc.roots {
		if existing != id && existing.Instance() != Object.Nil {
			tc.roots[dst] = existing
			dst++
		}
	}
	clear(tc.roots[dst:])
	tc.roots = tc.roots[:dst]
}

func isManagedThemeID(curID, newID Object.ID, retired []savedThemeBlock) bool {
	if curID == 0 {
		return false
	}
	if curID == newID {
		return true
	}
	for _, prev := range retired {
		if prev.theme != Theme.Nil && Object.Instance(prev.theme.AsObject()).ID() == curID {
			return true
		}
	}
	return false
}

func liveManagedRoot(id, newID Object.ID, retired []savedThemeBlock) (Control.Instance, Object.ID, bool) {
	inst := id.Instance()
	if inst == Object.Nil {
		return Control.Nil, 0, false
	}
	ctrl, ok := Object.As[Control.Instance](inst)
	if !ok || ctrl.AsNode().IsQueuedForDeletion() {
		return Control.Nil, 0, false
	}
	curTh := ctrl.Theme()
	if curTh == Theme.Nil {
		return Control.Nil, 0, false
	}
	curID := Object.Instance(curTh.AsObject()).ID()
	if !isManagedThemeID(curID, newID, retired) {
		return Control.Nil, 0, false
	}
	return ctrl, curID, true
}

// rebindRoots prunes dead or externally reassigned roots into an isolated
// snapshot, then applies SetTheme from that snapshot so synchronous
// OnThemeChanged callbacks that mount or destroy Apps never corrupt tc.roots.
func (tc *ThemeCache) rebindRoots(th Theme.Instance, retired []savedThemeBlock) {
	if tc == nil || th == Theme.Nil || len(tc.roots) == 0 {
		return
	}
	newID := Object.Instance(th.AsObject()).ID()

	var stackSnap [8]Object.ID
	snap := stackSnap[:0]
	dst := 0
	for _, id := range tc.roots {
		if _, _, ok := liveManagedRoot(id, newID, retired); ok {
			tc.roots[dst] = id
			dst++
			snap = append(snap, id)
		}
	}
	clear(tc.roots[dst:])
	tc.roots = tc.roots[:dst]

	for _, id := range snap {
		if !tc.hasRoot(id) {
			continue
		}
		ctrl, curID, ok := liveManagedRoot(id, newID, retired)
		if !ok {
			tc.detachRoot(id)
			continue
		}
		if curID != newID {
			ctrl.SetTheme(th)
		}
	}
}
