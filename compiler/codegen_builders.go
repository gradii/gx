package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strings"
)

func resolveSignalsImportAlias(imps []ImportDecl) (sigAlias string, sigImportLine string) {
	hasCollision := false
	for _, imp := range imps {
		if imp.Path == gxSignalsImportPath {
			if imp.Alias != "" && imp.Alias != "_" && imp.Alias != "." {
				return imp.Alias, fmt.Sprintf("\t%s %q\n", imp.Alias, gxSignalsImportPath)
			}
			return "signals", fmt.Sprintf("\t%q\n", gxSignalsImportPath)
		}
		localName := imp.Alias
		if localName == "" {
			localName = lastImportSegment(imp.Path)
		}
		if localName == "signals" {
			hasCollision = true
		}
	}
	if hasCollision {
		return "_gxsignals", fmt.Sprintf("\t_gxsignals %q\n", gxSignalsImportPath)
	}
	return "signals", fmt.Sprintf("\t%q\n", gxSignalsImportPath)
}

func (gc *genCtx) hasUserStyleAliasCollision() bool {
	for _, imp := range gc.file.Imports {
		if imp.Path == "github.com/gradii/gx/style" {
			if imp.Alias != "" && imp.Alias != "style" {
				return true
			}
			continue
		}
		localName := imp.Alias
		if localName == "" {
			localName = lastImportSegment(imp.Path)
		}
		if localName == "style" {
			return true
		}
	}
	return false
}

// emitComponentBuilders generates fixed-prefix With<Prop>, With<Out>, With<Slot>,
// WithClass, and WithTestID fluent builders on a .gx component struct.
func (gc *genCtx) emitComponentBuilders() string {
	c := gc.comp
	rt := gc.rtPkg
	selfSig := gc.peers[c.Name]

	used := map[string]bool{
		"WithMods": true,
		"Mount":    true,
		"Mods":     true,
	}
	if c.HasState {
		used["Init"] = true
		used[lowerFirst(c.Name)+"State"] = true
	}
	for _, p := range c.Params {
		used[p.Name] = true
	}
	for mName := range selfSig.KnownMethods {
		used[mName] = true
	}
	for mName := range selfSig.MethodReturns {
		used[mName] = true
	}
	for fName := range selfSig.FieldTypes {
		used[fName] = true
	}

	var b bytes.Buffer
	compInst := c.Name + c.TypeArgs

	for _, p := range c.Params {
		mName := "With" + p.Name
		if used[mName] {
			continue
		}
		used[mName] = true

		switch p.Kind {
		case ParamIn:
			gc.emitParamInBuilder(&b, compInst, mName, p, selfSig)
		case ParamModel:
			fmt.Fprintf(&b, "func (_v %s) %s[_gxM %s.ModelVal[%s]](m _gxM) %s {\n\t_v.%s = %s.ToModelVal[%s](m)\n\treturn _v\n}\n\n",
				compInst, mName, rt, p.TypeExpr, compInst, p.Name, rt, p.TypeExpr)
		case ParamOut:
			if p.OutArgType == "" {
				fmt.Fprintf(&b, "func (_v %s) %s(fn %s.Action) %s {\n\t_v.%s = fn\n\treturn _v\n}\n\n",
					compInst, mName, rt, compInst, p.Name)
			} else {
				fmt.Fprintf(&b, "func (_v %s) %s(fn %s.Out[%s]) %s {\n\t_v.%s = fn\n\treturn _v\n}\n\n",
					compInst, mName, rt, p.OutArgType, compInst, p.Name)
			}
		case ParamSlot:
			if p.SlotArgType == "" {
				fmt.Fprintf(&b, "func (_v %s) %s(views ...%s.View) %s {\n\t_v.%s = %s.Fragment(views...)\n\treturn _v\n}\n\n",
					compInst, mName, rt, compInst, p.Name, rt)
			} else {
				fmt.Fprintf(&b, "func (_v %s) %s(fn func(%s) %s.View) %s {\n\t_v.%s = fn\n\treturn _v\n}\n\n",
					compInst, mName, p.SlotArgType, rt, compInst, p.Name)
			}
		}
	}

	if !used["WithClass"] && selfSig.RootKind != RootMultiFragment && !gc.hasUserStyleAliasCollision() {
		used["WithClass"] = true
		gc.needsStyle = true
		fmt.Fprintf(&b, "func (_v %s) WithClass(cls ...*style.Class) %s {\n\t_v.Mods = _v.Mods.Merge(%s.Mods{Classes: cls})\n\treturn _v\n}\n\n",
			compInst, compInst, rt)
	}
	if !used["WithTestID"] {
		used["WithTestID"] = true
		fmt.Fprintf(&b, "func (_v %s) WithTestID(id string) %s {\n\t_v.Mods.TestID = id\n\treturn _v\n}\n\n",
			compInst, compInst)
	}

	return b.String()
}

