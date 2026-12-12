package lsp

// Layer 1 (syntax / <style>) diagnostics and compiler error mapping.
// New code (gx tooling): maps compiler.ParseRecover and CompileFileWithOptions
// `file.gx:LINE: msg` errors onto exact UTF-16 ranges.

import (
	"encoding/json"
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
	// QualifyFileError may prefix an absolute path; search for the last `.gx:` anchor.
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

// narrowRange picks the most specific span on a line that the message refers to.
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
			if s, e, ok := findInLine(text, line, needle); ok {
				return rangeAt(text, s, e)
			}
		}
	}
	return lineRange(text, line)
}

// syntaxDiagnostics returns ParseRecover diagnostics (or, when parsing is clean,
// the fail-fast compiler error) plus <style> key/pseudo/$token checks.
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
	// Go syntax errors in generated code are reported at the *next* token, which
	// often sits on the following .gx line: point at an unfinished `x.}` instead.
	if strings.HasPrefix(msg, "expected ") && line > 1 {
		for _, l := range []int{line, line - 1} {
			s, e := lineBounds(d.text, l)
			if m := reDanglingSel.FindIndex(d.text[s:e]); m != nil {
				return Diagnostic{Range: rangeAt(d.text, s+m[0], s+m[1]-1), Severity: SeverityError, Source: srcSyntax, Message: msg}
			}
		}
	}
	return Diagnostic{Range: narrowRange(d.text, line, col, msg), Severity: SeverityError, Source: srcSyntax, Message: msg}
}

var reDanglingSel = regexp.MustCompile(`[\w)\]]\.\s*[})]`)

// styleDiagnostics validates <style> property keys, pseudo-states, and $tokens.
func (s *server) styleDiagnostics(d *document, ast *compiler.FileAST) []Diagnostic {
	cat := s.opts.Catalog
	var out []Diagnostic
	tokens := tokenNames(cat)
	checkProp := func(p compiler.StylePropDecl, pseudo bool) {
		var ok bool
		if pseudo {
			_, ok = cat.LookupPseudoProp(p.Key)
			if !ok {
				_, ok = cat.LookupStyleProp(p.Key)
			}
		} else {
			_, ok = cat.LookupStyleProp(p.Key)
		}
		if !ok {
			r := lineRange(d.text, p.Line)
			if ks, ke, found := findInLine(d.text, p.Line, p.Key+":"); found {
				r = rangeAt(d.text, ks, ke-1)
			}
			diag := Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax,
				Message: "unknown <style> property \"" + p.Key + "\""}
			if sug := closestName(p.Key, cat.StylePropNames()); sug != "" {
				diag.Message += "; did you mean \"" + sug + "\"?"
				diag = withData(diag, diagData{Fix: "replace", Replacement: sug})
			}
			out = append(out, diag)
		}
		for _, tok := range reTokenRef.FindAllString(p.Value, -1) {
			tok = strings.TrimRight(tok, ".-")
			if _, ok := cat.LookupColorToken(tok); ok {
				continue
			}
			r := lineRange(d.text, p.Line)
			if ts, te, found := findInLine(d.text, p.Line, tok); found {
				r = rangeAt(d.text, ts, te)
			}
			diag := Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax,
				Message: "unknown design token " + tok}
			if sug := closestName(tok, tokens); sug != "" {
				diag.Message += "; did you mean " + sug + "?"
				diag = withData(diag, diagData{Fix: "replace", Replacement: sug})
			}
			out = append(out, diag)
		}
	}
	pseudos := cat.PseudoStateNames()
	for _, c := range ast.Components {
		for _, rule := range c.Styles {
			for _, p := range rule.Props {
				checkProp(p, false)
			}
			for _, ps := range rule.Pseudos {
				if _, ok := cat.LookupPseudoState(ps.State); !ok {
					line := rule.Line
					if len(ps.Props) > 0 {
						line = ps.Props[0].Line
					}
					r := lineRange(d.text, line)
					if s0, e0, found := findInLine(d.text, line, ":"+ps.State); found {
						r = rangeAt(d.text, s0+1, e0)
					}
					diag := Diagnostic{Range: r, Severity: SeverityError, Source: srcSyntax,
						Message: "unknown <style> pseudo-state &:" + ps.State}
					if sug := closestName(ps.State, pseudos); sug != "" {
						diag.Message += "; did you mean &:" + sug + "?"
						diag = withData(diag, diagData{Fix: "replace", Replacement: sug})
					}
					out = append(out, diag)
				}
				for _, p := range ps.Props {
					checkProp(p, true)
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
