// Package app provides the interactive gx Component Gallery view shared between
// the standalone Godot 4.8 launcher and headless integration tests.
package app

import (
	"cmp"
	"fmt"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/godot/examples/gallery/components"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// ThemeControllerToken exposes the writable root Theme signal to gallery controls via DI.
var ThemeControllerToken = runtime.NewToken[*signals.Signal[style.Tokens]]("gallery.ThemeController")

var confirmBackdropClass = style.NewClass("gallery.confirmBackdrop",
	style.Bg(style.HexA(0x00000099)),
)

type VirtualLogRow struct {
	Index     int
	Subsystem string
	LatencyUs int
}

type ServiceMetricRow struct {
	Name   string
	Status string
	CPU    float64
	Nodes  int
}

type galleryViewState struct {
	origin            runtime.Origin
	themeCtrl         *signals.Signal[style.Tokens]
	toasts            *tkit.ToastService
	activeTab         *signals.Signal[string]
	projectName       *signals.Signal[string]
	autoSave          *signals.Signal[bool]
	telemetry         *signals.Signal[bool]
	volume            *signals.Signal[float64]
	selectedBackend   *signals.Signal[string]
	podBay            *signals.Signal[string]
	podTicks          *signals.Signal[int]
	modalOpen         *signals.Signal[bool]
	paletteOpen       *signals.Signal[bool]
	lastOverlayResult *signals.Signal[string]
	treeSpec          *signals.Signal[schema.TreeSpec]

	backendOptions  []tkit.SelectOption
	paletteCommands []components.PaletteCommand
	trustedDoc      richtext.Doc
}

func (g *GalleryView) Init(c *runtime.Ctx) {
	g.origin = c.Origin()
	g.themeCtrl, _ = ThemeControllerToken.TryInject(c)
	g.toasts = tkit.ToastToken.Inject(c)

	g.activeTab = runtime.Signal(c, "controls")
	g.projectName = runtime.Signal(c, "Asteroid Alpha")
	g.autoSave = runtime.Signal(c, true)
	g.telemetry = runtime.Signal(c, true)
	g.volume = runtime.Signal(c, 75.0)
	g.selectedBackend = runtime.Signal(c, "godot48")
	g.podBay = runtime.Signal(c, "A")
	g.podTicks = runtime.Signal(c, 1)
	g.modalOpen = runtime.Signal(c, false)
	g.paletteOpen = runtime.Signal(c, false)
	g.lastOverlayResult = runtime.Signal(c, "Overlay result: none")

	// Component-scoped keyboard shortcuts (auto-unregistered on destroy, isolated under active modals).
	headless.BindShortcut(c, "CmdOrCtrl+P", g.openPalette)
	headless.BindShortcut(c, "CmdOrCtrl+T", g.toggleTheme)
	headless.BindShortcut(c, "CmdOrCtrl+M", g.openSettingsModal)
	headless.BindShortcut(c, "CmdOrCtrl+K", g.openConfirmOverlay)
	headless.BindShortcut(c, "CmdOrCtrl+R", g.resetDefaults)

	g.backendOptions = []tkit.SelectOption{
		{Value: "godot48", Label: "Godot 4.8 + graphics.gd"},
		{Value: "gxtest", Label: "Pure-Go Headless gxtest"},
		{Value: "custom", Label: "Custom Retained Host"},
	}
	g.paletteCommands = []components.PaletteCommand{
		{ID: "tab:controls", Category: "Navigate", Label: "Go to Inputs & Overlays"},
		{ID: "tab:portals", Category: "Navigate", Label: "Go to Portals & C++ Choreography"},
		{ID: "tab:data", Category: "Navigate", Label: "Go to 100k Virtual List & Table"},
		{ID: "tab:hierarchy", Category: "Navigate", Label: "Go to Hierarchy & Mission Task Board"},
		{ID: "tab:richtext", Category: "Navigate", Label: "Go to RichText & Crash Isolation"},
		{ID: "act:theme", Category: "Theme", Label: "Toggle Dark / Light Theme", Shortcut: "⌘T"},
		{ID: "act:confirm", Category: "Overlay", Label: "Open Confirm Deployment Dialog", Shortcut: "⌘K"},
		{ID: "act:alert", Category: "Overlay", Label: "Open Critical Alert Dialog"},
		{ID: "act:modal", Category: "Overlay", Label: "Open Nested FocusTrap Modal", Shortcut: "⌘M"},
		{ID: "act:reset", Category: "State", Label: "Reset Colony Defaults", Shortcut: "⌘R"},
	}
	g.treeSpec = runtime.Signal(c, schema.TreeSpec{
		Columns:             []schema.TreeColumn{{Title: "Component / Module", Expand: true}, {Title: "Track", MinWidth: 90}},
		HideRoot:            true,
		ColumnTitlesVisible: true,
		SelectedKey:         "gallery",
		Rows: []schema.TreeRow{
			{
				Key:   "gallery",
				Cells: []string{"gallery/app (Composed Multi-Component Shell)", ".gx + Go"},
				Children: []schema.TreeRow{
					{Key: "header", Cells: []string{"GalleryHeader + ColonyKpiStrip", ".gx"}, Selectable: true},
					{Key: "controls", Cells: []string{"ControlsSection (Two-Way + Tooltips + Overlays)", ".gx"}, Selectable: true},
					{Key: "portals", Cells: []string{"PortalsChoreoSection (NodePortal + C++ Tween)", ".gx"}, Selectable: true},
					{Key: "taskboard", Cells: []string{"ColonyTaskBoard (Pure-Go ui.Comp <-> .gx)", "Pure Go"}, Selectable: true},
				},
			},
			{
				Key:   "components",
				Cells: []string{"gallery/components (Reusable Custom Widgets)", ".gx"},
				Children: []schema.TreeRow{
					{Key: "statcard", Cells: []string{"StatCard + StatusPill + SegmentedControl", ".gx"}, Selectable: true},
					{Key: "palette", Cells: []string{"CommandPalette (Search + Arrow Navigation)", ".gx"}, Selectable: true},
				},
			},
		},
	})

	g.trustedDoc = richtext.New(
		richtext.Heading(2, richtext.Text("Multi-Node Typed RichText AST")),
		richtext.Paragraph(style.AlignStart,
			richtext.Text("Supports "),
			richtext.Bold(richtext.Text("bold")),
			richtext.Text(", "),
			richtext.Italic(richtext.Text("italic")),
			richtext.Text(", "),
			richtext.Code("inline code"),
			richtext.Text(", and clickable "),
			richtext.Colored(style.Hex(0x818CF8), richtext.Link("doc", "architecture", "Click to inspect spec", richtext.Text("architecture spec"))),
			richtext.Text(" / "),
			richtext.Colored(style.Hex(0x34D399), richtext.Link("action", "open-portals", "Jump to Portals tab", richtext.Text("jump to Portals tab"))),
			richtext.Text("."),
		),
		richtext.BulletList(
			[]richtext.Node{richtext.Text("Zero raw BBCode concatenation or injection vectors")},
			[]richtext.Node{richtext.Text("15 distinct sealed Node structs with O(N) structural equality")},
		),
	)
}

func (g *GalleryView) isDarkTheme() bool {
	if g.themeCtrl == nil {
		return true
	}
	return g.themeCtrl.Get().Name != "gx-light"
}

func (g *GalleryView) themeLabel() string {
	if g.isDarkTheme() {
		return "DarkTokens (#0F1117)"
	}
	return "LightTokens (#F8FAFC)"
}

func (g *GalleryView) toggleThemeButtonText() string {
	if g.isDarkTheme() {
		return "Light Theme"
	}
	return "Dark Theme"
}

func (g *GalleryView) toggleTheme() {
	if g.themeCtrl == nil {
		return
	}
	if g.isDarkTheme() {
		g.themeCtrl.Set(style.LightTokens())
	} else {
		g.themeCtrl.Set(style.DarkTokens())
	}
}

func (g *GalleryView) selectTab(tabID string) {
	g.activeTab.Set(tabID)
}

func (g *GalleryView) openPalette()        { g.paletteOpen.Set(true) }
func (g *GalleryView) openSettingsModal()  { g.modalOpen.Set(true) }
func (g *GalleryView) closeSettingsModal() { g.modalOpen.Set(false) }

func (g *GalleryView) pushSampleToast() {
	g.toasts.Success("Signal Toast delivered via hierarchical ToastToken DI!")
}

func (g *GalleryView) resetDefaults() {
	g.projectName.Set("Asteroid Alpha")
	g.volume.Set(75.0)
	g.autoSave.Set(true)
	g.toasts.Info("Restored default colony configuration")
}

func (g *GalleryView) overlayResultText() string {
	return g.lastOverlayResult.Get()
}

func (g *GalleryView) onPaletteCommand(cmdID string) {
	switch cmdID {
	case "tab:controls":
		g.activeTab.Set("controls")
	case "tab:portals":
		g.activeTab.Set("portals")
	case "tab:data":
		g.activeTab.Set("data")
	case "tab:hierarchy":
		g.activeTab.Set("hierarchy")
	case "tab:richtext":
		g.activeTab.Set("richtext")
	case "act:theme":
		g.toggleTheme()
	case "act:confirm":
		g.openConfirmOverlay()
	case "act:alert":
		g.openAlertOverlay()
	case "act:modal":
		g.openSettingsModal()
	case "act:reset":
		g.resetDefaults()
	}
}

func (g *GalleryView) openConfirmOverlay() {
	content := portal.NewComponentPortal(ui.Comp("ConfirmDeployModal", func(c *runtime.Ctx) runtime.View {
		inj := c.Injector()
		ovRef := headless.OverlayRefToken.Inject(c)
		var cardRef runtime.Ref[runtime.ControlHandle]
		ovRef.SetPanelRef(&cardRef)
		proj := ""
		c.Runtime().UntrackDo(func() {
			proj = g.projectName.Get()
		})
		return ui.Panel(
			ui.Center(
				ui.VBox(
					tkit.TCard{}.
						WithTitle("Confirm Colony Deployment").
						WithTestID("confirm-overlay-card").
						WithChildren(
							ui.Label(fmt.Sprintf("Deploy configuration for %q with Godot 4.8 FocusTrap?", proj)),
							ui.HBox(
								tkit.TButton{}.
									WithLabel("Cancel").
									WithClick(func() { headless.CloseOverlay(inj) }).
									WithTestID("confirm-overlay-cancel"),
								tkit.TButton{}.
									WithLabel("Deploy").
									WithVariant(tkit.VariantPrimary).
									WithClick(func() { headless.CloseOverlayWith(inj, "deployed:"+proj) }).
									WithTestID("confirm-overlay-accept"),
							).Gap(8),
						),
				).Ref(&cardRef).Transition(anim.Scale(140*time.Millisecond, 0.95)),
			).ExpandBoth(),
		).Class(confirmBackdropClass).ExpandBoth()
	}), portal.WithTransition(anim.Fade(140*time.Millisecond)))

	ref := headless.OpenOverlay[string](g.origin, content, headless.ModalOverlayConfig())
	ref.OnClosed(func(res string, ok bool) {
		if ok {
			g.lastOverlayResult.Set("Overlay result: " + res)
			g.toasts.Success("Confirmed: " + res)
		} else {
			g.lastOverlayResult.Set("Overlay result: dismissed")
		}
	})
}

func (g *GalleryView) openAlertOverlay() {
	content := portal.NewComponentPortal(ui.Comp("CriticalAlertModal", func(c *runtime.Ctx) runtime.View {
		inj := c.Injector()
		ovRef := headless.OverlayRefToken.Inject(c)
		var cardRef runtime.Ref[runtime.ControlHandle]
		ovRef.SetPanelRef(&cardRef)
		return ui.Panel(
			ui.Center(
				ui.VBox(
					tkit.TCard{}.
						WithTitle("Reactor Pressure Alert (Locked Backdrop)").
						WithTestID("alert-overlay-card").
						WithChildren(
							ui.Label("Outside clicks are blocked by AlertOverlayConfig — click Acknowledge or press Escape."),
							ui.HBox(
								tkit.TButton{}.
									WithLabel("Acknowledge").
									WithVariant(tkit.VariantDanger).
									WithClick(func() { headless.CloseOverlayWith(inj, "alert-acknowledged") }).
									WithTestID("alert-overlay-ack"),
							).Gap(8),
						),
				).Ref(&cardRef).Transition(anim.Scale(140*time.Millisecond, 0.95)),
			).ExpandBoth(),
		).Class(confirmBackdropClass).ExpandBoth()
	}), portal.WithTransition(anim.Fade(140*time.Millisecond)))

	ref := headless.OpenOverlay[string](g.origin, content, headless.AlertOverlayConfig())
	ref.OnClosed(func(res string, ok bool) {
		if ok {
			g.lastOverlayResult.Set("Overlay result: " + res)
			g.toasts.Info("Alert resolved: " + res)
		} else {
			g.lastOverlayResult.Set("Overlay result: alert escaped")
		}
	})
}

func (g *GalleryView) onTreeSelect(key string) {
	g.toasts.Info("Selected component node: " + key)
}

func (g *GalleryView) onRichLinkClick(ev schema.MetaLinkEvent) {
	if ev.Kind == "action" && ev.Payload == "open-portals" {
		g.activeTab.Set("portals")
		g.toasts.Info("Navigated to Portals & C++ Choreography tab")
		return
	}
	g.toasts.Info(fmt.Sprintf("RichText link -> %s:%s", ev.Kind, ev.Payload))
}

// BuildGalleryRoot constructs the composed GalleryView wired with its 100,000-row
// TVirtualList, interactive sortable TTable, Pure-Go ColonyTaskBoard, and TErrorBoundary demo.
func BuildGalleryRoot(srt *signals.Runtime) runtime.View {
	const totalVirtual = 100_000
	subsystems := [4]string{"runtime.Flush", "headless.HeightTree", "godot.ThemeCache", "compiler.vet"}
	vData := make([]VirtualLogRow, totalVirtual)
	for i := 0; i < totalVirtual; i++ {
		vData[i] = VirtualLogRow{
			Index:     i,
			Subsystem: subsystems[i&3],
			LatencyUs: 12 + (i*7)%85,
		}
	}
	vRowsSig := srt.NewSignal(vData, signals.SignalOptions[[]VirtualLogRow]{Equal: runtime.AlwaysUpdate[[]VirtualLogRow]})

	defaultMetrics := func() []ServiceMetricRow {
		return []ServiceMetricRow{
			{Name: "Block Reconciler", Status: "Active", CPU: 0.06, Nodes: 42},
			{Name: "Virtual Viewport", Status: "Pooled", CPU: 0.14, Nodes: 24},
			{Name: "Inactive Tab #2", Status: "Suspended", CPU: 0.00, Nodes: 18},
			{Name: "Theme Cache", Status: "Cached", CPU: 0.01, Nodes: 14},
		}
	}
	tRowsSig := srt.NewSignal(defaultMetrics(), signals.SignalOptions[[]ServiceMetricRow]{Equal: runtime.AlwaysUpdate[[]ServiceMetricRow]})
	spikeStep := 0

	tasksSig := srt.NewSignal([]ColonyTask{
		{ID: 1, Title: "Calibrate O2 Scrubber Loop", Priority: "online", Done: true},
		{ID: 2, Title: "Verify FocusTrap & Subtree Tooltips", Priority: "accent", Done: true},
		{ID: 3, Title: "Deploy Solar Array Telemetry", Priority: "warn", Done: false},
	}, signals.SignalOptions[[]ColonyTask]{Equal: runtime.AlwaysUpdate[[]ColonyTask]})

	completedSig := srt.NewComputed(func() int {
		n := 0
		for _, t := range tasksSig.Get() {
			if t.Done {
				n++
			}
		}
		return n
	})
	totalTasksSig := srt.NewComputed(func() int {
		return len(tasksSig.Get())
	})

	crashArmed := srt.NewSignal(false)

	virtualDemo := tkit.TVirtualList[VirtualLogRow]{
		Items:          runtime.S[[]VirtualLogRow](vRowsSig),
		RowHeight:      28,
		ViewportHeight: 320,
		Overscan:       4,
		Row: func(rc tkit.VirtualRowCtx[VirtualLogRow]) runtime.View {
			return ui.HBox(
				ui.Text(func() string {
					r := rc.Item.Get()
					return fmt.Sprintf("#%05d  %-20s", r.Index, r.Subsystem)
				}).ExpandH(),
				ui.Text(func() string {
					return fmt.Sprintf("%d µs", rc.Item.Get().LatencyUs)
				}),
			).Gap(8)
		},
	}

	tableDemo := ui.VBox(
		ui.HBox(
			tkit.TButton{}.
				WithLabel("Simulate Telemetry Spike").
				WithVariant(tkit.VariantPrimary).
				WithClick(func() {
					spikeStep++
					rows := defaultMetrics()
					rows[0].CPU = 0.12 + float64(spikeStep%5)*0.19
					rows[1].CPU = 0.08 + float64((spikeStep+2)%4)*0.15
					rows = append(rows, ServiceMetricRow{
						Name:   fmt.Sprintf("Portal Worker #%d", spikeStep),
						Status: "Burst",
						CPU:    0.25 + float64(spikeStep%3)*0.11,
						Nodes:  8 + spikeStep,
					})
					tRowsSig.Set(rows)
				}),
			tkit.TButton{}.
				WithLabel("Reset Metrics").
				WithVariant(tkit.VariantGhost).
				WithClick(func() {
					spikeStep = 0
					tRowsSig.Set(defaultMetrics())
				}),
		).Gap(8),
		tkit.TTable[ServiceMetricRow]{
			Rows:           runtime.S[[]ServiceMetricRow](tRowsSig),
			RowHeight:      30,
			ViewportHeight: 240,
			Columns: []tkit.TableColumn[ServiceMetricRow]{
				{
					ID:      "name",
					Title:   "Subsystem",
					Width:   160,
					Compare: func(a, b ServiceMetricRow) int { return cmp.Compare(a.Name, b.Name) },
					Cell: func(it runtime.In[ServiceMetricRow]) runtime.View {
						return ui.Text(runtime.Map(it, func(r ServiceMetricRow) string { return r.Name }))
					},
				},
				{
					ID:    "status",
					Title: "State",
					Width: 100,
					Cell: func(it runtime.In[ServiceMetricRow]) runtime.View {
						return ui.Text(runtime.Map(it, func(r ServiceMetricRow) string { return r.Status }))
					},
				},
				{
					ID:      "cpu",
					Title:   "Frame ms",
					Width:   100,
					Compare: func(a, b ServiceMetricRow) int { return cmp.Compare(a.CPU, b.CPU) },
					Cell: func(it runtime.In[ServiceMetricRow]) runtime.View {
						return ui.Text(runtime.Map(it, func(r ServiceMetricRow) string { return fmt.Sprintf("%.2f ms", r.CPU) }))
					},
				},
			},
		},
	).Gap(8).ExpandBoth()

	crashDemo := ui.VBox(
		ui.Label("Triggering a panic inside TErrorBoundary isolates and replaces ONLY this widget:"),
		tkit.TButton{}.
			WithLabel("Arm & Trigger Subtree Panic").
			WithVariant(tkit.VariantDanger).
			WithClick(func() { crashArmed.Set(true) }).
			WithTestID("btn-trigger-crash"),
		tkit.TErrorBoundary{
			Children: ui.Comp("CrashableWidget", func(c *runtime.Ctx) runtime.View {
				return ui.Text(func() string {
					if crashArmed.Get() {
						panic("simulated render fault inside CrashableWidget")
					}
					return "Status: Healthy (zero faults)"
				}).TestID("crashable-label")
			}),
			Fallback: func(err any, reset func()) runtime.View {
				return tkit.TCard{}.
					WithTitle("Isolated Render Fault Caught").
					WithChildren(
						ui.Label(fmt.Sprintf("Recovered: %v", err)),
						tkit.TButton{}.
							WithLabel("Disarm & Remount Healthy Subtree").
							WithVariant(tkit.VariantPrimary).
							WithClick(func() {
								crashArmed.Set(false)
								reset()
							}).
							WithTestID("btn-recover-crash"),
					)
			},
		},
	).Gap(10)

	return GalleryView{
		CompletedTasks: runtime.S(completedSig),
		TotalTasks:     runtime.S(totalTasksSig),
		VirtualDemo:    virtualDemo,
		TableDemo:      tableDemo,
		TaskBoard:      ColonyTaskBoard(tasksSig),
		CrashDemo:      crashDemo,
	}
}
