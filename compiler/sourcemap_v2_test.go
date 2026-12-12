package compiler

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/json"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const sourceMapV2Fixture = `package panel

import "fmt"

component (u *Panel) Panel(
	in Title: string = "Panel",
) state {
	<style>
		.active { bg: $accent.primary; }
		.card {
			padding: 4;
		}
	</style>

	<VBox gap=4>
		<Label text={u.a()} class:active={u.b()} @Click={u.c()} />
		<Button label={fmt.Sprint(u.Title.Get())} @KeyDown={u.onKey($event)} />
		@for (row of u.rows(); track row.ID) {
			<Label text={row.Name} />
		}
	</VBox>
}
`

// gxStyleLines returns the 1-based .gx lines inside (and including) <style> blocks.
func gxStyleLines(src string) map[int]bool {
	out := make(map[int]bool)
	in := false
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, "<style>") {
			in = true
		}
		if in {
			out[i+1] = true
		}
		if strings.Contains(l, "</style>") {
			in = false
		}
	}
	return out
}

// simulateLineTable applies Go's sticky `//line` semantics to goSrc and returns,
// per 1-based Go line, the (file, line) the compiler attributes it to.
func simulateLineTable(goSrc []byte, goFile string) (files []string, lines []int) {
	cur, base, baseIdx := goFile, 1, 0
	src := strings.Split(string(goSrc), "\n")
	files = make([]string, len(src)+1)
	lines = make([]int, len(src)+1)
	for i, l := range src {
		if strings.HasPrefix(l, "//line ") {
			spec := strings.TrimPrefix(l, "//line ")
			c := strings.LastIndexByte(spec, ':')
			n, _ := strconv.Atoi(spec[c+1:])
			cur, base, baseIdx = spec[:c], n, i+1
			continue
		}
		files[i+1] = cur
		if cur == goFile && baseIdx == 0 {
			lines[i+1] = i + 1
		} else {
			lines[i+1] = base + (i - baseIdx)
		}
	}
	return files, lines
}

func TestLineResetsConfineGXAttributionToMappedLines(t *testing.T) {
	for name, src := range map[string]string{"panel.gx": sourceMapV2Fixture, "tabs.gx": mustReadFile(t, "../tkit/tabs.gx")} {
		res, err := CompileFile(name, []byte(src))
		if err != nil {
			t.Fatalf("%s: CompileFile: %v", name, err)
		}
		goFile := strings.TrimSuffix(name, ".gx") + "_gx.go"
		mustParseValidGo(t, goFile, res.GoCode)
		if again, err := format.Source(res.GoCode); err != nil || !bytes.Equal(again, res.GoCode) {
			t.Fatalf("%s: generated code is not gofmt-clean (err=%v)", name, err)
		}
		goLines := strings.Split(string(res.GoCode), "\n")
		gxLineCount := len(strings.Split(src, "\n"))
		styleLines := gxStyleLines(src)
		files, lines := simulateLineTable(res.GoCode, goFile)
		gxDirectives := 0
		for i := 1; i <= len(goLines); i++ {
			l := goLines[i-1]
			if strings.HasPrefix(l, "//line "+goFile+":") {
				want := "//line " + goFile + ":" + strconv.Itoa(i+1)
				if l != want {
					t.Fatalf("%s: reset at Go line %d = %q, want %q", name, i, l, want)
				}
				continue
			}
			if strings.HasPrefix(l, "//line "+name+":") {
				gxDirectives++
				continue
			}
			if strings.HasPrefix(l, "//line ") {
				continue
			}
			switch files[i] {
			case goFile:
				if lines[i] != i {
					t.Fatalf("%s: Go line %d attributed to %s:%d (drift)", name, i, goFile, lines[i])
				}
			case name:
				if i < 2 || !strings.HasPrefix(goLines[i-2], "//line "+name+":") {
					t.Fatalf("%s: Go line %d (%q) inherits sticky .gx attribution %s:%d", name, i, l, name, lines[i])
				}
				if lines[i] < 1 || lines[i] > gxLineCount || styleLines[lines[i]] {
					t.Fatalf("%s: Go line %d attributed to invalid/<style> .gx line %d", name, i, lines[i])
				}
			default:
				t.Fatalf("%s: Go line %d attributed to unexpected file %q", name, i, files[i])
			}
		}
		if gxDirectives == 0 {
			t.Fatalf("%s: no .gx //line directives emitted", name)
		}
		if !strings.Contains(string(res.GoCode), "//line "+name+":") || !regexpMountDirective(name).Match(res.GoCode) {
			t.Fatalf("%s: missing //line directive above Mount\n%s", name, res.GoCode)
		}
	}
}

