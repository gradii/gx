// Package vet implements gx's zero-dependency static role-flow analyzer for Go
// and in-memory AOT-compiled .gx components.
//
// It relies exclusively on Go's standard library (go/parser, go/ast, go/token,
// go/types, go/importer, and `go list -export`) and reports only deterministic,
// zero-false-positive reactive, DI, repeater-key, slice-signal, concurrency, and
// pointer-filter conflict violations (GX1001..GX1004, GX1006..GX1009).
package vet

import (
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"sort"
	"strings"

	"github.com/gradii/gx/compiler"
)

const (
	CodeSetupRead               = "GX1001"
	CodeTrackedWrite            = "GX1002"
	CodeDIOutsideSetup          = "GX1003"
	CodeTrackedAlloc            = "GX1004"
	CodeBadRepeaterKey          = "GX1006"
	CodeSliceNoEqual            = "GX1007"
	CodeGoroutineUI             = "GX1008"
	CodeIgnoredMouseInteraction = "GX1009"
)

// Diagnostic represents one static finding mapped to a .go or .gx source coordinate.
type Diagnostic struct {
	File    string
	Line    int
	Col     int
	Code    string
	Message string
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s:%d:%d: [%s] %s", d.File, d.Line, d.Col, d.Code, d.Message)
}

// Options configures a static vet pass.
type Options struct {
	IncludeTests bool
	Catalog      *compiler.Catalog
}

// Check loads, type-checks, and analyzes all Go and .gx packages matched by roots.
// In-memory .gx compilation overlays any on-disk *_gx.go files without writing to disk,
// and diagnostics inside generated .gx expressions map back to .gx:line:col.
func Check(roots []string, opts ...Options) ([]Diagnostic, error) {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Catalog == nil {
		opt.Catalog = compiler.DefaultCatalog()
	}
	if len(roots) == 0 {
		roots = []string{"."}
	}

	diags, err := loadAndAnalyze(roots, opt)
	if err != nil {
		return nil, err
	}
	sortDiagnostics(diags)
	return diags, nil
}

