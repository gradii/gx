package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRealGXFilesHaveNoFalsePositives opens every .gx file in the repository
// (tkit, gallery, ...) and requires zero in-memory diagnostics: these files
// compile with `gx generate`, so any syntax/contract error would be a false positive.
func TestRealGXFilesHaveNoFalsePositives(t *testing.T) {
	root := repoRoot(t)
	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (strings.HasPrefix(d.Name(), ".") || d.Name() == "editors" || d.Name() == "testdata" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if strings.HasSuffix(path, ".gx") {
			files = append(files, path)
		}
		return nil
	})
	if len(files) < 10 {
		t.Fatalf("expected repository .gx files, found %d", len(files))
	}
	tc := newTestClient(t, baseOpts())
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(t, err)
		uri := tc.open(f, string(raw))
		diags := tc.waitDiags(uri, func([]Diagnostic) bool { return true })
		for _, d := range diags {
			rel, _ := filepath.Rel(root, f)
			t.Errorf("%s:%d:%d: unexpected %s diagnostic: %s", rel, d.Range.Start.Line+1, d.Range.Start.Character+1, d.Source, d.Message)
		}
		// Every feature must answer without error on real files.
		id := TextDocumentIdentifier{URI: uri}
		var st SemanticTokens
		tc.call("textDocument/semanticTokens/full", map[string]any{"textDocument": id}, &st)
		var lenses []CodeLens
		tc.call("textDocument/codeLens", map[string]any{"textDocument": id}, &lenses)
		var edits []TextEdit
		tc.call("textDocument/formatting", DocumentFormattingParams{TextDocument: id}, &edits)
		tc.notifyServer("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: id})
	}
}
