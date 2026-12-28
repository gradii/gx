package compiler

import (
	"bytes"
	"strings"
	"testing"
)

const showGX = `package showprobe
component (u *Retained) Retained(in Selected: int = 0, in Title: string = "title") {
    @let caption = u.Title.Get()
    @show u.Selected.Get() == 1 {
        <Label text={caption} testID="one" />
    } @else if u.Selected.Get() == 2 {
        <Label text="two" />
    } @else {
        <Label text="fallback" />
    }
    @for (item of []int{1,2}; track item) {
        @show $first {
            @let name = caption
            <Label text={name} />
        }
    }
}`

func TestShowParseFormatCodegenAndSourceMapping(t *testing.T) {
	ast, err := Parse("show.gx", showGX)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := ast.Components[0].Body[1].(*IfNode)
	if !ok || !n.Retain || len(n.Branches) != 2 || len(n.ElseBody) != 1 {
		t.Fatal("show branches lost during parsing")
	}
	formatted, err := Format("show.gx", []byte(showGX))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Format("show.gx", formatted)
	if err != nil || !bytes.Equal(formatted, again) || !bytes.Contains(formatted, []byte("@show")) {
		t.Fatal("show format is not idempotent")
	}
	result, err := CompileFile("show.gx", formatted)
	if err != nil {
		t.Fatal(err)
	}
	mustParseValidGo(t, "show_gx.go", result.GoCode)
	if strings.Count(string(result.GoCode), "m.MountShow(") != 2 || strings.Contains(string(result.GoCode), "m.MountConditional(") {
		t.Fatal("show lowered to conditional destruction")
	}
	if !strings.Contains(string(result.GoCode), ".First()") {
		t.Fatal("show lost outer repeater captures")
	}
	pos := strings.Index(string(formatted), "u.Selected.Get() == 1")
	ctx := ClassifyCursor(formatted, ast, pos+len("u.Selected"))
	if ctx.Zone != ZoneGoExpr || ctx.AttrName != "@show" {
		t.Fatalf("show cursor context: %+v", ctx)
	}
	if len(result.SourceMap.Mappings) == 0 {
		t.Fatal("show has no expression source mappings")
	}
	mappedCondition := false
	for _, mapping := range result.SourceMap.Mappings {
		if mapping.GXStart.Offset <= pos && mapping.GXEnd.Offset >= pos+len("u.Selected.Get() == 1") {
			mappedCondition = true
		}
	}
	if !mappedCondition {
		t.Fatal("show condition is missing from its source map")
	}
}

func TestShowRequiresConditionAndPreservesIfLifecycle(t *testing.T) {
	if _, err := Parse("empty.gx", "package p\ncomponent P() { @show { <Label/> } }"); err == nil {
		t.Fatal("show accepted an empty condition")
	}
	result, err := CompileFile("if.gx", []byte("package p\ncomponent P() { @if true { <Label/> } }"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(result.GoCode), "m.MountConditional(") || strings.Contains(string(result.GoCode), "m.MountShow(") {
		t.Fatal("if lifecycle changed")
	}
}
