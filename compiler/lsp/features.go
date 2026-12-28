package lsp

// formatting (gx fmt), documentColor/colorPresentation, codeLens, signatureHelp,
// and inlay hints. New code (gx tooling).

import (
	"context"
	"go/ast"
	goparser "go/parser"
	"go/scanner"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/style"
)

func (s *server) formatting(_ context.Context, p DocumentFormattingParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	out, err := compiler.Format(d.base(), d.text)
	if err != nil {
		return []TextEdit{}, nil // unparsable buffers are left untouched.
	}
	if string(out) == string(d.text) {
		return []TextEdit{}, nil
	}
	return []TextEdit{{Range: rangeAt(d.text, 0, len(d.text)), NewText: string(out)}}, nil
}

func rgbaColor(c style.RGBA) Color {
	return Color{Red: float64(c.R) / 255, Green: float64(c.G) / 255, Blue: float64(c.B) / 255, Alpha: float64(c.A) / 255}
}

func parseHexColor(h string) (style.RGBA, bool) {
	h = strings.TrimPrefix(h, "#")
	switch len(h) {
	case 3:
		v, err := strconv.ParseUint(h, 16, 16)
		if err != nil {
			return style.RGBA{}, false
		}
		return style.RGBA{R: uint8((v>>8)&0xF) * 0x11, G: uint8((v>>4)&0xF) * 0x11, B: uint8(v&0xF) * 0x11, A: 0xFF}, true
	case 4:
		v, err := strconv.ParseUint(h, 16, 16)
		if err != nil {
			return style.RGBA{}, false
		}
		return style.RGBA{R: uint8((v>>12)&0xF) * 0x11, G: uint8((v>>8)&0xF) * 0x11, B: uint8((v>>4)&0xF) * 0x11, A: uint8(v&0xF) * 0x11}, true
	case 6:
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return style.RGBA{}, false
		}
		return style.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xFF}, true
	case 8:
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return style.RGBA{}, false
		}
		return style.RGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}, true
	}
	return style.RGBA{}, false
}

func (s *server) documentColor(_ context.Context, p struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	out := []ColorInformation{}
	if d == nil || !d.isGX() {
		return out, nil
	}
	ast := mustAST(d)
	for i := range ast.Components {
		for _, sb := range ast.Components[i].StyleBlocks {
			for _, vt := range compiler.TokenizeStyle(d.text, sb.BodySpan) {
				switch vt.Kind {
				case compiler.StyleTokHexColor:
					if c, ok := parseHexColor(string(vt.Span.Slice(d.text))); ok {
						out = append(out, ColorInformation{Range: rangeAt(d.text, vt.Span.Start, vt.Span.End), Color: rgbaColor(c)})
					}
				case compiler.StyleTokDesignToken:
					name := strings.TrimRight(string(vt.Span.Slice(d.text)), ".-")
					if t, ok := s.opts.Catalog.LookupColorToken(name); ok {
						out = append(out, ColorInformation{Range: rangeAt(d.text, vt.Span.Start, vt.Span.Start+len(name)), Color: rgbaColor(t.DarkRGBA)})
					}
				}
			}
		}
	}
	return out, nil
}

func to8(f float64) uint8 { return uint8(math.Round(math.Max(0, math.Min(1, f)) * 255)) }

func (s *server) colorPresentation(_ context.Context, p ColorPresentationParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil {
		return []ColorPresentation{}, nil
	}
	c := style.RGBA{R: to8(p.Color.Red), G: to8(p.Color.Green), B: to8(p.Color.Blue), A: to8(p.Color.Alpha)}
	var out []ColorPresentation
	for _, t := range s.opts.Catalog.ColorTokens() {
		if t.DarkRGBA == c {
			out = append(out, ColorPresentation{Label: t.Name, TextEdit: &TextEdit{Range: p.Range, NewText: t.Name}})
		}
	}
	h := hexOf(c)
	out = append(out, ColorPresentation{Label: h, TextEdit: &TextEdit{Range: p.Range, NewText: h}})
	return out, nil
}

