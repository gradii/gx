package vet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/gradii/gx/compiler"
)

type targetSelection struct {
	pkgDirs     []string
	displayDirs map[string]string // absDir -> display dir prefix
	fileFilter  map[string]bool   // non-empty only when caller passed explicit file paths
}

func discoverTargets(roots []string) (targetSelection, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return targetSelection{}, err
	}
	seenDirs := make(map[string]bool)
	sel := targetSelection{
		displayDirs: make(map[string]string),
		fileFilter:  make(map[string]bool),
	}
	hasDirRoot := false

	addDir := func(absDir, disp string) {
		absDir = filepath.Clean(absDir)
		if _, ok := sel.displayDirs[absDir]; !ok {
			sel.displayDirs[absDir] = disp
		}
		if !seenDirs[absDir] {
			seenDirs[absDir] = true
			sel.pkgDirs = append(sel.pkgDirs, absDir)
		}
	}

	toDisplay := func(absPath, rawRoot string) string {
		if filepath.IsAbs(rawRoot) {
			return absPath
		}
		if rel, err := filepath.Rel(cwd, absPath); err == nil && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
			return rel
		}
		return absPath
	}

	for _, rawRoot := range roots {
		recursive := false
		cleanRoot := rawRoot
		switch {
		case rawRoot == "...":
			cleanRoot = "."
			recursive = true
		case rawRoot == "./...":
			cleanRoot = "."
			recursive = true
		case strings.HasSuffix(rawRoot, "/..."):
			cleanRoot = strings.TrimSuffix(rawRoot, "/...")
			if cleanRoot == "" {
				cleanRoot = "."
			}
			recursive = true
		case strings.HasSuffix(rawRoot, string(filepath.Separator)+"..."):
			cleanRoot = strings.TrimSuffix(rawRoot, string(filepath.Separator)+"...")
			if cleanRoot == "" {
				cleanRoot = "."
			}
			recursive = true
		}

		absRoot, err := filepath.Abs(cleanRoot)
		if err != nil {
			return targetSelection{}, err
		}
		info, err := os.Stat(absRoot)
		if err != nil {
			return targetSelection{}, err
		}

		if !info.IsDir() {
			if strings.HasSuffix(absRoot, ".gx") || strings.HasSuffix(absRoot, ".go") {
				sel.fileFilter[filepath.Clean(absRoot)] = true
				absDir := filepath.Dir(absRoot)
				addDir(absDir, toDisplay(absDir, rawRoot))
			}
			continue
		}

		hasDirRoot = true
		if !recursive {
			addDir(absRoot, toDisplay(absRoot, rawRoot))
			continue
		}

		err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if !d.IsDir() {
				return nil
			}
			if path != absRoot {
				name := d.Name()
				if (strings.HasPrefix(name, ".") && name != "." && name != "..") ||
					name == "testdata" || name == "vendor" || name == "node_modules" {
					return filepath.SkipDir
				}
				// Respect standard Go nested module boundaries (e.g. ./godot/go.mod when walking ./...).
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			if dirHasGoOrGX(path) {
				addDir(path, toDisplay(path, rawRoot))
			}
			return nil
		})
		if err != nil {
			return targetSelection{}, err
		}
	}

	if hasDirRoot {
		sel.fileFilter = nil
	}
	sort.Strings(sel.pkgDirs)
	return sel, nil
}

func dirHasGoOrGX(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".gx") {
			return true
		}
	}
	return false
}

func findEnclosingModule(dir string) (modRoot, modPath string) {
	cur := filepath.Clean(dir)
	for {
		gomod := filepath.Join(cur, "go.mod")
		if raw, err := os.ReadFile(gomod); err == nil {
			return cur, parseModulePath(raw)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", ""
		}
		cur = parent
	}
}

func parseModulePath(gomod []byte) string {
	for _, line := range strings.Split(string(gomod), "\n") {
		line = strings.TrimSpace(line)
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if strings.HasPrefix(line, "module ") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			if unq, err := strconv.Unquote(rest); err == nil {
				return unq
			}
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				return fields[0]
			}
		}
	}
	return ""
}

