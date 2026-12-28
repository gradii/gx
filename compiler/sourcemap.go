// New code (no direct C# counterpart): .gx <-> *_gx.go SourceMap v2 with
// sub-line expression spans and LSP UTF-16 position helpers.

package compiler

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BuildSourceMap scans formatted *_gx.go output for `//line <gxFile>:<gxLine>`
// directives and builds a bidirectional line/column/byte-offset SourceMap between
// .gx expressions and generated Go lines (used for diagnostics and gx lsp).
//
// SourceMap v2: for each directive, every Go expression written on the .gx line
// (`{...}` attribute values, `@if`/`@switch`/`@case`/`@key`/`@for`/`@let` headers
// and `in`/`model` parameter defaults) that can be located on the mapped Go line
// is recorded as its own exact SpanMapping, so multi-expression lines such as
// `<Label text={a()} class:active={b()} @Click={c()} />` resolve per expression.
// Lines without a locatable expression fall back to a whole-line mapping.
func BuildSourceMap(gxFilename, goFilename string, gxSrc, goSrc []byte) SourceMap {
	gxLineOffsets := computeLineOffsets(gxSrc)
	goLineOffsets := computeLineOffsets(goSrc)
	goLines := strings.Split(string(goSrc), "\n")
	gxLines := strings.Split(string(gxSrc), "\n")

	prefix := "//line " + gxFilename + ":"
	sm := SourceMap{
		GXFile: gxFilename,
		GoFile: goFilename,
	}

	for idx, line := range goLines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		numStr := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		if c := strings.IndexByte(numStr, ':'); c >= 0 { // tolerate `//line f.gx:L:C`
			numStr = numStr[:c]
		}
		gxLine, err := strconv.Atoi(numStr)
		if err != nil || gxLine < 1 || gxLine > len(gxLines) {
			continue
		}
		targetGoIdx := idx + 1 // 0-based index of the Go line immediately following //line
		for targetGoIdx < len(goLines) && strings.HasPrefix(strings.TrimSpace(goLines[targetGoIdx]), "//line ") {
			targetGoIdx++
		}
		if targetGoIdx >= len(goLines) {
			continue
		}
		goLineNum := targetGoIdx + 1 // 1-based

		gxLineStr := strings.TrimRight(gxLines[gxLine-1], "\r")
		goLineStr := goLines[targetGoIdx]

		gxOff := lineOffsetAt(gxLineOffsets, gxLine)
		goOff := lineOffsetAt(goLineOffsets, goLineNum)

		matched := false
		for _, sp := range gxLineExprSpans(gxLineStr) {
			gs, ge, ok := locateExprInGoLine(goLineStr, gxLineStr[sp.start:sp.end])
			if !ok {
				continue
			}
			matched = true
			sm.Mappings = append(sm.Mappings, SpanMapping{
				GXStart: Pos{Offset: gxOff + sp.start, Line: gxLine, Col: sp.start + 1},
				GXEnd:   Pos{Offset: gxOff + sp.end, Line: gxLine, Col: sp.end + 1},
				GoStart: Pos{Offset: goOff + gs, Line: goLineNum, Col: gs + 1},
				GoEnd:   Pos{Offset: goOff + ge, Line: goLineNum, Col: ge + 1},
			})
		}
		if matched {
			continue
		}

		gxStartCol, gxEndCol := nonWhitespaceCols(gxLineStr)
		goStartCol, goEndCol := nonWhitespaceCols(goLineStr)
		sm.Mappings = append(sm.Mappings, SpanMapping{
			GXStart: Pos{Offset: gxOff + gxStartCol - 1, Line: gxLine, Col: gxStartCol},
			GXEnd:   Pos{Offset: gxOff + gxEndCol - 1, Line: gxLine, Col: gxEndCol},
			GoStart: Pos{Offset: goOff + goStartCol - 1, Line: goLineNum, Col: goStartCol},
			GoEnd:   Pos{Offset: goOff + goEndCol - 1, Line: goLineNum, Col: goEndCol},
		})
	}
	return sm
}

// MapGoLineToGX maps a 1-based line number in *_gx.go back to the originating 1-based .gx line.
func (sm SourceMap) MapGoLineToGX(goLine int) (int, bool) {
	for _, m := range sm.Mappings {
		if goLine >= m.GoStart.Line && goLine <= m.GoEnd.Line {
			return m.GXStart.Line, true
		}
	}
	return 0, false
}

// MapGXLineToGo maps a 1-based line number in a .gx file to its first emitted 1-based *_gx.go line.
func (sm SourceMap) MapGXLineToGo(gxLine int) (int, bool) {
	for _, m := range sm.Mappings {
		if gxLine >= m.GXStart.Line && gxLine <= m.GXEnd.Line {
			return m.GoStart.Line, true
		}
	}
	return 0, false
}

