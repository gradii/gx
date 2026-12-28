package lsp

// textDocument/codeAction Quick Fixes: Levenshtein replacements ($token, class,
// prop/event/slot typos), GX1007 runtime.SliceSignal, GX1008 ScheduleAsync,
// `//gx:ignore GX100X`, and companion `<stem>.go` state scaffolding.
// New code (gx tooling); scaffold text mirrors compiler codegen.go state output.

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gradii/gx/compiler"
)

func (s *server) codeAction(_ context.Context, p CodeActionParams) (any, error) {
	uri := p.TextDocument.URI
	text, ok := s.ws.readText(uriToPath(uri))
	if !ok {
		return []CodeAction{}, nil
	}
	out := []CodeAction{}
	for _, dg := range p.Context.Diagnostics {
		var data diagData
		if len(dg.Data) > 0 {
			_ = json.Unmarshal(dg.Data, &data)
		}
		single := func(title string, edits []TextEdit, preferred bool) {
			out = append(out, CodeAction{Title: title, Kind: "quickfix", Diagnostics: []Diagnostic{dg}, IsPreferred: preferred,
				Edit: &WorkspaceEdit{Changes: map[string][]TextEdit{uri: edits}}})
		}
		switch data.Fix {
		case "replace":
			single(fmt.Sprintf("Replace with %q", data.Replacement), []TextEdit{{Range: dg.Range, NewText: data.Replacement}}, true)
		case "sliceSignal":
			if e, ok := sliceSignalEdit(text, dg.Range); ok {
				single("Use runtime.SliceSignal", []TextEdit{e}, true)
			}
		case "scheduleAsync":
			if e, ok := scheduleAsyncEdit(text, dg.Range); ok {
				single("Marshal onto the UI thread via ScheduleAsync", []TextEdit{e}, true)
			}
		case "mouseFilterPass":
			if e, ok := mouseFilterPassEdit(text, dg.Range); ok {
				single(`Change mouseFilter="ignore" to "pass"`, []TextEdit{e}, true)
			}
		case "scaffoldState":
			if d := s.ws.get(uri); d != nil {
				if a, ok := s.scaffoldAction(d, data.Component); ok {
					a.Diagnostics = []Diagnostic{dg}
					out = append(out, a)
				}
			}
		}
		if strings.HasPrefix(dg.Code, "GX100") {
			line := dg.Range.Start.Line + 1
			ls, le := lineBounds(text, line)
			indent := ls
			for indent < le && (text[indent] == ' ' || text[indent] == '\t') {
				indent++
			}
			single("Ignore "+dg.Code+" on this line (//gx:ignore)", []TextEdit{{
				Range: rangeAt(text, ls, ls), NewText: string(text[ls:indent]) + "//gx:ignore " + dg.Code + "\n"}}, false)
		}
	}
	return out, nil
}

// sliceSignalEdit rewrites `runtime.Signal[...](c, init)` to `runtime.SliceSignal(c, init)`.
func sliceSignalEdit(text []byte, r Range) (TextEdit, bool) {
	start := offsetAt(text, r.Start)
	fset := token.NewFileSet()
	af, _ := goparser.ParseFile(fset, "", text, 0)
	if af == nil {
		return TextEdit{}, false
	}
	var edit TextEdit
	var found bool
	ast.Inspect(af, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || fset.Position(call.Pos()).Offset != start {
			return true
		}
		if len(call.Args) != 2 {
			return false // custom SignalOptions present: leave to the author.
		}
		fun := call.Fun
		switch ix := fun.(type) {
		case *ast.IndexExpr:
			fun = ix.X
		case *ast.IndexListExpr:
			fun = ix.X
		}
		sel, ok := fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Signal" {
			return false
		}
		pkgID, ok := sel.X.(*ast.Ident)
		if !ok {
			return false
		}
		lparen := fset.Position(call.Lparen).Offset
		edit = TextEdit{Range: rangeAt(text, start, lparen+1), NewText: pkgID.Name + ".SliceSignal("}
		found = true
		return false
	})
	return edit, found
}

