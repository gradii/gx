package gxtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/signals"
)

// Step 3 Acid Test (NG0600 — Prod + Sigdebug + Race):
// Aligned 1:1 with Angular's REACTIVE_LVIEW_CONSUMER_NODE (consumerAllowSignalWrites = false)
// and graph.ts producerUpdatesAllowed(): all template WatchBlocks and structural/visibility
// directives (@if, @switch, @for, @key, hidden) forbid Signal writes during expression evaluation.
func TestNG0600TemplateAndStructuralDirectivesForbidSignalWrites(t *testing.T) {
	expectWritePanic := func(t *testing.T, name string, mountFn func(srt *signals.Runtime, victim *signals.Signal[int]) runtime.View) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			srt := signals.NewRuntime()
			victim := srt.NewSignal(0)
			var panicMsg string
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						panicMsg = fmt.Sprint(rec)
					}
				}()
				MountWithRuntime(srt, mountFn(srt, victim))
			}()
			if !strings.Contains(panicMsg, "cannot write to signals") && !strings.Contains(panicMsg, "writes") {
				t.Fatalf("%s failed to reject illegal signal write during template evaluation (got panic: %q)", name, panicMsg)
			}
		})
	}

	expectWritePanic(t, "WhenCondition", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountConditional([]runtime.CondClause{{
				Cond: runtime.Fn(func() bool {
					victim.Set(1)
					return true
				}),
				Render: runtime.ViewFunc(func(m *runtime.Assembler) {
					m.ElemBegin(schema.Label)
					m.ElemEnd()
				}),
			}}, nil, anim.Transition{})
		})
	})

	expectWritePanic(t, "SwitchKey", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			runtime.MountSwitch(m, runtime.Fn(func() int {
				victim.Set(2)
				return 1
			}), nil, nil, anim.Transition{})
		})
	})

	expectWritePanic(t, "RepeaterItems", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
				Items: runtime.Fn(func() []int {
					victim.Set(3)
					return []int{1}
				}),
				KeyFn: func(v int) int { return v },
				Row: func(_ *runtime.RowCtx[int, int]) runtime.View {
					return nil
				},
			})
		})
	})

	expectWritePanic(t, "RepeaterKeyFn", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			runtime.MountRepeater(m, runtime.RepeaterConfig[int, int]{
				Items: runtime.V([]int{1}),
				KeyFn: func(v int) int {
					victim.Set(33)
					return v
				},
				Row: func(_ *runtime.RowCtx[int, int]) runtime.View {
					return nil
				},
			})
		})
	})

	expectWritePanic(t, "KeyedExpr", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			runtime.MountKeyed(m, runtime.Fn(func() int {
				victim.Set(4)
				return 1
			}), nil, anim.Transition{})
		})
	})

	expectWritePanic(t, "CompHiddenExpr", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			m.MountDynamic(
				runtime.CompMeta{Kind: "Comp", Name: "BadHidden"},
				runtime.Mods{Hidden: runtime.Fn(func() bool {
					victim.Set(5)
					return false
				})},
				nil,
				func(_ *runtime.Ctx) runtime.View {
					return runtime.ViewFunc(func(m *runtime.Assembler) {
						m.ElemBegin(schema.Label)
						m.ElemEnd()
					})
				},
			)
		})
	})

	expectWritePanic(t, "AOTWatchBlockWithChildLiveProp", func(_ *signals.Runtime, victim *signals.Signal[int]) runtime.View {
		return runtime.ViewFunc(func(m *runtime.Assembler) {
			var head runtime.BlockHead
			_, finish := m.InitAOTBlock(&head, runtime.CompMeta{Kind: "Comp", Name: "ParentWithChildProp"}, nil)
			childProp := runtime.NewLiveProp(m, "init")
			lbl := m.ElemBegin(schema.Label)
			runtime.BindProp(m, lbl, schema.PropText, runtime.S(childProp))
			m.ElemEnd()
			m.WatchBlock(&head, false, func() {
				victim.Set(6) // Illegal user write inside parent template expression!
				m.Runtime().UntrackDo(func() {
					childProp.Set("updated")
				})
			})
			finish()
		})
	})
}
