package tkit_test

import (
	"fmt"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// Step 7 Acid Test: When a parent signal mutates and flushes 100 consecutive times while
// a child component receiving runtime.LazyProp inputs lives inside a hidden tab (hidden=true),
// the LazyProp expression evaluation count MUST remain strictly == 0 (zero birth evaluation
// AND zero update evaluations), and evaluate strictly ONCE (memoized across all 4 Variant.Get()
// reads inside TButton) when the hidden tab becomes active.
func TestStep7HiddenTabLazyPropZeroEvaluationsAcross100ParentFlushesAndMemoizedOnShow(t *testing.T) {
	srt := signals.NewRuntime()
	activeTab := srt.NewSignal("overview")
	parentTick := srt.NewSignal(0)

	hiddenLabelEvals := 0
	hiddenVariantEvals := 0
	visibleTickEvals := 0

	rootView := runtime.ViewFunc(func(m *runtime.Assembler) {
		(tkit.TTabs{
			Active: runtime.Bind[string](activeTab),
			Bar: runtime.Fragment(
				tkit.TTab{ID: runtime.V("overview"), Label: runtime.V("Overview"), Mods: runtime.Mods{TestID: "lazy-tab-overview"}},
				tkit.TTab{ID: runtime.V("details"), Label: runtime.V("Details"), Mods: runtime.Mods{TestID: "lazy-tab-details"}},
			),
			Children: runtime.Fragment(
				tkit.TTabPanel{
					ID: runtime.V("overview"),
					Children: ui.Label().TestID("lazy-overview-lbl").BindText(runtime.Fn(func() string {
						visibleTickEvals++
						return fmt.Sprintf("Overview #%d", parentTick.Get())
					})),
				},
				tkit.TTabPanel{
					ID: runtime.V("details"),
					Children: runtime.ViewFunc(func(m *runtime.Assembler) {
						(tkit.TButton{
							Label: runtime.LazyProp(m, func() string {
								hiddenLabelEvals++
								return fmt.Sprintf("Action #%d", parentTick.Get())
							}),
							Variant: runtime.LazyProp(m, func() tkit.ButtonVariant {
								hiddenVariantEvals++
								if parentTick.Get()%2 == 0 {
									return tkit.VariantPrimary
								}
								return tkit.VariantGhost
							}),
							Mods: runtime.Mods{TestID: "lazy-hidden-btn"},
						}).Mount(m)
					}),
				},
			),
		}).Mount(m)
	})

	app := gxtest.MountWithRuntime(srt, rootView)
	defer app.Destroy()

	// 1. At initial mount, "details" tab is hidden -> LazyProp expressions MUST have 0 evaluations!
	if hiddenLabelEvals != 0 || hiddenVariantEvals != 0 {
		t.Fatalf("expected 0 LazyProp evaluations at mount inside hidden tab, got label=%d variant=%d",
			hiddenLabelEvals, hiddenVariantEvals)
	}

	// 2. Flush parent signal 100 consecutive times -> hidden tab LazyProp evaluations MUST stay strictly == 0!
	for i := 1; i <= 100; i++ {
		parentTick.Set(i)
		app.Flush()
	}
	if hiddenLabelEvals != 0 || hiddenVariantEvals != 0 {
		t.Fatalf("expected strictly 0 LazyProp evaluations across 100 parent flushes while tab is hidden, got label=%d variant=%d",
			hiddenLabelEvals, hiddenVariantEvals)
	}
	if visibleTickEvals < 100 {
		t.Fatalf("sanity check: expected visible tab to flush 100 updates, got %d", visibleTickEvals)
	}

	// 3. Switch to "details" tab -> unhides subtree and evaluates each LazyProp strictly ONCE
	// (even though TButton's WatchBlock calls u.Variant.Get() 4 separate times!).
	app.Host.Click(app.Host.MustFind("lazy-tab-details"))
	app.Flush()

	if hiddenLabelEvals != 1 {
		t.Fatalf("expected hiddenLabelEvals == 1 upon tab activation, got %d", hiddenLabelEvals)
	}
	if hiddenVariantEvals != 1 {
		t.Fatalf("expected Computed memoization inside LazyProp to evaluate Variant strictly 1 time across 4 u.Variant.Get() reads, got %d",
			hiddenVariantEvals)
	}

	btnNode := app.Host.Node(app.Host.MustFind("lazy-hidden-btn"))
	if got := btnNode.Strings[schema.PropText.ID]; got != "Action #100" {
		t.Fatalf("expected button label 'Action #100', got %q", got)
	}
	if btnNode.Bool(schema.PropFlat) {
		t.Fatal("expected PropFlat=false for tick=100 (VariantPrimary)")
	}

	// 4. Mutate parentTick while "details" tab IS visible -> updates reactively and memoizes Variant (1 eval, not 4).
	parentTick.Set(101)
	app.Flush()
	if hiddenLabelEvals != 2 || hiddenVariantEvals != 2 {
		t.Fatalf("expected 1 incremental eval per LazyProp on visible flush, got label=%d variant=%d",
			hiddenLabelEvals, hiddenVariantEvals)
	}
	if !btnNode.Bool(schema.PropFlat) {
		t.Fatal("expected PropFlat=true for tick=101 (VariantGhost)")
	}
}
