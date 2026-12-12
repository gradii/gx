package lsp

// In-memory .gx document overlay store and peer ComponentSig indexing.
// New code (gx tooling): wraps compiler.ParseRecover, compiler.IndexDirectoryPeers,
// compiler.ResolveImportDir, and compiler.CompileFileWithOptions without disk writes.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/gradii/gx/compiler"
)

// document is an immutable snapshot of one open editor buffer plus lazily
// computed (and cached) parse/compile analysis.
type document struct {
	uri     string
	path    string
	version int
	text    []byte

	mu         sync.Mutex
	parsed     bool
	ast        *compiler.FileAST
	parseDiags []compiler.ParseDiagnostic
	compiled   bool
	result     *compiler.CompileResult
	compileErr error
}

func (d *document) isGX() bool   { return strings.HasSuffix(d.path, ".gx") }
func (d *document) dir() string  { return filepath.Dir(d.path) }
func (d *document) base() string { return filepath.Base(d.path) }
func (d *document) stem() string { return strings.TrimSuffix(d.base(), filepath.Ext(d.base())) }

// parse returns the fault-tolerant AST (never nil) and recovered syntax diagnostics.
func (d *document) parse() (*compiler.FileAST, []compiler.ParseDiagnostic) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.parsed {
		d.ast, d.parseDiags = compiler.ParseRecover(d.base(), string(d.text))
		if d.ast == nil {
			d.ast = &compiler.FileAST{Filename: d.base()}
		}
		d.parsed = true
	}
	return d.ast, d.parseDiags
}

type workspace struct {
	cat *compiler.Catalog

	mu        sync.Mutex
	docs      map[string]*document
	dirPeers  map[string]map[string]compiler.ComponentSig
	importDir map[string]string // dir + "\x00" + importPath -> resolved dir ("" = unresolved)
}

func newWorkspace(cat *compiler.Catalog) *workspace {
	return &workspace{
		cat:       cat,
		docs:      make(map[string]*document),
		dirPeers:  make(map[string]map[string]compiler.ComponentSig),
		importDir: make(map[string]string),
	}
}

func (w *workspace) open(uri string, version int, text string) *document {
	d := &document{uri: uri, path: uriToPath(uri), version: version, text: []byte(text)}
	w.mu.Lock()
	w.docs[uri] = d
	w.mu.Unlock()
	return d
}

func (w *workspace) get(uri string) *document {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.docs[uri]
}

func (w *workspace) close(uri string) {
	w.mu.Lock()
	delete(w.docs, uri)
	w.mu.Unlock()
}

// change applies full or incremental (UTF-16 ranged) content changes in order.
func (w *workspace) change(uri string, version int, changes []TextDocumentContentChangeEvent) (*document, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	old, ok := w.docs[uri]
	if !ok {
		return nil, fmt.Errorf("didChange for unopened document %s", uri)
	}
	text := old.text
	for _, ch := range changes {
		if ch.Range == nil {
			text = []byte(ch.Text)
			continue
		}
		s := offsetAt(text, ch.Range.Start)
		e := offsetAt(text, ch.Range.End)
		if e < s {
			s, e = e, s
		}
		next := make([]byte, 0, len(text)-(e-s)+len(ch.Text))
		next = append(next, text[:s]...)
		next = append(next, ch.Text...)
		next = append(next, text[e:]...)
		text = next
	}
	d := &document{uri: uri, path: old.path, version: version, text: text}
	w.docs[uri] = d
	return d, nil
}

