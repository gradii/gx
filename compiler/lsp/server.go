package lsp

// Server lifecycle and request dispatch for `gx lsp`.
// New code: no C#/Unity counterpart (LSP 3.17 JSON-RPC host for gx tooling).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
	"time"

	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/compiler/vet"
)

// Options configures a gx language server instance.
type Options struct {
	// GoplsPath is the gopls executable used for Go expression intelligence.
	// Empty or "off" disables the gopls sidecar proxy.
	GoplsPath string
	// GenerateOnSave regenerates <stem>_gx.go on disk after a valid .gx save.
	GenerateOnSave bool
	// Log receives server trace logs (nil discards).
	Log io.Writer
	// Catalog overrides compiler.DefaultCatalog().
	Catalog *compiler.Catalog
	// DiagnosticDelay debounces didChange diagnostics (0 publishes synchronously).
	DiagnosticDelay time.Duration
	// DisableVet skips go/types + compiler/vet GX1001–GX1008 analysis.
	DisableVet bool

	// vetRunner overrides vet.Check (tests).
	vetRunner func(dir string, cat *compiler.Catalog) ([]vet.Diagnostic, error)
	// hoverHook runs at the start of textDocument/hover (tests).
	hoverHook func(ctx context.Context)
}

// Serve runs a gx language server over the given stream until `exit`, EOF, or
// ctx cancellation. It returns nil after a clean shutdown+exit sequence.
func Serve(ctx context.Context, in io.Reader, out io.Writer, opts Options) error {
	s := newServer(in, out, opts)
	return s.run(ctx)
}

type server struct {
	conn  *conn
	opts  Options
	log   *log.Logger
	ws    *workspace
	gopls *goplsProxy

	mu           sync.Mutex
	initialized  bool
	shutdown     bool
	exited       bool
	timers       map[string]*time.Timer
	vetDiags     map[string]*textDiags // URI -> vet/type diagnostics from last disk analysis
	goplsDiags   map[string]*textDiags // .gx URI -> gopls overlay diagnostics mapped back
	vetRunning   map[string]int        // dir -> pending run requests
	vetPublished map[string]bool       // URIs carrying published vet diagnostics
	reqCancels   map[string]context.CancelFunc
	inlayHints   bool
	reqWG        sync.WaitGroup
	bg           sync.WaitGroup
}

func newServer(in io.Reader, out io.Writer, opts Options) *server {
	if opts.Catalog == nil {
		opts.Catalog = compiler.DefaultCatalog()
	}
	logW := opts.Log
	if logW == nil {
		logW = io.Discard
	}
	if opts.vetRunner == nil {
		opts.vetRunner = func(dir string, cat *compiler.Catalog) ([]vet.Diagnostic, error) {
			return vet.Check([]string{dir}, vet.Options{Catalog: cat})
		}
	}
	s := &server{
		conn:       newConn(in, out),
		opts:       opts,
		log:        log.New(logW, "gx-lsp ", log.LstdFlags|log.Lmicroseconds),
		timers:     make(map[string]*time.Timer),
		vetDiags:   make(map[string]*textDiags),
		goplsDiags: make(map[string]*textDiags),
		reqCancels: make(map[string]context.CancelFunc),
		inlayHints: true,
	}
	s.ws = newWorkspace(opts.Catalog)
	if opts.GoplsPath != "" && opts.GoplsPath != "off" {
		s.gopls = newGoplsProxy(opts.GoplsPath, s.log, s.onGoplsDiagnostics)
	}
	return s
}

