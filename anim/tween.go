package anim

import (
	"time"

	"github.com/gradii/gx/style"
)

// StepKind discriminates property interpolation steps, intervals, and nested subtweens.
type StepKind uint8

const (
	StepProperty StepKind = iota
	StepInterval
	StepSubtween
)

// TargetKind identifies built-in Godot Control/Range/ScrollContainer property channels
// (plus TargetRawProperty for arbitrary Godot NodePaths such as shader parameters).
type TargetKind uint8

const (
	TargetOpacity TargetKind = iota
	TargetModulate
	TargetColor
	TargetScale
	TargetPosition
	TargetSize
	TargetRotationDeg
	TargetMinSize
	TargetMinWidth
	TargetMinHeight
	TargetValue
	TargetRatio
	TargetSplitOffset
	TargetScrollX
	TargetScrollY
	TargetRawProperty
)

// PropertyPath returns the exact Godot 4.8 C++ NodePath interpolated by k.
func (k TargetKind) PropertyPath(customPath string) string {
	switch k {
	case TargetOpacity:
		return "modulate:a"
	case TargetModulate:
		return "modulate"
	case TargetColor:
		return "color"
	case TargetScale:
		return "scale"
	case TargetPosition:
		return "position"
	case TargetSize:
		return "size"
	case TargetRotationDeg:
		return "rotation_degrees"
	case TargetMinSize:
		return "custom_minimum_size"
	case TargetMinWidth:
		return "custom_minimum_size:x"
	case TargetMinHeight:
		return "custom_minimum_size:y"
	case TargetValue:
		return "value"
	case TargetRatio:
		return "ratio"
	case TargetSplitOffset:
		return "split_offset"
	case TargetScrollX:
		return "scroll_horizontal"
	case TargetScrollY:
		return "scroll_vertical"
	default:
		return customPath
	}
}

// Step represents a single pure-data instruction compiled 1:1 into Godot C++ Tween.
type Step struct {
	Kind             StepKind
	Target           TargetKind
	ParallelWithPrev bool
	Relative         bool
	HasFrom          bool
	HasTrans         bool
	HasEase          bool
	HasPivot         bool
	Trans            TransType
	Ease             EaseType
	Duration         time.Duration
	Delay            time.Duration
	FloatTo          float64
	FloatFrom        float64
	IntTo            int
	IntFrom          int
	Vec2To           style.Vec2
	Vec2From         style.Vec2
	ColorTo          style.RGBA
	ColorFrom        style.RGBA
	PivotRatio       style.Vec2
	Path             string
	RawTo            any
	RawFrom          any
	Sub              Tween
}

// EffectiveTransEase returns (Trans, Ease), defaulting to (TransCubic, EaseOut)
// unless explicitly configured on the step.
func (s Step) EffectiveTransEase() (TransType, EaseType) {
	tr := TransCubic
	ea := EaseOut
	if s.HasTrans {
		tr = s.Trans
	}
	if s.HasEase {
		ea = s.Ease
	}
	return tr, ea
}

// StepDuration returns Delay + Duration for a single step (or Sub.TotalDuration() for StepSubtween).
func (s Step) StepDuration() time.Duration {
	if s.Kind == StepSubtween {
		return s.Sub.TotalDuration()
	}
	if s.Duration < 0 {
		return s.Delay
	}
	return s.Delay + s.Duration
}

// Tween is an immutable pure-data sequence of Godot C++ Tween instructions.
type Tween struct {
	steps []Step
	loops int
}

func singleStep(s Step) Tween {
	return Tween{steps: []Step{s}}
}

func (t Tween) cloneSteps() []Step {
	if len(t.steps) == 0 {
		return nil
	}
	cp := make([]Step, len(t.steps))
	copy(cp, t.steps)
	return cp
}

// IsZero reports whether t contains no runnable steps.
func (t Tween) IsZero() bool { return len(t.steps) == 0 }

// Steps returns t's instruction list (read-only view for host drivers).
func (t Tween) Steps() []Step { return t.steps }

// LoopCount returns the configured loop count (0 or 1 = single run, >1 = N loops, <0 = infinite).
func (t Tween) LoopCount() int { return t.loops }

// IsInfinite reports whether t loops indefinitely until cancelled or its target unmounts.
func (t Tween) IsInfinite() bool { return t.loops < 0 && len(t.steps) > 0 }

// SinglePassDuration returns the exact duration of one pass through t's sequential/parallel groups.
func (t Tween) SinglePassDuration() time.Duration {
	if len(t.steps) == 0 {
		return 0
	}
	var total time.Duration
	var groupMax time.Duration
	for i, s := range t.steps {
		d := s.StepDuration()
		if d < 0 {
			d = 0
		}
		if i == 0 || !s.ParallelWithPrev {
			total += groupMax
			groupMax = d
		} else if d > groupMax {
			groupMax = d
		}
	}
	total += groupMax
	return total
}

