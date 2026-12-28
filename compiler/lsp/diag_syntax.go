package lsp

// Layer 1 (syntax / <style>) diagnostics and compiler error mapping.
// Maps compiler.ParseRecover diagnostics, exact <style> AST/StyleToken Spans,
// and fail-fast CompileFileWithOptions errors onto exact UTF-16 ranges.

import (
	"encoding/json"
	"go/scanner"
	"go/token"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gradii/gx/compiler"
)

const (
	srcSyntax   = "gx"
	srcContract = "gx-catalog"
	srcVet      = "gx-vet"
	srcTypes    = "go/types"
	srcGopls    = "gopls"
)

// diagData carries Quick-Fix metadata in Diagnostic.Data.
type diagData struct {
	Fix         string `json:"fix,omitempty"`         // "replace", "sliceSignal", "scheduleAsync", "scaffoldState"
	Replacement string `json:"replacement,omitempty"` // replace: new text for Diagnostic.Range
	Component   string `json:"component,omitempty"`
}

func withData(d Diagnostic, data diagData) Diagnostic {
	b, _ := json.Marshal(data)
	d.Data = b
	return d
}

var (
	reFileLineCol = regexp.MustCompile(`^(?:[^\s:]+\.gx|<[^>]+>):(\d+)(?::(\d+))?:\s*(.*)$`)
	reLineOnly    = regexp.MustCompile(`^line (\d+):\s*(.*)$`)
	reQuoted      = regexp.MustCompile(`"([^"]+)"`)
	reAngleTag    = regexp.MustCompile(`<(/?:?[A-Za-z_][\w.]*)`)
	reAttrRef     = regexp.MustCompile(`(@(?:tween:|transition:)?[A-Za-z_][\w]*|(?:model|class|raw):[A-Za-z_][\w-]*)`)
	reTokenRef    = regexp.MustCompile(`\$[A-Za-z_][\w.\-]*`)
)

// splitCompilerError extracts (line, col, message) from a compiler error string.
func splitCompilerError(msg string) (line, col int, rest string) {
	msg = strings.TrimSpace(msg)
	if i := strings.Index(msg, "\n"); i >= 0 {
		msg = msg[:i]
	}
	if idx := strings.LastIndex(msg, ".gx:"); idx >= 0 {
		start := strings.LastIndexAny(msg[:idx], " \t") + 1
		if m := reFileLineCol.FindStringSubmatch(msg[start:]); m != nil {
			line, _ = strconv.Atoi(m[1])
			col, _ = strconv.Atoi(m[2])
			return line, col, m[3]
		}
	}
	if m := reFileLineCol.FindStringSubmatch(msg); m != nil {
		line, _ = strconv.Atoi(m[1])
		col, _ = strconv.Atoi(m[2])
		return line, col, m[3]
	}
	if m := reLineOnly.FindStringSubmatch(msg); m != nil {
		line, _ = strconv.Atoi(m[1])
		return line, 0, m[2]
	}
	return 1, 0, msg
}

// narrowRange picks the most specific non-comment span on a line that a codegen error message refers to.
func narrowRange(text []byte, line, col int, msg string) Range {
	if col > 0 {
		s, e := lineBounds(text, line)
		off := min(s+col-1, e)
		ws, we := wordAt(text, off, ".:@$-")
		if we > ws {
			return rangeAt(text, ws, we)
		}
	}
	for _, re := range []*regexp.Regexp{reAttrRef, reTokenRef, reQuoted, reAngleTag} {
		for _, m := range re.FindAllStringSubmatch(msg, -1) {
			needle := m[len(m)-1]
			if s, e, ok := findNonCommentInLine(text, line, needle); ok {
				return rangeAt(text, s, e)
			}
		}
	}
	return lineRange(text, line)
}

func collectGXCommentSpans(text []byte) []compiler.Span {
	var out []compiler.Span
	for _, tok := range compiler.TokenizeTemplate(text) {
		switch tok.Kind {
		case compiler.TokComment:
			out = append(out, tok.Span)
		case compiler.TokStyleBody:
			for _, st := range compiler.TokenizeStyle(text, tok.Span) {
				if st.Kind == compiler.StyleTokComment {
					out = append(out, st.Span)
				}
			}
		case compiler.TokGoExpr, compiler.TokBlockParam:
			sub := tok.Span.Slice(text)
			if len(sub) == 0 {
				continue
			}
			fset := token.NewFileSet()
			file := fset.AddFile("", fset.Base(), len(sub))
			var sc scanner.Scanner
			sc.Init(file, sub, func(_ token.Position, _ string) {}, scanner.ScanComments)
			for {
				pos, gt, lit := sc.Scan()
				if gt == token.EOF {
					break
				}
				if gt == token.COMMENT {
					off := tok.Span.Start + file.Offset(pos)
					out = append(out, compiler.Span{Start: off, End: off + len(lit)})
				}
			}
		}
	}
	return out
}

