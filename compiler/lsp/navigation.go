package lsp

// definition / references / rename: <Comp> -> `component (...)` in .gx (never
// *_gx.go), class="x" -> `.x` in <style>, <:Slot> -> `slot Slot`, and gopls-backed
// Go expression navigation. New code (gx tooling).

import (
	"context"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gradii/gx/compiler"
)

func itoa(i int) string { return strconv.Itoa(i) }

// declRef locates a component declaration (in .gx, or a Go struct component).
type declRef struct {
	path string
	text []byte
	decl *compiler.ComponentDecl // nil for Go-declared components
	r    Range
}

func (r *declRef) location() Location { return Location{URI: pathToURI(r.path), Range: r.r} }

// findDecl resolves a tag (`Comp` or `pkg.Comp`) to its declaration.
func (s *server) findDecl(d *document, tag string) *declRef {
	dir, name := d.dir(), tag
	if i := strings.Index(tag, "."); i >= 0 {
		alias := tag[:i]
		name = tag[i+1:]
		ast, _ := d.parse()
		found := false
		for _, imp := range ast.Imports {
			if importAlias(imp) == alias {
				if rd, ok := s.ws.resolveImport(d.dir(), imp.Path); ok {
					dir, found = rd, true
				}
			}
		}
		if !found {
			return nil
		}
	} else if dc := findComponentDecl(mustAST(d), name); dc != nil {
		return &declRef{path: d.path, text: d.text, decl: dc, r: componentNameRange(d.text, dc)}
	}
	entries, _ := os.ReadDir(dir)
	var goFiles []string
	for _, ent := range entries {
		n := ent.Name()
		full := filepath.Join(dir, n)
		switch {
		case ent.IsDir():
		case strings.HasSuffix(n, ".gx"):
			text, ok := s.ws.readText(full)
			if !ok {
				continue
			}
			ast, _ := compiler.ParseRecover(n, string(text))
			if ast == nil {
				continue
			}
			if dc := findComponentDecl(ast, name); dc != nil {
				return &declRef{path: full, text: text, decl: dc, r: componentNameRange(text, dc)}
			}
		case strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_gx.go") && !strings.HasSuffix(n, "_test.go"):
			goFiles = append(goFiles, full)
		}
	}
	fset := token.NewFileSet()
	for _, gf := range goFiles {
		raw, err := os.ReadFile(gf)
		if err != nil {
			continue
		}
		af, _ := goparser.ParseFile(fset, gf, raw, 0)
		if af == nil {
			continue
		}
		for _, decl := range af.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if ok && ts.Name.Name == name {
					start := fset.Position(ts.Name.Pos()).Offset
					return &declRef{path: gf, text: raw, r: rangeAt(raw, start, start+len(name))}
				}
			}
		}
	}
	return nil
}

// paramRange returns the exact declaration range of a component parameter's name.
func paramRange(text []byte, p compiler.ParamDecl) Range {
	if !p.NameSpan.IsEmpty() {
		return rangeAt(text, p.NameSpan.Start, p.NameSpan.End)
	}
	return lineRange(text, p.Line)
}

// classDeclRange returns the `.name` selector's name range in c's <style> block.
func classDeclRange(text []byte, c *compiler.ComponentDecl, name string) (Range, bool) {
	for _, r := range c.Styles {
		if r.ClassName == name {
			if !r.NameSpan.IsEmpty() {
				return rangeAt(text, r.NameSpan.Start, r.NameSpan.End), true
			}
			return lineRange(text, r.Line), true
		}
	}
	return Range{}, false
}

// classAt returns the local class name under off (class="..", class:x, or .x selector).
func classAt(d *document, off int) (*compiler.ComponentDecl, string, int, int) {
	ast := mustAST(d)
	comp, el := elementAtOffset(d.text, ast, off)
	if el != nil {
		for _, a := range el.Attrs {
			if a.Kind == compiler.AttrClassCond {
				ns, ne := attrNameOnlySpan(d.text, a)
				if off >= ns && off <= ne {
					return comp, a.Name, ns, ne
				}
			}
			if a.Name == "class" && a.Kind == compiler.AttrStaticString {
				for _, cn := range strings.Fields(a.Value) {
					if cs, ce, ok := classValueSpan(d.text, a, cn); ok && off >= cs && off <= ce {
						return comp, cn, cs, ce
					}
				}
			}
		}
	}
	if c, r, prop := styleAtOffset(ast, off); c != nil && r != nil && prop == nil {
		return c, r.ClassName, r.NameSpan.Start, r.NameSpan.End
	}
	return nil, "", 0, 0
}

func (s *server) definition(ctx context.Context, p TextDocumentPositionParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	off := offsetAt(d.text, p.Position)
	if c, cls, _, _ := classAt(d, off); c != nil {
		if r, ok := classDeclRange(d.text, c, cls); ok {
			return []Location{{URI: d.uri, Range: r}}, nil
		}
	}
	ast := mustAST(d)
	comp, el := elementAtOffset(d.text, ast, off)
	if el != nil {
		if ts, te := tagSpan(d.text, el); off >= ts && off <= te {
			if el.Tag == "slot" {
				return nil, nil
			}
			if ref := s.findDecl(d, el.Tag); ref != nil {
				return []Location{ref.location()}, nil
			}
		}
		for _, a := range el.Attrs {
			as, ae := attrSpan(d.text, a)
			if off < as || off > ae {
				continue
			}
			if el.Tag == "slot" && comp != nil {
				break
			}
			if ref := s.findDecl(d, el.Tag); ref != nil && ref.decl != nil {
				for _, pd := range ref.decl.Params {
					if pd.Name == a.Name {
						return []Location{{URI: pathToURI(ref.path), Range: paramRange(ref.text, pd)}}, nil
					}
				}
			}
		}
		if el.Tag == "slot" && comp != nil {
			name := "Children"
			for _, a := range el.Attrs {
				if a.Name == "name" {
					name = a.Value
				}
			}
			for _, pd := range comp.Params {
				if pd.Name == name {
					return []Location{{URI: d.uri, Range: paramRange(d.text, pd)}}, nil
				}
			}
		}
	}
	// `<:Slot>` / `</:Slot>` fill -> `slot Slot` in the parent component's declaration.
	if parent, ns, _ := namedSlotAtOffset(d.text, ast, off); ns != nil {
		if ref := s.findDecl(d, parent.Tag); ref != nil && ref.decl != nil {
			for _, pd := range ref.decl.Params {
				if pd.Name == ns.Name {
					return []Location{{URI: pathToURI(ref.path), Range: paramRange(ref.text, pd)}}, nil
				}
			}
		}
	}
	if locs, ok := s.goLocations(ctx, d, off, "textDocument/definition", nil); ok {
		return locs, nil
	}
	return nil, nil
}

