package godot

import (
	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/AspectRatioContainer"
	"graphics.gd/classdb/ColorRect"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/PropertyTweener"
	"graphics.gd/classdb/Range"
	"graphics.gd/classdb/ScrollContainer"
	"graphics.gd/classdb/SplitContainer"
	"graphics.gd/classdb/Tween"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Object"
	"graphics.gd/variant/Vector2"
)

func toGDTransEase(tr anim.TransType, ea anim.EaseType) (Tween.TransitionType, Tween.EaseType) {
	return Tween.TransitionType(tr), Tween.EaseType(ea)
}

func (s *nodeSlot) preemptChannelTweens(ch string) {
	if len(s.propTweens) == 0 {
		return
	}
	kept := s.propTweens[:0]
	for _, ent := range s.propTweens {
		if ch == "*" || ent.channel == "*" || ent.channel == ch {
			if ent.cancel != nil {
				ent.cancel()
			}
			continue
		}
		kept = append(kept, ent)
	}
	s.propTweens = kept
}

func (s *nodeSlot) removeTweenSeq(seq uint64) {
	for i := range s.propTweens {
		if s.propTweens[i].seq == seq {
			s.propTweens = append(s.propTweens[:i], s.propTweens[i+1:]...)
			return
		}
	}
}

func (s *nodeSlot) killAllTweens() {
	if len(s.propTweens) > 0 {
		entries := s.propTweens
		s.propTweens = nil
		for _, ent := range entries {
			if ent.cancel != nil {
				ent.cancel()
			}
		}
	}
	if len(s.extTweens) > 0 {
		exts := s.extTweens
		s.extTweens = nil
		for _, tw := range exts {
			if tw != Tween.Nil && tw.IsValid() {
				tw.Kill()
			}
		}
	}
}

