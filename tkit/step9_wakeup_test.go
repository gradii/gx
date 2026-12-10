package tkit_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestStep9EdgeTriggeredWakeupZeroOnMountCoalescingHiddenSilenceAndAfterRender(t *testing.T) {
	srt := signals.NewRuntime()
	visSigA := srt.NewSignal(0)
	visSigB := srt.NewSignal("init")
	hiddenSig := srt.NewSignal(0)
	arSig := srt.NewSignal(1)

	wakeCount := 0
	host := gxtest.NewHost()

	root := runtime.MountRoot(
		srt,
		host,
		host.RootID(),
		ui.VBox(
			ui.Label().BindText(runtime.Fn(func() string {
				return fmt.Sprintf("A=%d", visSigA.Get())
			})),
			ui.Label().BindText(runtime.S[string](visSigB)),
			ui.Comp("HiddenSubtree", func(_ *runtime.Ctx) runtime.View {
				return ui.Label().BindText(runtime.Fn(func() string {
					return fmt.Sprintf("H=%d", hiddenSig.Get())
				}))
			}).WithMods(runtime.Mods{Hidden: runtime.V(true)}),
			ui.Comp("AfterRenderTracker", func(c *runtime.Ctx) runtime.View {
				c.AfterRenderEffect(runtime.AfterRenderSpec{
					EarlyRead: func() { _ = arSig.Get() },
				})
				return ui.Label().Text("ar")
			}),
		),
		runtime.WithWakeup(func() {
			wakeCount++
		}),
	)
	defer root.Destroy()

	// 1. Synchronous MountRoot performs 0 wakeups and leaves 0 pending work.
	if wakeCount != 0 || root.Tree().HasPendingWork() {
		t.Fatalf("expected 0 wakeups and clean tree after MountRoot, got wakeCount=%d pending=%v",
			wakeCount, root.Tree().HasPendingWork())
	}

	// 2. 50 signal mutations across multiple blocks before Flush() coalesce into strictly 1 wakeup (0 -> 1 edge).
	for i := 1; i <= 50; i++ {
		visSigA.Set(i)
		visSigB.Set(fmt.Sprintf("v%d", i))
	}
	if wakeCount != 1 || !root.Tree().HasPendingWork() {
		t.Fatalf("expected strictly 1 coalesced wakeup across 100 writes, got wakeCount=%d pending=%v",
			wakeCount, root.Tree().HasPendingWork())
	}

	root.Flush()
	if root.Tree().HasPendingWork() {
		t.Fatal("expected HasPendingWork() == false after Flush()")
	}

	// 3. Mutating a signal watched ONLY inside a hidden=true subtree triggers 0 wakeups!
	for i := 1; i <= 20; i++ {
		hiddenSig.Set(i)
	}
	if wakeCount != 1 || root.Tree().HasPendingWork() {
		t.Fatalf("expected 0 wakeups for suspended hidden subtree mutations, got wakeCount=%d pending=%v",
			wakeCount, root.Tree().HasPendingWork())
	}

	// 4. Mutating a signal watched ONLY by AfterRenderEffect triggers 1 wakeup (1 -> 2).
	arSig.Set(2)
	arSig.Set(3)
	if wakeCount != 2 || !root.Tree().HasPendingWork() {
		t.Fatalf("expected AfterRenderEffect dirty transition to fire 1 wakeup (total 2), got %d", wakeCount)
	}
	root.Flush()

	// 5. Imperative RequestAfterRender fires 1 wakeup (2 -> 3).
	root.Tree().RequestAfterRender()
	root.Tree().RequestAfterRender()
	if wakeCount != 3 || !root.Tree().HasPendingWork() {
		t.Fatalf("expected RequestAfterRender 0->1 edge to fire 1 wakeup (total 3), got %d", wakeCount)
	}
	root.Flush()
}

func TestStep9RepeatedCreateDestroySubtreeAndOffTreeDeterministicFlush(t *testing.T) {
	srt := signals.NewRuntime()
	showHUD := srt.NewSignal(false)
	innerSig := srt.NewSignal(0)

	nextRenderRuns := 0
	effectRuns := 0

	app := gxtest.MountWithRuntime(srt, ui.When(runtime.S[bool](showHUD),
		ui.Comp("TransientHUD", func(c *runtime.Ctx) runtime.View {
			c.AfterNextRender(runtime.AfterRenderSpec{
				Read: func() { nextRenderRuns++ },
			})
			c.AfterRenderEffect(runtime.AfterRenderSpec{
				EarlyRead: func() {
					_ = innerSig.Get()
					effectRuns++
				},
			})
			return ui.Label().Text("hud")
		}),
	))
	defer app.Destroy()

	// Toggle create -> destroy -> recreate 100 times in a row.
	for cycle := 1; cycle <= 100; cycle++ {
		showHUD.Set(true)
		app.Flush()
		if nextRenderRuns != cycle || effectRuns != cycle {
			t.Fatalf("cycle %d mount mismatch: nextRenderRuns=%d effectRuns=%d", cycle, nextRenderRuns, effectRuns)
		}
		if app.Root.Tree().HasPendingWork() {
			t.Fatalf("cycle %d expected clean tree after mount Flush()", cycle)
		}

		showHUD.Set(false)
		app.Flush()

		// Mutating innerSig while TransientHUD is destroyed must trigger 0 stale AfterRenderEffect runs!
		innerSig.Set(cycle)
		app.Flush()
		if effectRuns != cycle {
			t.Fatalf("cycle %d leaked destroyed AfterRenderEffect watch: effectRuns=%d", cycle, effectRuns)
		}
	}
}

