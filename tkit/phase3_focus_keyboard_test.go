package tkit_test

import (
	"testing"
	"time"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestPhase3LiveFocusTrapAutoFocusDynamicInsertionInertAndSelectInModal(t *testing.T) {
	srt := signals.NewRuntime()
	openSig := srt.NewSignal(false)
	showMidSig := srt.NewSignal(false)
	disableMidSig := srt.NewSignal(false)
	nameSig := srt.NewSignal("")
	langSig := srt.NewSignal("go")
	dlgShortcutHits := 0
	bgShortcutHits := 0

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		ui.Shortcut("CmdOrCtrl+Enter", func() { bgShortcutHits++ }),
		tkit.TButton{}.WithLabel("Open").WithTestID("bg-open").WithClick(func() { openSig.Set(true) }),
		tkit.TButton{}.WithLabel("Other Background").WithTestID("bg-other"),
		tkit.TDialog{}.
			WithOpen(openSig).
			WithTitle("Create Colony").
			WithAriaLive("assertive").
			WithChildren(
				ui.Shortcut("CmdOrCtrl+Enter", func() { dlgShortcutHits++ }),
				tkit.TInput{}.WithValue(nameSig).WithAutoFocus(true).WithTestID("dlg-name"),
				ui.When(showMidSig,
					tkit.TButton{}.WithLabel("Dynamic Mid").WithDisabled(disableMidSig).WithTestID("dlg-mid"),
				),
				tkit.TSelect{}.
					WithValue(langSig).
					WithOptions([]tkit.SelectOption{
						{Value: "go", Label: "Golang"},
						{Value: "gd", Label: "GDScript"},
						{Value: "rs", Label: "Rust"},
					}).
					WithTestID("dlg-select"),
			).
			WithFooter(
				tkit.TButton{}.WithLabel("Confirm").WithVariant(tkit.VariantPrimary).WithTestID("dlg-confirm"),
			),
	))
	defer app.Destroy()
	app.Shortcuts.SetOS("darwin")

	bgOpen := app.Host.MustFind("bg-open")
	bgOther := app.Host.MustFind("bg-other")
	app.Host.Focus(bgOpen)

	// Open modal -> background root becomes Inert, AutoFocus lands on dlg-name LineEdit (not close button!),
	// and ariaLabel / ariaLive are populated on the dialog card!
	app.Host.Click(bgOpen)
	app.Flush()

	if !app.Host.Node(app.Host.RootID()).Inert {
		t.Fatal("expected background RootID marked Inert while TDialog is open")
	}
	dlgCard := app.Host.MustFind("tdialog-card")
	if got := app.Host.Node(dlgCard).AriaLabel(); got != "Create Colony" {
		t.Fatalf("expected tdialog-card AriaLabel='Create Colony', got %q", got)
	}
	if got := app.Host.Node(dlgCard).AriaLive(); got != "assertive" {
		t.Fatalf("expected tdialog-card AriaLive='assertive', got %q", got)
	}

	nameWrap := app.Host.MustFind("dlg-name")
	nameLineEdit := app.Host.ChildrenOf(app.Host.ChildrenOf(nameWrap)[0])[0]
	if app.Host.FocusedID() != nameLineEdit {
		t.Fatalf("expected InitialFocusIn to honor autofocus on dlg-name LineEdit (%d), got %d", nameLineEdit, app.Host.FocusedID())
	}

	// Attempting to focus an inert background control MUST be rejected!
	app.Host.Focus(bgOther)
	if app.Host.FocusedID() != nameLineEdit {
		t.Fatal("expected Focus() on inert background button to be rejected")
	}

	// Projected shortcut inside TDialog slot fires while background shortcut with same chord is isolated!
	if !app.PressShortcut("CmdOrCtrl+Enter") || dlgShortcutHits != 1 || bgShortcutHits != 0 {
		t.Fatalf("expected projected TDialog shortcut to fire exclusively: dlg=%d bg=%d", dlgShortcutHits, bgShortcutHits)
	}

	// Dynamically mount `dlg-mid` via @if AFTER dialog opened -> live FocusablesIn immediately picks it up
	// in true scene-tree order [closeBtn, nameLineEdit, midBtn, selectTrigger, confirmBtn]!
	showMidSig.Set(true)
	app.Flush()

	closeBtn := app.Host.MustFind("tdialog-close")
	midBtn := app.Host.MustFind("dlg-mid")
	selTrigger := app.Host.ChildrenOf(app.Host.MustFind("dlg-select"))[0]
	confirmBtn := app.Host.MustFind("dlg-confirm")

	// Tab from nameLineEdit -> MUST land on newly inserted midBtn!
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if app.Host.FocusedID() != midBtn {
		t.Fatalf("expected live FocusTrap Tab from nameLineEdit to hit dynamically inserted midBtn (%d), got %d", midBtn, app.Host.FocusedID())
	}

	// Dynamically disabling currently focused midBtn MUST auto-release focus and exclude it from Tab ring!
	disableMidSig.Set(true)
	app.Flush()
	if app.Host.FocusedID() == midBtn {
		t.Fatal("expected disabling focused control to immediately release its focus")
	}
	ring := app.Host.FocusablesIn(dlgCard)
	if len(ring) != 4 || ring[0].NodeID() != closeBtn || ring[1].NodeID() != nameLineEdit || ring[2].NodeID() != selTrigger || ring[3].NodeID() != confirmBtn {
		t.Fatalf("unexpected live FocusablesIn after disabling midBtn: len=%d", len(ring))
	}

	// Open <TSelect> inside <TDialog> -> popup is NOT inert and supports keyboard Typeahead ("r" -> "Rust") + Space selection!
	app.Host.Focus(selTrigger)
	app.SendKey(schema.KeyEvent{Key: "Space"})
	if _, ok := app.Host.FindByTestID("tselect-popup"); !ok {
		t.Fatal("expected Space on TSelect trigger inside TDialog to open dropdown")
	}
	app.SendKey(schema.KeyEvent{Key: "R", Text: "r"})
	app.SendKey(schema.KeyEvent{Key: "Space"})
	if langSig.Get() != "rs" {
		t.Fatalf("expected TSelect typeahead 'r' + Space to select 'rs', got %q", langSig.Get())
	}
	app.AdvanceClock(150 * time.Millisecond)

	// Close TDialog via Escape -> background Inert cleared AND focus restored to bgOpen!
	app.PressEscape()
	if openSig.Get() {
		t.Fatal("expected Escape to close TDialog")
	}
	if app.Host.Node(app.Host.RootID()).Inert {
		t.Fatal("expected background RootID Inert=false immediately upon TDialog close")
	}
	if app.Host.FocusedID() != bgOpen {
		t.Fatalf("expected RestoreFocus to bgOpen (%d), got %d", bgOpen, app.Host.FocusedID())
	}
}