func (gc *genCtx) emitParamInBuilder(b *bytes.Buffer, compInst, mName string, p ParamDecl, selfSig ComponentSig) {
	rt := gc.rtPkg
	tExpr := strings.TrimSpace(p.TypeExpr)

	type stdUnionSpec struct {
		constraint string
		converter  string
	}
	stdMap := map[string]stdUnionSpec{
		"string":       {rt + ".StringVal", rt + ".ToInString"},
		"bool":         {rt + ".BoolVal", rt + ".ToInBool"},
		"int":          {rt + ".IntVal", rt + ".ToInInt"},
		"uint":         {rt + ".UintVal", rt + ".ToInUint"},
		"float64":      {rt + ".FloatVal", rt + ".ToInFloat"},
		"float32":      {rt + ".Float32Val", rt + ".ToInFloat32"},
		"style.RGBA":   {rt + ".ColorVal", rt + ".ToInColor"},
		"style.Vec2":   {rt + ".Vec2Val", rt + ".ToInVec2"},
		"style.Insets": {rt + ".InsetsVal", rt + ".ToInInsets"},
	}
	if spec, ok := stdMap[tExpr]; ok {
		fmt.Fprintf(b, "func (_v %s) %s[_gxV %s](v _gxV) %s {\n\t_v.%s = %s(v)\n\treturn _v\n}\n\n",
			compInst, mName, spec.constraint, compInst, p.Name, spec.converter)
		return
	}

	if elemType, ok := parseSliceElemType(tExpr); ok {
		fmt.Fprintf(b, "func (_v %s) %s[_gxV %s.SliceVal[%s]](v _gxV) %s {\n\t_v.%s = %s.ToInSlice[%s](v)\n\treturn _v\n}\n\n",
			compInst, mName, rt, elemType, compInst, p.Name, rt, elemType)
		return
	}

	if gc.cannotEmbedInTypeUnion(tExpr, selfSig) {
		fmt.Fprintf(b, "func (_v %s) %s(v %s.In[%s]) %s {\n\t_v.%s = v\n\treturn _v\n}\n\n",
			compInst, mName, rt, tExpr, compInst, p.Name)
		return
	}

	gc.needsSignals = true
	sigPkg := gc.signalsPkg
	valName := fmt.Sprintf("_gxVal_%s_%s", gc.comp.Name, sanitizeIdent(p.Name))
	fmt.Fprintf(&gc.extraDecls, "type %s%s interface {\n\t%s | func() %s |\n\t\t*%s.Signal[%s] | *%s.Computed[%s] |\n\t\t*%s.LinkedSignal[%s] | %s.ReadonlySignal[%s] |\n\t\t%s.In[%s]\n}\n\n",
		valName, gc.comp.TypeParams,
		tExpr, tExpr,
		sigPkg, tExpr, sigPkg, tExpr,
		sigPkg, tExpr, sigPkg, tExpr,
		rt, tExpr)
	fmt.Fprintf(b, "func (_v %s) %s[_gxV %s%s](v _gxV) %s {\n\t_v.%s = %s.ToIn[%s](v)\n\treturn _v\n}\n\n",
		compInst, mName, valName, gc.comp.TypeArgs, compInst, p.Name, rt, tExpr)
}

func parseGoTypeExpr(tExpr string) (ast.Expr, *token.FileSet, string) {
	src := "package p\ntype _ = " + tExpr
	fset := token.NewFileSet()
	af, err := goparser.ParseFile(fset, "", src, 0)
	if err != nil || len(af.Decls) != 1 {
		return nil, nil, ""
	}
	gd, ok := af.Decls[0].(*ast.GenDecl)
	if !ok || len(gd.Specs) != 1 {
		return nil, nil, ""
	}
	ts, ok := gd.Specs[0].(*ast.TypeSpec)
	if !ok {
		return nil, nil, ""
	}
	return unwrapGoParens(ts.Type), fset, src
}

