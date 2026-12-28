package compiler

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	gxRuntimeImportPath = "github.com/gradii/gx/runtime"
	gxPortalImportPath  = "github.com/gradii/gx/portal"
	gxSignalsImportPath = "github.com/gradii/signals"
)

// CompileOptions configures .gx AOT compilation (allowing custom widget/token Catalogs
// and cross-file peer component signature awareness without global hardcoding).
type CompileOptions struct {
	Catalog        *Catalog
	PeerComponents map[string]ComponentSig
	BaseDir        string
}

func (o CompileOptions) withDefaults() CompileOptions {
	if o.Catalog == nil {
		o.Catalog = DefaultCatalog()
	}
	return o
}

// CompileResult holds the generated Go source, optional one-time state scaffold, and SourceMap.
type CompileResult struct {
	GoCode           []byte
	StateScaffold    []byte
	StateFilename    string
	HasStatefulComps bool
	SourceMap        SourceMap
}

// CompileFile parses and compiles a .gx file using DefaultCatalog.
func CompileFile(filename string, src []byte) (*CompileResult, error) {
	return CompileFileWithOptions(filename, src, CompileOptions{})
}

// CompileFileWithOptions parses and compiles a .gx file using custom CompileOptions.
func CompileFileWithOptions(filename string, src []byte, opts CompileOptions) (*CompileResult, error) {
	opts = opts.withDefaults()
	ast, err := Parse(filename, string(src))
	if err != nil {
		return nil, err
	}
	res, err := GenerateWithOptions(ast, opts)
	if err != nil {
		return nil, err
	}
	stem := strings.TrimSuffix(filename, filepath.Ext(filename))
	res.SourceMap = buildSourceMapWithAST(ast, filename, stem+"_gx.go", src, res.GoCode)
	return res, nil
}

// IndexDirectoryPeers scans all .gx files in dir and builds a peer ComponentSig table
// so split per-component .gx files in the same Go package validate slots, outputs,
// and single-root Mods rules across file boundaries.
func IndexDirectoryPeers(dir string, cat *Catalog) (map[string]ComponentSig, error) {
	if cat == nil {
		cat = DefaultCatalog()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	peers := make(map[string]ComponentSig)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".gx") {
			continue
		}
		fullPath := filepath.Join(dir, ent.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, err
		}
		ast, err := Parse(ent.Name(), string(raw))
		if err != nil {
			return nil, QualifyFileError(fullPath, ent.Name(), err)
		}
		for _, c := range ast.Components {
			sig := InspectComponentSig(c, cat)
			sig.TypeImports = defaultGXTypeImports(ast.Imports)
			peers[c.Name] = sig
		}
	}
	_ = scanGoPeerComponents(dir, peers)
	resolveTransitiveRootKinds(peers)
	return peers, nil
}

// QualifyFileError rewrites a leading `<baseName>:` prefix in err to `<fullPath>:`
// so diagnostics carry a single clean `path/to/file.gx:LINE: msg` prefix without duplication.
func QualifyFileError(fullPath, baseName string, err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.HasPrefix(msg, baseName+":") {
		return fmt.Errorf("%s%s", fullPath, msg[len(baseName):])
	}
	if fullPath == baseName {
		return err
	}
	return fmt.Errorf("%s: %w", fullPath, err)
}

// CompileAndWrite compiles gxPath to `<base>_gx.go` (auto-indexing sibling .gx files
// in the same directory) and scaffolds `<base>.go` ONCE if `state` is declared and
// `<base>.go` does not yet exist on disk.
func CompileAndWrite(gxPath string, opts ...CompileOptions) (*CompileResult, error) {
	var opt CompileOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	opt = opt.withDefaults()

	dir := filepath.Dir(gxPath)
	if opt.BaseDir == "" {
		opt.BaseDir = dir
	}
	if opt.PeerComponents == nil {
		if peers, err := IndexDirectoryPeers(dir, opt.Catalog); err == nil {
			opt.PeerComponents = peers
		}
	}

	raw, err := os.ReadFile(gxPath)
	if err != nil {
		return nil, err
	}
	baseName := filepath.Base(gxPath)
	res, err := CompileFileWithOptions(baseName, raw, opt)
	if err != nil {
		return nil, QualifyFileError(gxPath, baseName, err)
	}
	stem := strings.TrimSuffix(baseName, filepath.Ext(baseName))
	outGoPath := filepath.Join(dir, stem+"_gx.go")
	if err := os.WriteFile(outGoPath, res.GoCode, 0o644); err != nil {
		return nil, err
	}
	if res.HasStatefulComps && len(res.StateScaffold) > 0 {
		companionPath := filepath.Join(dir, stem+".go")
		if _, statErr := os.Stat(companionPath); os.IsNotExist(statErr) {
			if err := os.WriteFile(companionPath, res.StateScaffold, 0o644); err != nil {
				return nil, err
			}
		}
	}
	return res, nil
}

type compiledTweenAttr struct {
	tweenExprFmt string
	initApplyFmt string
	line         int
}

