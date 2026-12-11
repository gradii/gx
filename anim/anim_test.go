package anim_test

import (
	"testing"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/style"
)

func TestGodotTransEaseEnumsAndSpecParser(t *testing.T) {
	// Guard 1:1 ordinal alignment with Godot 4.8 C++ Tween.TransitionType (0..11) and EaseType (0..3).
	if anim.TransLinear != 0 || anim.TransSine != 1 || anim.TransQuint != 2 ||
		anim.TransQuart != 3 || anim.TransQuad != 4 || anim.TransExpo != 5 ||
		anim.TransElastic != 6 || anim.TransCubic != 7 || anim.TransCirc != 8 ||
		anim.TransBounce != 9 || anim.TransBack != 10 || anim.TransSpring != 11 {
		t.Fatal("TransType ordinals drifted from Godot 4.8 Tween.TransitionType")
	}
	if anim.EaseIn != 0 || anim.EaseOut != 1 || anim.EaseInOut != 2 || anim.EaseOutIn != 3 {
		t.Fatal("EaseType ordinals drifted from Godot 4.8 Tween.EaseType")
	}

	dur, tr, ea, hasTr, hasEa, err := anim.ParseSpec("200ms spring")
	if err != nil || dur != 200*time.Millisecond || !hasTr || tr != anim.TransSpring || hasEa || ea != 0 {
		t.Fatalf("unexpected ParseSpec('200ms spring'): dur=%v tr=%v(%v) ea=%v(%v) err=%v", dur, tr, hasTr, ea, hasEa, err)
	}

	dur, tr, ea, hasTr, hasEa, err = anim.ParseSpec("180ms back in-out")
	if err != nil || dur != 180*time.Millisecond || !hasTr || tr != anim.TransBack || !hasEa || ea != anim.EaseInOut {
		t.Fatalf("unexpected ParseSpec('180ms back in-out'): dur=%v tr=%v ea=%v err=%v", dur, tr, ea, err)
	}

	// Explicit TransLinear (0) and EaseIn (0) must override Fade's EaseOutCubic default.
	fade := anim.Fade(150*time.Millisecond).Trans(anim.TransLinear).Ease(anim.EaseIn).Pivot(0, 1)
	gotTr, gotEa := fade.Enter.ResolveTransEase()
	if gotTr != anim.TransLinear || gotEa != anim.EaseIn {
		t.Fatalf("expected (TransLinear, EaseIn), got (%v, %v)", gotTr, gotEa)
	}
	if fade.Enter.EffectivePivot() != style.V2(0, 1) {
		t.Fatalf("expected pivot (0,1), got %v", fade.Enter.EffectivePivot())
	}
}

func TestTweenChoreographyDurationChannelsAndShakeZeroDrift(t *testing.T) {
	p := anim.Parallel(
		anim.OpacityTo(1, 100*time.Millisecond).From(float32(0)),
		anim.ScaleTo(1, 1, 180*time.Millisecond).FromVec2(style.V2(0.9, 0.9)).Trans(anim.TransBack),
	)
	if p.TotalDuration() != 180*time.Millisecond {
		t.Fatalf("parallel duration=%v, want 180ms", p.TotalDuration())
	}
	if p.Channel() != "*" {
		t.Fatalf("multi-property parallel channel=%q, want '*'", p.Channel())
	}

	seq := anim.Chain(p, anim.Interval(50*time.Millisecond), anim.ValueTo(100, 120*time.Millisecond)).Loops(2)
	if seq.SinglePassDuration() != 350*time.Millisecond || seq.TotalDuration() != 700*time.Millisecond {
		t.Fatalf("unexpected chain/loops duration: single=%v total=%v", seq.SinglePassDuration(), seq.TotalDuration())
	}

	// Nested multi-group Chain inside Parallel wraps into StepSubtween with exact max duration.
	nested := anim.Parallel(
		anim.Chain(anim.OpacityTo(0.5, 100*time.Millisecond), anim.OpacityTo(1.0, 150*time.Millisecond)),
		anim.MoveBy(20, 0, 120*time.Millisecond),
	)
	if nested.TotalDuration() != 250*time.Millisecond {
		t.Fatalf("nested parallel(chain, step) duration=%v, want 250ms", nested.TotalDuration())
	}

	// Shake must use exact power-of-two relative displacements summing to 0.0.
	shake := anim.Shake(12, 250*time.Millisecond)
	if shake.TotalDuration() != 250*time.Millisecond || shake.Channel() != "position" {
		t.Fatalf("unexpected shake metadata: dur=%v ch=%q", shake.TotalDuration(), shake.Channel())
	}
	var netX, netY float32
	for _, s := range shake.Steps() {
		if !s.Relative {
			t.Fatal("expected all Shake steps to be relative")
		}
		netX += s.Vec2To.X
		netY += s.Vec2To.Y
	}
	if netX != 0 || netY != 0 {
		t.Fatalf("Shake drifted by (%v, %v), want exact (0, 0)", netX, netY)
	}
}
