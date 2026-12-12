package lsp

// Bidirectional .gx <-> virtual *_gx.go coordinate mapping (SourceMap v2 spans)
// and translation of gopls diagnostics/locations back to .gx or companion .go.
// New code (gx tooling).

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gradii/gx/compiler"
)

// gxToGo maps a .gx byte offset into the generated Go text, anchoring on the
// identifier chain before the cursor so rewritten expressions ($event, @let
// locals) still land on the right Go token.
func gxToGo(sm compiler.SourceMap, gxText, goText []byte, gxOff int) (int, bool) {
	best := -1
	for i, m := range sm.Mappings {
		if m.GXStart.Offset <= gxOff && gxOff <= m.GXEnd.Offset {
			if best < 0 || m.GXEnd.Offset-m.GXStart.Offset < sm.Mappings[best].GXEnd.Offset-sm.Mappings[best].GXStart.Offset {
				best = i
			}
		}
	}
	if best < 0 {
		return 0, false
	}
	m := sm.Mappings[best]
	goOff := m.GoStart.Offset + (gxOff - m.GXStart.Offset)
	goOff = min(max(goOff, m.GoStart.Offset), max(m.GoEnd.Offset, m.GoStart.Offset))
	// Anchor refinement: find the same `a.b.c` chain inside the Go span.
	cs, _ := wordAt(gxText, gxOff, ".")
	chain := string(gxText[cs:gxOff])
	if chain != "" && m.GoEnd.Offset <= len(goText) && m.GoStart.Offset <= m.GoEnd.Offset {
		span := string(goText[m.GoStart.Offset:m.GoEnd.Offset])
		if goOff-len(chain) >= 0 && goOff <= len(goText) && string(goText[goOff-len(chain):goOff]) == chain {
			return goOff, true
		}
		if i := nearestIndex(span, chain, goOff-m.GoStart.Offset-len(chain)); i >= 0 {
			return m.GoStart.Offset + i + len(chain), true
		}
	}
	return goOff, true
}

func nearestIndex(hay, needle string, want int) int {
	best, bestD := -1, 1<<30
	for i := 0; ; {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			break
		}
		idx := i + j
		// Only accept matches on identifier boundaries.
		if idx == 0 || !isIdentByte(hay[idx-1]) && hay[idx-1] != '.' {
			d := idx - want
			if d < 0 {
				d = -d
			}
			if d < bestD {
				best, bestD = idx, d
			}
		}
		i = idx + 1
		if i >= len(hay) {
			break
		}
	}
	return best
}

// goToGX maps a generated Go byte offset back into the .gx text.
func goToGX(sm compiler.SourceMap, goOff int) (int, bool) {
	best := -1
	for i, m := range sm.Mappings {
		if m.GoStart.Offset <= goOff && goOff <= m.GoEnd.Offset {
			if best < 0 || m.GoEnd.Offset-m.GoStart.Offset < sm.Mappings[best].GoEnd.Offset-sm.Mappings[best].GoStart.Offset {
				best = i
			}
		}
	}
	if best < 0 {
		return 0, false
	}
	m := sm.Mappings[best]
	off := m.GXStart.Offset + (goOff - m.GoStart.Offset)
	return min(max(off, m.GXStart.Offset), max(m.GXEnd.Offset, m.GXStart.Offset)), true
}

// goRangeToGX maps a Go range in an overlay into a .gx range.
func goRangeToGX(ov overlay, r Range) (Range, bool) {
	s := offsetAt(ov.goText, r.Start)
	e := offsetAt(ov.goText, r.End)
	gs, ok := goToGX(ov.sm, s)
	if !ok {
		return Range{}, false
	}
	ge, ok := goToGX(ov.sm, e)
	if !ok || ge < gs {
		ge = gs + (e - s)
		if ge > len(ov.gxText) {
			ge = len(ov.gxText)
		}
	}
	return rangeAt(ov.gxText, gs, ge), true
}