func parseSliceElemType(tExpr string) (string, bool) {
	typ, fset, src := parseGoTypeExpr(tExpr)
	at, ok := typ.(*ast.ArrayType)
	if !ok || at.Len != nil {
		return "", false
	}
	s := fset.Position(at.Elt.Pos()).Offset
	e := fset.Position(at.Elt.End()).Offset
	if s < 0 || e > len(src) || s >= e {
		return "", false
	}
	elem := strings.TrimSpace(src[s:e])
	return elem, elem != ""
}

// cannotEmbedInTypeUnion reports whether tExpr is a naked type parameter or an interface
// type (which Go forbids as a term inside a multi-term type union).
func (gc *genCtx) cannotEmbedInTypeUnion(tExpr string, selfSig ComponentSig) bool {
	tExpr = strings.TrimSpace(tExpr)
	if tExpr == "" {
		return true
	}
	typ, _, _ := parseGoTypeExpr(tExpr)
	if typ == nil {
		return true
	}
	switch typ.(type) {
	case *ast.InterfaceType:
		return true
	case *ast.StarExpr, *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.StructType:
		return false
	}

	// Unwrap generic instantiation arguments `Pkg.Foo[Bar]` -> `Pkg.Foo`.
	switch ix := typ.(type) {
	case *ast.IndexExpr:
		typ = ix.X
	case *ast.IndexListExpr:
		typ = ix.X
	}

	var pkgAlias, typeName, base string
	switch t := typ.(type) {
	case *ast.Ident:
		typeName = t.Name
		base = typeName
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		if !ok {
			return false
		}
		pkgAlias = id.Name
		typeName = t.Sel.Name
		base = pkgAlias + "." + typeName
	default:
		return false
	}

	if pkgAlias == "" {
		if typeName == "any" || typeName == "error" || typeName == "comparable" {
			return true
		}
		for _, tp := range selfSig.TypeParamNames {
			if typeName == tp {
				return true
			}
		}
		if isGoPredeclaredOrTypeKeyword(typeName) {
			return false
		}
		return selfSig.KnownInterfaces[typeName]
	}

	// Known gx interfaces across runtime, portal, and richtext.
	rtPrefix := gc.rtPkg + "."
	ptlPrefix := gc.portalPkg + "."
	switch base {
	case rtPrefix + "View", rtPrefix + "NodeHandle", rtPrefix + "Focusable",
		rtPrefix + "Scrollable", rtPrefix + "Measurable", rtPrefix + "ControlHandle",
		rtPrefix + "Host", rtPrefix + "Getter", rtPrefix + "ReadWriter",
		"runtime.View", "runtime.NodeHandle", "runtime.Focusable",
		"runtime.Scrollable", "runtime.Measurable", "runtime.ControlHandle",
		"runtime.Host", "runtime.Getter", "runtime.ReadWriter",
		ptlPrefix + "Any", ptlPrefix + "AttachedRef", "portal.Any", "portal.AttachedRef",
		"richtext.Node":
		return true
	}

	impPath := selfSig.TypeImports[pkgAlias]
	if impPath == "" {
		impPath = defaultGXTypeImports(gc.file.Imports)[pkgAlias]
	}
	if impPath == "" {
		return false
	}
	dir, ok := resolveLocalImportDir(gc.baseDir, impPath)
	if !ok {
		goroot := stdruntime.GOROOT()
		if goroot != "" {
			cand := filepath.Join(goroot, "src", filepath.FromSlash(impPath))
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				dir = cand
				ok = true
			}
		}
	}
	if !ok {
		return false
	}
	return isDeclaredInterfaceInDir(dir, typeName)
}

func isDeclaredInterfaceInDir(dir, typeName string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	fset := token.NewFileSet()
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		af, err := goparser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			continue
		}
		for _, decl := range af.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok || ts.Name.Name != typeName {
					continue
				}
				_, isIface := ts.Type.(*ast.InterfaceType)
				return isIface
			}
		}
	}
	return false
}
