package tkit_test

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestStep8PhasedAfterRenderOrderSuspensionOnceAndZeroIdleRun(t *testing.T) {
	srt := signals.NewRuntime()
	tick := srt.NewSignal(0)
	hideExtra := srt.NewSignal(true)

	var log []string
	makeProbe := func(name string, once bool, hidden runtime.In[bool]) runtime.View {
		return ui.Comp(name, func(c *runtime.Ctx) runtime.View {
			spec := runtime.AfterRenderSpec{
				EarlyRead: func() { log = append(log, "ER:"+name) },
				Write:     func() { log = append(log, "W:"+name) },
				Read:      func() { log = append(log, "R:"+name) },
			}
			if once {
				c.AfterNextRender(spec)
			} else {
				c.AfterEveryRender(spec)
			}
			return ui.Label().BindText(runtime.Fn(func() string {
				return fmt.Sprintf("%s=%d", name, tick.Get())
			}))
		}).WithMods(runtime.Mods{Hidden: hidden})
	}

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		makeProbe("A", false, runtime.In[bool]{}),
		makeProbe("B", false, runtime.In[bool]{}),
		makeProbe("C", false, runtime.In[bool]{}),
		makeProbe("Once", true, runtime.In[bool]{}),
		makeProbe("Hidden", false, runtime.S[bool](hideExtra)),
	))
	defer app.Destroy()

	// 1. Initial mount: strictly all EarlyRead -> all Write -> all Read; Hidden skipped!
	wantMount := []string{
		"ER:A", "ER:B", "ER:C", "ER:Once",
		"W:A", "W:B", "W:C", "W:Once",
		"R:A", "R:B", "R:C", "R:Once",
	}
	if !reflect.DeepEqual(log, wantMount) {
		t.Fatalf("phased AfterRender order mismatch on mount:\ngot:  %v\nwant: %v", log, wantMount)
	}

	// 2. Idle Flush() with no dirty signals -> 0 AfterRender executions!
	log = log[:0]
	app.Flush()
	if len(log) != 0 {
		t.Fatalf("expected 0 AfterRender executions on idle Flush(), got %v", log)
	}

	// 3. Reactive update -> Once is gone, Hidden still skipped, A/B/C run in strict phase order.
	tick.Set(1)
	app.Flush()
	wantUpdate := []string{
		"ER:A", "ER:B", "ER:C",
		"W:A", "W:B", "W:C",
		"R:A", "R:B", "R:C",
	}
	if !reflect.DeepEqual(log, wantUpdate) {
		t.Fatalf("phased AfterRender order mismatch on update:\ngot:  %v\nwant: %v", log, wantUpdate)
	}

	// 4. Unhide Hidden -> Hidden executes its AfterRender phases immediately on unhide!
	log = log[:0]
	hideExtra.Set(false)
	app.Flush()
	wantUnhide := []string{
		"ER:A", "ER:B", "ER:C", "ER:Hidden",
		"W:A", "W:B", "W:C", "W:Hidden",
		"R:A", "R:B", "R:C", "R:Hidden",
	}
	if !reflect.DeepEqual(log, wantUnhide) {
		t.Fatalf("phased AfterRender order mismatch on unhide:\ngot:  %v\nwant: %v", log, wantUnhide)
	}
}

