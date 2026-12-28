package lsp

// Diagnostics orchestration: debounced in-memory layers 1–2, background
// go/types + compiler/vet (layers 3–4) on open/save, and gopls overlay merging.
// New code (gx tooling).

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/compiler/vet"
)

// textDiags pairs diagnostics with the exact buffer text they were computed for,
// so stale disk-based ranges are never shown over unsaved edits.
type textDiags struct {
	text  []byte
	diags []Diagnostic
}

// scheduleDiagnostics publishes diagnostics for d after DiagnosticDelay.
func (s *server) scheduleDiagnostics(d *document) {
	if s.opts.DiagnosticDelay <= 0 {
		s.publish(d.uri)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.timers[d.uri]; ok {
		t.Stop()
	}
	uri := d.uri
	s.timers[uri] = time.AfterFunc(s.opts.DiagnosticDelay, func() {
		s.mu.Lock()
		delete(s.timers, uri)
		down := s.shutdown
		s.mu.Unlock()
		if !down {
			s.publish(uri)
		}
	})
}

// analyze computes all in-memory diagnostics for the current buffer of uri.
func (s *server) analyze(d *document) []Diagnostic {
	syntax := s.syntaxDiagnostics(d)
	_, pdiags := d.parse()
	contract := append(s.contractDiagnostics(d), s.stateDiagnostics(d)...)
	var compileDiags []Diagnostic
	if len(pdiags) == 0 {
		if _, err := s.ws.compile(d); err != nil {
			cd := compileDiagnostic(d, err)
			if !hasDiagOnLine(cd.Range.Start.Line, syntax, contract) {
				compileDiags = append(compileDiags, cd) // else superseded by a precise diagnostic.
			}
		}
	}
	s.mu.Lock()
	vd := s.vetDiags[d.uri]
	gd := s.goplsDiags[d.uri]
	s.mu.Unlock()
	var live []Diagnostic
	if vd != nil && bytes.Equal(vd.text, d.text) {
		live = append(live, vd.diags...)
	}
	if gd != nil && bytes.Equal(gd.text, d.text) {
		live = append(live, gd.diags...)
	}
	return mergeDiagnostics(syntax, contract, compileDiags, live)
}

func hasDiagOnLine(line int, layers ...[]Diagnostic) bool {
	for _, l := range layers {
		for _, d := range l {
			if d.Range.Start.Line == line {
				return true
			}
		}
	}
	return false
}

// publish recomputes and sends textDocument/publishDiagnostics for an open document.
func (s *server) publish(uri string) {
	d := s.ws.get(uri)
	if d == nil || !d.isGX() {
		return
	}
	diags := s.analyze(d)
	v := d.version
	_ = s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: uri, Version: &v, Diagnostics: diags})
}

func (s *server) publishRaw(uri string, diags []Diagnostic) {
	if diags == nil {
		diags = []Diagnostic{}
	}
	_ = s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: uri, Diagnostics: diags})
}

// runVetAsync analyzes d's package directory from disk in the background.
func (s *server) runVetAsync(dir string) {
	if s.opts.DisableVet {
		return
	}
	s.mu.Lock()
	if s.vetRunning == nil {
		s.vetRunning = make(map[string]int)
	}
	s.vetRunning[dir]++
	if s.vetRunning[dir] > 1 {
		s.mu.Unlock()
		return // a run is in flight; it will loop once more.
	}
	s.mu.Unlock()
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		for {
			s.mu.Lock()
			pending := s.vetRunning[dir]
			down := s.shutdown || s.exited
			s.mu.Unlock()
			if down {
				return
			}
			s.runVet(dir)
			s.mu.Lock()
			if s.vetRunning[dir] == pending {
				delete(s.vetRunning, dir)
				s.mu.Unlock()
				return
			}
			s.vetRunning[dir] = 1
			s.mu.Unlock()
		}
	}()
}

var reTypeErr = regexp.MustCompile(`^(.+?):(\d+):(\d+): (.*)$`)

