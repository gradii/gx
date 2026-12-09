// Package gxtest provides a pure-Go (CGO_ENABLED=0) deterministic Host,
// simulated clock for Enter/Leave transitions, CJK IME composition simulator,
// interaction helpers, and zero-allocation / zero-leak test assertions.
package gxtest

import (
	"fmt"
	"strings"
	"time"

	"github.com/gradii/gx/anim"
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

type scheduledAnim struct {
	id        rt.NodeID
	dir       anim.Direction
	dueAt     time.Duration
	cancelled bool
	onDone    func()
}

// MockNode stores the in-memory state of a single simulated UI control.
type MockNode struct {
	ID         rt.NodeID
	Widget     rt.WidgetDesc
	Parent     rt.NodeID
	SubSlot    rt.SubSlotID
	Children   map[rt.SubSlotID][]rt.NodeID
	Visible    bool
	TestID     string
	Layout     style.LayoutSpec
	BaseTheme  rt.BaseThemeKind
	Classes    []*style.Class
	Bools      map[rt.PropID]bool
	Ints       map[rt.PropID]int
	Floats     map[rt.PropID]float64
	Strings    map[rt.PropID]string
	Colors     map[rt.PropID]style.RGBA
	Vec2s      map[rt.PropID]style.Vec2
	Insets     map[rt.PropID]style.Insets
	Customs    map[rt.PropID]any
	Events     map[rt.EventID][]any
	ScrollX    int
	ScrollY    int
	Rect       style.Rect
	MinSize    style.Vec2
	IMEActive  bool
	IMEPreedit string
}

// Host implements rt.Host deterministically in pure Go memory.
type Host struct {
	nextID         rt.NodeID
	rootID         rt.NodeID
	overlayID      rt.NodeID
	focusedID      rt.NodeID
	nodes          map[rt.NodeID]*MockNode
	byTestID       map[string]rt.NodeID
	now            time.Duration
	anims          []*scheduledAnim
	CreateCount    int
	FreeCount      int
	MoveCount      int
	PropWriteCount int
}

// NewHost creates a new headless Host with pre-allocated RootID and OverlayID containers.
func NewHost() *Host {
	h := &Host{
		nodes:    make(map[rt.NodeID]*MockNode, 64),
		byTestID: make(map[string]rt.NodeID, 16),
	}
	h.rootID = h.allocContainer("Root")
	h.overlayID = h.allocContainer("OverlayRoot")
	return h
}

func (h *Host) allocContainer(name string) rt.NodeID {
	h.nextID++
	id := h.nextID
	h.nodes[id] = &MockNode{
		ID:       id,
		Widget:   rt.WidgetDesc{Name: name},
		Children: make(map[rt.SubSlotID][]rt.NodeID),
		Visible:  true,
	}
	return id
}

func (h *Host) RootID() rt.NodeID    { return h.rootID }
func (h *Host) OverlayID() rt.NodeID { return h.overlayID }
func (h *Host) FocusedID() rt.NodeID { return h.focusedID }

// LiveNodes returns the number of non-root allocated nodes still alive (must return 0 after RootRef.Destroy()).
func (h *Host) LiveNodes() int {
	// Subtract the 2 permanent root & overlay containers.
	n := len(h.nodes) - 2
	if n < 0 {
		return 0
	}
	return n
}

func (h *Host) Node(id rt.NodeID) *MockNode { return h.nodes[id] }

func (h *Host) ChildrenOf(parent rt.NodeID, sub ...rt.SubSlotID) []rt.NodeID {
	slot := rt.SubSlotDefault
	if len(sub) > 0 {
		slot = sub[0]
	}
	n := h.nodes[parent]
	if n == nil {
		return nil
	}
	return n.Children[slot]
}

func (h *Host) FindByTestID(testID string) (rt.NodeID, bool) {
	id, ok := h.byTestID[testID]
	if !ok {
		return 0, false
	}
	if _, alive := h.nodes[id]; !alive {
		return 0, false
	}
	return id, true
}

func (h *Host) MustFind(testID string) rt.NodeID {
	id, ok := h.FindByTestID(testID)
	if !ok {
		panic(fmt.Sprintf("gxtest: node with testID %q not found", testID))
	}
	return id
}

func (h *Host) CreateNode(w rt.WidgetDesc) rt.NodeID {
	h.nextID++
	id := h.nextID
	h.CreateCount++
	h.nodes[id] = &MockNode{
		ID:       id,
		Widget:   w,
		Children: make(map[rt.SubSlotID][]rt.NodeID),
		Visible:  true,
		Bools:    make(map[rt.PropID]bool),
		Ints:     make(map[rt.PropID]int),
		Floats:   make(map[rt.PropID]float64),
		Strings:  make(map[rt.PropID]string),
		Colors:   make(map[rt.PropID]style.RGBA),
		Vec2s:    make(map[rt.PropID]style.Vec2),
		Insets:   make(map[rt.PropID]style.Insets),
		Customs:  make(map[rt.PropID]any),
		Events:   make(map[rt.EventID][]any),
		MinSize:  style.V2(80, 28),
	}
	return id
}

func (h *Host) AddChild(parent, child rt.NodeID, subSlot rt.SubSlotID, index int) {
	p := h.nodes[parent]
	c := h.nodes[child]
	if p == nil || c == nil {
		return
	}
	c.Parent = parent
	c.SubSlot = subSlot
	list := p.Children[subSlot]
	if index < 0 || index >= len(list) {
		p.Children[subSlot] = append(list, child)
		return
	}
	list = append(list, 0)
	copy(list[index+1:], list[index:])
	list[index] = child
	p.Children[subSlot] = list
}

func (h *Host) MoveChild(parent, child rt.NodeID, subSlot rt.SubSlotID, toIndex int) {
	p := h.nodes[parent]
	if p == nil {
		return
	}
	list := p.Children[subSlot]
	cur := -1
	for i, id := range list {
		if id == child {
			cur = i
			break
		}
	}
	if cur < 0 {
		return
	}
	if toIndex < 0 {
		toIndex = 0
	}
	if toIndex >= len(list) {
		toIndex = len(list) - 1
	}
	if cur == toIndex {
		return
	}
	h.MoveCount++
	if cur < toIndex {
		copy(list[cur:toIndex], list[cur+1:toIndex+1])
	} else {
		copy(list[toIndex+1:cur+1], list[toIndex:cur])
	}
	list[toIndex] = child
}

func (h *Host) Reparent(child, newParent rt.NodeID, subSlot rt.SubSlotID, toIndex int) {
	c := h.nodes[child]
	if c == nil {
		return
	}
	if oldP := h.nodes[c.Parent]; oldP != nil {
		list := oldP.Children[c.SubSlot]
		for i, id := range list {
			if id == child {
				oldP.Children[c.SubSlot] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	h.AddChild(newParent, child, subSlot, toIndex)
}

func (h *Host) RemoveAndFree(parent, child rt.NodeID, subSlot rt.SubSlotID) {
	if p := h.nodes[parent]; p != nil {
		list := p.Children[subSlot]
		for i, id := range list {
			if id == child {
				p.Children[subSlot] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	h.freeSubtree(child)
}

func (h *Host) freeSubtree(id rt.NodeID) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	for _, list := range n.Children {
		cp := append([]rt.NodeID(nil), list...)
		for _, ch := range cp {
			h.freeSubtree(ch)
		}
	}
	if n.TestID != "" && h.byTestID[n.TestID] == id {
		delete(h.byTestID, n.TestID)
	}
	if h.focusedID == id {
		h.focusedID = 0
	}
	delete(h.nodes, id)
	h.FreeCount++
}

func (h *Host) SetVisible(id rt.NodeID, visible bool) {
	if n := h.nodes[id]; n != nil {
		n.Visible = visible
	}
}

func (h *Host) SetBool(id rt.NodeID, prop rt.PropID, val bool) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Bools[prop] = val
	}
}

func (h *Host) SetInt(id rt.NodeID, prop rt.PropID, val int) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Ints[prop] = val
		if prop == schema.PropScrollX.ID {
			n.ScrollX = val
		} else if prop == schema.PropScrollY.ID {
			n.ScrollY = val
		}
	}
}

func (h *Host) SetFloat(id rt.NodeID, prop rt.PropID, val float64) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Floats[prop] = val
	}
}