func (gc *genCtx) compileTweenAttr(a AttrDecl, tag string) (compiledTweenAttr, error) {
	durExpr, mods, err := parseTimingModifiers(a.Value, "@tween:"+a.Name, gc.file.Filename, a.Pos.Line)
	if err != nil {
		return compiledTweenAttr{}, err
	}
	gc.needsAnim = true
	switch a.Name {
	case "minWidth":
		gc.needsStyle = true
		return compiledTweenAttr{
			tweenExprFmt: fmt.Sprintf("anim.MinWidthTo(%%s, %s)%s", durExpr, mods),
			initApplyFmt: "_host.SetLayout(%s, style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.Vec2{X: %s}})",
			line:         a.Pos.Line,
		}, nil
	case "minHeight":
		gc.needsStyle = true
		return compiledTweenAttr{
			tweenExprFmt: fmt.Sprintf("anim.MinHeightTo(%%s, %s)%s", durExpr, mods),
			initApplyFmt: "_host.SetLayout(%s, style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.Vec2{Y: %s}})",
			line:         a.Pos.Line,
		}, nil
	}
	pSpec, ok := gc.cat.LookupWidgetProp(a.Name)
	if !ok {
		return compiledTweenAttr{}, fmt.Errorf("%s:%d: unknown property %q in @tween:%s on <%s>",
			gc.file.Filename, a.Pos.Line, a.Name, a.Name, tag)
	}
	if pSpec.TweenEmitFmt == "" {
		return compiledTweenAttr{}, fmt.Errorf("%s:%d: property %q on <%s> cannot be tweened via @tween:%s",
			gc.file.Filename, a.Pos.Line, a.Name, tag, a.Name)
	}
	gc.recordPkgImport(pSpec.NeedsPkg)
	return compiledTweenAttr{
		tweenExprFmt: fmt.Sprintf(pSpec.TweenEmitFmt, "%s", durExpr) + mods,
		line:         a.Pos.Line,
	}, nil
}

type flatWatchBinding struct {
	nodeField    string
	slotField    string
	prevField    string
	goType       string
	expr         string
	line         int
	spec         PropSpec
	isHidden     bool
	initApplyFmt string
	tweenExprFmt string
}

type livePropSync struct {
	sigVar string
	expr   string
	line   int
}

type forLoopCtx struct {
	rowVar     string
	witnessVar string
	itemVar    string
}

type genCtx struct {
	file            *FileAST
	comp            *ComponentDecl
	cat             *Catalog
	peers           map[string]ComponentSig
	baseDir         string
	rtPkg           string
	portalPkg       string
	signalsPkg      string
	styleVars       map[string]string
	slotParams      map[string]ParamDecl
	classPoolIndex  map[string]string
	condPoolIndex   map[string]string
	comboPoolIndex  map[string]string
	layoutPoolIndex map[string]string
	hoistedPools    []hoistedPoolEntry
	needsSchema     bool
	needsStyle      bool
	needsAnim       bool
	needsRichText   bool
	needsPortal     bool
	needsSignals    bool
	extraImports    map[string]bool
	blockCounter    int
	forCounter      int
	livePropCounter int
	letCounter      int
	extraDecls      bytes.Buffer
}

func (gc *genCtx) recordPkgImport(tagOrPath string) {
	switch tagOrPath {
	case "":
		return
	case "schema", "github.com/gradii/gx/schema":
		gc.needsSchema = true
	case "style", "github.com/gradii/gx/style":
		gc.needsStyle = true
	case "anim", "github.com/gradii/gx/anim":
		gc.needsAnim = true
	case "richtext", "github.com/gradii/gx/richtext":
		gc.needsRichText = true
	case "portal", gxPortalImportPath:
		gc.needsPortal = true
	case "signals", gxSignalsImportPath:
		gc.needsSignals = true
	case "runtime", gxRuntimeImportPath:
		// always imported
	default:
		if gc.extraImports == nil {
			gc.extraImports = make(map[string]bool)
		}
		gc.extraImports[tagOrPath] = true
	}
}

func (gc *genCtx) qualifyRuntimeExpr(expr string) string {
	if gc.rtPkg != "runtime" && strings.HasPrefix(expr, "runtime.") {
		return gc.rtPkg + "." + strings.TrimPrefix(expr, "runtime.")
	}
	return expr
}

// resolveRuntimeImportAlias inspects user imports in file.Imports so an explicit
// `import "runtime"` (Go stdlib) or another package aliased as `runtime` never
// collides with `github.com/gradii/gx/runtime`.
func resolveRuntimeImportAlias(imps []ImportDecl) (rtAlias string, rtImportLine string) {
	hasRuntimeCollision := false
	for _, imp := range imps {
		if imp.Path == gxRuntimeImportPath {
			if imp.Alias != "" && imp.Alias != "_" && imp.Alias != "." {
				return imp.Alias, fmt.Sprintf("\t%s %q\n", imp.Alias, gxRuntimeImportPath)
			}
			return "runtime", fmt.Sprintf("\t%q\n", gxRuntimeImportPath)
		}
		localName := imp.Alias
		if localName == "" {
			if slash := strings.LastIndexByte(imp.Path, '/'); slash >= 0 {
				localName = imp.Path[slash+1:]
			} else {
				localName = imp.Path
			}
		}
		if localName == "runtime" {
			hasRuntimeCollision = true
		}
	}
	if hasRuntimeCollision {
		return "_gxrt", fmt.Sprintf("\t_gxrt %q\n", gxRuntimeImportPath)
	}
	return "runtime", fmt.Sprintf("\t%q\n", gxRuntimeImportPath)
}

