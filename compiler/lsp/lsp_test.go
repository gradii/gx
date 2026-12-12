package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/compiler/vet"
)

// testClient drives a gx lsp server over in-memory io.Pipes.
type testClient struct {
	t      *testing.T
	c      *conn
	mu     sync.Mutex
	diags  map[string]PublishDiagnosticsParams
	notify chan struct{}
	done   chan error
	cancel context.CancelFunc
}

func repoRoot(t *testing.T) string {
	_, file, _, _ := runtime.Caller(0)
	root, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func newTestClient(t *testing.T, opts Options) *testClient {
	t.Helper()
	sr, cw := io.Pipe()
	cr, sw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	tc := &testClient{t: t, c: newConn(cr, cw), diags: map[string]PublishDiagnosticsParams{},
		notify: make(chan struct{}, 1), done: make(chan error, 1), cancel: cancel}
	go func() {
		err := Serve(ctx, sr, sw, opts)
		_ = sw.Close()
		tc.done <- err
	}()
	go func() {
		for {
			m, err := tc.c.readMessage()
			if err != nil {
				tc.c.close()
				return
			}
			switch {
			case m.isResponse():
				tc.c.dispatchResponse(m)
			case m.isRequest():
				_ = tc.c.reply(m.ID, nil)
			case m.Method == "textDocument/publishDiagnostics":
				var p PublishDiagnosticsParams
				_ = json.Unmarshal(m.Params, &p)
				tc.mu.Lock()
				tc.diags[p.URI] = p
				tc.mu.Unlock()
				select {
				case tc.notify <- struct{}{}:
				default:
				}
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = cw.Close()
		select {
		case <-tc.done:
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	var init map[string]any
	tc.call("initialize", map[string]any{"rootUri": nil, "capabilities": map[string]any{}}, &init)
	tc.notifyServer("initialized", map[string]any{})
	return tc
}

func (tc *testClient) call(method string, params, out any) {
	tc.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := tc.c.call(ctx, method, params, out); err != nil {
		tc.t.Fatalf("%s: %v", method, err)
	}
}

func (tc *testClient) callErr(method string, params, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return tc.c.call(ctx, method, params, out)
}

func (tc *testClient) notifyServer(method string, params any) {
	tc.t.Helper()
	if err := tc.c.notify(method, params); err != nil {
		tc.t.Fatalf("notify %s: %v", method, err)
	}
}

// waitDiags waits until diagnostics for uri satisfy pred.
func (tc *testClient) waitDiags(uri string, pred func([]Diagnostic) bool) []Diagnostic {
	tc.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		tc.mu.Lock()
		p, ok := tc.diags[uri]
		tc.mu.Unlock()
		if ok && pred(p.Diagnostics) {
			return p.Diagnostics
		}
		select {
		case <-tc.notify:
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			tc.t.Fatalf("timed out waiting for diagnostics on %s; last=%+v", uri, p.Diagnostics)
		}
	}
}

func (tc *testClient) open(path, text string) string {
	uri := pathToURI(path)
	tc.notifyServer("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{
		URI: uri, LanguageID: "gx", Version: 1, Text: text}})
	return uri
}

// writeFixture creates a temp package dir (inside a module that replaces
// github.com/gradii/gx with this repository) holding the given files.
func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	gx := repoRoot(t)
	gomod := "module example.com/app\n\ngo 1.27\n\nrequire (\n\tgithub.com/gradii/gx v0.0.0\n\tgithub.com/gradii/signals v0.2.2\n)\n\nreplace github.com/gradii/gx => " + gx + "\n"
	must(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod), 0o644))
	if sum, err := os.ReadFile(filepath.Join(gx, "go.sum")); err == nil {
		must(t, os.WriteFile(filepath.Join(root, "go.sum"), sum, 0o644))
	}
	dir := filepath.Join(root, "ui")
	must(t, os.MkdirAll(dir, 0o755))
	for name, content := range files {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	return dir
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func baseOpts() Options {
	return Options{GoplsPath: "off", DisableVet: true}
}

// posOf returns the LSP position just after the first occurrence of marker
// (or at its start when atStart).
func posOf(t *testing.T, text, marker string, atStart bool) Position {
	t.Helper()
	i := strings.Index(text, marker)
	if i < 0 {
		t.Fatalf("marker %q not found", marker)
	}
	if !atStart {
		i += len(marker)
	}
	return posAt([]byte(text), i)
}

const cardGX = `package ui

import "github.com/gradii/gx/tkit"

// Card shows a titled panel.
component (u *Card) Card(
	in Title: string = "Hello",
	out Close(reason string),
	slot Header,
	slot Children,
) {
	<style>
		.bar { padding: 4; radius: 6; bg: $surface.input; border: 1 $border.subtle; }
		.title { color: #FF8800; }
	</style>

	<VBox gap=10 expand="both">
		<Panel class="bar" expand="h">
			<Label class="title" text={u.Title.Get()} />
		</Panel>
		<tkit.TTabs>
			<:Bar>
				<Label text="tab" />
			</:Bar>
		</tkit.TTabs>
		<slot />
	</VBox>
}
`

func TestLifecycleShutdownExit(t *testing.T) {
	sr, cw := io.Pipe()
	cr, sw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), sr, sw, baseOpts()); _ = sw.Close() }()
	c := newConn(cr, cw)
	go func() {
		for {
			m, err := c.readMessage()
			if err != nil {
				return
			}
			c.dispatchResponse(m)
		}
	}()
	ctx := context.Background()
	if err := c.call(ctx, "textDocument/hover", map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "not initialized") {
		t.Fatalf("expected ServerNotInitialized, got %v", err)
	}
	var res struct {
		Capabilities map[string]any `json:"capabilities"`
		ServerInfo   struct{ Name string }
	}
	if err := c.call(ctx, "initialize", map[string]any{}, &res); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"completionProvider", "hoverProvider", "definitionProvider", "semanticTokensProvider", "colorProvider", "codeActionProvider", "inlayHintProvider"} {
		if _, ok := res.Capabilities[k]; !ok {
			t.Errorf("missing capability %s", k)
		}
	}
	if res.ServerInfo.Name != "gx-lsp" {
		t.Errorf("serverInfo = %+v", res.ServerInfo)
	}
	if err := c.call(ctx, "no/such", map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "-32601") {
		t.Fatalf("expected MethodNotFound, got %v", err)
	}
	if err := c.call(ctx, "shutdown", nil, nil); err != nil {
		t.Fatal(err)
	}
	_ = c.notify("exit", nil)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v after shutdown+exit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after exit")
	}
}

