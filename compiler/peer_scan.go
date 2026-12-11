package compiler

import (
	"bytes"
	"go/ast"
	goparser "go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

func defaultGXTypeImports(imps []ImportDecl) map[string]string {
	m := map[string]string{
		"schema":   "github.com/gradii/gx/schema",
		"style":    "github.com/gradii/gx/style",
		"anim":     "github.com/gradii/gx/anim",
		"richtext": "github.com/gradii/gx/richtext",
		"runtime":  gxRuntimeImportPath,
	}
	for _, imp := range imps {
		alias := imp.Alias
		if alias == "_" || alias == "." {
			continue
		}
		if alias == "" {
			alias = lastImportSegment(imp.Path)
		}
		if alias != "" {
			m[alias] = imp.Path
		}
	}
	return m
}

func lastImportSegment(importPath string) string {
	if slash := strings.LastIndexByte(importPath, '/'); slash >= 0 {
		return importPath[slash+1:]
	}
	return importPath
}

type parsedGoPeerFile struct {
	astFile     *ast.File
	rtAlias     string
	typeImports map[string]string
}

// scanGoPeerComponents scans hand-written *.go files in dir (skipping *_gx.go and *_test.go)
// using Go's standard library go/parser (0 third-party dependencies) to extract ComponentSig
// metadata (In[T], Model[T], Out[E], Action, View, scoped View slots, and plain fields).
func scanGoPeerComponents(dir string, peers map[string]ComponentSig) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	var files []parsedGoPeerFile
	hasMountMethod := make(map[string]bool)

	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") ||
			strings.HasSuffix(name, "_gx.go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		af, err := goparser.ParseFile(fset, fullPath, nil, 0)
		if err != nil {
			// Ignore incomplete hand-written files during scaffolding; go build reports Go errors.
			continue
		}
		rtAlias := "runtime"
		typeImps := defaultGXTypeImports(nil)
		for _, imp := range af.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			var alias string
			if imp.Name != nil {
				alias = imp.Name.Name
			} else {
				alias = lastImportSegment(p)
			}
			if alias == "_" || alias == "." {
				continue
			}
			typeImps[alias] = p
			if p == gxRuntimeImportPath {
				rtAlias = alias
			}
		}

		for _, decl := range af.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Name.Name != "Mount" || len(fd.Recv.List) == 0 {
				continue
			}
			if isMountAssemblerSig(fd.Type, rtAlias) {
				if recvName := extractReceiverBaseName(fd.Recv.List[0].Type); recvName != "" {
					hasMountMethod[recvName] = true
				}
			}
		}
		files = append(files, parsedGoPeerFile{
			astFile:     af,
			rtAlias:     rtAlias,
			typeImports: typeImps,
		})
	}

	for _, pf := range files {
		for _, decl := range pf.astFile.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				compName := ts.Name.Name
				if _, existsFromGX := peers[compName]; existsFromGX {
					continue
				}
				sig, isComp := extractGoStructComponentSig(fset, compName, ts.TypeParams, st, pf.rtAlias, pf.typeImports, hasMountMethod[compName])
				if isComp {
					peers[compName] = sig
				}
			}
		}
	}

	// Enrich known .gx components in peers with companion state fields, receiver method
	// return types, and package-level helper return types for @let type inference.
	stateOwner := make(map[string]string, len(peers))
	for compName := range peers {
		stateOwner[lowerFirst(compName)+"State"] = compName
	}
	pkgFuncs := make(map[string]string)
	pkgFuncImps := make(map[string]string)
	pkgSymbols := make(map[string]bool)
	pkgInterfaces := make(map[string]bool)

	for _, pf := range files {
		for _, decl := range pf.astFile.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok == token.VAR || d.Tok == token.CONST {
					for _, spec := range d.Specs {
						if vs, ok := spec.(*ast.ValueSpec); ok {
							for _, n := range vs.Names {
								pkgSymbols[n.Name] = true
							}
						}
					}
					continue
				}
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					pkgSymbols[ts.Name.Name] = true
					if _, isIface := ts.Type.(*ast.InterfaceType); isIface {
						pkgInterfaces[ts.Name.Name] = true
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok || st.Fields == nil {
						continue
					}
					ownerName, isState := stateOwner[ts.Name.Name]
					if !isState {
						continue
					}
					sig := peers[ownerName]
					if sig.FieldTypes == nil {
						sig.FieldTypes = make(map[string]string)
					}
					if sig.TypeImports == nil {
						sig.TypeImports = make(map[string]string)
					}
					for k, v := range pf.typeImports {
						if _, exists := sig.TypeImports[k]; !exists {
							sig.TypeImports[k] = v
						}
					}
					for _, f := range st.Fields.List {
						ft := formatGoTypeAST(fset, f.Type)
						for _, n := range f.Names {
							sig.FieldTypes[n.Name] = ft
						}
					}
					peers[ownerName] = sig
				}

			case *ast.FuncDecl:
				if d.Recv == nil || len(d.Recv.List) == 0 {
					pkgSymbols[d.Name.Name] = true
				} else {
					recvBase := extractReceiverBaseName(d.Recv.List[0].Type)
					ownerName := recvBase
					if mapped, isState := stateOwner[recvBase]; isState {
						ownerName = mapped
					}
					if sig, exists := peers[ownerName]; exists {
						if sig.KnownMethods == nil {
							sig.KnownMethods = make(map[string]bool)
						}
						sig.KnownMethods[d.Name.Name] = true
						peers[ownerName] = sig
					}
				}
				retType, ok := singleReturnTypeAST(fset, d.Type)
				if !ok {
					continue
				}
				if d.Recv == nil || len(d.Recv.List) == 0 {
					pkgFuncs[d.Name.Name] = retType
					for k, v := range pf.typeImports {
						if _, exists := pkgFuncImps[k]; !exists {
							pkgFuncImps[k] = v
						}
					}
					continue
				}
				recvBase := extractReceiverBaseName(d.Recv.List[0].Type)
				ownerName := recvBase
				if mapped, isState := stateOwner[recvBase]; isState {
					ownerName = mapped
				}
				sig, exists := peers[ownerName]
				if !exists {
					continue
				}
				if sig.MethodReturns == nil {
					sig.MethodReturns = make(map[string]string)
				}
				if sig.TypeImports == nil {
					sig.TypeImports = make(map[string]string)
				}
				for k, v := range pf.typeImports {
					if _, has := sig.TypeImports[k]; !has {
						sig.TypeImports[k] = v
					}
				}
				sig.MethodReturns[d.Name.Name] = retType
				peers[ownerName] = sig
			}
		}
	}

	if len(pkgFuncs) > 0 || len(pkgSymbols) > 0 || len(pkgInterfaces) > 0 {
		for compName, sig := range peers {
			if len(pkgInterfaces) > 0 {
				if sig.KnownInterfaces == nil {
					sig.KnownInterfaces = make(map[string]bool, len(pkgInterfaces))
				}
				for iface := range pkgInterfaces {
					sig.KnownInterfaces[iface] = true
				}
			}
			if len(pkgSymbols) > 0 {
				if sig.KnownPkgSymbols == nil {
					sig.KnownPkgSymbols = make(map[string]bool, len(pkgSymbols))
				}
				for sym := range pkgSymbols {
					sig.KnownPkgSymbols[sym] = true
				}
			}
			if len(pkgFuncs) > 0 {
				if sig.PkgFuncReturns == nil {
					sig.PkgFuncReturns = make(map[string]string, len(pkgFuncs))
				}
				for fn, rt := range pkgFuncs {
					sig.PkgFuncReturns[fn] = rt
				}
				if sig.TypeImports == nil {
					sig.TypeImports = make(map[string]string)
				}
				for k, v := range pkgFuncImps {
					if _, has := sig.TypeImports[k]; !has {
						sig.TypeImports[k] = v
					}
				}
			}
			peers[compName] = sig
		}
	}
	return nil
}