func resolvePortalImportAlias(imps []ImportDecl) (portalAlias string, portalImportLine string) {
	hasPortalCollision := false
	for _, imp := range imps {
		if imp.Path == gxPortalImportPath {
			if imp.Alias != "" && imp.Alias != "_" && imp.Alias != "." {
				return imp.Alias, fmt.Sprintf("\t%s %q\n", imp.Alias, gxPortalImportPath)
			}
			return "portal", fmt.Sprintf("\t%q\n", gxPortalImportPath)
		}
		localName := imp.Alias
		if localName == "" {
			if slash := strings.LastIndexByte(imp.Path, '/'); slash >= 0 {
				localName = imp.Path[slash+1:]
			} else {
				localName = imp.Path
			}
		}
		if localName == "portal" {
			hasPortalCollision = true
		}
	}
	if hasPortalCollision {
		return "_gxportal", fmt.Sprintf("\t_gxportal %q\n", gxPortalImportPath)
	}
	return "portal", fmt.Sprintf("\t%q\n", gxPortalImportPath)
}

// Generate lowers a parsed FileAST using DefaultCatalog.
func Generate(file *FileAST) (*CompileResult, error) {
	return GenerateWithOptions(file, CompileOptions{})
}

// GenerateWithOptions lowers a parsed FileAST into formatted *_gx.go and optional companion state scaffold.
func GenerateWithOptions(file *FileAST, opts CompileOptions) (*CompileResult, error) {
	opts = opts.withDefaults()
	peers := make(map[string]ComponentSig, len(opts.PeerComponents)+len(file.Components))
	for k, v := range opts.PeerComponents {
		peers[k] = v
	}
	for _, c := range file.Components {
		prev := peers[c.Name]
		sig := InspectComponentSig(c, opts.Catalog)
		sig.TypeImports = defaultGXTypeImports(file.Imports)
		for k, v := range prev.TypeImports {
			if _, exists := sig.TypeImports[k]; !exists {
				sig.TypeImports[k] = v
			}
		}
		sig.MethodReturns = prev.MethodReturns
		sig.KnownMethods = prev.KnownMethods
		sig.FieldTypes = prev.FieldTypes
		sig.PkgFuncReturns = prev.PkgFuncReturns
		sig.KnownPkgSymbols = prev.KnownPkgSymbols
		sig.KnownInterfaces = prev.KnownInterfaces
		peers[c.Name] = sig
	}
	if opts.BaseDir != "" && len(opts.PeerComponents) == 0 {
		_ = scanGoPeerComponents(opts.BaseDir, peers)
	}
	resolveImportedPeers(opts.BaseDir, file.Imports, opts.Catalog, peers)
	resolveTransitiveRootKinds(peers)

	rtPkg, rtImportLine := resolveRuntimeImportAlias(file.Imports)
	portalPkg, portalImportLine := resolvePortalImportAlias(file.Imports)
	signalsPkg, signalsImportLine := resolveSignalsImportAlias(file.Imports)

	var bodyBuf bytes.Buffer
	var stateBuf bytes.Buffer
	hasStateful := false
	needSchema, needStyle, needAnim, needRichText, needPortal, needSignals := false, false, false, false, false, false
	extraImportsSet := make(map[string]bool)

	for i := range file.Components {
		comp := &file.Components[i]
		gc := &genCtx{
			file:            file,
			comp:            comp,
			cat:             opts.Catalog,
			peers:           peers,
			baseDir:         opts.BaseDir,
			rtPkg:           rtPkg,
			portalPkg:       portalPkg,
			signalsPkg:      signalsPkg,
			styleVars:       make(map[string]string),
			slotParams:      make(map[string]ParamDecl),
			classPoolIndex:  make(map[string]string),
			condPoolIndex:   make(map[string]string),
			comboPoolIndex:  make(map[string]string),
			layoutPoolIndex: make(map[string]string),
		}
		for _, p := range comp.Params {
			if p.Kind == ParamSlot {
				gc.slotParams[p.Name] = p
			}
		}

		for _, sr := range comp.Styles {
			gc.needsStyle = true
			varName := fmt.Sprintf("_gxStyle_%s_%s", comp.Name, sanitizeIdent(sr.ClassName))
			gc.styleVars[sr.ClassName] = varName
			code, err := compileStyleRuleGo(varName, comp.Name+"."+sr.ClassName, sr, gc.cat, gc.recordPkgImport)
			if err != nil {
				return nil, formatFileLineErr(file.Filename, sr.Line, err)
			}
			bodyBuf.WriteString(code + "\n\n")
		}

		compCode, err := gc.emitComponent()
		if err != nil {
			return nil, err
		}
		bodyBuf.WriteString(gc.extraDecls.String())
		bodyBuf.WriteString(compCode + "\n")

		if comp.HasState {
			hasStateful = true
			stateName := lowerFirst(comp.Name) + "State"
			fmt.Fprintf(&stateBuf, "type %s%s struct {\n\t// Add component-private *signals.Signal / *signals.Computed fields here.\n}\n\n", stateName, comp.TypeParams)
			fmt.Fprintf(&stateBuf, "func (%s *%s%s) Init(c *runtime.Ctx) {\n\t// Initialize local signals, DI injections, and lifecycle hooks here.\n}\n\n",
				comp.Receiver, comp.Name, comp.TypeArgs)
		}

		needSchema = needSchema || gc.needsSchema
		needStyle = needStyle || gc.needsStyle
		needAnim = needAnim || gc.needsAnim
		needRichText = needRichText || gc.needsRichText
		needPortal = needPortal || gc.needsPortal
		needSignals = needSignals || gc.needsSignals
		for impPath := range gc.extraImports {
			extraImportsSet[impPath] = true
		}
	}

	emittedPaths := map[string]bool{gxRuntimeImportPath: true}
	var header bytes.Buffer
	fmt.Fprintf(&header, "// Code generated by gx from %s; DO NOT EDIT.\n\n", file.Filename)
	fmt.Fprintf(&header, "package %s\n\n", file.Package)
	header.WriteString("import (\n")
	header.WriteString(rtImportLine)
	if needSchema {
		header.WriteString("\t\"github.com/gradii/gx/schema\"\n")
		emittedPaths["github.com/gradii/gx/schema"] = true
	}
	if needStyle {
		header.WriteString("\t\"github.com/gradii/gx/style\"\n")
		emittedPaths["github.com/gradii/gx/style"] = true
	}
	if needAnim {
		header.WriteString("\t\"github.com/gradii/gx/anim\"\n")
		emittedPaths["github.com/gradii/gx/anim"] = true
	}
	if needRichText {
		header.WriteString("\t\"github.com/gradii/gx/richtext\"\n")
		emittedPaths["github.com/gradii/gx/richtext"] = true
	}
	if needPortal {
		header.WriteString(portalImportLine)
		emittedPaths[gxPortalImportPath] = true
	}
	if needSignals {
		header.WriteString(signalsImportLine)
		emittedPaths[gxSignalsImportPath] = true
	}
	if len(extraImportsSet) > 0 {
		sortedExtra := make([]string, 0, len(extraImportsSet))
		for p := range extraImportsSet {
			sortedExtra = append(sortedExtra, p)
		}
		sort.Strings(sortedExtra)
		for _, p := range sortedExtra {
			if !emittedPaths[p] {
				fmt.Fprintf(&header, "\t%q\n", p)
				emittedPaths[p] = true
			}
		}
	}
	for _, imp := range file.Imports {
		if emittedPaths[imp.Path] && imp.Alias == "" {
			continue
		}
		if imp.Path == gxRuntimeImportPath ||
			(emittedPaths[gxPortalImportPath] && imp.Path == gxPortalImportPath) ||
			(emittedPaths[gxSignalsImportPath] && imp.Path == gxSignalsImportPath) {
			continue
		}
		if imp.Alias != "" {
			fmt.Fprintf(&header, "\t%s %q\n", imp.Alias, imp.Path)
		} else {
			fmt.Fprintf(&header, "\t%q\n", imp.Path)
		}
	}
	header.WriteString(")\n\n")
	header.Write(bodyBuf.Bytes())

	formatted, err := format.Source(header.Bytes())
	if err != nil {
		return nil, fmt.Errorf("formatting generated Go code failed: %w\n--- raw generated source ---\n%s", err, header.String())
	}
	goFilename := strings.TrimSuffix(file.Filename, filepath.Ext(file.Filename)) + "_gx.go"
	formatted, err = insertLineResets(formatted, file.Filename, goFilename)
	if err != nil {
		return nil, err
	}

	var scaffoldBytes []byte
	if hasStateful {
		var sf bytes.Buffer
		fmt.Fprintf(&sf, "package %s\n\nimport %q\n\n", file.Package, gxRuntimeImportPath)
		sf.Write(stateBuf.Bytes())
		scaffoldBytes, _ = format.Source(sf.Bytes())
	}

	stem := strings.TrimSuffix(file.Filename, filepath.Ext(file.Filename))
	return &CompileResult{
		GoCode:           formatted,
		StateScaffold:    scaffoldBytes,
		StateFilename:    stem + ".go",
		HasStatefulComps: hasStateful,
		SourceMap:        SourceMap{GXFile: file.Filename, GoFile: stem + "_gx.go"},
	}, nil
}

