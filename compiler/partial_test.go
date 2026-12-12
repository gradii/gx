package compiler

import (
	"strings"
	"testing"
)

const partialBase = `package demo

import "github.com/gradii/gx/tkit"

// Card shows a card.
component (u *Card) Card(
	in Title: string = "x",
	slot Children,
) state {
	<style>
		.card { padding: 4; bg: $surface.card; }
	</style>

	<VBox class="card">
		<Label text={u.Title.Get()} />
		%s
	</VBox>
}

component (g *Gallery) Gallery() state {
	<VBox gap=4>
		<Label text={g.title()} />
	</VBox>
}
`

func partialSrc(insert string) string { return strings.Replace(partialBase, "%s", insert, 1) }

func TestParseRecoverValidFileHasNoDiagnostics(t *testing.T) {
	src := partialSrc(`<Button label="ok" />`)
	ast, diags := ParseRecover("demo.gx", src)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %+v", diags)
	}
	strict, err := Parse("demo.gx", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(ast.Components) != len(strict.Components) || ast.Package != "demo" || len(ast.Imports) != 1 {
		t.Fatalf("ParseRecover mismatch: %+v", ast)
	}
}

func TestParseRecoverMidKeystroke(t *testing.T) {
	cases := map[string]string{
		"tag prefix":         `<tkit.`,
		"bare lt":            `<`,
		"event attr start":   `<Button @`,
		"open expr":          `<Label text={ u. />`,
		"open expr eol":      `<Label text={ u.`,
		"unclosed vbox":      `<VBox>`,
		"unclosed attr str":  `<Label text="abc />`,
		"half directive":     `@if u.ok(`,
		"half for":           `@for (it of u.items(); tr`,
		"dangling close":     `</HB`,
		"named slot partial": `<tkit.TTabs><:Ba`,
	}
	for name, ins := range cases {
		t.Run(name, func(t *testing.T) {
			src := partialSrc(ins)
			if _, err := Parse("demo.gx", src); err == nil {
				t.Fatalf("fixture unexpectedly valid")
			}
			ast, diags := ParseRecover("demo.gx", src)
			if ast == nil || len(diags) == 0 {
				t.Fatalf("ast=%v diags=%v", ast, diags)
			}
			if ast.Package != "demo" || len(ast.Imports) != 1 {
				t.Fatalf("header lost: %+v", ast)
			}
			if len(ast.Components) != 2 || ast.Components[0].Name != "Card" || ast.Components[1].Name != "Gallery" {
				t.Fatalf("components lost: %+v", ast.Components)
			}
			card := ast.Components[0]
			if card.Receiver != "u" || len(card.Params) != 2 || len(card.Comments) != 1 || !card.HasState {
				t.Fatalf("Card signature not recovered: %+v", card)
			}
			if len(card.Styles) != 1 || card.Styles[0].ClassName != "card" {
				t.Fatalf("Card styles not recovered: %+v", card.Styles)
			}
			if len(ast.Components[1].Body) != 1 {
				t.Fatalf("intact Gallery body lost: %+v", ast.Components[1])
			}
			for _, d := range diags {
				if d.Pos.Line < 1 || d.Message == "" || d.EndPos.Offset < d.Pos.Offset || d.EndPos.Offset > len(src) {
					t.Fatalf("bad diagnostic %+v", d)
				}
			}
		})
	}
}

func TestParseRecoverIncompleteStyleAndHeader(t *testing.T) {
	src := strings.Replace(partialSrc(`<Button />`), ".card { padding: 4; bg: $surface.card; }", ".card { padding: 4; bg: $surface.card; }\n\t\t.tab { radius:", 1)
	ast, diags := ParseRecover("demo.gx", src)
	if len(diags) == 0 || len(ast.Components) != 2 {
		t.Fatalf("diags=%v comps=%d", diags, len(ast.Components))
	}
	if len(ast.Components[0].Styles) != 1 || ast.Components[0].Styles[0].ClassName != "card" {
		t.Fatalf("intact style rule lost: %+v", ast.Components[0].Styles)
	}

	src2 := strings.Replace(partialSrc(`<Button />`), `import "github.com/gradii/gx/tkit"`, "import (\n\t\"github.com/gradii/gx/tk", 1)
	ast2, diags2 := ParseRecover("demo.gx", src2)
	if len(diags2) == 0 || ast2.Package != "demo" || len(ast2.Components) != 2 || len(ast2.Components[1].Body) != 1 {
		t.Fatalf("header recovery failed: diags=%v ast=%+v", diags2, ast2)
	}

	src3 := strings.Replace(partialSrc(`<Button />`), "\tslot Children,\n", "\tslot Children,\n\tin Bro\n", 1)
	ast3, _ := ParseRecover("demo.gx", src3)
	if len(ast3.Components) != 2 || ast3.Components[0].Name != "Card" {
		t.Fatalf("broken params: %+v", ast3.Components)
	}

	// Positions in recovered ASTs are original-source positions.
	src4 := partialSrc(`<Button @`)
	ast4, _ := ParseRecover("demo.gx", src4)
	lbl := ast4.Components[1].Body[0].(*ElementNode).Children[0].(*ElementNode)
	if !strings.HasPrefix(src4[lbl.Pos.Offset:], "<Label text={g.title()}") {
		t.Fatalf("recovered position drifted: %q", src4[lbl.Pos.Offset:])
	}
}