func TestExitWithoutShutdownIsError(t *testing.T) {
	in := strings.NewReader(frame(`{"jsonrpc":"2.0","method":"exit"}`))
	if err := Serve(context.Background(), in, io.Discard, baseOpts()); err == nil {
		t.Fatal("expected error for exit without shutdown")
	}
}

func frame(body string) string {
	return "Content-Length: " + itoa(len(body)) + "\r\n\r\n" + body
}

func TestJSONRPCFramingRoundTrip(t *testing.T) {
	r, w := io.Pipe()
	c := newConn(r, w)
	go func() { _ = c.notify("x/y", map[string]int{"a": 1}) }()
	m, err := c.readMessage()
	if err != nil || m.Method != "x/y" || string(m.Params) != `{"a":1}` {
		t.Fatalf("got %+v err=%v", m, err)
	}
}

func TestSyntaxAndTokenDiagnosticsWithQuickFix(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())
	text := strings.Replace(cardGX, "$border.subtle", "$border.subtl", 1)
	uri := tc.open(filepath.Join(dir, "card.gx"), text)
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) > 0 })
	var tokDiag *Diagnostic
	for i := range diags {
		if strings.Contains(diags[i].Message, "$border.subtl") {
			tokDiag = &diags[i]
		}
	}
	if tokDiag == nil {
		t.Fatalf("no token diagnostic in %+v", diags)
	}
	if !strings.Contains(tokDiag.Message, "$border.subtle") {
		t.Errorf("missing suggestion: %s", tokDiag.Message)
	}
	want := posOf(t, text, "$border.subtl", true)
	if tokDiag.Range.Start != want {
		t.Errorf("range start %+v, want %+v", tokDiag.Range.Start, want)
	}
	var actions []CodeAction
	tc.call("textDocument/codeAction", CodeActionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Range: tokDiag.Range,
		Context: struct {
			Diagnostics []Diagnostic `json:"diagnostics"`
			Only        []string     `json:"only,omitempty"`
		}{Diagnostics: []Diagnostic{*tokDiag}}}, &actions)
	if len(actions) == 0 || actions[0].Edit == nil || actions[0].Edit.Changes[uri][0].NewText != "$border.subtle" {
		t.Fatalf("quick fix = %+v", actions)
	}

	// Unclosed tag mid-keystroke still yields a recovered syntax diagnostic.
	broken := strings.Replace(cardGX, "</Panel>", "", 1)
	tc.notifyServer("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: broken}}})
	tc.waitDiags(uri, func(d []Diagnostic) bool {
		for _, x := range d {
			if x.Source == srcSyntax && !strings.Contains(x.Message, "token") {
				return true
			}
		}
		return false
	})
}

