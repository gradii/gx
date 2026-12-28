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
