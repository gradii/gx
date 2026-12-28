package tkit

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

type hostSubtreeWalker interface {
	WalkNodesIn(root runtime.NodeID, visit func(runtime.NodeID))
}

type tTabRegistration struct {
	id       func() string
	disabled func() bool
	ref      *runtime.Ref[runtime.ControlHandle]
	alive    bool
}

// TabsController coordinates active tab selection and WAI-ARIA Roving Tabindex
// keyboard navigation between <TTabs>, <TTab>, and <TTabPanel> via DI.
type TabsController struct {
	Active  runtime.Model[string]
	srt     *signals.Runtime
	barRef  *runtime.Ref[runtime.ControlHandle]
	ver     *signals.Signal[uint64]
	tabStop *signals.Computed[string]
	tabs    []*tTabRegistration
}

func (tc *TabsController) Select(id string) {
	tc.Active.Set(tc.srt, id)
}

func (tc *TabsController) bumpVersion() {
	if tc == nil || tc.srt == nil || tc.ver == nil {
		return
	}
	tc.srt.UntrackDo(func() {
		tc.ver.Set(tc.ver.Get() + 1)
	})
}

func (tc *TabsController) registerTab(c *runtime.Ctx, idFn func() string, disabledFn func() bool, ref *runtime.Ref[runtime.ControlHandle]) {
	ent := &tTabRegistration{
		id:       idFn,
		disabled: disabledFn,
		ref:      ref,
		alive:    true,
	}
	tc.tabs = append(tc.tabs, ent)
	tc.bumpVersion()
	c.OnDestroy(func() {
		ent.alive = false
		kept := tc.tabs[:0]
		for _, cur := range tc.tabs {
			if cur != nil && cur.alive {
				kept = append(kept, cur)
			}
		}
		for i := len(kept); i < len(tc.tabs); i++ {
			tc.tabs[i] = nil
		}
		tc.tabs = kept
		tc.bumpVersion()
	})
}

// orderedTabs resolves live registered tabs in true visual scene-tree order under barRef
// so dynamic @if / @for head or middle insertions navigate in exact visual order.
func (tc *TabsController) orderedTabs() []*tTabRegistration {
	if tc == nil || len(tc.tabs) <= 1 || tc.barRef == nil {
		return tc.tabs
	}
	barH, ok := tc.barRef.Get()
	if !ok || barH == nil || barH.Host() == nil || barH.NodeID() == 0 {
		return tc.tabs
	}
	walker, ok := barH.Host().(hostSubtreeWalker)
	if !ok {
		return tc.tabs
	}
	byNode := make(map[runtime.NodeID]*tTabRegistration, len(tc.tabs))
	for _, ent := range tc.tabs {
		if ent == nil || !ent.alive || ent.ref == nil {
			continue
		}
		if h, ok := ent.ref.Get(); ok && h != nil && h.NodeID() != 0 {
			byNode[h.NodeID()] = ent
		}
	}
	if len(byNode) == 0 {
		return tc.tabs
	}
	ordered := make([]*tTabRegistration, 0, len(tc.tabs))
	seen := make(map[*tTabRegistration]bool, len(tc.tabs))
	walker.WalkNodesIn(barH.NodeID(), func(id runtime.NodeID) {
		if ent, ok := byNode[id]; ok && !seen[ent] {
			seen[ent] = true
			ordered = append(ordered, ent)
		}
	})
	for _, ent := range tc.tabs {
		if ent != nil && ent.alive && !seen[ent] {
			ordered = append(ordered, ent)
		}
	}
	return ordered
}

func (tc *TabsController) resolveTabStop() string {
	if tc == nil {
		return ""
	}
	if tc.ver != nil {
		_ = tc.ver.Get()
	}
	activeID := tc.Active.Get()
	for _, ent := range tc.tabs {
		if ent != nil && ent.alive && ent.id() == activeID && !ent.disabled() {
			return activeID
		}
	}
	// Fallback when no enabled tab matches activeID: keep the first enabled tab in visual order.
	for _, ent := range tc.orderedTabs() {
		if ent != nil && ent.alive && !ent.disabled() {
			return ent.id()
		}
	}
	return ""
}

func (tc *TabsController) isTabStop(tabID string, selfDisabled bool) bool {
	if tc == nil || selfDisabled || tc.tabStop == nil {
		return false
	}
	return tc.tabStop.Get() == tabID
}

