package compiler

import (
	"bytes"
	"sort"
	"strings"
)

// Span represents a half-open [Start, End) byte offset range in a source file.
type Span struct {
	Start int
	End   int
}

func (s Span) IsValid() bool         { return s.Start >= 0 && s.End >= s.Start }
func (s Span) IsEmpty() bool         { return s.End <= s.Start }
func (s Span) Len() int              { return max(0, s.End-s.Start) }
func (s Span) Contains(off int) bool { return off >= s.Start && off <= s.End }

func (s Span) Slice(src []byte) []byte {
	if s.Start < 0 || s.End < s.Start || s.Start > len(src) {
		return nil
	}
	end := min(s.End, len(src))
	return src[s.Start:end]
}

func (s Span) Text(src string) string {
	if s.Start < 0 || s.End < s.Start || s.Start > len(src) {
		return ""
	}
	end := min(s.End, len(src))
	return src[s.Start:end]
}

// TrimSpace returns a sub-span with leading and trailing ASCII whitespace trimmed.
func (s Span) TrimSpace(src []byte) Span {
	lo := max(0, min(s.Start, len(src)))
	hi := max(lo, min(s.End, len(src)))
	for lo < hi && isASCIISpace(src[lo]) {
		lo++
	}
	for hi > lo && isASCIISpace(src[hi-1]) {
		hi--
	}
	return Span{Start: lo, End: hi}
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// TokenFlags records auxiliary lexical flags shared by TemplateToken and StyleToken.
type TokenFlags uint8

const (
	// TokenFlagUnterminated marks an unclosed string, block comment, or Go expression island.
	TokenFlagUnterminated TokenFlags = 1 << iota
	// TokenFlagNewlineBefore marks a token preceded by at least one '\n' since the previous non-trivia token.
	TokenFlagNewlineBefore
)

// LineIndex maps 0-based byte offsets to 1-based (Line, Col) coordinates in O(log L).
type LineIndex struct {
	offsets []int
	srcLen  int
}

func NewLineIndex(src []byte) *LineIndex {
	offs := make([]int, 1, bytes.Count(src, []byte{'\n'})+1)
	offs[0] = 0
	for i, b := range src {
		if b == '\n' {
			offs = append(offs, i+1)
		}
	}
	return &LineIndex{offsets: offs, srcLen: len(src)}
}

func NewLineIndexString(src string) *LineIndex {
	n := 1
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			n++
		}
	}
	offs := make([]int, 1, n)
	offs[0] = 0
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			offs = append(offs, i+1)
		}
	}
	return &LineIndex{offsets: offs, srcLen: len(src)}
}

func (li *LineIndex) LineCount() int {
	if li == nil || len(li.offsets) == 0 {
		return 1
	}
	return len(li.offsets)
}

// LineCol returns 1-based (line, col) for a 0-based byte offset.
func (li *LineIndex) LineCol(offset int) (line, col int) {
	if li == nil || len(li.offsets) == 0 {
		return 1, max(1, offset+1)
	}
	if offset < 0 {
		offset = 0
	}
	if offset > li.srcLen {
		offset = li.srcLen
	}
	idx := sort.Search(len(li.offsets), func(i int) bool {
		return li.offsets[i] > offset
	}) - 1
	if idx < 0 {
		idx = 0
	}
	return idx + 1, offset - li.offsets[idx] + 1
}

// PosAt converts a 0-based byte offset to a compiler.Pos.
func (li *LineIndex) PosAt(offset int) Pos {
	clamped := offset
	if clamped < 0 {
		clamped = 0
	}
	if li != nil && clamped > li.srcLen {
		clamped = li.srcLen
	}
	line, col := li.LineCol(clamped)
	return Pos{Offset: clamped, Line: line, Col: col}
}

// LineBounds returns the [start, end) byte span of 1-based line (excluding trailing '\r' and '\n').
func (li *LineIndex) LineBounds(src []byte, line1 int) Span {
	if li == nil || len(li.offsets) == 0 {
		return Span{}
	}
	if line1 < 1 {
		line1 = 1
	}
	if line1 > len(li.offsets) {
		line1 = len(li.offsets)
	}
	s := li.offsets[line1-1]
	e := len(src)
	if line1 < len(li.offsets) {
		e = li.offsets[line1] - 1
	}
	if e > len(src) {
		e = len(src)
	}
	if e > s && src[e-1] == '\r' {
		e--
	}
	return Span{Start: s, End: e}
}

// NonWSLineSpan returns the non-whitespace span on 1-based line (or the line start if blank).
func (li *LineIndex) NonWSLineSpan(src []byte, line1 int) Span {
	b := li.LineBounds(src, line1)
	s, e := b.Start, b.End
	for s < e && (src[s] == ' ' || src[s] == '\t' || src[s] == '\r') {
		s++
	}
	for e > s && (src[e-1] == ' ' || src[e-1] == '\t' || src[e-1] == '\r') {
		e--
	}
	if s >= b.End {
		return Span{Start: b.Start, End: b.End}
	}
	return Span{Start: s, End: e}
}