// TotalDuration returns the total finite duration of t (orSinglePassDuration * loops when loops > 1).
// For infinite tweens (IsInfinite() == true), TotalDuration returns SinglePassDuration().
func (t Tween) TotalDuration() time.Duration {
	pass := t.SinglePassDuration()
	if t.loops > 1 {
		return pass * time.Duration(t.loops)
	}
	return pass
}

// Channel returns the single Godot property path animated by t (e.g. "value", "modulate"),
// "" if t touches no properties, or "*" if t touches multiple distinct property channels.
func (t Tween) Channel() string {
	ch := ""
	for i := range t.steps {
		s := &t.steps[i]
		var sub string
		switch s.Kind {
		case StepInterval:
			continue
		case StepSubtween:
			sub = s.Sub.Channel()
		case StepProperty:
			sub = s.Target.PropertyPath(s.Path)
		}
		if sub == "" {
			continue
		}
		if sub == "*" {
			return "*"
		}
		if ch == "" {
			ch = sub
		} else if ch != sub {
			return "*"
		}
	}
	return ch
}

// HasMultipleSequentialGroups reports whether t spans more than one sequential group
// (requiring TweenSubtween when nested inside Parallel).
func (t Tween) HasMultipleSequentialGroups() bool {
	groups := 0
	for i := range t.steps {
		if i == 0 || !t.steps[i].ParallelWithPrev {
			groups++
			if groups > 1 {
				return true
			}
		}
	}
	return t.loops > 1 || t.loops < 0
}

// --- Property & Choreography Constructors (1:1 Godot C++ PropertyTweener / IntervalTweener) ---

func OpacityTo(alpha float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetOpacity, FloatTo: float64(alpha), Duration: d})
}

func ModulateTo(col style.RGBA, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetModulate, ColorTo: col, Duration: d})
}

func ColorTo(col style.RGBA, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetColor, ColorTo: col, Duration: d})
}

func ScaleTo(sx, sy float32, d time.Duration) Tween {
	return singleStep(Step{
		Kind:       StepProperty,
		Target:     TargetScale,
		Vec2To:     style.V2(sx, sy),
		PivotRatio: style.V2(0.5, 0.5),
		HasPivot:   true,
		Duration:   d,
	})
}

func ScaleVec2To(scale style.Vec2, d time.Duration) Tween {
	return ScaleTo(scale.X, scale.Y, d)
}

func PositionTo(x, y float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetPosition, Vec2To: style.V2(x, y), Duration: d})
}

func PositionVec2To(pos style.Vec2, d time.Duration) Tween {
	return PositionTo(pos.X, pos.Y, d)
}

func SizeTo(w, h float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetSize, Vec2To: style.V2(w, h), Duration: d})
}

func SizeVec2To(size style.Vec2, d time.Duration) Tween {
	return SizeTo(size.X, size.Y, d)
}

func MoveBy(dx, dy float32, d time.Duration) Tween {
	return PositionTo(dx, dy, d).Relative()
}

func RotateTo(deg float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetRotationDeg, FloatTo: float64(deg), Duration: d})
}

func MinSizeTo(w, h float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetMinSize, Vec2To: style.V2(w, h), Duration: d})
}

func MinWidthTo(w float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetMinWidth, FloatTo: float64(w), Duration: d})
}

func MinHeightTo(h float32, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetMinHeight, FloatTo: float64(h), Duration: d})
}

func ValueTo(v float64, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetValue, FloatTo: v, Duration: d})
}

func RatioTo(r float64, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetRatio, FloatTo: r, Duration: d})
}

func SplitOffsetTo(px int, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetSplitOffset, IntTo: px, Duration: d})
}

func ScrollXTo(px int, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetScrollX, IntTo: px, Duration: d})
}

func ScrollYTo(px int, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetScrollY, IntTo: px, Duration: d})
}

// Property interpolates any Godot NodePath property (e.g. "self_modulate:a", "shader_parameter/dissolve").
func Property(path string, finalVal any, d time.Duration) Tween {
	return singleStep(Step{Kind: StepProperty, Target: TargetRawProperty, Path: path, RawTo: finalVal, Duration: d})
}

// Interval inserts a pause step (Godot Tween.TweenInterval).
func Interval(d time.Duration) Tween {
	return singleStep(Step{Kind: StepInterval, Duration: d})
}

