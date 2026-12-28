package compiler

import (
	"strings"
	"testing"
)

func TestShowRejectsMalformedHeadersAndDoesNotMatchKeywordPrefixes(t *testing.T) {
	for _, body := range []string{
		"@show { <Label/> }",
		"@show true { <Label/> } @else if { <Label/> }",
		"@show true { <Label/> } @else label",
		"@showcase true { <Label/> }",
		"@showing true { <Label/> }",
	} {
		t.Run(body, func(t *testing.T) {
			if _, err := Parse("bad.gx", "package p\ncomponent P() { "+body+" }"); err == nil {
				t.Fatal("invalid show directive parsed successfully")
			}
		})
	}
}

func TestShowRecoveryKeepsRetainedBranchAndFollowingComponent(t *testing.T) {
	const src = `package p
component (u *First) First(in Open: bool = true) {
    @show u.Open.Get() {
        <Label text="kept"/>
        <Button @
    }
}
component Second() {
    <Label text="intact"/>
}`
	ast, diagnostics := ParseRecover("recover.gx", src)
	if len(diagnostics) == 0 || len(ast.Components) != 2 {
		t.Fatalf("recovery lost components or diagnostics: %+v", diagnostics)
	}
	if len(ast.Components[0].Body) != 1 {
		t.Fatal("recovery dropped the retained branch")
	}
	show, ok := ast.Components[0].Body[0].(*IfNode)
	if !ok || !show.Retain || len(show.Branches) != 1 || len(show.Branches[0].Body) != 1 {
		t.Fatal("recovery did not retain valid show content")
	}
	if !strings.HasPrefix(src[show.Pos.Offset:], "@show") {
		t.Fatal("recovery shifted show source coordinates")
	}
	if ast.Components[1].Name != "Second" || len(ast.Components[1].Body) != 1 {
		t.Fatal("recovery corrupted the following component")
	}
}

