package gxtest

import (
	"fmt"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// Verifies that lazy BindFactory on NewEnv (Root) and lazy ProvideFactory on an ancestor
// component BOTH resolve nested Token.Inject calls from their declaring scope even when
// triggered later by a deferred @if child after parent Init has completed.
func TestDILazyServiceFactoryDeferredNestedInject(t *testing.T) {
	srt := signals.NewRuntime()
	openDialog := srt.NewSignal(false)

	cfgToken := runtime.NewToken[string]("env.Config")
	dbToken := runtime.NewToken[*mockService]("env.DB")
	authToken := runtime.NewToken[*mockService]("app.Auth")

	var (
		dbCalls     int
		authCalls   int
		gotAuthName string
		dbInst      *mockService
		authInst    *mockService
	)

	view := runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "AppShell"}, runtime.Mods{}, func(c *runtime.Ctx) {
			// AppShell overrides cfgToken locally; Root's dbToken MUST still see Root's "root-prod".
			cfgToken.Provide(c, "shell-local")

			authToken.ProvideFactory(c, func(fc *runtime.Ctx) *mockService {
				authCalls++
				db := dbToken.Inject(fc)
				shellCfg := cfgToken.Inject(fc)
				authInst = &mockService{name: fmt.Sprintf("auth(%s, %s)", shellCfg, db.name)}
				return authInst
			})
		}, func(_ *runtime.Ctx) runtime.View {
			return runtime.ViewFunc(func(m *runtime.Assembler) {
				m.MountConditional([]runtime.CondClause{{
					Cond: runtime.S[bool](openDialog),
					Render: runtime.ViewFunc(func(m *runtime.Assembler) {
						m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "DeferredModal"}, runtime.Mods{}, func(c *runtime.Ctx) {
							gotAuthName = authToken.Inject(c).name
						}, func(_ *runtime.Ctx) runtime.View {
							return runtime.ViewFunc(func(m *runtime.Assembler) {
								id := m.ElemBegin(schema.Label)
								m.Host().SetTestID(id, "modal-lbl")
								runtime.SetStatic(m, id, schema.PropText, gotAuthName)
								m.ElemEnd()
							})
						})
					}),
				}}, nil, anim.Transition{})
			})
		})
	})

	app := MountWithRuntime(
		srt,
		view,
		cfgToken.Bind("root-prod"),
		dbToken.BindFactory(func(fc *runtime.Ctx) *mockService {
			dbCalls++
			rootCfg := cfgToken.Inject(fc)
			dbInst = &mockService{name: "db:" + rootCfg}
			return dbInst
		}),
	)

	if dbCalls != 0 || authCalls != 0 {
		t.Fatalf("expected lazy factories untouched before @if opens, got db=%d auth=%d", dbCalls, authCalls)
	}

	openDialog.Set(true)
	app.Flush()

	if dbCalls != 1 || authCalls != 1 {
		t.Fatalf("expected each lazy factory instantiated once, got db=%d auth=%d", dbCalls, authCalls)
	}
	if gotAuthName != "auth(shell-local, db:root-prod)" {
		t.Fatalf("unexpected nested factory DI resolution: %q", gotAuthName)
	}

	app.Destroy()
	if dbInst == nil || dbInst.destroyCount != 1 || authInst == nil || authInst.destroyCount != 1 {
		t.Fatalf("expected both lazy singletons destroyed once, db=%+v auth=%+v", dbInst, authInst)
	}
}