func TestStep8AfterRenderEffectSignalTrackingCascadeCutoffAndNG0600(t *testing.T) {
	srt := signals.NewRuntime()
	fpsSig := srt.NewSignal(0)
	targetRaw := srt.NewSignal(10)
	targetBucket := srt.NewComputed(func() int { return targetRaw.Get() / 10 })
	settledSig := srt.NewSignal(0)

	var (
		log      []string
		measured int
	)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.Label().BindText(runtime.Fn(func() string {
			return fmt.Sprintf("FPS:%d", fpsSig.Get())
		})),
		ui.Comp("TrackedMeasure", func(c *runtime.Ctx) runtime.View {
			c.AfterRenderEffect(runtime.AfterRenderSpec{
				EarlyRead: func() {
					measured = targetBucket.Get() * 100
					log = append(log, fmt.Sprintf("ER:%d", measured))
				},
				Write: func() {
					settledSig.Set(measured)
					log = append(log, fmt.Sprintf("W:%d", measured))
				},
				Read: func() {
					log = append(log, fmt.Sprintf("R:%d", settledSig.Get()))
				},
			})
			return ui.Label().Text("measured")
		}),
	))
	defer app.Destroy()

	// 1. Initial mount executes EarlyRead -> Write -> Read once.
	wantInit := []string{"ER:100", "W:100", "R:100"}
	if !reflect.DeepEqual(log, wantInit) || settledSig.Get() != 100 {
		t.Fatalf("initial AfterRenderEffect mismatch: log=%v settled=%d", log, settledSig.Get())
	}

	// 2. 50 unrelated HUD FPS updates trigger 0 AfterRenderEffect runs!
	log = log[:0]
	for i := 1; i <= 50; i++ {
		fpsSig.Set(i)
		app.Flush()
	}
	if len(log) != 0 {
		t.Fatalf("expected 0 AfterRenderEffect runs across 50 unrelated FPS flushes, got %v", log)
	}

	// 3. Computed equality cutoff (10 -> 15 keeps bucket == 1) triggers 0 phase runs!
	targetRaw.Set(15)
	app.Flush()
	if len(log) != 0 {
		t.Fatalf("expected 0 AfterRenderEffect runs on equal Computed cutoff, got %v", log)
	}

	// 4. Changing tracked bucket (15 -> 25 -> bucket 2) cascades EarlyRead -> Write -> Read once!
	targetRaw.Set(25)
	app.Flush()
	wantCascade := []string{"ER:200", "W:200", "R:200"}
	if !reflect.DeepEqual(log, wantCascade) || settledSig.Get() != 200 {
		t.Fatalf("expected cascaded [ER:200 W:200 R:200], got log=%v settled=%d", log, settledSig.Get())
	}

	// 5. NG0600 read-only guard on EarlyRead and Read across all build modes.
	for _, badPhase := range []string{"EarlyRead", "Read"} {
		t.Run("NG0600_"+badPhase, func(t *testing.T) {
			rt2 := signals.NewRuntime()
			illegal := rt2.NewSignal(0)
			var panicMsg string
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						panicMsg = fmt.Sprint(rec)
					}
				}()
				a2 := gxtest.MountWithRuntime(rt2, ui.Comp("BadPhase", func(c *runtime.Ctx) runtime.View {
					if badPhase == "EarlyRead" {
						c.AfterRenderEffect(runtime.AfterRenderSpec{
							EarlyRead: func() { illegal.Set(1) }, //gx:ignore GX1002 -- intentional NG0600 panic test
						})
					} else {
						c.AfterRenderEffect(runtime.AfterRenderSpec{
							Read: func() { illegal.Set(1) }, //gx:ignore GX1002 -- intentional NG0600 panic test
						})
					}
					return ui.Label().Text("x")
				}))
				a2.Destroy()
			}()
			if !strings.Contains(panicMsg, "cannot write to signals within a read-only watch") {
				t.Fatalf("expected NG0600 read-only watch panic when writing signal in %s, got %q", badPhase, panicMsg)
			}
		})
	}
}

