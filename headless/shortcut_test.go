package headless_test

import (
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestShortcutLifecycleSuspensionModalIsolationAndInputGuards(t *testing.T) {
	srt := signals.NewRuntime()
	mountChild := srt.NewSignal(true)
	hideTab := srt.NewSignal(false)

	var (
		outerHits      int
		innerHits      int
		tabHits        int
		slashHits      int
		allowInputHits int
		f5Hits         int
		repeatHits     int
		globalHits     int
	)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.Shortcut("CmdOrCtrl+K", func() { outerHits++ }),
		ui.Shortcut("/", func() { slashHits++ }),
		ui.Shortcut("?", func() { allowInputHits++ }, ui.WithAllowInInput()),
		ui.Shortcut("F5", func() { f5Hits++ }),
		ui.Shortcut("CmdOrCtrl+R", func() { repeatHits++ }, ui.WithAllowRepeat()),
		ui.Shortcut("CmdOrCtrl+G", func() { globalHits++ }, ui.WithGlobalShortcut()),
		ui.When(mountChild,
			ui.Comp("InnerOverride", func(c *runtime.Ctx) runtime.View {
				headless.BindShortcut(c, "CmdOrCtrl+K", func() { innerHits++ })
				return ui.Label("Inner")
			}),
		),
		ui.VBox(
			ui.Shortcut("CmdOrCtrl+B", func() { tabHits++ }),
		).Hidden(hideTab),
		ui.LineEdit().TestID("search-input"),
		ui.Button("PlainBtn").TestID("plain-btn"),
	))
	defer app.Destroy()

	app.Shortcuts.SetOS("darwin")

	// 1. LIFO precedence: InnerOverride wins CmdOrCtrl+K over outer shortcut until unmounted!
	if !app.PressShortcut("CmdOrCtrl+K") || innerHits != 1 || outerHits != 0 {
		t.Fatalf("expected inner LIFO shortcut to win: inner=%d outer=%d", innerHits, outerHits)
	}
	mountChild.Set(false)
	app.Flush()
	if !app.PressShortcut("CmdOrCtrl+K") || innerHits != 1 || outerHits != 1 {
		t.Fatalf("expected OnDestroy to unregister inner shortcut so outer fires: inner=%d outer=%d", innerHits, outerHits)
	}

	// 2. Hidden subtree automatic suspension & resumption:
	if !app.PressShortcut("CmdOrCtrl+B") || tabHits != 1 {
		t.Fatalf("expected visible tab shortcut to fire, hits=%d", tabHits)
	}
	hideTab.Set(true)
	app.Flush()
	if app.PressShortcut("CmdOrCtrl+B") || tabHits != 1 {
		t.Fatalf("expected hidden tab shortcut to auto-suspend, hits=%d", tabHits)
	}
	hideTab.Set(false)
	app.Flush()
	if !app.PressShortcut("CmdOrCtrl+B") || tabHits != 2 {
		t.Fatalf("expected unhidden tab shortcut to auto-resume, hits=%d", tabHits)
	}

	// 3. Text-input (isTyping) guard:
	btnID := app.Host.MustFind("plain-btn")
	inputID := app.Host.MustFind("search-input")
	app.Host.Focus(btnID)
	if !app.SendKey(schema.KeyEvent{Key: "/", Text: "/"}) || slashHits != 1 {
		t.Fatalf("expected '/' shortcut to fire when Button is focused, hits=%d", slashHits)
	}

	app.Host.Focus(inputID)
	if app.SendKey(schema.KeyEvent{Key: "/", Text: "/"}) || slashHits != 1 {
		t.Fatalf("expected bare '/' shortcut suppressed while typing in LineEdit, hits=%d", slashHits)
	}
	if !app.SendKey(schema.KeyEvent{Key: "?", Text: "?", Shift: true}) || allowInputHits != 1 {
		t.Fatalf("expected WithAllowInInput '?' shortcut to fire inside LineEdit, hits=%d", allowInputHits)
	}
	if !app.PressShortcut("CmdOrCtrl+K") || outerHits != 2 {
		t.Fatalf("expected CmdOrCtrl+K command chord allowed inside LineEdit, outer=%d", outerHits)
	}
	if !app.PressShortcut("F5") || f5Hits != 1 {
		t.Fatalf("expected F5 function key allowed inside LineEdit, f5=%d", f5Hits)
	}

	// 4. Key-repeat suppression vs WithAllowRepeat:
	if app.SendKey(schema.KeyEvent{Key: "K", Meta: true, Repeat: true}) || outerHits != 2 {
		t.Fatalf("expected default shortcut to ignore Repeat=true echo, outer=%d", outerHits)
	}
	if !app.SendKey(schema.KeyEvent{Key: "R", Meta: true, Repeat: true}) || repeatHits != 1 {
		t.Fatalf("expected WithAllowRepeat shortcut to fire on Repeat=true echo, repeat=%d", repeatHits)
	}

	// 5. Modal isolation across stacked Modal #1 and Modal #2:
	modal1Hits := 0
	modal1 := headless.OpenOverlay[struct{}](app.Root, portal.NewComponentPortalFunc(func() runtime.View {
		return ui.Panel(
			ui.Shortcut("CmdOrCtrl+K", func() { modal1Hits++ }),
			ui.Button("M1").TestID("m1-btn"),
		)
	}))
	// Background CmdOrCtrl+B is isolated while Modal #1 is open, while Modal #1's CmdOrCtrl+K and WithGlobalShortcut fire:
	if app.PressShortcut("CmdOrCtrl+B") || tabHits != 2 {
		t.Fatalf("expected background shortcut isolated under Modal #1, tabHits=%d", tabHits)
	}
	if !app.PressShortcut("CmdOrCtrl+K") || modal1Hits != 1 || outerHits != 2 {
		t.Fatalf("expected Modal #1 shortcut to fire without firing background outer: m1=%d outer=%d", modal1Hits, outerHits)
	}
	if !app.PressShortcut("CmdOrCtrl+G") || globalHits != 1 {
		t.Fatalf("expected WithGlobalShortcut to fire through Modal #1, global=%d", globalHits)
	}

	// Push Modal #2 on top -> isolates Modal #1's shortcut too!
	modal2Hits := 0
	modal2 := headless.OpenOverlay[struct{}](app.Root, portal.NewComponentPortalFunc(func() runtime.View {
		return ui.Panel(
			ui.Shortcut("CmdOrCtrl+M", func() { modal2Hits++ }),
			ui.Button("M2").TestID("m2-btn"),
		)
	}))
	if app.PressShortcut("CmdOrCtrl+K") || modal1Hits != 1 {
		t.Fatalf("expected lower Modal #1 shortcut isolated while Modal #2 is topmost, m1=%d", modal1Hits)
	}
	if !app.PressShortcut("CmdOrCtrl+M") || modal2Hits != 1 {
		t.Fatalf("expected topmost Modal #2 shortcut to fire, m2=%d", modal2Hits)
	}

	modal2.Close()
	app.Flush()
	if !app.PressShortcut("CmdOrCtrl+K") || modal1Hits != 2 {
		t.Fatalf("expected Modal #1 shortcut restored after Modal #2 closed, m1=%d", modal1Hits)
	}
	modal1.Close()
	app.Flush()
	if !app.PressShortcut("CmdOrCtrl+B") || tabHits != 3 {
		t.Fatalf("expected background shortcut restored after all modals closed, tabHits=%d", tabHits)
	}
}

func BenchmarkShortcutDispatchZeroAlloc(b *testing.B) {
	hits := 0
	app := gxtest.Mount(ui.VBox(
		ui.Shortcut("CmdOrCtrl+S", func() { hits++ }),
		ui.Button("Target").TestID("btn").OnKeyDown(func(ev schema.KeyEvent) {
			if ev.Key == "ArrowDown" {
				ev.Consume()
			}
		}),
	))
	defer app.Destroy()

	app.Shortcuts.SetOS("darwin")
	app.Host.Focus(app.Host.MustFind("btn"))
	ev := schema.KeyEvent{Key: "S", Physical: "S", Meta: true}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !app.SendKey(ev) {
			b.Fatal("expected shortcut handled")
		}
	}
	if hits != b.N {
		b.Fatalf("hits=%d, want %d", hits, b.N)
	}
}