// classUsages returns every reference to a local class inside component c (plus its declaration).
func classUsages(d *document, c *compiler.ComponentDecl, name string, includeDecl bool) []Range {
	var out []Range
	if includeDecl {
		if r, ok := classDeclRange(d.text, c, name); ok {
			out = append(out, r)
		}
	}
	walkNodes(c.Body, func(n compiler.Node) bool {
		el, ok := n.(*compiler.ElementNode)
		if !ok {
			return true
		}
		for _, a := range el.Attrs {
			switch {
			case a.Kind == compiler.AttrClassCond && a.Name == name:
				s0, e0 := attrNameOnlySpan(d.text, a)
				out = append(out, rangeAt(d.text, s0, e0))
			case a.Name == "class" && a.Kind == compiler.AttrStaticString:
				if cs, ce, ok := classValueSpan(d.text, a, name); ok {
					out = append(out, rangeAt(d.text, cs, ce))
				}
			}
		}
		return true
	})
	return out
}

func (s *server) references(ctx context.Context, p ReferenceParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	off := offsetAt(d.text, p.Position)
	if c, cls, _, _ := classAt(d, off); c != nil {
		var out []Location
		for _, r := range classUsages(d, c, cls, p.Context.IncludeDeclaration) {
			out = append(out, Location{URI: d.uri, Range: r})
		}
		return out, nil
	}
	ast := mustAST(d)
	if _, el := elementAtOffset(d.text, ast, off); el != nil {
		if ts, te := tagSpan(d.text, el); off >= ts && off <= te && !strings.Contains(el.Tag, ".") {
			return s.componentRefs(d, el.Tag, p.Context.IncludeDeclaration), nil
		}
	}
	if c := componentAtLine(ast, p.Position.Line+1); c != nil {
		if r := componentNameRange(d.text, c); off >= offsetAt(d.text, r.Start) && off <= offsetAt(d.text, r.End) {
			return s.componentRefs(d, c.Name, p.Context.IncludeDeclaration), nil
		}
	}
	if locs, ok := s.goLocations(ctx, d, off, "textDocument/references",
		map[string]any{"context": map[string]bool{"includeDeclaration": p.Context.IncludeDeclaration}}); ok {
		return locs, nil
	}
	return nil, nil
}

// componentRefs finds `<Name` usages across the package's .gx files (buffers first).
func (s *server) componentRefs(d *document, name string, includeDecl bool) []Location {
	var out []Location
	if includeDecl {
		if ref := s.findDecl(d, name); ref != nil {
			out = append(out, ref.location())
		}
	}
	entries, _ := os.ReadDir(d.dir())
	paths := map[string]bool{d.path: true}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".gx") {
			paths[filepath.Join(d.dir(), ent.Name())] = true
		}
	}
	keys := sortedKeys(paths)
	sort.Strings(keys)
	for _, path := range keys {
		text, ok := s.ws.readText(path)
		if !ok {
			continue
		}
		ast, _ := compiler.ParseRecover(filepath.Base(path), string(text))
		if ast == nil {
			continue
		}
		walkElements(ast, func(_ *compiler.ComponentDecl, el *compiler.ElementNode) {
			if el.Tag == name {
				ts, te := tagSpan(text, el)
				out = append(out, Location{URI: pathToURI(path), Range: rangeAt(text, ts, te)})
			}
		})
	}
	return out
}

func (s *server) prepareRename(_ context.Context, p TextDocumentPositionParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	if c, cls, cs, ce := classAt(d, offsetAt(d.text, p.Position)); c != nil {
		return map[string]any{"range": rangeAt(d.text, cs, ce), "placeholder": cls}, nil
	}
	return nil, nil
}

var reClassIdent = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)

func (s *server) rename(_ context.Context, p RenameParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	c, cls, _, _ := classAt(d, offsetAt(d.text, p.Position))
	if c == nil {
		return nil, &rpcError{Code: codeInvalidRequest, Message: "rename is supported for local <style> classes"}
	}
	if !reClassIdent.MatchString(p.NewName) {
		return nil, &rpcError{Code: codeInvalidParams, Message: "invalid class name " + strconv.Quote(p.NewName)}
	}
	if hasClass(c, p.NewName) {
		return nil, &rpcError{Code: codeInvalidParams, Message: "class ." + p.NewName + " already exists in " + c.Name}
	}
	var edits []TextEdit
	for _, r := range classUsages(d, c, cls, true) {
		edits = append(edits, TextEdit{Range: r, NewText: p.NewName})
	}
	return WorkspaceEdit{Changes: map[string][]TextEdit{d.uri: edits}}, nil
}
