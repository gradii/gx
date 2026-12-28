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
	"strconv"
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
			if !strings.Contains(dg.Message, " on map type ") &&
				(!strings.Contains(dg.Message, " on slice type ") || strings.Contains(dg.Message, " on slice type []")) {
				if e, ok := sliceSignalEdit(text, dg.Range); ok {
					single("Use runtime.SliceSignal", []TextEdit{e}, true)
				}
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

// buildASTSpine returns the root-to-leaf chain of AST nodes whose [Pos, End] contains off.
func buildASTSpine(af *ast.File, fset *token.FileSet, off int) []ast.Node {
	var stack, spine []ast.Node
	ast.Inspect(af, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		s := fset.Position(n.Pos()).Offset
		e := fset.Position(n.End()).Offset
		if off < s || off > e {
			return false
		}
		stack = append(stack, n)
		if len(stack) > len(spine) {
			spine = append(spine[:0], stack...)
		}
		return true
	})
	return spine
}

func goImportAliases(af *ast.File, targetPath, defaultAlias string) map[string]bool {
	aliases := map[string]bool{defaultAlias: true}
	for _, imp := range af.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != targetPath {
			continue
		}
		if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
			aliases[imp.Name.Name] = true
		}
	}
	return aliases
}

func sliceTypeElemSrc(fset *token.FileSet, text []byte, typ ast.Expr) (string, bool) {
	if typ == nil {
		return "", false
	}
	at, ok := ast.Unparen(typ).(*ast.ArrayType)
	if !ok || at.Len != nil {
		return "", false
	}
	s := fset.Position(at.Elt.Pos()).Offset
	e := fset.Position(at.Elt.End()).Offset
	if s < 0 || e > len(text) || s >= e {
		return "", false
	}
	return strings.TrimSpace(string(text[s:e])), true
}

func argCarriesSliceElemType(fset *token.FileSet, text []byte, arg ast.Expr, wantElem string) bool {
	switch a := ast.Unparen(arg).(type) {
	case *ast.CompositeLit:
		elem, ok := sliceTypeElemSrc(fset, text, a.Type)
		return ok && elem == wantElem
	case *ast.CallExpr:
		if id, ok := ast.Unparen(a.Fun).(*ast.Ident); ok && id.Name == "make" && len(a.Args) >= 1 {
			elem, ok := sliceTypeElemSrc(fset, text, a.Args[0])
			return ok && elem == wantElem
		}
		if elem, ok := sliceTypeElemSrc(fset, text, a.Fun); ok && len(a.Args) == 1 {
			return elem == wantElem
		}
	}
	return false
}

func isKnownNonUnnamedSliceExpr(af *ast.File, fset *token.FileSet, off int, expr ast.Expr) bool {
	switch e := ast.Unparen(expr).(type) {
	case *ast.CompositeLit:
		at, ok := ast.Unparen(e.Type).(*ast.ArrayType)
		return !ok || at.Len != nil
	case *ast.CallExpr:
		if id, ok := ast.Unparen(e.Fun).(*ast.Ident); ok && id.Name == "make" && len(e.Args) >= 1 {
			at, ok := ast.Unparen(e.Args[0]).(*ast.ArrayType)
			return !ok || at.Len != nil
		}
	case *ast.Ident:
		if e.Name == "nil" {
			return true
		}
		return isIdentBoundToNonUnnamedSlice(af, fset, off, e.Name)
	}
	return false
}

func isNonUnnamedSliceTypeAST(typ ast.Expr) bool {
	if typ == nil {
		return false
	}
	at, ok := ast.Unparen(typ).(*ast.ArrayType)
	return !ok || at.Len != nil
}