func (s *server) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.conn.close()
	defer func() {
		if s.gopls != nil {
			s.gopls.stop()
		}
	}()
	go func() {
		<-ctx.Done()
		s.conn.close()
	}()
	for {
		m, err := s.conn.readMessage()
		if err != nil {
			s.bg.Wait()
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		if m.Error != nil && m.Method == "" && len(m.ID) == 0 {
			_ = s.conn.replyError(json.RawMessage("null"), m.Error.Code, m.Error.Message)
			continue
		}
		if m.isResponse() {
			s.conn.dispatchResponse(m)
			continue
		}
		if m.Method == "exit" {
			s.bg.Wait()
			s.mu.Lock()
			clean := s.shutdown
			s.exited = true
			s.mu.Unlock()
			if !clean {
				return fmt.Errorf("gx lsp: exit received before shutdown")
			}
			return nil
		}
		if m.isRequest() && isAsyncQuery(m.Method) {
			s.mu.Lock()
			okInit := s.initialized && !s.shutdown
			s.mu.Unlock()
			if okInit {
				reqKey := normalizeReqID(m.ID)
				reqCtx, reqCancel := context.WithCancel(ctx)
				s.mu.Lock()
				s.reqCancels[reqKey] = reqCancel
				s.mu.Unlock()
				s.reqWG.Add(1)
				s.bg.Add(1)
				msg := m
				go func() {
					defer s.bg.Done()
					defer s.reqWG.Done()
					defer func() {
						reqCancel()
						s.mu.Lock()
						delete(s.reqCancels, reqKey)
						s.mu.Unlock()
					}()
					s.handle(reqCtx, msg)
				}()
				continue
			}
		}
		s.handle(ctx, m)
	}
}

func (s *server) handle(ctx context.Context, m *message) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Printf("panic in %s: %v", m.Method, r)
			if m.isRequest() {
				_ = s.conn.replyError(m.ID, codeInternalError, fmt.Sprint(r))
			}
		}
	}()
	s.mu.Lock()
	inited, down := s.initialized, s.shutdown
	s.mu.Unlock()
	if !inited && m.Method != "initialize" {
		if m.isRequest() {
			_ = s.conn.replyError(m.ID, codeServerNotInitialized, "server not initialized")
		}
		return
	}
	if down && m.isRequest() && m.Method != "shutdown" {
		_ = s.conn.replyError(m.ID, codeInvalidRequest, "server is shutting down")
		return
	}
	h, ok := s.handlers()[m.Method]
	if !ok {
		if m.isRequest() {
			_ = s.conn.replyError(m.ID, codeMethodNotFound, "method not found: "+m.Method)
		}
		return
	}
	result, err := h(ctx, m.Params)
	if !m.isRequest() {
		if err != nil {
			s.log.Printf("%s: %v", m.Method, err)
		}
		return
	}
	if err != nil || ctx.Err() != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			_ = s.conn.replyError(m.ID, codeRequestCancelled, "request cancelled")
			return
		}
		var re *rpcError
		if errors.As(err, &re) {
			_ = s.conn.replyError(m.ID, re.Code, re.Message)
		} else {
			_ = s.conn.replyError(m.ID, codeInternalError, err.Error())
		}
		return
	}
	_ = s.conn.reply(m.ID, result)
}

type handlerFunc func(ctx context.Context, params json.RawMessage) (any, error)

func decode[T any](fn func(ctx context.Context, p T) (any, error)) handlerFunc {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p T
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
			}
		}
		return fn(ctx, p)
	}
}

func (s *server) handlers() map[string]handlerFunc {
	return map[string]handlerFunc{
		"initialize":                       decode(s.initialize),
		"initialized":                      func(context.Context, json.RawMessage) (any, error) { return nil, nil },
		"shutdown":                         func(context.Context, json.RawMessage) (any, error) { return s.doShutdown() },
		"$/cancelRequest":                  decode(s.cancelRequest),
		"$/setTrace":                       func(context.Context, json.RawMessage) (any, error) { return nil, nil },
		"workspace/didChangeConfiguration": decode(s.didChangeConfiguration),
		"workspace/didChangeWatchedFiles":  decode(s.didChangeWatchedFiles),
		"workspace/executeCommand":         decode(s.executeCommand),
		"textDocument/didOpen":             decode(s.didOpen),
		"textDocument/didChange":           decode(s.didChange),
		"textDocument/didSave":             decode(s.didSave),
		"textDocument/didClose":            decode(s.didClose),
		"textDocument/completion":          decode(s.completion),
		"textDocument/hover":               decode(s.hover),
		"textDocument/signatureHelp":       decode(s.signatureHelp),
		"textDocument/definition":          decode(s.definition),
		"textDocument/references":          decode(s.references),
		"textDocument/prepareRename":       decode(s.prepareRename),
		"textDocument/rename":              decode(s.rename),
		"textDocument/formatting":          decode(s.formatting),
		"textDocument/documentColor":       decode(s.documentColor),
		"textDocument/colorPresentation":   decode(s.colorPresentation),
		"textDocument/semanticTokens/full": decode(s.semanticTokensFull),
		"textDocument/codeLens":            decode(s.codeLens),
		"textDocument/codeAction":          decode(s.codeAction),
		"textDocument/inlayHint":           decode(s.inlayHint),
	}
}

