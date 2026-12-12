// New code (no direct C# counterpart): fault-tolerant .gx parsing for gx lsp
// (live diagnostics / completion while the buffer is mid-keystroke).

package compiler

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ParseDiagnostic is a syntax error reported by ParseRecover with a 1-based
// line/column, 0-based byte offset range in the original source.
type ParseDiagnostic struct {
	Pos     Pos
	EndPos  Pos
	Message string
}

// ParseRecover parses a possibly incomplete .gx buffer. When the strict Parse
// succeeds it returns that AST and no diagnostics. Otherwise it reports the
// syntax error(s) and recovers as much structure as possible WITHOUT shifting any
// source position:
//
//   - the package/import header and every top-level `component` block are
//     re-parsed in isolation (all other regions blanked to spaces, newlines kept);
//   - a broken region is repaired by blanking the smallest set of offending lines
//     (searching outward from the reported error line), e.g. a half-typed
//     `<tkit.`, `<Button @`, `{ u.`, unclosed `<VBox>` or incomplete `<style>` rule;
//   - a component whose body cannot be repaired keeps its signature (params,
//     receiver, state) with an empty body, or at least its name/receiver/line.
//
// The returned FileAST is never nil.
func ParseRecover(filename string, src string) (*FileAST, []ParseDiagnostic) {
	ast, err := safeParse(filename, src)
	if err == nil {
		return ast, nil
	}
	var diags []ParseDiagnostic
	seen := make(map[string]bool)
	addDiag := func(e error) {
		if e == nil {
			return
		}
		d := diagFromError(filename, src, e)
		key := strconv.Itoa(d.Pos.Line) + "\x00" + d.Message
		if !seen[key] {
			seen[key] = true
			diags = append(diags, d)
		}
	}
	addDiag(err)

	spans := findComponentSpans(src)
	headerEnd := len(src)
	if len(spans) > 0 {
		headerEnd = spans[0].start
	}

	// 1. Header (package + imports) with every component blanked.
	base := []byte(src)
	blankRange(base, headerEnd, len(base))
	out := &FileAST{Filename: filename}
	hdr, fixed, hdrErr, ok := repairRegion(filename, base, 0, headerEnd, 0, packageClauseLines(src, headerEnd))
	addDiag(hdrErr)
	if ok {
		out.Package = hdr.Package
		out.Imports = hdr.Imports
		base = fixed
	} else {
		out.Package = recoverPackageName(src)
		blankRange(base, 0, headerEnd)
		if !writePackageClause(base, headerEnd, out.Package) {
			base = nil // header irreparable: components fall back to skeletons
		}
	}

	// 2. Each component in isolation.
	for _, sp := range spans {
		comp, compErr, ok := recoverComponent(filename, src, base, sp)
		addDiag(compErr)
		if !ok {
			comp = skeletonFromHeaderText(src, sp)
		}
		out.Components = append(out.Components, comp)
	}
	return out, diags
}

// compSpan is a top-level `component` region: [start,end) bytes including any
// attached `//` doc comment lines; kwStart is the offset of the `component`
// keyword and line its 1-based line.
type compSpan struct {
	start, kwStart, end, line int
}

// findComponentSpans locates top-level component declarations: lines that start
// at column 1 with the `component` keyword (as written by `gx fmt`). Detection
// is purely line-based so that unbalanced braces in a half-typed component never
// hide the following components.
func findComponentSpans(src string) []compSpan {
	var spans []compSpan
	lineStarts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	for li, ls := range lineStarts {
		rest := src[ls:]
		if !strings.HasPrefix(rest, "component") {
			continue
		}
		if len(rest) > len("component") {
			c := rest[len("component")]
			if c != ' ' && c != '\t' && c != '(' && c != '\r' && c != '\n' {
				continue
			}
		}
		start := ls
		for k := li - 1; k >= 0; k-- { // attach contiguous `//` doc comment lines
			lt := strings.TrimSpace(src[lineStarts[k]:lineStarts[k+1]])
			if !strings.HasPrefix(lt, "//") {
				break
			}
			start = lineStarts[k]
		}
		if n := len(spans); n > 0 {
			spans[n-1].end = start
		}
		spans = append(spans, compSpan{start: start, kwStart: ls, end: len(src), line: li + 1})
	}
	return spans
}

