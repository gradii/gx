package runtime

import (
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// StringVal unifies static string literals, reactive closures, signals, and In[string].
type StringVal interface {
	string | func() string |
		*signals.Signal[string] | *signals.Computed[string] |
		*signals.LinkedSignal[string] | signals.ReadonlySignal[string] |
		In[string]
}

// BoolVal unifies static bool literals, reactive closures, signals, and In[bool].
type BoolVal interface {
	bool | func() bool |
		*signals.Signal[bool] | *signals.Computed[bool] |
		*signals.LinkedSignal[bool] | signals.ReadonlySignal[bool] |
		In[bool]
}

// IntVal unifies static int literals, reactive closures, signals, and In[int].
type IntVal interface {
	int | func() int |
		*signals.Signal[int] | *signals.Computed[int] |
		*signals.LinkedSignal[int] | signals.ReadonlySignal[int] |
		In[int]
}

// UintVal unifies static uint literals, reactive closures, signals, and In[uint].
type UintVal interface {
	uint | func() uint |
		*signals.Signal[uint] | *signals.Computed[uint] |
		*signals.LinkedSignal[uint] | signals.ReadonlySignal[uint] |
		In[uint]
}

// FloatVal unifies float64/float32/int literals, reactive float64 closures, signals, and In[float64].
type FloatVal interface {
	float64 | float32 | int | func() float64 |
		*signals.Signal[float64] | *signals.Computed[float64] |
		*signals.LinkedSignal[float64] | signals.ReadonlySignal[float64] |
		In[float64]
}

// Float32Val unifies float32/float64/int literals, reactive float32 closures, signals, and In[float32].
type Float32Val interface {
	float32 | float64 | int | func() float32 |
		*signals.Signal[float32] | *signals.Computed[float32] |
		*signals.LinkedSignal[float32] | signals.ReadonlySignal[float32] |
		In[float32]
}

// ColorVal unifies static style.RGBA values, reactive closures, signals, and In[style.RGBA].
type ColorVal interface {
	style.RGBA | func() style.RGBA |
		*signals.Signal[style.RGBA] | *signals.Computed[style.RGBA] |
		*signals.LinkedSignal[style.RGBA] | signals.ReadonlySignal[style.RGBA] |
		In[style.RGBA]
}

// Vec2Val unifies static style.Vec2 values, reactive closures, signals, and In[style.Vec2].
type Vec2Val interface {
	style.Vec2 | func() style.Vec2 |
		*signals.Signal[style.Vec2] | *signals.Computed[style.Vec2] |
		*signals.LinkedSignal[style.Vec2] | signals.ReadonlySignal[style.Vec2] |
		In[style.Vec2]
}

// InsetsVal unifies static style.Insets values, reactive closures, signals, and In[style.Insets].
type InsetsVal interface {
	style.Insets | func() style.Insets |
		*signals.Signal[style.Insets] | *signals.Computed[style.Insets] |
		*signals.LinkedSignal[style.Insets] | signals.ReadonlySignal[style.Insets] |
		In[style.Insets]
}

// SliceVal[E] unifies static []E slices, reactive closures, signals, and In[[]E].
type SliceVal[E any] interface {
	[]E | func() []E |
		*signals.Signal[[]E] | *signals.Computed[[]E] |
		*signals.LinkedSignal[[]E] | signals.ReadonlySignal[[]E] |
		In[[]E]
}

// ModelVal[T] unifies writable *signals.Signal[T], *signals.LinkedSignal[T], and two-way Model[T].
type ModelVal[T any] interface {
	*signals.Signal[T] | *signals.LinkedSignal[T] | Model[T]
}

//go:noinline
func toInReactive[T any, V any](v V) In[T] {
	switch x := any(v).(type) {
	case func() T:
		return Fn(x)
	case *signals.Signal[T]:
		if x == nil {
			return In[T]{}
		}
		return In[T]{sig: x, set: true}
	case *signals.Computed[T]:
		if x == nil {
			return In[T]{}
		}
		return In[T]{sig: x, set: true}
	case *signals.LinkedSignal[T]:
		if x == nil {
			return In[T]{}
		}
		return In[T]{sig: x, set: true}
	case signals.ReadonlySignal[T]:
		if x == (signals.ReadonlySignal[T]{}) {
			return In[T]{}
		}
		return In[T]{sig: x, set: true}
	case Getter[T]:
		return S(x)
	default:
		return In[T]{}
	}
}

// ToIn normalizes any value v of an open union over concrete type T into an In[T]
// with zero reflection and zero heap allocation on static T and In[T] fast paths.
func ToIn[T any, U any](v U) In[T] {
	switch any((*U)(nil)).(type) {
	case *T:
		x, _ := any(v).(T)
		return V(x)
	case *In[T]:
		x, _ := any(v).(In[T])
		return x
	default:
		return toInReactive[T](v)
	}
}

func ToInString[U StringVal](v U) In[string]       { return ToIn[string](v) }
func ToInBool[U BoolVal](v U) In[bool]             { return ToIn[bool](v) }
func ToInInt[U IntVal](v U) In[int]                { return ToIn[int](v) }
func ToInUint[U UintVal](v U) In[uint]             { return ToIn[uint](v) }
func ToInColor[U ColorVal](v U) In[style.RGBA]     { return ToIn[style.RGBA](v) }
func ToInVec2[U Vec2Val](v U) In[style.Vec2]       { return ToIn[style.Vec2](v) }
func ToInInsets[U InsetsVal](v U) In[style.Insets] { return ToIn[style.Insets](v) }
func ToInSlice[E any, U SliceVal[E]](v U) In[[]E]  { return ToIn[[]E](v) }

// ToInFloat normalizes float64/float32/int literals, closures, signals, and In[float64] into In[float64].
func ToInFloat[U FloatVal](v U) In[float64] {
	switch any((*U)(nil)).(type) {
	case *float64:
		x, _ := any(v).(float64)
		return V(x)
	case *float32:
		x, _ := any(v).(float32)
		return V(float64(x))
	case *int:
		x, _ := any(v).(int)
		return V(float64(x))
	case *In[float64]:
		x, _ := any(v).(In[float64])
		return x
	default:
		return toInReactive[float64](v)
	}
}

// ToInFloat32 normalizes float32/float64/int literals, closures, signals, and In[float32] into In[float32].
func ToInFloat32[U Float32Val](v U) In[float32] {
	switch any((*U)(nil)).(type) {
	case *float32:
		x, _ := any(v).(float32)
		return V(x)
	case *float64:
		x, _ := any(v).(float64)
		return V(float32(x))
	case *int:
		x, _ := any(v).(int)
		return V(float32(x))
	case *In[float32]:
		x, _ := any(v).(In[float32])
		return x
	default:
		return toInReactive[float32](v)
	}
}

//go:noinline
func toModelReactive[T any, M any](m M) Model[T] {
	switch x := any(m).(type) {
	case *signals.Signal[T]:
		if x == nil {
			return Model[T]{}
		}
		return Bind[T](x)
	case *signals.LinkedSignal[T]:
		if x == nil {
			return Model[T]{}
		}
		return Bind[T](x)
	default:
		return Model[T]{}
	}
}

// ToModelVal normalizes a writable Signal, LinkedSignal, or Model[T] into a two-way Model[T].
func ToModelVal[T any, M ModelVal[T]](m M) Model[T] {
	switch any((*M)(nil)).(type) {
	case *Model[T]:
		x, _ := any(m).(Model[T])
		return x
	default:
		return toModelReactive[T](m)
	}
}
