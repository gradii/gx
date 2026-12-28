package lsp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLSPTokenizerIsolationNoFalseTokensInCommentsOrQuotedStylePaths(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())

	const src = `package ui

// @if comment_if { $index }
component (u *SkinBox) SkinBox(in Items: []string = nil) {
	<style>
		// #FF0000 in style comment must not emit a color swatch
		.frame {
			nine-slice: "res://ui/frame_{0}.png" 8;
			bg: $surface.card;
		}
	</style>
	<!-- @for ($index) in HTML comment -->
	<VBox class="frame">
		<Label text="@if literal $index" />
		<Label text={"literal $event @show"} />
		@for (it of u.Items.Get(); track $index) {
			<Label text={it} />
		}
	</VBox>
}
`
	uri := tc.open(filepath.Join(dir, "skin.gx"), src)
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool { return true })
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics for res:// path and braces in <style>, got: %+v", diags)
	}

	// Only $surface.card inside .frame must appear in documentColor (NOT #FF0000 in comment).
	var colors []ColorInformation
	tc.call("textDocument/documentColor", struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}{TextDocument: TextDocumentIdentifier{URI: uri}}, &colors)
	if len(colors) != 1 {
		t.Fatalf("expected exactly 1 documentColor ($surface.card, comment #FF0000 excluded), got %d: %+v", len(colors), colors)
	}

	// Decode semantic tokens and verify zero tokens fall on comment lines or inside string literals.
	var sem SemanticTokens
	tc.call("textDocument/semanticTokens/full", struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}{TextDocument: TextDocumentIdentifier{URI: uri}}, &sem)

	lines := strings.Split(src, "\n")
	commentLine0 := -1
	htmlCommentLine0 := -1
	goStrLitLine0 := -1
	realForLine0 := -1
	for idx, ln := range lines {
		switch {
		case strings.Contains(ln, "comment_if"):
			commentLine0 = idx
		case strings.Contains(ln, "HTML comment"):
			htmlCommentLine0 = idx
		case strings.Contains(ln, `{"literal $event @show"}`):
			goStrLitLine0 = idx
		case strings.Contains(ln, "track $index"):
			realForLine0 = idx
		}
	}

	curLine, curChar := 0, 0
	sawRealFor := false
	sawRealIndex := false
	for i := 0; i+4 < len(sem.Data); i += 5 {
		dl, dc, length, typ := int(sem.Data[i]), int(sem.Data[i+1]), int(sem.Data[i+2]), int(sem.Data[i+3])
		if dl > 0 {
			curLine += dl
			curChar = dc
		} else {
			curChar += dc
		}
		if curLine == commentLine0 || curLine == htmlCommentLine0 {
			t.Fatalf("unexpected semantic token on comment line %d col %d len %d typ %d", curLine, curChar, length, typ)
		}
		if curLine == goStrLitLine0 && typ == stVariable {
			t.Fatalf("false $event variable semantic token inside Go string literal on line %d col %d", curLine, curChar)
		}
		if curLine == realForLine0 && typ == stKeyword && length == 4 {
			sawRealFor = true
		}
		if curLine == realForLine0 && typ == stVariable && length == 6 {
			sawRealIndex = true
		}
	}
	if !sawRealFor || !sawRealIndex {
		t.Fatalf("expected real @for keyword and $index variable tokens on line %d (for=%v index=%v)", realForLine0, sawRealFor, sawRealIndex)
	}
}

func TestLSPIncompleteControlFlowNeverPanics(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())

	base := "package ui\n\ncomponent (u *Demo) Demo(in Ok: bool = true) {\n\t<VBox>\n\t\t<Label text=\"a\" />\n\t</VBox>\n}\n"
	uri := tc.open(filepath.Join(dir, "demo.gx"), base)

	edits := []string{
		"@if ok",
		"@show ok",
		"@for (it",
		"@switch mode",
		"@key ver",
		"@let half",
	}
	for ver, snippet := range edits {
		broken := strings.Replace(base, `<Label text="a" />`, snippet+"\n\t\t<Label text=\"a\" />", 1)
		tc.change(uri, ver+2, broken)
		diags := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) > 0 })
		if len(diags) == 0 {
			t.Fatalf("%q: expected syntax diagnostic", snippet)
		}
		var sem SemanticTokens
		tc.call("textDocument/semanticTokens/full", struct {
			TextDocument TextDocumentIdentifier `json:"textDocument"`
		}{TextDocument: TextDocumentIdentifier{URI: uri}}, &sem)
		var h *Hover
		tc.call("textDocument/hover", TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     posOf(t, broken, snippet, false),
		}, &h)
	}
}