// MapGoPosToGX maps a 1-based (line, col) in *_gx.go back to the corresponding .gx Pos.
// A span whose Go range contains the column wins (exact sub-line expression
// mapping); otherwise the first mapping on that Go line is used with clamping.
func (sm SourceMap) MapGoPosToGX(goLine, goCol int) (Pos, bool) {
	best := -1
	for i, m := range sm.Mappings {
		if goLine < m.GoStart.Line || goLine > m.GoEnd.Line {
			continue
		}
		if best < 0 {
			best = i
		}
		if goLine == m.GoStart.Line && goCol >= m.GoStart.Col && goCol <= m.GoEnd.Col {
			best = i
			break
		}
	}
	if best < 0 {
		return Pos{}, false
	}
	m := sm.Mappings[best]
	delta := 0
	if goCol > m.GoStart.Col {
		delta = goCol - m.GoStart.Col
	}
	col := m.GXStart.Col + delta
	off := m.GXStart.Offset + delta
	if col > m.GXEnd.Col {
		col = m.GXEnd.Col
		off = m.GXEnd.Offset
	}
	return Pos{Offset: off, Line: m.GXStart.Line, Col: col}, true
}

// MapGXPosToGo maps a 1-based (line, col) in a .gx file to its emitted *_gx.go Pos.
// The narrowest span whose .gx range contains the column wins; otherwise the
// first mapping on that .gx line is used with clamping.
func (sm SourceMap) MapGXPosToGo(gxLine, gxCol int) (Pos, bool) {
	first, best := -1, -1
	for i, m := range sm.Mappings {
		if gxLine < m.GXStart.Line || gxLine > m.GXEnd.Line {
			continue
		}
		if first < 0 {
			first = i
		}
		if gxLine == m.GXStart.Line && gxCol >= m.GXStart.Col && gxCol <= m.GXEnd.Col {
			if best < 0 || (m.GXEnd.Col-m.GXStart.Col) < (sm.Mappings[best].GXEnd.Col-sm.Mappings[best].GXStart.Col) {
				best = i
			}
		}
	}
	if best < 0 {
		best = first
	}
	if best < 0 {
		return Pos{}, false
	}
	m := sm.Mappings[best]
	delta := 0
	if gxCol > m.GXStart.Col {
		delta = gxCol - m.GXStart.Col
	}
	col := m.GoStart.Col + delta
	off := m.GoStart.Offset + delta
	if col > m.GoEnd.Col {
		col = m.GoEnd.Col
		off = m.GoEnd.Offset
	}
	return Pos{Offset: off, Line: m.GoStart.Line, Col: col}, true
}

// OffsetToUTF16LineCol converts a byte offset in src into a 0-based line and a
// 0-based UTF-16 code-unit column (LSP `Position` encoding). Offsets are clamped
// to [0, len(src)]; offsets inside a multi-byte rune snap to the rune start.
func OffsetToUTF16LineCol(src []byte, offset int) (line0, utf16Col0 int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(src) {
		offset = len(src)
	}
	lineStart := 0
	for i := 0; i < offset; i++ {
		if src[i] == '\n' {
			line0++
			lineStart = i + 1
		}
	}
	for i := lineStart; i < offset; {
		r, size := utf8.DecodeRune(src[i:])
		if i+size > offset {
			break
		}
		if r >= 0x10000 && r != utf8.RuneError {
			utf16Col0 += 2
		} else {
			utf16Col0++
		}
		i += size
	}
	return line0, utf16Col0
}

// UTF16LineColToOffset converts a 0-based line and 0-based UTF-16 column (LSP
// `Position`) into a byte offset in src. Lines past EOF clamp to len(src);
// columns past the end of the line clamp to the line end (before '\n'); a column
// in the middle of a surrogate pair snaps to the start of that rune.
func UTF16LineColToOffset(src []byte, line0, utf16Col0 int) int {
	if line0 < 0 {
		return 0
	}
	i := 0
	for l := 0; l < line0; l++ {
		nl := indexByteFrom(src, i, '\n')
		if nl < 0 {
			return len(src)
		}
		i = nl + 1
	}
	units := 0
	for i < len(src) && src[i] != '\n' {
		r, size := utf8.DecodeRune(src[i:])
		w := 1
		if r >= 0x10000 && r != utf8.RuneError {
			w = 2
		}
		if units+w > utf16Col0 {
			break
		}
		units += w
		i += size
	}
	return i
}