func regexpMountDirective(gxName string) interface{ Match([]byte) bool } {
	return matcherFunc(func(b []byte) bool {
		lines := strings.Split(string(b), "\n")
		for i := 1; i < len(lines); i++ {
			if strings.HasPrefix(lines[i], "func (") && strings.Contains(lines[i], ") Mount(m *") &&
				strings.HasPrefix(lines[i-1], "//line "+gxName+":") {
				return true
			}
		}
		return false
	})
}

type matcherFunc func([]byte) bool

func (f matcherFunc) Match(b []byte) bool { return f(b) }

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestSourceMapV2SubLineExpressionSpans(t *testing.T) {
	res, err := CompileFile("panel.gx", []byte(sourceMapV2Fixture))
	if err != nil {
		t.Fatalf("CompileFile: %v", err)
	}
	sm := res.SourceMap
	gxLines := strings.Split(sourceMapV2Fixture, "\n")
	goLines := strings.Split(string(res.GoCode), "\n")
	gxOffs := computeLineOffsets([]byte(sourceMapV2Fixture))

	check := func(needleLine, expr, goWant string) {
		t.Helper()
		ln := 0
		for i, l := range gxLines {
			if strings.Contains(l, needleLine) {
				ln = i + 1
				break
			}
		}
		if ln == 0 {
			t.Fatalf("fixture missing %q", needleLine)
		}
		col := strings.Index(gxLines[ln-1], expr) + 1
		var span *SpanMapping
		for k := range sm.Mappings {
			m := &sm.Mappings[k]
			if m.GXStart.Line == ln && m.GXStart.Col == col {
				span = m
				break
			}
		}
		if span == nil {
			t.Fatalf("no exact span for %q at %d:%d; mappings=%+v", expr, ln, col, sm.Mappings)
		}
		if span.GXEnd.Col != col+len(expr) || span.GXStart.Offset != gxOffs[ln-1]+col-1 {
			t.Fatalf("bad .gx span for %q: %+v", expr, span)
		}
		goText := goLines[span.GoStart.Line-1][span.GoStart.Col-1 : span.GoEnd.Col-1]
		if goText != goWant {
			t.Fatalf("span for %q maps to Go text %q, want %q", expr, goText, goWant)
		}
		// Round trips at a column inside the expression.
		mid := col + len(expr)/2
		gp, ok := sm.MapGXPosToGo(ln, mid)
		if !ok || gp.Line != span.GoStart.Line || gp.Col < span.GoStart.Col || gp.Col > span.GoEnd.Col {
			t.Fatalf("MapGXPosToGo(%d,%d)=%+v,%v want inside %+v", ln, mid, gp, ok, span)
		}
		xp, ok := sm.MapGoPosToGX(span.GoStart.Line, span.GoStart.Col+1)
		if !ok || xp.Line != ln || xp.Col != col+1 {
			t.Fatalf("MapGoPosToGX(%d,%d)=%+v,%v want %d:%d", span.GoStart.Line, span.GoStart.Col+1, xp, ok, ln, col+1)
		}
	}
	line := `<Label text={u.a()} class:active={u.b()} @Click={u.c()} />`
	check(line, "u.a()", "u.a()")
	check(line, "u.b()", "u.b()")
	check(line, "u.c()", "u.c()")
	check(`<Button label=`, "fmt.Sprint(u.Title.Get())", "fmt.Sprint(u.Title.Get())")
	check(`<Button label=`, "u.onKey($event)", "u.onKey(_ev)")
	check(`@for (row of`, "u.rows()", "u.rows()")
	check(`in Title: string`, `"Panel"`, `"Panel"`)

	// Distinct sub-line spans on one .gx line must map to distinct Go lines.
	seen := map[int]bool{}
	for _, m := range sm.Mappings {
		if strings.Contains(gxLines[m.GXStart.Line-1], line) {
			seen[m.GoStart.Line] = true
		}
	}
	if len(seen) < 3 {
		t.Fatalf("expected >=3 distinct Go lines for multi-expression .gx line, got %v", seen)
	}
}