// Step 8 Acid Test: Appending multiline text to an already-open TPopover so its height
// more than doubles past the viewport bottom edge MUST flip the popup above the trigger
// in the exact same Flush() (zero 1-frame stale-size misplacement), and shrinking the
// text back flips it back below the trigger in the same Flush().
func TestStep8SameFrameDynamicPopupTextGrowthAutoFlipsAboveTrigger(t *testing.T) {
	srt := signals.NewRuntime()
	popOpen := srt.NewSignal(true)
	popText := srt.NewSignal("Short status")

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TPopover{
			Open:    runtime.Bind[bool](popOpen),
			Trigger: ui.Button("Status"),
			Content: ui.Label().BindText(runtime.S[string](popText)).TestID("dyn-pop-label"),
			Mods:    runtime.Mods{TestID: "dyn-popover"},
		},
	))
	defer app.Destroy()

	// Place trigger at Y=580..608 inside 1280x720 viewport (112px space below trigger:
	// fits 1-line ~48px popup below, overflows when popup grows to 10 lines ~300px).
	trigRect := style.Rect{Pos: style.V2(200, 580), Size: style.V2(100, 28)}
	popRoot := app.Host.MustFind("dyn-popover")
	trigBox := app.Host.ChildrenOf(popRoot)[0]
	app.Host.SetMockGeometry(trigBox, trigRect, trigRect.Size)

	// Trigger initial anchor sync at the placed trigger coordinates.
	app.Root.Tree().RequestAfterRender()
	app.Flush()

	popCard := app.Host.MustFind("tpopover-card")
	initialHeight := app.Host.CombinedMinSize(popCard).Y
	initialPos := app.Host.GlobalRect(popCard).Pos
	// 1-line popup fits below trigger -> BottomStart (Pos.Y == 608 + 6 = 614).
	if initialPos.Y <= trigRect.Bottom() {
		t.Fatalf("expected initial short popup placed BELOW trigger (Y > %.1f), got Pos=%+v (H=%.1f)",
			trigRect.Bottom(), initialPos, initialHeight)
	}

	// Same-frame dynamic text append: 10 lines -> height > 2x initialHeight and crosses 720px bottom!
	popText.Set(strings.Repeat("Expanded diagnostic line\n", 9) + "Final line 10")
	app.Flush()

	grownHeight := app.Host.CombinedMinSize(popCard).Y
	grownPos := app.Host.GlobalRect(popCard).Pos
	if grownHeight < initialHeight*2 {
		t.Fatalf("expected popup height to more than double, got initial=%.1f grown=%.1f", initialHeight, grownHeight)
	}
	// Popup MUST have auto-flipped ABOVE trigger in the exact same Flush()!
	if grownPos.Y+grownHeight > trigRect.Pos.Y {
		t.Fatalf("expected grown popup (H=%.1f) to flip ABOVE trigger (Y=%.1f) in same frame, got Pos=%+v (Bottom=%.1f)",
			grownHeight, trigRect.Pos.Y, grownPos, grownPos.Y+grownHeight)
	}
	wantFlipped := headless.ComputePlacement(trigRect, app.Host.CombinedMinSize(popCard), app.Host.ViewportRect(), headless.BottomStart, 6, 8)
	if !wantFlipped.Flipped || grownPos != wantFlipped.Pos {
		t.Fatalf("expected exact TopStart flipped pos %+v, got %+v", wantFlipped.Pos, grownPos)
	}

	// Shrink text back to 1 line -> flips back BELOW trigger in the exact same Flush()!
	popText.Set("Short status")
	app.Flush()
	shrunkPos := app.Host.GlobalRect(popCard).Pos
	if shrunkPos.Y <= trigRect.Bottom() {
		t.Fatalf("expected shrunk popup to flip back BELOW trigger (Y > %.1f), got %+v", trigRect.Bottom(), shrunkPos)
	}
}

func TestStep8VariableHeightVirtualListBatchedAfterRenderMeasurement(t *testing.T) {
	srt := signals.NewRuntime()
	rows := []string{
		"Row 0 (1 line)",
		"Row 1\nLine 2\nLine 3\nLine 4",
		"Row 2\nB\nC\nD\nE\nF",
		"Row 3 (1 line)",
	}
	rowsSig := srt.NewSignal(rows, signals.SignalOptions[[]string]{Equal: runtime.AlwaysUpdate[[]string]})

	app := gxtest.MountWithRuntime(srt, tkit.TVirtualList[string]{
		Items:          runtime.S[[]string](rowsSig),
		RowHeight:      28,
		VariableHeight: true,
		ViewportHeight: 400,
		Overscan:       2,
		Row: func(rc tkit.VirtualRowCtx[string]) runtime.View {
			return ui.Label().BindText(rc.Item)
		},
	})
	defer app.Destroy()

	canvasID := app.Host.MustFind("tvirtuallist-canvas")
	collectTops := func() [][2]float32 {
		var out [][2]float32
		for _, slotID := range app.Host.ChildrenOf(canvasID) {
			n := app.Host.Node(slotID)
			if n.Visible {
				out = append(out, [2]float32{n.Layout.Offsets.Top, n.Layout.Offsets.Bottom})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
		return out
	}

	// Initial mount settles multiline heights in the same frame without manual ResizeNode:
	// Row 0 = 28px [0..28], Row 1 = 4*28=112px [28..140], Row 2 = 6*28=168px [140..308], Row 3 = 28px [308..336].
	wantInitial := [][2]float32{{0, 28}, {28, 140}, {140, 308}, {308, 336}}
	if got := collectTops(); !reflect.DeepEqual(got, wantInitial) {
		t.Fatalf("initial variable-height offsets mismatch:\ngot:  %v\nwant: %v", got, wantInitial)
	}

	// Expand Row 0 from 1 line (28px) to 5 lines (140px) -> shifts Row 1..3 down in the same Flush()!
	updated := append([]string(nil), rows...)
	updated[0] = "Row 0\n2\n3\n4\n5"
	rowsSig.Set(updated)
	app.Flush()

	wantExpanded := [][2]float32{{0, 140}, {140, 252}, {252, 420}, {420, 448}}
	if got := collectTops(); !reflect.DeepEqual(got, wantExpanded) {
		t.Fatalf("same-frame expanded variable-height offsets mismatch:\ngot:  %v\nwant: %v", got, wantExpanded)
	}
}