func (gc *genCtx) emitComponent() (string, error) {
	c := gc.comp
	rt := gc.rtPkg
	var b bytes.Buffer

	fmt.Fprintf(&b, "type %s%s struct {\n", c.Name, c.TypeParams)
	for _, p := range c.Params {
		switch p.Kind {
		case ParamIn:
			fmt.Fprintf(&b, "\t%s %s.In[%s]\n", p.Name, rt, p.TypeExpr)
		case ParamModel:
			fmt.Fprintf(&b, "\t%s %s.Model[%s]\n", p.Name, rt, p.TypeExpr)
		case ParamOut:
			if p.OutArgType == "" {
				fmt.Fprintf(&b, "\t%s %s.Action\n", p.Name, rt)
			} else {
				fmt.Fprintf(&b, "\t%s %s.Out[%s]\n", p.Name, rt, p.OutArgType)
			}
		case ParamSlot:
			if p.SlotArgType == "" {
				fmt.Fprintf(&b, "\t%s %s.View\n", p.Name, rt)
			} else {
				fmt.Fprintf(&b, "\t%s func(%s) %s.View\n", p.Name, p.SlotArgType, rt)
			}
		}
	}
	fmt.Fprintf(&b, "\tMods %s.Mods\n", rt)
	if c.HasState {
		fmt.Fprintf(&b, "\t%sState%s\n", lowerFirst(c.Name), c.TypeArgs)
	}
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "func (_v %s%s) WithMods(mods %s.Mods) %s%s {\n\t_v.Mods = _v.Mods.Merge(mods)\n\treturn _v\n}\n\n",
		c.Name, c.TypeArgs, rt, c.Name, c.TypeArgs)
	b.WriteString(gc.emitComponentBuilders())

	blockTypeName := fmt.Sprintf("_%sRootBlock%s", lowerFirst(c.Name), c.TypeParams)
	blockInstType := fmt.Sprintf("_%sRootBlock%s", lowerFirst(c.Name), c.TypeArgs)

	var singleRootElem *ElementNode
	visualRoots := filterVisualRootNodes(c.Body)
	if len(visualRoots) == 1 {
		if rootEl, ok := visualRoots[0].(*ElementNode); ok &&
			rootEl.Tag != "slot" && rootEl.Tag != "Portal" && rootEl.Tag != "PortalOutlet" && rootEl.Tag != "PortalTemplate" {
			if _, isNative := gc.cat.LookupWidget(rootEl.Tag); isNative {
				singleRootElem = rootEl
			}
		}
	}

	var subDecls bytes.Buffer
	mountBody, nodeCount, slotCount, classSyncs, bindings, liveProps, watchLets, err := gc.compileBlockBody("_b", c.Body, nil, inheritedLetScope{}, singleRootElem, &subDecls)
	if err != nil {
		return "", err
	}

	tviewVar := "_gxTView_" + c.Name
	fmt.Fprintf(&gc.extraDecls, "var %s = %s.TView{Type: %s.TViewComponent, Kind: \"Comp\", Name: %q, File: %q, Line: %d}\n\n",
		tviewVar, rt, rt, c.Name, gc.file.Filename, c.Line)
	gc.extraDecls.WriteString(gc.emitHoistedPools())
	gc.extraDecls.Write(subDecls.Bytes())

	fmt.Fprintf(&gc.extraDecls, "type %s struct {\n\t%s.BlockHead\n", blockTypeName, rt)
	for i := 0; i < nodeCount; i++ {
		fmt.Fprintf(&gc.extraDecls, "\tn%d %s.NodeID\n", i, rt)
	}
	for i := 0; i < slotCount; i++ {
		fmt.Fprintf(&gc.extraDecls, "\ts%d *%s.Slot\n", i, rt)
	}
	for i, bd := range bindings {
		fmt.Fprintf(&gc.extraDecls, "\tprev%d %s\n", i, bd.goType)
	}
	if len(bindings) > 0 || len(classSyncs) > 0 {
		gc.extraDecls.WriteString("\tinit bool\n")
	}
	for i, cs := range classSyncs {
		fmt.Fprintf(&gc.extraDecls, "\tprevClass%d %s\n", i, cs.maskType)
	}
	gc.extraDecls.WriteString("}\n\n")

	recv := c.Receiver
	// Attribute the Mount entry PC (prologue / breakpoint on the `component` line)
	// to the .gx declaration; insertLineResets restores *_gx.go attribution after it.
	fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, c.Line)
	fmt.Fprintf(&b, "func (%s %s%s) Mount(m *%s.Assembler) {\n", recv, c.Name, c.TypeArgs, rt)
	for _, p := range c.Params {
		if p.Kind == ParamIn && p.DefaultExpr != "" {
			fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, p.Line)
			fmt.Fprintf(&b, "\t%s.%s = %s.%s.WithDefault(%s)\n", recv, p.Name, recv, p.Name, p.DefaultExpr)
		}
	}

	fmt.Fprintf(&b, "\t_b := &%s{}\n", blockInstType)
	if c.HasState || hasDefaultModels(c.Params) {
		fmt.Fprintf(&b, "\tm.EnterAOT(&_b.BlockHead, &%s, %s.Mods, func(_ctx *%s.Ctx) {\n",
			tviewVar, recv, rt)
		for _, p := range c.Params {
			if p.Kind == ParamModel {
				defVal := p.DefaultExpr
				if defVal == "" {
					defVal = fmt.Sprintf("*new(%s)", p.TypeExpr)
				} else {
					fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, p.Line)
				}
				fmt.Fprintf(&b, "\t\t%s.%s = %s.UseModel(_ctx, %s.%s, %s)\n", recv, p.Name, rt, recv, p.Name, defVal)
			}
		}
		if c.HasState {
			fmt.Fprintf(&b, "\t\t%s.Init(_ctx)\n", recv)
		}
		b.WriteString("\t})\n")
	} else {
		fmt.Fprintf(&b, "\tm.EnterAOT(&_b.BlockHead, &%s, %s.Mods, nil)\n", tviewVar, recv)
	}

	b.WriteString(mountBody)
	if len(classSyncs) > 0 || len(bindings) > 0 || len(liveProps) > 0 || hasActiveWatchLets(watchLets) {
		b.WriteString(gc.emitWatchBlock("&_b.BlockHead", "_b", classSyncs, bindings, liveProps, watchLets, nil))
	}
	b.WriteString("\tm.LeaveAOT()\n}\n")
	return b.String(), nil
}

