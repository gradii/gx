package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLetFormatIdempotencyAndMultilineParsing(t *testing.T) {
	const rawGX = `package demo

import "fmt"

component (u *SummaryCard) SummaryCard(
	in Name: string = "Pod",
	in Count: int = 3,
) {
	<style>
		.hot { bg: $accent.primary; }
	</style>
	@let title = fmt.Sprintf("%s (%d)", u.Name.Get(), u.Count.Get());
	@let ratio float32 = 0.5
	@let isHot: bool = u.Count.Get() < 10 && u.Count.Get() > 0
	<VBox class:hot={isHot}>
		<Label text={fmt.Sprintf("%s:%.1f", title, ratio)} />
		@if isHot {
			@let inner = title + "!"
			<Label text={inner} />
		}
		@for (n of []int{1, 2}; track $index) {
			@let rowTag = fmt.Sprintf("#%d=%d", $index, n)
			<Label text={rowTag} />
		}
		@switch u.Count.Get() {
			@case 1 {
				@let one = "single"
				<Label text={one} />
			}
			@default {
				@let many = "multiple"
				<Label text={many} />
			}
		}
	</VBox>
}
`
	pass1, err := Format("summary.gx", []byte(rawGX))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	// Trailing semicolon on @let is normalized away canonically.
	if strings.Contains(string(pass1), ");\n") {
		t.Fatalf("expected canonical @let without trailing semicolon, got:\n%s", string(pass1))
	}
	if !strings.Contains(string(pass1), "\t@let title = fmt.Sprintf(\"%s (%d)\", u.Name.Get(), u.Count.Get())\n") {
		t.Fatalf("missing canonical @let line in formatted output:\n%s", string(pass1))
	}
	if !strings.Contains(string(pass1), "\t@let ratio float32 = 0.5\n") || !strings.Contains(string(pass1), "\t@let isHot bool = ") {
		t.Fatalf("expected canonical Go-style explicit type annotation on @let, got:\n%s", string(pass1))
	}
	pass2, err := Format("summary.gx", pass1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if string(pass1) != string(pass2) {
		t.Fatalf("gx fmt is not idempotent on @let:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", string(pass1), string(pass2))
	}
}

func TestLetTier1StackLocalSingleRootAndSourceMap(t *testing.T) {
	const src = `package demo

component (u *MetricsBox) MetricsBox() state {
	<style>
		.card { padding: 8; }
		.hot  { bg: $accent.primary; }
	</style>

	@let stats = u.Calc()
	@let header = stats.Title + "!"
	<VBox class="card" class:hot={stats.Hot}>
		<Label text={header} tooltip={stats.Hint} />
		<Label text={stats.Footer} hidden={stats.HideFooter} />
	</VBox>
}
`
	res, err := CompileFile("metrics.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "metrics_gx.go", res.GoCode)
	code := string(res.GoCode)

	// 1. Top-level @let before single <VBox> MUST preserve single-root ElemBeginRoot!
	if !strings.Contains(code, "m.ElemBeginRoot(&_b.BlockHead, schema.VBox") {
		t.Fatalf("expected single-root ElemBeginRoot preserved with top-level @let, got:\n%s", code)
	}
	// 2. Pure Tier-1 stack locals inside WatchBlock: 0 NewComputed and 0 NewLiveProp!
	if strings.Contains(code, "NewComputed") || strings.Contains(code, "NewLiveProp") {
		t.Fatalf("expected pure stack-local WatchBlock @let (0 NewComputed/NewLiveProp), got:\n%s", code)
	}
	if !strings.Contains(code, "stats := u.Calc()") || !strings.Contains(code, "header := stats.Title + \"!\"") {
		t.Fatalf("expected stack-local @let assignments in WatchBlock, got:\n%s", code)
	}

	// 3. Bidirectional SourceMap maps line 9 (`@let stats = u.Calc()`) <-> generated Go line.
	goLine, ok := res.SourceMap.MapGXLineToGo(9)
	if !ok || goLine <= 0 {
		t.Fatalf("expected SourceMap mapping for @let line 9, got goLine=%d ok=%v", goLine, ok)
	}
	backGXLine, ok := res.SourceMap.MapGoLineToGX(goLine)
	if !ok || backGXLine != 9 {
		t.Fatalf("expected reverse SourceMap to return .gx line 9, got %d (ok=%v)", backGXLine, ok)
	}
}

func TestLetTier2CrossClosureComputedSelectorSafetyAndShadowing(t *testing.T) {
	dir := t.TempDir()
	companionGo := `package demo

type Stats struct {
	ID      int
	Title   string
	HasMore bool
	Rows    []string
}

type Holder struct {
	stats string
}

type orderCardState struct{}

func (u *OrderCard) Init(_ any) {}

func (u *OrderCard) Calc() Stats {
	return Stats{}
}

func (u *OrderCard) Export(_ int, _ string) {}
`
	gxSrc := `package demo

component (b *Badge) Badge(in Text: string) {
	<Label text={b.Text.Get()} />
}

component (u *OrderCard) OrderCard(in Other: Holder) state {
	@let stats = u.Calc()
	<VBox>
		<Label text={stats.Title} />
		<Label text={u.Other.Get().stats} />
		<Badge Text={stats.Title} />
		<Button text="Export" @Click={u.Export(stats.ID, Holder{stats: "lit"}.stats)} />
		@if stats.HasMore {
			@let stats = "shadowed-inner"
			<Label text={stats} />
		}
		@for (row of stats.Rows; track row) {
			<Label text={row} />
		}
	</VBox>
}
`
	if err := os.WriteFile(filepath.Join(dir, "order_card.go"), []byte(companionGo), 0o644); err != nil {
		t.Fatal(err)
	}
	gxPath := filepath.Join(dir, "order_card.gx")
	if err := os.WriteFile(gxPath, []byte(gxSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := CompileAndWrite(gxPath)
	if err != nil {
		t.Fatalf("CompileAndWrite failed: %v", err)
	}
	mustParseValidGo(t, "order_card_gx.go", res.GoCode)
	code := string(res.GoCode)

	// 1. Companion .go method return type `Stats` inferred -> lazy NewComputed[Stats] (0 NewLiveProp)!
	if !strings.Contains(code, "m.Runtime().NewComputed(func() Stats {") {
		t.Fatalf("expected Tier-2 lazy NewComputed(func() Stats) for cross-closure @let, got:\n%s", code)
	}
	if strings.Contains(code, "NewLiveProp") {
		t.Fatalf("expected 0 NewLiveProp fallback when companion method return type is known:\n%s", code)
	}
	// 2. Selector `.stats` and struct literal key `Holder{stats: "lit"}` MUST NOT be corrupted!
	if !strings.Contains(code, "u.Other.Get().stats") || !strings.Contains(code, `Holder{stats: "lit"}.stats`) {
		t.Fatalf("selector or struct literal key 'stats' was falsely rewritten:\n%s", code)
	}
	// 3. Inner `@let stats = "shadowed-inner"` inside @if branch shadows outer _let1.Get()!
	if !strings.Contains(code, `stats := "shadowed-inner"`) {
		t.Fatalf("expected inner @let stats to shadow outer @let as local stack binding:\n%s", code)
	}
}

func TestLetValidationDiagnostics(t *testing.T) {
	cases := []struct {
		name    string
		gx      string
		wantErr string
	}{
		{
			name: "underscore_name",
			gx: `package p
component (u *C) C() {
	@let _ = 1
	<Label text="a" />
}`,
			wantErr: `invalid @let variable name "_"`,
		},
		{
			name: "keyword_name",
			gx: `package p
component (u *C) C() {
	@let func = 1
	<Label text="a" />
}`,
			wantErr: `invalid @let variable name "func"`,
		},
		{
			name: "colon_equals_hint",
			gx: `package p
component (u *C) C() {
	@let x := 1
	<Label text="a" />
}`,
			wantErr: `use '@let x = expr', not ':='`,
		},
		{
			name: "receiver_collision",
			gx: `package p
component (u *C) C() {
	@let u = 1
	<Label text="a" />
}`,
			wantErr: `@let variable "u" conflicts with component receiver`,
		},
		{
			name: "for_loop_var_collision",
			gx: `package p
component (u *C) C(in Items: []string) {
	@for (item of u.Items.Get(); track item) {
		@let item = "dup"
		<Label text={item} />
	}
}`,
			wantErr: `@let variable "item" conflicts with enclosing loop or slot variable`,
		},
		{
			name: "duplicate_in_same_block",
			gx: `package p
component (u *C) C() {
	<VBox>
		@let x = "a"
		@let x = "b"
		<Label text={x} />
	</VBox>
}`,
			wantErr: `duplicate @let declaration "x" in the same block`,
		},
		{
			name: "out_of_scope_after_element_block_exit",
			gx: `package p
component (u *C) C() {
	<VBox>
		<HBox>
			@let badge = "left"
			<Label text={badge} />
		</HBox>
		<Label text={badge} />
	</VBox>
}`,
			wantErr: `@let variable "badge" is out of scope outside its declaring block`,
		},
		{
			name: "out_of_scope_after_if_block_exit",
			gx: `package p
component (u *C) C(in Show: bool) {
	<VBox>
		@if u.Show.Get() {
			@let innerOnly = "secret"
			<Label text={innerOnly} />
		}
		<Label text={innerOnly} />
	</VBox>
}`,
			wantErr: `@let variable "innerOnly" is out of scope outside its declaring block`,
		},
		{
			name: "temporal_dead_zone_even_with_outer_let",
			gx: `package p
component (u *C) C() {
	@let x = "outer"
	<VBox>
		<Label text={x} />
		@let x = "inner"
	</VBox>
}`,
			wantErr: `cannot reference @let variable "x" before its declaration`,
		},
		{
			name: "invalid_type_annotation",
			gx: `package p
component (u *C) C() {
	@let bad int string = 1
	<Label text="a" />
}`,
			wantErr: `invalid type annotation`,
		},
		{
			name: "use_before_declaration",
			gx: `package p
component (u *C) C() {
	<Label text={later} />
	@let later = "hi"
}`,
			wantErr: `cannot reference @let variable "later" before its declaration`,
		},
		{
			name: "self_reference_in_initializer",
			gx: `package p
component (u *C) C() {
	@let x = x + 1
	<Label text="a" />
}`,
			wantErr: `cannot reference @let variable "x" before its declaration`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileFile("bad.gx", []byte(tc.gx))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestLetUntypedConstantBinaryShiftAndExplicitTypeCodegen(t *testing.T) {
	const src = `package demo

import (
	"fmt"
	"time"
)

component (u *TimingBox) TimingBox(
	in Width: float32 = 100,
	in Timeout: time.Duration = 0,
	in Shift: uint = 2,
	in Show: bool = true,
) {
	@let half = 0.5 * u.Width.Get()
	@let doubled = 2 * u.Timeout.Get()
	@let unknownDur = 2 * time.Second
	@let explicitDur time.Duration = 3 * time.Second
	@let mask = uint64(1) << u.Shift.Get()
	<VBox>
		@if u.Show.Get() {
			<Label text={fmt.Sprintf("%.1f/%v/%v/%v/%d", half, doubled, unknownDur, explicitDur, mask)} />
		}
	</VBox>
}
`
	res, err := CompileFile("timing.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "timing_gx.go", res.GoCode)
	code := string(res.GoCode)

	if !strings.Contains(code, "NewComputed(func() float32 {") {
		t.Fatalf("expected 0.5 * float32 to infer float32 (not float64), got:\n%s", code)
	}
	if strings.Count(code, "NewComputed(func() time.Duration {") != 2 {
		t.Fatalf("expected both `2 * u.Timeout.Get()` and explicit `@let explicitDur time.Duration` to lower to NewComputed[time.Duration], got:\n%s", code)
	}
	if !strings.Contains(code, "runtime.NewLiveProp(m, 2*time.Second)") {
		t.Fatalf("expected `2 * time.Second` (unknown external symbol) to fall back safely to NewLiveProp instead of guessing int, got:\n%s", code)
	}
	if !strings.Contains(code, "NewComputed(func() uint64 {") {
		t.Fatalf("expected `uint64(1) << u.Shift.Get()` to infer left operand type uint64, got:\n%s", code)
	}
}

func TestLetElementBlockLexicalScopeShadowingAndResetCodegen(t *testing.T) {
	const src = `package demo

import "strconv"

component (u *ScopedRow) ScopedRow(in Show: bool) {
	@let label = "outer"
	<VBox>
		<HBox>
			@let label = label + "-left"
			@let aux = 42
			<Label text={label + ":" + strconv.Itoa(aux)} />
		</HBox>
		<HBox>
			@let label = "right"
			@let aux = "str-aux"
			<Label text={label + ":" + aux} />
			@if u.Show.Get() {
				<Label text={label + "/" + aux} />
			}
		</HBox>
		<Label text={label} />
	</VBox>
}
`
	res, err := CompileFile("scoped.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "scoped_gx.go", res.GoCode)
}

func TestClassComboTableHoistingAndGt4FallbackCodegen(t *testing.T) {
	const src = `package demo

component (u *ComboProbe) ComboProbe(in Mask: int) {
	<style>
		.base { padding: 4; }
		.c1 { padding: 1; }
		.c2 { padding: 2; }
		.c3 { padding: 3; }
		.c4 { padding: 4; }
		.c5 { padding: 5; }
	</style>
	<VBox class="base" class:c1={u.Mask.Get() == 1}>
		<Label text="fast" class:c1={u.Mask.Get() == 1} class:c2={u.Mask.Get() == 2} />
		<Label
			text="fallback5"
			class:c1={u.Mask.Get() == 1}
			class:c2={u.Mask.Get() == 2}
			class:c3={u.Mask.Get() == 3}
			class:c4={u.Mask.Get() == 4}
			class:c5={u.Mask.Get() == 5}
		/>
	</VBox>
}
`
	res, err := CompileFile("combo.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "combo_gx.go", res.GoCode)
	code := string(res.GoCode)

	if !strings.Contains(code, "_gxClassCombos_ComboProbe_0") ||
		!strings.Contains(code, "runtime.SyncRootClassCombo(") ||
		!strings.Contains(code, "runtime.SyncClassCombo(") {
		t.Fatalf("expected hoisted immutable _gxClassCombos and SyncRootClassCombo/SyncClassCombo for K<=4, got:\n%s", code)
	}
	if !strings.Contains(code, "runtime.SyncClasses(") {
		t.Fatalf("expected K=5 widget to fall back to independent-slice runtime.SyncClasses, got:\n%s", code)
	}
}
