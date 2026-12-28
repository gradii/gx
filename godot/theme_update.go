package godot

import (
	"graphics.gd/classdb/Theme"
	"graphics.gd/variant/Object"
)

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
		obj.SetSignalsBlocked(true)
	}
	tc.updateDepth++
}

// EndUpdate restores signal delivery and emits one changed notification when
// cached styles actually changed. Pair it with defer to restore state on panic.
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
	theme, blocked, dirty := tc.updateTheme, tc.updateBlocked, tc.updateDirty
	tc.updateTheme = Theme.Nil
	tc.updateDirty = false
	obj := Object.Instance(theme.AsObject())
	obj.SetSignalsBlocked(blocked)
	if dirty && !blocked {
		theme.AsResource().EmitChanged()
	}
	// Drain graphics.gd's queued void calls before returning to external writers.
	_ = obj.SignalsBlocked()
}

func (tc *ThemeCache) replaceTheme(next Theme.Instance) {
	if tc.updateDepth > 0 {
		Object.Instance(tc.updateTheme.AsObject()).SetSignalsBlocked(tc.updateBlocked)
		tc.updateTheme = next
		obj := Object.Instance(next.AsObject())
		tc.updateBlocked = obj.SignalsBlocked()
		obj.SetSignalsBlocked(true)
	}
	tc.theme = next
}