func hasDefaultModels(params []ParamDecl) bool {
	for _, p := range params {
		if p.Kind == ParamModel {
			return true
		}
	}
	return false
}

type subBlockBuilder struct {
	gc             *genCtx
	blockVar       string
	singleRootElem *ElementNode
	subDecls       *bytes.Buffer
	nodeCount      int
	slotCount      int
	localNodeCount int
	classSyncs     []classWatchSync
	bindings       []flatWatchBinding
	liveProps      []livePropSync
	watchLets      []watchLetDecl
	letPlans       map[*LetNode]*blockLetPlan
	mountLets      map[string]string
	watchLetsScope map[string]string
	letTypes       map[string]string
	scopedSlotVar  string
	loops          []forLoopCtx
	buf            bytes.Buffer
}

func (gc *genCtx) compileBlockBody(
	blockVar string,
	nodes []Node,
	loops []forLoopCtx,
	letScope inheritedLetScope,
	singleRootElem *ElementNode,
	subDecls *bytes.Buffer,
) (code string, nodeCount int, slotCount int, classSyncs []classWatchSync, bindings []flatWatchBinding, liveProps []livePropSync, watchLets []watchLetDecl, err error) {
	sb := &subBlockBuilder{
		gc:             gc,
		blockVar:       blockVar,
		singleRootElem: singleRootElem,
		subDecls:       subDecls,
		loops:          loops,
		mountLets:      cloneStringMap(letScope.repls),
		watchLetsScope: cloneStringMap(letScope.repls),
		letTypes:       cloneStringMap(letScope.types),
		scopedSlotVar:  letScope.scopedSlotVar,
	}
	if err := sb.planViewLets(nodes); err != nil {
		return "", 0, 0, nil, nil, nil, nil, err
	}
	for _, n := range nodes {
		if err := sb.emitNode(n); err != nil {
			return "", 0, 0, nil, nil, nil, nil, err
		}
	}
	return sb.buf.String(), sb.nodeCount, sb.slotCount, sb.classSyncs, sb.bindings, sb.liveProps, sb.watchLets, nil
}