func TestPhase3TTabsWAIARIARovingTabindexSingleTabStopAndArrowKeys(t *testing.T) {
	srt := signals.NewRuntime()
	activeSig := srt.NewSignal("general")

	app := gxtest.MountWithRuntime(srt, tkit.TTabs{}.
		WithActive(activeSig).
		WithBar(
			tkit.TTab{}.WithID("general").WithLabel("General").WithTestID("tab-general"),
			tkit.TTab{}.WithID("locked").WithLabel("Locked").WithDisabled(true).WithTestID("tab-locked"),
			tkit.TTab{}.WithID("audio").WithLabel("Audio").WithTestID("tab-audio"),
			tkit.TTab{}.WithID("video").WithLabel("Video").WithTestID("tab-video"),
		).
		WithChildren(
			tkit.TTabPanel{}.WithID("general").WithChildren(ui.Button("Inside General").TestID("btn-general")),
			tkit.TTabPanel{}.WithID("audio").WithChildren(ui.Button("Inside Audio").TestID("btn-audio")),
			tkit.TTabPanel{}.WithID("video").WithChildren(ui.Button("Inside Video").TestID("btn-video")),
		),
	)
	defer app.Destroy()

	tabGeneral := app.Host.MustFind("tab-general")
	tabAudio := app.Host.MustFind("tab-audio")
	tabVideo := app.Host.MustFind("tab-video")
	btnGeneral := app.Host.MustFind("btn-general")

	// Only 2 keyboard-tabbable controls in the entire view: [tab-general (1 stop for bar!), btn-general]!
	// Inactive tabs use FocusClick and hidden tab panels are skipped!
	tabbables := app.Host.FocusablesIn(app.Host.RootID())
	if len(tabbables) != 2 || tabbables[0].NodeID() != tabGeneral || tabbables[1].NodeID() != btnGeneral {
		t.Fatalf("expected strictly 2 tabbable stops [tab-general, btn-general], got %d", len(tabbables))
	}
	if app.Host.Node(tabAudio).Layout.FocusMode != style.FocusClick {
		t.Fatalf("expected inactive tab FocusClick, got %v", app.Host.Node(tabAudio).Layout.FocusMode)
	}

	// Focus active tab and press ArrowRight -> skips disabled "locked", activates & focuses "audio",
	// and moves the single FocusAll tab stop to "tab-audio"!
	app.Host.Focus(tabGeneral)
	app.SendKey(schema.KeyEvent{Key: "ArrowRight"})
	if activeSig.Get() != "audio" || app.Host.FocusedID() != tabAudio {
		t.Fatalf("expected ArrowRight to select & focus tab-audio, active=%q focused=%d", activeSig.Get(), app.Host.FocusedID())
	}
	if app.Host.Node(tabGeneral).Layout.FocusMode != style.FocusClick || app.Host.Node(tabAudio).Layout.FocusMode != style.FocusAll {
		t.Fatal("expected FocusAll roving tab stop transferred from tab-general to tab-audio")
	}

	// End -> jumps to "video"; Home -> jumps back to "general"; ArrowLeft wraps to "video"!
	app.SendKey(schema.KeyEvent{Key: "End"})
	if activeSig.Get() != "video" || app.Host.FocusedID() != tabVideo {
		t.Fatalf("expected End to select & focus tab-video, active=%q", activeSig.Get())
	}
	app.SendKey(schema.KeyEvent{Key: "Home"})
	if activeSig.Get() != "general" || app.Host.FocusedID() != tabGeneral {
		t.Fatalf("expected Home to select & focus tab-general, active=%q", activeSig.Get())
	}
	app.SendKey(schema.KeyEvent{Key: "ArrowLeft"})
	if activeSig.Get() != "video" || app.Host.FocusedID() != tabVideo {
		t.Fatalf("expected ArrowLeft wraparound to select & focus tab-video, active=%q", activeSig.Get())
	}

	// Verify TabsController avoids WalkNodesIn when Active matches an enabled tab,
	// and executes WalkNodesIn strictly once (not O(K)) on unmatched fallback.
	walkHost := &walkCountingHost{Host: gxtest.NewHost()}
	walkRT := signals.NewRuntime()
	walkActive := walkRT.NewSignal("t1")
	walkRoot := runtime.MountRoot(walkRT, walkHost, walkHost.RootID(), tkit.TTabs{}.
		WithActive(walkActive).
		WithBar(
			tkit.TTab{}.WithID("t1").WithLabel("T1"),
			tkit.TTab{}.WithID("t2").WithLabel("T2"),
			tkit.TTab{}.WithID("t3").WithLabel("T3"),
			tkit.TTab{}.WithID("t4").WithLabel("T4"),
			tkit.TTab{}.WithID("t5").WithLabel("T5"),
		))
	defer walkRoot.Destroy()
	if walkHost.walks != 0 {
		t.Fatalf("expected 0 WalkNodesIn on valid active tab mount, got %d", walkHost.walks)
	}
	walkActive.Set("t4")
	walkRoot.Flush()
	if walkHost.walks != 0 {
		t.Fatalf("expected 0 WalkNodesIn on valid active tab switch, got %d", walkHost.walks)
	}
	walkActive.Set("missing")
	walkRoot.Flush()
	if walkHost.walks != 1 {
		t.Fatalf("expected strictly 1 WalkNodesIn on unmatched active fallback across 5 tabs, got %d", walkHost.walks)
	}
}

