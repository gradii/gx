package lsp

// gopls sidecar process management and virtual *_gx.go overlay synchronization.
// New code (gx tooling): gx lsp acts as an LSP *client* of gopls, feeding it the
// in-memory generated Go for each open .gx buffer so Go expressions inside
// `{ ... }` get real go/types intelligence without writing to disk.

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/gradii/gx/compiler"
)

const goplsCallTimeout = 8 * time.Second

// overlay is one virtual generated *_gx.go document mirrored into gopls.
type overlay struct {
	goURI   string
	gxURI   string
	gxText  []byte
	goText  []byte
	sm      compiler.SourceMap
	version int
	sent    int // last version pushed to gopls
	opened  bool
}

type goplsProxy struct {
	path    string
	log     *log.Logger
	onDiags func(gxURI string, gxText []byte, diags []Diagnostic)

	sendMu   sync.Mutex
	defDir   string // workspace root used when gopls starts without a document
	mu       sync.Mutex
	state    int // 0 idle, 1 starting, 2 ready, 3 failed/stopped
	ready    chan struct{}
	cmd      *exec.Cmd
	conn     *conn
	folders  map[string]bool
	overlays map[string]*overlay // goURI -> overlay
	byGX     map[string]string   // gxURI -> goURI
}

func newGoplsProxy(path string, lg *log.Logger, onDiags func(string, []byte, []Diagnostic)) *goplsProxy {
	return &goplsProxy{
		path: path, log: lg, onDiags: onDiags,
		ready:    make(chan struct{}),
		folders:  make(map[string]bool),
		overlays: make(map[string]*overlay),
		byGX:     make(map[string]string),
	}
}

// available reports whether gopls is (or can be) running; it never blocks on startup.
func (g *goplsProxy) available() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state != 3
}

// client waits (bounded) for gopls readiness and returns its connection.
func (g *goplsProxy) client(ctx context.Context) *conn {
	if g == nil {
		return nil
	}
	g.ensureStarted("")
	select {
	case <-g.ready:
	case <-ctx.Done():
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != 2 {
		return nil
	}
	return g.conn
}

func (g *goplsProxy) setDefaultDir(dir string) {
	g.mu.Lock()
	g.defDir = dir
	g.mu.Unlock()
}

// ensureStarted lazily spawns gopls in the background (no-op when absent from PATH).
func (g *goplsProxy) ensureStarted(dir string) {
	g.mu.Lock()
	if g.state != 0 {
		g.mu.Unlock()
		return
	}
	bin, err := exec.LookPath(g.path)
	if err != nil {
		g.state = 3
		close(g.ready)
		g.mu.Unlock()
		g.log.Printf("gopls unavailable (%v); Go expression features fall back to gx-native analysis", err)
		return
	}
	g.state = 1
	if dir == "" {
		dir = g.defDir
	}
	g.mu.Unlock()
	go g.start(bin, dir)
}

func (g *goplsProxy) start(bin, dir string) {
	fail := func(err error) {
		g.log.Printf("gopls start failed: %v", err)
		g.mu.Lock()
		g.state = 3
		g.mu.Unlock()
		close(g.ready)
	}
	cmd := exec.Command(bin, "serve")
	cmd.Env = os.Environ()
	cmd.Stderr = g.log.Writer()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fail(err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail(err)
		return
	}
	if err := cmd.Start(); err != nil {
		fail(err)
		return
	}
	c := newConn(stdout, stdin)
	g.mu.Lock()
	g.cmd, g.conn = cmd, c
	g.mu.Unlock()
	go g.readLoop(c)

	root := moduleRoot(dir)
	var folders []map[string]string
	if root != "" {
		folders = append(folders, map[string]string{"uri": pathToURI(root), "name": filepath.Base(root)})
		g.mu.Lock()
		g.folders[root] = true
		g.mu.Unlock()
	}
	params := map[string]any{
		"processId":        os.Getpid(),
		"rootUri":          nil,
		"workspaceFolders": folders,
		"capabilities": map[string]any{
			"workspace": map[string]any{"workspaceFolders": true, "configuration": true},
			"textDocument": map[string]any{
				"completion":         map[string]any{"completionItem": map[string]any{"snippetSupport": true}},
				"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
				"publishDiagnostics": map[string]any{"versionSupport": true},
				"inlayHint":          map[string]any{},
			},
		},
		"initializationOptions": map[string]any{
			"hints": map[string]any{"assignVariableTypes": true, "rangeVariableTypes": true,
				"parameterNames": true, "functionTypeParameters": true},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := c.call(ctx, "initialize", params, nil); err != nil {
		fail(err)
		return
	}
	_ = c.notify("initialized", map[string]any{})
	g.mu.Lock()
	if g.state == 3 { // stopped while starting
		g.mu.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		close(g.ready)
		return
	}
	g.state = 2
	pending := make([]string, 0, len(g.overlays))
	for uri := range g.overlays {
		pending = append(pending, uri)
	}
	g.mu.Unlock()
	close(g.ready)
	for _, uri := range pending {
		g.sendOverlay(uri)
	}
}

// readLoop serves gopls -> client traffic: responses, requests, and diagnostics.
func (g *goplsProxy) readLoop(c *conn) {
	defer c.close()
	for {
		m, err := c.readMessage()
		if err != nil {
			if err != io.EOF {
				g.log.Printf("gopls read: %v", err)
			}
			g.mu.Lock()
			g.state = 3
			g.mu.Unlock()
			return
		}
		switch {
		case m.isResponse():
			c.dispatchResponse(m)
		case m.isRequest():
			var result any
			if m.Method == "workspace/configuration" {
				var p struct {
					Items []json.RawMessage `json:"items"`
				}
				_ = json.Unmarshal(m.Params, &p)
				cfg := make([]any, len(p.Items))
				for i := range cfg {
					cfg[i] = map[string]any{}
				}
				result = cfg
			}
			_ = c.reply(m.ID, result)
		case m.Method == "textDocument/publishDiagnostics":
			var p PublishDiagnosticsParams
			if json.Unmarshal(m.Params, &p) == nil {
				g.handleDiagnostics(p)
			}
		}
	}
}

// updateOverlay records the latest generated Go for a .gx buffer and syncs gopls.
func (g *goplsProxy) updateOverlay(gxURI string, gxText []byte, goPath string, res *compiler.CompileResult) {
	goURI := pathToURI(goPath)
	g.mu.Lock()
	ov, ok := g.overlays[goURI]
	if !ok {
		ov = &overlay{goURI: goURI, gxURI: gxURI}
		g.overlays[goURI] = ov
		g.byGX[gxURI] = goURI
	}
	ov.gxText, ov.goText, ov.sm = gxText, res.GoCode, res.SourceMap
	ov.version++
	ready := g.state == 2
	g.mu.Unlock()
	g.ensureStarted(filepath.Dir(goPath))
	if ready {
		g.addFolder(filepath.Dir(goPath))
		g.sendOverlay(goURI)
	}
}

// sendOverlay pushes the live overlay for goURI to gopls (didOpen once, then
// full-text didChange), skipping versions gopls has already seen. sendMu keeps
// notifications ordered across concurrent callers.
func (g *goplsProxy) sendOverlay(goURI string) {
	g.sendMu.Lock()
	defer g.sendMu.Unlock()
	g.mu.Lock()
	c := g.conn
	live := g.overlays[goURI]
	if live == nil || c == nil || g.state != 2 || live.version <= live.sent {
		g.mu.Unlock()
		return
	}
	firstOpen := !live.opened
	live.opened, live.sent = true, live.version
	ov := *live
	g.mu.Unlock()
	if firstOpen {
		_ = c.notify("textDocument/didOpen", map[string]any{"textDocument": TextDocumentItem{
			URI: ov.goURI, LanguageID: "go", Version: ov.version, Text: string(ov.goText)}})
		return
	}
	_ = c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: ov.goURI, Version: ov.version},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: string(ov.goText)}},
	})
}

