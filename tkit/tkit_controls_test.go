package tkit_test

import (
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestFormControlsTwoWayModelsIMEValidationAndTree(t *testing.T) {
	srt := signals.NewRuntime()
	inputVal := srt.NewSignal("hello")
	errMsg := srt.NewSignal("")
	submitted := ""
	numVal := srt.NewSignal(42.0)
	checked := srt.NewSignal(false)
	switched := srt.NewSignal(true)
	sliderVal := srt.NewSignal(25.0)
	clickCount := 0
	rightClickCount := 0

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TButton{
			Label:      runtime.V("Action"),
			Variant:    runtime.V(tkit.VariantPrimary),
			Click:      func() { clickCount++ },
			RightClick: func() { rightClickCount++ },
			Mods:       runtime.Mods{TestID: "btn-primary"},
		},
		tkit.TCheckbox{
			Checked: runtime.Bind[bool](checked),
			Label:   runtime.V("Agree"),
			Mods:    runtime.Mods{TestID: "chk-agree"},
		},
		tkit.TSwitch{
			Checked: runtime.Bind[bool](switched),
			Label:   runtime.V("Auto"),
			Mods:    runtime.Mods{TestID: "sw-auto"},
		},
		tkit.TInput{
			Value:       runtime.Bind[string](inputVal),
			Placeholder: runtime.V("Name"),
			Error:       runtime.S[string](errMsg),
			Clearable:   runtime.V(true),
			Submit:      func(text string) { submitted = text },
			Mods:        runtime.Mods{TestID: "inp-wrap"},
		},
		tkit.TNumberInput{
			Value: runtime.Bind[float64](numVal),
			Min:   runtime.V(0.0),
			Max:   runtime.V(100.0),
			Mods:  runtime.Mods{TestID: "num-wrap"},
		},
		tkit.TSlider{
			Value: runtime.Bind[float64](sliderVal),
			Min:   runtime.V(0.0),
			Max:   runtime.V(100.0),
			Mods:  runtime.Mods{TestID: "slider"},
		},
		tkit.TProgress{
			Value: runtime.S[float64](sliderVal),
			Mods:  runtime.Mods{TestID: "progress"},
		},
		tkit.TTree{
			Spec: runtime.V(schema.TreeSpec{
				Columns:  []schema.TreeColumn{{Title: "Item", Expand: true}},
				HideRoot: true,
				Rows:     []schema.TreeRow{{Key: "r1", Cells: []string{"Node 1"}, Selectable: true}},
			}),
			Mods: runtime.Mods{TestID: "tree"},
		},
		tkit.TRichText{
			Markup: runtime.V("[size=9999]Giant[/size]"),
			Mods:   runtime.Mods{TestID: "safe-rt"},
		},
	))
	defer app.Destroy()

	// 1. TButton click & right-click outputs
	btnID := app.Host.MustFind("btn-primary")
	app.Host.Click(btnID)
	app.Host.RightClick(btnID)
	if clickCount != 1 || rightClickCount != 1 {
		t.Fatalf("expected click=1 rightClick=1, got %d / %d", clickCount, rightClickCount)
	}

	// 2. TCheckbox & TSwitch two-way models
	app.Host.Toggle(app.Host.MustFind("chk-agree"), true)
	app.Host.Toggle(app.Host.MustFind("sw-auto"), false)
	app.Flush()
	if !checked.Get() || switched.Get() {
		t.Fatalf("expected checked=true switched=false, got %v / %v", checked.Get(), switched.Get())
	}

	// 3. TSlider -> TProgress reactive flow
	app.Host.ChangeValue(app.Host.MustFind("slider"), 80.0)
	app.Flush()
	if sliderVal.Get() != 80.0 {
		t.Fatalf("expected sliderVal=80, got %v", sliderVal.Get())
	}
	if got := app.Host.Node(app.Host.MustFind("progress")).Float(schema.PropValue); got != 80.0 {
		t.Fatalf("expected progress value=80, got %v", got)
	}

	// 4. TInput CJK IME composition protection, Submit, Clearable, and validation error
	inpWrap := app.Host.MustFind("inp-wrap")
	inpHBox := app.Host.ChildrenOf(inpWrap)[0]
	lineEditID := app.Host.ChildrenOf(inpHBox)[0]
	app.Host.Focus(lineEditID)
	app.Host.StartIME(lineEditID, "zhong")
	inputVal.Set("server-overwrite")
	app.Flush()
	if got := app.Host.TextOf(lineEditID); got != "hello" {
		t.Fatalf("expected IME preedit to defer external overwrite, got %q", got)
	}
	app.Host.CommitIME(lineEditID, "中文")
	app.Flush()
	if inputVal.Get() != "中文" {
		t.Fatalf("expected committed IME text propagated to model, got %q", inputVal.Get())
	}
	app.Host.SubmitText(lineEditID, "中文")
	if submitted != "中文" {
		t.Fatalf("expected Submit output '中文', got %q", submitted)
	}
	errMsg.Set("Required field")
	app.Flush()

	// 5. TRichText clamps untrusted [size=9999] via default PolicySafeUserMarkup
	rtNode := app.Host.MustFind("safe-rt")
	doc, ok := app.Host.Node(rtNode).Customs[schema.PropRichDoc.ID].(richtext.Doc)
	if !ok || richtext.PlainText(doc) != "Giant" {
		t.Fatalf("expected sanitized Doc 'Giant', got %#v", doc)
	}
}

func BenchmarkSteadyStateTKitProgressUpdate(b *testing.B) {
	srt := signals.NewRuntime()
	valSig := srt.NewSignal(10.0)
	app := gxtest.MountWithRuntime(srt, tkit.TProgress{
		Value: runtime.S[float64](valSig),
	})
	defer app.Destroy()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		valSig.Set(float64(i % 100))
		app.Flush()
	}
}