// CreateTween creates a native Godot 4.8 C++ Tween.Instance bound to handle's live Node
// (automatically killed if the node unmounts while the Tween is still running).
// Use this escape hatch for custom shader parameter uniforms or advanced CallbackTweeners.
func CreateTween(h *Host, handle runtime.NodeHandle) (Tween.Instance, bool) {
	if h == nil || handle == nil {
		return Tween.Nil, false
	}
	s := h.resolveSlot(handle.NodeID())
	if s == nil || s.node == Node.Nil || !s.node.IsInsideTree() {
		return Tween.Nil, false
	}
	tw := s.node.CreateTween()
	if tw == Tween.Nil {
		return Tween.Nil, false
	}
	kept := s.extTweens[:0]
	for _, prev := range s.extTweens {
		if prev != Tween.Nil && prev.IsValid() {
			kept = append(kept, prev)
		}
	}
	s.extTweens = append(kept, tw)
	return tw, true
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

	transType, easeType := toGDTransEase(spec.ResolveTransEase())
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
		if dir == anim.Enter {
			ci.SetModulate(fromMod)
			pt := PropertyTweener.Make(tw, obj, "modulate:a", Float.X(1.0), durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		} else {
			pt := PropertyTweener.Make(tw, obj, "modulate:a", Float.X(spec.FromOpacity), durSec)
			if delaySec > 0 {
				pt.SetDelay(delaySec)
			}
		}
	}

	if (spec.Mask & anim.EffectScale) != 0 {
		piv := spec.EffectivePivot()
		ctrl.SetPivotOffsetRatio(Vector2.XY{X: Float.X(piv.X), Y: Float.X(piv.Y)})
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

func runNodePropTween(node Node.Instance, ctrl Control.Instance, preservePivot bool, spec anim.Tween, onDone func()) func() {
	if node == Node.Nil || spec.IsZero() {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	if !node.IsInsideTree() || (!spec.IsInfinite() && spec.TotalDuration() <= 0) {
		applyTweenFinalGD(node, ctrl, preservePivot, spec)
		if onDone != nil {
			onDone()
		}
		return func() {}
	}

	tw := node.CreateTween()
	if tw == Tween.Nil {
		applyTweenFinalGD(node, ctrl, preservePivot, spec)
		if onDone != nil {
			onDone()
		}
		return func() {}
	}

	tw.Stop()
	var subTweens []Tween.Instance
	if !compileTweenStepsGD(tw, node, ctrl, preservePivot, spec.Steps(), &subTweens) {
		tw.Kill()
		applyTweenFinalGD(node, ctrl, preservePivot, spec)
		if onDone != nil {
			onDone()
		}
		return func() {}
	}

	loops := spec.LoopCount()
	if loops < 0 {
		tw.SetLoops()
	} else if loops > 1 {
		tw.MoreArgs().SetLoops(loops)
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
		for _, sub := range subTweens {
			if sub != Tween.Nil && sub.IsValid() {
				sub.Kill()
			}
		}
		if tw != Tween.Nil && tw.IsValid() {
			tw.Kill()
		}
	}
}

func compileTweenStepsGD(tw Tween.Instance, node Node.Instance, ctrl Control.Instance, preservePivot bool, steps []anim.Step, subTweens *[]Tween.Instance) bool {
	emitted := false
	obj := node.AsObject()
	for i := range steps {
		s := &steps[i]
		if i > 0 && s.ParallelWithPrev {
			tw.Parallel()
		}
		switch s.Kind {
		case anim.StepInterval:
			dur := s.Duration.Seconds()
			if dur < 0 {
				dur = 0
			}
			tw.TweenInterval(Float.X(dur))
			emitted = true

		case anim.StepSubtween:
			sub := node.CreateTween()
			if sub == Tween.Nil {
				continue
			}
			// Per Godot 4.8 docs, never call Stop() on a subtween or the parent Tween stalls.
			if compileTweenStepsGD(sub, node, ctrl, preservePivot, s.Sub.Steps(), subTweens) {
				*subTweens = append(*subTweens, sub)
				tw.TweenSubtween(sub)
				emitted = true
			} else {
				sub.Kill()
			}

		case anim.StepProperty:
			if s.HasPivot && !preservePivot && ctrl != Control.Nil {
				ctrl.SetPivotOffsetRatio(Vector2.XY{X: Float.X(s.PivotRatio.X), Y: Float.X(s.PivotRatio.Y)})
			}
			propPath := s.Target.PropertyPath(s.Path)
			if propPath == "" {
				continue
			}
			finalVal, fromVal := stepVariantsGD(s)
			dur := s.Duration.Seconds()
			if dur < 0 {
				dur = 0
			}
			pt := PropertyTweener.Make(tw, obj, propPath, finalVal, Float.X(dur))
			if pt == PropertyTweener.Nil {
				continue
			}
			tr, ea := toGDTransEase(s.EffectiveTransEase())
			pt.SetTrans(tr)
			pt.SetEase(ea)
			if s.Delay > 0 {
				pt.SetDelay(Float.X(s.Delay.Seconds()))
			}
			if s.Relative {
				pt.AsRelative()
			}
			if s.HasFrom {
				pt.From(fromVal)
			}
			emitted = true
		}
	}
	return emitted
}

func toGDCustomVariant(v any) any {
	switch x := v.(type) {
	case float32:
		return Float.X(x)
	case float64:
		return Float.X(x)
	case style.Vec2:
		return Vector2.XY{X: Float.X(x.X), Y: Float.X(x.Y)}
	case style.RGBA:
		return toGDColor(x)
	default:
		return v
	}
}

func stepVariantsGD(s *anim.Step) (finalVal, fromVal any) {
	switch s.Target {
	case anim.TargetOpacity, anim.TargetRotationDeg, anim.TargetMinWidth, anim.TargetMinHeight, anim.TargetValue, anim.TargetRatio:
		return Float.X(s.FloatTo), Float.X(s.FloatFrom)
	case anim.TargetModulate, anim.TargetColor:
		return toGDColor(s.ColorTo), toGDColor(s.ColorFrom)
	case anim.TargetScale, anim.TargetPosition, anim.TargetSize, anim.TargetMinSize:
		return Vector2.XY{X: Float.X(s.Vec2To.X), Y: Float.X(s.Vec2To.Y)},
			Vector2.XY{X: Float.X(s.Vec2From.X), Y: Float.X(s.Vec2From.Y)}
	case anim.TargetSplitOffset, anim.TargetScrollX, anim.TargetScrollY:
		return s.IntTo, s.IntFrom
	default:
		return toGDCustomVariant(s.RawTo), toGDCustomVariant(s.RawFrom)
	}
}

func applyTweenFinalGD(node Node.Instance, ctrl Control.Instance, preservePivot bool, spec anim.Tween) {
	for _, s := range spec.Steps() {
		switch s.Kind {
		case anim.StepSubtween:
			applyTweenFinalGD(node, ctrl, preservePivot, s.Sub)
		case anim.StepProperty:
			if s.HasPivot && !preservePivot && ctrl != Control.Nil {
				ctrl.SetPivotOffsetRatio(Vector2.XY{X: Float.X(s.PivotRatio.X), Y: Float.X(s.PivotRatio.Y)})
			}
			switch s.Target {
			case anim.TargetOpacity:
				if ctrl != Control.Nil {
					ci := ctrl.AsCanvasItem()
					m := ci.Modulate()
					if s.Relative {
						m.A += Float.X(s.FloatTo)
					} else {
						m.A = Float.X(s.FloatTo)
					}
					ci.SetModulate(m)
				}
			case anim.TargetModulate:
				if ctrl != Control.Nil {
					ctrl.AsCanvasItem().SetModulate(toGDColor(s.ColorTo))
				}
			case anim.TargetColor:
				if cr, ok := Object.As[ColorRect.Instance](node); ok {
					cr.SetColor(toGDColor(s.ColorTo))
				}
			case anim.TargetScale:
				if ctrl != Control.Nil {
					v := Vector2.XY{X: Float.X(s.Vec2To.X), Y: Float.X(s.Vec2To.Y)}
					if s.Relative {
						cur := ctrl.Scale()
						v.X += cur.X
						v.Y += cur.Y
					}
					ctrl.SetScale(v)
				}
			case anim.TargetPosition:
				if ctrl != Control.Nil {
					v := Vector2.XY{X: Float.X(s.Vec2To.X), Y: Float.X(s.Vec2To.Y)}
					if s.Relative {
						cur := ctrl.Position()
						v.X += cur.X
						v.Y += cur.Y
					}
					ctrl.SetPosition(v)
				}
			case anim.TargetSize:
				if ctrl != Control.Nil {
					v := Vector2.XY{X: Float.X(s.Vec2To.X), Y: Float.X(s.Vec2To.Y)}
					if s.Relative {
						cur := ctrl.Size()
						v.X += cur.X
						v.Y += cur.Y
					}
					ctrl.SetSize(v)
				}
			case anim.TargetRotationDeg:
				if ctrl != Control.Nil {
					deg := Float.X(s.FloatTo)
					if s.Relative {
						deg += ctrl.RotationDegrees()
					}
					ctrl.SetRotationDegrees(deg)
				}
			case anim.TargetMinSize:
				if ctrl != Control.Nil {
					ctrl.SetCustomMinimumSize(Vector2.XY{X: Float.X(s.Vec2To.X), Y: Float.X(s.Vec2To.Y)})
				}
			case anim.TargetMinWidth:
				if ctrl != Control.Nil {
					cur := ctrl.CustomMinimumSize()
					cur.X = Float.X(s.FloatTo)
					ctrl.SetCustomMinimumSize(cur)
				}
			case anim.TargetMinHeight:
				if ctrl != Control.Nil {
					cur := ctrl.CustomMinimumSize()
					cur.Y = Float.X(s.FloatTo)
					ctrl.SetCustomMinimumSize(cur)
				}
			case anim.TargetValue:
				if rg, ok := Object.As[Range.Instance](node); ok {
					rg.SetValueNoSignal(Float.X(s.FloatTo))
				}
			case anim.TargetRatio:
				if ar, ok := Object.As[AspectRatioContainer.Instance](node); ok && s.FloatTo > 0 {
					ar.SetRatio(Float.X(s.FloatTo))
				}
			case anim.TargetSplitOffset:
				if sp, ok := Object.As[SplitContainer.Instance](node); ok {
					sp.SetSplitOffset(s.IntTo)
				}
			case anim.TargetScrollX:
				if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
					sc.SetScrollHorizontal(s.IntTo)
				}
			case anim.TargetScrollY:
				if sc, ok := Object.As[ScrollContainer.Instance](node); ok {
					sc.SetScrollVertical(s.IntTo)
				}
			case anim.TargetRawProperty:
				if s.Path != "" {
					Object.Call(node, "set_indexed", s.Path, toGDCustomVariant(s.RawTo))
				}
			}
		}
	}
}