func recoverComponent(filename, src string, base []byte, sp compSpan) (ComponentDecl, error, bool) {
	if base == nil {
		return ComponentDecl{}, nil, false
	}
	text := make([]byte, len(base))
	copy(text, base)
	copy(text[sp.start:sp.end], src[sp.start:sp.end])
	protect := map[int]bool{sp.line: true}
	if last := lastNonBlankLine(text, sp.start, sp.end); last > sp.line {
		protect[last] = true
	}
	ast, _, firstErr, ok := repairRegion(filename, text, sp.start, sp.end, 1, protect)
	if ok {
		return ast.Components[0], firstErr, true
	}

	// Skeleton: keep the signature, drop the body.
	open := componentBodyOpen(src, sp)
	if open < 0 {
		return ComponentDecl{}, firstErr, false
	}
	skel := make([]byte, len(base))
	copy(skel, base)
	copy(skel[sp.start:open+1], src[sp.start:open+1])
	skel = append(skel, '\n', '}')
	ast, _, _, ok = repairRegion(filename, skel, sp.start, open+1, 1, map[int]bool{sp.line: true})
	if ok {
		return ast.Components[0], firstErr, true
	}
	return ComponentDecl{}, firstErr, false
}

// repairRegion parses text, blanking lines inside [lo,hi) until the parse yields
// exactly wantComps components. It returns the parsed AST, the repaired text,
// and the first parse error seen.
func repairRegion(filename string, text []byte, lo, hi, wantComps int, protect map[int]bool) (*FileAST, []byte, error, bool) {
	ast, err := safeParse(filename, string(text))
	if err == nil && len(ast.Components) == wantComps {
		return ast, text, nil, true
	}
	firstErr := err
	if firstErr == nil {
		firstErr = fmt.Errorf("%s:%d: expected %d component(s)", filename, lineAtOffset(text, lo), wantComps)
	}
	lines := regionLines(text, lo, hi)
	if len(lines) == 0 {
		return nil, nil, firstErr, false
	}
	work := make([]byte, len(text))
	copy(work, text)
	const maxRounds = 8
	for round := 0; round < maxRounds; round++ {
		errLine := errorLine(filename, err)
		order := outwardOrder(lines, errLine)
		// Single-line blank that fixes the region?
		trial := make([]byte, len(work))
		for _, ln := range order {
			r := lines[ln]
			if isBlankBytes(work[r[0]:r[1]]) {
				continue
			}
			copy(trial, work)
			blankRange(trial, r[0], r[1])
			if a, e := safeParse(filename, string(trial)); e == nil && len(a.Components) == wantComps {
				return a, trial, firstErr, true
			}
		}
		// Greedy: blank the nearest non-protected, non-blank line and retry.
		blanked := false
		for _, ln := range order {
			r := lines[ln]
			if protect[ln] || isBlankBytes(work[r[0]:r[1]]) {
				continue
			}
			blankRange(work, r[0], r[1])
			blanked = true
			break
		}
		if !blanked {
			break
		}
		ast, err = safeParse(filename, string(work))
		if err == nil && len(ast.Components) == wantComps {
			return ast, work, firstErr, true
		}
		if err == nil {
			break
		}
	}
	return nil, nil, firstErr, false
}

// regionLines maps 1-based line numbers fully or partially inside [lo,hi) to
// their [start,end) byte ranges (clipped to the region, excluding '\n').
func regionLines(text []byte, lo, hi int) map[int][2]int {
	out := make(map[int][2]int)
	line := 1
	ls := 0
	for i := 0; i <= len(text); i++ {
		if i == len(text) || text[i] == '\n' {
			s, e := ls, i
			if s < lo {
				s = lo
			}
			if e > hi {
				e = hi
			}
			if s < e {
				out[line] = [2]int{s, e}
			}
			line++
			ls = i + 1
		}
	}
	return out
}

// outwardOrder lists region lines nearest-first around center (ties: above first).
func outwardOrder(lines map[int][2]int, center int) []int {
	minL, maxL := -1, -1
	for l := range lines {
		if minL < 0 || l < minL {
			minL = l
		}
		if l > maxL {
			maxL = l
		}
	}
	if center < minL {
		center = minL
	}
	if center > maxL {
		center = maxL
	}
	order := make([]int, 0, len(lines))
	for d := 0; center-d >= minL || center+d <= maxL; d++ {
		if _, ok := lines[center-d]; ok {
			order = append(order, center-d)
		}
		if d > 0 {
			if _, ok := lines[center+d]; ok {
				order = append(order, center+d)
			}
		}
	}
	return order
}

func safeParse(filename, src string) (ast *FileAST, err error) {
	defer func() {
		if r := recover(); r != nil {
			ast, err = nil, fmt.Errorf("%s:1: internal parser panic: %v", filename, r)
		}
	}()
	return Parse(filename, src)
}