// handleDiagnostics maps gopls overlay diagnostics onto the owning .gx buffer.
func (g *goplsProxy) handleDiagnostics(p PublishDiagnosticsParams) {
	ov, ok := g.overlayByGoURI(p.URI)
	if !ok || g.onDiags == nil {
		return
	}
	if p.Version != nil && *p.Version != ov.version {
		return // stale against the current overlay.
	}
	var out []Diagnostic
	for _, d := range p.Diagnostics {
		r, ok := goRangeToGX(ov, d.Range)
		if !ok {
			continue
		}
		if d.Severity != SeverityError && d.Severity != SeverityWarning {
			continue
		}
		out = append(out, Diagnostic{Range: r, Severity: d.Severity, Code: d.Code, Source: srcGopls, Message: demangle(d.Message)})
	}
	g.onDiags(ov.gxURI, ov.gxText, out)
}

var reLineDirective = regexp.MustCompile(`^\s*//line\s+(.+?):(\d+)(?::(\d+))?\s*$`)

// mapLocation rewrites a gopls Location pointing into generated *_gx.go (either a
// live overlay or a stale on-disk file) back to its .gx source.
func (s *server) mapLocation(loc Location) Location {
	path := uriToPath(loc.URI)
	if !strings.HasSuffix(path, "_gx.go") {
		return loc
	}
	if s.gopls != nil {
		if ov, ok := s.gopls.overlayByGoURI(loc.URI); ok {
			if r, ok := goRangeToGX(ov, loc.Range); ok {
				return Location{URI: ov.gxURI, Range: r}
			}
			return s.declLocationForGo(path, ov.goText, loc.Range.Start.Line)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return loc
	}
	lines := strings.Split(string(raw), "\n")
	gxPath := strings.TrimSuffix(path, "_gx.go") + ".gx"
	for i := min(loc.Range.Start.Line, len(lines)-1); i >= 0; i-- {
		m := reLineDirective.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		if !strings.HasSuffix(m[1], ".gx") {
			break // reset directive: plumbing line without a .gx origin.
		}
		n, _ := strconv.Atoi(m[2])
		gxLine := n + (loc.Range.Start.Line - i - 1)
		if text, ok := s.ws.readText(gxPath); ok {
			return Location{URI: pathToURI(gxPath), Range: lineRange(text, gxLine)}
		}
	}
	return s.declLocationForGo(path, raw, loc.Range.Start.Line)
}

// declLocationForGo falls back to the `component` declaration whose type name
// appears on the generated Go line (e.g. `func (u *TTabs) Mount`).
func (s *server) declLocationForGo(goPath string, goText []byte, line0 int) Location {
	gxPath := strings.TrimSuffix(goPath, "_gx.go") + ".gx"
	text, ok := s.ws.readText(gxPath)
	if !ok {
		return Location{URI: pathToURI(goPath), Range: Range{Start: Position{Line: line0}, End: Position{Line: line0}}}
	}
	ls, le := lineBounds(goText, line0+1)
	goLine := string(goText[ls:le])
	ast, _ := compiler.ParseRecover(filepath.Base(gxPath), string(text))
	if ast != nil {
		for _, c := range ast.Components {
			if strings.Contains(goLine, c.Name) {
				return Location{URI: pathToURI(gxPath), Range: componentNameRange(text, &c)}
			}
		}
	}
	return Location{URI: pathToURI(gxPath), Range: Range{}}
}

// componentNameRange returns the range of the component's Name in its `component (...) Name(` header.
func componentNameRange(text []byte, c *compiler.ComponentDecl) Range {
	for l := c.Line; l <= c.Line+3; l++ {
		s, e := lineBounds(text, l)
		line := string(text[s:e])
		if !strings.Contains(line, "component") && l == c.Line {
			continue
		}
		if i := strings.Index(line, ") "+c.Name); i >= 0 {
			return rangeAt(text, s+i+2, s+i+2+len(c.Name))
		}
		if i := strings.Index(line, "component "+c.Name); i >= 0 {
			return rangeAt(text, s+i+10, s+i+10+len(c.Name))
		}
	}
	return lineRange(text, c.Line)
}