func sortDiagnostics(diags []Diagnostic) {
	sort.Slice(diags, func(i, j int) bool {
		a, b := diags[i], diags[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Message < b.Message
	})
}

type gxOverlay struct {
	displayGXPath string
	absGXPath     string
	sourceMap     compiler.SourceMap
}

type posMapper struct {
	fset        *token.FileSet
	overlays    map[string]gxOverlay        // abs synthetic *_gx.go path -> gxOverlay
	displayPath map[string]string           // abs .go path -> user-facing display path
	ignoreCache map[string]map[int][]string // abs .go/.gx path -> 1-based line -> ignored GX100X codes
}

func (m *posMapper) isIgnored(absFile string, line int, code string) bool {
	if absFile == "" || line < 1 || code == "" {
		return false
	}
	if m.ignoreCache == nil {
		m.ignoreCache = make(map[string]map[int][]string)
	}
	byLine, ok := m.ignoreCache[absFile]
	if !ok {
		byLine = parseIgnoreDirectives(absFile)
		m.ignoreCache[absFile] = byLine
	}
	for _, c := range byLine[line] {
		if c == code {
			return true
		}
	}
	return false
}

type lineCommentSpan struct {
	line       int
	body       string
	standalone bool
}

func collectLineComments(absFile string, raw []byte, li *compiler.LineIndex) ([]lineCommentSpan, map[int]bool) {
	var list []lineCommentSpan
	standaloneLines := make(map[int]bool)
	record := func(sp compiler.Span) {
		slice := sp.Slice(raw)
		if len(slice) < 2 || slice[0] != '/' || slice[1] != '/' {
			return
		}
		ln, _ := li.LineCol(sp.Start)
		lb := li.LineBounds(raw, ln)
		standalone := strings.TrimSpace(string(raw[lb.Start:sp.Start])) == ""
		if standalone {
			standaloneLines[ln] = true
		}
		list = append(list, lineCommentSpan{
			line:       ln,
			body:       string(slice[2:]),
			standalone: standalone,
		})
	}
	scanGoSpan := func(sp compiler.Span) {
		sub := sp.Slice(raw)
		if len(sub) == 0 {
			return
		}
		fset := token.NewFileSet()
		file := fset.AddFile("", fset.Base(), len(sub))
		var sc scanner.Scanner
		sc.Init(file, sub, func(_ token.Position, _ string) {}, scanner.ScanComments)
		for {
			pos, tok, lit := sc.Scan()
			if tok == token.EOF {
				break
			}
			if tok == token.COMMENT && strings.HasPrefix(lit, "//") {
				off := sp.Start + file.Offset(pos)
				record(compiler.Span{Start: off, End: off + len(lit)})
			}
		}
	}

	if strings.HasSuffix(absFile, ".gx") {
		for _, tok := range compiler.TokenizeTemplate(raw) {
			switch tok.Kind {
			case compiler.TokComment:
				record(tok.Span)
			case compiler.TokStyleBody:
				for _, st := range compiler.TokenizeStyle(raw, tok.Span) {
					if st.Kind == compiler.StyleTokComment {
						record(st.Span)
					}
				}
			case compiler.TokGoExpr, compiler.TokBlockParam:
				scanGoSpan(tok.Span)
			}
		}
	} else {
		scanGoSpan(compiler.Span{Start: 0, End: len(raw)})
	}
	return list, standaloneLines
}

func parseIgnoreDirectives(absFile string) map[int][]string {
	raw, err := os.ReadFile(absFile)
	if err != nil || len(raw) == 0 {
		return nil
	}
	li := compiler.NewLineIndex(raw)
	lineCount := li.LineCount()
	comments, standaloneLines := collectLineComments(absFile, raw, li)
	var out map[int][]string

	addCodes := func(line1Based int, codes []string) {
		if len(codes) == 0 || line1Based < 1 {
			return
		}
		if out == nil {
			out = make(map[int][]string)
		}
		out[line1Based] = append(out[line1Based], codes...)
	}

	for _, c := range comments {
		codes := extractGXIgnoreCodes(c.body)
		if len(codes) == 0 {
			continue
		}
		if !c.standalone {
			// Inline trailing comment: `victim.Set(1) //gx:ignore GX1002`
			addCodes(c.line, codes)
			continue
		}
		// Standalone preceding comment line: attaches to the next non-comment line.
		target := c.line + 1
		for target <= lineCount && standaloneLines[target] {
			target++
		}
		if target <= lineCount {
			addCodes(target, codes)
		}
	}
	return out
}

func extractGXIgnoreCodes(commentBody string) []string {
	trimmed := strings.TrimSpace(commentBody)
	if !strings.HasPrefix(trimmed, "gx:ignore") {
		return nil
	}
	rest := trimmed[len("gx:ignore"):]
	if len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
		return nil
	}
	tokens := strings.FieldsFunc(strings.TrimSpace(rest), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\r'
	})
	var codes []string
	for _, tok := range tokens {
		if !isGXRuleCode(tok) {
			break
		}
		codes = append(codes, tok)
	}
	return codes
}

func isGXRuleCode(tok string) bool {
	if len(tok) != 6 || !strings.HasPrefix(tok, "GX100") {
		return false
	}
	d := tok[5]
	return d >= '1' && d <= '9'
}

func (m *posMapper) resolve(pos token.Pos) (absFile, displayFile string, line, col int) {
	raw := m.fset.PositionFor(pos, false)
	if ov, ok := m.overlays[raw.Filename]; ok {
		if gxPos, ok := ov.sourceMap.MapGoPosToGX(raw.Line, raw.Column); ok {
			return ov.absGXPath, ov.displayGXPath, gxPos.Line, gxPos.Col
		}
		bestLine, bestCol := 0, 1
		bestGoLine := -1
		for _, sp := range ov.sourceMap.Mappings {
			if sp.GoStart.Line <= raw.Line && sp.GoStart.Line > bestGoLine {
				bestGoLine = sp.GoStart.Line
				bestLine = sp.GXStart.Line
				bestCol = sp.GXStart.Col
			}
		}
		if bestLine > 0 {
			return ov.absGXPath, ov.displayGXPath, bestLine, bestCol
		}
		adj := m.fset.PositionFor(pos, true)
		if adj.Line > 0 {
			c := adj.Column
			if c < 1 {
				c = 1
			}
			return ov.absGXPath, ov.displayGXPath, adj.Line, c
		}
		return ov.absGXPath, ov.displayGXPath, 1, 1
	}

	disp := raw.Filename
	if d, ok := m.displayPath[raw.Filename]; ok {
		disp = d
	}
	ln := raw.Line
	if ln < 1 {
		ln = 1
	}
	cl := raw.Column
	if cl < 1 {
		cl = 1
	}
	return raw.Filename, disp, ln, cl
}