func indexByteFrom(src []byte, from int, b byte) int {
	for i := from; i < len(src); i++ {
		if src[i] == b {
			return i
		}
	}
	return -1
}

func nonWhitespaceCols(line string) (startCol, endCol int) {
	if len(line) == 0 {
		return 1, 1
	}
	start := 0
	for start < len(line) && (line[start] == ' ' || line[start] == '\t' || line[start] == '\r') {
		start++
	}
	end := len(line)
	for end > start && (line[end-1] == ' ' || line[end-1] == '\t' || line[end-1] == '\r') {
		end--
	}
	if start >= len(line) {
		return 1, len(line) + 1
	}
	return start + 1, end + 1
}

func computeLineOffsets(src []byte) []int {
	offsets := []int{0}
	for i, b := range src {
		if b == '\n' {
			offsets = append(offsets, i+1)
		}
	}
	return offsets
}

func lineOffsetAt(offsets []int, line1Based int) int {
	if line1Based <= 1 || len(offsets) == 0 {
		return 0
	}
	if line1Based-1 >= len(offsets) {
		return offsets[len(offsets)-1]
	}
	return offsets[line1Based-1]
}

// lineSpan is a [start,end) byte range within a single source line.
type lineSpan struct{ start, end int }

// gxLineExprSpans returns the byte ranges of Go expressions written on one .gx
// line: `{...}` attribute values (first-line fragment when the brace continues on
// the next line), control-flow directive headers, and `in`/`model` defaults.
func gxLineExprSpans(line string) []lineSpan {
	var spans []lineSpan
	add := func(s, e int) {
		for s < e && isHSpace(line[s]) {
			s++
		}
		for e > s && (isHSpace(line[e-1]) || line[e-1] == '\r') {
			e--
		}
		if e > s {
			spans = append(spans, lineSpan{s, e})
		}
	}
	ind := 0
	for ind < len(line) && isHSpace(line[ind]) {
		ind++
	}
	if ind < len(line) && line[ind] == '}' { // `} @else if cond {`
		ind++
		for ind < len(line) && isHSpace(line[ind]) {
			ind++
		}
	}
	rest := line[ind:]
	directiveEnd := -1 // byte index where a directive header region ends (block '{')
	switch {
	case hasWordPrefix(rest, "@else"):
		after := ind + len("@else")
		for after < len(line) && isHSpace(line[after]) {
			after++
		}
		if hasWordPrefix(line[after:], "if") {
			s := after + 2
			e := indexTopLevelInLine(line, s, "{")
			directiveEnd = e
			add(s, e)
		}
	case hasWordPrefix(rest, "@if"), hasWordPrefix(rest, "@show"), hasWordPrefix(rest, "@switch"), hasWordPrefix(rest, "@key"):
		kw := len(rest) - len(strings.TrimLeft(rest[1:], "abcdefghijklmnopqrstuvwxyz")) // '@' + keyword
		s := ind + kw
		e := indexTopLevelInLine(line, s, "{")
		directiveEnd = e
		add(s, e)
	case hasWordPrefix(rest, "@case"):
		s := ind + len("@case")
		e := indexTopLevelInLine(line, s, "{:")
		directiveEnd = e
		add(s, e)
	case hasWordPrefix(rest, "@for"):
		open := strings.IndexByte(line[ind:], '(')
		if open >= 0 {
			open += ind
			close := indexTopLevelInLine(line, open+1, ")")
			directiveEnd = close
			inner := line[open+1 : close]
			if semi := indexTopLevelByte(inner, ';'); semi >= 0 {
				left := inner[:semi]
				if ofIdx := findWord(left, "of"); ofIdx >= 0 {
					add(open+1+ofIdx+2, open+1+semi)
				}
				right := inner[semi+1:]
				if tIdx := findWord(right, "track"); tIdx >= 0 {
					add(open+1+semi+1+tIdx+5, close)
				}
			} else if ofIdx := findWord(inner, "of"); ofIdx >= 0 {
				add(open+1+ofIdx+2, close)
			}
		}
	case hasWordPrefix(rest, "@let"):
		if eq := indexTopLevelByte(rest, '='); eq >= 0 && !strings.HasPrefix(rest[eq:], "==") {
			s := ind + eq + 1
			e := indexTopLevelInLine(line, s, ";")
			directiveEnd = len(line)
			add(s, e)
		}
	case hasKeywordSpace(rest, "in"), hasKeywordSpace(rest, "model"):
		if eq := indexTopLevelByte(rest, '='); eq >= 0 {
			s := ind + eq + 1
			e := len(line)
			for e > s && (isHSpace(line[e-1]) || line[e-1] == '\r') {
				e--
			}
			if e > s && line[e-1] == ',' {
				e--
			} else if e > s && line[e-1] == ')' && indexTopLevelByte(line[s:e], ')') == e-s-1 {
				e-- // single-line signature `(in A: int = 1)`
			}
			add(s, e)
			return spans
		}
	}

	// `{...}` attribute expressions (skip the directive header itself).
	i := 0
	if directiveEnd >= 0 {
		i = directiveEnd
		if i < len(line) && (line[i] == '{' || line[i] == ':' || line[i] == ')') {
			i++
		}
	}
	for i < len(line) {
		ch := line[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			i = skipLineLiteral(line, i)
			continue
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			break
		}
		if ch != '{' {
			i++
			continue
		}
		close := matchBraceInLine(line, i)
		if close < 0 {
			add(i+1, len(line))
			break
		}
		add(i+1, close)
		i = close + 1
	}
	return spans
}