func TestLSPImportEditAndSpanLookupIgnoreCommentsAndGoSelectors(t *testing.T) {
	// 1. importEditForGX must ignore `import (` / `package ` inside comments and `)` inside import comments/strings.
	withHeaderComment := "// package fake\n// import (\npackage ui\n\ncomponent Foo() {\n\t<VBox />\n}\n"
	d1 := &document{uri: "file:///a.gx", path: "/a.gx", text: []byte(withHeaderComment)}
	e1, ok := importEditForGX(d1, "strings")
	if !ok {
		t.Fatal("expected import edit")
	}
	if e1.Range.Start.Line != 2 {
		t.Fatalf("expected import inserted after real `package ui` on line 2, got line %d (%+v)", e1.Range.Start.Line, e1)
	}

	groupedWithParenInComment := "package ui\n\nimport (\n\t\"fmt\" // )\n)\n\ncomponent Foo() {\n\t<VBox />\n}\n"
	d2 := &document{uri: "file:///b.gx", path: "/b.gx", text: []byte(groupedWithParenInComment)}
	e2, ok := importEditForGX(d2, "strings")
	if !ok {
		t.Fatal("expected grouped import edit")
	}
	if e2.Range.Start.Line != 4 {
		t.Fatalf("expected import inserted at real closing ')' on line 4, got line %d (%+v)", e2.Range.Start.Line, e2)
	}

	// 2. `.btn-primary` hover works on hyphenated selectors, while Go field `d.card` is NOT misidentified as `.card` class.
	dir := writeFixture(t, map[string]string{
		"box.go": "package ui\n\ntype data struct{ card string }\n",
	})
	tc := newTestClient(t, baseOpts())
	src := "package ui\n\ncomponent (u *Box) Box(in Data: data) {\n\t<style>\n\t\t.card { padding: 4; }\n\t\t.btn-primary { nine-slice: \"ui:btn_primary\" 4; bg: $surface.card; }\n\t</style>\n\t<VBox class=\"card btn-primary\">\n\t\t<Label text={u.Data.Get().card} />\n\t\t<NinePatchRect texture=\"\" />\n\t</VBox>\n}\n"
	uri := tc.open(filepath.Join(dir, "box.gx"), src)

	var h *Hover
	tc.call("textDocument/hover", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     posOf(t, src, "btn-primary {", true),
	}, &h)
	if h == nil || !strings.Contains(h.Contents.Value, ".btn-primary") {
		t.Fatalf("expected hover on hyphenated .btn-primary selector, got %+v", h)
	}

	var prep any
	tc.call("textDocument/prepareRename", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     posOf(t, src, "card}", true),
	}, &prep)
	if prep != nil {
		t.Fatalf("Go expression `.card` must not match CSS classAt/prepareRename, got %+v", prep)
	}

	compItems := tc.complete(uri, posOf(t, src, `texture="`, false))
	if _, ok := compItems["ui:btn_primary"]; !ok {
		t.Fatalf("expected nine-slice texture key `ui:btn_primary` harvested from ValueTokens in completion, got %v", compItems)
	}
}