// Chain executes tweens one after another (Godot Tween.Chain).
func Chain(tweens ...Tween) Tween {
	var out []Step
	for _, tw := range tweens {
		if len(tw.steps) == 0 {
			continue
		}
		if tw.loops < 0 {
			out = append(out, Step{Kind: StepSubtween, Sub: tw})
			continue
		}
		reps := 1
		if tw.loops > 1 {
			reps = tw.loops
		}
		for rep := 0; rep < reps; rep++ {
			start := len(out)
			out = append(out, tw.steps...)
			out[start].ParallelWithPrev = false
		}
	}
	return Tween{steps: out}
}

// Parallel executes tweens concurrently within the same step group (Godot Tween.Parallel).
func Parallel(tweens ...Tween) Tween {
	var out []Step
	first := true
	for _, tw := range tweens {
		if len(tw.steps) == 0 {
			continue
		}
		if tw.HasMultipleSequentialGroups() {
			out = append(out, Step{
				Kind:             StepSubtween,
				ParallelWithPrev: !first,
				Sub:              tw,
			})
			first = false
			continue
		}
		for i, s := range tw.steps {
			if first && i == 0 {
				s.ParallelWithPrev = false
				first = false
			} else {
				s.ParallelWithPrev = true
			}
			out = append(out, s)
		}
	}
	return Tween{steps: out}
}

// Shake builds a zero-drift horizontal error/attention micro-interaction using exact
// power-of-two relative displacements (+1, -1.75, +1.25, -0.75, +0.25 -> net 0.0).
func Shake(ampPx float32, d time.Duration) Tween {
	if ampPx == 0 || d <= 0 {
		return Tween{}
	}
	seg := d / 5
	rem := d - 4*seg
	return Chain(
		MoveBy(+ampPx, 0, seg).Trans(TransSine).Ease(EaseOut),
		MoveBy(-1.75*ampPx, 0, seg).Trans(TransSine).Ease(EaseInOut),
		MoveBy(+1.25*ampPx, 0, seg).Trans(TransSine).Ease(EaseInOut),
		MoveBy(-0.75*ampPx, 0, seg).Trans(TransSine).Ease(EaseInOut),
		MoveBy(+0.25*ampPx, 0, rem).Trans(TransSine).Ease(EaseIn),
	)
}

// Pulse builds a symmetric center-pivoted attention scale pulse (1 -> peakScale -> 1).
func Pulse(peakScale float32, d time.Duration) Tween {
	if d <= 0 {
		return Tween{}
	}
	half := d / 2
	return Chain(
		ScaleTo(peakScale, peakScale, half).Trans(TransQuad).Ease(EaseOut),
		ScaleTo(1, 1, d-half).Trans(TransQuad).Ease(EaseInOut),
	)
}

// --- Fluent Step & Tween Modifiers ---

func (t Tween) Trans(tr TransType) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].Trans = tr
			cp[i].HasTrans = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) Ease(ea EaseType) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].Ease = ea
			cp[i].HasEase = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) Delay(d time.Duration) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].Delay = d
		}
	}
	t.steps = cp
	return t
}

func (t Tween) Relative() Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].Relative = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) Pivot(rx, ry float32) Tween {
	cp := t.cloneSteps()
	p := style.V2(rx, ry)
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].PivotRatio = p
			cp[i].HasPivot = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) FromFloat(v float64) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].FloatFrom = v
			cp[i].HasFrom = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) FromInt(v int) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].IntFrom = v
			cp[i].HasFrom = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) FromVec2(v style.Vec2) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].Vec2From = v
			cp[i].HasFrom = true
		}
	}
	t.steps = cp
	return t
}

func (t Tween) FromColor(c style.RGBA) Tween {
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].ColorFrom = c
			cp[i].HasFrom = true
		}
	}
	t.steps = cp
	return t
}

// From sets the explicit starting value on property steps (Godot PropertyTweener.From).
func (t Tween) From(v any) Tween {
	switch x := v.(type) {
	case float64:
		t = t.FromFloat(x)
	case float32:
		t = t.FromFloat(float64(x))
	case int:
		t = t.FromInt(x)
		for i := range t.steps {
			if t.steps[i].Kind == StepProperty {
				t.steps[i].FloatFrom = float64(x)
			}
		}
		return t
	case style.Vec2:
		t = t.FromVec2(x)
	case style.RGBA:
		t = t.FromColor(x)
	}
	cp := t.cloneSteps()
	for i := range cp {
		if cp[i].Kind == StepProperty {
			cp[i].RawFrom = v
			cp[i].HasFrom = true
		}
	}
	t.steps = cp
	return t
}

// Loops repeats the tween n times (n <= 0 loops indefinitely, matching Godot Tween.SetLoops).
func (t Tween) Loops(n int) Tween {
	if n <= 0 {
		t.loops = -1
	} else {
		t.loops = n
	}
	return t
}