type walkCountingHost struct {
	*gxtest.Host
	walks int
}

func (h *walkCountingHost) WalkNodesIn(root runtime.NodeID, visit func(runtime.NodeID)) {
	h.walks++
	h.Host.WalkNodesIn(root, visit)
}

func TestPhase3TMenuTypeaheadPageNavigationShortcutBadgeToastAriaAndKeyUp(t *testing.T) {
	srt := signals.NewRuntime()
	toastSvc := tkit.NewToastService(srt)
	menuOpen := srt.NewSignal(true)
	var picked string
	var keyUpKeys []string

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TToastViewport{},
		ui.Button("KeyTarget").TestID("keyup-btn").OnKeyUp(func(ev schema.KeyEvent) {
			keyUpKeys = append(keyUpKeys, ev.Key)
			ev.Consume()
		}),
		tkit.TMenu{}.
			WithOpen(menuOpen).
			WithItems([]tkit.MenuItem{
				{ID: "new", Label: "New File", Shortcut: "CmdOrCtrl+N"},
				{ID: "open", Label: "Open File", Shortcut: "CmdOrCtrl+O"},
				{ID: "save", Label: "Save"},
				{ID: "save_as", Label: "Save As"},
				{ID: "export", Label: "Export"},
				{ID: "exit", Label: "Exit"},
				{ID: "prefs", Label: "Preferences"},
				{ID: "print", Label: "Print"},
			}).
			WithSelect(func(id string) { picked = id }),
	), tkit.ToastToken.Bind(toastSvc))
	defer app.Destroy()

	// 1. Verify MenuItem.Shortcut badge Label mounted inside first Button without polluting Button's primary TextOf:
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "New File" {
		t.Fatalf("expected focused menu button text 'New File', got %q", got)
	}
	badgeKids := app.Host.ChildrenOf(app.Host.FocusedID())
	if len(badgeKids) != 1 || app.Host.TextOf(badgeKids[0]) != schema.MustParseShortcut("CmdOrCtrl+N").FormatDisplay() {
		t.Fatalf("expected right-aligned shortcut badge %q on 'New File' item, kids=%v",
			schema.MustParseShortcut("CmdOrCtrl+N").FormatDisplay(), badgeKids)
	}

	// 2. PageDown (+5 steps from index 0 -> index 5 "Exit") and PageUp (-5 steps -> index 0 "New File"):
	app.SendKey(schema.KeyEvent{Key: "PageDown"})
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Exit" {
		t.Fatalf("expected PageDown to jump 5 items to 'Exit', got %q", got)
	}
	app.SendKey(schema.KeyEvent{Key: "PageUp"})
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "New File" {
		t.Fatalf("expected PageUp to jump back to 'New File', got %q", got)
	}

	// 3. Repeated single-letter typeahead ("p", "p") cycles "Preferences" -> "Print":
	app.SendKey(schema.KeyEvent{Key: "P", Text: "p"})
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Preferences" {
		t.Fatalf("expected 1st 'p' typeahead to match 'Preferences', got %q", got)
	}
	app.SendKey(schema.KeyEvent{Key: "P", Text: "p"})
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Print" {
		t.Fatalf("expected 2nd 'p' typeahead to cycle to 'Print', got %q", got)
	}

	// 4. Space activates currently focused menu item ("Print") and closes TMenu:
	app.SendKey(schema.KeyEvent{Key: "Space"})
	if picked != "print" || menuOpen.Get() {
		t.Fatalf("expected Space to pick 'print' and close menu: picked=%q open=%v", picked, menuOpen.Get())
	}

	// 5. Toast item carries ariaLive="polite" and @KeyUp / SendKeyUp dispatches cleanly:
	toastSvc.Info("Saved colony")
	app.Flush()
	toastVP := app.Host.MustFind("ttoast-viewport")
	toastCard := app.Host.ChildrenOf(toastVP)[0]
	if got := app.Host.Node(toastCard).AriaLive(); got != "polite" {
		t.Fatalf("expected TToastViewport item AriaLive='polite', got %q", got)
	}

	keyBtn := app.Host.MustFind("keyup-btn")
	app.Host.Focus(keyBtn)
	if !app.SendKeyUp(schema.KeyEvent{Key: "Space"}) || len(keyUpKeys) != 1 || keyUpKeys[0] != "Space" {
		t.Fatalf("expected SendKeyUp to fire OnKeyUp('Space') and report consumed, got %+v", keyUpKeys)
	}
}

