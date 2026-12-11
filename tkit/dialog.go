package tkit

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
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
	overlayRef  *headless.OverlayRef
	dialogRef   runtime.Ref[runtime.ControlHandle]
	closeBtnRef runtime.Ref[runtime.ControlHandle]
	popOverlay  func()
}

func (u *TDialog) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.overlays = headless.OverlayToken.Inject(c)
	parentOv, _ := headless.OverlayRefToken.TryInject(c)
	u.overlayRef = headless.NewDeclarativeOverlayRef(u.dismiss, u.Open.Get)
	u.overlayRef.SetParent(parentOv)
	DialogToken.Provide(c, u.dismiss)
	headless.OverlayRefToken.Provide(c, u.overlayRef)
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
			ev.Consume()
		}
	case "Escape":
		if u.overlays != nil {
			if u.overlays.HandleEscape() {
				ev.Consume()
			}
			return
		}
		if u.CloseOnEsc.Get() {
			ev.Consume()
			u.dismiss()
		}
	}
}

func (u *TDialog) resolveRestoreFocus(host runtime.Host, dialogID runtime.NodeID, dialogFocusables []runtime.Focusable) runtime.Focusable {
	if u.RestoreFocus.IsSet() {
		if rf := u.RestoreFocus.Get(); rf != nil {
			return rf
		}
	}
	if fq, ok := host.(hostFocusedQuery); ok {
		if fid := fq.FocusedID(); fid != 0 && fid != dialogID {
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
	var dialogID runtime.NodeID
	if h, ok := u.dialogRef.Get(); ok && h != nil {
		dialogID = h.NodeID()
	}
	focusablesFn := func() []runtime.Focusable {
		if dialogID == 0 {
			return nil
		}
		return host.FocusablesIn(dialogID)
	}
	list := focusablesFn()
	restore := u.resolveRestoreFocus(host, dialogID, list)
	u.popOverlay = u.overlays.Push(headless.OverlayEntry{
		Kind:           "modal",
		Ref:            u.overlayRef,
		ContainerID:    dialogID,
		CloseOnEsc:     u.CloseOnEsc.Get(),
		CloseOnOutside: u.CloseOnBackdrop.Get(),
		TrapFocus:      true,
		OnDismiss:      u.dismiss,
		FocusablesFn:   focusablesFn,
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
	if !alreadyFocusedInside && dialogID != 0 {
		if initTarget := host.InitialFocusIn(dialogID); initTarget != nil {
			initTarget.Focus()
		}
	}
}

// dialogMountSync is a zero-node helper mounted as the last child of TDialog's
// portaled Panel so all slotted focusable controls are mounted before pushing
// the modal OverlayEntry and resolving InitialFocusIn / RestoreFocus.
type dialogMountSync struct {
	Dialog *TDialog
}

func (d dialogMountSync) Mount(m *runtime.Assembler) {
	if d.Dialog == nil {
		return
	}
	host := m.Host()
	m.Runtime().UntrackDo(func() {
		d.Dialog.onPortalMount(host)
	})
	m.OnDestroy(d.Dialog.clearOverlay)
}
