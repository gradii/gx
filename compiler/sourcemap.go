package compiler

import (
	"strconv"
	"strings"
)

// BuildSourceMap scans formatted *_gx.go output for `//line <gxFile>:<gxLine>`
// directives and builds a bidirectional line/column/byte-offset SourceMap between
// .gx expressions and generated Go lines (used for diagnostics and v0.2 gx lsp).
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

		gxLineStr := gxLines[gxLine-1]
		goLineStr := goLines[targetGoIdx]

		gxOff := lineOffsetAt(gxLineOffsets, gxLine)
		goOff := lineOffsetAt(goLineOffsets, goLineNum)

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
func (sm SourceMap) MapGoPosToGX(goLine, goCol int) (Pos, bool) {
	for _, m := range sm.Mappings {
		if goLine >= m.GoStart.Line && goLine <= m.GoEnd.Line {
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
	}
	return Pos{}, false
}

// MapGXPosToGo maps a 1-based (line, col) in a .gx file to its first emitted *_gx.go Pos.
func (sm SourceMap) MapGXPosToGo(gxLine, gxCol int) (Pos, bool) {
	for _, m := range sm.Mappings {
		if gxLine >= m.GXStart.Line && gxLine <= m.GXEnd.Line {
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
	}
	return Pos{}, false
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