func TestContractDiagnostics(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())
	text := `package ui

component (u *Bad) Bad() {
	<style>
		.ok { padding: 2; }
	</style>
	<VBox>
		<Button label="x" @Clik={u.go()} wobble="1" class="nope" />
		<Frag class="ok" />
	</VBox>
}

component (u *Frag) Frag() {
	<Label text="a" />
	<Label text="b" />
}
`
	uri := tc.open(filepath.Join(dir, "bad.gx"), text)
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) >= 3 })
	want := map[string]bool{"@Clik": false, "wobble": false, "nope": false, "multi-root": false}
	for _, d := range diags {
		for k := range want {
			if strings.Contains(d.Message, k) {
				want[k] = true
			}
		}
		if strings.Contains(d.Message, "@Clik") && !strings.Contains(d.Message, "Click") {
			t.Errorf("no Levenshtein suggestion: %s", d.Message)
		}
	}
	for k, ok := range want {
		if !ok {
			t.Errorf("missing diagnostic mentioning %q in %+v", k, diags)
		}
	}
}

func TestIncrementalChangeUTF16(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, Options{GoplsPath: "off", DisableVet: true, DiagnosticDelay: 5 * time.Millisecond})
	text := "package ui\n\ncomponent (u *E) E() {\n\t<Label text=\"😀 hi\" />\n}\n"
	uri := tc.open(filepath.Join(dir, "e.gx"), text)
	tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) == 0 })
	// Insert an unknown attribute after the emoji literal using UTF-16 columns.
	p := posOf(t, text, `hi"`, false)
	tc.notifyServer("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Range: &Range{Start: p, End: p}, Text: " zork=1"}}})
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) > 0 })
	if !strings.Contains(diags[0].Message, "zork") {
		t.Fatalf("diags = %+v", diags)
	}
	if diags[0].Range.Start.Character != p.Character+1 {
		t.Errorf("start char %d, want %d", diags[0].Range.Start.Character, p.Character+1)
	}
}

func TestGenerateOnSaveOnlyForSavedText(t *testing.T) {
	src := "package ui\n\ncomponent (u *S) S() {\n\t<Label text=\"s\" />\n}\n"
	dir := writeFixture(t, map[string]string{"s.gx": src})
	tc := newTestClient(t, Options{GoplsPath: "off", DisableVet: true, GenerateOnSave: true})
	path := filepath.Join(dir, "s.gx")
	uri := tc.open(path, src)
	tc.notifyServer("textDocument/didSave", DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	tc.waitDiags(uri, func([]Diagnostic) bool { return true })
	var hover any
	tc.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}}, &hover) // barrier
	gen, err := os.ReadFile(filepath.Join(dir, "s_gx.go"))
	if err != nil || !strings.Contains(string(gen), "Mount(m *runtime.Assembler)") {
		t.Fatalf("generated file missing/invalid: %v\n%s", err, gen)
	}
	// Unsaved buffer edits must never touch disk.
	must(t, os.Remove(filepath.Join(dir, "s_gx.go")))
	tc.notifyServer("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: strings.Replace(src, `"s"`, `"t"`, 1)}}})
	tc.notifyServer("textDocument/didSave", DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	tc.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}}, &hover)
	if _, err := os.Stat(filepath.Join(dir, "s_gx.go")); err == nil {
		t.Fatal("generated file written for text that differs from disk")
	}
}