func isIdentBoundToNonUnnamedSlice(af *ast.File, fset *token.FileSet, off int, target string) bool {
	spine := buildASTSpine(af, fset, off)
	known := false
	nonSlice := false
	checkVarGenDecl := func(gd *ast.GenDecl) {
		if gd.Tok != token.VAR {
			return
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, id := range vs.Names {
				if id.Name != target {
					continue
				}
				known = true
				if vs.Type != nil {
					nonSlice = isNonUnnamedSliceTypeAST(vs.Type)
				} else if i < len(vs.Values) {
					nonSlice = isKnownNonUnnamedSliceExpr(af, fset, fset.Position(vs.Pos()).Offset, vs.Values[i])
				} else {
					nonSlice = false
				}
			}
		}
	}
	checkStmt := func(st ast.Stmt) {
		switch s := st.(type) {
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE && len(s.Lhs) == len(s.Rhs) {
				for i, lhs := range s.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == target {
						known = true
						nonSlice = isKnownNonUnnamedSliceExpr(af, fset, fset.Position(s.Pos()).Offset, s.Rhs[i])
					}
				}
			}
		case *ast.DeclStmt:
			if gd, ok := s.Decl.(*ast.GenDecl); ok {
				checkVarGenDecl(gd)
			}
		}
	}
	bindFields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, fld := range fl.List {
			for _, id := range fld.Names {
				if id.Name == target {
					known = true
					nonSlice = isNonUnnamedSliceTypeAST(fld.Type)
				}
			}
		}
	}
	for _, anc := range spine {
		switch n := anc.(type) {
		case *ast.File:
			for _, decl := range n.Decls {
				if gd, ok := decl.(*ast.GenDecl); ok {
					checkVarGenDecl(gd)
				}
			}
		case *ast.FuncDecl:
			bindFields(n.Recv)
			bindFields(n.Type.Params)
			bindFields(n.Type.Results)
		case *ast.FuncLit:
			bindFields(n.Type.Params)
			bindFields(n.Type.Results)
		case *ast.IfStmt:
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				checkStmt(n.Init)
			}
		case *ast.ForStmt:
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				checkStmt(n.Init)
			}
		case *ast.SwitchStmt:
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				checkStmt(n.Init)
			}
		case *ast.BlockStmt:
			for _, st := range n.List {
				if fset.Position(st.Pos()).Offset >= off || fset.Position(st.End()).Offset > off {
					break
				}
				checkStmt(st)
			}
		case *ast.CaseClause:
			for _, st := range n.Body {
				if fset.Position(st.Pos()).Offset >= off || fset.Position(st.End()).Offset > off {
					break
				}
				checkStmt(st)
			}
		case *ast.CommClause:
			if n.Comm != nil && fset.Position(n.Comm.End()).Offset <= off {
				checkStmt(n.Comm)
			}
			for _, st := range n.Body {
				if fset.Position(st.Pos()).Offset >= off || fset.Position(st.End()).Offset > off {
					break
				}
				checkStmt(st)
			}
		}
	}
	return known && nonSlice
}

// sliceSignalEdit rewrites `runtime.Signal[[]T](c, init)` / `runtime.Signal(c, sliceInit)`
// to `runtime.SliceSignal[T](c, init)` / `runtime.SliceSignal(c, sliceInit)`, rejecting maps
// and named container types.
func sliceSignalEdit(text []byte, r Range) (TextEdit, bool) {
	start := offsetAt(text, r.Start)
	fset := token.NewFileSet()
	af, _ := goparser.ParseFile(fset, "", text, 0)
	if af == nil {
		return TextEdit{}, false
	}
	rtAliases := goImportAliases(af, "github.com/gradii/gx/runtime", "runtime")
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
		typeArgSuffix := ""
		switch ix := fun.(type) {
		case *ast.IndexExpr:
			elemSrc, ok := sliceTypeElemSrc(fset, text, ix.Index)
			if !ok || elemSrc == "" {
				return false // map or named non-`[]T` type argument: cannot convert to SliceSignal.
			}
			if !argCarriesSliceElemType(fset, text, call.Args[1], elemSrc) {
				typeArgSuffix = "[" + elemSrc + "]"
			}
			fun = ix.X
		case *ast.IndexListExpr:
			return false
		default:
			if isKnownNonUnnamedSliceExpr(af, fset, start, call.Args[1]) {
				return false
			}
		}
		sel, ok := fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Signal" {
			return false
		}
		pkgID, ok := sel.X.(*ast.Ident)
		if !ok || !rtAliases[pkgID.Name] {
			return false
		}
		lparen := fset.Position(call.Lparen).Offset
		edit = TextEdit{
			Range:   rangeAt(text, start, lparen+1),
			NewText: pkgID.Name + ".SliceSignal" + typeArgSuffix + "(",
		}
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

type rtVarKind uint8