// CodeLens / client command identifiers (implemented by editors/vscode-gx).
const (
	cmdOpenCompanion = "gx.openCompanionGo"
	cmdOpenGenerated = "gx.openGeneratedGo"
	cmdDebugTest     = "gx.debugComponentTest"
	cmdDebugGodot    = "gx.debugGodot48"
)

type pkgTestIndex struct {
	hasTests   bool
	isGodotPkg bool
	funcs      []goTestFunc
}

type goTestFunc struct {
	name string
	body string
}

func isTestingTFuncDecl(fd *ast.FuncDecl) bool {
	if fd.Recv != nil || fd.Body == nil || !strings.HasPrefix(fd.Name.Name, "Test") || len(fd.Name.Name) <= 4 {
		return false
	}
	if fd.Type.Params == nil || len(fd.Type.Params.List) != 1 || len(fd.Type.Params.List[0].Names) > 1 {
		return false
	}
	star, ok := fd.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return false
	}
	pkgID, ok := sel.X.(*ast.Ident)
	return ok && pkgID.Name == "testing"
}

func hasGoIdent(src, target string) bool {
	if src == "" || target == "" {
		return false
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var sc scanner.Scanner
	sc.Init(file, []byte(src), func(_ token.Position, _ string) {}, 0)
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			return false
		}
		if tok == token.IDENT && lit == target {
			return true
		}
	}
}