func TestUTF16LineColHelpers(t *testing.T) {
	src := []byte("ab\n😀x\né\n")
	cases := []struct {
		off, line, col int
	}{
		{0, 0, 0}, {2, 0, 2}, {3, 1, 0}, {7, 1, 2}, {8, 1, 3}, {9, 2, 0}, {11, 2, 1}, {12, 3, 0},
	}
	for _, c := range cases {
		l, col := OffsetToUTF16LineCol(src, c.off)
		if l != c.line || col != c.col {
			t.Fatalf("OffsetToUTF16LineCol(%d)=(%d,%d) want (%d,%d)", c.off, l, col, c.line, c.col)
		}
		if back := UTF16LineColToOffset(src, c.line, c.col); back != c.off {
			t.Fatalf("UTF16LineColToOffset(%d,%d)=%d want %d", c.line, c.col, back, c.off)
		}
	}
	if got := UTF16LineColToOffset(src, 1, 1); got != 3 { // middle of surrogate pair snaps to rune start
		t.Fatalf("surrogate mid col: got %d want 3", got)
	}
	if got := UTF16LineColToOffset(src, 0, 99); got != 2 { // clamps to line end
		t.Fatalf("clamp col: got %d want 2", got)
	}
	if got := UTF16LineColToOffset(src, 99, 0); got != len(src) {
		t.Fatalf("clamp line: got %d want %d", got, len(src))
	}
	if l, c := OffsetToUTF16LineCol(src, 999); l != 3 || c != 0 {
		t.Fatalf("clamp offset: got (%d,%d)", l, c)
	}
	if l, c := OffsetToUTF16LineCol(src, 5); l != 1 || c != 0 { // inside the emoji -> rune start
		t.Fatalf("mid-rune offset: got (%d,%d)", l, c)
	}
}