func (h *Host) SetString(id rt.NodeID, prop rt.PropID, val string) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Strings[prop] = val
	}
}

func (h *Host) SetColor(id rt.NodeID, prop rt.PropID, val style.RGBA) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Colors[prop] = val
	}
}

func (h *Host) SetVec2(id rt.NodeID, prop rt.PropID, val style.Vec2) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Vec2s[prop] = val
	}
}

func (h *Host) SetInsets(id rt.NodeID, prop rt.PropID, val style.Insets) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Insets[prop] = val
	}
}

func (h *Host) SetLayout(id rt.NodeID, spec style.LayoutSpec) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Layout = spec
		if (spec.Mask & style.LayoutHasMinSize) != 0 {
			if spec.MinSize.X > 0 {
				n.MinSize.X = spec.MinSize.X
			}
			if spec.MinSize.Y > 0 {
				n.MinSize.Y = spec.MinSize.Y
			}
		}
	}
}

func (h *Host) SetClasses(id rt.NodeID, base rt.BaseThemeKind, classes []*style.Class) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.BaseTheme = base
		cp := make([]*style.Class, len(classes))
		copy(cp, classes)
		n.Classes = cp
	}
}

func (h *Host) SetTestID(id rt.NodeID, testID string) {
	if n := h.nodes[id]; n != nil {
		n.TestID = testID
		if testID != "" {
			h.byTestID[testID] = id
		}
	}
}

