// .gx <-> *_gx.go SourceMap v2 with sub-line expression spans powered directly
// by FileAST expression Spans (zero line-by-line regex/heuristic expression scanning)
// and LSP UTF-16 position helpers.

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
func BuildSourceMap(gxFilename, goFilename string, gxSrc, goSrc []byte) SourceMap {
	ast, _ := ParseRecover(gxFilename, string(gxSrc))
	return buildSourceMapWithAST(ast, gxFilename, goFilename, gxSrc, goSrc)
}

func buildSourceMapWithAST(ast *FileAST, gxFilename, goFilename string, gxSrc, goSrc []byte) SourceMap {
	gxLI := NewLineIndex(gxSrc)
	goLI := NewLineIndex(goSrc)
	goLines := strings.Split(string(goSrc), "\n")
	gxLineCount := gxLI.LineCount()
	exprSpansByLine := collectASTExprSpansByLine(ast, gxSrc, gxLI)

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
		if err != nil || gxLine < 1 || gxLine > gxLineCount {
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
		goLineStr := goLines[targetGoIdx]
		goLineSpan := goLI.LineBounds(goSrc, goLineNum)
		goOff := goLineSpan.Start

		matched := false
		for _, sp := range exprSpansByLine[gxLine] {
			exprText := string(sp.Slice(gxSrc))
			gs, ge, ok := locateExprInGoLine(goLineStr, exprText)
			if !ok {
				continue
			}
			matched = true
			sm.Mappings = append(sm.Mappings, SpanMapping{
				GXStart: gxLI.PosAt(sp.Start),
				GXEnd:   gxLI.PosAt(sp.End),
				GoStart: Pos{Offset: goOff + gs, Line: goLineNum, Col: gs + 1},
				GoEnd:   Pos{Offset: goOff + ge, Line: goLineNum, Col: ge + 1},
			})
		}
		if matched {
			continue
		}

		gxNonWS := gxLI.NonWSLineSpan(gxSrc, gxLine)
		goNonWS := goLI.NonWSLineSpan(goSrc, goLineNum)
		sm.Mappings = append(sm.Mappings, SpanMapping{
			GXStart: gxLI.PosAt(gxNonWS.Start),
			GXEnd:   gxLI.PosAt(gxNonWS.End),
			GoStart: goLI.PosAt(goNonWS.Start),
			GoEnd:   goLI.PosAt(goNonWS.End),
		})
	}
	return sm
}

// collectASTExprSpansByLine gathers every embedded Go expression Span from ast,
// clipped to its first line and indexed by originating 1-based .gx line number.
func collectASTExprSpansByLine(ast *FileAST, src []byte, li *LineIndex) map[int][]Span {
	out := make(map[int][]Span)
	if ast == nil {
		return out
	}

	record := func(anchorLine int, sp Span) {
		sp = sp.TrimSpace(src)
		if sp.IsEmpty() {
			return
		}
		startLine, _ := li.LineCol(sp.Start)
		lb := li.LineBounds(src, startLine)
		firstLineSpan := sp
		if firstLineSpan.End > lb.End {
			firstLineSpan = Span{Start: sp.Start, End: lb.End}.TrimSpace(src)
		}
		if firstLineSpan.IsEmpty() {
			return
		}
		out[startLine] = append(out[startLine], firstLineSpan)
		if anchorLine > 0 && anchorLine != startLine {
			out[anchorLine] = append(out[anchorLine], firstLineSpan)
		}
	}

	var walk func(nodes []Node)
	walk = func(nodes []Node) {
		for _, n := range nodes {
			switch tn := n.(type) {
			case *ElementNode:
				for _, a := range tn.Attrs {
					if !a.ValueSpan.IsEmpty() && a.ValueSpan.Start < len(src) && src[a.ValueSpan.Start] == '{' {
						record(a.Pos.Line, a.InnerValueSpan)
					}
				}
				for _, ns := range tn.NamedSlots {
					walk(ns.Content)
				}
				walk(tn.Children)
			case *IfNode:
				for _, br := range tn.Branches {
					record(br.Pos.Line, br.CondSpan)
					walk(br.Body)
				}
				walk(tn.ElseBody)
			case *SwitchNode:
				record(tn.Pos.Line, tn.ExprSpan)
				for _, cs := range tn.Cases {
					record(cs.Pos.Line, cs.ExprSpan)
					walk(cs.Body)
				}
				walk(tn.DefaultBody)
			case *ForNode:
				record(tn.Pos.Line, tn.ItemsExprSpan)
				record(tn.Pos.Line, tn.TrackExprSpan)
				walk(tn.Body)
				walk(tn.EmptyBody)
			case *KeyNode:
				record(tn.Pos.Line, tn.KeyExprSpan)
				walk(tn.Body)
			case *LetNode:
				record(tn.Pos.Line, tn.ExprSpan)
			}
		}
	}

	for i := range ast.Components {
		c := &ast.Components[i]
		for _, pd := range c.Params {
			if !pd.DefaultSpan.IsEmpty() {
				record(pd.Line, pd.DefaultSpan)
			}
		}
		walk(c.Body)
	}
	return out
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
// 0-based UTF-16 code-unit column (LSP `Position` encoding).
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
// `Position`) into a byte offset in src.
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

func computeLineOffsets(src []byte) []int {
	return NewLineIndex(src).offsets
}

// locateExprInGoLine finds the Go rendering of a .gx expression on goLine,
// returning [start,end) byte offsets.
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
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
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