func blankRange(b []byte, from, to int) {
	if from < 0 {
		from = 0
	}
	if to > len(b) {
		to = len(b)
	}
	for i := from; i < to; i++ {
		if b[i] != '\n' {
			b[i] = ' '
		}
	}
}

func isBlankBytes(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\r' {
			return false
		}
	}
	return true
}

func lastNonBlankLine(text []byte, lo, hi int) int {
	best := 0
	for ln, r := range regionLines(text, lo, hi) {
		if !isBlankBytes(text[r[0]:r[1]]) && ln > best {
			best = ln
		}
	}
	return best
}

func lineAtOffset(src []byte, off int) int {
	line := 1
	for i := 0; i < off && i < len(src); i++ {
		if src[i] == '\n' {
			line++
		}
	}
	return line
}

// errorLine extracts LINE from a "<filename>:LINE: msg" parser error (0 if absent).
func errorLine(filename string, err error) int {
	if err == nil {
		return 0
	}
	line, _ := splitParseError(filename, err.Error())
	return line
}

func splitParseError(filename, msg string) (int, string) {
	rest := strings.TrimPrefix(msg, filename+":")
	if rest == msg {
		return 0, msg
	}
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return 0, msg
	}
	n, err := strconv.Atoi(rest[:colon])
	if err != nil {
		return 0, msg
	}
	return n, strings.TrimSpace(rest[colon+1:])
}

func diagFromError(filename, src string, err error) ParseDiagnostic {
	line, msg := splitParseError(filename, err.Error())
	offs := computeLineOffsets([]byte(src))
	if line < 1 {
		line = 1
	}
	if line > len(offs) {
		line = len(offs)
	}
	ls := offs[line-1]
	le := len(src)
	if line < len(offs) {
		le = offs[line] - 1
	}
	text := src[ls:le]
	sc, ec := nonWhitespaceCols(text)
	return ParseDiagnostic{
		Pos:     Pos{Offset: ls + sc - 1, Line: line, Col: sc},
		EndPos:  Pos{Offset: ls + ec - 1, Line: line, Col: ec},
		Message: msg,
	}
}

var (
	rePackageClause = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reCompHeader    = regexp.MustCompile(`^component\s*(?:\(\s*([A-Za-z_][A-Za-z0-9_]*)[^)]*\))?\s*([A-Za-z_][A-Za-z0-9_]*)`)
)

// packageClauseLines protects the `package` line from greedy blanking.
func packageClauseLines(src string, headerEnd int) map[int]bool {
	if loc := rePackageClause.FindStringIndex(src[:headerEnd]); loc != nil {
		pkgKw := loc[0] + strings.Index(src[loc[0]:loc[1]], "package")
		return map[int]bool{lineAtOffset([]byte(src), pkgKw): true}
	}
	return nil
}

func recoverPackageName(src string) string {
	if m := rePackageClause.FindStringSubmatch(src); m != nil {
		return m[1]
	}
	return ""
}

// writePackageClause writes `package <name>` into blank header bytes on a single
// line (so no position after the header moves).
func writePackageClause(b []byte, headerEnd int, name string) bool {
	if name == "" {
		name = "main"
	}
	clause := "package " + name
	ls := 0
	for i := 0; i <= headerEnd && i <= len(b); i++ {
		if i == headerEnd || i == len(b) || b[i] == '\n' {
			if i-ls >= len(clause) {
				copy(b[ls:], clause)
				return true
			}
			ls = i + 1
		}
	}
	return false
}

// componentBodyOpen returns the offset of the `{` opening sp's body (first '{'
// at paren/bracket depth 0 after the keyword), or -1.
func componentBodyOpen(src string, sp compSpan) int {
	depth := 0
	for i := sp.kwStart + len("component"); i < sp.end; {
		if next := skipStringOrCommentInSlice(src[:sp.end], i); next >= 0 {
			i = next
			continue
		}
		switch src[i] {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '{':
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// skeletonFromHeaderText recovers at least name / receiver / line / doc comments.
func skeletonFromHeaderText(src string, sp compSpan) ComponentDecl {
	comp := ComponentDecl{Receiver: "_c", Line: sp.line}
	if m := reCompHeader.FindStringSubmatch(src[sp.kwStart:sp.end]); m != nil {
		if m[1] != "" {
			comp.Receiver = m[1]
		}
		comp.Name = m[2]
	}
	for _, l := range strings.Split(src[sp.start:sp.kwStart], "\n") {
		if t := strings.TrimRight(strings.TrimSpace(l), "\r"); strings.HasPrefix(t, "//") {
			comp.Comments = append(comp.Comments, t)
		}
	}
	return comp
}
