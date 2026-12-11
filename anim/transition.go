// Package anim defines 1:1 Godot 4.8 C++ Tween descriptors and two-phase
// Enter/Leave transition specifications with zero Go-side curve interpolation math.
package anim

import (
	"fmt"
	"strings"
	"time"

	"github.com/gradii/gx/style"
)

// Direction indicates whether a transition is mounting (Enter) or unmounting (Leave).
type Direction uint8

const (
	Enter Direction = iota
	Leave
)

// TransType mirrors Godot 4.8 Tween.TransitionType (0..11) 1:1.
type TransType uint8

const (
	TransLinear  TransType = 0
	TransSine    TransType = 1
	TransQuint   TransType = 2
	TransQuart   TransType = 3
	TransQuad    TransType = 4
	TransExpo    TransType = 5
	TransElastic TransType = 6
	TransCubic   TransType = 7
	TransCirc    TransType = 8
	TransBounce  TransType = 9
	TransBack    TransType = 10
	TransSpring  TransType = 11
)

// ParseTransName parses a shorthand transition name (e.g. "spring", "cubic", "back").
func ParseTransName(name string) (TransType, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "linear":
		return TransLinear, true
	case "sine":
		return TransSine, true
	case "quint":
		return TransQuint, true
	case "quart":
		return TransQuart, true
	case "quad":
		return TransQuad, true
	case "expo":
		return TransExpo, true
	case "elastic":
		return TransElastic, true
	case "cubic":
		return TransCubic, true
	case "circ":
		return TransCirc, true
	case "bounce":
		return TransBounce, true
	case "back":
		return TransBack, true
	case "spring":
		return TransSpring, true
	default:
		return 0, false
	}
}

// EaseType mirrors Godot 4.8 Tween.EaseType (0..3) 1:1.
type EaseType uint8

const (
	EaseIn    EaseType = 0
	EaseOut   EaseType = 1
	EaseInOut EaseType = 2
	EaseOutIn EaseType = 3
)

// ParseEaseName parses a shorthand ease name (e.g. "in", "out", "in-out", "out-in").
func ParseEaseName(name string) (EaseType, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "in", "ease-in", "easein":
		return EaseIn, true
	case "out", "ease-out", "easeout":
		return EaseOut, true
	case "in-out", "inout", "ease-in-out", "easeinout":
		return EaseInOut, true
	case "out-in", "outin", "ease-out-in", "easeoutin":
		return EaseOutIn, true
	default:
		return 0, false
	}
}

// ParseSpec parses a .gx transition or tween timing shorthand such as:
//   - "150ms"
//   - "200ms spring"
//   - "250ms cubic out"
//   - "180ms ease-in-out"
func ParseSpec(raw string) (dur time.Duration, trans TransType, ease EaseType, hasTrans bool, hasEase bool, err error) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return 0, 0, 0, false, false, fmt.Errorf("empty animation timing spec")
	}
	dur, err = time.ParseDuration(fields[0])
	if err != nil {
		return 0, 0, 0, false, false, fmt.Errorf("invalid duration %q: %w", fields[0], err)
	}
	if dur < 0 {
		return 0, 0, 0, false, false, fmt.Errorf("negative duration %q", fields[0])
	}
	if len(fields) >= 2 {
		if tr, ok := ParseTransName(fields[1]); ok {
			trans = tr
			hasTrans = true
		} else if ea, ok := ParseEaseName(fields[1]); ok && len(fields) == 2 {
			ease = ea
			hasEase = true
			return dur, trans, ease, hasTrans, hasEase, nil
		} else {
			return 0, 0, 0, false, false, fmt.Errorf("unknown transition type %q", fields[1])
		}
	}
	if len(fields) >= 3 {
		ea, ok := ParseEaseName(fields[2])
		if !ok {
			return 0, 0, 0, false, false, fmt.Errorf("unknown ease type %q", fields[2])
		}
		ease = ea
		hasEase = true
	}
	if len(fields) > 3 {
		return 0, 0, 0, false, false, fmt.Errorf("unexpected extra tokens in %q", raw)
	}
	return dur, trans, ease, hasTrans, hasEase, nil
}