// locateExprInGoLine finds the Go rendering of a .gx expression on goLine,
// returning [start,end) byte offsets. It tries an exact identifier-bounded match
// first, then a whitespace-insensitive match where `$ident` implicit variables
// (lowered by codegen, e.g. `$event` -> `_ev`) match any short run.
func locateExprInGoLine(goLine, expr string) (int, int, bool) {
	if expr == "" {
		return 0, 0, false
	}
	from := 0
	for from <= len(goLine) {
		k := strings.Index(goLine[from:], expr)
		if k < 0 {
			break
		}
		s := from + k
		e := s + len(expr)
		okL := s == 0 || !isIdentChar(expr[0]) || !isIdentChar(goLine[s-1])
		okR := e == len(goLine) || !isIdentChar(expr[len(expr)-1]) || !isIdentChar(goLine[e])
		if okL && okR {
			return s, e, true
		}
		from = s + 1
	}
	re := fuzzyExprRegexp(expr)
	if re == nil {
		return 0, 0, false
	}
	if loc := re.FindStringIndex(goLine); loc != nil {
		return loc[0], loc[1], true
	}
	return 0, 0, false
}

func fuzzyExprRegexp(expr string) *regexp.Regexp {
	var b strings.Builder
	sig := 0
	for i := 0; i < len(expr); {
		ch := expr[i]
		if isHSpace(ch) || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if ch == '$' && i+1 < len(expr) && isIdentChar(expr[i+1]) {
			j := i + 1
			for j < len(expr) && isIdentChar(expr[j]) {
				j++
			}
			b.WriteString(`[\w.()]+?\s*`)
			i = j
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(ch)))
		b.WriteString(`\s*`)
		sig++
		i++
	}
	if sig < 2 {
		return nil
	}
	pat := strings.TrimSuffix(b.String(), `\s*`)
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil
	}
	return re
}

func isHSpace(ch byte) bool { return ch == ' ' || ch == '\t' }

func hasKeywordSpace(s, w string) bool {
	return strings.HasPrefix(s, w) && len(s) > len(w) && isHSpace(s[len(w)])
}

func hasWordPrefix(s, w string) bool {
	if !strings.HasPrefix(s, w) {
		return false
	}
	return len(s) == len(w) || !isIdentChar(s[len(w)])
}

// findWord returns the index of the first whole-word occurrence of w in s.
func findWord(s, w string) int {
	from := 0
	for {
		k := strings.Index(s[from:], w)
		if k < 0 {
			return -1
		}
		i := from + k
		if (i == 0 || !isIdentChar(s[i-1])) && (i+len(w) == len(s) || !isIdentChar(s[i+len(w)])) {
			return i
		}
		from = i + 1
	}
}

// indexTopLevelInLine returns the index of the first byte in stops at paren /
// bracket depth 0 (skipping Go literals) at or after from, or len(line).
func indexTopLevelInLine(line string, from int, stops string) int {
	depth := 0
	for i := from; i < len(line); {
		ch := line[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			i = skipLineLiteral(line, i)
			continue
		}
		if depth == 0 && strings.IndexByte(stops, ch) >= 0 {
			return i
		}
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		}
		i++
	}
	return len(line)
}

// matchBraceInLine returns the index of the '}' matching the '{' at open within
// line (Go literal aware), or -1 when the brace continues past the line.
func matchBraceInLine(line string, open int) int {
	depth := 0
	for i := open; i < len(line); {
		ch := line[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			i = skipLineLiteral(line, i)
			continue
		}
		switch ch {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

func skipLineLiteral(line string, i int) int {
	q := line[i]
	i++
	for i < len(line) {
		if line[i] == '\\' && q != '`' {
			i += 2
			continue
		}
		if line[i] == q {
			return i + 1
		}
		i++
	}
	return len(line)
}