func (tc *TabsController) moveFrom(currentID string, delta int) bool {
	tabs := tc.orderedTabs()
	if len(tabs) == 0 {
		return false
	}
	curIdx := -1
	for i, ent := range tabs {
		if ent != nil && ent.alive && ent.id() == currentID {
			curIdx = i
			break
		}
	}
	isDisabled := func(i int) bool {
		return i < 0 || i >= len(tabs) || tabs[i] == nil || !tabs[i].alive || tabs[i].disabled()
	}
	next := headless.RovingMove(curIdx, len(tabs), delta, true, isDisabled)
	return tc.activateAndFocus(tabs, next)
}

func (tc *TabsController) moveFirst() bool {
	tabs := tc.orderedTabs()
	isDisabled := func(i int) bool {
		return i < 0 || i >= len(tabs) || tabs[i] == nil || !tabs[i].alive || tabs[i].disabled()
	}
	return tc.activateAndFocus(tabs, headless.RovingFirst(len(tabs), isDisabled))
}

func (tc *TabsController) moveLast() bool {
	tabs := tc.orderedTabs()
	isDisabled := func(i int) bool {
		return i < 0 || i >= len(tabs) || tabs[i] == nil || !tabs[i].alive || tabs[i].disabled()
	}
	return tc.activateAndFocus(tabs, headless.RovingLast(len(tabs), isDisabled))
}

func (tc *TabsController) activateAndFocus(tabs []*tTabRegistration, idx int) bool {
	if idx < 0 || idx >= len(tabs) {
		return false
	}
	ent := tabs[idx]
	if ent == nil || !ent.alive || ent.disabled() {
		return false
	}
	tc.Select(ent.id())
	if ent.ref != nil {
		if h, ok := ent.ref.Get(); ok && h != nil {
			h.Focus()
		}
	}
	return true
}

// TabsToken is the hierarchical DI token linking TTab & TTabPanel to their nearest ancestor TTabs.
var TabsToken = runtime.NewToken[*TabsController]("tkit.Tabs")

type tTabsState struct {
	ctrl   *TabsController
	barRef runtime.Ref[runtime.ControlHandle]
}

func (u *TTabs) Init(c *runtime.Ctx) {
	ctrl := &TabsController{
		Active: u.Active,
		srt:    c.Runtime(),
		barRef: &u.barRef,
		ver:    runtime.Signal(c, uint64(0)),
	}
	ctrl.tabStop = runtime.Computed(c, ctrl.resolveTabStop)
	u.ctrl = ctrl
	TabsToken.Provide(c, ctrl)
}

type tTabState struct {
	tabs   *TabsController
	btnRef runtime.Ref[runtime.ControlHandle]
}

func (u *TTab) Init(c *runtime.Ctx) {
	u.tabs = TabsToken.Inject(c)
	u.tabs.registerTab(c, u.ID.Get, u.Disabled.Get, &u.btnRef)
}

func (u *TTab) isActive() bool {
	return u.tabs.Active.Get() == u.ID.Get()
}

func (u *TTab) focusMode() style.FocusMode {
	if u.tabs.isTabStop(u.ID.Get(), u.Disabled.Get()) {
		return style.FocusAll
	}
	return style.FocusClick
}

func (u *TTab) selectSelf() {
	if !u.Disabled.Get() {
		u.tabs.Select(u.ID.Get())
	}
}

func (u *TTab) onKeyDown(ev schema.KeyEvent) {
	if ev.HasCommandMod() {
		return
	}
	switch ev.Key {
	case "ArrowRight", "ArrowDown":
		if u.tabs.moveFrom(u.ID.Get(), 1) {
			ev.Consume()
		}
	case "ArrowLeft", "ArrowUp":
		if u.tabs.moveFrom(u.ID.Get(), -1) {
			ev.Consume()
		}
	case "Home":
		if u.tabs.moveFirst() {
			ev.Consume()
		}
	case "End":
		if u.tabs.moveLast() {
			ev.Consume()
		}
	}
}

type tTabPanelState struct {
	tabs *TabsController
}

func (u *TTabPanel) Init(c *runtime.Ctx) {
	u.tabs = TabsToken.Inject(c)
}

func (u *TTabPanel) isActive() bool {
	return u.tabs.Active.Get() == u.ID.Get()
}