func (gc *genCtx) emitSubBlockBody(nodes []Node, loops []forLoopCtx, letScope inheritedLetScope, directiveOwnsBlock bool, subDecls *bytes.Buffer) (string, error) {
	rt := gc.rtPkg
	placeholderVar := "_sb"
	code, nCnt, sCnt, csyncs, binds, lps, wlets, err := gc.compileBlockBody(placeholderVar, nodes, loops, letScope, nil, subDecls)
	if err != nil {
		return "", err
	}
	hasWatch := len(csyncs) > 0 || len(binds) > 0 || len(lps) > 0 || hasActiveWatchLets(wlets)
	needsStateStruct := nCnt > 0 || sCnt > 0 || len(csyncs) > 0 || len(binds) > 0

	var out bytes.Buffer
	if !hasWatch && !needsStateStruct {
		out.WriteString(gc.emitLoopPreamble(loops))
		out.WriteString(code)
		return out.String(), nil
	}

	if directiveOwnsBlock {
		if needsStateStruct {
			gc.blockCounter++
			id := gc.blockCounter
			bType := fmt.Sprintf("_%sSubBlock%d%s", lowerFirst(gc.comp.Name), id, gc.comp.TypeParams)
			bInst := fmt.Sprintf("_%sSubBlock%d%s", lowerFirst(gc.comp.Name), id, gc.comp.TypeArgs)
			fmt.Fprintf(subDecls, "type %s struct {\n", bType)
			for i := 0; i < nCnt; i++ {
				fmt.Fprintf(subDecls, "\tn%d %s.NodeID\n", i, rt)
			}
			for i := 0; i < sCnt; i++ {
				fmt.Fprintf(subDecls, "\ts%d *%s.Slot\n", i, rt)
			}
			for i, bd := range binds {
				fmt.Fprintf(subDecls, "\tprev%d %s\n", i, bd.goType)
			}
			if len(binds) > 0 || len(csyncs) > 0 {
				subDecls.WriteString("\tinit bool\n")
			}
			for i, cs := range csyncs {
				fmt.Fprintf(subDecls, "\tprevClass%d %s\n", i, cs.maskType)
			}
			subDecls.WriteString("}\n\n")
			fmt.Fprintf(&out, "\t_sb := &%s{}\n", bInst)
		}
		out.WriteString(gc.emitLoopPreamble(loops))
		out.WriteString(code)
		if hasWatch {
			out.WriteString(gc.emitWatchBlock("m.CurrentBlock()", "_sb", csyncs, binds, lps, wlets, loops))
		}
		return out.String(), nil
	}

	// directiveOwnsBlock == false (projected slot view): owns its own embedded BlockHead
	// so its WatchBlock never collides with the host component's BlockHead.watch.
	gc.blockCounter++
	id := gc.blockCounter
	bType := fmt.Sprintf("_%sSubBlock%d%s", lowerFirst(gc.comp.Name), id, gc.comp.TypeParams)
	bInst := fmt.Sprintf("_%sSubBlock%d%s", lowerFirst(gc.comp.Name), id, gc.comp.TypeArgs)
	fmt.Fprintf(subDecls, "type %s struct {\n\t%s.BlockHead\n", bType, rt)
	for i := 0; i < nCnt; i++ {
		fmt.Fprintf(subDecls, "\tn%d %s.NodeID\n", i, rt)
	}
	for i := 0; i < sCnt; i++ {
		fmt.Fprintf(subDecls, "\ts%d *%s.Slot\n", i, rt)
	}
	for i, bd := range binds {
		fmt.Fprintf(subDecls, "\tprev%d %s\n", i, bd.goType)
	}
	if len(binds) > 0 || len(csyncs) > 0 {
		subDecls.WriteString("\tinit bool\n")
	}
	for i, cs := range csyncs {
		fmt.Fprintf(subDecls, "\tprevClass%d %s\n", i, cs.maskType)
	}
	subDecls.WriteString("}\n\n")

	fmt.Fprintf(&out, "\t_sb := &%s{}\n", bInst)
	fmt.Fprintf(&out, "\tm.EnterAOTSub(&_sb.BlockHead, &%s.TViewBranch)\n", rt)
	out.WriteString(gc.emitLoopPreamble(loops))
	out.WriteString(code)
	if hasWatch {
		out.WriteString(gc.emitWatchBlock("&_sb.BlockHead", "_sb", csyncs, binds, lps, wlets, loops))
	}
	out.WriteString("\tm.LeaveAOT()\n")
	return out.String(), nil
}

