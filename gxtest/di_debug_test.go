//go:build race || sigdebug

package gxtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
)

func TestDebugDIFactoryCyclePanicsWithHierarchyPathAndChain(t *testing.T) {
	tokenA := runtime.NewToken[*mockService]("A")
	tokenB := runtime.NewToken[*mockService]("B")

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "AppShell"}, runtime.Mods{}, func(c *runtime.Ctx) {
				tokenA.ProvideFactory(c, func(fc *runtime.Ctx) *mockService {
					_ = tokenB.Inject(fc)
					return &mockService{name: "A"}
				})
				tokenB.ProvideFactory(c, func(fc *runtime.Ctx) *mockService {
					_ = tokenA.Inject(fc)
					return &mockService{name: "B"}
				})
			}, func(_ *runtime.Ctx) runtime.View {
				return runtime.ViewFunc(func(m *runtime.Assembler) {
					m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "FeatureWidget"}, runtime.Mods{}, func(c *runtime.Ctx) {
						_ = tokenA.Inject(c)
					}, nil)
				})
			})
		}))
	}()

	if !strings.Contains(panicMsg, "A -> B -> A") {
		t.Fatalf("expected cycle chain 'A -> B -> A' in debug panic diagnostic, got: %s", panicMsg)
	}
	if !strings.Contains(panicMsg, "Root > AppShell > FeatureWidget") {
		t.Fatalf("expected component hierarchy path 'Root > AppShell > FeatureWidget' in debug panic diagnostic, got: %s", panicMsg)
	}
}

func TestDebugDIInjectOutsideInitPanicsWithClearDiagnostic(t *testing.T) {
	cfgToken := runtime.NewToken[string]("app.Endpoint")
	var leakedCtx *runtime.Ctx

	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "Toolbar"}, runtime.Mods{}, func(c *runtime.Ctx) {
			cfgToken.Provide(c, "https://api.local")
			leakedCtx = c
		}, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				btn := m.ElemBegin(schema.Button)
				m.Host().SetTestID(btn, "late-inject-btn")
				runtime.OnAction(m, btn, schema.EvClick, func() {
					_ = cfgToken.Inject(leakedCtx)
				})
				m.ElemEnd()
			})
		})
	}))
	defer app.Destroy()

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		app.Host.Click(app.Host.MustFind("late-inject-btn"))
	}()

	if !strings.Contains(panicMsg, "outside component Init/Build context") || !strings.Contains(panicMsg, "Root > Toolbar") {
		t.Fatalf("unexpected post-Init Inject debug panic diagnostic: %s", panicMsg)
	}
}

func TestDebugDIAOTWindowClosesBeforeTemplateAndInitialWatch(t *testing.T) {
	tok := runtime.NewToken[string]("aot.Secret")

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
			var head runtime.BlockHead
			var leaked *runtime.Ctx
			m.EnterAOT(&head, &runtime.TView{Kind: "Comp", Name: "AOTComp"}, runtime.Mods{}, func(c *runtime.Ctx) {
				tok.Provide(c, "ok-in-init")
				leaked = c
			})
			id := m.ElemBegin(schema.Label)
			m.ElemEnd()
			m.WatchBlock(&head, false, func() {
				_ = tok.Inject(leaked)
				m.Host().SetString(id, schema.PropText.ID, "unreachable")
			})
			m.LeaveAOT()
		}))
	}()

	if !strings.Contains(panicMsg, "outside component Init/Build context") {
		t.Fatalf("expected AOT initial WatchBlock Inject to panic immediately in debug mode, got: %q", panicMsg)
	}
}

func TestDebugDILazyFactoryForbidsReverseProvide(t *testing.T) {
	svcToken := runtime.NewToken[*mockService]("app.Service")
	illegalToken := runtime.NewToken[string]("app.IllegalMutation")

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "Shell"}, runtime.Mods{}, func(c *runtime.Ctx) {
				svcToken.ProvideFactory(c, func(fc *runtime.Ctx) *mockService {
					illegalToken.Provide(fc, "bad")
					return &mockService{name: "svc"}
				})
				_ = svcToken.Inject(c)
			}, nil)
		}))
	}()

	if !strings.Contains(panicMsg, "cannot be called inside a lazy DI service factory") {
		t.Fatalf("expected reverse Provide inside lazy factory to panic in debug mode, got: %q", panicMsg)
	}
}

func TestDebugDumpTreeDynamicRowAndBranchLabels(t *testing.T) {
	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		m.MountConditional([]runtime.CondClause{{
			Cond: runtime.V(true),
			Render: runtime.ViewFunc(func(m *runtime.Assembler) {
				runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
					Items: runtime.V([]int{42}),
					KeyFn: func(v int) int { return v },
					Row: func(_ *runtime.RowCtx[int, int]) runtime.View {
						return runtime.ViewFunc(func(m *runtime.Assembler) {
							m.ElemBegin(schema.Label)
							m.ElemEnd()
						})
					},
				})
			}),
		}}, nil, anim.Transition{})
		m.ElemEnd()
	}))
	defer app.Destroy()

	dump := app.Root.DumpTree()
	for _, want := range []string{"[When:#0]", "[Branch:#0]", "[Row:42]"} {
		if !strings.Contains(dump, want) {
			t.Fatalf("expected debug/race DumpTree to contain %q, got:\n%s", want, dump)
		}
	}
}

func TestDebugAfterRenderOutsideInitPanicsNG0203(t *testing.T) {
	var leakedCtx *runtime.Ctx
	app := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(&runtime.TView{Kind: "Comp", Name: "LateHookBox"}, runtime.Mods{}, func(c *runtime.Ctx) {
			leakedCtx = c
		}, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				btn := m.ElemBegin(schema.Button)
				m.Host().SetTestID(btn, "late-ar-btn")
				runtime.OnAction(m, btn, schema.EvClick, func() {
					leakedCtx.AfterRenderEffect(runtime.AfterRenderSpec{
						Read: func() {},
					})
				})
				m.ElemEnd()
			})
		})
	}))
	defer app.Destroy()

	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		app.Host.Click(app.Host.MustFind("late-ar-btn"))
	}()

	if !strings.Contains(panicMsg, "NG0203") || !strings.Contains(panicMsg, "Root > LateHookBox") {
		t.Fatalf("expected NG0203 constructor scope panic with hierarchy path, got: %q", panicMsg)
	}
}
