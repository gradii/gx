package compiler

import (
	"reflect"
	"strings"
	"testing"
)

func TestTemplateParserRejectsNestedStyleBlockAndRecovers(t *testing.T) {
	const nestedInElem = `package ui

component (u *Bad) Bad() {
	<VBox>
		<style>
			.card { padding: 8; }
		</style>
		<Label text="hello" />
	</VBox>
}
`
	if _, err := Parse("nested.gx", nestedInElem); err == nil || !strings.Contains(err.Error(), "top level of a component body") {
		t.Fatalf("expected nested <style> error, got: %v", err)
	}

	ast, diags := ParseRecover("nested.gx", nestedInElem)
	if len(diags) == 0 || !strings.Contains(diags[0].Message, "top level of a component body") {
		t.Fatalf("expected ParseRecover diagnostic for nested <style>, got: %+v", diags)
	}
	if len(ast.Components) != 1 || len(ast.Components[0].Body) != 1 {
		t.Fatalf("expected <VBox> and <Label> recovered despite nested <style>, got: %+v", ast.Components)
	}
	vbox := ast.Components[0].Body[0].(*ElementNode)
	if len(vbox.Children) != 1 || vbox.Children[0].(*ElementNode).Tag != "Label" {
		t.Fatalf("expected <Label> preserved inside <VBox>, got: %+v", vbox.Children)
	}
}