func singleReturnTypeAST(fset *token.FileSet, ft *ast.FuncType) (string, bool) {
	if ft == nil || ft.Results == nil || len(ft.Results.List) != 1 {
		return "", false
	}
	res := ft.Results.List[0]
	if len(res.Names) > 1 {
		return "", false
	}
	return formatGoTypeAST(fset, res.Type), true
}

func isMountAssemblerSig(ft *ast.FuncType, rtAlias string) bool {
	if ft == nil || ft.Params == nil || len(ft.Params.List) != 1 {
		return false
	}
	if ft.Results != nil && len(ft.Results.List) != 0 {
		return false
	}
	star, ok := ft.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	return isRuntimeSel(star.X, rtAlias, "Assembler")
}

func extractReceiverBaseName(expr ast.Expr) string {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	case *ast.IndexListExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

func isRuntimeSel(expr ast.Expr, rtAlias, selName string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != selName {
		return false
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	return ok && pkgIdent.Name == rtAlias
}

func extractGoStructComponentSig(
	fset *token.FileSet,
	compName string,
	tparams *ast.FieldList,
	st *ast.StructType,
	rtAlias string,
	typeImports map[string]string,
	hasMount bool,
) (ComponentSig, bool) {
	var typeParamNames []string
	if tparams != nil {
		for _, f := range tparams.List {
			for _, n := range f.Names {
				typeParamNames = append(typeParamNames, n.Name)
			}
		}
	}

	params := make(map[string]ParamDecl)
	hasMods := false
	hasEmbedded := false
	if st.Fields != nil {
		for _, f := range st.Fields.List {
			if len(f.Names) == 0 {
				hasEmbedded = true
				continue
			}
			if isRuntimeSel(f.Type, rtAlias, "Mods") {
				for _, n := range f.Names {
					if n.Name == "Mods" {
						hasMods = true
					}
				}
				continue
			}
			pd, ok := classifyGoComponentFieldType(fset, f.Type, rtAlias)
			if !ok {
				continue
			}
			for _, n := range f.Names {
				if !ast.IsExported(n.Name) {
					continue
				}
				fp := pd
				fp.Name = n.Name
				params[n.Name] = fp
			}
		}
	}

	if !hasMount {
		return ComponentSig{}, false
	}
	rk := RootUnknown
	if hasMods {
		rk = RootSingleWidget
	}
	cpImports := make(map[string]string, len(typeImports))
	for k, v := range typeImports {
		cpImports[k] = v
	}
	return ComponentSig{
		Name:              compName,
		TypeParamNames:    typeParamNames,
		Params:            params,
		TypeImports:       cpImports,
		RootKind:          rk,
		HasEmbeddedFields: hasEmbedded,
	}, true
}

func classifyGoComponentFieldType(fset *token.FileSet, expr ast.Expr, rtAlias string) (ParamDecl, bool) {
	// <rt>.In[T], <rt>.Model[T], <rt>.Out[E]
	if idx, ok := expr.(*ast.IndexExpr); ok {
		switch {
		case isRuntimeSel(idx.X, rtAlias, "In"):
			return ParamDecl{Kind: ParamIn, TypeExpr: formatGoTypeAST(fset, idx.Index)}, true
		case isRuntimeSel(idx.X, rtAlias, "Model"):
			return ParamDecl{Kind: ParamModel, TypeExpr: formatGoTypeAST(fset, idx.Index)}, true
		case isRuntimeSel(idx.X, rtAlias, "Out"):
			return ParamDecl{Kind: ParamOut, OutArgType: formatGoTypeAST(fset, idx.Index)}, true
		}
	}
	// <rt>.Action, <rt>.View
	if isRuntimeSel(expr, rtAlias, "Action") {
		return ParamDecl{Kind: ParamOut}, true
	}
	if isRuntimeSel(expr, rtAlias, "View") {
		return ParamDecl{Kind: ParamSlot}, true
	}
	// Scoped slot: func(arg ArgType) <rt>.View (1 parameter returning <rt>.View)
	if ft, ok := expr.(*ast.FuncType); ok {
		if ft.Results != nil && len(ft.Results.List) == 1 && isRuntimeSel(ft.Results.List[0].Type, rtAlias, "View") {
			paramCount := 0
			var singleParamType ast.Expr
			if ft.Params != nil {
				for _, pf := range ft.Params.List {
					n := len(pf.Names)
					if n == 0 {
						n = 1
					}
					paramCount += n
					singleParamType = pf.Type
				}
			}
			if paramCount == 1 && singleParamType != nil {
				return ParamDecl{Kind: ParamSlot, SlotArgType: formatGoTypeAST(fset, singleParamType)}, true
			}
		}
	}
	return ParamDecl{Kind: ParamRawField, TypeExpr: formatGoTypeAST(fset, expr)}, true
}

// formatGoTypeAST renders a Go type AST into canonical source form, stripping parameter
// names inside func(...) signatures so every identifier in the result is strictly a type
// or package name.
func formatGoTypeAST(fset *token.FileSet, expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return formatGoTypeAST(fset, e.X) + "." + e.Sel.Name
	case *ast.StarExpr:
		return "*" + formatGoTypeAST(fset, e.X)
	case *ast.ArrayType:
		if e.Len == nil {
			return "[]" + formatGoTypeAST(fset, e.Elt)
		}
	case *ast.MapType:
		return "map[" + formatGoTypeAST(fset, e.Key) + "]" + formatGoTypeAST(fset, e.Value)
	case *ast.IndexExpr:
		return formatGoTypeAST(fset, e.X) + "[" + formatGoTypeAST(fset, e.Index) + "]"
	case *ast.IndexListExpr:
		parts := make([]string, 0, len(e.Indices))
		for _, ix := range e.Indices {
			parts = append(parts, formatGoTypeAST(fset, ix))
		}
		return formatGoTypeAST(fset, e.X) + "[" + strings.Join(parts, ", ") + "]"
	case *ast.InterfaceType:
		if e.Methods == nil || len(e.Methods.List) == 0 {
			return "any"
		}
	case *ast.FuncType:
		var params []string
		if e.Params != nil {
			for _, pf := range e.Params.List {
				ts := formatGoTypeAST(fset, pf.Type)
				n := len(pf.Names)
				if n == 0 {
					n = 1
				}
				for i := 0; i < n; i++ {
					params = append(params, ts)
				}
			}
		}
		var results []string
		if e.Results != nil {
			for _, rf := range e.Results.List {
				ts := formatGoTypeAST(fset, rf.Type)
				n := len(rf.Names)
				if n == 0 {
					n = 1
				}
				for i := 0; i < n; i++ {
					results = append(results, ts)
				}
			}
		}
		sig := "func(" + strings.Join(params, ", ") + ")"
		if len(results) == 1 {
			return sig + " " + results[0]
		}
		if len(results) > 1 {
			return sig + " (" + strings.Join(results, ", ") + ")"
		}
		return sig
	}
	var buf bytes.Buffer
	_ = printer.Fprint(&buf, fset, expr)
	return buf.String()
}

type modVerRef struct {
	modPath string
	version string
}

type goModInfo struct {
	dir         string
	modulePath  string
	replaces    map[string]string    // module prefix -> absolute local directory
	modReplaces map[string]modVerRef // module prefix -> replaced (module, version) in GOMODCACHE
	requires    map[string]string    // module prefix -> version (e.g. "v0.3.1")
}

type goWorkInfo struct {
	dir         string
	useMods     map[string]string    // modulePath -> absolute local directory
	replaces    map[string]string    // module prefix -> absolute local directory
	modReplaces map[string]modVerRef // module prefix -> replaced (module, version)
}

func findNearestGoWork(startDir string) (goWorkInfo, bool) {
	if gw := strings.TrimSpace(os.Getenv("GOWORK")); gw != "" {
		if gw == "off" {
			return goWorkInfo{}, false
		}
		if raw, err := os.ReadFile(gw); err == nil {
			return parseGoWorkMinimal(filepath.Dir(gw), string(raw)), true
		}
		return goWorkInfo{}, false
	}
	cur, err := filepath.Abs(startDir)
	if err != nil {
		return goWorkInfo{}, false
	}
	for {
		workFile := filepath.Join(cur, "go.work")
		if raw, err := os.ReadFile(workFile); err == nil {
			return parseGoWorkMinimal(cur, string(raw)), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return goWorkInfo{}, false
		}
		cur = parent
	}
}

func parseGoWorkMinimal(workDir, content string) goWorkInfo {
	info := goWorkInfo{
		dir:         workDir,
		useMods:     make(map[string]string),
		replaces:    make(map[string]string),
		modReplaces: make(map[string]modVerRef),
	}
	mode := "" // "", "use", "replace"
	addUseDir := func(rel string) {
		rel = strings.Trim(strings.TrimSpace(rel), `"`)
		if rel == "" {
			return
		}
		absUse := rel
		if !filepath.IsAbs(absUse) {
			absUse = filepath.Clean(filepath.Join(workDir, rel))
		}
		if rawMod, err := os.ReadFile(filepath.Join(absUse, "go.mod")); err == nil {
			m := parseGoModMinimal(absUse, string(rawMod))
			if m.modulePath != "" {
				info.useMods[m.modulePath] = absUse
			}
		}
	}
	for _, line := range strings.Split(content, "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if mode != "" {
			if line == ")" {
				mode = ""
				continue
			}
			if mode == "use" {
				addUseDir(line)
			} else if mode == "replace" {
				parseGoModReplaceLine(workDir, line, info.replaces, info.modReplaces)
			}
			continue
		}
		switch {
		case line == "use (" || strings.HasPrefix(line, "use ("):
			mode = "use"
		case strings.HasPrefix(line, "use "):
			addUseDir(strings.TrimPrefix(line, "use "))
		case line == "replace (" || strings.HasPrefix(line, "replace ("):
			mode = "replace"
		case strings.HasPrefix(line, "replace "):
			parseGoModReplaceLine(workDir, strings.TrimSpace(strings.TrimPrefix(line, "replace ")), info.replaces, info.modReplaces)
		}
	}
	return info
}

