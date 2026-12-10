package tkit_test

import (
	"testing"
	"time"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestNestedTDialogAndTSelectLIFOEscapeAndTransitions(t *testing.T) {
	srt := signals.NewRuntime()
	dialogOpen := srt.NewSignal(true)
	selectedLang := srt.NewSignal("go")

	app := gxtest.MountWithRuntime(srt, tkit.TDialog{
		Open:  runtime.Bind[bool](dialogOpen),
		Title: runtime.V("Settings"),
		Children: tkit.TSelect{
			Options: runtime.V([]tkit.SelectOption{
				{Value: "go", Label: "Go 1.27"},
				{Value: "gd", Label: "GDScript"},
			}),
			Value:      runtime.Bind[string](selectedLang),
			Searchable: runtime.V(true),
			Mods:       runtime.Mods{TestID: "lang-select"},
		},
	})
	defer app.Destroy()

	if _, ok := app.Host.FindByTestID("tdialog-card"); !ok {
		t.Fatal("expected TDialog mounted in OverlayRoot")
	}

	selBox := app.Host.MustFind("lang-select")
	triggerBtn := app.Host.ChildrenOf(selBox)[0]
	app.Host.Click(triggerBtn)
	app.Flush()
	if _, ok := app.Host.FindByTestID("tselect-popup"); !ok {
		t.Fatal("expected TSelect popup opened")
	}

	// Escape #1 -> MUST close ONLY topmost TSelect dropdown, keeping TDialog open!
	if !app.PressEscape() {
		t.Fatal("expected Escape #1 consumed by TSelect")
	}
	app.AdvanceClock(150 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("tselect-popup"); ok {
		t.Fatal("expected TSelect popup closed after Escape #1")
	}
	if !dialogOpen.Get() {
		t.Fatal("TDialog should STILL be open after Escape #1 closed TSelect")
	}

	// Escape #2 -> closes TDialog (held over 150ms scale transition).
	if !app.PressEscape() {
		t.Fatal("expected Escape #2 consumed by TDialog")
	}
	if dialogOpen.Get() {
		t.Fatal("expected dialogOpen signal false")
	}
	app.AdvanceClock(50 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("tdialog-card"); !ok {
		t.Fatal("expected TDialog node held during 150ms scale leave transition")
	}
	app.AdvanceClock(120 * time.Millisecond)
	if _, ok := app.Host.FindByTestID("tdialog-card"); ok {
		t.Fatal("expected TDialog freed after transition finished")
	}
}

func TestGapCPopupAutoFlipAndDynamicResizeReanchor(t *testing.T) {
	srt := signals.NewRuntime()
	valSig := srt.NewSignal("a")
	popOpen := srt.NewSignal(false)
	menuOpen := srt.NewSignal(false)

	// Default viewport is 1280x720; default AnchorConfig has Placement=BottomStart, Gap=6, ViewportMargin=8.
	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TSelect{
			Options: runtime.V([]tkit.SelectOption{
				{Value: "a", Label: "Option A"},
				{Value: "b", Label: "Option B"},
			}),
			Value: runtime.Bind[string](valSig),
			Mods:  runtime.Mods{TestID: "br-select"},
		},
		tkit.TPopover{
			Open:    runtime.Bind[bool](popOpen),
			Trigger: ui.Button("PopTrigger"),
			Content: ui.Label("Popover Body").MinSize(220, 140),
			Mods:    runtime.Mods{TestID: "br-popover"},
		},
		tkit.TMenu{
			Open:      runtime.Bind[bool](menuOpen),
			Placement: runtime.V(headless.RightStart),
			Gap:       runtime.V(float32(10)),
			Trigger:   ui.Button("MenuTrigger"),
			Items: runtime.V([]tkit.MenuItem{
				{ID: "one", Label: "Command One"},
				{ID: "two", Label: "Command Two"},
			}),
			Mods: runtime.Mods{TestID: "br-menu"},
		},
		tkit.TTooltip{
			Text:     runtime.V("Edge-aware hover hint"),
			Children: ui.Button("HoverTarget"),
			Mods:     runtime.Mods{TestID: "br-tooltip"},
		},
	))
	defer app.Destroy()

	vp := app.Host.ViewportRect()
	if vp.Size.X != 1280 || vp.Size.Y != 720 {
		t.Fatalf("unexpected default viewport: %+v", vp)
	}

	// Place all 4 triggers near the bottom-right corner of the 1280x720 viewport:
	// Rect{Pos: (1180, 680), Size: (80, 28)} leaves only 12px below and 20px to the right!
	trigRect := style.Rect{Pos: style.V2(1180, 680), Size: style.V2(80, 28)}

	selRoot := app.Host.MustFind("br-select")
	selTrigBtn := app.Host.ChildrenOf(selRoot)[0]
	app.Host.SetMockGeometry(selTrigBtn, trigRect, trigRect.Size)

	popRoot := app.Host.MustFind("br-popover")
	popTrigBox := app.Host.ChildrenOf(popRoot)[0]
	app.Host.SetMockGeometry(popTrigBox, trigRect, trigRect.Size)

	menuRoot := app.Host.MustFind("br-menu")
	menuTrigBox := app.Host.ChildrenOf(menuRoot)[0]
	app.Host.SetMockGeometry(menuTrigBox, trigRect, trigRect.Size)

	tipTrigBox := app.Host.MustFind("br-tooltip")
	app.Host.SetMockGeometry(tipTrigBox, trigRect, trigRect.Size)

	// 1. TSelect (opened via internal trigger Click) -> auto-flips BottomStart -> TopStart & clamps X!
	app.Host.Click(selTrigBtn)
	app.Flush()
	selPopup := app.Host.MustFind("tselect-popup")
	selSize := app.Host.CombinedMinSize(selPopup)
	wantSel := headless.ComputePlacement(trigRect, selSize, vp, headless.BottomStart, 6, 8)
	gotSelPos := app.Host.GlobalRect(selPopup).Pos
	if !wantSel.Flipped || wantSel.Placement != headless.TopStart {
		t.Fatalf("expected TSelect ComputePlacement to flip to TopStart, got %+v", wantSel)
	}
	if gotSelPos == (style.Vec2{}) || gotSelPos != wantSel.Pos {
		t.Fatalf("TSelect popup pos=%+v, want exact auto-flipped %+v", gotSelPos, wantSel.Pos)
	}

	// Dynamic ResizeNode on TSelect popup (simulating searchable filter shrinking/growing list) -> live re-anchor!
	resizedSel := style.V2(240, 180)
	app.Host.ResizeNode(selPopup, resizedSel)
	wantSelResized := headless.ComputePlacement(trigRect, resizedSel, vp, headless.BottomStart, 6, 8)
	if got := app.Host.GlobalRect(selPopup).Pos; got != wantSelResized.Pos {
		t.Fatalf("TSelect after ResizeNode pos=%+v, want %+v", got, wantSelResized.Pos)
	}
	app.PressEscape()
	app.AdvanceClock(150 * time.Millisecond)

	// 2. TPopover (opened via external Open signal) -> synchronous same-frame auto-flip + live ResizeNode!
	popOpen.Set(true)
	app.Flush()
	popCard := app.Host.MustFind("tpopover-card")
	popSize := app.Host.CombinedMinSize(popCard)
	wantPop := headless.ComputePlacement(trigRect, popSize, vp, headless.BottomStart, 6, 8)
	if got := app.Host.GlobalRect(popCard).Pos; got == (style.Vec2{}) || got != wantPop.Pos {
		t.Fatalf("TPopover pos=%+v, want %+v", got, wantPop.Pos)
	}
	app.Host.ResizeNode(popCard, style.V2(300, 210))
	wantPopResized := headless.ComputePlacement(trigRect, style.V2(300, 210), vp, headless.BottomStart, 6, 8)
	if got := app.Host.GlobalRect(popCard).Pos; got != wantPopResized.Pos {
		t.Fatalf("TPopover after ResizeNode pos=%+v, want %+v", got, wantPopResized.Pos)
	}
	popOpen.Set(false)
	app.AdvanceClock(150 * time.Millisecond)

	// 3. TMenu (configured with Placement=RightStart, Gap=10 near right edge) -> auto-flips to LeftStart!
	menuOpen.Set(true)
	app.Flush()
	menuPanel := app.Host.MustFind("tmenu-panel")
	menuSize := app.Host.CombinedMinSize(menuPanel)
	wantMenu := headless.ComputePlacement(trigRect, menuSize, vp, headless.RightStart, 10, 8)
	if !wantMenu.Flipped || wantMenu.Placement != headless.LeftStart {
		t.Fatalf("expected RightStart TMenu near right edge to flip to LeftStart, got %+v", wantMenu)
	}
	if got := app.Host.GlobalRect(menuPanel).Pos; got == (style.Vec2{}) || got != wantMenu.Pos {
		t.Fatalf("TMenu pos=%+v, want %+v", got, wantMenu.Pos)
	}
	app.Host.ResizeNode(menuPanel, style.V2(220, 160))
	wantMenuResized := headless.ComputePlacement(trigRect, style.V2(220, 160), vp, headless.RightStart, 10, 8)
	if got := app.Host.GlobalRect(menuPanel).Pos; got != wantMenuResized.Pos {
		t.Fatalf("TMenu after ResizeNode pos=%+v, want %+v", got, wantMenuResized.Pos)
	}
	menuOpen.Set(false)
	app.AdvanceClock(150 * time.Millisecond)

	// 4. TTooltip (opened via PointerEnter hover) -> auto-flips above/left & re-anchors on ResizeNode!
	app.Host.PointerEnter(tipTrigBox)
	app.Flush()
	tipCard := app.Host.MustFind("ttooltip-card")
	tipSize := app.Host.CombinedMinSize(tipCard)
	wantTip := headless.ComputePlacement(trigRect, tipSize, vp, headless.BottomStart, 6, 8)
	if got := app.Host.GlobalRect(tipCard).Pos; got == (style.Vec2{}) || got != wantTip.Pos {
		t.Fatalf("TTooltip pos=%+v, want %+v", got, wantTip.Pos)
	}
	app.Host.ResizeNode(tipCard, style.V2(190, 64))
	wantTipResized := headless.ComputePlacement(trigRect, style.V2(190, 64), vp, headless.BottomStart, 6, 8)
	if got := app.Host.GlobalRect(tipCard).Pos; got != wantTipResized.Pos {
		t.Fatalf("TTooltip after ResizeNode pos=%+v, want %+v", got, wantTipResized.Pos)
	}
}

func TestGapDTDialogModalFocusRingWraparoundAndRestoreFocus(t *testing.T) {
	srt := signals.NewRuntime()
	dialogOpen := srt.NewSignal(false)
	nameSig := srt.NewSignal("Colony")
	agreeSig := srt.NewSignal(false)

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TButton{
			Label: runtime.V("Open Modal"),
			Click: func() { dialogOpen.Set(true) },
			Mods:  runtime.Mods{TestID: "outside-trigger"},
		},
		tkit.TButton{
			Label: runtime.V("Background Button"),
			Mods:  runtime.Mods{TestID: "outside-other"},
		},
		tkit.TDialog{
			Open:  runtime.Bind[bool](dialogOpen),
			Title: runtime.V("Accessibility Modal"),
			Children: runtime.Fragment(
				tkit.TInput{
					Value: runtime.Bind[string](nameSig),
					Mods:  runtime.Mods{TestID: "dlg-input-wrap"},
				},
				tkit.TButton{
					Label:    runtime.V("Disabled Action"),
					Disabled: runtime.V(true),
					Mods:     runtime.Mods{TestID: "dlg-btn-disabled"},
				},
				tkit.TCheckbox{
					Checked: runtime.Bind[bool](agreeSig),
					Label:   runtime.V("Confirm"),
					Mods:    runtime.Mods{TestID: "dlg-checkbox"},
				},
			),
			Footer: tkit.TButton{
				Label:   runtime.V("Save"),
				Variant: runtime.V(tkit.VariantPrimary),
				Mods:    runtime.Mods{TestID: "dlg-btn-save"},
			},
		},
	))
	defer app.Destroy()

	outsideTrigger := app.Host.MustFind("outside-trigger")
	app.Host.Focus(outsideTrigger)
	if app.Host.FocusedID() != outsideTrigger {
		t.Fatal("expected outside-trigger focused before opening modal")
	}

	// Open modal via trigger click -> initial focus moves inside TDialog!
	app.Host.Click(outsideTrigger)
	app.Flush()

	closeBtn := app.Host.MustFind("tdialog-close")
	inpWrap := app.Host.MustFind("dlg-input-wrap")
	lineEdit := app.Host.ChildrenOf(app.Host.ChildrenOf(inpWrap)[0])[0]
	checkbox := app.Host.MustFind("dlg-checkbox")
	saveBtn := app.Host.MustFind("dlg-btn-save")

	// Expected active focus ring inside TDialog (skipping dlg-btn-disabled, excluding outside-*):
	// [0: closeBtn, 1: lineEdit, 2: checkbox, 3: saveBtn]
	ring := []runtime.NodeID{closeBtn, lineEdit, checkbox, saveBtn}
	if app.Host.FocusedID() != ring[0] {
		t.Fatalf("initial modal focus=%d, want closeBtn=%d", app.Host.FocusedID(), ring[0])
	}

	// Tab forward through the entire ring and verify wraparound from saveBtn -> closeBtn!
	for step := 1; step <= len(ring); step++ {
		app.Host.DispatchKey(0, schema.KeyEvent{Key: "Tab"})
		want := ring[step%len(ring)]
		if got := app.Host.FocusedID(); got != want {
			t.Fatalf("after Tab #%d: focused=%d, want=%d", step, got, want)
		}
	}

	// Shift+Tab backward from closeBtn -> wraps to saveBtn, then checkbox, lineEdit, closeBtn!
	for step := len(ring) - 1; step >= 0; step-- {
		app.Host.DispatchKey(0, schema.KeyEvent{Key: "Tab", Shift: true})
		want := ring[step]
		if got := app.Host.FocusedID(); got != want {
			t.Fatalf("after Shift+Tab to idx %d: focused=%d, want=%d", step, got, want)
		}
	}

	// Close modal via Escape key on currently focused modal control -> RestoreFocus returns to outsideTrigger!
	app.Host.PressKey(0, "Escape")
	app.Flush()
	if dialogOpen.Get() {
		t.Fatal("expected Escape inside modal to dismiss TDialog")
	}
	if got := app.Host.FocusedID(); got != outsideTrigger {
		t.Fatalf("expected RestoreFocus back to outsideTrigger (%d), got %d", outsideTrigger, got)
	}
}

