package lsp

// textDocument synchronization handlers and workspace/executeCommand.
// New code (gx tooling).

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gradii/gx/compiler"
)

const cmdGenerate = "gx.generate"

func isAsyncQuery(method string) bool {
	switch method {
	case "textDocument/completion",
		"textDocument/hover",
		"textDocument/signatureHelp",
		"textDocument/definition",
		"textDocument/references",
		"textDocument/prepareRename",
		"textDocument/rename",
		"textDocument/formatting",
		"textDocument/documentColor",
		"textDocument/colorPresentation",
		"textDocument/semanticTokens/full",
		"textDocument/codeLens",
		"textDocument/codeAction",
		"textDocument/inlayHint":
		return true
	default:
		return false
	}
}

func normalizeReqID(raw json.RawMessage) string {
	var n json.Number
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return "s:" + str
	}
	if json.Unmarshal(raw, &n) == nil {
		return "n:" + n.String()
	}
	return string(raw)
}

func (s *server) cancelRequest(_ context.Context, p struct {
	ID json.RawMessage `json:"id"`
}) (any, error) {
	key := normalizeReqID(p.ID)
	s.mu.Lock()
	cancel := s.reqCancels[key]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil, nil
}

func (s *server) didOpen(_ context.Context, p DidOpenTextDocumentParams) (any, error) {
	d := s.ws.open(p.TextDocument.URI, p.TextDocument.Version, p.TextDocument.Text)
	if !d.isGX() {
		return nil, nil
	}
	s.publish(d.uri)
	s.syncGopls(d)
	s.runVetAsync(d.dir())
	return nil, nil
}

func (s *server) didChange(_ context.Context, p DidChangeTextDocumentParams) (any, error) {
	d, err := s.ws.change(p.TextDocument.URI, p.TextDocument.Version, p.ContentChanges)
	if err != nil {
		return nil, err
	}
	if !d.isGX() {
		return nil, nil
	}
	s.scheduleDiagnostics(d)
	s.syncGopls(d)
	return nil, nil
}

func (s *server) didSave(_ context.Context, p DidSaveTextDocumentParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil {
		return nil, nil
	}
	if p.Text != nil && *p.Text != string(d.text) {
		d = s.ws.open(d.uri, d.version, *p.Text)
	}
	s.ws.invalidatePeers()
	if !d.isGX() {
		return nil, nil
	}
	s.generateOnSave(d)
	s.publish(d.uri)
	s.runVetAsync(d.dir())
	return nil, nil
}

func (s *server) didClose(_ context.Context, p DidCloseTextDocumentParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	s.ws.close(p.TextDocument.URI)
	s.mu.Lock()
	if t, ok := s.timers[p.TextDocument.URI]; ok {
		t.Stop()
		delete(s.timers, p.TextDocument.URI)
	}
	delete(s.goplsDiags, p.TextDocument.URI)
	s.mu.Unlock()
	if d != nil && d.isGX() {
		if s.gopls != nil {
			s.gopls.closeOverlay(generatedPath(d.path))
		}
		s.publishRaw(p.TextDocument.URI, nil)
	}
	return nil, nil
}

// executeCommand implements server-side commands (gx.generate <uri>).
func (s *server) executeCommand(_ context.Context, p ExecuteCommandParams) (any, error) {
	switch p.Command {
	case cmdGenerate:
		var uris []string
		for _, raw := range p.Arguments {
			var u string
			if json.Unmarshal(raw, &u) == nil && u != "" {
				uris = append(uris, u)
			}
		}
		var generated []string
		for _, u := range uris {
			path := uriToPath(u)
			if !strings.HasSuffix(path, ".gx") {
				continue
			}
			if _, err := compiler.CompileAndWrite(path, compiler.CompileOptions{Catalog: s.opts.Catalog}); err != nil {
				return nil, &rpcError{Code: codeInternalError, Message: err.Error()}
			}
			generated = append(generated, pathToURI(generatedPath(path)))
		}
		s.ws.invalidatePeers()
		return generated, nil
	}
	return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("unknown command %q", p.Command)}
}

// didChangeWatchedFiles refreshes peer caches, open .gx diagnostics, gopls overlays,
// and background vet analysis when companion .go or sibling .gx files change on disk.
func (s *server) didChangeWatchedFiles(_ context.Context, p DidChangeWatchedFilesParams) (any, error) {
	dirs := make(map[string]bool)
	var goChanges []FileEvent
	for _, ch := range p.Changes {
		path := filepath.Clean(uriToPath(ch.URI))
		if strings.HasSuffix(path, "_gx.go") {
			continue // ignore self-generated *_gx.go outputs
		}
		if strings.HasSuffix(path, ".go") {
			goChanges = append(goChanges, ch)
		}
		if strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".gx") {
			dirs[filepath.Dir(path)] = true
		}
	}
	s.ws.invalidatePeers()
	if len(goChanges) > 0 && s.gopls != nil {
		s.gopls.notifyWatchedFiles(goChanges)
	}
	if len(dirs) == 0 {
		return nil, nil
	}
	for _, od := range s.ws.allOpenGXDocs() {
		affected := dirs[od.dir()]
		if !affected {
			ast, _ := od.parse()
			for _, imp := range ast.Imports {
				if impDir, ok := s.ws.resolveImport(od.dir(), imp.Path); ok && dirs[filepath.Clean(impDir)] {
					affected = true
					break
				}
			}
		}
		if affected {
			s.syncGopls(od)
			s.publish(od.uri)
		}
	}
	for dir := range dirs {
		s.runVetAsync(dir)
	}
	return nil, nil
}

// syncGopls pushes d's in-memory generated *_gx.go as a gopls overlay.
func (s *server) syncGopls(d *document) {
	if s.gopls == nil || !d.isGX() {
		return
	}
	if _, pd := d.parse(); len(pd) > 0 {
		return
	}
	res, err := s.ws.compile(d)
	if err != nil || res == nil {
		return
	}
	s.gopls.updateOverlay(d.uri, d.text, generatedPath(d.path), res)
}

// onGoplsDiagnostics receives gopls diagnostics already mapped onto a .gx buffer.
func (s *server) onGoplsDiagnostics(gxURI string, gxText []byte, diags []Diagnostic) {
	s.mu.Lock()
	s.goplsDiags[gxURI] = &textDiags{text: gxText, diags: diags}
	down := s.shutdown
	s.mu.Unlock()
	if !down {
		s.publish(gxURI)
	}
}