func (h *Host) SetCustomProp(id rt.NodeID, prop rt.PropID, val any) {
	if n := h.nodes[id]; n != nil {
		h.PropWriteCount++
		n.Customs[prop] = val
	}
}

func (h *Host) BindEvent(id rt.NodeID, ev rt.EventID, handler any) {
	if n := h.nodes[id]; n != nil && handler != nil {
		n.Events[ev] = append(n.Events[ev], handler)
	}
}

func (h *Host) Focus(id rt.NodeID) {
	if h.focusedID == id {
		return
	}
	prev := h.focusedID
	h.focusedID = id
	if prev != 0 {
		h.fireBoolEvent(prev, schema.EvFocusChange.ID, false)
	}
	if id != 0 {
		h.fireBoolEvent(id, schema.EvFocusChange.ID, true)
	}
}

func (h *Host) ReleaseFocus(id rt.NodeID) {
	if h.focusedID == id {
		h.focusedID = 0
		h.fireBoolEvent(id, schema.EvFocusChange.ID, false)
	}
}

func (h *Host) HasFocus(id rt.NodeID) bool { return h.focusedID == id && id != 0 }
func (h *Host) ScrollTo(id rt.NodeID, x, y int) {
	if n := h.nodes[id]; n != nil {
		n.ScrollX = x
		n.ScrollY = y
	}
}
func (h *Host) ScrollOffset(id rt.NodeID) (int, int) {
	if n := h.nodes[id]; n != nil {
		return n.ScrollX, n.ScrollY
	}
	return 0, 0
}
func (h *Host) GlobalRect(id rt.NodeID) style.Rect {
	if n := h.nodes[id]; n != nil {
		if n.Rect.Size.X == 0 && n.Rect.Size.Y == 0 {
			return style.Rect{Pos: n.Rect.Pos, Size: n.MinSize}
		}
		return n.Rect
	}
	return style.Rect{}
}
func (h *Host) CombinedMinSize(id rt.NodeID) style.Vec2 {
	if n := h.nodes[id]; n != nil {
		return n.MinSize
	}
	return style.Vec2{}
}
func (h *Host) SetMockGeometry(id rt.NodeID, rect style.Rect, minSize style.Vec2) {
	if n := h.nodes[id]; n != nil {
		n.Rect = rect
		n.MinSize = minSize
	}
}
func (h *Host) HasIMEComposition(id rt.NodeID) bool {
	if n := h.nodes[id]; n != nil {
		return n.IMEActive
	}
	return false
}

func (h *Host) StartTransition(id rt.NodeID, dir anim.Direction, spec anim.TransitionSpec, onDone func()) func() {
	if spec.IsZero() {
		if onDone != nil {
			onDone()
		}
		return func() {}
	}
	sa := &scheduledAnim{
		id:     id,
		dir:    dir,
		dueAt:  h.now + spec.TotalDuration(),
		onDone: onDone,
	}
	h.anims = append(h.anims, sa)
	return func() {
		sa.cancelled = true
	}
}