func TestShowUnicodeConditionMapsBackToItsOriginalExpression(t *testing.T) {
	const src = `package p
component (u *P) P(in Name: string = "殖民地") {
    @show u.Name.Get() == "殖民地" {
        <Label text="氧气"/>
    }
}`
	result, err := CompileFile("unicode.gx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	expression := "u.Name.Get() == \"殖民地\""
	start := strings.Index(src, expression)
	if start < 0 {
		t.Fatal("missing Unicode fixture expression")
	}
	mapped := false
	for _, mapping := range result.SourceMap.Mappings {
		if mapping.GXStart.Offset == start && mapping.GXEnd.Offset == start+len(expression) {
			mapped = true
			if !strings.Contains(string(result.GoCode[mapping.GoStart.Offset:mapping.GoEnd.Offset]), "u.Name.Get()") {
				t.Fatal("show condition mapped to unrelated generated code")
			}
		}
	}
	if !mapped {
		t.Fatal("Unicode show condition has no precise source mapping")
	}
}

func TestShowOnlyFileOmitsUnusedAnimImport(t *testing.T) {
	const src = `package p
component (u *OnlyShow) OnlyShow(in Open: bool = true, in HideLeaf: bool = false) {
	@show u.Open.Get() {
		<Label text="kept" hidden={u.HideLeaf.Get()} />
		<Label text="static-hidden" hidden=true />
	}
}`
	result, err := CompileFile("only_show.gx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	mustParseValidGo(t, "only_show_gx.go", result.GoCode)
	code := string(result.GoCode)
	if strings.Contains(code, `"github.com/gradii/gx/anim"`) {
		t.Fatalf("@show-only file unexpectedly imported anim:\n%s", code)
	}
	if !strings.Contains(code, "m.MountShow(") || !strings.Contains(code, "m.SetNodeHidden(") || !strings.Contains(code, ".SetNodeHidden(") {
		t.Fatalf("@show-only file missing MountShow or SetNodeHidden lowering:\n%s", code)
	}
}

func TestShowOnlyDynamicHiddenPinsSlotDirectlyWithoutBlockLookup(t *testing.T) {
	const src = `package p
component (u *OnlyHidden) OnlyHidden(in Open: bool = true, in Hide: bool = false) {
	@show u.Open.Get() {
		<Label text="const" hidden={u.Hide.Get()} />
	}
}`
	result, err := CompileFile("only_hidden.gx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	mustParseValidGo(t, "only_hidden_gx.go", result.GoCode)
	code := string(result.GoCode)
	if strings.Contains(code, "_gxBlk") {
		t.Fatalf("dynamic-hidden @show unexpectedly emitted _gxBlk lookup:\n%s", code)
	}
	if !strings.Contains(code, "m.PinNodeSlot(") || !strings.Contains(code, ".SetNodeHidden(_host,") {
		t.Fatalf("expected direct PinNodeSlot + Slot.SetNodeHidden in generated code:\n%s", code)
	}
}

func TestShowRootIsMultiFragmentAndRejectsExternalMods(t *testing.T) {
	const src = `package p
component (u *ShowRoot) ShowRoot(in Open: bool = true) {
	@show u.Open.Get() {
		<Label text="a" />
	}
}
component (u *Caller) Caller(in Open: bool = true) {
	<style>
		.card { padding: 8; }
	</style>
	<ShowRoot Open={u.Open} class="card" />
}`
	ast, err := Parse("showroot.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	sig := InspectComponentSig(ast.Components[0], DefaultCatalog())
	if sig.RootKind != RootMultiFragment {
		t.Fatalf("expected @show root component to have RootMultiFragment, got %v", sig.RootKind)
	}
	if _, err := Generate(ast); err == nil || !strings.Contains(err.Error(), "multi-root fragment") {
		t.Fatalf("expected multi-root fragment error passing class to @show root component, got: %v", err)
	}
}

func TestShowNestedInsideControlFlowAndNamedSlot(t *testing.T) {
	const src = `package p
component (u *Shell) Shell(slot Header, slot Children) {
	<VBox>
		<slot name="Header" />
		<slot />
	</VBox>
}
component (u *Complex) Complex(in A: bool = true, in B: bool = false, in Mode: int = 1, in Items: []int = nil) {
	<Shell>
		<:Header>
			@show u.A.Get() {
				<Label text="hdr" />
			}
		</:Header>
		@if u.A.Get() {
			@switch u.Mode.Get() {
				@case 1:
					@key u.Mode.Get() {
						@for (item of u.Items.Get(); track item) {
							@show u.B.Get() && $even {
								<Label text="row" />
							} @else if $odd {
								<Label text="odd" />
							} @else {
								<Label text="else" />
							}
						}
					}
			}
		}
	</Shell>
}`
	formatted, err := Format("complex.gx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileFile("complex.gx", formatted)
	if err != nil {
		t.Fatal(err)
	}
	mustParseValidGo(t, "complex_gx.go", result.GoCode)
	code := string(result.GoCode)
	if strings.Count(code, "m.MountShow(") != 2 {
		t.Fatalf("expected 2 MountShow calls, got:\n%s", code)
	}

	// Verify cursor classification in @show and @else if headers and source map coverage.
	ast, err := Parse("complex.gx", string(formatted))
	if err != nil {
		t.Fatal(err)
	}
	showExpr := "u.B.Get() && $even"
	showPos := strings.Index(string(formatted), showExpr)
	if ctx := ClassifyCursor(formatted, ast, showPos+len("u.B")); ctx.Zone != ZoneGoExpr || ctx.AttrName != "@show" {
		t.Fatalf("unexpected @show cursor context: %+v", ctx)
	}
	elseIfPos := strings.Index(string(formatted), "@else if $odd") + len("@else if ")
	if ctx := ClassifyCursor(formatted, ast, elseIfPos+2); ctx.Zone != ZoneGoExpr || ctx.AttrName != "@else if" {
		t.Fatalf("unexpected @else if cursor context: %+v", ctx)
	}
}

func TestShowRecoverEmptyConditionKeepsSiblingComponent(t *testing.T) {
	const src = `package p
component (u *Broken) Broken() {
	@show {
		<Label text="bad" />
	}
}
component Intact() {
	<Label text="ok" />
}`
	ast, diags := ParseRecover("empty_cond.gx", src)
	if len(diags) == 0 || len(ast.Components) != 2 || ast.Components[1].Name != "Intact" {
		t.Fatalf("expected recovery with diagnostic and Intact component, got comps=%d diags=%+v", len(ast.Components), diags)
	}
}
