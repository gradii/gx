package godot

import (
	"github.com/gradii/gx/anim"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/PropertyTweener"
	"graphics.gd/classdb/Tween"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Vector2"
)

func toGDTweenCurve(c anim.Curve) (Tween.TransitionType, Tween.EaseType) {
	switch c {
	case anim.EaseInQuad:
		return Tween.TransQuad, Tween.EaseIn
	case anim.EaseOutQuad:
		return Tween.TransQuad, Tween.EaseOut
	case anim.EaseInOutQuad:
		return Tween.TransQuad, Tween.EaseInOut
	case anim.EaseOutCubic:
		return Tween.TransCubic, Tween.EaseOut
	case anim.EaseInOutCubic:
		return Tween.TransCubic, Tween.EaseInOut
	case anim.EaseOutQuart:
		return Tween.TransQuart, Tween.EaseOut
	case anim.EaseOutBack:
		return Tween.TransBack, Tween.EaseOut
	default:
		return Tween.TransLinear, Tween.EaseInOut
	}
}

// runControlTween executes an Enter or Leave TransitionSpec on ctrl entirely in
// Godot's C++ SceneTree Tween loop (0 per-frame CGo ticks) and returns a safe
// cancel callback calling tween.Kill() on interruption or early teardown.
func runControlTween(ctrl Control.Instance, dir anim.Direction, spec anim.TransitionSpec, onDone func()) func() {
	if ctrl == Control.Nil || spec.IsZero() || !ctrl.AsNode().IsInsideTree() {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}

	tw := ctrl.AsNode().CreateTween()
	if tw == Tween.Nil {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}

	transType, easeType := toGDTweenCurve(spec.Curve)
	tw.Stop()
	tw.MoreArgs().SetParallel(true)
	tw.SetTrans(transType)
	tw.SetEase(easeType)

	durSec := Float.X(spec.Duration.Seconds())
	delaySec := Float.X(spec.Delay.Seconds())
	obj := ctrl.AsObject()
	ci := ctrl.AsCanvasItem()

	if (spec.Mask & anim.EffectFade) != 0 {
		baseMod := ci.Modulate()
		fromMod := Color.RGBA{R: baseMod.R, G: baseMod.G, B: baseMod.B, A: Float.X(spec.FromOpacity)}
		fullMod := Color.RGBA{R: baseMod.R, G: baseMod.G, B: baseMod.B, A: 1.0}
		if dir == anim.Enter {
			ci.SetModulate(fromMod)
			pt := PropertyTweener.Make(tw, obj, "modulate:a", Float.X(1.0), durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		} else {
			_ = fullMod
			pt := PropertyTweener.Make(tw, obj, "modulate:a", Float.X(spec.FromOpacity), durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		}
	}

	if (spec.Mask & anim.EffectScale) != 0 {
		ctrl.SetPivotOffsetRatio(Vector2.XY{X: 0.5, Y: 0.5})
		fromVec := Vector2.XY{X: Float.X(spec.FromScale.X), Y: Float.X(spec.FromScale.Y)}
		oneVec := Vector2.XY{X: 1.0, Y: 1.0}
		if dir == anim.Enter {
			ctrl.SetScale(fromVec)
			pt := PropertyTweener.Make(tw, obj, "scale", oneVec, durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		} else {
			pt := PropertyTweener.Make(tw, obj, "scale", fromVec, durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		}
	}

	if (spec.Mask & anim.EffectSlide) != 0 {
		basePos := ctrl.Position()
		offPos := Vector2.XY{
			X: basePos.X + Float.X(spec.SlideOffset.X),
			Y: basePos.Y + Float.X(spec.SlideOffset.Y),
		}
		if dir == anim.Enter {
			ctrl.SetPosition(offPos)
			pt := PropertyTweener.Make(tw, obj, "position", basePos, durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		} else {
			pt := PropertyTweener.Make(tw, obj, "position", offPos, durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		}
	}

	finished := false
	tw.OnFinished(func() {
		if finished {
			return
		}
		finished = true
		if onDone != nil {
			onDone()
		}
	})
	tw.Play()

	return func() {
		if finished {
			return
		}
		finished = true
		if tw != Tween.Nil && tw.IsValid() {
			tw.Kill()
		}
	}
}