func inspectDirTests(dir string) pkgTestIndex {
	var idx pkgTestIndex
	for cur, depth := dir, 0; depth < 4 && cur != "" && cur != "."; depth++ {
		if _, err := os.Stat(filepath.Join(cur, "graphics", "project.godot")); err == nil {
			idx.isGodotPkg = true
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	entries, _ := os.ReadDir(dir)
	fset := token.NewFileSet()
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || strings.HasSuffix(ent.Name(), "_gx.go") {
			continue
		}
		fullPath := filepath.Join(dir, ent.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		af, _ := goparser.ParseFile(fset, fullPath, raw, 0)
		if af != nil {
			for _, imp := range af.Imports {
				if p, err := strconv.Unquote(imp.Path.Value); err == nil && strings.HasPrefix(p, "graphics.gd/") {
					idx.isGodotPkg = true
				}
			}
		}
		if !strings.HasSuffix(ent.Name(), "_test.go") {
			continue
		}
		idx.hasTests = true
		if af == nil {
			continue
		}
		for _, decl := range af.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || !isTestingTFuncDecl(fd) {
				continue
			}
			s := fset.Position(fd.Body.Pos()).Offset
			e := fset.Position(fd.Body.End()).Offset
			if s >= 0 && e <= len(raw) && s < e {
				idx.funcs = append(idx.funcs, goTestFunc{name: fd.Name.Name, body: string(raw[s:e])})
			}
		}
	}
	return idx
}

// matchComponentTests picks a `-test.run` regex for compName among dir's Test*
// functions, returning "" when no specific match is found so `go test` runs all
// tests in the package instead of exiting with "no tests to run".
func matchComponentTests(funcs []goTestFunc, compName string) string {
	if len(funcs) == 0 || compName == "" {
		return ""
	}
	short := ""
	if len(compName) > 2 && compName[0] == 'T' && compName[1] >= 'A' && compName[1] <= 'Z' {
		short = compName[1:]
	}
	var byName, byBody []string
	for _, fn := range funcs {
		if strings.Contains(fn.name, compName) || (short != "" && strings.Contains(fn.name, short)) {
			byName = append(byName, fn.name)
			continue
		}
		if hasGoIdent(fn.body, compName) {
			byBody = append(byBody, fn.name)
		}
	}
	picked := byName
	if len(picked) == 0 {
		picked = byBody
	}
	if len(picked) == 0 {
		return ""
	}
	return "^(" + strings.Join(picked, "|") + ")$"
}

func (s *server) codeLens(_ context.Context, p struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	out := []CodeLens{}
	if d == nil || !d.isGX() {
		return out, nil
	}
	ast := mustAST(d)
	companion := companionPath(d.path)
	_, compErr := os.Stat(companion)
	ti := inspectDirTests(d.dir())
	for i := range ast.Components {
		c := &ast.Components[i]
		r := componentNameRange(d.text, c)
		arg := map[string]string{"component": c.Name}
		if compErr == nil || c.HasState {
			out = append(out, CodeLens{Range: r, Command: &Command{
				Title: "Open Companion State (" + filepath.Base(companion) + ")", Command: cmdOpenCompanion, Arguments: []any{d.uri, arg}}})
		}
		out = append(out, CodeLens{Range: r, Command: &Command{
			Title: "Open Generated AOT (" + filepath.Base(generatedPath(d.path)) + ")", Command: cmdOpenGenerated, Arguments: []any{d.uri, arg}}})
		switch {
		case ti.isGodotPkg:
			out = append(out, CodeLens{Range: r, Command: &Command{
				Title: "Debug in Godot 4.8", Command: cmdDebugGodot, Arguments: []any{d.uri, arg}}})
		case ti.hasTests:
			darg := map[string]string{"component": c.Name}
			if run := matchComponentTests(ti.funcs, c.Name); run != "" {
				darg["testRun"] = run
			}
			out = append(out, CodeLens{Range: r, Command: &Command{
				Title: "Debug Component Tests", Command: cmdDebugTest, Arguments: []any{d.uri, darg}}})
		}
	}
	return out, nil
}

func (s *server) signatureHelp(ctx context.Context, p TextDocumentPositionParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	if d == nil || !d.isGX() {
		return nil, nil
	}
	if res, ok := s.goSignatureHelp(ctx, d, offsetAt(d.text, p.Position)); ok {
		return res, nil
	}
	return nil, nil
}

// inlayHint emits native `$event: T` and scoped-slot `let:x: T` hints plus
// gopls hints that map into .gx expressions.
func (s *server) inlayHint(ctx context.Context, p InlayHintParams) (any, error) {
	d := s.ws.get(p.TextDocument.URI)
	out := []InlayHint{}
	s.mu.Lock()
	enabled := s.inlayHints
	s.mu.Unlock()
	if d == nil || !d.isGX() || !enabled {
		return out, nil
	}
	cat := s.opts.Catalog
	ast := mustAST(d)
	comps := s.ws.allComponents(d)
	lo, hi := offsetAt(d.text, p.Range.Start), offsetAt(d.text, p.Range.End)
	if hi <= lo {
		hi = len(d.text)
	}
	walkElements(ast, func(_ *compiler.ComponentDecl, el *compiler.ElementNode) {
		for _, a := range el.Attrs {
			if a.Kind != compiler.AttrEvent {
				continue
			}
			payload := ""
			if ev, ok := cat.LookupEvent(a.Name); ok && !ev.IsAction {
				if _, native := cat.LookupWidget(el.Tag); native {
					payload = ev.PayloadType
				}
			}
			if sig, ok := comps[el.Tag]; ok && payload == "" {
				payload = sig.Params[a.Name].OutArgType
			}
			if payload == "" {
				continue
			}
			emitted := false
			scanImplicitGoVars(d.text, a.InnerValueSpan, func(name string, _, end int) {
				if !emitted && name == "$event" {
					emitted = true
					if end >= lo && end <= hi {
						out = append(out, InlayHint{Position: posAt(d.text, end), Label: ": " + payload, Kind: 1})
					}
				}
			})
		}
		if sig, ok := comps[el.Tag]; ok {
			for _, ns := range el.NamedSlots {
				pd, ok := sig.Params[ns.Name]
				if ns.LetVar == "" || !ok || pd.SlotArgType == "" || ns.LetAttrSpan.IsEmpty() {
					continue
				}
				if ns.LetAttrSpan.Start >= lo && ns.LetAttrSpan.End <= hi {
					out = append(out, InlayHint{Position: posAt(d.text, ns.LetAttrSpan.End), Label: ": " + pd.SlotArgType, Kind: 1})
				}
			}
		}
	})
	for _, h := range s.goInlayHints(ctx, d) {
		off := offsetAt(d.text, h.Position)
		if off >= lo && off <= hi {
			out = append(out, h)
		}
	}
	return out, nil
}