func (s *server) runVet(dir string) {
	diags, err := s.opts.vetRunner(dir, s.opts.Catalog)
	byPath := make(map[string][]Diagnostic)
	texts := make(map[string][]byte)
	textOf := func(path string) []byte {
		if t, ok := texts[path]; ok {
			return t
		}
		raw, _ := os.ReadFile(path)
		texts[path] = raw
		return raw
	}
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		return filepath.Clean(p)
	}
	for _, vd := range diags {
		path := abs(vd.File)
		text := textOf(path)
		dg := Diagnostic{Range: colRange(text, vd.Line, vd.Col), Severity: SeverityWarning,
			Code: vd.Code, Source: srcVet, Message: demangle(vd.Message)}
		switch vd.Code {
		case vet.CodeSliceNoEqual:
			if !strings.Contains(vd.Message, " on map type ") &&
				(!strings.Contains(vd.Message, " on slice type ") || strings.Contains(vd.Message, " on slice type []")) {
				dg = withData(dg, diagData{Fix: "sliceSignal"})
			}
		case vet.CodeGoroutineUI:
			dg = withData(dg, diagData{Fix: "scheduleAsync"})
		case vet.CodeIgnoredMouseInteraction:
			dg = withData(dg, diagData{Fix: "mouseFilterPass"})
		}
		byPath[path] = append(byPath[path], dg)
	}
	if err != nil {
		m := reTypeErr.FindStringSubmatch(strings.TrimSpace(err.Error()))
		path := ""
		if m != nil {
			path = abs(m[1])
		}
		if _, statErr := os.Stat(path); m != nil && statErr == nil {
			line, _ := strconv.Atoi(m[2])
			col, _ := strconv.Atoi(m[3])
			text := textOf(path)
			byPath[path] = append(byPath[path], Diagnostic{Range: colRange(text, line, col),
				Severity: SeverityError, Source: srcTypes, Message: demangle(m[4])})
		} else {
			s.logf("vet %s: %v", dir, err)
		}
	}

	s.mu.Lock()
	if s.vetPublished == nil {
		s.vetPublished = make(map[string]bool)
	}
	var touched []string
	for uri := range s.vetPublished {
		if filepath.Dir(uriToPath(uri)) == dir {
			touched = append(touched, uri)
			delete(s.vetPublished, uri)
			delete(s.vetDiags, uri)
		}
	}
	for path, list := range byPath {
		uri := pathToURI(path)
		s.vetDiags[uri] = &textDiags{text: texts[path], diags: list}
		s.vetPublished[uri] = true
		touched = append(touched, uri)
	}
	s.mu.Unlock()

	seen := map[string]bool{}
	for _, uri := range touched {
		if seen[uri] {
			continue
		}
		seen[uri] = true
		if d := s.ws.get(uri); d != nil && d.isGX() {
			s.publish(uri)
			continue
		}
		s.mu.Lock()
		var list []Diagnostic
		if vd := s.vetDiags[uri]; vd != nil {
			list = vd.diags
		}
		s.mu.Unlock()
		s.publishRaw(uri, list)
	}
}

// colRange maps a 1-based (line, byte col) to the identifier/selector span there.
func colRange(text []byte, line, col int) Range {
	s, e := lineBounds(text, line)
	off := min(s+max(col, 1)-1, e)
	ws, we := wordAt(text, off, ".")
	if we <= ws {
		return lineRange(text, line)
	}
	return rangeAt(text, ws, we)
}

var (
	reToInWrap = regexp.MustCompile(`cannot use (.+?) \((?:variable|constant|value)(?: of (?:type|kind))? ([^)]+)\) as (.+?) value in (?:argument to|struct literal|return statement)\s*(?:[\w.]*\.(?:ToIn\w*|ToModel\w*|V|Fn|S|LazyProp|NewLiveProp))?.*$`)
	reGXTemp   = regexp.MustCompile(`\b_(?:gx|b|ctx|lp)[A-Za-z0-9_]*\.`)
	reRTWrap   = regexp.MustCompile(`\b(?:runtime|rt)\.(?:ToIn\w*|ToModel\w*)\(([^()]*)\)`)
)

// demangle rewrites generated-code noise (runtime.ToIn* wrappers, _gx temporaries)
// into concise .gx-level messages.
func demangle(msg string) string {
	if m := reToInWrap.FindStringSubmatch(msg); m != nil && (strings.Contains(msg, "ToIn") || strings.Contains(msg, "ToModel")) {
		want := strings.TrimPrefix(strings.TrimPrefix(m[3], "runtime.In["), "In[")
		want = strings.TrimSuffix(want, "]")
		return "prop expects " + want + " or In[" + want + "], got " + m[2] + " (" + m[1] + ")"
	}
	msg = reRTWrap.ReplaceAllString(msg, "$1")
	msg = reGXTemp.ReplaceAllString(msg, "")
	return msg
}

// generateOnSave regenerates <stem>_gx.go on disk for a valid saved .gx file.
func (s *server) generateOnSave(d *document) {
	s.mu.Lock()
	enabled := s.opts.GenerateOnSave
	s.mu.Unlock()
	if !enabled || !d.isGX() {
		return
	}
	if _, pd := d.parse(); len(pd) > 0 {
		return
	}
	if _, err := s.ws.compile(d); err != nil {
		return
	}
	disk, err := os.ReadFile(d.path)
	if err != nil || !bytes.Equal(disk, d.text) {
		return // buffer differs from disk: never write generated code for unsaved text.
	}
	if _, err := compiler.CompileAndWrite(d.path, compiler.CompileOptions{
		Catalog:        s.opts.Catalog,
		PeerComponents: s.ws.peersFor(d),
		BaseDir:        d.dir(),
	}); err != nil {
		s.logf("generate %s: %v", d.path, err)
		return
	}
	s.ws.invalidatePeers()
}