func (gc *genCtx) emitSubBlockView(nodes []Node, loops []forLoopCtx, letScope inheritedLetScope, directiveOwnsBlock bool, subDecls *bytes.Buffer) (string, error) {
	rt := gc.rtPkg
	body, err := gc.emitSubBlockBody(nodes, loops, letScope, directiveOwnsBlock, subDecls)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "%s.ViewFunc(func(m *%s.Assembler) {\n", rt, rt)
	out.WriteString(body)
	out.WriteString("})")
	return out.String(), nil
}

func (gc *genCtx) emitWatchBlock(
	headExpr string,
	blockVar string,
	classSyncs []classWatchSync,
	bindings []flatWatchBinding,
	liveProps []livePropSync,
	watchLets []watchLetDecl,
	loops []forLoopCtx,
) string {
	rt := gc.rtPkg
	var b bytes.Buffer
	if len(classSyncs) > 0 || len(bindings) > 0 {
		b.WriteString("\t_host := m.Host()\n")
	}
	fmt.Fprintf(&b, "\tm.WatchBlock(%s, false, func() {\n", headExpr)
	b.WriteString(gc.emitLoopPreamble(loops))
	var liveLetSyncs []watchLetDecl
	for _, wl := range watchLets {
		switch wl.kind {
		case watchLetStackLocal:
			fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, wl.line)
			if wl.typeExpr != "" {
				fmt.Fprintf(&b, "\t\tvar %s %s = %s\n\t\t_ = %s\n", wl.goVar, wl.typeExpr, wl.expr, wl.goVar)
			} else {
				fmt.Fprintf(&b, "\t\t%s := %s\n\t\t_ = %s\n", wl.goVar, wl.expr, wl.goVar)
			}
		case watchLetFromComputed:
			fmt.Fprintf(&b, "\t\t%s := %s.Get()\n\t\t_ = %s\n", wl.goVar, wl.sigVar, wl.goVar)
		case watchLetLiveSync:
			fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, wl.line)
			if wl.typeExpr != "" {
				fmt.Fprintf(&b, "\t\tvar %s %s = %s\n\t\t_ = %s\n", wl.goVar, wl.typeExpr, wl.expr, wl.goVar)
			} else {
				fmt.Fprintf(&b, "\t\t%s := %s\n\t\t_ = %s\n", wl.goVar, wl.expr, wl.goVar)
			}
			liveLetSyncs = append(liveLetSyncs, wl)
		}
	}
	for ci, cs := range classSyncs {
		if cs.isRoot {
			fmt.Fprintf(&b, "\t\t_cMask%d := %s.ExtCondMask(%s.Mods)\n", ci, rt, gc.comp.Receiver)
		} else {
			fmt.Fprintf(&b, "\t\tvar _cMask%d %s\n", ci, cs.maskType)
		}
		for bi, cb := range cs.conds {
			fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, cb.line)
			fmt.Fprintf(&b, "\t\tif %s {\n\t\t\t_cMask%d |= 1 << %d\n\t\t}\n", cb.expr, ci, bi)
		}
		fmt.Fprintf(&b, "\t\tif !%s.init || _cMask%d != %s {\n", blockVar, ci, cs.prevField)
		fmt.Fprintf(&b, "\t\t\t%s = _cMask%d\n", cs.prevField, ci)
		if cs.isRoot {
			if cs.comboTableExpr != "" {
				lowMask := (1 << len(cs.conds)) - 1
				fmt.Fprintf(&b, "\t\t\t%s.SyncRootClassCombo(_host, %s, %s, %s[_cMask%d&0x%x], %s, %s, _cMask%d, %s, %s.Mods, %s.init)\n",
					rt, cs.nodeField, cs.baseThemeExpr, cs.comboTableExpr, ci, lowMask, cs.baseClsExpr, cs.condClsExpr, ci, cs.layoutExpr, gc.comp.Receiver, blockVar)
			} else {
				fmt.Fprintf(&b, "\t\t\t%s.SyncRootClasses(_host, %s, %s, %s, %s, _cMask%d, %s, %s.Mods, %s.init)\n",
					rt, cs.nodeField, cs.baseThemeExpr, cs.baseClsExpr, cs.condClsExpr, ci, cs.layoutExpr, gc.comp.Receiver, blockVar)
			}
		} else if cs.comboTableExpr != "" {
			fmt.Fprintf(&b, "\t\t\t%s.SyncClassCombo(_host, %s, %s, %s[_cMask%d], %s, %s.init)\n",
				rt, cs.nodeField, cs.baseThemeExpr, cs.comboTableExpr, ci, cs.layoutExpr, blockVar)
		} else {
			maskArg := fmt.Sprintf("uint64(_cMask%d)", ci)
			if cs.maskType == "uint64" {
				maskArg = fmt.Sprintf("_cMask%d", ci)
			}
			fmt.Fprintf(&b, "\t\t\t%s.SyncClasses(_host, %s, %s, %s, %s, %s, %s, %s.init)\n",
				rt, cs.nodeField, cs.baseThemeExpr, cs.baseClsExpr, cs.condClsExpr, maskArg, cs.layoutExpr, blockVar)
		}
		b.WriteString("\t\t}\n")
	}
	for i, bd := range bindings {
		fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, bd.line)
		fmt.Fprintf(&b, "\t\t_v%d := %s\n", i, bd.expr)
	}
	for i, lp := range liveProps {
		fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, lp.line)
		fmt.Fprintf(&b, "\t\t_lpv%d := %s\n", i, lp.expr)
	}
	for i, bd := range bindings {
		var neq string
		if bd.spec.NotEqFmt != "" {
			neq = fmt.Sprintf(gc.qualifyRuntimeExpr(bd.spec.NotEqFmt), fmt.Sprintf("_v%d", i), fmt.Sprintf("%s.prev%d", blockVar, i))
		} else if bd.goType == "float64" {
			neq = fmt.Sprintf("!%s.EqFloat64(_v%d, %s.prev%d)", rt, i, blockVar, i)
		} else if bd.goType == "float32" {
			neq = fmt.Sprintf("!%s.EqFloat(_v%d, %s.prev%d)", rt, i, blockVar, i)
		} else {
			neq = fmt.Sprintf("_v%d != %s.prev%d", i, blockVar, i)
		}
		var staticApplyLine string
		if bd.isHidden {
			staticApplyLine = fmt.Sprintf("%s.SetNodeHidden(_host, _v%d)", bd.slotField, i)
		} else if bd.initApplyFmt != "" {
			staticApplyLine = fmt.Sprintf(bd.initApplyFmt, bd.nodeField, fmt.Sprintf("_v%d", i))
		} else if bd.spec.HostSetter != "" {
			staticApplyLine = fmt.Sprintf("_host.%s(%s, %s.ID, _v%d)", bd.spec.HostSetter, bd.nodeField, bd.spec.SchemaExpr, i)
		} else {
			staticApplyLine = fmt.Sprintf("%s.Apply(_host, %s, _v%d)", bd.spec.SchemaExpr, bd.nodeField, i)
		}
		if bd.tweenExprFmt != "" {
			twCall := fmt.Sprintf(bd.tweenExprFmt, fmt.Sprintf("_v%d", i))
			fmt.Fprintf(&b, "\t\tif !%s.init {\n\t\t\t%s.prev%d = _v%d\n\t\t\t%s\n\t\t} else if %s {\n\t\t\t%s.prev%d = _v%d\n\t\t\t_host.StartTween(%s, %s, nil)\n\t\t}\n",
				blockVar, blockVar, i, i, staticApplyLine, neq, blockVar, i, i, bd.nodeField, twCall)
		} else {
			fmt.Fprintf(&b, "\t\tif !%s.init || %s {\n\t\t\t%s.prev%d = _v%d\n\t\t\t%s\n\t\t}\n",
				blockVar, neq, blockVar, i, i, staticApplyLine)
		}
	}
	if len(classSyncs) > 0 || len(bindings) > 0 {
		fmt.Fprintf(&b, "\t\t%s.init = true\n", blockVar)
	}
	if len(liveProps) > 0 || len(liveLetSyncs) > 0 {
		b.WriteString("\t\tm.Runtime().UntrackDo(func() {\n")
		for _, lls := range liveLetSyncs {
			fmt.Fprintf(&b, "\t\t\t%s.Set(%s)\n", lls.sigVar, lls.goVar)
		}
		for i, lp := range liveProps {
			fmt.Fprintf(&b, "\t\t\t%s.Set(_lpv%d)\n", lp.sigVar, i)
		}
		b.WriteString("\t\t})\n")
	}
	b.WriteString("\t})\n")
	return b.String()
}