func TestGapDTMenuKeyboardNavigationSkippingDisabledAndSeparators(t *testing.T) {
	srt := signals.NewRuntime()
	menuOpen := srt.NewSignal(true)
	var picked string

	app := gxtest.MountWithRuntime(srt, tkit.TMenu{
		Open: runtime.Bind[bool](menuOpen),
		Items: runtime.V([]tkit.MenuItem{
			{ID: "locked", Label: "Locked", Disabled: true},
			{ID: "new", Label: "New File"},
			{Separator: true},
			{ID: "paste", Label: "Paste", Disabled: true},
			{ID: "export", Label: "Export"},
			{ID: "quit", Label: "Quit"},
		}),
		Select: func(id string) { picked = id },
	})
	defer app.Destroy()

	// Initial open skips disabled [0] ("Locked") and focuses [1] ("New File").
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "New File" {
		t.Fatalf("initial menu focus=%q, want 'New File'", got)
	}

	// ArrowDown skips Separator [2] and Disabled [3] ("Paste") -> lands on [4] ("Export").
	app.Host.PressKey(0, "ArrowDown")
	app.Flush()
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Export" {
		t.Fatalf("after 1st ArrowDown focus=%q, want 'Export'", got)
	}

	// ArrowDown -> lands on [5] ("Quit").
	app.Host.PressKey(0, "ArrowDown")
	app.Flush()
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Quit" {
		t.Fatalf("after 2nd ArrowDown focus=%q, want 'Quit'", got)
	}

	// ArrowDown wraps around, skipping Disabled [0] -> lands on [1] ("New File").
	app.Host.PressKey(0, "ArrowDown")
	app.Flush()
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "New File" {
		t.Fatalf("after wrap ArrowDown focus=%q, want 'New File'", got)
	}

	// ArrowUp wraps backward -> lands on [5] ("Quit").
	app.Host.PressKey(0, "ArrowUp")
	app.Flush()
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Quit" {
		t.Fatalf("after wrap ArrowUp focus=%q, want 'Quit'", got)
	}

	// Home -> jumps to first enabled [1] ("New File").
	app.Host.PressKey(0, "Home")
	app.Flush()
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "New File" {
		t.Fatalf("after Home focus=%q, want 'New File'", got)
	}

	// End -> jumps to last enabled [5] ("Quit").
	app.Host.PressKey(0, "End")
	app.Flush()
	if got := app.Host.TextOf(app.Host.FocusedID()); got != "Quit" {
		t.Fatalf("after End focus=%q, want 'Quit'", got)
	}

	// Enter -> fires Select("quit") and closes TMenu!
	app.Host.PressKey(0, "Enter")
	app.Flush()
	if picked != "quit" {
		t.Fatalf("expected Enter to emit Select('quit'), got %q", picked)
	}
	if menuOpen.Get() {
		t.Fatal("expected Enter selection to close TMenu")
	}

	// Reopen and press Escape -> closes without changing picked!
	menuOpen.Set(true)
	app.Flush()
	app.Host.PressKey(0, "Escape")
	app.Flush()
	if menuOpen.Get() || picked != "quit" {
		t.Fatalf("expected Escape to close TMenu without firing Select, open=%v picked=%q", menuOpen.Get(), picked)
	}
}