func TestTemplateASTSpansAreExact(t *testing.T) {
	const src = `package hud

import alias "fmt"

component (u *Meter[T any]) Meter[T any](
	in Title: string = "Core",
	model Level: float64 = 50,
	out Fired(v float64),
	slot Header(h: HdrCtx),
) state {
	@let warn bool = u.Level.Get() > 80
	<tkit.TCard class="box" class:danger={warn} @tween:value="120ms" @Click={u.Fired.Emit(nil)}>
		<:Header let:ctx>
			<Label text={alias.Sprintf("%v", ctx)} />
		</:Header>
		@for (item of u.Items(); track item.ID) {
			<Label text={item.Name} />
		}
	</tkit.TCard>
}
`
	ast, err := Parse("meter.gx", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if ast.PackageSpan.Text(src) != "hud" {
		t.Fatalf("PackageSpan=%q", ast.PackageSpan.Text(src))
	}
	if ast.Imports[0].AliasSpan.Text(src) != "alias" || ast.Imports[0].PathSpan.Text(src) != `"fmt"` {
		t.Fatalf("Import spans=%+v", ast.Imports[0])
	}
	c := ast.Components[0]
	if c.NameSpan.Text(src) != "Meter" || c.StateSpan.Text(src) != "state" {
		t.Fatalf("Comp spans: name=%q state=%q", c.NameSpan.Text(src), c.StateSpan.Text(src))
	}
	if c.Params[0].NameSpan.Text(src) != "Title" || c.Params[0].TypeSpan.Text(src) != "string" || c.Params[0].DefaultSpan.Text(src) != `"Core"` {
		t.Fatalf("Param[0] spans=%+v", c.Params[0])
	}
	letN := c.Body[0].(*LetNode)
	if letN.NameSpan.Text(src) != "warn" || letN.TypeSpan.Text(src) != "bool" || letN.ExprSpan.Text(src) != "u.Level.Get() > 80" {
		t.Fatalf("Let spans=%+v", letN)
	}
	el := c.Body[1].(*ElementNode)
	if el.TagSpan.Text(src) != "tkit.TCard" || el.CloseTagSpan.Text(src) != "tkit.TCard" {
		t.Fatalf("Element tag/close spans: open=%q close=%q", el.TagSpan.Text(src), el.CloseTagSpan.Text(src))
	}
	// Attr 1: `class:danger={warn}`
	aCond := el.Attrs[1]
	if aCond.PrefixSpan.Text(src) != "class:" || aCond.KeySpan.Text(src) != "danger" || aCond.InnerValueSpan.Text(src) != "warn" {
		t.Fatalf("class:danger spans: pfx=%q key=%q val=%q", aCond.PrefixSpan.Text(src), aCond.KeySpan.Text(src), aCond.InnerValueSpan.Text(src))
	}
	// Named slot `<:Header let:ctx>`
	ns := el.NamedSlots[0]
	if ns.NameSpan.Text(src) != "Header" || ns.LetVarSpan.Text(src) != "ctx" {
		t.Fatalf("NamedSlot spans: name=%q letVar=%q", ns.NameSpan.Text(src), ns.LetVarSpan.Text(src))
	}
	// `@for (item of u.Items(); track item.ID)`
	fn := el.Children[0].(*ForNode)
	if fn.ItemSpan.Text(src) != "item" || fn.ItemsExprSpan.Text(src) != "u.Items()" || fn.TrackExprSpan.Text(src) != "item.ID" {
		t.Fatalf("ForNode spans: item=%q items=%q track=%q", fn.ItemSpan.Text(src), fn.ItemsExprSpan.Text(src), fn.TrackExprSpan.Text(src))
	}
}

func TestReviewEdgeCasesCol1ComponentAndUnclosedOuterCloseTagSpan(t *testing.T) {
	// 1. Indented `component` identifier inside a multiline Go expression must never split the component.
	const multilineExpr = `package ui

component (u *Card) Card(in component: string = "ok") {
	<Label
		text={
			component
		}
	/>
}
`
	ast, err := Parse("col1.gx", multilineExpr)
	if err != nil {
		t.Fatalf("expected valid parse with indented 'component' identifier, got: %v", err)
	}
	if len(ast.Components) != 1 || ast.Components[0].Name != "Card" {
		t.Fatalf("unexpected components: %+v", ast.Components)
	}

	// 2. Unclosed outer <VBox> containing a closed inner <VBox>...</VBox> must leave outer CloseTagSpan empty.
	const unclosedOuter = `package ui

component (u *Box) Box() {
	<VBox>
		<VBox>
			<Label text="a" />
		</VBox>
}
`
	recAST, diags := ParseRecover("box.gx", unclosedOuter)
	if len(diags) == 0 || len(recAST.Components) != 1 || len(recAST.Components[0].Body) != 1 {
		t.Fatalf("expected recovered outer <VBox> with diagnostic, got diags=%+v body=%+v", diags, recAST.Components)
	}
	outer := recAST.Components[0].Body[0].(*ElementNode)
	inner := outer.Children[0].(*ElementNode)
	if !outer.CloseTagSpan.IsEmpty() {
		t.Fatalf("unclosed outer <VBox> must have empty CloseTagSpan, got %+v", outer.CloseTagSpan)
	}
	if inner.CloseTagSpan.Text(unclosedOuter) != "VBox" {
		t.Fatalf("closed inner <VBox> missing CloseTagSpan, got %+v", inner.CloseTagSpan)
	}
}

func TestIncompleteDirectivesNeverEmitTypedNilNodes(t *testing.T) {
	directives := []string{
		"@if ok",
		"@show ok",
		"@for (it",
		"@for (it of items; tr",
		"@switch mode",
		"@key ver",
		"@let",
		"@let x =",
	}
	for _, dir := range directives {
		src := "package p\ncomponent (u *C) C() {\n\t<VBox>\n\t\t" + dir + "\n\t\t<Label text=\"after\" />\n\t</VBox>\n}\n"
		ast, diags := ParseRecover("inc.gx", src)
		if len(diags) == 0 {
			t.Fatalf("%q: expected diagnostic", dir)
		}
		vbox := ast.Components[0].Body[0].(*ElementNode)
		for idx, ch := range vbox.Children {
			if ch == nil || reflect.ValueOf(ch).IsNil() {
				t.Fatalf("%q: child[%d] is nil or typed-nil interface (%T)", dir, idx, ch)
			}
		}
	}
}

func TestFormatParamsWithTrailingCommentsDoesNotDuplicateParens(t *testing.T) {
	const src = `package demo

component (u *RowView) RowView(
	in Count: int = 1 /* initial count */,
	out Click(id int) /* ID */,
	out Bare() // action
	,
	slot Row(x: string) /* data */,
	slot /* default children */,
) {
	<Label text="ok" />
}
`
	p1, err := Format("params.gx", []byte(src))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	p2, err := Format("params.gx", p1)
	if err != nil {
		t.Fatalf("Format pass 2 failed on:\n%s\nerr: %v", string(p1), err)
	}
	if string(p1) != string(p2) {
		t.Fatalf("Format not idempotent:\n--- p1 ---\n%s\n--- p2 ---\n%s", string(p1), string(p2))
	}
	s := string(p1)
	if !strings.Contains(s, "\tout Click(id int),\n") || !strings.Contains(s, "\tslot Row(x: string),\n") || !strings.Contains(s, "\tslot Children,\n") {
		t.Fatalf("corrupted formatted parameter declarations:\n%s", s)
	}
}

func TestUnclosedStyleDoesNotSwallowFollowingComponentsOrStealCursor(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "no_closing_brace_and_next_comp_has_own_style",
			src: `package demo

component (a *CompA) CompA() {
	<style>
		.card { padding: 4; }

// CompB doc comment.
component (b *CompB) CompB() {
	<style>
		.pill { radius: 6; }
	</style>
	<VBox>
		<Label text={b.title()} />
	</VBox>
}
`,
		},
		{
			name: "with_closing_brace_on_comp_a",
			src: `package demo

component (a *CompA) CompA() {
	<style>
		.card { padding: 4; }
}

// CompB doc comment.
component (b *CompB) CompB() {
	<VBox>
		<Label text={b.title()} />
	</VBox>
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ast, diags := ParseRecover("demo.gx", tc.src)
			if len(diags) == 0 {
				t.Fatalf("expected unclosed <style> diagnostic")
			}
			if len(ast.Components) != 2 || ast.Components[0].Name != "CompA" || ast.Components[1].Name != "CompB" {
				t.Fatalf("expected both CompA and CompB recovered, got: %+v", ast.Components)
			}
			compB := ast.Components[1]
			if len(compB.Body) != 1 || len(compB.Comments) != 1 {
				t.Fatalf("CompB body or doc comment lost: %+v", compB)
			}

			// Cursor inside CompA's unclosed <style> -> CompA, ZoneStylePropKey/ZoneStyleSelector
			styleOff := strings.Index(tc.src, "padding: 4;") + len("padding: 4;")
			ccA := ClassifyCursor([]byte(tc.src), ast, styleOff)
			if ccA.Component == nil || ccA.Component.Name != "CompA" || ccA.EnclosingTag != "style" {
				t.Fatalf("cursor inside CompA <style> misclassified: %+v", ccA)
			}

			// Cursor inside CompB's <Label text={b.title()}> -> CompB, ZoneGoExpr
			exprOff := strings.Index(tc.src, "b.title()") + 2
			ccB := ClassifyCursor([]byte(tc.src), ast, exprOff)
			if ccB.Component == nil || ccB.Component.Name != "CompB" || ccB.Zone != ZoneGoExpr || ccB.Prefix != "b." {
				t.Fatalf("cursor inside CompB misattributed: comp=%v zone=%d prefix=%q", ccB.Component, ccB.Zone, ccB.Prefix)
			}
		})
	}
}

func TestComponentAsPackageNameAndImportAliasCompilesCleanly(t *testing.T) {
	const singleImportSrc = `package component

import component "fmt"

component (u *Badge) Badge(in Count: int = 1) {
	<Label text={component.Sprintf("%d", u.Count.Get())} />
}
`
	res, err := CompileFile("badge.gx", []byte(singleImportSrc))
	if err != nil {
		t.Fatalf("CompileFile failed with `package component` and `import component`: %v", err)
	}
	mustParseValidGo(t, "badge_gx.go", res.GoCode)

	const groupedImportSrc = `package component

import (
	component "fmt"
	"strings"
)

component (u *Tag) Tag(in Name: string = "a") {
	<Label text={component.Sprint(strings.TrimSpace(u.Name.Get()))} />
}
`
	res2, err := CompileFile("tag.gx", []byte(groupedImportSrc))
	if err != nil {
		t.Fatalf("CompileFile failed with grouped `import ( component \"fmt\" )`: %v", err)
	}
	mustParseValidGo(t, "tag_gx.go", res2.GoCode)
}