const (
	rtVarNone      rtVarKind = iota // unrelated variable (shadows outer name)
	rtVarDirect                     // *signals.Runtime -> `<name>.ScheduleAsync(...)`
	rtVarCtxOrTree                  // *runtime.Ctx / *runtime.Tree -> `<name>.Runtime().ScheduleAsync(...)`
	rtVarAssembler                  // *runtime.Assembler -> unsafe off-thread, valid only on main thread to derive *signals.Runtime
)

type rtBinding struct {
	name  string
	kind  rtVarKind
	depth int
	order int
}

// findScheduleAsyncReceiver resolves the best lexically in-scope Runtime handle at off
// by walking only the enclosing AST ancestor spine (ignoring closed sibling blocks and
// honoring variable shadowing).
func findScheduleAsyncReceiver(text []byte, off int) string {
	fset := token.NewFileSet()
	af, _ := goparser.ParseFile(fset, "", text, 0)
	if af == nil {
		return ""
	}
	spine := buildASTSpine(af, fset, off)
	if len(spine) == 0 {
		return ""
	}
	rtAliases := goImportAliases(af, "github.com/gradii/gx/runtime", "runtime")
	sigAliases := goImportAliases(af, "github.com/gradii/signals", "signals")
	inRuntimePkg := af.Name != nil && af.Name.Name == "runtime"

	classifyType := func(typ ast.Expr) rtVarKind {
		if typ == nil {
			return rtVarNone
		}
		star, ok := ast.Unparen(typ).(*ast.StarExpr)
		if !ok {
			return rtVarNone
		}
		switch x := ast.Unparen(star.X).(type) {
		case *ast.SelectorExpr:
			pkgID, ok := x.X.(*ast.Ident)
			if !ok {
				return rtVarNone
			}
			if sigAliases[pkgID.Name] && x.Sel.Name == "Runtime" {
				return rtVarDirect
			}
			if rtAliases[pkgID.Name] {
				switch x.Sel.Name {
				case "Ctx", "Tree":
					return rtVarCtxOrTree
				case "Assembler":
					return rtVarAssembler
				}
			}
		case *ast.Ident:
			if inRuntimePkg {
				switch x.Name {
				case "Ctx", "Tree":
					return rtVarCtxOrTree
				case "Assembler":
					return rtVarAssembler
				}
			}
		}
		return rtVarNone
	}

	scope := make(map[string]rtBinding)
	depth := 0
	seq := 0
	inGoroutine := false

	bind := func(name string, kind rtVarKind, preserveSameDepth bool) {
		if name == "" || name == "_" {
			return
		}
		if preserveSameDepth {
			if prev, ok := scope[name]; ok && prev.depth == depth {
				return
			}
		}
		seq++
		scope[name] = rtBinding{name: name, kind: kind, depth: depth, order: seq}
	}

	var classifyExpr func(e ast.Expr) rtVarKind
	classifyExpr = func(e ast.Expr) rtVarKind {
		if e == nil {
			return rtVarNone
		}
		switch t := ast.Unparen(e).(type) {
		case *ast.Ident:
			return scope[t.Name].kind
		case *ast.CallExpr:
			sel, ok := ast.Unparen(t.Fun).(*ast.SelectorExpr)
			if !ok || len(t.Args) != 0 {
				return rtVarNone
			}
			if !inGoroutine && sel.Sel.Name == "Runtime" {
				if id, ok := ast.Unparen(sel.X).(*ast.Ident); ok {
					if b, declared := scope[id.Name]; declared {
						if b.kind == rtVarCtxOrTree || b.kind == rtVarAssembler {
							return rtVarDirect
						}
						return rtVarNone
					}
				}
				return rtVarDirect
			}
			if !inGoroutine && sel.Sel.Name == "NewRuntime" {
				if pkgID, ok := ast.Unparen(sel.X).(*ast.Ident); ok && sigAliases[pkgID.Name] {
					return rtVarDirect
				}
			}
		}
		return rtVarNone
	}

	applyVarGenDecl := func(gd *ast.GenDecl) {
		if gd.Tok != token.VAR {
			return
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			typeKind := classifyType(vs.Type)
			for i, id := range vs.Names {
				k := typeKind
				if vs.Type == nil && i < len(vs.Values) {
					k = classifyExpr(vs.Values[i])
				}
				bind(id.Name, k, false)
			}
		}
	}

	applyStmt := func(st ast.Stmt) {
		switch s := st.(type) {
		case *ast.AssignStmt:
			if s.Tok != token.DEFINE {
				return
			}
			if len(s.Lhs) == len(s.Rhs) {
				for i, lhs := range s.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						bind(id.Name, classifyExpr(s.Rhs[i]), false)
					}
				}
			} else {
				for _, lhs := range s.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						bind(id.Name, rtVarNone, true)
					}
				}
			}
		case *ast.DeclStmt:
			if gd, ok := s.Decl.(*ast.GenDecl); ok {
				applyVarGenDecl(gd)
			}
		}
	}

	bindFields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, fld := range fl.List {
			k := classifyType(fld.Type)
			for _, id := range fld.Names {
				bind(id.Name, k, false)
			}
		}
	}

	var typeSwitchIdent string
	for _, anc := range spine {
		switch n := anc.(type) {
		case *ast.File:
			for _, decl := range n.Decls {
				if gd, ok := decl.(*ast.GenDecl); ok {
					applyVarGenDecl(gd)
				}
			}
		case *ast.GoStmt:
			inGoroutine = true
		case *ast.FuncDecl:
			depth++
			bindFields(n.Recv)
			bindFields(n.Type.Params)
			bindFields(n.Type.Results)
		case *ast.FuncLit:
			depth++
			bindFields(n.Type.Params)
			bindFields(n.Type.Results)
		case *ast.IfStmt:
			depth++
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				applyStmt(n.Init)
			}
		case *ast.ForStmt:
			depth++
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				applyStmt(n.Init)
			}
		case *ast.RangeStmt:
			depth++
			if n.Tok == token.DEFINE && n.Body != nil && fset.Position(n.Body.Pos()).Offset <= off {
				if id, ok := n.Key.(*ast.Ident); ok {
					bind(id.Name, rtVarNone, false)
				}
				if id, ok := n.Value.(*ast.Ident); ok {
					bind(id.Name, rtVarNone, false)
				}
			}
		case *ast.SwitchStmt:
			depth++
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				applyStmt(n.Init)
			}
		case *ast.TypeSwitchStmt:
			depth++
			if n.Init != nil && fset.Position(n.Init.End()).Offset <= off {
				applyStmt(n.Init)
			}
			if as, ok := n.Assign.(*ast.AssignStmt); ok && as.Tok == token.DEFINE &&
				len(as.Lhs) == 1 && n.Body != nil && fset.Position(n.Body.Pos()).Offset <= off {
				if id, ok := as.Lhs[0].(*ast.Ident); ok {
					typeSwitchIdent = id.Name
					bind(id.Name, rtVarNone, false)
				}
			}
		case *ast.BlockStmt:
			depth++
			for _, st := range n.List {
				if fset.Position(st.Pos()).Offset >= off || fset.Position(st.End()).Offset > off {
					break
				}
				applyStmt(st)
			}
		case *ast.CaseClause:
			depth++
			if typeSwitchIdent != "" {
				k := rtVarNone
				if len(n.List) == 1 {
					k = classifyType(n.List[0])
				}
				bind(typeSwitchIdent, k, false)
				typeSwitchIdent = ""
			}
			for _, st := range n.Body {
				if fset.Position(st.Pos()).Offset >= off || fset.Position(st.End()).Offset > off {
					break
				}
				applyStmt(st)
			}
		case *ast.CommClause:
			depth++
			if n.Comm != nil && fset.Position(n.Comm.End()).Offset <= off {
				applyStmt(n.Comm)
			}
			for _, st := range n.Body {
				if fset.Position(st.Pos()).Offset >= off || fset.Position(st.End()).Offset > off {
					break
				}
				applyStmt(st)
			}
		}
	}

	var bestDirect, bestViaMethod rtBinding
	for _, b := range scope {
		switch b.kind {
		case rtVarDirect:
			if b.order > bestDirect.order {
				bestDirect = b
			}
		case rtVarCtxOrTree:
			if b.order > bestViaMethod.order {
				bestViaMethod = b
			}
		}
	}
	if bestDirect.order > 0 {
		return bestDirect.name
	}
	if bestViaMethod.order > 0 {
		return bestViaMethod.name + ".Runtime()"
	}
	return ""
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