func TestLSPGoASTCodeActionsStateAndTestInspection(t *testing.T) {
	// 1. GX1007 sliceSignalEdit:
	//    - rejects maps (explicit `[map[...]]`, map literals, `make(map...)`, map variables)
	//    - preserves element type `[T]` when explicit `[[]T]` is paired with `nil` (including nested generic `[[]map[string][]int]`)
	//    - omits redundant `[T]` when the initial argument already carries `[]T`
	sliceCases := []struct {
		name string
		body string
		ok   bool
		want string
	}{
		{
			name: "reject explicit map type arg",
			body: "s := runtime.Signal[map[string][]int](c, nil)",
			ok:   false,
		},
		{
			name: "reject map composite literal",
			body: `s := runtime.Signal(c, map[string]int{"a": 1})`,
			ok:   false,
		},
		{
			name: "reject make map",
			body: "s := runtime.Signal(c, make(map[string]int))",
			ok:   false,
		},
		{
			name: "reject local map variable",
			body: "m := make(map[string]int)\n\ts := runtime.Signal(c, m)",
			ok:   false,
		},
		{
			name: "preserve element type on explicit slice with nil",
			body: "s := runtime.Signal[[]int](c, nil)",
			ok:   true,
			want: "runtime.SliceSignal[int](",
		},
		{
			name: "preserve nested generic element type on explicit slice with nil",
			body: "s := runtime.Signal[[]map[string][]int](c, nil)",
			ok:   true,
			want: "runtime.SliceSignal[map[string][]int](",
		},
		{
			name: "omit redundant type arg when slice literal carries type",
			body: "s := runtime.Signal[[]int](c, []int{1, 2})",
			ok:   true,
			want: "runtime.SliceSignal(",
		},
		{
			name: "inferred slice literal",
			body: "s := runtime.Signal(c, []string{})",
			ok:   true,
			want: "runtime.SliceSignal(",
		},
	}
	for _, tc := range sliceCases {
		goSrc := []byte("package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\nfunc f(c *runtime.Ctx) {\n\t" + tc.body + "\n\t_ = s\n}\n")
		pos := posOf(t, string(goSrc), "runtime.Signal", true)
		ed, ok := sliceSignalEdit(goSrc, Range{Start: pos, End: pos})
		if ok != tc.ok {
			t.Fatalf("%s: sliceSignalEdit ok = %v, want %v (ed=%+v)", tc.name, ok, tc.ok, ed)
		}
		if ok && ed.NewText != tc.want {
			t.Fatalf("%s: NewText = %q, want %q", tc.name, ed.NewText, tc.want)
		}
	}

	// 2. GX1008 scheduleAsyncEdit respects Go lexical block scopes and shadowing:
	//    - ignores out-of-scope `srt` from a closed `if` block or earlier function
	//    - ignores `srt` shadowed by a non-runtime local inside the goroutine
	//    - resolves `c *runtime.Ctx` from enclosing FuncLit closures
	//    - rejects unsafe off-thread `*runtime.Assembler` unless `srt := m.Runtime()` was captured before `go`
	asyncCases := []struct {
		name string
		src  string
		ok   bool
		want string
	}{
		{
			name: "closed if-block srt falls back to enclosing ctx",
			src:  "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\nfunc handler(ctx *runtime.Ctx) {\n\tif true {\n\t\tsrt := ctx.Runtime()\n\t\t_ = srt\n\t}\n\tgo func() {\n\t\tu.count.Set(1)\n\t}()\n}\n",
			ok:   true,
			want: "ctx.Runtime().ScheduleAsync(func() { u.count.Set(1) })",
		},
		{
			name: "closed bare-block srt with no outer ctx returns false (no undefined srt)",
			src:  "package ui\n\nfunc handler() {\n\t{\n\t\tsrt := getRT()\n\t\t_ = srt\n\t}\n\tgo func() {\n\t\tu.count.Set(1)\n\t}()\n}\n",
			ok:   false,
		},
		{
			name: "shadowed srt inside goroutine falls back to outer c.Runtime()",
			src:  "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\nfunc handler(c *runtime.Ctx) {\n\tsrt := c.Runtime()\n\t_ = srt\n\tgo func() {\n\t\tsrt := \"shadow\"\n\t\t_ = srt\n\t\tu.count.Set(1)\n\t}()\n}\n",
			ok:   true,
			want: "c.Runtime().ScheduleAsync(func() { u.count.Set(1) })",
		},
		{
			name: "enclosing FuncLit c *runtime.Ctx resolved inside nested OnClick goroutine",
			src:  "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\nfunc View() {\n\t_ = func(c *runtime.Ctx) {\n\t\t_ = func() {\n\t\t\tgo func() {\n\t\t\t\tu.count.Set(1)\n\t\t\t}()\n\t\t}\n\t}\n}\n",
			ok:   true,
			want: "c.Runtime().ScheduleAsync(func() { u.count.Set(1) })",
		},
		{
			name: "raw Assembler m is rejected off-thread without main-thread capture",
			src:  "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\nfunc Mount(m *runtime.Assembler) {\n\tgo func() {\n\t\tu.count.Set(1)\n\t}()\n}\n",
			ok:   false,
		},
		{
			name: "main-thread captured rt := m.Runtime() is used",
			src:  "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\nfunc Mount(m *runtime.Assembler) {\n\trt := m.Runtime()\n\tgo func() {\n\t\tu.count.Set(1)\n\t}()\n}\n",
			ok:   true,
			want: "rt.ScheduleAsync(func() { u.count.Set(1) })",
		},
	}
	for _, tc := range asyncCases {
		pos := posOf(t, tc.src, "u.count.Set(1)", true)
		ed, ok := scheduleAsyncEdit([]byte(tc.src), Range{Start: pos, End: pos})
		if ok != tc.ok {
			t.Fatalf("%s: scheduleAsyncEdit ok = %v, want %v (ed=%+v)", tc.name, ok, tc.ok, ed)
		}
		if ok && ed.NewText != tc.want {
			t.Fatalf("%s: NewText = %q, want %q", tc.name, ed.NewText, tc.want)
		}
	}

	// 3. Grouped `type ( groupedBoxState struct{} )` satisfies `state` check and `findDecl`,
	//    while `// type fakeBoxState struct{}` in a comment does NOT suppress missing-state diagnostic,
	//    and `func TestFake(t *testing.T)` inside a raw string in `_test.go` is ignored by inspectDirTests.
	dir := writeFixture(t, map[string]string{
		"grouped.go":  "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\n// type fakeBoxState struct{}\ntype (\n\tgroupedBoxState struct{}\n\tGoLeaf struct {\n\t\tTitle runtime.In[string]\n\t}\n)\n\nfunc (g *GroupedBox) Init(c *runtime.Ctx) {}\nfunc (g GoLeaf) Mount(m *runtime.Assembler) {}\n",
		"box_test.go": "package ui\n\nimport \"testing\"\n\nconst fixture = `\nfunc TestInsideRawString(t *testing.T) { FakeBox{} }\n`\n\nfunc TestGroupedBoxRender(t *testing.T) {\n\t_ = GroupedBox{}\n}\n",
	})

	ti := inspectDirTests(dir)
	if len(ti.funcs) != 1 || ti.funcs[0].name != "TestGroupedBoxRender" {
		t.Fatalf("expected only real TestGroupedBoxRender from Go AST, got %+v", ti.funcs)
	}

	tc := newTestClient(t, Options{GoplsPath: "off", DisableVet: true})
	gxSrc := "package ui\n\ncomponent (g *GroupedBox) GroupedBox() state {\n\t<GoLeaf Title=\"hi\" />\n}\n\ncomponent (f *FakeBox) FakeBox() state {\n\t<Label text=\"x\" />\n}\n"
	uri := tc.open(filepath.Join(dir, "grouped.gx"), gxSrc)
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) > 0 })
	if len(diags) != 1 || !strings.Contains(diags[0].Message, "fakeBoxState") {
		t.Fatalf("expected missing state diagnostic ONLY for fakeBoxState (groupedBoxState satisfied, comment ignored), got %+v", diags)
	}

	var locs []Location
	tc.call("textDocument/definition", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     posOf(t, gxSrc, "GoLeaf Title", true),
	}, &locs)
	if len(locs) != 1 || !strings.HasSuffix(locs[0].URI, "/grouped.go") {
		t.Fatalf("expected definition of grouped Go struct component GoLeaf in grouped.go, got %+v", locs)
	}
}