func TestForLoopCommentsAndStateIdentifierContexts(t *testing.T) {
	const src = `package state

import state "strings"

component (u *state) state(
	/* leading */ in Label: string = " ok " /* trailing */,
	in Items: []string = nil,
) {
	<VBox>
		@for (/* row */ item /* mid */ of u.Items.Get() /* slice */; /* key */ track item /* end */) {
			<Label text={state.TrimSpace(u.Label.Get() + item)} />
		}
	</VBox>
}
`
	formatted, err := Format("state.gx", []byte(src))
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}
	res, err := CompileFile("state.gx", formatted)
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "state_gx.go", res.GoCode)
}

func TestMultiRegionSimultaneousFaultRecoveryInSinglePass(t *testing.T) {
	const src = `package demo

import (
	"fmt"
	"unterminated_import

// BrokenCard has 4 independent syntax errors across params, style, directive, and tag.
component (u *BrokenCard) BrokenCard(
	in GoodTitle: string = "Card",
	in MissingType,
	slot Footer,
) state {
	<style>
		.valid { padding: 6; }
		.broken { radius: ; }
		.kept { gap: 4; }
	</style>
	<VBox class="valid">
		<Label text={fmt.Sprint(u.GoodTitle.Get())} />
		@if u.GoodTitle.Get() == (
		<Button @
		<Label text="still-kept" />
	</VBox>
}

// HealthyCard must survive 100% intact after BrokenCard.
component (h *HealthyCard) HealthyCard(in Count: int = 0) {
	<style>
		.pill { padding: 2; }
	</style>
	<Panel class="pill">
		<Label text="healthy" />
	</Panel>
}
`
	ast, diags := ParseRecover("multi.gx", src)
	if len(diags) < 4 {
		t.Fatalf("expected >= 4 independent diagnostics, got %d: %+v", len(diags), diags)
	}
	if ast.Package != "demo" || len(ast.Imports) != 1 || ast.Imports[0].Path != "fmt" {
		t.Fatalf("expected intact import 'fmt' preserved, got: %+v", ast.Imports)
	}
	if len(ast.Components) != 2 {
		t.Fatalf("expected 2 components recovered, got %d", len(ast.Components))
	}

	broken := ast.Components[0]
	if broken.Name != "BrokenCard" || !broken.HasState || len(broken.Params) != 2 {
		t.Fatalf("expected GoodTitle + Footer params preserved on BrokenCard, got: %+v", broken.Params)
	}
	if len(broken.Styles) != 3 || broken.Styles[0].ClassName != "valid" || broken.Styles[1].ClassName != "broken" || broken.Styles[2].ClassName != "kept" {
		t.Fatalf("expected .valid, .broken (closed rule), and .kept style rules preserved, got: %+v", broken.Styles)
	}
	vbox := broken.Body[0].(*ElementNode)
	if len(vbox.Children) != 2 {
		t.Fatalf("expected both intact <Label> children preserved inside <VBox>, got: %+v", vbox.Children)
	}

	healthy := ast.Components[1]
	if healthy.Name != "HealthyCard" || len(healthy.Comments) != 1 || len(healthy.Styles) != 1 || len(healthy.Body) != 1 {
		t.Fatalf("HealthyCard corrupted by preceding errors: %+v", healthy)
	}
}