// Curve retains shorthand curve presets mapped 1:1 to Godot (TransType, EaseType).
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

// Resolve maps a legacy Curve preset directly to Godot (TransType, EaseType).
func (c Curve) Resolve() (TransType, EaseType) {
	switch c {
	case EaseInQuad:
		return TransQuad, EaseIn
	case EaseOutQuad:
		return TransQuad, EaseOut
	case EaseInOutQuad:
		return TransQuad, EaseInOut
	case EaseOutCubic:
		return TransCubic, EaseOut
	case EaseInOutCubic:
		return TransCubic, EaseInOut
	case EaseOutQuart:
		return TransQuart, EaseOut
	case EaseOutBack:
		return TransBack, EaseOut
	default:
		return TransLinear, EaseInOut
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
	Curve       Curve
	Trans       TransType
	Ease        EaseType
	HasTrans    bool
	HasEase     bool
	HasPivot    bool
	Duration    time.Duration
	Delay       time.Duration
	FromOpacity float32
	FromScale   style.Vec2
	SlideOffset style.Vec2
	PivotRatio  style.Vec2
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

// ResolveTransEase returns the effective Godot (TransType, EaseType) for s.
func (s TransitionSpec) ResolveTransEase() (TransType, EaseType) {
	tr, ea := s.Curve.Resolve()
	if s.HasTrans {
		tr = s.Trans
	}
	if s.HasEase {
		ea = s.Ease
	}
	return tr, ea
}

// EffectivePivot returns the normalized scale pivot ratio (defaulting to center (0.5, 0.5)).
func (s TransitionSpec) EffectivePivot() style.Vec2 {
	if s.HasPivot {
		return s.PivotRatio
	}
	return style.V2(0.5, 0.5)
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

// WithCurve overrides the easing curve preset on both Enter and Leave.
func (t Transition) WithCurve(c Curve) Transition {
	if !t.Enter.IsZero() {
		t.Enter.Curve = c
		t.Enter.HasTrans = false
		t.Enter.HasEase = false
	}
	if !t.Leave.IsZero() {
		t.Leave.Curve = c
		t.Leave.HasTrans = false
		t.Leave.HasEase = false
	}
	return t
}

// Trans overrides the Godot TransitionType on both Enter and Leave.
func (t Transition) Trans(tr TransType) Transition {
	if !t.Enter.IsZero() {
		t.Enter.Trans = tr
		t.Enter.HasTrans = true
	}
	if !t.Leave.IsZero() {
		t.Leave.Trans = tr
		t.Leave.HasTrans = true
	}
	return t
}

// Ease overrides the Godot EaseType on both Enter and Leave.
func (t Transition) Ease(ea EaseType) Transition {
	if !t.Enter.IsZero() {
		t.Enter.Ease = ea
		t.Enter.HasEase = true
	}
	if !t.Leave.IsZero() {
		t.Leave.Ease = ea
		t.Leave.HasEase = true
	}
	return t
}

// Delay sets an initial delay on both Enter and Leave.
func (t Transition) Delay(d time.Duration) Transition {
	if !t.Enter.IsZero() {
		t.Enter.Delay = d
	}
	if !t.Leave.IsZero() {
		t.Leave.Delay = d
	}
	return t
}

// Pivot sets the normalized (0..1) scale pivot ratio on both Enter and Leave.
func (t Transition) Pivot(rx, ry float32) Transition {
	p := style.V2(rx, ry)
	if !t.Enter.IsZero() {
		t.Enter.PivotRatio = p
		t.Enter.HasPivot = true
	}
	if !t.Leave.IsZero() {
		t.Leave.PivotRatio = p
		t.Leave.HasPivot = true
	}
	return t
}
