package lsp

// UTF-16 position, URI, and identifier-scanning helpers.
// New code: LSP coordinate glue over compiler.OffsetToUTF16LineCol / UTF16LineColToOffset.

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gradii/gx/compiler"
)

// posAt converts a byte offset in text to an LSP UTF-16 Position.
func posAt(text []byte, off int) Position {
	if off < 0 {
		off = 0
	}
	if off > len(text) {
		off = len(text)
	}
	l, c := compiler.OffsetToUTF16LineCol(text, off)
	return Position{Line: l, Character: c}
}

// offsetAt converts an LSP UTF-16 Position to a byte offset in text.
func offsetAt(text []byte, p Position) int {
	off := compiler.UTF16LineColToOffset(text, p.Line, p.Character)
	if off < 0 {
		return 0
	}
	if off > len(text) {
		return len(text)
	}
	return off
}

func rangeAt(text []byte, start, end int) Range {
	if end < start {
		end = start
	}
	return Range{Start: posAt(text, start), End: posAt(text, end)}
}

// lineBounds returns the byte offsets [start, end) of the 1-based line (end excludes '\n').
func lineBounds(text []byte, line1 int) (int, int) {
	if line1 < 1 {
		line1 = 1
	}
	start := 0
	for l := 1; l < line1; l++ {
		i := indexByteFrom(text, '\n', start)
		if i < 0 {
			return len(text), len(text)
		}
		start = i + 1
	}
	end := indexByteFrom(text, '\n', start)
	if end < 0 {
		end = len(text)
	}
	if end > start && text[end-1] == '\r' {
		end--
	}
	return start, end
}

func indexByteFrom(text []byte, b byte, from int) int {
	for i := from; i < len(text); i++ {
		if text[i] == b {
			return i
		}
	}
	return -1
}

// lineRange returns the trimmed (non-whitespace) range of a 1-based line.
func lineRange(text []byte, line1 int) Range {
	s, e := lineBounds(text, line1)
	for s < e && (text[s] == ' ' || text[s] == '\t') {
		s++
	}
	return rangeAt(text, s, e)
}

// findInLine locates needle on a 1-based line, returning its byte span.
func findInLine(text []byte, line1 int, needle string) (int, int, bool) {
	if needle == "" {
		return 0, 0, false
	}
	s, e := lineBounds(text, line1)
	if i := strings.Index(string(text[s:e]), needle); i >= 0 {
		return s + i, s + i + len(needle), true
	}
	return 0, 0, false
}

// compilerPosOffset converts a compiler.Pos (1-based line/col, byte offset) to a byte offset.
func compilerPosOffset(text []byte, p compiler.Pos) int {
	if p.Offset > 0 && p.Offset <= len(text) {
		return p.Offset
	}
	s, e := lineBounds(text, p.Line)
	off := s + p.Col - 1
	if p.Col < 1 {
		off = s
	}
	if off > e {
		off = e
	}
	return off
}

func isIdentByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b >= 0x80
}

// wordAt returns the [start,end) span of the identifier-like word around off. extra
// lists additional bytes treated as word characters (e.g. ".-$:@").
func wordAt(text []byte, off int, extra string) (int, int) {
	in := func(b byte) bool { return isIdentByte(b) || strings.IndexByte(extra, b) >= 0 }
	s := off
	for s > 0 && in(text[s-1]) {
		s--
	}
	e := off
	for e < len(text) && in(text[e]) {
		e++
	}
	return s, e
}

// uriToPath converts a file:// URI to a native filesystem path.
func uriToPath(uri string) string {
	if !strings.HasPrefix(uri, "file:") {
		return uri
	}
	u, err := url.Parse(uri)
	if err != nil {
		return strings.TrimPrefix(uri, "file://")
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

// pathToURI converts a native filesystem path to a file:// URI.
func pathToURI(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// levenshtein computes the edit distance between a and b (bytes).
func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// closestName returns the candidate with the smallest edit distance to name
// (bounded to a sensible typo threshold), or "".
func closestName(name string, candidates []string) string {
	best, bestD := "", 1<<30
	limit := max(2, len(name)/3)
	for _, c := range candidates {
		if d := levenshtein(strings.ToLower(name), strings.ToLower(c)); d < bestD {
			best, bestD = c, d
		}
	}
	if bestD > limit {
		return ""
	}
	return best
}