// AdvanceClock advances the simulated transition clock by dt and completes any due animations.
func (h *Host) AdvanceClock(dt time.Duration) {
	if dt <= 0 {
		return
	}
	h.now += dt
	for i := 0; i < len(h.anims); i++ {
		a := h.anims[i]
		if a == nil || a.cancelled {
			continue
		}
		if a.dueAt <= h.now {
			a.cancelled = true
			if a.onDone != nil {
				a.onDone()
			}
		}
	}
	// Compact finished animations.
	kept := h.anims[:0]
	for _, a := range h.anims {
		if a != nil && !a.cancelled {
			kept = append(kept, a)
		}
	}
	h.anims = kept
}

// --- User Interaction Simulation Helpers ---

func (h *Host) Click(id rt.NodeID)       { h.fireActionEvent(id, schema.EvClick.ID) }
func (h *Host) DoubleClick(id rt.NodeID) { h.fireActionEvent(id, schema.EvDoubleClick.ID) }
func (h *Host) RightClick(id rt.NodeID)  { h.fireActionEvent(id, schema.EvRightClick.ID) }

func (h *Host) Toggle(id rt.NodeID, pressed bool) {
	if n := h.nodes[id]; n != nil {
		n.Bools[schema.PropPressed.ID] = pressed
	}
	h.fireBoolEvent(id, schema.EvToggle.ID, pressed)
}

func (h *Host) InputText(id rt.NodeID, text string) {
	if n := h.nodes[id]; n != nil {
		n.Strings[schema.PropText.ID] = text
	}
	h.fireStringEvent(id, schema.EvTextChange.ID, text)
}

func (h *Host) SubmitText(id rt.NodeID, text string) {
	h.fireStringEvent(id, schema.EvTextSubmit.ID, text)
}

func (h *Host) StartIME(id rt.NodeID, preedit string) {
	if n := h.nodes[id]; n != nil {
		n.IMEActive = true
		n.IMEPreedit = preedit
	}
}

func (h *Host) CommitIME(id rt.NodeID, committed string) {
	if n := h.nodes[id]; n != nil {
		n.IMEActive = false
		n.IMEPreedit = ""
		n.Strings[schema.PropText.ID] = committed
	}
	h.fireStringEvent(id, schema.EvTextChange.ID, committed)
}

func (h *Host) CancelIMEAndBlur(id rt.NodeID) {
	if n := h.nodes[id]; n != nil {
		n.IMEActive = false
		n.IMEPreedit = ""
	}
	h.ReleaseFocus(id)
}

func (h *Host) UserScrollX(id rt.NodeID, x int) {
	if n := h.nodes[id]; n != nil {
		n.ScrollX = x
	}
	for _, fn := range h.handlers(id, schema.EvScrollX.ID) {
		if cb, ok := fn.(func(int)); ok {
			cb(x)
		}
	}
}

func (h *Host) UserScrollY(id rt.NodeID, y int) {
	if n := h.nodes[id]; n != nil {
		n.ScrollY = y
	}
	for _, fn := range h.handlers(id, schema.EvScrollY.ID) {
		if cb, ok := fn.(func(int)); ok {
			cb(y)
		}
	}
}

func (h *Host) TextOf(id rt.NodeID) string {
	n := h.nodes[id]
	if n == nil {
		return ""
	}
	if doc, ok := n.Customs[schema.PropRichDoc.ID].(richtext.Doc); ok {
		return richtext.PlainText(doc)
	}
	return n.Strings[schema.PropText.ID]
}

func (h *Host) handlers(id rt.NodeID, ev rt.EventID) []any {
	n := h.nodes[id]
	if n == nil {
		return nil
	}
	cp := make([]any, len(n.Events[ev]))
	copy(cp, n.Events[ev])
	return cp
}

func (h *Host) fireActionEvent(id rt.NodeID, ev rt.EventID) {
	for _, fn := range h.handlers(id, ev) {
		switch cb := fn.(type) {
		case func():
			cb()
		case func(struct{}):
			cb(struct{}{})
		}
	}
}

func (h *Host) fireBoolEvent(id rt.NodeID, ev rt.EventID, v bool) {
	for _, fn := range h.handlers(id, ev) {
		if cb, ok := fn.(func(bool)); ok {
			cb(v)
		}
	}
}