func TestPhase3AngularCDKMultiOverlayPopoverSelectMenuInDialogAndDynamicTabsOrder(t *testing.T) {
	srt := signals.NewRuntime()
	dlgOpen := srt.NewSignal(true)
	popOpen := srt.NewSignal(false)
	selOpen := srt.NewSignal(false)
	menuOpen := srt.NewSignal(false)
	selVal := srt.NewSignal("go")
	popFieldA := srt.NewSignal("")
	popFieldB := srt.NewSignal("")

	var (
		app             *gxtest.App
		dlgShortcutHits int
		popShortcutHits int
		reentrantOuter  bool
	)

	app = gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TDialog{}.
			WithOpen(dlgOpen).
			WithTitle("Multi-Overlay Modal").
			WithChildren(
				ui.Shortcut("CmdOrCtrl+S", func() { dlgShortcutHits++ }),
				tkit.TPopover{}.
					WithOpen(popOpen).
					WithTrigger(
						tkit.TButton{}.WithLabel("Edit Filter").WithTestID("pop-trigger").WithClick(func() { popOpen.Set(true) }),
					).
					WithContent(
						ui.VBox(
							ui.Shortcut("CmdOrCtrl+S", func() { popShortcutHits++ }),
							tkit.TInput{}.WithValue(popFieldA).WithTestID("pop-in-a"),
							tkit.TInput{}.WithValue(popFieldB).WithTestID("pop-in-b"),
							tkit.TButton{}.WithLabel("Jump External").WithTestID("pop-jump").WithClick(func() {
								// Explicitly move focus to dlg-save BEFORE closing popover -> ConditionalRestore MUST preserve it!
								app.Host.Focus(app.Host.MustFind("dlg-save"))
								popOpen.Set(false)
							}),
						),
					),
				tkit.TSelect{}.
					WithOpen(selOpen).
					WithSearchable(true).
					WithValue(selVal).
					WithOptions([]tkit.SelectOption{
						{Value: "go", Label: "Go"},
						{Value: "gd", Label: "GDScript"},
					}).
					WithTestID("searchable-select"),
				tkit.TMenu{}.
					WithOpen(menuOpen).
					WithTrigger(tkit.TButton{}.WithLabel("Actions").WithTestID("menu-trigger").WithClick(func() { menuOpen.Set(true) })).
					WithItems([]tkit.MenuItem{
						{ID: "dup", Label: "Duplicate"},
						{ID: "del", Label: "Delete"},
					}),
			).
			WithFooter(
				ui.Button("Save").TestID("dlg-save").OnKeyDown(func(ev schema.KeyEvent) {
					if ev.Key == "F2" {
						ev.Consume()
						// Re-entrant unconsumed key dispatch MUST NOT clobber outer ev.IsConsumed()!
						app.Host.DispatchKey(0, schema.KeyEvent{Key: "F3"})
						reentrantOuter = ev.IsConsumed()
					}
				}),
			),
	))
	defer app.Destroy()
	app.Shortcuts.SetOS("darwin")

	// 1. Open <TPopover> inside <TDialog>:
	//    - Auto-focuses first tabbable input (pop-in-a) inside TPopover.
	//    - Pressing Tab advances to pop-in-b -> pop-jump (NOT yanked back to tdialog-close!).
	//    - CmdOrCtrl+S inside TPopover fires popShortcutHits (NOT blocked by parent TDialog's OverlayRefToken!).
	popTrig := app.Host.MustFind("pop-trigger")
	app.Host.Focus(popTrig)
	app.Host.Click(popTrig)
	app.Flush()

	popInA := app.Host.ChildrenOf(app.Host.ChildrenOf(app.Host.MustFind("pop-in-a"))[0])[0]
	popInB := app.Host.ChildrenOf(app.Host.ChildrenOf(app.Host.MustFind("pop-in-b"))[0])[0]
	popJump := app.Host.MustFind("pop-jump")
	if app.Host.FocusedID() != popInA {
		t.Fatalf("expected TPopover autoFocus on pop-in-a (%d), got %d", popInA, app.Host.FocusedID())
	}
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if app.Host.FocusedID() != popInB {
		t.Fatalf("expected Tab inside TPopover-in-TDialog to move to pop-in-b (%d), got %d", popInB, app.Host.FocusedID())
	}
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if app.Host.FocusedID() != popJump {
		t.Fatalf("expected Tab inside TPopover-in-TDialog to move to pop-jump (%d), got %d", popJump, app.Host.FocusedID())
	}
	if !app.PressShortcut("CmdOrCtrl+S") || popShortcutHits != 1 || dlgShortcutHits != 0 {
		t.Fatalf("expected TPopover shortcut above TDialog to win LIFO and not be isolated: pop=%d dlg=%d", popShortcutHits, dlgShortcutHits)
	}

	// Escape closes TPopover and restores focus to pop-trigger inside TDialog!
	app.PressEscape()
	if popOpen.Get() || app.Host.FocusedID() != popTrig {
		t.Fatalf("expected Escape to close TPopover and restore focus to pop-trigger (%d), got %d", popTrig, app.Host.FocusedID())
	}
	app.AdvanceClock(150 * time.Millisecond)

	// Re-open TPopover and click "Jump External" (which explicitly focuses dlg-save before closing):
	// ConditionalRestore MUST NOT clobber explicit focus back onto pop-trigger!
	app.Host.Click(popTrig)
	app.Flush()
	dlgSave := app.Host.MustFind("dlg-save")
	app.Host.Click(app.Host.MustFind("pop-jump"))
	app.Flush()
	if app.Host.FocusedID() != dlgSave {
		t.Fatalf("expected ConditionalRestore to preserve explicit focus on dlg-save (%d), got %d", dlgSave, app.Host.FocusedID())
	}
	app.AdvanceClock(150 * time.Millisecond)

	// 2. Open Searchable <TSelect> inside <TDialog>:
	//    - Auto-focuses tselect-filter LineEdit!
	//    - Pressing Tab closes TSelect, restores focus to select trigger, AND advances to next TDialog stop (menu-trigger)!
	selTrig := app.Host.ChildrenOf(app.Host.MustFind("searchable-select"))[0]
	menuTrig := app.Host.MustFind("menu-trigger")
	app.Host.Focus(selTrig)
	app.Host.Click(selTrig)
	app.Flush()

	filterID := app.Host.MustFind("tselect-filter")
	if app.Host.FocusedID() != filterID {
		t.Fatalf("expected Searchable TSelect to auto-focus tselect-filter (%d), got %d", filterID, app.Host.FocusedID())
	}
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if selOpen.Get() {
		t.Fatal("expected Tab to close open TSelect dropdown (CloseOnTab)")
	}
	if app.Host.FocusedID() != menuTrig {
		t.Fatalf("expected Tab from TSelect to restore & advance to menu-trigger (%d), got %d", menuTrig, app.Host.FocusedID())
	}
	app.AdvanceClock(150 * time.Millisecond)

	// 3. Open <TMenu> inside <TDialog>:
	//    - Menu items have FocusClick (do not pollute FocusablesIn!).
	//    - Pressing Tab closes TMenu and advances from menu-trigger -> dlg-save!
	app.Host.Click(menuTrig)
	app.Flush()
	if !menuOpen.Get() {
		t.Fatal("expected TMenu open")
	}
	app.SendKey(schema.KeyEvent{Key: "Tab"})
	if menuOpen.Get() || app.Host.FocusedID() != dlgSave {
		t.Fatalf("expected Tab in TMenu to close menu and advance to dlg-save (%d), open=%v focused=%d",
			dlgSave, menuOpen.Get(), app.Host.FocusedID())
	}

	// 4. Verify re-entrant KeyEvent.Consume() depth isolation:
	app.SendKey(schema.KeyEvent{Key: "F2"})
	if !reentrantOuter {
		t.Fatal("expected outer KeyEvent.IsConsumed() preserved across re-entrant DispatchKey")
	}

	// 5. Dynamic @for <TTab> prepended at index 0 in visual order:
	type tabSpec struct{ id, label string }
	tabsSig := srt.NewSignal(
		[]tabSpec{{id: "b", label: "B"}, {id: "c", label: "C"}},
		signals.SignalOptions[[]tabSpec]{Equal: runtime.AlwaysUpdate[[]tabSpec]},
	)
	activeTab := srt.NewSignal("")
	tabsApp := gxtest.MountWithRuntime(srt, tkit.TTabs{}.
		WithActive(activeTab).
		WithBar(
			ui.For(tabsSig, func(it tabSpec) string { return it.id }, func(row *runtime.RowCtx[tabSpec, string]) runtime.View {
				id := row.Key()
				return tkit.TTab{}.
					WithID(id).
					WithLabel(func() string { return row.Item().label }).
					WithTestID("dtab-" + id)
			}),
		),
	)
	defer tabsApp.Destroy()

	// Initially Active == "" -> first visual tab "b" is the single FocusAll tab stop.
	if tabsApp.Host.Node(tabsApp.Host.MustFind("dtab-b")).Layout.FocusMode != style.FocusAll {
		t.Fatal("expected initial first tab dtab-b to own FocusAll")
	}
	// Prepend "a" at visual index 0!
	tabsSig.Set([]tabSpec{{id: "a", label: "A"}, {id: "b", label: "B"}, {id: "c", label: "C"}})
	tabsApp.Flush()

	tabA := tabsApp.Host.MustFind("dtab-a")
	tabB := tabsApp.Host.MustFind("dtab-b")
	if tabsApp.Host.Node(tabA).Layout.FocusMode != style.FocusAll || tabsApp.Host.Node(tabB).Layout.FocusMode != style.FocusClick {
		t.Fatal("expected prepending dtab-a at index 0 with Active=='' to transfer single FocusAll tab stop to dtab-a")
	}
	tabsApp.Host.Focus(tabA)
	tabsApp.SendKey(schema.KeyEvent{Key: "ArrowRight"})
	if activeTab.Get() != "b" || tabsApp.Host.FocusedID() != tabB {
		t.Fatalf("expected ArrowRight from prepended dtab-a to follow visual order to dtab-b, active=%q", activeTab.Get())
	}
}