func TestVetDiagnosticsMappedWithQuickFixes(t *testing.T) {
	src := "package ui\n\ncomponent (u *V) V() state {\n\t<Label text={u.name()} />\n}\n"
	goSrc := "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\ntype vState struct{ rows any }\n\nfunc (u *V) Init(c *runtime.Ctx) {\n\tu.rows = runtime.Signal(c, []int{})\n}\n\nfunc (u *V) name() string { return \"\" }\n"
	dir := writeFixture(t, map[string]string{"v.gx": src, "v.go": goSrc})
	opts := Options{GoplsPath: "off"}
	opts.vetRunner = func(d string, _ *compiler.Catalog) ([]vet.Diagnostic, error) {
		return []vet.Diagnostic{
			{File: filepath.Join(d, "v.gx"), Line: 4, Col: 15, Code: vet.CodeTrackedWrite, Message: "tracked write"},
			{File: filepath.Join(d, "v.go"), Line: 8, Col: 11, Code: vet.CodeSliceNoEqual, Message: "runtime.Signal on slice type []int without custom Equal comparator"},
		}, nil
	}
	tc := newTestClient(t, opts)
	uri := tc.open(filepath.Join(dir, "v.gx"), src)
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool {
		for _, x := range d {
			if x.Code == vet.CodeTrackedWrite {
				return true
			}
		}
		return false
	})
	var gd Diagnostic
	for _, d := range diags {
		if d.Code == vet.CodeTrackedWrite {
			gd = d
		}
	}
	if gd.Range.Start.Line != 3 || gd.Source != srcVet {
		t.Fatalf("vet diag = %+v", gd)
	}
	goURI := pathToURI(filepath.Join(dir, "v.go"))
	goDiags := tc.waitDiags(goURI, func(d []Diagnostic) bool { return len(d) == 1 })
	var actions []CodeAction
	tc.call("textDocument/codeAction", map[string]any{"textDocument": TextDocumentIdentifier{URI: goURI}, "range": goDiags[0].Range,
		"context": map[string]any{"diagnostics": goDiags}}, &actions)
	var slice, ignore bool
	for _, a := range actions {
		for _, e := range a.Edit.Changes[goURI] {
			slice = slice || e.NewText == "runtime.SliceSignal("
			ignore = ignore || strings.Contains(e.NewText, "//gx:ignore GX1007")
		}
	}
	if !slice || !ignore {
		t.Fatalf("actions = %+v", actions)
	}
	// Editing the buffer hides stale disk-based vet ranges.
	tc.notifyServer("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: "\n" + src}}})
	tc.waitDiags(uri, func(d []Diagnostic) bool {
		for _, x := range d {
			if x.Code == vet.CodeTrackedWrite {
				return false
			}
		}
		return true
	})
}

func TestStateScaffoldQuickFix(t *testing.T) {
	src := "package ui\n\ncomponent (u *Box) Box() state {\n\t<Label text=\"b\" />\n}\n"
	dir := writeFixture(t, map[string]string{"box.gx": src})
	tc := newTestClient(t, baseOpts())
	uri := tc.open(filepath.Join(dir, "box.gx"), src)
	diags := tc.waitDiags(uri, func(d []Diagnostic) bool {
		for _, x := range d {
			if strings.Contains(x.Message, "boxState") {
				return true
			}
		}
		return false
	})
	var actions []json.RawMessage
	tc.call("textDocument/codeAction", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}, "range": diags[0].Range,
		"context": map[string]any{"diagnostics": diags}}, &actions)
	joined := ""
	for _, a := range actions {
		joined += string(a)
	}
	if !strings.Contains(joined, `"kind":"create"`) || !strings.Contains(joined, "type boxState struct") || !strings.Contains(joined, "Init(c *runtime.Ctx)") {
		t.Fatalf("scaffold action missing: %s", joined)
	}
}

func TestDemangleAndHelpers(t *testing.T) {
	got := demangle("cannot use u.count (variable of type int) as string value in argument to runtime.ToInString")
	if got != "prop expects string or In[string], got int (u.count)" {
		t.Errorf("demangle = %q", got)
	}
	if got := demangle("undefined: _gxB.foo"); got != "undefined: foo" {
		t.Errorf("demangle temp = %q", got)
	}
	if closestName("$border.subtl", []string{"$border.subtle", "$accent.primary"}) != "$border.subtle" {
		t.Error("closestName")
	}
	if closestName("zzzzzz", []string{"padding"}) != "" {
		t.Error("closestName should reject distant names")
	}
	l, c, msg := splitCompilerError("/abs/dir/card.gx:12: unknown attribute \"x\" on native <Label>")
	if l != 12 || c != 0 || !strings.HasPrefix(msg, "unknown attribute") {
		t.Errorf("split = %d %d %q", l, c, msg)
	}
}

