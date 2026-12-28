package compiler

import (
	"strings"
	"testing"
)

func TestStyleTokenizerAndParserQuotedSlashesAndBraces(t *testing.T) {
	const src = `package ui

component (u *SkinPanel) SkinPanel() {
	<style>
		// Full-line comment with </style> inside it
		.panel {
			nine-slice: "res://assets/ui/panel_{dark}.png" 6 8 6 10;
			/* inline comment */ padding: 8 /* mid */ 16;
			bg: $surface.card;
			color: #181B24;
			&:hover {
				nine-slice: "res://assets/ui/panel_hover.png";
				border-color: $border.focus;
			}
		}
	</style>
	<Panel class="panel" />
}
`
	res, err := CompileFile("skin.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed on quoted // and {} in <style>: %v", err)
	}
	code := string(res.GoCode)
	if !strings.Contains(code, `"res://assets/ui/panel_{dark}.png"`) {
		t.Fatalf("expected full res:// path with braces preserved, got:\n%s", code)
	}
	if !strings.Contains(code, `style.PaddingXY(16, 8)`) {
		t.Fatalf("expected mid-comment padding 8 16 compiled to PaddingXY(16, 8), got:\n%s", code)
	}

	ast, err := Parse("skin.gx", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	rule := ast.Components[0].Styles[0]
	if rule.SelectorSpan.Text(src) != ".panel" || rule.NameSpan.Text(src) != "panel" {
		t.Fatalf("bad selector/name span: sel=%q name=%q", rule.SelectorSpan.Text(src), rule.NameSpan.Text(src))
	}
	if len(rule.Props) != 4 {
		t.Fatalf("expected 4 base props, got %d", len(rule.Props))
	}
	nsProp := rule.Props[0]
	if nsProp.KeySpan.Text(src) != "nine-slice" {
		t.Fatalf("bad KeySpan %q", nsProp.KeySpan.Text(src))
	}
	if len(nsProp.ValueTokens) != 5 || nsProp.ValueTokens[0].Kind != StyleTokString {
		t.Fatalf("expected 5 ValueTokens starting with StyleTokString, got %+v", nsProp.ValueTokens)
	}
	bgProp := rule.Props[2]
	if len(bgProp.ValueTokens) != 1 || bgProp.ValueTokens[0].Kind != StyleTokDesignToken || bgProp.ValueSpan.Text(src) != "$surface.card" {
		t.Fatalf("expected $surface.card ValueToken, got %+v (%q)", bgProp.ValueTokens, bgProp.ValueSpan.Text(src))
	}
	if len(rule.Pseudos) != 1 || rule.Pseudos[0].StateSpan.Text(src) != "hover" {
		t.Fatalf("bad pseudo StateSpan: %+v", rule.Pseudos)
	}
}

func TestStyleParserRuleAndDeclarationRecovery(t *testing.T) {
	const raw = `
		.first { padding: 4; radius: ; bg: $surface.card; }
		.unclosed {
			gap: 8;
		.after { color: #FFF; }
		.dangling { radius:
	`
	rawBytes := []byte(raw)
	rules, diags := ParseStyleRecover("demo.gx", rawBytes, Span{Start: 0, End: len(rawBytes)}, nil)
	if len(diags) < 3 {
		t.Fatalf("expected >= 3 diagnostics (empty radius, unclosed .unclosed, incomplete .dangling), got %+v", diags)
	}
	// .first (with padding & bg), .unclosed (recovered gap: 8 before .after), and .after must all survive;
	// .dangling has 0 valid props and unclosed '{' so it is omitted.
	if len(rules) != 3 {
		t.Fatalf("expected 3 recovered rules (.first, .unclosed, .after), got %d: %+v", len(rules), rules)
	}
	if rules[0].ClassName != "first" || len(rules[0].Props) != 2 {
		t.Fatalf("unexpected .first recovery: %+v", rules[0])
	}
	if rules[1].ClassName != "unclosed" || len(rules[1].Props) != 1 || rules[1].Props[0].Key != "gap" {
		t.Fatalf("unexpected .unclosed recovery: %+v", rules[1])
	}
	if rules[2].ClassName != "after" || len(rules[2].Props) != 1 || rules[2].Props[0].Value != "#FFF" {
		t.Fatalf("unexpected .after recovery: %+v", rules[2])
	}
}

func TestStyleTokenizerAndParserPrefixTruncationInvariants(t *testing.T) {
	const full = `
		// leading comment
		.card-box {
			nine-slice: "res://ui/card_{0}.png" 6 8 6 10;
			padding: 8 /* mid */ 16;
			bg: $surface.card;
			tint: #FF8800AA;
			min-size: 120.5 32;
			&:hover {
				bg: $surface.hover;
				border-color: #1234;
			}
		}
		.empty {}
	`
	raw := []byte(full)
	const baseOff = 24
	padded := append(make([]byte, baseOff), raw...)

	for end := baseOff; end <= len(padded); end++ {
		sp := Span{Start: baseOff, End: end}
		toks := TokenizeStyle(padded, sp)
		if len(toks) == 0 || toks[len(toks)-1].Kind != StyleTokEOF {
			t.Fatalf("end=%d: missing trailing StyleTokEOF", end)
		}
		prev := baseOff
		for idx, tk := range toks {
			if tk.Span.Start < prev || tk.Span.End < tk.Span.Start || tk.Span.End > end {
				t.Fatalf("end=%d tok[%d]=%+v violates monotonic span bounds [%d, %d]", end, idx, tk, prev, end)
			}
			prev = tk.Span.End
		}

		rules, diags := ParseStyleRecover("trunc.gx", padded, sp, nil)
		for _, d := range diags {
			if d.Pos.Line < 1 || d.Pos.Offset < 0 || d.EndPos.Offset < d.Pos.Offset || d.EndPos.Offset > len(padded) {
				t.Fatalf("end=%d bad style diagnostic %+v", end, d)
			}
		}
		for _, r := range rules {
			for _, p := range r.Props {
				if len(p.ValueTokens) == 0 || p.KeySpan.IsEmpty() || p.ValueSpan.IsEmpty() {
					t.Fatalf("end=%d invalid recovered StylePropDecl %+v", end, p)
				}
			}
		}
	}
}

func TestStyleParserRejectsNestedPseudosMalformedSelectorsAndUnterminatedStrings(t *testing.T) {
	badCases := []struct {
		name string
		css  string
		want string
	}{
		{"empty_dot", `. { padding: 4; }`, "empty class name"},
		{"missing_dot", `card { padding: 4; }`, "expected '.className'"},
		{"missing_open_brace", `.card padding: 4; }`, "expected '{' after .card"},
		{"bad_amp", `.card { &hover { bg: #fff; } }`, "expected ':state' after '&'"},
		{"missing_pseudo_brace", `.card { &:hover bg: #fff; }`, "expected '{' after :hover"},
		{"nested_pseudo", `.card { &:hover { &:focus { bg: #fff; } } }`, "nested pseudo-state :focus is not allowed"},
		{"missing_colon", `.card { padding 4; }`, "expected ':' in style property"},
		{"missing_value", `.card { padding: ; }`, `missing value for style property "padding"`},
		{"unterminated_string", ".card { nine-slice: \"res://panel.png\n}", `unterminated string literal in style property "nine-slice"`},
		{"unterminated_comment", ".card { padding: 4; /* unclosed }", "unterminated block comment in <style>"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.css)
			_, err := ParseStyle("bad.gx", raw, Span{Start: 0, End: len(raw)}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}