func findNearestGoMod(startDir string) (goModInfo, bool) {
	cur, err := filepath.Abs(startDir)
	if err != nil {
		return goModInfo{}, false
	}
	for {
		modFile := filepath.Join(cur, "go.mod")
		if raw, err := os.ReadFile(modFile); err == nil {
			return parseGoModMinimal(cur, string(raw)), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return goModInfo{}, false
		}
		cur = parent
	}
}

func parseGoModMinimal(modDir, content string) goModInfo {
	info := goModInfo{
		dir:         modDir,
		replaces:    make(map[string]string),
		modReplaces: make(map[string]modVerRef),
		requires:    make(map[string]string),
	}
	mode := "" // "", "replace", "require"
	parseReqLine := func(body string) {
		fields := strings.Fields(body)
		if len(fields) >= 2 {
			info.requires[strings.Trim(fields[0], `"`)] = fields[1]
		}
	}
	for _, line := range strings.Split(content, "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if mode != "" {
			if line == ")" {
				mode = ""
				continue
			}
			if mode == "replace" {
				parseGoModReplaceLine(modDir, line, info.replaces, info.modReplaces)
			} else if mode == "require" {
				parseReqLine(line)
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "module "):
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				info.modulePath = strings.Trim(fields[1], `"`)
			}
		case line == "replace (" || strings.HasPrefix(line, "replace ("):
			mode = "replace"
		case strings.HasPrefix(line, "replace "):
			parseGoModReplaceLine(modDir, strings.TrimSpace(strings.TrimPrefix(line, "replace ")), info.replaces, info.modReplaces)
		case line == "require (" || strings.HasPrefix(line, "require ("):
			mode = "require"
		case strings.HasPrefix(line, "require "):
			parseReqLine(strings.TrimSpace(strings.TrimPrefix(line, "require ")))
		}
	}
	return info
}