func TestGXToGoMapping(t *testing.T) {
	src := []byte("package ui\n\ncomponent (u *M) M() {\n\t<Label text={u.a()} tooltip={u.b()} />\n}\n")
	res, err := compiler.CompileFileWithOptions("m.gx", src, compiler.CompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	off := strings.Index(string(src), "u.b") + 2
	goOff, ok := gxToGo(res.SourceMap, src, res.GoCode, off)
	if !ok || string(res.GoCode[goOff-2:goOff+1]) != "u.b" {
		t.Fatalf("mapped to %q (ok=%v)", res.GoCode[max(goOff-2, 0):min(goOff+3, len(res.GoCode))], ok)
	}
	back, ok := goToGX(res.SourceMap, goOff)
	if !ok || back != off {
		t.Fatalf("round trip %d -> %d", off, back)
	}
}

func TestConcurrentCancelDoesNotBlockFastRequests(t *testing.T) {
	src := "package ui\n\ncomponent (u *C) C() {\n\t<Label text=\"hi\" />\n}\n"
	dir := writeFixture(t, map[string]string{"c.gx": src})
	entered := make(chan struct{})
	opts := baseOpts()
	opts.hoverHook = func(ctx context.Context) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
	}
	tc := newTestClient(t, opts)
	uri := tc.open(filepath.Join(dir, "c.gx"), src)
	tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) == 0 })

	// Start a slow hover request that blocks until cancelled via $/cancelRequest.
	slowCtx, slowCancel := context.WithCancel(context.Background())
	defer slowCancel()
	slowErrCh := make(chan error, 1)
	go func() {
		var out any
		slowErrCh <- tc.c.call(slowCtx, "textDocument/hover", TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     Position{Line: 3, Character: 3},
		}, &out)
	}()
	<-entered

	// While slow hover is blocked, didChange + fast completion must execute immediately without head-of-line blocking.
	tc.notifyServer("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: "package ui\n\ncomponent (u *C) C() {\n\t<La\n}\n"}},
	})
	var list CompletionList
	tc.call("textDocument/completion", CompletionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     Position{Line: 3, Character: 4},
		},
	}, &list)
	if len(list.Items) == 0 {
		t.Fatal("expected immediate tag completion while slow hover is in flight")
	}

	// Cancel the slow hover request via $/cancelRequest (handled by tc.c.call's context cancellation).
	slowCancel()
	if err := <-slowErrCh; err == nil {
		t.Fatal("expected cancelled error from slow hover")
	}
}

func TestWatchedCompanionGoSaveRefreshesDiagnostics(t *testing.T) {
	gxSrc := "package ui\n\ncomponent (u *W) W() state {\n\t<Label text=\"w\" />\n}\n"
	dir := writeFixture(t, map[string]string{"w.gx": gxSrc})
	vetCalls := make(chan string, 8)
	opts := Options{GoplsPath: "off"}
	opts.vetRunner = func(d string, _ *compiler.Catalog) ([]vet.Diagnostic, error) {
		select {
		case vetCalls <- d:
		default:
		}
		return nil, nil
	}
	tc := newTestClient(t, opts)
	uri := tc.open(filepath.Join(dir, "w.gx"), gxSrc)
	// Initially missing wState in companion w.go -> diagnostic reported.
	tc.waitDiags(uri, func(d []Diagnostic) bool {
		for _, x := range d {
			if strings.Contains(x.Message, "wState") {
				return true
			}
		}
		return false
	})
	// Drain initial vet notification.
	<-vetCalls

	// Create companion w.go on disk and send workspace/didChangeWatchedFiles (as VS Code watcher does).
	goPath := filepath.Join(dir, "w.go")
	must(t, os.WriteFile(goPath, []byte("package ui\n\ntype wState struct{}\n"), 0o644))
	tc.notifyServer("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: pathToURI(goPath), Type: 1}},
	})

	// Open .gx diagnostics must clear immediately and vet must re-run for dir.
	tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) == 0 })
	select {
	case gotDir := <-vetCalls:
		if filepath.Clean(gotDir) != filepath.Clean(dir) {
			t.Fatalf("vet ran on %s, want %s", gotDir, dir)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected vet to re-run after companion .go watched file event")
	}
}