type initializeParams struct {
	RootURI               string          `json:"rootUri"`
	InitializationOptions json.RawMessage `json:"initializationOptions"`
}

func (s *server) initialize(_ context.Context, p initializeParams) (any, error) {
	s.applySettings(p.InitializationOptions)
	s.mu.Lock()
	s.initialized = true
	s.mu.Unlock()
	if p.RootURI != "" && s.gopls != nil {
		s.gopls.setDefaultDir(uriToPath(p.RootURI))
	}
	return map[string]any{
		"capabilities": map[string]any{
			"positionEncoding": "utf-16",
			"textDocumentSync": map[string]any{
				"openClose": true, "change": 2, "save": map[string]any{"includeText": false},
			},
			"completionProvider": map[string]any{
				"triggerCharacters": []string{"<", ".", ":", "@", "$", "\"", " ", "&", "/"},
			},
			"hoverProvider":              true,
			"signatureHelpProvider":      map[string]any{"triggerCharacters": []string{"(", ","}},
			"definitionProvider":         true,
			"referencesProvider":         true,
			"renameProvider":             map[string]any{"prepareProvider": true},
			"documentFormattingProvider": true,
			"colorProvider":              true,
			"codeLensProvider":           map[string]any{"resolveProvider": false},
			"codeActionProvider":         map[string]any{"codeActionKinds": []string{"quickfix"}},
			"inlayHintProvider":          true,
			"executeCommandProvider":     map[string]any{"commands": []string{cmdGenerate}},
			"semanticTokensProvider": map[string]any{
				"legend": map[string]any{"tokenTypes": semanticTokenTypes, "tokenModifiers": semanticTokenModifiers},
				"full":   true,
			},
		},
		"serverInfo": map[string]any{"name": "gx-lsp", "version": "0.2.0"},
	}, nil
}

func (s *server) doShutdown() (any, error) {
	s.reqWG.Wait()
	s.mu.Lock()
	s.shutdown = true
	for k, t := range s.timers {
		t.Stop()
		delete(s.timers, k)
	}
	s.mu.Unlock()
	if s.gopls != nil {
		s.gopls.stop()
	}
	return nil, nil
}

// settings mirrors the VS Code `gx.*` configuration block (initializationOptions
// or workspace/didChangeConfiguration {settings: {gx: {...}}}).
type settings struct {
	GenerateOnSave *bool           `json:"generateOnSave"`
	InlayHints     json.RawMessage `json:"inlayHints"` // bool or {enabled: bool}
	Lsp            *struct {
		GenerateOnSave *bool `json:"generateOnSave"`
	} `json:"lsp"`
}

func (s *server) applySettings(raw json.RawMessage) {
	if len(raw) == 0 || string(raw) == "null" {
		return
	}
	var wrapper struct {
		GX *settings `json:"gx"`
	}
	var st settings
	if json.Unmarshal(raw, &wrapper) == nil && wrapper.GX != nil {
		st = *wrapper.GX
	} else if json.Unmarshal(raw, &st) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.GenerateOnSave != nil {
		s.opts.GenerateOnSave = *st.GenerateOnSave
	}
	if st.Lsp != nil && st.Lsp.GenerateOnSave != nil {
		s.opts.GenerateOnSave = *st.Lsp.GenerateOnSave
	}
	if len(st.InlayHints) > 0 {
		var b bool
		var obj struct {
			Enabled *bool `json:"enabled"`
		}
		if json.Unmarshal(st.InlayHints, &b) == nil {
			s.inlayHints = b
		} else if json.Unmarshal(st.InlayHints, &obj) == nil && obj.Enabled != nil {
			s.inlayHints = *obj.Enabled
		}
	}
}

func (s *server) didChangeConfiguration(_ context.Context, p struct {
	Settings json.RawMessage `json:"settings"`
}) (any, error) {
	s.applySettings(p.Settings)
	return nil, nil
}

func (s *server) logf(format string, args ...any) { s.log.Printf(format, args...) }

// OpenLog opens path for appending server trace logs (used by `gx lsp --log`).
func OpenLog(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}
