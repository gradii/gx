// Package app provides the interactive gx Component Gallery view shared between
// the standalone Godot 4.8 launcher and headless integration tests.
package app

import (
	"cmp"
	"fmt"
	"time"

	"github.com/gradii/gx/anim"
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
	menuOpen          *signals.Signal[bool]
	popoverOpen       *signals.Signal[bool]
	modalOpen         *signals.Signal[bool]
	accArchOpen       *signals.Signal[bool]
	accStatsOpen      *signals.Signal[bool]
	lastOverlayResult *signals.Signal[string]
	treeSpec          *signals.Signal[schema.TreeSpec]
	pulseCardRef      runtime.Ref[runtime.ControlHandle]

	backendOptions []tkit.SelectOption
	quickActions   []tkit.MenuItem
	trustedDoc     richtext.Doc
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
	g.menuOpen = runtime.Signal(c, false)
	g.popoverOpen = runtime.Signal(c, false)
	g.modalOpen = runtime.Signal(c, false)
	g.accArchOpen = runtime.Signal(c, true)
	g.accStatsOpen = runtime.Signal(c, true)
	g.lastOverlayResult = runtime.Signal(c, "Overlay result: none")

	// Component-scoped keyboard shortcuts (auto-unregistered on destroy, isolated under active modals).
	headless.BindShortcut(c, "CmdOrCtrl+T", g.toggleTheme)
	headless.BindShortcut(c, "CmdOrCtrl+M", g.openSettingsModal)
	headless.BindShortcut(c, "CmdOrCtrl+K", g.openConfirmOverlay)
	headless.BindShortcut(c, "CmdOrCtrl+R", func() { g.onQuickAction("reset") })

	g.backendOptions = []tkit.SelectOption{
		{Value: "godot48", Label: "Godot 4.8 + graphics.gd"},
		{Value: "gxtest", Label: "Pure-Go Headless gxtest"},
		{Value: "custom", Label: "Custom Retained Host"},
	}
	g.quickActions = []tkit.MenuItem{
		{ID: "snapshot", Label: "Capture Frame Snapshot", Shortcut: "CmdOrCtrl+Shift+S"},
		{ID: "confirm", Label: "Confirm via OpenOverlay", Shortcut: "CmdOrCtrl+K"},
		{Separator: true},
		{ID: "reset", Label: "Reset Form Defaults", Shortcut: "CmdOrCtrl+R"},
	}
	g.treeSpec = runtime.Signal(c, schema.TreeSpec{
		Columns:             []schema.TreeColumn{{Title: "Package", Expand: true}, {Title: "CGO", MinWidth: 80}},
		HideRoot:            true,
		ColumnTitlesVisible: true,
		SelectedKey:         "runtime",
		Rows: []schema.TreeRow{
			{
				Key:   "core",
				Cells: []string{"github.com/gradii/gx", "0 (Pure Go)"},
				Children: []schema.TreeRow{
					{Key: "runtime", Cells: []string{"gx/runtime (104 B BlockHead + Depth Queue + DI)", "0"}, Selectable: true},
					{Key: "portal", Cells: []string{"gx/portal (Angular CDK Component/Template/NodePortal)", "0"}, Selectable: true},
					{Key: "compiler", Cells: []string{"gx/compiler + vet (.gx AOT + 7 Static Role Rules)", "0"}, Selectable: true},
					{Key: "tkit", Cells: []string{"gx/tkit (16+ Core T* Components + FocusTrap)", "0"}, Selectable: true},
				},
			},
			{
				Key:        "godot",
				Cells:      []string{"github.com/gradii/gx/godot (Godot 4.8 + C++ Tween)", "GDExtension"},
				Selectable: true,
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
			richtext.Text(", and "),
			richtext.Colored(style.Hex(0x818CF8), richtext.Link("doc", "architecture", "View spec", richtext.Text("typed metadata links"))),
			richtext.Text("."),
		),
		richtext.BulletList(
			[]richtext.Node{richtext.Text("Zero raw BBCode concatenation or injection vectors")},
			[]richtext.Node{richtext.Text("15 distinct sealed Node structs with O(N) structural equality")},
		),
	)
}

func (g *GalleryView) primaryVariant() tkit.ButtonVariant { return tkit.VariantPrimary }

func (g *GalleryView) isDarkTheme() bool {
	if g.themeCtrl == nil {
		return true
	}
	return g.themeCtrl.Get().Name != "gx-light"
}

func (g *GalleryView) themeLabel() string {
	if g.isDarkTheme() {
		return "Theme: DarkTokens ($surface.canvas #0F1117)"
	}
	return "Theme: LightTokens ($surface.canvas #F8FAFC)"
}

func (g *GalleryView) toggleThemeButtonText() string {
	if g.isDarkTheme() {
		return "Switch to Light Theme"
	}
	return "Switch to Dark Theme"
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

func (g *GalleryView) pushSampleToast() {
	g.toasts.Success("Signal Toast delivered via hierarchical ToastToken DI!")
}

func (g *GalleryView) pulseControlsCard() {
	h, ok := g.pulseCardRef.Get()
	if !ok || h == nil {
		return
	}
	if len(g.projectName.Get()) == 0 {
		h.Tween(anim.Shake(6, 220*time.Millisecond))
		return
	}
	h.Tween(anim.Pulse(1.03, 160*time.Millisecond))
}

func (g *GalleryView) overlayResultText() string {
	return g.lastOverlayResult.Get()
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

func (g *GalleryView) openSettingsModal()  { g.modalOpen.Set(true) }
func (g *GalleryView) closeSettingsModal() { g.modalOpen.Set(false) }
func (g *GalleryView) toggleMenu()         { g.menuOpen.Set(!g.menuOpen.Get()) }
func (g *GalleryView) togglePopover()      { g.popoverOpen.Set(!g.popoverOpen.Get()) }

func (g *GalleryView) projectNameError() string {
	if len(g.projectName.Get()) == 0 {
		return "Project name cannot be empty"
	}
	return ""
}

func (g *GalleryView) onQuickAction(id string) {
	switch id {
	case "confirm":
		g.openConfirmOverlay()
		return
	case "reset":
		g.projectName.Set("Asteroid Alpha")
		g.volume.Set(75.0)
	}
	g.toasts.Info("Executed action: " + id)
}

func (g *GalleryView) onTreeSelect(key string) {
	g.toasts.Info("Selected tree package: " + key)
}

// BuildGalleryRoot constructs the full GalleryView wired with its 100,000-row
// TVirtualList, sortable TTable, and interactive TErrorBoundary crash demo.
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

	tRowsSig := srt.NewSignal([]ServiceMetricRow{
		{Name: "Block Reconciler", Status: "Active", CPU: 0.06, Nodes: 42},
		{Name: "Virtual Viewport", Status: "Pooled", CPU: 0.14, Nodes: 24},
		{Name: "Inactive Tab #2", Status: "Suspended", CPU: 0.00, Nodes: 18},
		{Name: "Theme Cache", Status: "Cached", CPU: 0.01, Nodes: 14},
	}, signals.SignalOptions[[]ServiceMetricRow]{Equal: runtime.AlwaysUpdate[[]ServiceMetricRow]})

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

	tableDemo := tkit.TTable[ServiceMetricRow]{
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
	}

	crashDemo := ui.VBox(
		ui.Label("Triggering a panic inside TErrorBoundary isolates and replaces ONLY this widget:"),
		tkit.TButton{}.
			WithLabel("Trigger Child Watch Panic").
			WithVariant(tkit.VariantDanger).
			WithClick(func() { crashArmed.Set(true) }).
			WithTestID("btn-trigger-crash"),
		tkit.TErrorBoundary{
			Fallback: func(err any, reset func()) runtime.View {
				return tkit.TCard{}.
					WithTitle("Recovered Fault").
					WithChildren(
						ui.Label(fmt.Sprintf("Caught panic: %v", err)),
						tkit.TButton{}.
							WithLabel("Reset & Remount Subtree").
							WithVariant(tkit.VariantPrimary).
							WithClick(func() {
								crashArmed.Set(false)
								reset()
							}).
							WithTestID("btn-recover-crash"),
					)
			},
			Children: ui.Label().TestID("crashable-label").Text(func() string {
				if crashArmed.Get() {
					panic("simulated nil-pointer in isolated child widget")
				}
				return "Child Subtree Status: Healthy"
			}),
		},
	).Gap(10)

	return GalleryView{}.
		WithVirtualDemo(virtualDemo).
		WithTableDemo(tableDemo).
		WithCrashDemo(crashDemo)
}