func parseGoModReplaceLine(baseDir, body string, localOut map[string]string, modVerOut map[string]modVerRef) {
	arrow := strings.Index(body, "=>")
	if arrow < 0 {
		return
	}
	leftFields := strings.Fields(body[:arrow])
	rightFields := strings.Fields(body[arrow+2:])
	if len(leftFields) == 0 || len(rightFields) == 0 {
		return
	}
	oldMod := strings.Trim(leftFields[0], `"`)
	target := strings.Trim(rightFields[0], `"`)
	if len(rightFields) >= 2 && !strings.HasPrefix(target, ".") && !filepath.IsAbs(target) {
		if modVerOut != nil {
			modVerOut[oldMod] = modVerRef{modPath: target, version: rightFields[1]}
		}
		return
	}
	var absTarget string
	if filepath.IsAbs(target) {
		absTarget = target
	} else {
		absTarget = filepath.Clean(filepath.Join(baseDir, target))
	}
	if st, err := os.Stat(absTarget); err == nil && st.IsDir() {
		localOut[oldMod] = absTarget
	}
}

func resolveGoModCacheDir() string {
	if c := strings.TrimSpace(os.Getenv("GOMODCACHE")); c != "" {
		return c
	}
	if gp := strings.TrimSpace(os.Getenv("GOPATH")); gp != "" {
		parts := filepath.SplitList(gp)
		if len(parts) > 0 && parts[0] != "" {
			return filepath.Join(parts[0], "pkg", "mod")
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "go", "pkg", "mod")
	}
	return ""
}