func findNonCommentInLine(text []byte, line1 int, needle string) (int, int, bool) {
	if needle == "" {
		return 0, 0, false
	}
	ls, le := lineBounds(text, line1)
	comments := collectGXCommentSpans(text)
	from := ls
	for from+len(needle) <= le {
		i := strings.Index(string(text[from:le]), needle)
		if i < 0 {
			break
		}
		s := from + i
		e := s + len(needle)
		inComment := false
		for _, cs := range comments {
			if s < cs.End && e > cs.Start {
				inComment = true
				break
			}
		}
		if !inComment {
			return s, e, true
		}
		from = s + 1
	}
	return 0, 0, false
}

// syntaxDiagnostics returns ParseRecover diagnostics plus <style> key/pseudo/$token checks.
func (s *server) syntaxDiagnostics(d *document) []Diagnostic {
	ast, pdiags := d.parse()
	styleDiags := s.styleDiagnostics(d, ast)
	styleLines := map[int]bool{}
	for _, sd := range styleDiags {
		styleLines[sd.Range.Start.Line] = true
	}
	var out []Diagnostic
	for _, pd := range pdiags {
		if styleLines[pd.Pos.Line-1] {
			continue // superseded by the precise <style> diagnostic (with Quick Fix).
		}
		start := compilerPosOffset(d.text, pd.Pos)
		end := start
		if pd.EndPos.Line > 0 {
			end = compilerPosOffset(d.text, pd.EndPos)
		}
		r := rangeAt(d.text, start, end)
		if end <= start {
			ws, we := wordAt(d.text, start, ".:@$")
			if we > ws {
				r = rangeAt(d.text, ws, we)
			} else {
				r = lineRange(d.text, pd.Pos.Line)
			}
		}
		_, _, msg := splitCompilerError(pd.Message)
		out = append(out, Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax, Message: msg})
	}
	return append(out, styleDiags...)
}

// compileDiagnostic converts a fail-fast CompileFileWithOptions error.
func compileDiagnostic(d *document, err error) Diagnostic {
	line, col, msg := splitCompilerError(err.Error())
	if strings.HasPrefix(msg, "expected ") && line > 1 {
		for _, l := range []int{line, line - 1} {
			if s, e, ok := findDanglingGoSelectorOnLine(d.text, l); ok {
				return Diagnostic{Range: rangeAt(d.text, s, e), Severity: SeverityError, Source: srcSyntax, Message: msg}
			}
		}
	}
	return Diagnostic{Range: narrowRange(d.text, line, col, msg), Severity: SeverityError, Source: srcSyntax, Message: msg}
}

func findDanglingGoSelectorOnLine(text []byte, line1 int) (int, int, bool) {
	ls, le := lineBounds(text, line1)
	for _, tok := range compiler.TokenizeTemplate(text) {
		if tok.Kind != compiler.TokGoExpr && tok.Kind != compiler.TokBlockParam {
			continue
		}
		if tok.Span.End <= ls || tok.Span.Start >= le {
			continue
		}
		sub := tok.Span.Slice(text)
		fset := token.NewFileSet()
		file := fset.AddFile("", fset.Base(), len(sub))
		var sc scanner.Scanner
		sc.Init(file, sub, func(_ token.Position, _ string) {}, 0)
		type goTok struct {
			tok   token.Token
			start int
			end   int
		}
		var gtoks []goTok
		for {
			pos, gt, lit := sc.Scan()
			if gt == token.EOF {
				break
			}
			off := tok.Span.Start + file.Offset(pos)
			tLen := len(lit)
			if tLen == 0 {
				tLen = len(gt.String())
			}
			gtoks = append(gtoks, goTok{tok: gt, start: off, end: off + tLen})
		}
		for i, gt := range gtoks {
			if gt.tok != token.PERIOD || i == 0 || gt.start < ls || gt.end > le {
				continue
			}
			prev := gtoks[i-1]
			if prev.tok != token.IDENT && prev.tok != token.RPAREN && prev.tok != token.RBRACK {
				continue
			}
			dangling := i+1 == len(gtoks)
			if !dangling {
				next := gtoks[i+1].tok
				dangling = next == token.RPAREN || next == token.RBRACK || next == token.RBRACE || next == token.SEMICOLON
			}
			if dangling {
				return prev.start, gt.end, true
			}
		}
	}
	return 0, 0, false
}