func TestStep9ReactiveHiddenToVisibleUnhideWakeupAndDeferredAfterRender(t *testing.T) {
	srt := signals.NewRuntime()
	hideTab := srt.NewSignal(true)
	tabData := srt.NewSignal("Stale-0")

	wakeCount := 0
	nextRuns := 0
	fxRuns := 0
	host := gxtest.NewHost()

	root := runtime.MountRoot(
		srt,
		host,
		host.RootID(),
		ui.Comp("HiddenTab", func(c *runtime.Ctx) runtime.View {
			c.AfterNextRender(runtime.AfterRenderSpec{
				Read: func() { nextRuns++ },
			})
			c.AfterRenderEffect(runtime.AfterRenderSpec{
				EarlyRead: func() {
					_ = tabData.Get()
					fxRuns++
				},
			})
			return ui.Label().BindText(runtime.S[string](tabData)).TestID("hidden-tab-lbl")
		}).WithMods(runtime.Mods{Hidden: runtime.S[bool](hideTab)}),
		runtime.WithWakeup(func() { wakeCount++ }),
	)
	defer root.Destroy()

	// Born hidden: 0 wakeups, 0 initial AfterNextRender / AfterRenderEffect runs.
	if wakeCount != 0 || nextRuns != 0 || fxRuns != 0 {
		t.Fatalf("expected 0 runs while born hidden, got wake=%d next=%d fx=%d", wakeCount, nextRuns, fxRuns)
	}

	// 10 mutations while hidden: strictly 0 wakeups!
	for i := 1; i <= 10; i++ {
		tabData.Set(fmt.Sprintf("Fresh-%d", i))
	}
	if wakeCount != 0 || root.Tree().HasPendingWork() {
		t.Fatalf("expected 0 wakeups while hidden, got wake=%d pending=%v", wakeCount, root.Tree().HasPendingWork())
	}

	// Flip hideTab -> false: wakes once, flushes deferred text + deferred AfterNextRender & AfterRenderEffect!
	hideTab.Set(false)
	if wakeCount != 1 || !root.Tree().HasPendingWork() {
		t.Fatalf("expected unhide transition to trigger 1 wakeup, got wake=%d pending=%v", wakeCount, root.Tree().HasPendingWork())
	}
	root.Flush()
	if got := host.Node(host.MustFind("hidden-tab-lbl")).Text(); got != "Fresh-10" {
		t.Fatalf("expected unhidden label text 'Fresh-10', got %q", got)
	}
	if nextRuns != 1 || fxRuns != 1 || root.Tree().HasPendingWork() {
		t.Fatalf("expected deferred AfterNextRender=1 & AfterRenderEffect=1 after unhide, got next=%d fx=%d", nextRuns, fxRuns)
	}
}

func TestStep9ConcurrentScheduleAsyncAndTeardownRaceFree(t *testing.T) {
	for round := 0; round < 20; round++ {
		var schedWakes atomic.Int64
		srt := signals.NewRuntime(signals.RuntimeOptions{
			Scheduler:  func(func()) { schedWakes.Add(1) },
			OwnerCheck: signals.SerialGoroutines,
		})
		sig := srt.NewSignal(0)
		host := gxtest.NewHost()
		root := runtime.MountRoot(
			srt,
			host,
			host.RootID(),
			ui.Label().BindText(runtime.Fn(func() string {
				return fmt.Sprintf("%d", sig.Get())
			})),
			runtime.WithWakeup(func() { schedWakes.Add(1) }),
		)

		var wg sync.WaitGroup
		start := make(chan struct{})
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(val int) {
				defer wg.Done()
				<-start
				for k := 0; k < 10; k++ {
					srt.ScheduleAsync(func() {
						sig.Set(val + k)
					})
				}
			}(g * 100)
		}
		close(start)
		root.Flush()
		root.Destroy()
		wg.Wait()
	}
}