// escapeGoModCacheElem implements Go's module cache case-encoding rule ('A'..'Z' -> '!a'..'z').
func escapeGoModCacheElem(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 'A' && ch <= 'Z' {
			b.WriteByte('!')
			b.WriteByte(ch + ('a' - 'A'))
		} else {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func matchLongestPrefixDir(importPath string, table map[string]string) (string, bool) {
	bestPrefix := ""
	bestDir := ""
	for prefix, localRoot := range table {
		if (importPath == prefix || strings.HasPrefix(importPath, prefix+"/")) && len(prefix) > len(bestPrefix) {
			bestPrefix = prefix
			bestDir = localRoot
		}
	}
	if bestPrefix == "" {
		return "", false
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(importPath, bestPrefix), "/")
	candidate := filepath.Join(bestDir, filepath.FromSlash(rel))
	if st, err := os.Stat(candidate); err == nil && st.IsDir() {
		return candidate, true
	}
	return "", false
}

func resolveLocalImportDir(fromDir, importPath string) (string, bool) {
	if fromDir == "" || importPath == "" {
		return "", false
	}
	work, hasWork := findNearestGoWork(fromDir)
	if hasWork {
		if dir, ok := matchLongestPrefixDir(importPath, work.replaces); ok {
			return dir, true
		}
		if dir, ok := matchLongestPrefixDir(importPath, work.useMods); ok {
			return dir, true
		}
	}

	mod, hasMod := findNearestGoMod(fromDir)
	if !hasMod {
		return "", false
	}
	// 1. Local directory replace in go.mod.
	if dir, ok := matchLongestPrefixDir(importPath, mod.replaces); ok {
		return dir, true
	}
	// 2. Subpackage of the current module.
	if mod.modulePath != "" && (importPath == mod.modulePath || strings.HasPrefix(importPath, mod.modulePath+"/")) {
		rel := strings.TrimPrefix(strings.TrimPrefix(importPath, mod.modulePath), "/")
		candidate := filepath.Join(mod.dir, filepath.FromSlash(rel))
		if st, err := os.Stat(candidate); err == nil && st.IsDir() {
			return candidate, true
		}
	}
	// 3. O(1) lookup in $GOMODCACHE (<escapedMod>@<escapedVer>/<subpkg>) from go.mod `require`.
	bestReq := ""
	bestVer := ""
	for reqMod, reqVer := range mod.requires {
		if (importPath == reqMod || strings.HasPrefix(importPath, reqMod+"/")) && len(reqMod) > len(bestReq) {
			bestReq = reqMod
			bestVer = reqVer
		}
	}
	if bestReq != "" {
		modCache := resolveGoModCacheDir()
		if modCache != "" {
			rel := strings.TrimPrefix(strings.TrimPrefix(importPath, bestReq), "/")
			targetMod, targetVer := bestReq, bestVer
			if hasWork {
				if mv, ok := work.modReplaces[bestReq]; ok {
					targetMod, targetVer = mv.modPath, mv.version
				}
			}
			if mv, ok := mod.modReplaces[bestReq]; ok {
				targetMod, targetVer = mv.modPath, mv.version
			}
			modElem := filepath.FromSlash(escapeGoModCacheElem(targetMod)) + "@" + escapeGoModCacheElem(targetVer)
			candidate := filepath.Join(modCache, modElem, filepath.FromSlash(rel))
			if st, err := os.Stat(candidate); err == nil && st.IsDir() {
				return candidate, true
			}
		}
	}
	return "", false
}

func resolveImportedPeers(fromDir string, imps []ImportDecl, cat *Catalog, peers map[string]ComponentSig) {
	if fromDir == "" {
		return
	}
	dirCache := make(map[string]map[string]ComponentSig)
	for _, imp := range imps {
		if imp.Alias == "_" || imp.Alias == "." || imp.Path == gxRuntimeImportPath {
			continue
		}
		localDir, ok := resolveLocalImportDir(fromDir, imp.Path)
		if !ok {
			continue
		}
		pkgPeers, cached := dirCache[localDir]
		if !cached {
			var err error
			pkgPeers, err = IndexDirectoryPeers(localDir, cat)
			if err != nil {
				continue
			}
			dirCache[localDir] = pkgPeers
		}
		alias := imp.Alias
		if alias == "" {
			alias = lastImportSegment(imp.Path)
		}
		if alias == "" {
			continue
		}
		for name, sig := range pkgPeers {
			if !ast.IsExported(name) {
				continue
			}
			qName := alias + "." + name
			if _, exists := peers[qName]; exists {
				continue
			}
			sig.PkgQualifier = alias
			peers[qName] = sig
		}
	}
}

func isGoPredeclaredOrTypeKeyword(ident string) bool {
	switch ident {
	case "bool", "byte", "complex64", "complex128", "error",
		"float32", "float64", "int", "int8", "int16", "int32", "int64",
		"rune", "string", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"any", "comparable",
		"map", "chan", "func", "struct", "interface":
		return true
	default:
		return false
	}
}

func (gc *genCtx) resolveCallerPkgAlias(defaultAlias, importPath string) string {
	if importPath == "" {
		return defaultAlias
	}
	for _, imp := range gc.file.Imports {
		if imp.Path == importPath && imp.Alias != "_" && imp.Alias != "." {
			if imp.Alias != "" {
				return imp.Alias
			}
			return lastImportSegment(imp.Path)
		}
	}
	gc.recordPkgImport(importPath)
	return defaultAlias
}

// resolvePeerPropType qualifies a parameter/field type from peerSig into the current
// generated file's scope (handling cross-package types, imported package types like
// schema.TreeSpec / richtext.Doc, and generic type parameter substitution).
// Returns ("", false) if the type references an unexported cross-package type or an
// uninstantiated generic type parameter.
func (gc *genCtx) resolvePeerPropType(rawType string, peerSig ComponentSig, callTypeArgs string) (string, bool) {
	rawType = strings.TrimSpace(rawType)
	if rawType == "" {
		return "", false
	}
	isTypeParam := make(map[string]bool, len(peerSig.TypeParamNames))
	for _, tp := range peerSig.TypeParamNames {
		isTypeParam[tp] = true
	}

	var out strings.Builder
	i := 0
	for i < len(rawType) {
		if isIdentChar(rawType[i]) && !(rawType[i] >= '0' && rawType[i] <= '9') {
			start := i
			for i < len(rawType) && isIdentChar(rawType[i]) {
				i++
			}
			ident := rawType[start:i]

			// Preceded by '.' -> selector member (e.g. TreeSpec in schema.TreeSpec)
			if start > 0 && rawType[start-1] == '.' {
				if len(ident) > 0 && !unicode.IsUpper([]rune(ident)[0]) {
					return "", false
				}
				out.WriteString(ident)
				continue
			}

			// Followed by '.' -> package qualifier (e.g. schema in schema.TreeSpec)
			if i < len(rawType) && rawType[i] == '.' {
				impPath := peerSig.TypeImports[ident]
				if impPath == "" {
					impPath = defaultGXTypeImports(nil)[ident]
				}
				out.WriteString(gc.resolveCallerPkgAlias(ident, impPath))
				continue
			}

			if isGoPredeclaredOrTypeKeyword(ident) {
				out.WriteString(ident)
				continue
			}
			if isTypeParam[ident] {
				if strings.TrimSpace(callTypeArgs) == "" {
					return "", false
				}
				out.WriteString(ident)
				continue
			}
			if peerSig.PkgQualifier != "" {
				if len(ident) > 0 && !unicode.IsUpper([]rune(ident)[0]) {
					return "", false
				}
				out.WriteString(peerSig.PkgQualifier)
				out.WriteByte('.')
				out.WriteString(ident)
				continue
			}
			out.WriteString(ident)
			continue
		}
		out.WriteByte(rawType[i])
		i++
	}

	resolved := out.String()
	if len(peerSig.TypeParamNames) > 0 {
		resolved = substituteTypeParams(resolved, peerSig.TypeParamNames, callTypeArgs)
	}
	return resolved, true
}
