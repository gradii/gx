package godot

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/ProjectSettings"
	"graphics.gd/classdb/Viewport"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Rect2"
	"graphics.gd/variant/Transform2D"
	"graphics.gd/variant/Vector2"
)

func fromGDRect(r Rect2.PositionSize) style.Rect {
	return style.Rect{
		Pos:  style.V2(float32(r.Position.X), float32(r.Position.Y)),
		Size: style.V2(float32(r.Size.X), float32(r.Size.Y)),
	}
}

func fromGDVec2(v Vector2.XY) style.Vec2 {
	return style.V2(float32(v.X), float32(v.Y))
}

func settingFloat32(name string) float32 {
	switch v := ProjectSettings.GetSettingWithOverride(name).(type) {
	case int64:
		return float32(v)
	case int32:
		return float32(v)
	case int:
		return float32(v)
	case float64:
		return float32(v)
	case float32:
		return v
	default:
		return 0
	}
}

// resolveViewportRect queries ctrl's live viewport rectangle, compensating for
// Godot's DisplayServerHeadless 64x64 dummy OS window by falling back to rootCtrl
// bounds or project.godot's configured display/window/size/viewport_{width,height}.
func resolveViewportRect(ctrl, rootCtrl Control.Instance) style.Rect {
	var vr style.Rect
	if ctrl != Control.Nil && ctrl.AsNode().IsInsideTree() {
		vr = fromGDRect(ctrl.AsCanvasItem().GetViewportRect())
		if vr.Size.X <= 0 || vr.Size.Y <= 0 {
			if vp := Viewport.Get(ctrl.AsNode()); vp != Viewport.Nil {
				vr = fromGDRect(vp.GetVisibleRect())
			}
		}
	}
	if vr.Size.X <= 64 && vr.Size.Y <= 64 {
		if rootCtrl != Control.Nil {
			gr := fromGDRect(rootCtrl.GetGlobalRect())
			if gr.Size.X > vr.Size.X && gr.Size.Y > vr.Size.Y {
				return gr
			}
			sz := fromGDVec2(rootCtrl.Size())
			if sz.X > vr.Size.X && sz.Y > vr.Size.Y {
				return style.Rect{Size: sz}
			}
		}
		pw := settingFloat32("display/window/size/viewport_width")
		ph := settingFloat32("display/window/size/viewport_height")
		if pw > vr.Size.X && ph > vr.Size.Y {
			return style.Rect{Size: style.V2(pw, ph)}
		}
	}
	if vr.Size.X > 0 && vr.Size.Y > 0 {
		return vr
	}
	if rootCtrl != Control.Nil {
		gr := fromGDRect(rootCtrl.GetGlobalRect())
		if gr.Size.X > 0 && gr.Size.Y > 0 {
			return gr
		}
		sz := fromGDVec2(rootCtrl.Size())
		if sz.X > 0 && sz.Y > 0 {
			return style.Rect{Size: sz}
		}
	}
	return style.Rect{}
}

// PositionPopup measures popup.GetCombinedMinimumSize() and viewport bounds
// synchronously before the first rendered frame and places popup relative to
// trigger using headless.ComputePlacement (4-edge auto-flip + margin clamping,
// zero 1-frame (0,0) flicker).
func PositionPopup(
	popup Control.Instance,
	trigger Control.Instance,
	preferred headless.Placement,
	gapPx float32,
	marginPx float32,
) headless.PlacementResult {
	if popup == Control.Nil || trigger == Control.Nil {
		return headless.PlacementResult{}
	}
	minSize := fromGDVec2(popup.GetCombinedMinimumSize())
	if minSize.X <= 0 || minSize.Y <= 0 {
		curRect := fromGDRect(popup.GetRect())
		if minSize.X <= 0 {
			minSize.X = curRect.Size.X
		}
		if minSize.Y <= 0 {
			minSize.Y = curRect.Size.Y
		}
	}
	scale := fromGDVec2(Transform2D.Scale(popup.AsCanvasItem().GetGlobalTransformWithCanvas()))
	if scale.X > 0 {
		minSize.X *= scale.X
	} else if scale.X < 0 {
		minSize.X *= -scale.X
	}
	if scale.Y > 0 {
		minSize.Y *= scale.Y
	} else if scale.Y < 0 {
		minSize.Y *= -scale.Y
	}

	trigRect := fromGDRect(trigger.GetGlobalRect())
	vpRect := resolveViewportRect(popup, Control.Nil)

	res := headless.ComputePlacement(trigRect, minSize, vpRect, preferred, gapPx, marginPx)
	popup.SetSize(Vector2.XY{})
	popup.SetGlobalPosition(Vector2.XY{
		X: Float.X(res.Pos.X),
		Y: Float.X(res.Pos.Y),
	})
	return res
}

// AttachPopupAnchor positions popup immediately and re-anchors automatically
// whenever popup's content size changes (Control.OnResized).
func AttachPopupAnchor(
	popup Control.Instance,
	trigger Control.Instance,
	preferred headless.Placement,
	gapPx float32,
	marginPx float32,
) func() {
	if popup == Control.Nil || trigger == Control.Nil {
		return func() {}
	}
	active := true
	update := func() {
		if !active || !popup.AsNode().IsInsideTree() || !trigger.AsNode().IsInsideTree() {
			return
		}
		PositionPopup(popup, trigger, preferred, gapPx, marginPx)
	}
	update()
	popup.OnResized(update)
	return func() {
		active = false
	}
}