// scanQuotedBytes scans `"..."`, `'...'`, or “ `...` “ starting at src[start] up to limit.
// Double/single-quoted literals stop before an unescaped '\n' unless allowMultilineQuoted is true.
func scanQuotedBytes(src []byte, start, limit int, allowMultilineQuoted bool) (end int, terminated bool) {
	if start >= limit {
		return start, false
	}
	q := src[start]
	i := start + 1
	if q == '`' {
		for i < limit {
			if src[i] == '`' {
				return i + 1, true
			}
			i++
		}
		return limit, false
	}
	for i < limit {
		ch := src[i]
		if ch == '\\' {
			if i+1 >= limit {
				return limit, false
			}
			if !allowMultilineQuoted && src[i+1] == '\n' {
				return i + 1, false
			}
			i += 2
			continue
		}
		if !allowMultilineQuoted && ch == '\n' {
			return i, false
		}
		if ch == q {
			return i + 1, true
		}
		i++
	}
	return limit, false
}

// scanLineCommentBytes scans `//...` starting at src[start] up to '\n' or limit (does not consume '\n').
func scanLineCommentBytes(src []byte, start, limit int) int {
	i := start + 2
	for i < limit && src[i] != '\n' {
		i++
	}
	return i
}

// scanBlockCommentBytes scans `/*...*/` starting at src[start] up to limit.
func scanBlockCommentBytes(src []byte, start, limit int) (end int, terminated bool) {
	i := start + 2
	for i+1 < limit {
		if src[i] == '*' && src[i+1] == '/' {
			return i + 2, true
		}
		i++
	}
	return limit, false
}

// scanHTMLCommentBytes scans `<!--...-->` starting at src[start] up to limit.
func scanHTMLCommentBytes(src []byte, start, limit int) (end int, terminated bool) {
	i := start + 4
	for i+2 < limit {
		if src[i] == '-' && src[i+1] == '-' && src[i+2] == '>' {
			return i + 3, true
		}
		i++
	}
	return limit, false
}

// scanStyleClosingTagBytes locates `</style>` starting from start up to limit,
// safely ignoring occurrences inside `"..."`, “ `...` “, `//...`, and `/*...*/`.
func scanStyleClosingTagBytes(src []byte, start, limit int) (bodyEnd, closeEnd int, found bool) {
	i := start
	for i < limit {
		ch := src[i]
		if ch == '"' || ch == '`' {
			i, _ = scanQuotedBytes(src, i, limit, false)
			continue
		}
		if ch == '/' && i+1 < limit {
			if src[i+1] == '/' {
				i = scanLineCommentBytes(src, i, limit)
				continue
			}
			if src[i+1] == '*' {
				i, _ = scanBlockCommentBytes(src, i, limit)
				continue
			}
		}
		if ch == '<' && i+7 < limit && src[i+1] == '/' &&
			src[i+2] == 's' && src[i+3] == 't' && src[i+4] == 'y' && src[i+5] == 'l' && src[i+6] == 'e' {
			j := i + 7
			for j < limit && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j < limit && src[j] == '>' {
				return i, j + 1, true
			}
		}
		i++
	}
	return limit, limit, false
}

func isIdentChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
}

// skipStringOrCommentInSlice skips a Go string/rune/raw literal or `//` / `/* */` comment
// starting at s[i], returning the next index or -1 if s[i] does not start one.
func skipStringOrCommentInSlice(s string, i int) int {
	ch := s[i]
	if ch == '"' || ch == '\'' || ch == '`' {
		end, _ := scanQuotedBytes([]byte(s), i, len(s), true)
		return end
	}
	if i+1 < len(s) && ch == '/' && s[i+1] == '/' {
		for i < len(s) && s[i] != '\n' {
			i++
		}
		return i
	}
	if i+1 < len(s) && ch == '/' && s[i+1] == '*' {
		end, _ := scanBlockCommentBytes([]byte(s), i, len(s))
		return end
	}
	return -1
}

