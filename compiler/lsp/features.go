package lsp

// formatting (gx fmt), documentColor/colorPresentation, codeLens, signatureHelp,
// and inlay hints. New code (gx tooling).

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"regexp"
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

var (
	reHexColor  = regexp.MustCompile(`#(?:[0-9A-Fa-f]{8}|[0-9A-Fa-f]{6}|[0-9A-Fa-f]{3,4})\b`)
	reStyleOpen = regexp.MustCompile(`<style\b[^>]*>`)
)

// styleBlocks returns the byte spans of every <style>...</style> body.
func styleBlocks(text []byte) [][2]int {
	var out [][2]int
	for _, loc := range reStyleOpen.FindAllIndex(text, -1) {
		end := strings.Index(string(text[loc[1]:]), "</style>")
		if end < 0 {
			end = len(text) - loc[1]
		}
		out = append(out, [2]int{loc[1], loc[1] + end})
	}
	return out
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
	for _, blk := range styleBlocks(d.text) {
		body := maskStyleStrings(d.text[blk[0]:blk[1]])
		for _, loc := range reHexColor.FindAllIndex(body, -1) {
			if c, ok := parseHexColor(string(body[loc[0]:loc[1]])); ok {
				out = append(out, ColorInformation{Range: rangeAt(d.text, blk[0]+loc[0], blk[0]+loc[1]), Color: rgbaColor(c)})
			}
		}
		for _, loc := range reTokenRef.FindAllIndex(body, -1) {
			name := strings.TrimRight(string(body[loc[0]:loc[1]]), ".-")
			if t, ok := s.opts.Catalog.LookupColorToken(name); ok {
				out = append(out, ColorInformation{Range: rangeAt(d.text, blk[0]+loc[0], blk[0]+loc[0]+len(name)), Color: rgbaColor(t.DarkRGBA)})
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

var reGoTestFunc = regexp.MustCompile(`(?m)^func\s+(Test[A-Za-z0-9_]+)\s*\(\s*[A-Za-z_]\w*\s+\*testing\.T\s*\)`)

type pkgTestIndex struct {
	hasTests   bool
	isGodotPkg bool
	funcs      []goTestFunc
}

type goTestFunc struct {
	name string
	body string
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
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || strings.HasSuffix(ent.Name(), "_gx.go") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			continue
		}
		src := string(raw)
		if strings.Contains(src, `"graphics.gd/`) {
			idx.isGodotPkg = true
		}
		if !strings.HasSuffix(ent.Name(), "_test.go") {
			continue
		}
		idx.hasTests = true
		matches := reGoTestFunc.FindAllStringSubmatchIndex(src, -1)
		for i, m := range matches {
			end := len(src)
			if i+1 < len(matches) {
				end = matches[i+1][0]
			}
			idx.funcs = append(idx.funcs, goTestFunc{name: src[m[2]:m[3]], body: src[m[0]:end]})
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
		if strings.Contains(fn.body, compName) {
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

var reEventVar = regexp.MustCompile(`\$event\b`)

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
			_, ae := attrSpan(d.text, a)
			end := openTagEnd(d.text, compilerPosOffset(d.text, el.Pos))
			seg := d.text[ae:min(end, len(d.text))]
			for _, loc := range reEventVar.FindAllIndex(seg, -1) {
				pos := ae + loc[1]
				if pos >= lo && pos <= hi {
					out = append(out, InlayHint{Position: posAt(d.text, pos), Label: ": " + payload, Kind: 1})
				}
				break
			}
		}
		if sig, ok := comps[el.Tag]; ok {
			for _, ns := range el.NamedSlots {
				pd, ok := sig.Params[ns.Name]
				if ns.LetVar == "" || !ok || pd.SlotArgType == "" {
					continue
				}
				if s0, e0, found := findInLine(d.text, ns.Line, "let:"+ns.LetVar); found && s0 >= lo && e0 <= hi {
					out = append(out, InlayHint{Position: posAt(d.text, e0), Label: ": " + pd.SlotArgType, Kind: 1})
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
