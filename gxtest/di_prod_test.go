//go:build !race && !sigdebug

package gxtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/runtime"
)

func TestProdDIZeroAllocLookupsAndCyclePanic(t *testing.T) {
	cfgToken := runtime.NewToken[string]("prod.Config")
	var capturedCtx *runtime.Ctx
	var capturedInj runtime.Injector

	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "Parent"}, runtime.Mods{}, func(c *runtime.Ctx) {
			cfgToken.Provide(c, "fast-prod")
		}, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "Leaf"}, runtime.Mods{}, func(c *runtime.Ctx) {
					capturedCtx = c
					capturedInj = c.Injector()
				}, nil)
			})
		})
	}))
	defer app.Destroy()

	// Production DI lookups must perform 0 heap allocations (no eager c.Path() strings.Join!).
	allocs := testing.AllocsPerRun(100, func() {
		if v := cfgToken.Inject(capturedCtx); v != "fast-prod" {
			t.Fatal(v)
		}
		if v := cfgToken.Resolve(capturedInj); v != "fast-prod" {
			t.Fatal(v)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on production DI Inject/Resolve, got %v", allocs)
	}

	// Production build must still immediately catch circular factory cycles without stack overflow.
	tokA := runtime.NewToken[int]("CycleA")
	tokB := runtime.NewToken[int]("CycleB")
	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "CycleHost"}, runtime.Mods{}, func(c *runtime.Ctx) {
				tokA.ProvideFactory(c, func(fc *runtime.Ctx) int { return tokB.Inject(fc) })
				tokB.ProvideFactory(c, func(fc *runtime.Ctx) int { return tokA.Inject(fc) })
				_ = tokA.Inject(c)
			}, nil)
		}))
	}()
	if !strings.Contains(panicMsg, "circular DI factory dependency") {
		t.Fatalf("expected production circular DI factory panic, got %q", panicMsg)
	}
}