func (w *workspace) openDocsInDir(dir string) []*document {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []*document
	for _, d := range w.docs {
		if d.isGX() && d.dir() == dir {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func (w *workspace) allOpenGXDocs() []*document {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]*document, 0, len(w.docs))
	for _, d := range w.docs {
		if d.isGX() {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func (w *workspace) invalidatePeers() {
	w.mu.Lock()
	w.dirPeers = make(map[string]map[string]compiler.ComponentSig)
	w.importDir = make(map[string]string)
	w.mu.Unlock()
}

// diskPeers indexes a package directory's .gx + .go component signatures (cached).
// When a sibling .gx on disk fails to parse, it falls back to fault-tolerant parsing.
func (w *workspace) diskPeers(dir string) map[string]compiler.ComponentSig {
	w.mu.Lock()
	if p, ok := w.dirPeers[dir]; ok {
		w.mu.Unlock()
		return p
	}
	w.mu.Unlock()
	peers, err := compiler.IndexDirectoryPeers(dir, w.cat)
	if err != nil {
		peers = make(map[string]compiler.ComponentSig)
		entries, _ := os.ReadDir(dir)
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".gx") {
				continue
			}
			raw, rerr := os.ReadFile(filepath.Join(dir, ent.Name()))
			if rerr != nil {
				continue
			}
			ast, _ := compiler.ParseRecover(ent.Name(), string(raw))
			if ast == nil {
				continue
			}
			for _, c := range ast.Components {
				peers[c.Name] = compiler.InspectComponentSig(c, w.cat)
			}
		}
	}
	w.mu.Lock()
	w.dirPeers[dir] = peers
	w.mu.Unlock()
	return peers
}

// peersFor returns intra-package peers for d: disk signatures overlaid with the
// unsaved signatures of every other open .gx buffer in the same directory.
func (w *workspace) peersFor(d *document) map[string]compiler.ComponentSig {
	disk := w.diskPeers(d.dir())
	out := make(map[string]compiler.ComponentSig, len(disk))
	for k, v := range disk {
		out[k] = v
	}
	for _, od := range w.openDocsInDir(d.dir()) {
		if od.uri == d.uri {
			continue
		}
		ast, _ := od.parse()
		for _, c := range ast.Components {
			out[c.Name] = mergeSig(compiler.InspectComponentSig(c, w.cat), out[c.Name])
		}
	}
	return out
}

// mergeSig overlays buffer-derived params onto disk Go-peer metadata.
func mergeSig(fresh, prev compiler.ComponentSig) compiler.ComponentSig {
	if prev.TypeImports != nil {
		fresh.TypeImports = prev.TypeImports
	}
	fresh.MethodReturns = prev.MethodReturns
	fresh.KnownMethods = prev.KnownMethods
	fresh.FieldTypes = prev.FieldTypes
	fresh.PkgFuncReturns = prev.PkgFuncReturns
	fresh.KnownPkgSymbols = prev.KnownPkgSymbols
	fresh.KnownInterfaces = prev.KnownInterfaces
	fresh.HasEmbeddedFields = fresh.HasEmbeddedFields || prev.HasEmbeddedFields
	return fresh
}

// resolveImport maps an import path to a local package directory (cached).
func (w *workspace) resolveImport(fromDir, importPath string) (string, bool) {
	key := fromDir + "\x00" + importPath
	w.mu.Lock()
	if v, ok := w.importDir[key]; ok {
		w.mu.Unlock()
		return v, v != ""
	}
	w.mu.Unlock()
	dir, ok := compiler.ResolveImportDir(fromDir, importPath)
	if !ok {
		dir = ""
	}
	w.mu.Lock()
	w.importDir[key] = dir
	w.mu.Unlock()
	return dir, ok
}

// importAlias returns the effective package qualifier of an import.
func importAlias(imp compiler.ImportDecl) string {
	if imp.Alias != "" {
		return imp.Alias
	}
	p := imp.Path
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return p
}

// allComponents returns every component visible from d: same-package peers,
// d's own (buffer) components, and exported components of imported .gx packages
// keyed `alias.Name`.
func (w *workspace) allComponents(d *document) map[string]compiler.ComponentSig {
	out := w.peersFor(d)
	ast, _ := d.parse()
	for _, c := range ast.Components {
		out[c.Name] = mergeSig(compiler.InspectComponentSig(c, w.cat), out[c.Name])
	}
	for _, imp := range ast.Imports {
		alias := importAlias(imp)
		if alias == "_" || alias == "." || imp.Path == "github.com/gradii/gx/runtime" {
			continue
		}
		dir, ok := w.resolveImport(d.dir(), imp.Path)
		if !ok {
			continue
		}
		for name, sig := range w.diskPeers(dir) {
			if name == "" || name[0] < 'A' || name[0] > 'Z' || strings.Contains(name, ".") {
				continue
			}
			sig.PkgQualifier = alias
			out[alias+"."+name] = sig
		}
	}
	return out
}

// compile compiles the buffer in memory (cached per document snapshot).
func (w *workspace) compile(d *document) (*compiler.CompileResult, error) {
	d.mu.Lock()
	if d.compiled {
		res, err := d.result, d.compileErr
		d.mu.Unlock()
		return res, err
	}
	d.mu.Unlock()
	res, err := w.compileText(d, d.text)
	d.mu.Lock()
	d.result, d.compileErr, d.compiled = res, err, true
	d.mu.Unlock()
	return res, err
}

// compileText compiles arbitrary text as if it were d's buffer (used for
// completion sentinels); it never writes to disk.
func (w *workspace) compileText(d *document, text []byte) (res *compiler.CompileResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("%s:1: internal compiler panic: %v", d.base(), r)
		}
	}()
	return compiler.CompileFileWithOptions(d.base(), text, compiler.CompileOptions{
		Catalog:        w.cat,
		PeerComponents: w.peersFor(d),
		BaseDir:        d.dir(),
	})
}

// generatedPath returns the on-disk path of d's generated <stem>_gx.go.
func generatedPath(gxPath string) string {
	stem := strings.TrimSuffix(gxPath, filepath.Ext(gxPath))
	return stem + "_gx.go"
}

// companionPath returns d's hand-written companion <stem>.go path.
func companionPath(gxPath string) string {
	return strings.TrimSuffix(gxPath, filepath.Ext(gxPath)) + ".go"
}

// readText returns the open buffer for path if any, else the disk contents.
func (w *workspace) readText(path string) ([]byte, bool) {
	if d := w.get(pathToURI(path)); d != nil {
		return d.text, true
	}
	raw, err := os.ReadFile(path)
	return raw, err == nil
}