// styleDiagnostics validates <style> property keys, pseudo-states, and $tokens
// directly from StyleRuleDecl / StylePropDecl exact Spans and ValueTokens.
func (s *server) styleDiagnostics(d *document, ast *compiler.FileAST) []Diagnostic {
	cat := s.opts.Catalog
	var out []Diagnostic
	tokens := tokenNames(cat)

	checkProp := func(p compiler.StylePropDecl, pseudoState string) {
		var (
			fn         compiler.StylePropCompiler
			ok         bool
			candidates []string
			label      string
		)
		if pseudoState != "" {
			fn, ok = cat.LookupPseudoProp(p.Key)
			candidates = cat.PseudoPropNames()
			label = "unsupported pseudo-state property \"" + p.Key + "\" in &:" + pseudoState
		} else {
			fn, ok = cat.LookupStyleProp(p.Key)
			candidates = cat.BaseStylePropNames()
			label = "unknown <style> property \"" + p.Key + "\""
		}
		if !ok {
			r := rangeAt(d.text, p.KeySpan.Start, p.KeySpan.End)
			diag := Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax, Message: label}
			if sug := closestName(p.Key, candidates); sug != "" {
				diag.Message += "; did you mean \"" + sug + "\"?"
				diag = withData(diag, diagData{Fix: "replace", Replacement: sug})
			}
			out = append(out, diag)
		}

		badToken := false
		for _, vt := range p.ValueTokens {
			if vt.Kind != compiler.StyleTokDesignToken {
				continue
			}
			tok := strings.TrimRight(string(vt.Span.Slice(d.text)), ".-")
			if _, ok := cat.LookupColorToken(tok); ok {
				continue
			}
			badToken = true
			r := rangeAt(d.text, vt.Span.Start, vt.Span.Start+len(tok))
			diag := Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax, Message: "unknown design token " + tok}
			if sug := closestName(tok, tokens); sug != "" {
				diag.Message += "; did you mean " + sug + "?"
				diag = withData(diag, diagData{Fix: "replace", Replacement: sug})
			}
			out = append(out, diag)
		}

		if ok && fn != nil && !badToken {
			if _, err := fn(p.Value, cat); err != nil {
				r := rangeAt(d.text, p.ValueSpan.Start, p.ValueSpan.End)
				if p.ValueSpan.IsEmpty() {
					r = rangeAt(d.text, p.KeySpan.Start, p.KeySpan.End)
				}
				out = append(out, Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax, Message: err.Error()})
			}
		}
	}

	pseudos := cat.PseudoStateNames()
	for _, c := range ast.Components {
		for _, rule := range c.Styles {
			for _, p := range rule.Props {
				checkProp(p, "")
			}
			for _, ps := range rule.Pseudos {
				if _, ok := cat.LookupPseudoState(ps.State); !ok {
					r := rangeAt(d.text, ps.StateSpan.Start, ps.StateSpan.End)
					diag := Diagnostic{
						Range:    r,
						Severity: SeverityError,
						Source:   srcSyntax,
						Message:  "unknown <style> pseudo-state &:" + ps.State,
					}
					if sug := closestName(ps.State, pseudos); sug != "" {
						diag.Message += "; did you mean &:" + sug + "?"
						diag = withData(diag, diagData{Fix: "replace", Replacement: sug})
					}
					out = append(out, diag)
				}
				for _, p := range ps.Props {
					checkProp(p, ps.State)
				}
			}
		}
	}
	return out
}

func tokenNames(cat *compiler.Catalog) []string {
	toks := cat.ColorTokens()
	out := make([]string, 0, len(toks))
	for _, t := range toks {
		out = append(out, t.Name)
	}
	return out
}

// mergeDiagnostics concatenates layers, dropping later duplicates that share a
// start line and message prefix with an earlier, more specific diagnostic.
func mergeDiagnostics(layers ...[]Diagnostic) []Diagnostic {
	out := []Diagnostic{}
	seen := map[string]bool{}
	for _, layer := range layers {
		for _, dg := range layer {
			key := strconv.Itoa(dg.Range.Start.Line) + "\x00" + normalizeMsg(dg.Message)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, dg)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Range.Start, out[j].Range.Start
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Character < b.Character
	})
	return out
}

func normalizeMsg(m string) string {
	if i := strings.IndexAny(m, ";("); i > 0 {
		m = m[:i]
	}
	return strings.ToLower(strings.TrimSpace(m))
}
