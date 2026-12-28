package vet_test

import (
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"testing"

	"github.com/gradii/gx/compiler/vet"
)

func requireGoSubprocess(t *testing.T) {
	t.Helper()
	if stdruntime.GOOS == "js" || stdruntime.GOOS == "wasip1" {
		t.Skip("go list subprocess unavailable under wasm test runner")
	}
}

func writePkgFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	requireGoSubprocess(t)
	dir := t.TempDir()
	for name, content := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func assertDiagCodes(t *testing.T, diags []vet.Diagnostic, wantCodes ...string) {
	t.Helper()
	if len(diags) != len(wantCodes) {
		var lines []string
		for _, d := range diags {
			lines = append(lines, d.String())
		}
		t.Fatalf("got %d diagnostics, want %d (%v):\n%s",
			len(diags), len(wantCodes), wantCodes, strings.Join(lines, "\n"))
	}
	for i, want := range wantCodes {
		if diags[i].Code != want {
			t.Fatalf("diag[%d] = %s, want code %s", i, diags[i].String(), want)
		}
	}
}

func TestVetCleanRepositoryPackages(t *testing.T) {
	requireGoSubprocess(t)
	diags, err := vet.Check([]string{"../../..."}, vet.Options{IncludeTests: true})
	if err != nil {
		t.Fatalf("vet.Check(../../..., IncludeTests) error: %v", err)
	}
	if len(diags) > 0 {
		var lines []string
		for _, d := range diags {
			lines = append(lines, d.String())
		}
		t.Fatalf("expected 0 diagnostics across repository (including *_test.go), got:\n%s", strings.Join(lines, "\n"))
	}
}