// classify splits src at the first `|` cursor marker.
func classify(t *testing.T, withCursor string) CursorContext {
	t.Helper()
	off := strings.Index(withCursor, "|")
	if off < 0 {
		t.Fatalf("missing cursor marker")
	}
	src := withCursor[:off] + withCursor[off+1:]
	ast, _ := ParseRecover("demo.gx", src)
	return ClassifyCursor([]byte(src), ast, off)
}

func localNames(ctx CursorContext) []string {
	var out []string
	for _, l := range ctx.LocalVars {
		out = append(out, l.Name)
	}
	return out
}

func hasLocal(ctx CursorContext, name string) bool {
	for _, l := range ctx.LocalVars {
		if l.Name == name {
			return true
		}
	}
	return false
}

func TestClassifyCursorZones(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		zone      CursorZone
		prefix    string
		enclosing string
		parent    string
		attr      string
		comp      string
	}{
		{"header", "package de|mo\n" + partialSrc(""), ZoneTopLevel, "de", "", "", "", ""},
		{"params", strings.Replace(partialSrc(""), "in Title: string", "in Ti|tle: string", 1), ZoneComponentParams, "Ti", "", "", "", "Card"},
		{"tag pkg", partialSrc("<tkit.|"), ZoneTagOpen, "tkit.", "VBox", "VBox", "", "Card"},
		{"tag empty", partialSrc("<|"), ZoneTagOpen, "", "VBox", "VBox", "", "Card"},
		{"tag partial", partialSrc("<Bu|tton />"), ZoneTagOpen, "Bu", "VBox", "VBox", "", "Card"},
		{"closing", partialSrc("<HBox></HB|"), ZoneClosingTag, "HB", "HBox", "HBox", "", "Card"},
		{"named slot", partialSrc("<tkit.TTabs><:Ba|"), ZoneNamedSlotTag, "Ba", "tkit.TTabs", "tkit.TTabs", "", "Card"},
		{"named slot inner tag", partialSrc("<tkit.TTabs><:Bar><Lab|"), ZoneTagOpen, "Lab", ":Bar", "tkit.TTabs", "", "Card"},
		{"attr event", partialSrc("<Button @|"), ZoneAttrName, "@", "Button", "VBox", "", "Card"},
		{"attr partial", partialSrc("<Button lab|el=\"x\" />"), ZoneAttrName, "lab", "Button", "VBox", "", "Card"},
		{"attr ws", partialSrc("<Button label=\"x\" | />"), ZoneAttrName, "", "Button", "VBox", "", "Card"},
		{"attr value", partialSrc("<Button class=\"ca|\" />"), ZoneAttrValue, "ca", "Button", "VBox", "class", "Card"},
		{"attr value empty", partialSrc("<Button class=|"), ZoneAttrValue, "", "Button", "VBox", "class", "Card"},
		{"go expr", partialSrc("<Label text={ u.|"), ZoneGoExpr, "u.", "Label", "VBox", "text", "Card"},
		{"go expr closed", partialSrc("<Label text={u.Ti|tle.Get()} />"), ZoneGoExpr, "u.Ti", "Label", "VBox", "text", "Card"},
		{"class cond", partialSrc("<Label class:act|"), ZoneAttrName, "class:act", "Label", "VBox", "", "Card"},
		{"directive kw", partialSrc("@fo|"), ZoneDirectiveHeader, "@fo", "VBox", "VBox", "", "Card"},
		{"if header", partialSrc("@if u.|"), ZoneGoExpr, "u.", "VBox", "VBox", "@if", "Card"},
		{"else if header", partialSrc("@if a { } @else if b.|"), ZoneGoExpr, "b.", "VBox", "VBox", "@else if", "Card"},
		{"switch header", partialSrc("@switch u.m|"), ZoneGoExpr, "u.m", "VBox", "VBox", "@switch", "Card"},
		{"let expr", partialSrc("@let t = u.|"), ZoneGoExpr, "u.", "VBox", "VBox", "@let", "Card"},
		{"let name", partialSrc("@let ti|"), ZoneDirectiveHeader, "ti", "VBox", "VBox", "@let", "Card"},
		{"style selector", strings.Replace(partialSrc(""), "</style>", ".ta|\n\t</style>", 1), ZoneStyleSelector, "ta", "style", "", "", "Card"},
		{"style key", strings.Replace(partialSrc(""), "padding: 4;", "padding: 4; ra|", 1), ZoneStylePropKey, "ra", "style", "", "", "Card"},
		{"style value", strings.Replace(partialSrc(""), "bg: $surface.card;", "bg: $acc|", 1), ZoneStylePropValue, "$acc", "style", "", "bg", "Card"},
		{"style pseudo", strings.Replace(partialSrc(""), "padding: 4;", "padding: 4; &:ho|", 1), ZoneStyleSelector, "ho", "style", "", "&", "Card"},
		{"body", partialSrc("|"), ZoneTopLevel, "", "VBox", "VBox", "", "Card"},
		{"second comp", strings.Replace(partialSrc(""), "<Label text={g.title()} />", "<Label text={g.ti|tle()} />", 1), ZoneGoExpr, "g.ti", "Label", "VBox", "text", "Gallery"},
		{"between comps", strings.Replace(partialSrc(""), "}\n\ncomponent (g", "}\n|\ncomponent (g", 1), ZoneTopLevel, "", "", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := classify(t, c.src)
			compName := ""
			if ctx.Component != nil {
				compName = ctx.Component.Name
			}
			if ctx.Zone != c.zone || ctx.Prefix != c.prefix || ctx.EnclosingTag != c.enclosing ||
				ctx.ParentCompTag != c.parent || ctx.AttrName != c.attr || compName != c.comp {
				t.Fatalf("got zone=%d prefix=%q enclosing=%q parent=%q attr=%q comp=%q\nwant zone=%d prefix=%q enclosing=%q parent=%q attr=%q comp=%q",
					ctx.Zone, ctx.Prefix, ctx.EnclosingTag, ctx.ParentCompTag, ctx.AttrName, compName,
					c.zone, c.prefix, c.enclosing, c.parent, c.attr, c.comp)
			}
		})
	}
}

