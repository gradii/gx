package compiler

import (
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleShopGX = `package shop

import "fmt"

component (u *Badge) Badge(
	in Text: string = "NEW",
) {
	<style>
		.pill { padding: 2 6; radius: 4; bg: $accent.primary; color: $text.inverse; font-size: 11; }
	</style>
	<Panel class="pill">
		<Label text={u.Text.Get()} />
	</Panel>
}

component (u *ShopPanel) ShopPanel(
	in Title: string = "Shop",
	model Search: string = "",
	out Close(),
	slot HeaderExtra,
) state {
	<style>
		.panel { padding: 12; radius: 8; bg: $surface.card; border: 1 $border.subtle; }
		.row   { padding: 6 10; radius: 4; &:hover { bg: $surface.hover; } }
		.zebra { bg: $surface.elevated; }
	</style>

	<Panel class="panel" expand="both">
		<VBox gap=8 expand="both">
			<HBox gap=6>
				<Label text={u.Title.Get()} fontSize=18 expand="h" />
				<LineEdit model:Text={u.Search} placeholder="Filter..." />
				<slot name="HeaderExtra" />
				<Button label="Close" @Click={u.Close.Emit(nil)} />
			</HBox>

			@if u.loading.Get() {
				<Label text="Loading..." />
			} @else {
				@for (item of u.items.Get(); track item.ID) {
					<HBox class="row" class:zebra={$odd} gap=6>
						<Label text={fmt.Sprintf("#%d %s", $index+1, item.Name)} expand="h" />
						<Badge Text={fmt.Sprintf("$%d", item.Price)} />
						<Button label="Buy" @Click={u.buy(item, $index)} />
					</HBox>
					@if !$last {
						<HSeparator />
					}
				} @empty {
					<Label text="No items" />
				}
			}
		</VBox>
	</Panel>
}
`

func mustParseValidGo(t *testing.T, name string, goSrc []byte) {
	t.Helper()
	fset := token.NewFileSet()
	if _, err := goparser.ParseFile(fset, name, goSrc, goparser.AllErrors); err != nil {
		t.Fatalf("generated Go code for %s failed go/parser: %v\n--- code ---\n%s", name, err, string(goSrc))
	}
}

func TestCompileGXGeneratesFlatAOTBlocksStylesAndOneTimeScaffold(t *testing.T) {
	res, err := CompileFile("shop_panel.gx", []byte(sampleShopGX))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "shop_panel_gx.go", res.GoCode)
	mustParseValidGo(t, "shop_panel.go", res.StateScaffold)
	code := string(res.GoCode)

	legacyPkg := "github.com/gradii/gx/" + "rt"
	if strings.Contains(code, legacyPkg) || strings.Contains(code, "\t"+"rt.") || strings.Contains(code, "("+"rt.") {
		t.Fatalf("generated Go code still references legacy abbreviated package instead of `runtime`:\n%s", code)
	}

	// 1. Verify flat AOT Block struct specialization (node fields + typed prev fields, 0 []any!).
	for _, needle := range []string{
		`"github.com/gradii/gx/runtime"`,
		"type _badgeRootBlock struct",
		"type _shopPanelRootBlock struct",
		"prev0 string",
		"//line shop_panel.gx:",
		"_gxStyle_ShopPanel_panel = style.NewClass(",
		"style.OnHover(style.StateBgToken(style.TokenSurfaceHover))",
		"runtime.RowVal(_row1, _items1[0])",
		"_for1.Init(m, true,",
		"_row1.Odd()",
		"_row1.Index()",
		"_row1.Last()",
		"runtime.LazyProp(m, func() string",
		"var _gxTView_Badge = runtime.TView{Type: runtime.TViewComponent",
		"m.EnterAOT(&_b.BlockHead, &_gxTView_Badge, u.Mods, nil)",
		"m.LeaveAOT()",
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("generated Go code missing %q:\n%s", needle, code)
		}
	}

	// 2. Verify one-time companion .go state scaffolding uses runtime.Ctx and NEVER overwrites existing hand-written logic!
	tmpDir := t.TempDir()
	gxPath := filepath.Join(tmpDir, "shop_panel.gx")
	goPath := filepath.Join(tmpDir, "shop_panel.go")
	if err := os.WriteFile(gxPath, []byte(sampleShopGX), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CompileAndWrite(gxPath); err != nil {
		t.Fatalf("CompileAndWrite failed: %v", err)
	}
	scaffolded, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatalf("expected companion shop_panel.go scaffolded on first run: %v", err)
	}
	for _, needle := range []string{
		`"github.com/gradii/gx/runtime"`,
		"type shopPanelState struct",
		"func (u *ShopPanel) Init(c *runtime.Ctx)",
	} {
		if !strings.Contains(string(scaffolded), needle) {
			t.Fatalf("scaffold missing %q:\n%s", needle, string(scaffolded))
		}
	}

	customUserLogic := "// MY HAND-WRITTEN LOGIC — MUST NEVER BE OVERWRITTEN\npackage shop\n"
	if err := os.WriteFile(goPath, []byte(customUserLogic), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CompileAndWrite(gxPath); err != nil {
		t.Fatal(err)
	}
	afterRecompile, _ := os.ReadFile(goPath)
	if string(afterRecompile) != customUserLogic {
		t.Fatalf("CompileAndWrite overwrote hand-written companion .go file!\ngot:\n%s", string(afterRecompile))
	}
}

