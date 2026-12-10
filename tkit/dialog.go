package tkit

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// DialogToken exposes close capability to any descendant inside a TDialog (even inside slots).
var DialogToken = runtime.NewToken[func()]("tkit.DialogClose")

type hostFocusedQuery interface {
	FocusedID() runtime.NodeID
}

type tDialogState struct {
	srt         *signals.Runtime
	overlays    *headless.OverlayStack
	focusScope  *ui.FocusScope
	dialogRef   runtime.Ref[runtime.ControlHandle]
	closeBtnRef runtime.Ref[runtime.ControlHandle]
	popOverlay  func()
}

func (u *TDialog) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	u.focusScope = ui.NewFocusScope(u.onKeyDown)
	DialogToken.Provide(c, u.dismiss)
	ui.FocusScopeToken.Provide(c, u.focusScope)
	c.OnDestroy(u.clearOverlay)
}

func (u *TDialog) dismiss() {
	u.Open.Set(u.srt, false)
}

func (u *TDialog) clearOverlay() {
	if u.popOverlay != nil {
		fn := u.popOverlay
		u.popOverlay = nil
		fn()
	}
}

func (u *TDialog) onKeyDown(ev schema.KeyEvent) {
	switch ev.Key {
	case "Tab":
		if u.overlays != nil && u.overlays.HandleTab(ev.Shift) {
			return
		}
		u.cycleFocusDirect(ev.Shift)
	case "Escape":
		if u.overlays != nil {
			u.overlays.HandleEscape()
			return
		}
		if u.CloseOnEsc.Get() {
			u.dismiss()
		}
	}
}

func (u *TDialog) cycleFocusDirect(shift bool) {
	list := u.focusScope.Focusables()
	n := len(list)
	if n == 0 {
		return
	}
	cur := -1
	for i, f := range list {
		if f != nil && f.HasFocus() {
			cur = i
			break
		}
	}
	var next int
	if cur < 0 {
		if shift {
			next = n - 1
		} else {
			next = 0
		}
	} else if shift {
		next = (cur - 1 + n) % n
	} else {
		next = (cur + 1) % n
	}
	if list[next] != nil {
		list[next].Focus()
	}
}

func (u *TDialog) resolveRestoreFocus(host runtime.Host, dialogFocusables []runtime.Focusable) runtime.Focusable {
	if u.RestoreFocus.IsSet() {
		if rf := u.RestoreFocus.Get(); rf != nil {
			return rf
		}
	}
	if fq, ok := host.(hostFocusedQuery); ok {
		if fid := fq.FocusedID(); fid != 0 {
			inside := false
			for _, f := range dialogFocusables {
				if f != nil && f.NodeID() == fid {
					inside = true
					break
				}
			}
			if !inside {
				return runtime.NewControlHandle(host, fid)
			}
		}
	}
	return nil
}

func (u *TDialog) onPortalMount(host runtime.Host) {
	if u.popOverlay != nil {
		return
	}
	list := u.focusScope.Focusables()
	restore := u.resolveRestoreFocus(host, list)
	u.popOverlay = u.overlays.Push(headless.OverlayEntry{
		Kind:           "modal",
		CloseOnEsc:     u.CloseOnEsc.Get(),
		CloseOnOutside: u.CloseOnBackdrop.Get(),
		TrapFocus:      true,
		OnDismiss:      u.dismiss,
		Focusables:     list,
		FocusablesFn:   u.focusScope.Focusables,
		RestoreFocus:   restore,
		BoundsFn: func() style.Rect {
			if h, ok := u.dialogRef.Get(); ok {
				return h.GlobalRect()
			}
			return style.Rect{}
		},
	})
	alreadyFocusedInside := false
	for _, f := range list {
		if f != nil && f.HasFocus() {
			alreadyFocusedInside = true
			break
		}
	}
	if !alreadyFocusedInside && len(list) > 0 && list[0] != nil {
		list[0].Focus()
	}
}

// dialogMountSync is a zero-node helper mounted as the last child of TDialog's
// portaled Panel so all slotted focusable controls are registered before pushing
// the modal OverlayEntry and capturing RestoreFocus.
type dialogMountSync struct {
	Dialog *TDialog
}

func (d dialogMountSync) Mount(m *runtime.Assembler) {
	if d.Dialog == nil {
		return
	}
	var head runtime.BlockHead
	ctx, fin := m.InitAOTBlock(&head, runtime.CompMeta{Kind: "DialogSync"}, nil)
	d.Dialog.onPortalMount(m.Host())
	ctx.OnDestroy(d.Dialog.clearOverlay)
	fin()
}

func falseIn() runtime.In[bool] {
	return runtime.In[bool]{}
}

func trackFocus(m *runtime.Assembler, disabled runtime.In[bool]) *runtime.Ref[runtime.ControlHandle] {
	return ui.TrackFocus(m, disabled)
}

func trackFocusRef(m *runtime.Assembler, ref *runtime.Ref[runtime.ControlHandle], disabled runtime.In[bool]) *runtime.Ref[runtime.ControlHandle] {
	return ui.TrackFocusRef(m, ref, disabled)
}