type parsedGXFile struct {
	absPath     string
	displayPath string
	ast         *compiler.FileAST
}

type parsedPkgUnit struct {
	absDir     string
	importPath string
	pkgName    string
	hasGoFiles bool
	files      []*ast.File
	xtestFiles []*ast.File
	gxFiles    []parsedGXFile
	imports    map[string]bool
	xImports   map[string]bool
}

type listedPackage struct {
	ImportPath string
	Dir        string
	Export     string
	Error      *struct{ Err string }
}

type batchImporter struct {
	gcImp types.Importer
	mem   map[string]*types.Package
}

func (b *batchImporter) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if pkg, ok := b.mem[path]; ok && pkg != nil {
		return pkg, nil
	}
	return b.gcImp.Import(path)
}

func loadAndAnalyze(roots []string, opt Options) ([]Diagnostic, error) {
	sel, err := discoverTargets(roots)
	if err != nil {
		return nil, err
	}
	if len(sel.pkgDirs) == 0 {
		return nil, nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	fallbackModRoot, _ := findEnclosingModule(cwd)

	type modGroup struct {
		execDir string
		modRoot string
		modPath string
		dirs    []string
	}
	groupsByKey := make(map[string]*modGroup)
	var groupKeys []string

	for _, dir := range sel.pkgDirs {
		modRoot, modPath := findEnclosingModule(dir)
		execDir := modRoot
		if execDir == "" {
			execDir = fallbackModRoot
		}
		if execDir == "" {
			execDir = dir
		}
		key := execDir + "\x00" + modRoot
		grp, ok := groupsByKey[key]
		if !ok {
			grp = &modGroup{
				execDir: execDir,
				modRoot: modRoot,
				modPath: modPath,
			}
			groupsByKey[key] = grp
			groupKeys = append(groupKeys, key)
		}
		grp.dirs = append(grp.dirs, dir)
	}

	var allDiags []Diagnostic
	bctx := build.Default

	for _, key := range groupKeys {
		grp := groupsByKey[key]
		diags, err := analyzeModuleGroup(&bctx, grp.execDir, grp.modRoot, grp.modPath, grp.dirs, sel, opt)
		if err != nil {
			return nil, err
		}
		allDiags = append(allDiags, diags...)
	}

	if len(sel.fileFilter) > 0 {
		filtered := allDiags[:0]
		for _, d := range allDiags {
			absFile, err := filepath.Abs(d.File)
			if err == nil && sel.fileFilter[filepath.Clean(absFile)] {
				filtered = append(filtered, d)
			}
		}
		allDiags = filtered
	}
	return allDiags, nil
}

func analyzeModuleGroup(
	bctx *build.Context,
	execDir, modRoot, modPath string,
	dirs []string,
	sel targetSelection,
	opt Options,
) ([]Diagnostic, error) {
	fset := token.NewFileSet()
	mapper := &posMapper{
		fset:        fset,
		overlays:    make(map[string]gxOverlay),
		displayPath: make(map[string]string),
	}

	var units []*parsedPkgUnit
	unitByImport := make(map[string]*parsedPkgUnit)
	externalImports := make(map[string]bool)

	for _, dir := range dirs {
		unit, err := parsePackageDir(bctx, fset, mapper, modRoot, modPath, dir, sel.displayDirs[dir], opt)
		if err != nil {
			return nil, err
		}
		if unit == nil {
			continue
		}
		units = append(units, unit)
		unitByImport[unit.importPath] = unit
	}
	if len(units) == 0 {
		return nil, nil
	}

	for _, u := range units {
		for imp := range u.imports {
			if imp != "C" && imp != "unsafe" && unitByImport[imp] == nil {
				externalImports[imp] = true
			}
		}
		for imp := range u.xImports {
			if imp != "C" && imp != "unsafe" && unitByImport[imp] == nil {
				externalImports[imp] = true
			}
		}
	}

	exports, err := loadCompiledExports(execDir, modRoot, units, externalImports)
	if err != nil {
		return nil, err
	}

	gcImp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file := exports[path]
		if file == "" {
			return nil, fmt.Errorf("missing compiled export for %s", path)
		}
		return os.Open(file)
	})
	imp := &batchImporter{
		gcImp: gcImp,
		mem:   make(map[string]*types.Package, len(units)),
	}

	ordered := topoSortUnits(units, unitByImport)
	var out []Diagnostic

	for _, u := range ordered {
		out = append(out, checkGX1009Files(mapper, opt.Catalog, u.gxFiles)...)
		strictTypes := modRoot != "" || u.hasGoFiles
		if len(u.files) > 0 {
			info := newTypesInfo()
			var firstTypeErr error
			cfg := &types.Config{
				Importer:    imp,
				FakeImportC: true,
				Error: func(err error) {
					if firstTypeErr == nil {
						firstTypeErr = formatTypeCheckError(mapper, err)
					}
				},
			}
			checked, _ := cfg.Check(u.importPath, fset, u.files, info)
			if strictTypes && firstTypeErr != nil {
				return nil, firstTypeErr
			}
			if checked != nil {
				if exports[u.importPath] == "" {
					imp.mem[u.importPath] = checked
				}
				out = append(out, analyzePackage(mapper, u.files, checked, info)...)
			}
		}

		if len(u.xtestFiles) > 0 {
			xInfo := newTypesInfo()
			var firstXErr error
			cfg := &types.Config{
				Importer:    imp,
				FakeImportC: true,
				Error: func(err error) {
					if firstXErr == nil {
						firstXErr = formatTypeCheckError(mapper, err)
					}
				},
			}
			xPath := u.importPath + "_test"
			checkedX, _ := cfg.Check(xPath, fset, u.xtestFiles, xInfo)
			if strictTypes && firstXErr != nil {
				return nil, firstXErr
			}
			if checkedX != nil {
				out = append(out, analyzePackage(mapper, u.xtestFiles, checkedX, xInfo)...)
			}
		}
	}

	return out, nil
}