func TestNestedTMenuSkipSelfDIAndToastService(t *testing.T) {
	srt := signals.NewRuntime()
	toastSvc := tkit.NewToastService(srt)
	parentOpen := srt.NewSignal(true)
	subOpen := srt.NewSignal(true)
	var picked string

	app := gxtest.MountWithRuntime(srt, ui.VBox(
		tkit.TToastViewport{},
		tkit.TMenu{
			Open: runtime.Bind[bool](parentOpen),
			Trigger: tkit.TMenu{
				Open:   runtime.Bind[bool](subOpen),
				Items:  runtime.V([]tkit.MenuItem{{ID: "cut", Label: "Cut"}}),
				Select: func(id string) { picked = id; toastSvc.Success("Picked " + id) },
			},
			Items: runtime.V([]tkit.MenuItem{{ID: "root", Label: "Root"}}),
		},
	), tkit.ToastToken.Bind(toastSvc))
	defer app.Destroy()

	// Selecting "Cut" in the nested submenu closes BOTH subOpen and parentOpen via MenuToken.TryInjectSkipSelf!
	// Focused item is "Cut" or "Root"; trigger Enter on the submenu item button:
	for _, panelID := range app.Host.ChildrenOf(app.Host.OverlayID()) {
		kids := app.Host.ChildrenOf(panelID)
		if len(kids) == 0 {
			continue
		}
		for _, btn := range app.Host.ChildrenOf(kids[0]) {
			if app.Host.TextOf(btn) == "Cut" {
				app.Host.Click(btn)
			}
		}
	}
	app.Flush()
	if picked != "cut" || subOpen.Get() || parentOpen.Get() {
		t.Fatalf("expected nested TMenu pick to close entire menu tree: picked=%q sub=%v parent=%v", picked, subOpen.Get(), parentOpen.Get())
	}
	if len(toastSvc.Items.Get()) != 1 {
		t.Fatalf("expected 1 toast pushed, got %d", len(toastSvc.Items.Get()))
	}
}