func (g *goplsProxy) addFolder(dir string) {
	root := moduleRoot(dir)
	g.mu.Lock()
	if root == "" || g.folders[root] || g.conn == nil {
		g.mu.Unlock()
		return
	}
	g.folders[root] = true
	c := g.conn
	g.mu.Unlock()
	_ = c.notify("workspace/didChangeWorkspaceFolders", map[string]any{"event": map[string]any{
		"added": []map[string]string{{"uri": pathToURI(root), "name": filepath.Base(root)}}, "removed": []any{}}})
}

func (g *goplsProxy) notifyWatchedFiles(changes []FileEvent) {
	if g == nil || len(changes) == 0 {
		return
	}
	g.mu.Lock()
	c, ready := g.conn, g.state == 2
	g.mu.Unlock()
	if ready && c != nil {
		_ = c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{Changes: changes})
	}
}

func (g *goplsProxy) closeOverlay(goPath string) {
	goURI := pathToURI(goPath)
	g.mu.Lock()
	ov, ok := g.overlays[goURI]
	delete(g.overlays, goURI)
	if ok {
		delete(g.byGX, ov.gxURI)
	}
	c, ready := g.conn, g.state == 2
	g.mu.Unlock()
	if ok && ready && ov.opened && c != nil {
		_ = c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: goURI}})
	}
}

// overlayFor returns a snapshot of the overlay mirrored for gxURI.
func (g *goplsProxy) overlayFor(gxURI string) (overlay, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ov, ok := g.overlays[g.byGX[gxURI]]
	if !ok {
		return overlay{}, false
	}
	return *ov, true
}

func (g *goplsProxy) overlayByGoURI(goURI string) (overlay, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ov, ok := g.overlays[goURI]
	if !ok {
		return overlay{}, false
	}
	return *ov, true
}

func (g *goplsProxy) stop() {
	g.mu.Lock()
	c, cmd, st := g.conn, g.cmd, g.state
	g.state = 3
	g.cmd = nil
	g.mu.Unlock()
	if c != nil && st == 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = c.call(ctx, "shutdown", nil, nil)
		cancel()
		_ = c.notify("exit", nil)
	}
	if cmd != nil && cmd.Process != nil {
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
		}
	}
}

// moduleRoot walks up from dir to the nearest go.mod directory.
func moduleRoot(dir string) string {
	for d := dir; d != "" && d != "."; {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return ""
}