func parsePackageDir(
	bctx *build.Context,
	fset *token.FileSet,
	mapper *posMapper,
	modRoot, modPath, dir, dispDir string,
	opt Options,
) (*parsedPkgUnit, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	gxStems := make(map[string]string) // stem -> filename.gx
	var gxNames []string
	var goNames []string

	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		switch {
		case strings.HasSuffix(name, ".gx"):
			stem := strings.TrimSuffix(name, ".gx")
			gxStems[stem] = name
			gxNames = append(gxNames, name)
		case strings.HasSuffix(name, ".go"):
			goNames = append(goNames, name)
		}
	}
	sort.Strings(gxNames)
	sort.Strings(goNames)

	if len(gxNames) == 0 && len(goNames) == 0 {
		return nil, nil
	}

	joinDisplay := func(name string) string {
		if dispDir == "" || dispDir == "." {
			return name
		}
		return filepath.Join(dispDir, name)
	}

	unit := &parsedPkgUnit{
		absDir:     dir,
		importPath: computeImportPath(modRoot, modPath, dir),
		imports:    make(map[string]bool),
		xImports:   make(map[string]bool),
	}

	if len(gxNames) > 0 {
		peers, err := compiler.IndexDirectoryPeers(dir, opt.Catalog)
		if err != nil {
			return nil, err
		}
		for _, gxName := range gxNames {
			absGX := filepath.Join(dir, gxName)
			rawGX, err := os.ReadFile(absGX)
			if err != nil {
				return nil, err
			}
			res, err := compiler.CompileFileWithOptions(gxName, rawGX, compiler.CompileOptions{
				Catalog:        opt.Catalog,
				PeerComponents: peers,
				BaseDir:        dir,
			})
			if err != nil {
				return nil, compiler.QualifyFileError(joinDisplay(gxName), gxName, err)
			}
			if gxAST, perr := compiler.Parse(gxName, string(rawGX)); perr == nil {
				unit.gxFiles = append(unit.gxFiles, parsedGXFile{
					absPath:     absGX,
					displayPath: joinDisplay(gxName),
					ast:         gxAST,
				})
			}
			stem := strings.TrimSuffix(gxName, ".gx")
			synthGoPath := filepath.Join(dir, stem+"_gx.go")
			f, err := parser.ParseFile(fset, synthGoPath, res.GoCode, parser.ParseComments)
			if err != nil {
				return nil, fmt.Errorf("%s: generated Go parse error: %w", joinDisplay(gxName), err)
			}
			mapper.overlays[synthGoPath] = gxOverlay{
				displayGXPath: joinDisplay(gxName),
				absGXPath:     absGX,
				sourceMap:     res.SourceMap,
			}
			if unit.pkgName == "" {
				unit.pkgName = f.Name.Name
			}
			unit.files = append(unit.files, f)
			collectFileImports(f, unit.imports)

			// If a stateful .gx component has not yet scaffolded its companion <stem>.go on disk,
			// feed its one-time StateScaffold in memory so pre-generate `gx check` type-checks cleanly.
			if len(res.StateScaffold) > 0 && res.StateFilename != "" {
				companionPath := filepath.Join(dir, res.StateFilename)
				if _, statErr := os.Stat(companionPath); os.IsNotExist(statErr) {
					sf, parseErr := parser.ParseFile(fset, companionPath, res.StateScaffold, parser.ParseComments)
					if parseErr == nil {
						mapper.displayPath[companionPath] = joinDisplay(res.StateFilename)
						unit.files = append(unit.files, sf)
						collectFileImports(sf, unit.imports)
					}
				}
			}
		}
	}

	var testCandidates []string
	for _, goName := range goNames {
		if strings.HasSuffix(goName, "_gx.go") {
			stem := strings.TrimSuffix(goName, "_gx.go")
			if _, hasGX := gxStems[stem]; hasGX {
				// Overlaid in memory by live .gx CompileResult.GoCode.
				continue
			}
		}
		isTest := strings.HasSuffix(goName, "_test.go")
		if isTest && !opt.IncludeTests {
			continue
		}
		ok, err := bctx.MatchFile(dir, goName)
		if err != nil || !ok {
			continue
		}
		if isTest {
			testCandidates = append(testCandidates, goName)
			continue
		}

		absGo := filepath.Join(dir, goName)
		f, err := parser.ParseFile(fset, absGo, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		mapper.displayPath[absGo] = joinDisplay(goName)
		if unit.pkgName == "" {
			unit.pkgName = f.Name.Name
		}
		unit.hasGoFiles = true
		unit.files = append(unit.files, f)
		collectFileImports(f, unit.imports)
	}

	for _, testName := range testCandidates {
		absGo := filepath.Join(dir, testName)
		f, err := parser.ParseFile(fset, absGo, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		mapper.displayPath[absGo] = joinDisplay(testName)
		if unit.pkgName == "" {
			unit.pkgName = strings.TrimSuffix(f.Name.Name, "_test")
		}
		if strings.HasSuffix(f.Name.Name, "_test") && f.Name.Name != unit.pkgName {
			unit.xtestFiles = append(unit.xtestFiles, f)
			collectFileImports(f, unit.xImports)
		} else {
			unit.files = append(unit.files, f)
			collectFileImports(f, unit.imports)
		}
	}

	if len(unit.files) == 0 && len(unit.xtestFiles) == 0 {
		return nil, nil
	}
	return unit, nil
}

func computeImportPath(modRoot, modPath, dir string) string {
	if modRoot != "" && modPath != "" {
		if rel, err := filepath.Rel(modRoot, dir); err == nil {
			rel = filepath.ToSlash(rel)
			if rel == "." || rel == "" {
				return modPath
			}
			if !strings.HasPrefix(rel, "../") && rel != ".." {
				return modPath + "/" + rel
			}
		}
	}
	return "gxvet/" + filepath.Base(dir)
}

func collectFileImports(f *ast.File, dst map[string]bool) {
	for _, imp := range f.Imports {
		if imp.Path == nil {
			continue
		}
		if p, err := strconv.Unquote(imp.Path.Value); err == nil && p != "" {
			dst[p] = true
		}
	}
}

func loadCompiledExports(
	execDir, modRoot string,
	units []*parsedPkgUnit,
	externalImports map[string]bool,
) (map[string]string, error) {
	exports := make(map[string]string)
	var patterns []string
	seenPattern := make(map[string]bool)

	addPattern := func(p string) {
		if p != "" && !seenPattern[p] {
			seenPattern[p] = true
			patterns = append(patterns, p)
		}
	}

	if modRoot != "" {
		for _, u := range units {
			if hasOnDiskGoFile(u.absDir) {
				if rel, err := filepath.Rel(modRoot, u.absDir); err == nil {
					rel = filepath.ToSlash(rel)
					if rel == "." || rel == "" {
						addPattern(".")
					} else if !strings.HasPrefix(rel, "../") && rel != ".." {
						addPattern("./" + rel)
					}
				}
			}
		}
	}
	for imp := range externalImports {
		addPattern(imp)
	}
	sort.Strings(patterns)
	if len(patterns) == 0 {
		return exports, nil
	}

	args := append([]string{"list", "-e", "-export", "-deps", "-json"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = execDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	dec := json.NewDecoder(stdout)
	for {
		var pkg listedPackage
		err := dec.Decode(&pkg)
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		path := stripGoListVariant(pkg.ImportPath)
		if pkg.Export != "" && exports[path] == "" {
			exports[path] = pkg.Export
		}
	}
	if err := cmd.Wait(); err != nil {
		if len(exports) == 0 {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				return nil, fmt.Errorf("go list -export: %s", msg)
			}
			return nil, fmt.Errorf("go list -export: %w", err)
		}
	}
	return exports, nil
}

func hasOnDiskGoFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".go") && !strings.HasSuffix(ent.Name(), "_test.go") {
			return true
		}
	}
	return false
}

