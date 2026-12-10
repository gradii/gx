//go:build race || sigdebug

package gxtest

import (
	"strings"
	"testing"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
)

func TestStep1DebugNewInjectorDestroyedParentCircularChainAndFactoryProvideGuard(t *testing.T) {
	// 1. NewInjector with destroyed parent Injector panics clearly in debug mode.
	p1 := runtime.NewInjector(runtime.Injector{})
	p1.Destroy()
	func() {
		defer func() {
			rec := recover()
			if rec == nil || !strings.Contains(toString(rec), "destroyed parent Injector") {
				t.Fatalf("expected destroyed parent Injector panic, got %v", rec)
			}
		}()
		_ = runtime.NewInjector(p1)
	}()

	// 2. Circular factory chain A -> B -> A inside standalone NewInjector prints full path & cycle.
	var (
		tokA *runtime.Token[int]
		tokB *runtime.Token[int]
	)
	tokA = runtime.NewToken[int]("SvcA")
	tokB = runtime.NewToken[int]("SvcB")

	var parentInj runtime.Injector
	app := Mount(ui.Comp("HostPanel", func(c *runtime.Ctx) runtime.View {
		parentInj = c.Injector()
		return ui.Label("ok")
	}))
	defer app.Destroy()

	derived := runtime.NewInjector(parentInj,
		tokA.BindFactory(func(c *runtime.Ctx) int { return tokB.Inject(c) }),
		tokB.BindFactory(func(c *runtime.Ctx) int { return tokA.Inject(c) }),
	)
	defer derived.Destroy()

	func() {
		defer func() {
			rec := recover()
			msg := toString(rec)
			if !strings.Contains(msg, "SvcA -> SvcB -> SvcA") || !strings.Contains(msg, "HostPanel > Injector") {
				t.Fatalf("expected circular chain 'SvcA -> SvcB -> SvcA' with path 'HostPanel > Injector', got %q", msg)
			}
		}()
		_ = tokA.Resolve(derived)
	}()

	// 3. Calling Token.Provide inside a NewInjector lazy factory is forbidden.
	tokIllegal := runtime.NewToken[string]("Illegal")
	tokBadFac := runtime.NewToken[int]("BadFac")
	derived2 := runtime.NewInjector(parentInj,
		tokBadFac.BindFactory(func(c *runtime.Ctx) int {
			tokIllegal.Provide(c, "nope")
			return 1
		}),
	)
	defer derived2.Destroy()

	func() {
		defer func() {
			rec := recover()
			if rec == nil || !strings.Contains(toString(rec), "cannot be called inside a lazy DI service factory") {
				t.Fatalf("expected reverse-Provide factory guard panic, got %v", rec)
			}
		}()
		_ = tokBadFac.Resolve(derived2)
	}()
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if e, ok := v.(error); ok {
		return e.Error()
	}
	return ""
}
