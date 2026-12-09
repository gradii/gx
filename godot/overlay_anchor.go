package godot

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/Control"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Rect2"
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
	curRect := fromGDRect(popup.GetRect())
	if curRect.Size.X > minSize.X {
		minSize.X = curRect.Size.X
	}
	if curRect.Size.Y > minSize.Y {
		minSize.Y = curRect.Size.Y
	}

	trigRect := fromGDRect(trigger.GetGlobalRect())
	vpRect := fromGDRect(popup.AsCanvasItem().GetViewportRect())

	res := headless.ComputePlacement(trigRect, minSize, vpRect, preferred, gapPx, marginPx)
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