// scheduleAsyncEdit wraps the offending statement line in `<srt>.ScheduleAsync(func() { ... })`.
func scheduleAsyncEdit(text []byte, r Range) (TextEdit, bool) {
	off := offsetAt(text, r.Start)
	line := r.Start.Line + 1
	ls, le := lineBounds(text, line)
	stmt := strings.TrimSpace(string(text[ls:le]))
	if stmt == "" || strings.HasSuffix(stmt, "{") || strings.HasPrefix(stmt, "}") {
		return TextEdit{}, false
	}
	recv := findScheduleAsyncReceiver(text, off)
	if recv == "" {
		return TextEdit{}, false
	}
	indent := ls
	for indent < le && (text[indent] == ' ' || text[indent] == '\t') {
		indent++
	}
	return TextEdit{Range: rangeAt(text, indent, le), NewText: recv + ".ScheduleAsync(func() { " + stmt + " })"}, true
}

func findScheduleAsyncReceiver(text []byte, off int) string {
	fset := token.NewFileSet()
	af, _ := goparser.ParseFile(fset, "", text, 0)
	if af == nil {
		return ""
	}
	var enclosing *ast.FuncDecl
	for _, decl := range af.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		if fset.Position(fd.Pos()).Offset <= off && off <= fset.Position(fd.End()).Offset {
			enclosing = fd
			break
		}
	}
	if enclosing == nil {
		return ""
	}
	ctxParam := ""
	if enclosing.Type.Params != nil {
		for _, fld := range enclosing.Type.Params.List {
			for _, name := range fld.Names {
				if name.Name == "srt" {
					return "srt"
				}
			}
			if star, ok := fld.Type.(*ast.StarExpr); ok {
				if sel, ok := star.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "Ctx" && len(fld.Names) > 0 {
					ctxParam = fld.Names[0].Name
				}
			}
		}
	}
	hasSrt := false
	runtimeCallRecv := ""
	ast.Inspect(enclosing.Body, func(n ast.Node) bool {
		if n == nil || hasSrt {
			return false
		}
		if fset.Position(n.Pos()).Offset >= off {
			return false
		}
		switch t := n.(type) {
		case *ast.AssignStmt:
			if fset.Position(t.End()).Offset <= off && t.Tok == token.DEFINE {
				for _, lhs := range t.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == "srt" {
						hasSrt = true
						return false
					}
				}
			}
		case *ast.ValueSpec:
			if fset.Position(t.End()).Offset <= off {
				for _, id := range t.Names {
					if id.Name == "srt" {
						hasSrt = true
						return false
					}
				}
			}
		case *ast.CallExpr:
			if sel, ok := t.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Runtime" && len(t.Args) == 0 {
				if id, ok := sel.X.(*ast.Ident); ok {
					runtimeCallRecv = id.Name + ".Runtime()"
				}
			}
		}
		return true
	})
	if hasSrt {
		return "srt"
	}
	if ctxParam != "" {
		return ctxParam + ".Runtime()"
	}
	return runtimeCallRecv
}

func mouseFilterPassEdit(text []byte, r Range) (TextEdit, bool) {
	off := offsetAt(text, r.Start)
	ast, _ := compiler.ParseRecover("edit.gx", string(text))
	_, el := elementAtOffset(text, ast, off)
	if el == nil {
		return TextEdit{}, false
	}
	for _, a := range el.Attrs {
		if a.Name == "mouseFilter" && a.Kind == compiler.AttrStaticString &&
			strings.EqualFold(strings.TrimSpace(a.Value), "ignore") && !a.Span.IsEmpty() {
			return TextEdit{
				Range:   rangeAt(text, a.Span.Start, a.Span.End),
				NewText: `mouseFilter="pass"`,
			}, true
		}
	}
	return TextEdit{}, false
}

func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

// stateDiagnostics flags `state` components whose companion state type or Init is missing.
func (s *server) stateDiagnostics(d *document) []Diagnostic {
	ast := mustAST(d)
	var out []Diagnostic
	var declaredTypes map[string]bool
	for i := range ast.Components {
		c := &ast.Components[i]
		if !c.HasState {
			continue
		}
		if declaredTypes == nil {
			declaredTypes = parseDirDeclaredGoTypes(d.dir())
		}
		stateName := lowerFirst(c.Name) + "State"
		if declaredTypes[stateName] {
			continue
		}
		dg := Diagnostic{Range: componentNameRange(d.text, c), Severity: SeverityError, Source: srcContract,
			Message: fmt.Sprintf("component %s declares `state` but no `type %s` exists in %s", c.Name, stateName, filepath.Base(companionPath(d.path)))}
		out = append(out, withData(dg, diagData{Fix: "scaffoldState", Component: c.Name}))
	}
	return out
}

