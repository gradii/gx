package runtime_test

import (
	"testing"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

var (
	sinkStrIn    runtime.In[string]
	sinkFloatIn  runtime.In[float64]
	sinkInsetsIn runtime.In[style.Insets]
	sinkModel    runtime.Model[string]
)

func TestValuesUnionNormalizationAndTypedNilSafety(t *testing.T) {
	srt := signals.NewRuntime(signals.RuntimeOptions{})

	// 1. Static literals hit Static() == true (0 reactive dependencies).
	if s, ok := runtime.ToInString("colony").Static(); !ok || s != "colony" {
		t.Fatalf("expected static 'colony', got (%q, %v)", s, ok)
	}
	if b, ok := runtime.ToInBool(true).Static(); !ok || !b {
		t.Fatalf("expected static true, got (%v, %v)", b, ok)
	}
	if n, ok := runtime.ToInInt(42).Static(); !ok || n != 42 {
		t.Fatalf("expected static 42, got (%d, %v)", n, ok)
	}
	if u, ok := runtime.ToInUint(uint(7)).Static(); !ok || u != 7 {
		t.Fatalf("expected static uint 7, got (%d, %v)", u, ok)
	}
	if f, ok := runtime.ToInFloat(float32(2.5)).Static(); !ok || f != 2.5 {
		t.Fatalf("expected float32 -> static float64 2.5, got (%v, %v)", f, ok)
	}
	if f, ok := runtime.ToInFloat(15).Static(); !ok || f != 15.0 {
		t.Fatalf("expected int -> static float64 15.0, got (%v, %v)", f, ok)
	}
	if f32, ok := runtime.ToInFloat32(3.5).Static(); !ok || f32 != 3.5 {
		t.Fatalf("expected float64 -> static float32 3.5, got (%v, %v)", f32, ok)
	}
	if f32, ok := runtime.ToInFloat32(9).Static(); !ok || f32 != 9 {
		t.Fatalf("expected int -> static float32 9, got (%v, %v)", f32, ok)
	}

	// 2. Reactive Signal, Computed, LinkedSignal, ReadonlySignal, and closure arms.
	sig := srt.NewSignal("v1")
	comp := srt.NewComputed(func() string { return sig.Get() + "!" })
	linked := srt.NewLinkedSignal(func() string {
		return "L:" + sig.Get()
	})
	ro := sig.AsReadonly()

	inSig := runtime.ToInString(sig)
	inComp := runtime.ToInString(comp)
	inLinked := runtime.ToInString(linked)
	inRO := runtime.ToInString(ro)
	inFn := runtime.ToInString(func() string { return "fn:" + sig.Get() })

	for name, in := range map[string]runtime.In[string]{
		"sig": inSig, "comp": inComp, "linked": inLinked, "ro": inRO, "fn": inFn,
	} {
		if !in.IsReactive() {
			t.Fatalf("expected %s to be reactive", name)
		}
	}
	if inSig.Get() != "v1" || inComp.Get() != "v1!" || inLinked.Get() != "L:v1" || inRO.Get() != "v1" || inFn.Get() != "fn:v1" {
		t.Fatal("unexpected initial reactive reads")
	}
	sig.Set("v2")
	if inSig.Get() != "v2" || inComp.Get() != "v2!" || inLinked.Get() != "L:v2" || inRO.Get() != "v2" || inFn.Get() != "fn:v2" {
		t.Fatal("unexpected updated reactive reads")
	}

	// 3. Unset In[T]{} passthrough and typed-nil / zero-value signal safety.
	var unset runtime.In[string]
	if runtime.ToInString(unset).IsSet() {
		t.Fatal("expected unset In[string]{} to remain !IsSet() for WithDefault")
	}
	var nilSig *signals.Signal[string]
	var nilComp *signals.Computed[string]
	var nilLinked *signals.LinkedSignal[string]
	var zeroRO signals.ReadonlySignal[string]
	var nilFn func() string
	if runtime.ToInString(nilSig).IsSet() ||
		runtime.ToInString(nilComp).IsSet() ||
		runtime.ToInString(nilLinked).IsSet() ||
		runtime.ToInString(zeroRO).IsSet() ||
		runtime.ToInString(nilFn).IsSet() {
		t.Fatal("expected typed-nil signals, zero ReadonlySignal, and nil func to normalize to unset In[T]{}")
	}

	// 4. SliceVal & struct unions (ColorVal, Vec2Val, InsetsVal).
	sl := runtime.ToInSlice[int]([]int{1, 2, 3})
	if got, ok := sl.Static(); !ok || len(got) != 3 || got[2] != 3 {
		t.Fatalf("expected static []int{1,2,3}, got (%v, %v)", got, ok)
	}
	col := style.Hex(0x336699)
	if got, ok := runtime.ToInColor(col).Static(); !ok || got != col {
		t.Fatal("ToInColor static mismatch")
	}
	vec := style.V2(12, 34)
	if got, ok := runtime.ToInVec2(vec).Static(); !ok || got != vec {
		t.Fatal("ToInVec2 static mismatch")
	}
	ins := style.Insets{Top: 1, Right: 2, Bottom: 3, Left: 4}
	if got, ok := runtime.ToInInsets(ins).Static(); !ok || got != ins {
		t.Fatal("ToInInsets static mismatch")
	}

	// 5. Two-way ModelVal (*Signal, *LinkedSignal, Model[T], and typed-nil safety).
	draft := srt.NewSignal("init")
	m1 := runtime.ToModelVal[string](draft)
	if !m1.IsBound() || m1.Get() != "init" {
		t.Fatal("expected ToModel(*Signal) bound to 'init'")
	}
	m1.Set(srt, "edited")
	if draft.Get() != "edited" {
		t.Fatalf("expected Model.Set to update draft signal to 'edited', got %q", draft.Get())
	}
	m2 := runtime.ToModelVal[string](linked)
	m2.Set(srt, "manual-override")
	if linked.Get() != "manual-override" {
		t.Fatalf("expected ToModel(*LinkedSignal) to write override, got %q", linked.Get())
	}
	m3 := runtime.ToModelVal[string](m1)
	if !m3.IsBound() || m3.Get() != "edited" {
		t.Fatal("expected ToModel(Model[T]) passthrough")
	}
	if runtime.ToModelVal[string](nilSig).IsBound() || runtime.ToModelVal[string](nilLinked).IsBound() {
		t.Fatal("expected typed-nil Signal/LinkedSignal to normalize to unbound Model[T]{}")
	}
}

func TestValuesZeroAllocsOnStaticAndSignalPaths(t *testing.T) {
	srt := signals.NewRuntime(signals.RuntimeOptions{})
	sig := srt.NewSignal("live")
	ins := style.Insets{Top: 4, Right: 8, Bottom: 4, Left: 8}
	inIns := runtime.V(ins)
	mod := runtime.Bind[string](sig)

	allocs := testing.AllocsPerRun(100, func() {
		sinkStrIn = runtime.ToInString("hello")
		sinkStrIn = runtime.ToInString(sig)
		sinkFloatIn = runtime.ToInFloat(float32(0.75))
		sinkFloatIn = runtime.ToInFloat(42)
		sinkInsetsIn = runtime.ToInInsets(ins)
		sinkInsetsIn = runtime.ToInInsets(inIns)
		sinkModel = runtime.ToModelVal[string](mod)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 heap allocs across ToIn*/ToModel fast paths, got %v", allocs)
	}
}
