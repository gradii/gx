// Package anim defines declarative easing curves and two-phase Enter/Leave
// transition specifications executed by host backends (Godot C++ Tween or
// gxtest FakeClock).
package anim

import (
	"math"
	"time"

	"github.com/gradii/gx/style"
)

// Direction indicates whether a transition is mounting (Enter) or unmounting (Leave).
type Direction uint8

const (
	Enter Direction = iota
	Leave
)

// Curve enumerates built-in easing curves aligned with Godot Tween TransitionType/EaseType.
type Curve uint8

const (
	Linear Curve = iota
	EaseInQuad
	EaseOutQuad
	EaseInOutQuad
	EaseOutCubic
	EaseInOutCubic
	EaseOutQuart
	EaseOutBack
)

// Eval evaluates curve at normalized progress t in [0, 1].
func (c Curve) Eval(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	switch c {
	case EaseInQuad:
		return t * t
	case EaseOutQuad:
		return 1 - (1-t)*(1-t)
	case EaseInOutQuad:
		if t < 0.5 {
			return 2 * t * t
		}
		return 1 - math.Pow(-2*t+2, 2)/2
	case EaseOutCubic:
		return 1 - math.Pow(1-t, 3)
	case EaseInOutCubic:
		if t < 0.5 {
			return 4 * t * t * t
		}
		return 1 - math.Pow(-2*t+2, 3)/2
	case EaseOutQuart:
		return 1 - math.Pow(1-t, 4)
	case EaseOutBack:
		const c1 = 1.70158
		const c3 = c1 + 1
		return 1 + c3*math.Pow(t-1, 3) + c1*math.Pow(t-1, 2)
	default:
		return t
	}
}

// EffectMask identifies which visual channels a TransitionSpec animates.
type EffectMask uint8

const (
	EffectFade EffectMask = 1 << iota
	EffectScale
	EffectSlide
)

// TransitionSpec describes a single directional transition (Enter or Leave).
type TransitionSpec struct {
	Mask        EffectMask
	Duration    time.Duration
	Delay       time.Duration
	Curve       Curve
	FromOpacity float32
	FromScale   style.Vec2
	SlideOffset style.Vec2
}

// IsZero reports whether no transition animation is configured.
func (s TransitionSpec) IsZero() bool {
	return s.Mask == 0 || s.Duration <= 0
}

// TotalDuration returns Delay + Duration.
func (s TransitionSpec) TotalDuration() time.Duration {
	if s.IsZero() {
		return 0
	}
	return s.Delay + s.Duration
}

// Transition pairs symmetric or asymmetric Enter and Leave transition specs.
type Transition struct {
	Enter TransitionSpec
	Leave TransitionSpec
}

// IsZero reports whether neither Enter nor Leave has an active transition.
func (t Transition) IsZero() bool {
	return t.Enter.IsZero() && t.Leave.IsZero()
}

// Fade creates a symmetric fade-in / fade-out transition over d.
func Fade(d time.Duration) Transition {
	spec := TransitionSpec{
		Mask:        EffectFade,
		Duration:    d,
		Curve:       EaseOutCubic,
		FromOpacity: 0,
		FromScale:   style.V2(1, 1),
	}
	return Transition{Enter: spec, Leave: spec}
}

// Scale creates a symmetric pop/scale + fade transition from initialScale (e.g. 0.95).
func Scale(d time.Duration, initialScale float32) Transition {
	spec := TransitionSpec{
		Mask:        EffectFade | EffectScale,
		Duration:    d,
		Curve:       EaseOutCubic,
		FromOpacity: 0,
		FromScale:   style.V2(initialScale, initialScale),
	}
	return Transition{Enter: spec, Leave: spec}
}

// Slide creates a symmetric slide + fade transition offset by (dx, dy) pixels.
func Slide(d time.Duration, dx, dy float32) Transition {
	spec := TransitionSpec{
		Mask:        EffectFade | EffectSlide,
		Duration:    d,
		Curve:       EaseOutQuart,
		FromOpacity: 0,
		FromScale:   style.V2(1, 1),
		SlideOffset: style.V2(dx, dy),
	}
	return Transition{Enter: spec, Leave: spec}
}

// Asymmetric constructs a Transition with distinct Enter and Leave specs.
func Asymmetric(enter, leave TransitionSpec) Transition {
	return Transition{Enter: enter, Leave: leave}
}

// WithCurve overrides the easing curve on both Enter and Leave.
func (t Transition) WithCurve(c Curve) Transition {
	if !t.Enter.IsZero() {
		t.Enter.Curve = c
	}
	if !t.Leave.IsZero() {
		t.Leave.Curve = c
	}
	return t
}