func TestForWithoutDollarLoopVarsEmitsZeroIndexTracking(t *testing.T) {
	// Outer @for uses NO $index/$count/$first/$last/$even/$odd (even though it has "$" literals
	// and a nested inner @for that DOES use $index). Outer @for must emit Init(m, false, ...).
	const src = `package feed

component (u *FeedList) FeedList() {
	<VBox gap=4>
		@for (group of u.groups.Get(); track group.ID) {
			@if group.Currency == "$" {
				<Label text="$100" />
			}
			<Button label={group.Title} @KeyDown={u.onGroupKey(group.ID, $event)} />
			@for (sub of group.Items; track sub.ID) {
				<Label text={sub.Label} fontSize={$index + 12} />
			}
		}
	</VBox>
}
`
	res, err := CompileFile("feed.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "feed_gx.go", res.GoCode)
	code := string(res.GoCode)

	// _for1 is the outer loop (no $index used -> trackIndex = false -> 0 index signals);
	// _for2 is the inner loop (uses $index -> trackIndex = true).
	if !strings.Contains(code, "_for1.Init(m, false, nil, anim.Transition{})") {
		t.Fatalf("expected outer @for without $index/$count/$first/$last/$even/$odd to emit trackIndex=false (0 index signals), got:\n%s", code)
	}
	if !strings.Contains(code, "u.onGroupKey(group.ID, _ev)") || strings.Contains(code, "Even()t") {
		t.Fatalf("expected $event inside @for to lower cleanly to _ev without colliding with $even:\n%s", code)
	}
	if strings.Contains(code, "_row1.Index()") || strings.Contains(code, "_row1.Count()") ||
		strings.Contains(code, "_row1.First()") || strings.Contains(code, "_row1.Last()") ||
		strings.Contains(code, "_row1.Even()") || strings.Contains(code, "_row1.Odd()") {
		t.Fatalf("outer @for unexpectedly referenced index/count accessors on _row1:\n%s", code)
	}
	if !strings.Contains(code, "_for2.Init(m, true, nil, anim.Transition{})") {
		t.Fatalf("expected inner @for using $index to emit trackIndex=true, got:\n%s", code)
	}

	// Verify each of the 6 loop variables individually flips trackIndex to true.
	for _, loopVar := range []string{"$index", "$count", "$first", "$last", "$even", "$odd"} {
		var expr string
		if loopVar == "$index" || loopVar == "$count" {
			expr = loopVar + " > 0"
		} else {
			expr = loopVar
		}
		varSrc := `package feed
component (u *C) C() {
	<VBox>
		@for (it of u.list; track it.ID) {
			<Label text={it.Name} hidden={` + expr + `} />
		}
	</VBox>
}
`
		r, err := CompileFile("var.gx", []byte(varSrc))
		if err != nil {
			t.Fatalf("CompileFile(%s) failed: %v", loopVar, err)
		}
		if !strings.Contains(string(r.GoCode), "_for1.Init(m, true,") {
			t.Fatalf("expected @for using %s to emit trackIndex=true:\n%s", loopVar, string(r.GoCode))
		}
	}
}

func TestStdlibRuntimeImportCollisionAvoidance(t *testing.T) {
	const src = `package diag

import (
	"fmt"
	"runtime"
)

component (u *DiagBar) DiagBar() {
	<Foldable title="Diagnostics">
		<:Header>
			<Label text={fmt.Sprintf("goroutines=%d arch=%s", runtime.NumGoroutine(), runtime.GOARCH)} />
		</:Header>
		<Label text="Body" />
	</Foldable>
}
`
	res, err := CompileFile("diag.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "diag_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, needle := range []string{
		`_gxrt "github.com/gradii/gx/runtime"`,
		`"runtime"`,
		"runtime.NumGoroutine()",
		"_gxrt.BlockHead",
		"_gxrt.Assembler",
		"_gxrt.SubSlotHeader",
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("expected %q when user imports stdlib runtime:\n%s", needle, code)
		}
	}
}

func TestRawPropEscapeHatchAndQuotedLiteralTypes(t *testing.T) {
	const src = `package demo

component (u *ItemView) ItemView(
	in Label: string = "",
) {
	<Label text={u.Label.Get()} />
}

component (u *HostView) HostView() {
	<VBox gap=4>
		<ExternalRichText
			raw:Policy={customPolicy()}
			raw:OnLink={func(url string) { handleLink(url) }}
		/>
		<ItemView Label="true" />
		<ItemView Label="42" />
		<ItemView Label="0.5" />
	</VBox>
}
`
	res, err := CompileFile("raw_demo.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "raw_demo_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, needle := range []string{
		"Policy: customPolicy()",
		"OnLink: func(url string) { handleLink(url) }",
		`Label: runtime.V("true")`,
		`Label: runtime.V("42")`,
		`Label: runtime.V("0.5")`,
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("generated code missing %q:\n%s", needle, code)
		}
	}

	// raw: on a native widget must produce a file.gx:LINE compile error.
	const badRawOnNative = `package demo
component (u *Bad) Bad() {
	<Label raw:Foo={123} />
}
`
	if _, err := CompileFile("bad_raw.gx", []byte(badRawOnNative)); err == nil || !strings.Contains(err.Error(), "bad_raw.gx:3:") {
		t.Fatalf("expected bad_raw.gx:3 compile error for raw: on native widget, got: %v", err)
	}
}

func TestCrossFilePeerIndexingSlotsEventsGenericsAndMultiRootFragmentErrors(t *testing.T) {
	dir := t.TempDir()

	files := map[string]string{
		"card.gx": `package uikit

component (u *Card) Card(
	in Title: string = "",
	slot Header,
	slot Children,
	slot Footer,
) {
	<Panel>
		<VBox gap=6>
			<slot name="Header" />
			<slot />
			<slot name="Footer" />
		</VBox>
	</Panel>
}
`,
		"picker.gx": `package uikit

component (u *Picker[T]) Picker[T any](
	in Items: []T = nil,
	out Pick(item T),
	out Cancel(),
	slot Row(r: T),
) {
	<VBox gap=4>
		@for (it of u.Items.Get(); track it) {
			<HBox>
				<slot name="Row" r={it} />
				<Button label="Pick" @Click={u.Pick.Emit(nil, it)} />
			</HBox>
		}
		<Button label="Cancel" @Click={u.Cancel.Emit(nil)} />
	</VBox>
}
`,
		"frag_pair.gx": `package uikit

component (u *FragPair) FragPair(
	in Left: string = "A",
	in Right: string = "B",
) {
	<Label text={u.Left.Get()} />
	<Label text={u.Right.Get()} />
}
`,
		"portal_only.gx": `package uikit

component (u *PortalToast) PortalToast() {
	<Portal layer="toast">
		<Label text="Floating" />
	</Portal>
}
`,
		"page.gx": `package uikit

component (u *Page) Page() state {
	<style>
		.card { padding: 8; }
	</style>

	<Card Title="Users" class="card" expand="both" minWidth=240 minHeight=120 tooltip="User directory">
		<:Header>
			<Label text="Directory Header" />
		</:Header>
		<Picker[string]
			Items={u.names}
			@Pick={u.onPick($event)}
			@Cancel={u.onCancel()}
		>
			<:Row let:name>
				<Label text={name} />
			</:Row>
		</Picker>
		<FragPair Left="X" Right="Y" hidden={u.hidePair} />
		<PortalToast />
		<:Footer>
			<Label text="Directory Footer" />
		</:Footer>
	</Card>
}
`,
	}

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	peers, err := IndexDirectoryPeers(dir, DefaultCatalog())
	if err != nil {
		t.Fatalf("IndexDirectoryPeers failed: %v", err)
	}
	if peers["Card"].RootKind != RootSingleWidget {
		t.Fatalf("expected Card RootSingleWidget, got %v", peers["Card"].RootKind)
	}
	if peers["FragPair"].RootKind != RootMultiFragment {
		t.Fatalf("expected FragPair RootMultiFragment, got %v", peers["FragPair"].RootKind)
	}
	if peers["PortalToast"].RootKind != RootMultiFragment {
		t.Fatalf("expected PortalToast RootMultiFragment, got %v", peers["PortalToast"].RootKind)
	}

	for name := range files {
		res, err := CompileAndWrite(filepath.Join(dir, name), CompileOptions{PeerComponents: peers})
		if err != nil {
			t.Fatalf("CompileAndWrite(%s) failed: %v", name, err)
		}
		mustParseValidGo(t, strings.TrimSuffix(name, ".gx")+"_gx.go", res.GoCode)
		if name == "page.gx" {
			code := string(res.GoCode)
			for _, needle := range []string{
				"Pick: func(_ev string)",
				"u.onPick(_ev)",
				"Row: func(name string) runtime.View",
				`Tooltip: runtime.V("User directory")`,
			} {
				if !strings.Contains(code, needle) {
					t.Fatalf("cross-file compiled page_gx.go missing %q:\n%s", needle, code)
				}
			}
		}
	}

	// Verify BOTH same-file AND cross-file multi-root Fragment Mods rejection for all required modifiers!
	modCases := []struct {
		name string
		attr string
	}{
		{"class", `class="box"`},
		{"classCond", `class:box={true}`},
		{"expand", `expand="h"`},
		{"minWidth", `minWidth=120`},
		{"minHeight", `minHeight=40`},
		{"tooltipStatic", `tooltip="tip"`},
		{"tooltipExpr", `tooltip={u.tip()}`},
	}

	for _, tc := range modCases {
		// 1. Cross-file multi-root Fragment component (FragPair defined in frag_pair.gx)
		crossSrc := `package uikit

component (u *BadCaller) BadCaller() {
	<style>
		.box { padding: 4; }
	</style>
	<VBox>
		<FragPair ` + tc.attr + ` />
	</VBox>
}
`
		_, err := CompileFileWithOptions("bad_cross.gx", []byte(crossSrc), CompileOptions{PeerComponents: peers})
		if err == nil {
			t.Fatalf("cross-file multi-root Fragment with %s (%s) unexpectedly succeeded", tc.name, tc.attr)
		}
		if !strings.Contains(err.Error(), "bad_cross.gx:8:") {
			t.Fatalf("cross-file multi-root error for %s missing 'bad_cross.gx:8:': %v", tc.name, err)
		}

		// 2. Same-file multi-root Fragment component
		sameSrc := `package uikit

component (u *LocalFrag) LocalFrag() {
	<Label text="one" />
	<Label text="two" />
}

component (u *BadLocal) BadLocal() {
	<style>
		.box { padding: 4; }
	</style>
	<VBox>
		<LocalFrag ` + tc.attr + ` />
	</VBox>
}
`
		_, err = CompileFile("bad_same.gx", []byte(sameSrc))
		if err == nil {
			t.Fatalf("same-file multi-root Fragment with %s (%s) unexpectedly succeeded", tc.name, tc.attr)
		}
		if !strings.Contains(err.Error(), "bad_same.gx:13:") {
			t.Fatalf("same-file multi-root error for %s missing 'bad_same.gx:13:': %v", tc.name, err)
		}
	}

	// Verify cross-file unknown named slot & unknown out event report exact file.gx:LINE errors.
	badSlotSrc := `package uikit
component (u *BadSlot) BadSlot() {
	<Card>
		<:NonExistent>
			<Label text="oops" />
		</:NonExistent>
	</Card>
}
`
	if _, err := CompileFileWithOptions("bad_slot.gx", []byte(badSlotSrc), CompileOptions{PeerComponents: peers}); err == nil || !strings.Contains(err.Error(), "bad_slot.gx:4:") {
		t.Fatalf("expected bad_slot.gx:4 error for undeclared cross-file slot, got: %v", err)
	}

	badOutSrc := `package uikit
component (u *BadOut) BadOut() {
	<Card @NonExistent={u.noop()} />
}
`
	if _, err := CompileFileWithOptions("bad_out.gx", []byte(badOutSrc), CompileOptions{PeerComponents: peers}); err == nil || !strings.Contains(err.Error(), "bad_out.gx:3:") {
		t.Fatalf("expected bad_out.gx:3 error for undeclared cross-file out event, got: %v", err)
	}
}

func TestPhase1GeneratedWithBuildersCodegen(t *testing.T) {
	const src = `package uikit

component (u *Widget[T]) Widget[T any](
	in Title: string = "",
	in Selected: T,
	in Items: []T = nil,
	in Focus: runtime.Focusable = nil,
	in Mode: CustomMode,
	model Open: bool = false,
	out Pick(item T),
	out Done(),
	slot Footer,
	slot Row(item T),
) {
	<VBox>
		<Button label={u.Title.Get()} @Click={u.Done.Emit(m.Runtime()); u.Open.Set(m.Runtime(), false)} />
		<slot name="Footer" />
	</VBox>
}

component (f *MultiRoot) MultiRoot() {
	<Label text="A" />
	<Label text="B" />
}
`
	res, err := CompileFile("widget.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "widget_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, want := range []string{
		`func (_v Widget[T]) WithTitle[_gxV runtime.StringVal](v _gxV) Widget[T]`,
		`func (_v Widget[T]) WithSelected(v runtime.In[T]) Widget[T]`,
		`func (_v Widget[T]) WithItems[_gxV runtime.SliceVal[T]](v _gxV) Widget[T]`,
		`func (_v Widget[T]) WithFocus(v runtime.In[runtime.Focusable]) Widget[T]`,
		`type _gxVal_Widget_Mode[T any] interface`,
		`func (_v Widget[T]) WithMode[_gxV _gxVal_Widget_Mode[T]](v _gxV) Widget[T]`,
		`func (_v Widget[T]) WithOpen[_gxM runtime.ModelVal[bool]](m _gxM) Widget[T]`,
		`func (_v Widget[T]) WithPick(fn runtime.Out[T]) Widget[T]`,
		`func (_v Widget[T]) WithDone(fn runtime.Action) Widget[T]`,
		`func (_v Widget[T]) WithFooter(views ...runtime.View) Widget[T]`,
		`func (_v Widget[T]) WithRow(fn func(T) runtime.View) Widget[T]`,
		`func (_v Widget[T]) WithClass(cls ...*style.Class) Widget[T]`,
		`func (_v Widget[T]) WithTestID(id string) Widget[T]`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("generated code missing %q:\n%s", want, code)
		}
	}

	// Multi-root fragment component MUST NOT expose WithClass (compile-time fragment safety).
	if strings.Contains(code, "func (_v MultiRoot) WithClass(") {
		t.Fatalf("multi-root fragment component must not generate WithClass:\n%s", code)
	}
}

func TestPhase2LeaveTransitionsTweenDirectivesAndDiagnostics(t *testing.T) {
	const src = `package uikit

import (
	"time"

	"github.com/gradii/gx/anim"
)

component (u *AnimDemo) AnimDemo(
	in Show: bool = true,
	in Mode: string = "a",
	in Key: int = 1,
	in Items: []string = nil,
	in Pct: float64 = 25,
	in SidebarW: float32 = 240,
) {
	<VBox>
		<ProgressBar value={u.Pct.Get()} @tween:value="200ms spring" />
		<Panel minWidth={u.SidebarW.Get()} @tween:minWidth="180ms cubic out" />
		<Panel minHeight={u.SidebarW.Get()} />
		@if u.Show.Get() {
			@let localFade = anim.Fade(120 * 1_000_000)
			<Panel @transition={localFade}>
				<Label text="In" />
			</Panel>
		} @else {
			<Panel @transition:scale="150ms spring">
				<Label text="Else" />
			</Panel>
		}
		@for (it of u.Items.Get(); track it) {
			<Label text={it} @transition={anim.Fade(time.Duration(len(it)) * 1_000_000)} />
		}
	</VBox>
}
`
	// Verify formatter idempotency on new @tween:<prop> and @transition syntax.
	formatted1, err := Format("anim_demo.gx", []byte(src))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	formatted2, err := Format("anim_demo.gx", formatted1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if string(formatted1) != string(formatted2) {
		t.Fatalf("Format not idempotent:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", formatted1, formatted2)
	}

	res, err := CompileFile("anim_demo.gx", formatted1)
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "anim_demo_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, want := range []string{
		`_host.StartTween(_b.n0, anim.ValueTo(_v0, 200*1_000_000).Trans(anim.TransSpring), nil)`,
		`_host.SetLayout(_b.n1, style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.Vec2{X: _v1}})`,
		`_host.StartTween(_b.n1, anim.MinWidthTo(_v1, 180*1_000_000).Trans(anim.TransCubic).Ease(anim.EaseOut), nil)`,
		`_host.SetLayout(_b.n2, style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.Vec2{Y: _v2}})`,
		`m.BindTransition(_n0, (_let1.Get()))`,
		`m.BindTransition(_n0, anim.Scale(150*1_000_000, 0.95).Trans(anim.TransSpring))`,
		`m.BindTransition(_sb.n0, anim.Fade(time.Duration(len(it))*1_000_000))`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("generated code missing %q:\n%s", want, code)
		}
	}

	// Verify compile-time diagnostics on invalid @tween usage.
	badCases := []struct {
		name string
		gx   string
		want string
	}{
		{
			name: "non_tweenable_prop",
			gx:   "package p\ncomponent (u *C) C(in S: string) { <Label text={u.S.Get()} @tween:text=\"100ms\" /> }\n",
			want: `cannot be tweened via @tween:text`,
		},
		{
			name: "two_way_model_conflict",
			gx:   "package p\ncomponent (u *C) C(model V: float64) { <HSlider model:Value={u.V} @tween:value=\"100ms\" /> }\n",
			want: `cannot combine two-way model:value with @tween:value`,
		},
		{
			name: "missing_reactive_prop",
			gx:   "package p\ncomponent (u *C) C() { <ProgressBar value=50 @tween:value=\"100ms\" /> }\n",
			want: `@tween:value requires a reactive value={...} binding`,
		},
		{
			name: "custom_component_rejected",
			gx:   "package p\ncomponent (u *Sub) Sub(in V: float64) { <ProgressBar value={u.V.Get()} /> }\ncomponent (u *C) C(in V: float64) { <Sub V={u.V.Get()} @tween:V=\"100ms\" /> }\n",
			want: `only valid on native host widgets`,
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileFile("bad.gx", []byte(tc.gx))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}
