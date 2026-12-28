package lsp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestShowCompletionSemanticKeywordAndNestedWidgetHover(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())
	const text = `package ui
component (u *Panel) Panel(in Open: bool = false) {
    @show u.Open.Get() {
        <Button text="nested"/>
    } @else {
        <Label text="closed"/>
    }
}`
	uri := tc.open(filepath.Join(dir, "show.gx"), text)
	partial := strings.Replace(text, "@show u.Open.Get() {", "@sh", 1)
	tc.change(uri, 2, partial)
	completion := tc.complete(uri, posOf(t, partial, "@sh", false))
	requireLabels(t, completion, "@show")
	if item := completion["@show"]; item.TextEdit == nil || !strings.Contains(item.TextEdit.NewText, "@show ${1:cond}") {
		t.Fatal("show completion did not supply the retained-block snippet")
	}
	tc.change(uri, 3, text)
	var tokens SemanticTokens
	tc.call("textDocument/semanticTokens/full", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &tokens)
	position := posOf(t, text, "@show", true)
	line, character := 0, 0
	found := false
	for i := 0; i+4 < len(tokens.Data); i += 5 {
		if tokens.Data[i] != 0 {
			character = 0
		}
		line += int(tokens.Data[i])
		character += int(tokens.Data[i+1])
		if line == int(position.Line) && character == int(position.Character) && tokens.Data[i+2] == 5 && tokens.Data[i+3] == stKeyword {
			found = true
		}
	}
	if !found {
		t.Fatal("@show is missing its semantic keyword token")
	}
	var hover *Hover
	tc.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: posOf(t, text, "Button text", true)}, &hover)
	if hover == nil || !strings.Contains(hover.Contents.Value, "Button") {
		t.Fatal("LSP did not traverse widgets inside show")
	}
}

func TestShowLSPFormattingDiagnosticsNavigationRenameAndExprCompletion(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())

	const src = `package ui
component (u *Panel) Panel(in Open: bool = false, in Alt: bool = false) {
	<style>
		.pill { padding: 4; }
	</style>
	@show u.Open.Get() {
		<Label class="pill" text="one" />
	} @else if u.Alt.Get() {
		<Label class:pill={u.Alt.Get()} text="two" />
	} @else {
		<Label class="pill" text="three" />
	}
}
`
	uri := tc.open(filepath.Join(dir, "panel.gx"), src)

	// 1. Semantic tokens cover @show, @else if, @else and skip non-directive text.
	var tokens SemanticTokens
	tc.call("textDocument/semanticTokens/full", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &tokens)
	hasKwAt := func(needle string, wantLen int) bool {
		p := posOf(t, src, needle, true)
		line, ch := 0, 0
		for i := 0; i+4 < len(tokens.Data); i += 5 {
			if tokens.Data[i] != 0 {
				ch = 0
			}
			line += int(tokens.Data[i])
			ch += int(tokens.Data[i+1])
			if line == int(p.Line) && ch == int(p.Character) && int(tokens.Data[i+2]) == wantLen && tokens.Data[i+3] == stKeyword {
				return true
			}
		}
		return false
	}
	if !hasKwAt("@show", 5) || !hasKwAt("@else if", 8) || !hasKwAt("@else {", 5) {
		t.Fatalf("missing semantic keyword token for @show/@else if/@else: %v", tokens.Data)
	}

	// 2. References & rename for <style> class across @show, @else if, and @else branches.
	var refs []Location
	tc.call("textDocument/references", ReferenceParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     posOf(t, src, `.pill`, false),
		},
		Context: struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		}{IncludeDeclaration: true},
	}, &refs)
	if len(refs) != 4 {
		t.Fatalf("expected 4 references (decl + 3 @show branches), got %d", len(refs))
	}

	var edit WorkspaceEdit
	tc.call("textDocument/rename", RenameParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     posOf(t, src, `pill"`, true),
		},
		NewName: "badge",
	}, &edit)
	if len(edit.Changes[uri]) != 4 {
		t.Fatalf("expected 4 rename edits across @show branches, got %d", len(edit.Changes[uri]))
	}

	// 3. Completion inside @show condition header offers receiver `u`.
	condComp := tc.complete(uri, posOf(t, src, "@show u", false))
	requireLabels(t, condComp, "u")

	// 4. Formatting normalizes messy @show spacing.
	messy := strings.Replace(src, "@show u.Open.Get() {", "  @show   u.Open.Get()   {", 1)
	tc.change(uri, 2, messy)
	var fmtEdits []TextEdit
	tc.call("textDocument/formatting", DocumentFormattingParams{TextDocument: TextDocumentIdentifier{URI: uri}}, &fmtEdits)
	if len(fmtEdits) == 0 || !strings.Contains(fmtEdits[0].NewText, "\t@show u.Open.Get() {") {
		t.Fatalf("formatting did not normalize @show: %+v", fmtEdits)
	}

	// 5. Contract diagnostics traverse @show, @else if, and @else branches.
	const badContract = `package ui
component (u *Bad) Bad(in Open: bool = false, in Alt: bool = false) {
	@show u.Open.Get() {
		<Label nope1="x" />
	} @else if u.Alt.Get() {
		<Label nope2="x" />
	} @else {
		<Label nope3="x" />
	}
}
`
	tc.change(uri, 3, badContract)
	diags := tc.waitDiags(uri, func(ds []Diagnostic) bool {
		return len(ds) >= 3
	})
	joined := ""
	for _, d := range diags {
		joined += d.Message + "\n"
	}
	for _, want := range []string{"nope1", "nope2", "nope3"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing contract diagnostic for %q inside @show chain:\n%s", want, joined)
		}
	}

	// 6. Syntax diagnostic for malformed @show without condition.
	const emptyCond = `package ui
component (u *Bad) Bad() {
	@show {
		<Label text="x" />
	}
}
`
	tc.change(uri, 4, emptyCond)
	syntaxDiags := tc.waitDiags(uri, func(ds []Diagnostic) bool {
		for _, d := range ds {
			if strings.Contains(d.Message, "condition") {
				return true
			}
		}
		return false
	})
	if len(syntaxDiags) == 0 {
		t.Fatal("expected syntax diagnostic for empty @show condition")
	}
}
