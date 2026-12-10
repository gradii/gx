package compiler

import (
	"strings"
	"testing"
)

func TestBidirectionalSourceMapAndLineDirectives(t *testing.T) {
	const src = `package inspector

import "fmt"

component (u *Inspector) Inspector(
	in Title: string = "Default Inspector",
	model Filter: string = "all",
) state {
	<style>
		.active { bg: $accent.primary; }
	</style>

	<VBox ref={&u.rootRef} gap=6>
		<Label text={fmt.Sprintf("[%s]", u.Title.Get())} class:active={u.isFocused()} />
		<LineEdit model:Text={u.Filter} @TextChange={u.onFilter($event)} />
		<Button label="Reset" @Click={u.resetFilter()} hidden={u.isReadOnly()} />
		@if u.hasError() {
			<Label text={u.errText()} />
		}
		@for (entry of u.entries(); track entry.Key) {
			<Label text={entry.Value} />
		}
		@switch u.mode() {
			@case "compact" {
				<Label text="Compact" />
			}
		}
		@key u.epoch() {
			<Label text="Epoch" />
		}
	</VBox>
}
`
	res, err := CompileFile("inspector.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "inspector_gx.go", res.GoCode)

	sm := res.SourceMap
	if sm.GXFile != "inspector.gx" || sm.GoFile != "inspector_gx.go" {
		t.Fatalf("unexpected SourceMap filenames: %+v", sm)
	}
	if len(sm.Mappings) == 0 {
		t.Fatal("expected non-empty SourceMap mappings")
	}

	gxLines := strings.Split(src, "\n")
	goLines := strings.Split(string(res.GoCode), "\n")

	// 1. Verify every SpanMapping points to valid 1-based lines/cols/offsets and that
	// MapGoLineToGX & MapGXLineToGo agree bidirectionally without off-by-one drift.
	for _, m := range sm.Mappings {
		if m.GXStart.Line < 1 || m.GXStart.Line > len(gxLines) {
			t.Fatalf("invalid GXStart.Line in mapping: %+v", m)
		}
		if m.GoStart.Line < 1 || m.GoStart.Line > len(goLines) {
			t.Fatalf("invalid GoStart.Line in mapping: %+v", m)
		}
		gotGX, ok := sm.MapGoLineToGX(m.GoStart.Line)
		if !ok || gotGX != m.GXStart.Line {
			t.Fatalf("MapGoLineToGX(%d) = (%d, %v), want (%d, true)", m.GoStart.Line, gotGX, ok, m.GXStart.Line)
		}
		gotPos, ok := sm.MapGoPosToGX(m.GoStart.Line, m.GoStart.Col+2)
		if !ok || gotPos.Line != m.GXStart.Line || gotPos.Offset < 0 || gotPos.Offset > len(src) {
			t.Fatalf("MapGoPosToGX(%d, %d) = (%+v, %v)", m.GoStart.Line, m.GoStart.Col+2, gotPos, ok)
		}
	}

	// 2. Check specific .gx source lines map to the exact generated Go expression lines!
	expectedSnippetsByGXLine := map[string]string{
		`in Title: string = "Default Inspector"`:           `WithDefault("Default Inspector")`,
		`model Filter: string = "all"`:                     `UseModel(_ctx, u.Filter, "all")`,
		`<VBox ref={&u.rootRef}`:                           `BindControlRef(&u.rootRef`,
		`<Label text={fmt.Sprintf("[%s]", u.Title.Get())}`: `fmt.Sprintf("[%s]", u.Title.Get())`,
		`<LineEdit model:Text={u.Filter}`:                  `BindModel(m,`,
		`<Button label="Reset" @Click={u.resetFilter()}`:   `u.resetFilter()`,
		`@if u.hasError()`:                                 `return u.hasError()`,
		`@for (entry of u.entries(); track entry.Key)`:     `u.entries()`,
		`@case "compact"`:                                  `"compact"`,
		`@key u.epoch()`:                                   `u.epoch()`,
	}

	for gxNeedle, goNeedle := range expectedSnippetsByGXLine {
		gxLineNum := 0
		for i, l := range gxLines {
			if strings.Contains(l, gxNeedle) {
				gxLineNum = i + 1
				break
			}
		}
		if gxLineNum == 0 {
			t.Fatalf("test fixture missing needle %q", gxNeedle)
		}

		goLineNum, ok := sm.MapGXLineToGo(gxLineNum)
		if !ok {
			t.Fatalf("MapGXLineToGo(%d [%s]) returned false", gxLineNum, gxNeedle)
		}
		// Check that at least one mapped Go line for gxLineNum contains goNeedle
		matchedSnippet := false
		for _, m := range sm.Mappings {
			if m.GXStart.Line == gxLineNum && strings.Contains(goLines[m.GoStart.Line-1], goNeedle) {
				matchedSnippet = true
				break
			}
		}
		if !matchedSnippet {
			t.Fatalf("gx line %d (%s) first mapped to Go line %d (%q), none of its mappings contained %q\n--- full Go ---\n%s",
				gxLineNum, gxNeedle, goLineNum, goLines[goLineNum-1], goNeedle, string(res.GoCode))
		}

		goPos, ok := sm.MapGXPosToGo(gxLineNum, 4)
		if !ok || goPos.Line != goLineNum {
			t.Fatalf("MapGXPosToGo(%d, 4) = (%+v, %v), want line %d", gxLineNum, goPos, ok, goLineNum)
		}
	}

	// Unmapped header line (line 1 `// Code generated...`) must return (0, false).
	if ln, ok := sm.MapGoLineToGX(1); ok || ln != 0 {
		t.Fatalf("expected line 1 of *_gx.go to be unmapped, got (%d, %v)", ln, ok)
	}
}