func TestTemplateTokenizerParserAndCursorPrefixTruncationSweep(t *testing.T) {
	const full = `package gallery

import (
	"fmt"
	alias "strings"
)

// Meter renders a reactive card.
component (u *Meter[T any]) Meter[T any](
	in Title: string = "Core",
	model Level: float64 = 50.0,
	out Trigger(v float64),
	slot Header(h: int),
	slot,
) state {
	<style>
		// style comment
		.card { nine-slice: "res://ui/card_{0}.png" 8; bg: $surface.card; color: #123456; &:hover { bg: $surface.hover; } }
	</style>
	@let warn bool = u.Level.Get() >= 80
	<VBox class="card" gap=6>
		<:Header let:ctx>
			<Label text={fmt.Sprintf("%s:%d", alias.TrimSpace(u.Title.Get()), ctx)} />
		</:Header>
		@if warn {
			<Button label="Vent" @transition:fade=120ms @Click={u.Trigger.Emit(nil)} />
		} @else if u.Level.Get() > 0 {
			@show warn {
				<ProgressBar value={u.Level.Get()} @tween:value="180ms cubic" />
			}
		} @else {
			@for (n of []int{1, 2}; track $index) {
				<Label text={fmt.Sprint(n)} />
			} @empty {
				<Label text="empty" />
			}
		}
		@switch int(u.Level.Get()) {
			@case 0:
				<slot />
			@default {
				@key u.Title.Get() {
					<Label text="ok" />
				}
			}
		}
	</VBox>
}
`
	var assertNoTypedNil func(nodes []Node, prefixLen int)
	assertNoTypedNil = func(nodes []Node, prefixLen int) {
		for idx, n := range nodes {
			if n == nil || reflect.ValueOf(n).IsNil() {
				t.Fatalf("prefixLen=%d: nodes[%d] is nil or typed-nil (%T)", prefixLen, idx, n)
			}
			switch v := n.(type) {
			case *ElementNode:
				assertNoTypedNil(v.Children, prefixLen)
				for _, ns := range v.NamedSlots {
					assertNoTypedNil(ns.Content, prefixLen)
				}
			case *IfNode:
				for _, br := range v.Branches {
					assertNoTypedNil(br.Body, prefixLen)
				}
				assertNoTypedNil(v.ElseBody, prefixLen)
			case *SwitchNode:
				for _, cs := range v.Cases {
					assertNoTypedNil(cs.Body, prefixLen)
				}
				assertNoTypedNil(v.DefaultBody, prefixLen)
			case *ForNode:
				assertNoTypedNil(v.Body, prefixLen)
				assertNoTypedNil(v.EmptyBody, prefixLen)
			case *KeyNode:
				assertNoTypedNil(v.Body, prefixLen)
			}
		}
	}

	raw := []byte(full)
	for k := 0; k <= len(raw); k++ {
		sub := raw[:k]
		toks := TokenizeTemplate(sub)
		if len(toks) == 0 || toks[len(toks)-1].Kind != TokEOF {
			t.Fatalf("k=%d: missing trailing TokEOF", k)
		}
		prev := 0
		for idx, tk := range toks {
			if tk.Span.Start < 0 || tk.Span.End < tk.Span.Start || tk.Span.End > k || tk.Span.Start < prev {
				t.Fatalf("k=%d tok[%d]=%+v violates monotonic bounds [prev=%d, k=%d]", k, idx, tk, prev, k)
			}
			prev = tk.Span.End
		}

		ast, diags := ParseRecover("sweep.gx", string(sub))
		if ast == nil {
			t.Fatalf("k=%d: ParseRecover returned nil AST", k)
		}
		for _, d := range diags {
			if d.Pos.Line < 1 || d.Pos.Offset < 0 || d.EndPos.Offset < d.Pos.Offset || d.EndPos.Offset > k {
				t.Fatalf("k=%d: invalid diagnostic %+v", k, d)
			}
		}
		for ci := range ast.Components {
			assertNoTypedNil(ast.Components[ci].Body, k)
		}

		_ = ClassifyCursor(sub, ast, k)
		_ = ClassifyCursor(sub, ast, k/2)
	}
}