func stripGoListVariant(importPath string) string {
	if base, _, ok := strings.Cut(importPath, " ["); ok {
		return base
	}
	return importPath
}

func topoSortUnits(units []*parsedPkgUnit, byImport map[string]*parsedPkgUnit) []*parsedPkgUnit {
	if len(units) <= 1 {
		return units
	}
	visited := make(map[*parsedPkgUnit]uint8, len(units)) // 0=unvisited, 1=visiting, 2=done
	out := make([]*parsedPkgUnit, 0, len(units))
	var visit func(u *parsedPkgUnit)
	visit = func(u *parsedPkgUnit) {
		if visited[u] != 0 {
			return
		}
		visited[u] = 1
		var deps []string
		for imp := range u.imports {
			if byImport[imp] != nil && byImport[imp] != u {
				deps = append(deps, imp)
			}
		}
		sort.Strings(deps)
		for _, imp := range deps {
			visit(byImport[imp])
		}
		visited[u] = 2
		out = append(out, u)
	}
	for _, u := range units {
		visit(u)
	}
	return out
}

func formatTypeCheckError(mapper *posMapper, err error) error {
	if te, ok := err.(types.Error); ok && te.Pos.IsValid() {
		_, dispFile, line, col := mapper.resolve(te.Pos)
		return fmt.Errorf("%s:%d:%d: %s", dispFile, line, col, te.Msg)
	}
	return err
}

func newTypesInfo() *types.Info {
	return &types.Info{
		Types:      make(map[ast.Expr]types.TypeAndValue),
		Instances:  make(map[*ast.Ident]types.Instance),
		Defs:       make(map[*ast.Ident]types.Object),
		Uses:       make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
}