func parseDirDeclaredGoTypes(dir string) map[string]bool {
	types := make(map[string]bool)
	fset := token.NewFileSet()
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	for _, f := range files {
		if strings.HasSuffix(f, "_gx.go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, _ := goparser.ParseFile(fset, f, nil, 0)
		if af == nil {
			continue
		}
		for _, decl := range af.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					types[ts.Name.Name] = true
				}
			}
		}
	}
	return types
}

// scaffoldAction creates (or appends to) the companion `<stem>.go` with the
// component's `...State` struct and `Init(c *runtime.Ctx)` method.
func (s *server) scaffoldAction(d *document, comp string) (CodeAction, bool) {
	c := findComponentDecl(mustAST(d), comp)
	if c == nil {
		return CodeAction{}, false
	}
	path := companionPath(d.path)
	uri := pathToURI(path)
	stateName := lowerFirst(c.Name) + "State"
	recv := c.Receiver
	if recv == "" {
		recv = "u"
	}
	snippet := fmt.Sprintf("type %s%s struct {\n\t// Add component-private *signals.Signal / *signals.Computed fields here.\n}\n\n"+
		"func (%s *%s%s) Init(c *runtime.Ctx) {\n\t// Initialize local signals, DI injections, and lifecycle hooks here.\n}\n",
		stateName, c.TypeParams, recv, c.Name, c.TypeArgs)
	title := "Scaffold " + stateName + " + Init in " + filepath.Base(path)
	if existing, err := os.ReadFile(path); err == nil {
		end := posAt(existing, len(existing))
		return CodeAction{Title: title, Kind: "quickfix", IsPreferred: true, Edit: &WorkspaceEdit{
			Changes: map[string][]TextEdit{uri: {{Range: Range{Start: end, End: end}, NewText: "\n" + snippet}}}}}, true
	}
	content := ""
	if res, err := s.ws.compile(d); err == nil && len(res.StateScaffold) > 0 {
		content = string(res.StateScaffold)
	} else {
		ast := mustAST(d)
		content = fmt.Sprintf("package %s\n\nimport %q\n\n%s", ast.Package, "github.com/gradii/gx/runtime", snippet)
	}
	return CodeAction{Title: title, Kind: "quickfix", IsPreferred: true, Edit: &WorkspaceEdit{DocumentChanges: []any{
		map[string]any{"kind": "create", "uri": uri, "options": map[string]bool{"ignoreIfExists": true}},
		map[string]any{"textDocument": map[string]any{"uri": uri, "version": nil},
			"edits": []TextEdit{{Range: Range{}, NewText: content}}},
	}}}, true
}

// importEditForGX inserts an import path into the .gx import block (gopls auto-import forwarding).
func importEditForGX(d *document, path string) (TextEdit, bool) {
	ast := mustAST(d)
	for _, imp := range ast.Imports {
		if imp.Path == path {
			return TextEdit{}, false
		}
	}
	toks := compiler.TokenizeTemplate(d.text)
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind == compiler.TokKwComponent || toks[i].Kind == compiler.TokEOF {
			break
		}
		if toks[i].Kind != compiler.TokKwImport {
			continue
		}
		j := i + 1
		for j < len(toks) && toks[j].Kind == compiler.TokComment {
			j++
		}
		if j < len(toks) && toks[j].Kind == compiler.TokLParen {
			for k := j + 1; k < len(toks); k++ {
				if toks[k].Kind == compiler.TokKwComponent || toks[k].Kind == compiler.TokEOF {
					break
				}
				if toks[k].Kind == compiler.TokRParen {
					at := toks[k].Span.Start
					return TextEdit{Range: rangeAt(d.text, at, at), NewText: "\t" + fmt.Sprintf("%q", path) + "\n"}, true
				}
			}
		}
	}
	if n := len(ast.Imports); n > 0 {
		_, le := lineBounds(d.text, posAt(d.text, ast.Imports[n-1].Span.End).Line+1)
		return TextEdit{Range: rangeAt(d.text, le, le), NewText: "\nimport " + fmt.Sprintf("%q", path)}, true
	}
	_, pe := lineBounds(d.text, 1)
	if !ast.PackageSpan.IsEmpty() {
		_, pe = lineBounds(d.text, posAt(d.text, ast.PackageSpan.End).Line+1)
	}
	return TextEdit{Range: rangeAt(d.text, pe, pe), NewText: "\n\nimport " + fmt.Sprintf("%q", path)}, true
}