func TestCodegenEventAndTypeASTClassification(t *testing.T) {
	// 1. Peer component @Action events:
	//    - `u.fire() /* comment */` is a CallExpr -> wrapped in `func() { ... }`
	//    - `(u.fn)` and `u.handlers["a=b"]` are function-valued expressions -> NOT wrapped
	//    - `/* c */ func() { u.fire() }` is a FuncLit -> NOT double-wrapped
	// 2. `myschema.Payload` in a scoped slot / param must NOT trigger unused `"github.com/gradii/gx/schema"` import.
	const src = `package ui

import "example.com/myschema"

component Btn(out Press, slot Children) {
	<slot />
}

component (u *Host) Host(
	in Item: myschema.Payload,
	slot Row(p: myschema.Payload),
) {
	<Btn @Press={u.fire() /* trailing comment */}>
		<slot name="Row" context={u.Item.Get()} />
		<Btn @Press={(u.fn)} />
		<Btn @Press={u.handlers["a=b"]} />
		<Btn @Press={/* leading */ func() { u.fire() }} />
	</Btn>
}
`
	res, err := CompileFile("host.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	goCode := string(res.GoCode)
	if strings.Contains(goCode, `"github.com/gradii/gx/schema"`) {
		t.Fatalf("unexpected schema import from myschema.Payload:\n%s", goCode)
	}
	if !strings.Contains(goCode, "Press: func() {\n//line host.gx:") {
		t.Fatalf("expected call with trailing comment to be wrapped in func(), got:\n%s", goCode)
	}
	if !strings.Contains(goCode, "Press: (u.fn)") {
		t.Fatalf("expected parenthesized func value `(u.fn)` not to be wrapped, got:\n%s", goCode)
	}
	if !strings.Contains(goCode, `Press: u.handlers["a=b"]`) {
		t.Fatalf("expected map-indexed func value containing '=' in string not to be wrapped, got:\n%s", goCode)
	}
}
