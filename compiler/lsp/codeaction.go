package lsp

// textDocument/codeAction Quick Fixes: Levenshtein replacements ($token, class,
// prop/event/slot typos), GX1007 runtime.SliceSignal, GX1008 ScheduleAsync,
// `//gx:ignore GX100X`, and companion `<stem>.go` state scaffolding.
// New code (gx tooling); scaffold text mirrors compiler codegen.go state output.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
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
			if e, ok := sliceSignalEdit(text, dg.Range); ok {
				single("Use runtime.SliceSignal", []TextEdit{e}, true)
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

var reSignalCall = regexp.MustCompile(`^([A-Za-z_]\w*)\.Signal(\[[^\]]*\]+)?\(`)

// sliceSignalEdit rewrites `runtime.Signal[...](c, init)` to `runtime.SliceSignal(c, init)`.
func sliceSignalEdit(text []byte, r Range) (TextEdit, bool) {
	start := offsetAt(text, r.Start)
	m := reSignalCall.FindSubmatchIndex(text[start:])
	if m == nil {
		return TextEdit{}, false
	}
	open := start + m[1] - 1
	if topLevelArgs(text, open) != 2 {
		return TextEdit{}, false // custom SignalOptions present: leave to the author.
	}
	alias := string(text[start+m[2] : start+m[3]])
	return TextEdit{Range: rangeAt(text, start, open+1), NewText: alias + ".SliceSignal("}, true
}

// topLevelArgs counts comma-separated arguments of the call whose '(' is at open.
func topLevelArgs(text []byte, open int) int {
	depth, args, seen := 0, 1, false
	var quote byte
	for i := open + 1; i < len(text); i++ {
		ch := text[i]
		switch {
		case quote != 0:
			if ch == '\\' && quote != '`' {
				i++
			} else if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'' || ch == '`':
			quote, seen = ch, true
		case ch == '(' || ch == '[' || ch == '{':
			depth++
			seen = true
		case ch == ')' || ch == ']' || ch == '}':
			if depth == 0 {
				if !seen {
					return 0
				}
				return args
			}
			depth--
		case ch == ',' && depth == 0:
			args++
		case ch != ' ' && ch != '\t' && ch != '\n':
			seen = true
		}
	}
	return args
}

var reSrtDecl = regexp.MustCompile(`\b(srt)\s*:?=`)

// scheduleAsyncEdit wraps the offending statement line in `<srt>.ScheduleAsync(func() { ... })`.
func scheduleAsyncEdit(text []byte, r Range) (TextEdit, bool) {
	line := r.Start.Line + 1
	ls, le := lineBounds(text, line)
	stmt := strings.TrimSpace(string(text[ls:le]))
	if stmt == "" || strings.HasSuffix(stmt, "{") || strings.HasPrefix(stmt, "}") {
		return TextEdit{}, false
	}
	scope := string(text[max(0, ls-4000):ls])
	recv := ""
	switch {
	case reSrtDecl.MatchString(scope):
		recv = "srt"
	case strings.Contains(scope, "c *runtime.Ctx"), strings.Contains(scope, "c.Runtime()"):
		recv = "c.Runtime()"
	default:
		return TextEdit{}, false
	}
	indent := ls
	for indent < le && (text[indent] == ' ' || text[indent] == '\t') {
		indent++
	}
	return TextEdit{Range: rangeAt(text, indent, le), NewText: recv + ".ScheduleAsync(func() { " + stmt + " })"}, true
}

var reMouseFilterIgnoreAttr = regexp.MustCompile(`\bmouseFilter\s*=\s*"(?i:ignore)"`)

// enclosingOpenTagBounds locates the `<Tag ...>` opening tag containing offset off
// without crossing into parent or sibling element tags.
func enclosingOpenTagBounds(text []byte, off int) (start, end int, ok bool) {
	if len(text) == 0 {
		return 0, 0, false
	}
	if off < 0 {
		off = 0
	}
	if off >= len(text) {
		off = len(text) - 1
	}
	// Scan all `<Tag ...>` opening tags in text using quote- and brace-aware balancing,
	// and pick the one whose [tagStart, tagEnd) encloses off.
	n := len(text)
	for i := 0; i < n; {
		if text[i] == '/' && i+1 < n && text[i+1] == '/' {
			for i < n && text[i] != '\n' {
				i++
			}
			continue
		}
		if text[i] == '<' && i+1 < n && ((text[i+1] >= 'A' && text[i+1] <= 'Z') || (text[i+1] >= 'a' && text[i+1] <= 'z')) {
			tagStart := i
			brace := 0
			var quote byte
			j := i + 1
			for j < n {
				ch := text[j]
				if quote != 0 {
					if ch == '\\' && quote != '`' && j+1 < n {
						j += 2
						continue
					}
					if ch == quote {
						quote = 0
					}
				} else {
					switch ch {
					case '"', '\'', '`':
						quote = ch
					case '{':
						brace++
					case '}':
						if brace > 0 {
							brace--
						}
					case '>':
						if brace == 0 {
							tagEnd := j + 1
							if off >= tagStart && off < tagEnd {
								return tagStart, tagEnd, true
							}
							i = tagEnd
							goto next
						}
					}
				}
				j++
			}
			break
		}
		i++
	next:
	}
	return 0, 0, false
}

func mouseFilterPassEdit(text []byte, r Range) (TextEdit, bool) {
	off := offsetAt(text, r.Start)
	ts, te, ok := enclosingOpenTagBounds(text, off)
	if !ok {
		return TextEdit{}, false
	}
	if m := reMouseFilterIgnoreAttr.FindIndex(text[ts:te]); m != nil {
		return TextEdit{
			Range:   rangeAt(text, ts+m[0], ts+m[1]),
			NewText: `mouseFilter="pass"`,
		}, true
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
	var goSrc strings.Builder
	loaded := false
	for i := range ast.Components {
		c := &ast.Components[i]
		if !c.HasState {
			continue
		}
		if !loaded {
			loaded = true
			files, _ := filepath.Glob(filepath.Join(d.dir(), "*.go"))
			for _, f := range files {
				if strings.HasSuffix(f, "_gx.go") || strings.HasSuffix(f, "_test.go") {
					continue
				}
				if raw, err := os.ReadFile(f); err == nil {
					goSrc.Write(raw)
					goSrc.WriteByte('\n')
				}
			}
		}
		stateName := lowerFirst(c.Name) + "State"
		if regexp.MustCompile(`\btype\s+` + regexp.QuoteMeta(stateName) + `\b`).MatchString(goSrc.String()) {
			continue
		}
		dg := Diagnostic{Range: componentNameRange(d.text, c), Severity: SeverityError, Source: srcContract,
			Message: fmt.Sprintf("component %s declares `state` but no `type %s` exists in %s", c.Name, stateName, filepath.Base(companionPath(d.path)))}
		out = append(out, withData(dg, diagData{Fix: "scaffoldState", Component: c.Name}))
	}
	return out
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
	text := string(d.text)
	if i := strings.Index(text, "import ("); i >= 0 {
		if j := strings.Index(text[i:], ")"); j >= 0 {
			at := i + j
			return TextEdit{Range: rangeAt(d.text, at, at), NewText: "\t" + fmt.Sprintf("%q", path) + "\n"}, true
		}
	}
	_, pe := lineBounds(d.text, 1)
	if i := strings.Index(text, "package "); i >= 0 {
		_, pe = lineBounds(d.text, posAt(d.text, i).Line+1)
	}
	return TextEdit{Range: rangeAt(d.text, pe, pe), NewText: "\n\nimport " + fmt.Sprintf("%q", path)}, true
}