// TestDWARFLineTableTkit compiles the real tkit package test binary with freshly
// generated *_gx.go (via -overlay, so the workspace is never modified) using
// -gcflags=all=-N -l and asserts from the DWARF .debug_line table that 100% of
// PCs attributed to a .gx file land on an in-range, non-<style> line that a
// `//line` directive explicitly designates, and that generated-file PCs stay in
// range of *_gx.go.
func TestDWARFLineTableTkit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a tkit test binary")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	tkitDir := filepath.Join(root, "tkit")
	gxFiles, _ := filepath.Glob(filepath.Join(tkitDir, "*.gx"))
	if len(gxFiles) == 0 {
		t.Skip("no tkit .gx sources")
	}
	peers, err := IndexDirectoryPeers(tkitDir, nil)
	if err != nil {
		t.Fatalf("IndexDirectoryPeers: %v", err)
	}
	tmp := t.TempDir()
	overlay := map[string]map[string]string{"Replace": {}}
	type gxInfo struct {
		lines    int
		style    map[int]bool
		allowed  map[int]bool
		goLines  int
		goSource string
	}
	infos := make(map[string]*gxInfo)
	for _, gxPath := range gxFiles {
		base := filepath.Base(gxPath)
		raw, err := os.ReadFile(gxPath)
		if err != nil {
			t.Fatal(err)
		}
		res, err := CompileFileWithOptions(base, raw, CompileOptions{BaseDir: tkitDir, PeerComponents: peers})
		if err != nil {
			t.Fatalf("compile %s: %v", base, err)
		}
		goName := strings.TrimSuffix(base, ".gx") + "_gx.go"
		out := filepath.Join(tmp, goName)
		if err := os.WriteFile(out, res.GoCode, 0o644); err != nil {
			t.Fatal(err)
		}
		overlay["Replace"][filepath.Join(tkitDir, goName)] = out
		info := &gxInfo{
			lines:   len(strings.Split(string(raw), "\n")),
			style:   gxStyleLines(string(raw)),
			allowed: map[int]bool{},
			goLines: len(strings.Split(string(res.GoCode), "\n")),
		}
		for _, l := range strings.Split(string(res.GoCode), "\n") {
			if strings.HasPrefix(l, "//line "+base+":") {
				n, _ := strconv.Atoi(strings.TrimPrefix(l, "//line "+base+":"))
				info.allowed[n] = true
			}
		}
		infos[base] = info
	}
	ovPath := filepath.Join(tmp, "overlay.json")
	ovJSON, _ := json.Marshal(overlay)
	if err := os.WriteFile(ovPath, ovJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "tkit.test")
	cmd := exec.Command(goBin, "test", "-c", "-o", bin, "-gcflags=all=-N -l", "-overlay="+ovPath, "./tkit")
	cmd.Dir = root
	// cmd/go cache keys hash overlay CONTENT but objects record the overlay
	// source path for relative `//line` names, so this build must never share the
	// developer's GOCACHE: otherwise a later identical `go test -c -gcflags=all=-N -l
	// ./tkit` (dlv / vscode-gx) would hit DWARF pointing at this deleted temp dir.
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOCACHE="+privateDWARFTestGoCache(t))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test -c ./tkit failed: %v\n%s", err, out)
	}

	d, err := openDWARF(bin)
	if err != nil {
		t.Skipf("no DWARF in test binary: %v", err)
	}
	hits := make(map[string]map[int]bool)
	total := 0
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			t.Fatalf("dwarf reader: %v", err)
		}
		if e == nil {
			break
		}
		if e.Tag != dwarf.TagCompileUnit {
			r.SkipChildren()
			continue
		}
		lr, err := d.LineReader(e)
		if err != nil || lr == nil {
			continue
		}
		var le dwarf.LineEntry
		for lr.Next(&le) == nil {
			if le.File == nil {
				continue
			}
			base := filepath.Base(le.File.Name)
			if info, ok := infos[base]; ok {
				total++
				if le.Line < 1 || le.Line > info.lines || info.style[le.Line] || !info.allowed[le.Line] {
					t.Errorf("PC %#x -> %s:%d is phantom (file has %d lines; <style>=%v; directive-designated=%v)",
						le.Address, le.File.Name, le.Line, info.lines, info.style[le.Line], info.allowed[le.Line])
				}
				if hits[base] == nil {
					hits[base] = map[int]bool{}
				}
				hits[base][le.Line] = true
			}
			if strings.HasSuffix(base, "_gx.go") {
				if info, ok := infos[strings.TrimSuffix(base, "_gx.go")+".gx"]; ok && le.Line > info.goLines {
					t.Errorf("PC %#x -> %s:%d beyond generated file length %d", le.Address, base, le.Line, info.goLines)
				}
			}
		}
		r.SkipChildren()
	}
	if total == 0 {
		t.Fatal("no DWARF line entries attributed to tkit .gx files")
	}
	if !hits["tabs.gx"][51] || !hits["tabs.gx"][24] {
		t.Fatalf("expected DWARF rows for tabs.gx:51 (@Click handler) and tabs.gx:24 (TTab Mount); got %v", hits["tabs.gx"])
	}
}

// privateDWARFTestGoCache returns a GOCACHE dedicated to TestDWARFLineTableTkit
// (persistent under the user cache dir so reruns stay fast; isolated from the
// default GOCACHE so its overlay objects can never be reused by real builds).
func privateDWARFTestGoCache(t *testing.T) string {
	if base, err := os.UserCacheDir(); err == nil {
		dir := filepath.Join(base, "gx-compiler-dwarf-test-gocache")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	return t.TempDir()
}

func openDWARF(path string) (*dwarf.Data, error) {
	if f, err := macho.Open(path); err == nil {
		defer f.Close()
		return f.DWARF()
	}
	if f, err := elf.Open(path); err == nil {
		defer f.Close()
		return f.DWARF()
	}
	f, err := pe.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.DWARF()
}