func TestClassifyCursorLocalVars(t *testing.T) {
	ctx := classify(t, partialSrc(`@for (row of u.rows(); track row.ID) {
			@let label = row.Name
			<Button @Click={u.pick(row, |)} />
		}`))
	if ctx.Zone != ZoneGoExpr || ctx.AttrName != "@Click" {
		t.Fatalf("zone=%d attr=%q", ctx.Zone, ctx.AttrName)
	}
	for _, n := range []string{"$event", "row", "$index", "$count", "$first", "$last", "$even", "$odd", "label"} {
		if !hasLocal(ctx, n) {
			t.Fatalf("missing local %q in %v", n, localNames(ctx))
		}
	}
	if ctx.LocalVars[0].Name != "$event" || ctx.LocalVars[0].Detail != "payload of @Click" {
		t.Fatalf("$event must come first: %+v", ctx.LocalVars)
	}
	for _, l := range ctx.LocalVars {
		if l.Name == "row" && (l.Detail != "item of u.rows()" || l.Line < 1) {
			t.Fatalf("bad row binding %+v", l)
		}
		if l.Name == "label" && l.Detail != "= row.Name" {
			t.Fatalf("bad @let binding %+v", l)
		}
	}

	// Scoped slot `let:` binding and loop scope ending.
	ctx = classify(t, partialSrc(`<tkit.TVirtualList><:Row let:r>
				<Label text={r.|} />
			</:Row></tkit.TVirtualList>`))
	if ctx.Zone != ZoneGoExpr || !hasLocal(ctx, "r") || hasLocal(ctx, "$event") {
		t.Fatalf("let: binding: zone=%d locals=%v", ctx.Zone, localNames(ctx))
	}
	ctx = classify(t, partialSrc(`@for (row of u.rows(); track row.ID) {
			<Label />
		}
		<Label text={|} />`))
	if hasLocal(ctx, "row") || hasLocal(ctx, "$index") {
		t.Fatalf("loop vars leaked after @for: %v", localNames(ctx))
	}
	// Track clause sees the row variable; items expression does not.
	ctx = classify(t, partialSrc(`@for (row of u.rows(); track row.|`))
	if ctx.Zone != ZoneGoExpr || ctx.AttrName != "@for" || !hasLocal(ctx, "row") {
		t.Fatalf("track clause: zone=%d attr=%q locals=%v", ctx.Zone, ctx.AttrName, localNames(ctx))
	}
	ctx = classify(t, partialSrc(`@for (row of u.|`))
	if hasLocal(ctx, "row") {
		t.Fatalf("items expr must not see row: %v", localNames(ctx))
	}
	// Nested loops: inner $index shadows outer, both item vars visible.
	ctx = classify(t, partialSrc(`@for (a of u.as(); track a) {
			@for (b of a.bs(); track b) {
				<Label text={|} />
			}
		}`))
	if !hasLocal(ctx, "a") || !hasLocal(ctx, "b") {
		t.Fatalf("nested loop vars: %v", localNames(ctx))
	}
	n := 0
	for _, l := range ctx.LocalVars {
		if l.Name == "$index" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("$index must be de-duplicated, got %d in %v", n, localNames(ctx))
	}
}

func TestClassifyCursorNeverPanics(t *testing.T) {
	srcs := []string{
		partialSrc(`<Button @Click={u.x( "}" )} label="a\"b" />`),
		partialSrc("<Label text={`multi\nline`} />"),
		"package x\ncomponent",
		"component (",
		"",
		partialSrc(`<!-- c --> /* d */ // e`),
	}
	for _, src := range srcs {
		ast, _ := ParseRecover("x.gx", src)
		for off := 0; off <= len(src); off++ {
			_ = ClassifyCursor([]byte(src), ast, off)
			_ = ClassifyCursor([]byte(src), nil, off)
		}
	}
}