func TestGX1001SetupReadAndUntrackDoExemption(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"child.go": `package demo

import "github.com/gradii/gx/runtime"

type RawChild struct {
	RawTitle string
}

func (r RawChild) Mount(m *runtime.Assembler) {}
`,
		"panel.gx": `package demo

component (u *Panel) Panel(in Name: string) state {
	<VBox>
		<Label text={u.Name.Get()} />
		<RawChild raw:RawTitle={u.Name.Get()} />
	</VBox>
}
`,
		"panel.go": `package demo

import (
	"fmt"

	"github.com/gradii/gx/portal"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type panelState struct {
	count *signals.Signal[int]
	ref   runtime.Ref[runtime.ControlHandle]
}

func (u *Panel) Init(c *runtime.Ctx) {
	u.count = runtime.Signal(c, 1)
	_ = u.Name.Get()                      // GX1001 (1)
	_ = fmt.Sprintf("sig=%v", u.count)    // GX1001 (2)

	// Allowed: explicit one-time UntrackDo snapshot, Ref.Get(), method value, and reactive closures.
	c.Runtime().UntrackDo(func() {
		_ = u.Name.Get()
		_ = u.snapshotHelper()
	})
	_, _ = u.ref.Get()
	_ = u.Name.Get
	_ = runtime.Computed(c, func() int {
		return u.sharedRead()
	})
	c.OnMount(func() {
		_ = u.sharedRead()
	})
}

func (u *Panel) snapshotHelper() string {
	return u.Name.Get()
}

// Called from both Computed (roleTracked) and OnMount (roleHandler) -> roleUnknown (0 false positives).
func (u *Panel) sharedRead() int {
	return u.count.Get()
}

func BadPureGoViews(sig *signals.Signal[string]) runtime.View {
	_ = portal.NewTemplatePortal(func(_ struct{}) runtime.View {
		return ui.Label(sig.Get()) // GX1001 (3)
	}, nil)

	return ui.Comp("Demo", func(c *runtime.Ctx) runtime.View {
		_ = sig.Get() // GX1001 (4)
		return ui.VBox(
			ui.Label().Text(func() string { return sig.Get() }), // valid tracked closure
		)
	})
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	// Expect 5 GX1001 findings: 1 in panel.gx (line 6 raw:RawTitle) + 4 in panel.go!
	assertDiagCodes(t, diags,
		vet.CodeSetupRead,
		vet.CodeSetupRead,
		vet.CodeSetupRead,
		vet.CodeSetupRead,
		vet.CodeSetupRead,
	)

	// Verify in-memory .gx diagnostic mapped accurately to panel.gx line 6 (and never wrote panel_gx.go).
	foundGX := false
	for _, d := range diags {
		if strings.HasSuffix(d.File, "panel.gx") {
			foundGX = true
			if d.Line != 6 {
				t.Fatalf("expected panel.gx GX1001 on line 6, got %s", d.String())
			}
		}
	}
	if !foundGX {
		t.Fatalf("expected GX1001 mapped to panel.gx, got %v", diags)
	}
	if _, err := os.Stat(filepath.Join(dir, "panel_gx.go")); !os.IsNotExist(err) {
		t.Fatal("vet.Check must never write *_gx.go files to disk")
	}
}

func TestGX1002TrackedWriteInGoAndGXTemplate(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"counter.gx": `package demo

import "time"

component (u *Counter) Counter(
	model Value: int = 0,
	out Changed(v int),
) state {
	@let fallbackDur = 2 * time.Second
	<VBox>
		<Label text={u.badFormatAndMutate()} />
		<Button text="OK" @Click={u.onClick()} />
	</VBox>
}
`,
		"counter.go": `package demo

import (
	"strconv"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type counterState struct {
	srt *signals.Runtime
	aux *signals.Signal[int]
}

func (u *Counter) Init(c *runtime.Ctx) {
	u.srt = c.Runtime()
	u.aux = runtime.Signal(c, 0)

	// Valid writes in Effect and AfterRenderSpec.Write:
	c.Effect("sync", func() {
		if u.Value.Get() < 0 {
			u.aux.Set(0)
		}
	})
	c.AfterRenderEffect(runtime.AfterRenderSpec{
		EarlyRead: func() {
			u.aux.Set(1) // GX1002 (1): EarlyRead in AfterRenderEffect is read-only!
		},
		Write: func() {
			u.aux.Set(2) // valid in Write phase
		},
	})

	// UntrackDo inside Computed still preserves enclosing roleTracked write prohibition:
	_ = runtime.Computed(c, func() int {
		u.srt.UntrackDo(func() {
			u.aux.Update(func(v int) int { return v + 1 }) // GX1002 (2)
		})
		return u.Value.Get()
	})
}

// Called exclusively from .gx reactive text={...} LazyProp/WatchBlock -> inherits roleTracked!
func (u *Counter) badFormatAndMutate() string {
	u.Value.Set(u.srt, 99)     // GX1002 (3)
	u.Changed.Emit(u.srt, 99)  // GX1002 (4)
	return strconv.Itoa(u.aux.Get())
}

func (u *Counter) onClick() {
	u.Value.Set(u.srt, u.Value.Get()+1)
	u.Changed.Emit(u.srt, u.Value.Get())
}

func BadInlinePropWrite(sig *signals.Signal[int]) runtime.View {
	return ui.Label().Text(func() string {
		sig.Set(42) // GX1002 (5)
		return "bad"
	})
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		vet.CodeTrackedWrite,
		vet.CodeTrackedWrite,
		vet.CodeTrackedWrite,
		vet.CodeTrackedWrite,
		vet.CodeTrackedWrite,
	)
}

func TestGX1003DIAndAfterRenderConstructorWindow(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"di.go": `package demo

import (
	"github.com/gradii/gx/headless"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
)

var (
	 TokA = runtime.NewToken[string]("A")
	 TokB = runtime.NewToken[int]("B")
)

func ValidAndInvalidDI() runtime.View {
	return ui.Comp("DIScope", func(c *runtime.Ctx) runtime.View {
		// Valid in roleSetup:
		TokA.Provide(c, "hello")
		inj := c.Injector()

		// Valid Inject inside ProvideFactory, but Provide inside roleFactory is GX1003 (1):
		TokB.ProvideFactory(c, func(fc *runtime.Ctx) int {
			_ = TokA.Inject(fc) // valid in roleFactory
			TokA.Provide(fc, "illegal-nested-provide") // GX1003 (1)
			return 7
		})

		c.Effect("bad-di-in-effect", func() {
			_, _ = TokA.TryInject(c) // GX1003 (2)
		})

		return ui.Button("Run").OnClick(func() {
			// Valid runtime Injector lookup in event handler:
			_, _ = TokA.TryResolve(inj)
			headless.CloseOverlay(inj)

			// Illegal constructor-only calls in event handler:
			_ = TokA.Inject(c) // GX1003 (3)
			c.AfterNextRender(runtime.AfterRenderSpec{ // GX1003 (4)
				Write: func() {},
			})
		})
	})
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		vet.CodeDIOutsideSetup,
		vet.CodeDIOutsideSetup,
		vet.CodeDIOutsideSetup,
		vet.CodeDIOutsideSetup,
	)
}

func TestGX1004TrackedPrimitiveAllocation(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"alloc.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
)

func BadAllocations() runtime.View {
	return ui.Comp("AllocDemo", func(c *runtime.Ctx) runtime.View {
		good := runtime.Signal(c, "ok")
		return ui.Label().Text(func() string {
			badSig := runtime.Signal(c, "leak") // GX1004 (1)
			c.Effect("leakFx", func() {})       // GX1004 (2)
			return good.Get() + badSig.Get()
		})
	})
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags, vet.CodeTrackedAlloc, vet.CodeTrackedAlloc)
}

func TestGX1006RepeaterConstantAndValueAddrKeys(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"list.gx": `package demo

component (u *ListPanel) ListPanel(
	in Items: []Item,
	in PtrItems: []*Item,
) {
	<VBox>
		@for (it of u.Items.Get(); track $index) {
			<Label text={it.Name} />
		}
		@for (it of u.Items.Get(); track it.ID) {
			<Label text={it.Name} />
		}
		@for (it of u.PtrItems.Get(); track it) {
			<Label text={it.Name} />
		}
		@for (it of u.Items.Get(); track "constant-key") {
			<Label text={it.Name} />
		}
		@for (it of u.Items.Get(); track &it.Name) {
			<Label text={it.Name} />
		}
	</VBox>
}
`,
		"list.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
)

type HeapNode struct {
	Key int
}

type Item struct {
	ID   int
	Name string
	Heap *HeapNode
}

func PureGoLists(items runtime.In[[]Item]) runtime.View {
	return ui.VBox(
		// Valid: field value key and auto-dereferenced inner heap pointer address (&it.Heap.Key).
		ui.For(items, func(it Item) int { return it.ID }, func(r *runtime.RowCtx[Item, int]) runtime.View {
			return ui.Label("ok")
		}),
		ui.For(items, func(it Item) *int { return &it.Heap.Key }, func(r *runtime.RowCtx[Item, *int]) runtime.View {
			return ui.Label("ok-heap-ptr")
		}),
		// Invalid 1: constant key
		ui.For(items, func(it Item) int { return 0 }, func(r *runtime.RowCtx[Item, int]) runtime.View {
			return ui.Label("const")
		}),
		// Invalid 2: address of by-value loop parameter &it
		ui.For(items, func(it Item) *Item { return &it }, func(r *runtime.RowCtx[Item, *Item]) runtime.View {
			return ui.Label("addr")
		}),
		// Invalid 3: address of local value variable copy inside keyFn (cp := it; return &cp)
		ui.For(items, func(it Item) *Item {
			cp := it
			return &cp
		}, func(r *runtime.RowCtx[Item, *Item]) runtime.View {
			return ui.Label("local-copy-addr")
		}),
	)
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		vet.CodeBadRepeaterKey,
		vet.CodeBadRepeaterKey,
		vet.CodeBadRepeaterKey,
		vet.CodeBadRepeaterKey,
		vet.CodeBadRepeaterKey,
	)

	var gxLines []int
	for _, d := range diags {
		if strings.HasSuffix(d.File, "list.gx") {
			gxLines = append(gxLines, d.Line)
		}
	}
	if len(gxLines) != 2 || gxLines[0] != 17 || gxLines[1] != 20 {
		t.Fatalf("expected list.gx GX1006 lines [17, 20], got %v (all=%v)", gxLines, diags)
	}
}

func TestGX1007SliceAndMapSignalMissingEqual(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"slice_sig.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type Box struct {
	Tags []string
}

func SliceSignals(srt *signals.Runtime) runtime.View {
	// Valid: SliceSignal, custom Equal option, scalar signal, struct signal.
	_ = srt.NewSignal([]int{1, 2}, signals.SignalOptions[[]int]{Equal: runtime.AlwaysUpdate[[]int]})
	_ = srt.NewSignal(42)
	_ = srt.NewSignal(Box{Tags: []string{"a"}})

	// Invalid: slice/map signals without Equal
	_ = srt.NewSignal([]string{"a"}) // GX1007 (1)
	_ = srt.NewSignal(map[string]int{"k": 1}, signals.SignalOptions[map[string]int]{DebugName: "m"}) // GX1007 (2)

	return ui.Comp("SliceComp", func(c *runtime.Ctx) runtime.View {
		_ = runtime.SliceSignal(c, []int{1})
		_ = runtime.Signal(c, []int{1, 2}) // GX1007 (3)
		return ui.Label("done")
	})
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		vet.CodeSliceNoEqual,
		vet.CodeSliceNoEqual,
		vet.CodeSliceNoEqual,
	)
}

func TestGX1008GoroutineOffThreadUIAccess(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"async.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func bgWorker(s *signals.Signal[string]) {
	s.Set("race") // GX1008 (1): bgWorker is invoked exclusively via go bgWorker(...)
}

func AsyncComponent() runtime.View {
	return ui.Comp("AsyncDemo", func(c *runtime.Ctx) runtime.View {
		status := runtime.Signal(c, "idle")
		var btnRef runtime.Ref[runtime.ControlHandle]

		return ui.Button("Fetch").Ref(&btnRef).OnClick(func() {
			// Valid 1: marshaling back onto main UI thread via ScheduleAsync
			go func() {
				c.Runtime().ScheduleAsync(func() {
					status.Set("ok")
					if h, ok := btnRef.Get(); ok {
						h.Focus()
					}
				})
			}()

			// Valid 2: isolated goroutine-local Runtime & Signal
			go func() {
				localRT := signals.NewRuntime()
				localSig := localRT.NewSignal(1)
				localSig.Set(2)
			}()

			// Invalid: direct off-thread Signal, local alias, m.Runtime(), and Ref/ControlHandle access
			go bgWorker(status)
			go func() {
				status.Set("off-thread") // GX1008 (2)
				alias := status
				alias.Set("alias-bypass") // GX1008 (3): local alias must NOT bypass GX1008!
				_ = c.Host()              // GX1008 (4): non-ScheduleAsync Ctx method forbidden off-thread!
				if h, ok := btnRef.Get(); ok { // GX1008 (5)
					h.Focus() // GX1008 (6): local handle from Ref.Get() must NOT bypass GX1008!
				}
			}()
		})
	})
}

func BadAssemblerGoroutine(m *runtime.Assembler) {
	go func() {
		m.Runtime().ScheduleAsync(func() {}) // GX1008 (7): Assembler m is NOT safe off-thread!
	}()
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		vet.CodeGoroutineUI,
		vet.CodeGoroutineUI,
		vet.CodeGoroutineUI,
		vet.CodeGoroutineUI,
		vet.CodeGoroutineUI,
		vet.CodeGoroutineUI,
		vet.CodeGoroutineUI,
	)
}

func TestGXIgnoreDirectiveInGoAndGXFiles(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"ignore.gx": `package demo

component (u *IgnoreComp) IgnoreComp(in Items: []string) state {
	<VBox>
		//gx:ignore GX1006 -- single-row test fixture
		@for (it of u.Items.Get(); track "const") {
			<Label text={it} />
		}
		@for (it of u.Items.Get(); track "unignored-const") {
			<Label text={it} />
		}
	</VBox>
}
`,
		"ignore.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
)

type ignoreCompState struct{}

func (u *IgnoreComp) Init(c *runtime.Ctx) {
	_ = u.Items.Get() //gx:ignore GX1001 -- inline ignore works
	//gx:ignore
	_ = u.Items.Get() // bare gx:ignore without code MUST NOT suppress GX1001!

	var fn func() string
	fn = func() string {
		_ = runtime.Signal(c, 1) // GX1004 via var fn; fn = ... assignment propagation
		return "x"
	}
	_ = ui.Label().Text(fn)
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	// Expect:
	// 1. ignore.go: bare `//gx:ignore` does not suppress GX1001
	// 2. ignore.go: `fn = func()...` single assignment propagates roleTracked -> GX1004
	// 3. ignore.gx: second unignored `@for (...; track "unignored-const")` -> GX1006 (line 9)
	assertDiagCodes(t, diags,
		vet.CodeSetupRead,
		vet.CodeTrackedAlloc,
		vet.CodeBadRepeaterKey,
	)
	for _, d := range diags {
		if strings.HasSuffix(d.File, "ignore.gx") && d.Line != 9 {
			t.Fatalf("expected unignored .gx GX1006 on line 9, got %s", d.String())
		}
	}
}

func TestVetReportsInMemoryGXTypeErrorMappedToGXLine(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"go.mod": "module example.com/demo\n\ngo 1.27\n",
		"card.gx": `package demo

component (u *Card) Card(in Title: string) state {
	<VBox>
		<Label text={u.MissingHelper()} />
	</VBox>
}
`,
	})
	// Remove synthetic go.mod so fallback resolves gx exports from repo module while companion card.go triggers strictTypes.
	_ = os.Remove(filepath.Join(dir, "go.mod"))
	if err := os.WriteFile(filepath.Join(dir, "card.go"), []byte(`package demo

import "github.com/gradii/gx/runtime"

type cardState struct{}

func (u *Card) Init(_ *runtime.Ctx) {}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := vet.Check([]string{dir})
	if err == nil {
		t.Fatal("expected vet.Check to report undefined u.MissingHelper() in in-memory card.gx")
	}
	if !strings.Contains(err.Error(), "card.gx:5:") {
		t.Fatalf("expected error mapped to card.gx:5:, got: %v", err)
	}
}

func TestGX1009IgnoredMouseInteraction(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"child.gx": `package demo

component (u *Child) Child(out Closed()) {
	<Control />
}
`,
		"mouse.gx": `package demo

component (u *MouseDemo) MouseDemo(in Tip: string, out Hit()) {
	<VBox>
		<Label text="ok-auto-tip" tooltip={u.Tip.Get()} />
		<HBox mouseFilter="auto" @PointerEnter={u.Hit.Emit(nil)} />
		<Panel mouseFilter="ignore" focusMode="all" />
		<Child mouseFilter="ignore" @Closed={u.Hit.Emit(nil)} />
		//gx:ignore GX1009
		<Label
			text="suppressed"
			tooltip={u.Tip.Get()}
			mouseFilter="ignore"
		/>
		<Label text="bad1" tooltip={u.Tip.Get()} mouseFilter="ignore" />
		<VBox mouseFilter="ignore" @Click={u.Hit.Emit(nil)} />
		<Panel mouseFilter="ignore" focusMode="click" />
	</VBox>
}
`,
		"mouse_go.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
)

func BuildMouseGo() runtime.View {
	return ui.VBox(
		ui.Label("ok").Tooltip("tip"),
		ui.HBox().MouseFilter(style.MouseAuto).OnClick(func() {}),
		ui.HBox().MouseFilter(style.MouseIgnore).OnClick(func() {}).MouseFilter(style.MousePass),
		ui.HBox().MouseFilter(style.MouseIgnore).OnClick(func() {}), //gx:ignore GX1009
		ui.HBox().MouseFilter(style.MouseIgnore).OnPointerEnter(func() {}),
		ui.Label("bad-tip").Tooltip("tip").MouseFilter(style.MouseIgnore),
	)
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		vet.CodeIgnoredMouseInteraction,
		vet.CodeIgnoredMouseInteraction,
		vet.CodeIgnoredMouseInteraction,
		vet.CodeIgnoredMouseInteraction,
		vet.CodeIgnoredMouseInteraction,
	)
}

func TestVetShowDirectiveAndPureGoShow(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"show.gx": `package demo

component (u *ShowBad) ShowBad(in Open: bool, in Alt: bool, out Hit()) state {
	@show u.badCond() {
		<Button mouseFilter="ignore" @Click={u.Hit.Emit(nil)} />
	} @else if u.badAlt() {
		<Panel mouseFilter="ignore" focusMode="click" />
	} @else {
		<Label text="tip" tooltip="never" mouseFilter="ignore" />
	}
}
`,
		"show.go": `package demo

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

type showBadState struct {
	sig *signals.Signal[int]
}

func (u *ShowBad) Init(c *runtime.Ctx) {
	u.sig = runtime.Signal(c, 0)
}

func (u *ShowBad) badCond() bool {
	u.sig.Set(1)
	return u.Open.Get()
}

func (u *ShowBad) badAlt() bool {
	u.sig.Set(2)
	return u.Alt.Get()
}

func BuildPureGoShowBad(rt *signals.Runtime, sig *signals.Signal[int], open *signals.Signal[bool]) runtime.View {
	return ui.Show(func() bool {
		sig.Set(1)
		_ = rt.NewSignal(0)
		return open.Get()
	}, ui.Comp("BadBranch", func(c *runtime.Ctx) runtime.View {
		_ = sig.Get()
		return ui.HBox().MouseFilter(style.MouseIgnore).OnClick(func() {})
	})).ElseIf(func() bool {
		sig.Set(2)
		return true
	}, ui.Label("alt"))
}
`,
	})

	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags,
		// show.go (sorted before show.gx):
		//   badCond (GX1002), badAlt (GX1002),
		//   BuildPureGoShowBad: Show cond (GX1002, GX1004), Comp setup (GX1001), HBox (GX1009), ElseIf cond (GX1002)
		vet.CodeTrackedWrite,
		vet.CodeTrackedWrite,
		vet.CodeTrackedWrite,
		vet.CodeTrackedAlloc,
		vet.CodeSetupRead,
		vet.CodeIgnoredMouseInteraction,
		vet.CodeTrackedWrite,
		// show.gx: 3x GX1009 across @show, @else if, @else
		vet.CodeIgnoredMouseInteraction,
		vet.CodeIgnoredMouseInteraction,
		vet.CodeIgnoredMouseInteraction,
	)
}

func TestVetIgnoreDirectiveInsideRawStringDoesNotSuppressViolation(t *testing.T) {
	dir := writePkgFiles(t, map[string]string{
		"card.gx": `package demo

component (u *Card) Card(in Title: string) state {
	<Label text={u.Title.Get()} />
}
`,
		"card.go": "package demo\n\nimport \"github.com/gradii/gx/runtime\"\n\ntype cardState struct{}\n\nconst fakeIgnore = `\n//gx:ignore GX1001\n`\n\nfunc (u *Card) Init(c *runtime.Ctx) {\n\t_ = `\n//gx:ignore GX1001` + \"\"\n\t_ = u.Title.Get()\n}\n",
	})
	diags, err := vet.Check([]string{dir})
	if err != nil {
		t.Fatalf("vet.Check failed: %v", err)
	}
	assertDiagCodes(t, diags, vet.CodeSetupRead)
}