// splitTopLevel splits s by sep at top-level delimiter depth 0 (Go literal & comment aware).
func splitTopLevel(s string, sep byte) []string {
	var out []string
	start := 0
	dParen, dBrack, dBrace := 0, 0, 0
	for i := 0; i < len(s); {
		if next := skipStringOrCommentInSlice(s, i); next >= 0 {
			i = next
			continue
		}
		switch s[i] {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			dBrace++
		case '}':
			if dBrace > 0 {
				dBrace--
			}
		case sep:
			if dParen == 0 && dBrack == 0 && dBrace == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
		i++
	}
	out = append(out, s[start:])
	return out
}

// indexTopLevelByte returns the byte index of target at delimiter depth 0 in s, or -1.
func indexTopLevelByte(s string, target byte) int {
	dParen, dBrack, dBrace := 0, 0, 0
	for i := 0; i < len(s); {
		if next := skipStringOrCommentInSlice(s, i); next >= 0 {
			i = next
			continue
		}
		if dParen == 0 && dBrack == 0 && dBrace == 0 && s[i] == target {
			return i
		}
		switch s[i] {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			dBrace++
		case '}':
			if dBrace > 0 {
				dBrace--
			}
		}
		i++
	}
	return -1
}

// indexTopLevelByteInSpan returns the absolute byte offset in src of target at delimiter
// depth 0 within sp, or -1 if absent.
func indexTopLevelByteInSpan(src []byte, sp Span, target byte) int {
	dParen, dBrack, dBrace := 0, 0, 0
	limit := min(sp.End, len(src))
	for i := max(0, sp.Start); i < limit; {
		ch := src[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			i, _ = scanQuotedBytes(src, i, limit, true)
			continue
		}
		if i+1 < limit && ch == '/' && src[i+1] == '/' {
			i = scanLineCommentBytes(src, i, limit)
			continue
		}
		if i+1 < limit && ch == '/' && src[i+1] == '*' {
			i, _ = scanBlockCommentBytes(src, i, limit)
			continue
		}
		if dParen == 0 && dBrack == 0 && dBrace == 0 && ch == target {
			return i
		}
		switch ch {
		case '(':
			dParen++
		case ')':
			if dParen > 0 {
				dParen--
			}
		case '[':
			dBrack++
		case ']':
			if dBrack > 0 {
				dBrack--
			}
		case '{':
			dBrace++
		case '}':
			if dBrace > 0 {
				dBrace--
			}
		}
		i++
	}
	return -1
}

// skipWSAndCommentsInSpan advances i past ASCII whitespace and Go `//` or `/* */` comments inside [i, limit).
func skipWSAndCommentsInSpan(src []byte, i, limit int) int {
	limit = min(limit, len(src))
	for i < limit {
		ch := src[i]
		if isASCIISpace(ch) {
			i++
			continue
		}
		if i+1 < limit && ch == '/' && src[i+1] == '/' {
			i = scanLineCommentBytes(src, i, limit)
			continue
		}
		if i+1 < limit && ch == '/' && src[i+1] == '*' {
			i, _ = scanBlockCommentBytes(src, i, limit)
			continue
		}
		break
	}
	return i
}

// trimCommentsAndSpaceInSpan trims both leading and trailing ASCII whitespace
// and Go `//` or `/* */` comments from sp via a single forward literal-aware pass.
func trimCommentsAndSpaceInSpan(src []byte, sp Span) Span {
	limit := min(sp.End, len(src))
	i := max(0, min(sp.Start, limit))
	firstCode := -1
	lastCodeEnd := -1
	for i < limit {
		ch := src[i]
		if isASCIISpace(ch) {
			i++
			continue
		}
		if i+1 < limit && ch == '/' && src[i+1] == '/' {
			i = scanLineCommentBytes(src, i, limit)
			continue
		}
		if i+1 < limit && ch == '/' && src[i+1] == '*' {
			i, _ = scanBlockCommentBytes(src, i, limit)
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			end, _ := scanQuotedBytes(src, i, limit, true)
			if firstCode < 0 {
				firstCode = i
			}
			lastCodeEnd = end
			i = end
			continue
		}
		if firstCode < 0 {
			firstCode = i
		}
		lastCodeEnd = i + 1
		i++
	}
	if firstCode < 0 {
		return Span{Start: i, End: i}
	}
	return Span{Start: firstCode, End: lastCodeEnd}
}

// stripCommentsInSpan returns string(sp.Slice(src)) with Go `//` and `/* */` comments stripped.
func stripCommentsInSpan(src []byte, sp Span) string {
	raw := sp.Slice(src)
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	i := 0
	for i < len(raw) {
		ch := raw[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			end, _ := scanQuotedBytes(raw, i, len(raw), true)
			b.Write(raw[i:end])
			i = end
			continue
		}
		if i+1 < len(raw) && ch == '/' && raw[i+1] == '/' {
			i = scanLineCommentBytes(raw, i, len(raw))
			continue
		}
		if i+1 < len(raw) && ch == '/' && raw[i+1] == '*' {
			end, _ := scanBlockCommentBytes(raw, i, len(raw))
			for k := i; k < end; k++ {
				if raw[k] == '\n' {
					b.WriteByte('\n')
				}
			}
			i = end
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return strings.TrimSpace(b.String())
}

func splitKeywordPair(s, kw string) (string, string, bool) {
	i := 0
	for i < len(s) && isIdentChar(s[i]) {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	lhs := s[:i]
	rest := strings.TrimLeft(s[i:], " \t\r\n")
	if !strings.HasPrefix(rest, kw) || len(rest) <= len(kw) {
		return "", "", false
	}
	after := rest[len(kw)]
	if after != ' ' && after != '\t' && after != '\r' && after != '\n' {
		return "", "", false
	}
	rhs := strings.TrimSpace(rest[len(kw):])
	return lhs, rhs, true
}