func (h *Host) fireStringEvent(id rt.NodeID, ev rt.EventID, v string) {
	for _, fn := range h.handlers(id, ev) {
		if cb, ok := fn.(func(string)); ok {
			cb(v)
		}
	}
}

// DumpScene formats the live physical widget hierarchy under RootID and OverlayID.
func (h *Host) DumpScene() string {
	var sb strings.Builder
	h.dumpNode(&sb, h.rootID, "", true, true)
	if len(h.ChildrenOf(h.overlayID)) > 0 {
		h.dumpNode(&sb, h.overlayID, "", true, true)
	}
	return sb.String()
}

func (h *Host) dumpNode(sb *strings.Builder, id rt.NodeID, prefix string, isLast, isRoot bool) {
	n := h.nodes[id]
	if n == nil {
		return
	}
	conn := ""
	nextPref := prefix
	if !isRoot {
		if isLast {
			conn = "└─ "
			nextPref = prefix + "   "
		} else {
			conn = "├─ "
			nextPref = prefix + "│  "
		}
	}
	vis := ""
	if !n.Visible {
		vis = " [hidden]"
	}
	tid := ""
	if n.TestID != "" {
		tid = " #" + n.TestID
	}
	txt := h.TextOf(id)
	if txt != "" {
		txt = fmt.Sprintf(" %q", txt)
	}
	fmt.Fprintf(sb, "%s%s%s%s%s%s\n", prefix, conn, n.Widget.Name, tid, txt, vis)
	kids := n.Children[rt.SubSlotDefault]
	for i, ch := range kids {
		h.dumpNode(sb, ch, nextPref, i == len(kids)-1, false)
	}
}

// App bundles a mounted *rt.RootRef, *signals.Runtime, *Host, and *headless.OverlayStack
// for ergonomic 3-line pure-Go component tests.
type App struct {
	Runtime  *signals.Runtime
	Host     *Host
	Overlays *headless.OverlayStack
	Root     *rt.RootRef
}

// Mount creates a standalone headless App with frame-coalesced scheduling and mounts view.
func Mount(view rt.View, extraBindings ...rt.Binding) *App {
	srt := signals.NewRuntime(signals.RuntimeOptions{
		Scheduler:  func(func()) {}, // Frame-driven via App.Flush() (1:1 with Godot Process)
		OwnerCheck: signals.SerialGoroutines,
	})
	host := NewHost()
	overlays := headless.NewOverlayStack()
	bindings := make([]rt.Binding, 0, len(extraBindings)+1)
	bindings = append(bindings, headless.OverlayToken.Bind(overlays))
	bindings = append(bindings, extraBindings...)

	root := rt.MountRoot(
		srt,
		host,
		host.RootID(),
		view,
		rt.WithEnv(rt.NewEnv(bindings...)),
		rt.WithOverlayRoot(host.OverlayID()),
	)
	return &App{
		Runtime:  srt,
		Host:     host,
		Overlays: overlays,
		Root:     root,
	}
}

// MountWithRuntime mounts view onto an already-created *signals.Runtime (useful when
// caller signals were pre-allocated on srt before mounting).
func MountWithRuntime(srt *signals.Runtime, view rt.View, extraBindings ...rt.Binding) *App {
	srt.SetScheduler(func(func()) {})
	host := NewHost()
	overlays := headless.NewOverlayStack()
	bindings := make([]rt.Binding, 0, len(extraBindings)+1)
	bindings = append(bindings, headless.OverlayToken.Bind(overlays))
	bindings = append(bindings, extraBindings...)

	root := rt.MountRoot(
		srt,
		host,
		host.RootID(),
		view,
		rt.WithEnv(rt.NewEnv(bindings...)),
		rt.WithOverlayRoot(host.OverlayID()),
	)
	return &App{
		Runtime:  srt,
		Host:     host,
		Overlays: overlays,
		Root:     root,
	}
}

func (a *App) Flush()                        { a.Root.Flush() }
func (a *App) PressEscape() bool             { ok := a.Overlays.HandleEscape(); a.Flush(); return ok }
func (a *App) AdvanceClock(dt time.Duration) { a.Host.AdvanceClock(dt); a.Flush() }
func (a *App) Destroy()                      { a.Root.Destroy() }