// Verifies NewTokenWithDefault caches a per-Tree root singleton (1:1 with Angular
// providedIn: 'root'), isolates separate Trees, and invokes Destroyer.Destroy() on root teardown.
func TestDINewTokenWithDefaultRootSingletonAndDestroyer(t *testing.T) {
	factoryRuns := 0
	defaultStoreToken := runtime.NewTokenWithDefault("root.DefaultStore", func() *mockService {
		factoryRuns++
		return &mockService{name: fmt.Sprintf("singleton-%d", factoryRuns)}
	})

	var gotA, gotB, gotTree2 *mockService
	app1 := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.ElemBegin(schema.VBox)
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "ChildA"}, runtime.Mods{}, func(c *runtime.Ctx) {
			gotA = defaultStoreToken.Inject(c)
		}, nil)
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "ChildB"}, runtime.Mods{}, func(c *runtime.Ctx) {
			gotB, _ = defaultStoreToken.TryInject(c)
		}, nil)
		m.ElemEnd()
	}))

	if factoryRuns != 1 || gotA == nil || gotA != gotB {
		t.Fatalf("expected 1 per-Tree root singleton shared by ChildA & ChildB, runs=%d A=%p B=%p", factoryRuns, gotA, gotB)
	}

	app2 := Mount(runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountDynamic(runtime.CompMeta{Kind: "Comp", Name: "OtherTreeChild"}, runtime.Mods{}, func(c *runtime.Ctx) {
			gotTree2 = defaultStoreToken.InjectOr(c, nil)
		}, nil)
	}))
	defer app2.Destroy()

	if factoryRuns != 2 || gotTree2 == nil || gotTree2 == gotA {
		t.Fatalf("expected isolated root singleton per Tree, runs=%d tree1=%p tree2=%p", factoryRuns, gotA, gotTree2)
	}

	app1.Destroy()
	if gotA.destroyCount != 1 || gotTree2.destroyCount != 0 {
		t.Fatalf("expected Tree1 singleton destroyed once while Tree2 stays alive, tree1=%d tree2=%d", gotA.destroyCount, gotTree2.destroyCount)
	}
}

// Verifies c.Injector() snapshot deferred resolution + invalidation on unmount,
// and c.OnMount() running right after template refs are bound.
func TestDIInjectorSnapshotAndOnMountAfterRefBinding(t *testing.T) {
	srt := signals.NewRuntime()
	aliveSig := srt.NewSignal(true)
	apiToken := runtime.NewToken[string]("app.API")

	var (
		capturedInj     runtime.Injector
		refOkDuringInit bool
		refOkOnMount    bool
		resolvedOnClick string
	)

	app := MountWithRuntime(srt, runtime.ViewFunc(func(m *runtime.Assembler) {
		m.MountConditional([]runtime.CondClause{{
			Cond: runtime.S[bool](aliveSig),
			Render: runtime.ViewFunc(func(m *runtime.Assembler) {
				var head runtime.BlockHead
				var inputRef runtime.Ref[runtime.ControlHandle]
				_, finish := m.InitAOTBlock(&head, runtime.CompMeta{Kind: "Comp", Name: "Form"}, func(c *runtime.Ctx) {
					apiToken.Provide(c, "v1/orders")
					capturedInj = c.Injector()
					_, refOkDuringInit = inputRef.Get()
					c.OnMount(func() {
						_, refOkOnMount = inputRef.Get()
					})
				})
				inp := m.ElemBegin(schema.LineEdit)
				m.BindControlRef(&inputRef, inp)
				m.ElemEnd()
				btn := m.ElemBegin(schema.Button)
				m.Host().SetTestID(btn, "resolve-btn")
				runtime.OnAction(m, btn, schema.EvClick, func() {
					resolvedOnClick = apiToken.Resolve(capturedInj)
				})
				m.ElemEnd()
				finish()
			}),
		}}, nil, anim.Transition{})
	}))
	defer app.Destroy()

	if refOkDuringInit {
		t.Fatal("expected ref unbound during Init (before template executes)")
	}
	if !refOkOnMount {
		t.Fatal("expected ref bound when c.OnMount fires at end of template mount")
	}

	app.Host.Click(app.Host.MustFind("resolve-btn"))
	if resolvedOnClick != "v1/orders" {
		t.Fatalf("expected captured Injector to resolve 'v1/orders' inside @Click, got %q", resolvedOnClick)
	}

	aliveSig.Set(false)
	app.Flush()
	if capturedInj.IsValid() {
		t.Fatal("expected Injector.IsValid() == false after owning component unmounts")
	}
	if _, ok := apiToken.TryResolve(capturedInj); ok {
		t.Fatal("expected TryResolve on destroyed Injector to return false")
	}
}
