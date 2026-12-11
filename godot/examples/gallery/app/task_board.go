package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/godot/examples/gallery/components"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

// ColonyTask models one mission checklist item shared between ColonyTaskBoard (Pure-Go Option A)
// and ColonyKpiStrip (.gx Option B).
type ColonyTask struct {
	ID       int
	Title    string
	Priority string // "online" | "warn" | "danger"
	Done     bool
}

var (
	taskRowStyle = style.NewClass("gallery.taskRow",
		style.PaddingXY(10, 6),
		style.Radius(6),
		style.BgToken(style.TokenSurfaceInput),
		style.BorderToken(1, style.TokenBorderSubtle),
	)
	taskExpandBoth = style.NewClass("gallery.expandBoth", style.ExpandBoth())
	taskExpandH    = style.NewClass("gallery.expandH", style.ExpandH())
)

// ColonyTaskBoard is authored in 100% Pure Go (Option A `gx/ui`) while seamlessly composing
// AOT `.gx` components (`components.SegmentedControl`, `components.StatusPill`, `tkit.TCard`,
// `tkit.TInput`, `tkit.TCheckbox`) and syncing live signal updates to parent `.gx` views.
func ColonyTaskBoard(tasksSig *signals.Signal[[]ColonyTask]) runtime.View {
	return ui.Comp("ColonyTaskBoard", func(c *runtime.Ctx) runtime.View {
		toasts := tkit.ToastToken.Inject(c)
		filter := runtime.Signal(c, "all")
		draft := runtime.Signal(c, "")
		nextID := 10

		filterOpts := []components.SegmentOption{
			{Value: "all", Label: "All"},
			{Value: "open", Label: "Open"},
			{Value: "done", Label: "Done"},
		}

		filtered := runtime.Computed(c, func() []ColonyTask {
			f := filter.Get()
			all := tasksSig.Get()
			if f == "all" {
				return all
			}
			out := make([]ColonyTask, 0, len(all))
			for _, item := range all {
				if (f == "done" && item.Done) || (f == "open" && !item.Done) {
					out = append(out, item)
				}
			}
			return out
		}, signals.SignalOptions[[]ColonyTask]{Equal: runtime.AlwaysUpdate[[]ColonyTask]})

		completionPct := runtime.Computed(c, func() float64 {
			all := tasksSig.Get()
			if len(all) == 0 {
				return 0
			}
			done := 0
			for _, item := range all {
				if item.Done {
					done++
				}
			}
			return float64(done) * 100.0 / float64(len(all))
		})

		addTask := func() {
			title := strings.TrimSpace(draft.Get())
			if title == "" {
				title = fmt.Sprintf("Inspect Sector #%d", nextID)
			}
			id := nextID
			nextID++
			cur := tasksSig.Get()
			next := make([]ColonyTask, len(cur)+1)
			copy(next, cur)
			next[len(cur)] = ColonyTask{ID: id, Title: title, Priority: "accent", Done: false}
			tasksSig.Set(next)
			draft.Set("")
			toasts.Success("Added task: " + title)
		}

		toggleTask := func(id int, checked bool) {
			cur := tasksSig.Get()
			next := make([]ColonyTask, len(cur))
			copy(next, cur)
			for i := range next {
				if next[i].ID == id {
					next[i].Done = checked
					break
				}
			}
			tasksSig.Set(next)
		}

		removeTask := func(id int) {
			cur := tasksSig.Get()
			next := make([]ColonyTask, 0, len(cur))
			for _, item := range cur {
				if item.ID != id {
					next = append(next, item)
				}
			}
			tasksSig.Set(next)
		}

		return tkit.TCard{}.
			WithTitle("Pure-Go <-> .gx Hybrid Mission Task Board").
			WithClass(taskExpandBoth).
			WithChildren(
				ui.HBox(
					ui.Text(func() string {
						return fmt.Sprintf("Completion: %.0f%%", completionPct.Get())
					}).ExpandH(),
					components.SegmentedControl{}.
						WithOptions(filterOpts).
						WithValue(filter),
				).Gap(8).ExpandH(),
				ui.ProgressBar().
					TweenValue(completionPct, 180*time.Millisecond, anim.TransCubic).
					AriaLabel("Mission task completion").
					ExpandH(),
				ui.HBox(
					tkit.TInput{}.
						WithValue(draft).
						WithPlaceholder("New colony task...").
						WithSubmit(func(string) { addTask() }).
						WithClass(taskExpandH),
					tkit.TButton{}.
						WithLabel("+ Add Task").
						WithVariant(tkit.VariantPrimary).
						WithClick(addTask).
						WithTestID("task-board-add-btn"),
				).Gap(8).ExpandH(),
				ui.VBox(
					ui.For(filtered,
						func(it ColonyTask) int { return it.ID },
						func(row *runtime.RowCtx[ColonyTask, int]) runtime.View {
							item := row.ItemIn()
							taskID := row.Key()
							return ui.Panel(
								ui.HBox(
									tkit.TCheckbox{}.
										WithChecked(runtime.Controlled(
											runtime.Map(item, func(t ColonyTask) bool { return t.Done }),
											func(v bool) {
												toggleTask(taskID, v)
											},
										)).
										WithLabel(runtime.Map(item, func(t ColonyTask) string { return t.Title })).
										WithClass(taskExpandH),
									components.StatusPill{}.
										WithLabel(runtime.Map(item, func(t ColonyTask) string {
											if t.Done {
												return "Done"
											}
											return "Open"
										})).
										WithTone(runtime.Map(item, func(t ColonyTask) string {
											if t.Done {
												return "online"
											}
											return t.Priority
										})),
									tkit.TButton{}.
										WithLabel("×").
										WithVariant(tkit.VariantGhost).
										WithClick(func() { removeTask(taskID) }),
								).Gap(8).ExpandH(),
							).Class(taskRowStyle).Transition(anim.Fade(130 * time.Millisecond)).ExpandH()
						},
					),
				).Gap(6).ExpandBoth(),
			)
	})
}
