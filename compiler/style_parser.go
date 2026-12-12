package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// parseStyleBlock parses the CSS-like scoped <style> block body into StyleRuleDecls.
// Supported syntax:
//
//	.card {
//	    padding: 12;          // or `padding: 8 16;` (Y X) or `padding: 4 8 4 8;` (L T R B)
//	    radius: 6;
//	    bg: $surface.card;    // or `bg: #181B24;`
//	    border: 1 $border.subtle;
//	    color: $text.primary;
//	    font-size: 14;
//	    bold: true;
//	    gap: 8;
//	    expand: h | v | both;
//	    min-size: 120 32;
//	    &:hover { bg: $surface.hover; border-color: $border.focus; }
//	}
func parseStyleBlock(src string, baseLine int) ([]StyleRuleDecl, error) {
	s := stripCSSComments(src)
	var rules []StyleRuleDecl
	i := 0
	line := baseLine

	skipWS := func() {
		for i < len(s) {
			ch := s[i]
			if ch == '\n' {
				line++
				i++
			} else if ch == ' ' || ch == '\t' || ch == '\r' {
				i++
			} else {
				break
			}
		}
	}

	for {
		skipWS()
		if i >= len(s) {
			break
		}
		if s[i] != '.' {
			return nil, &lineError{Line: line, Msg: fmt.Sprintf("expected '.className' in <style>, found %q", s[i])}
		}
		ruleLine := line
		i++ // skip '.'
		start := i
		for i < len(s) && (isIdentChar(s[i]) || s[i] == '-') {
			i++
		}
		clsName := strings.TrimSpace(s[start:i])
		if clsName == "" {
			return nil, &lineError{Line: ruleLine, Msg: "empty class name in <style>"}
		}
		skipWS()
		if i >= len(s) || s[i] != '{' {
			return nil, &lineError{Line: line, Msg: fmt.Sprintf("expected '{' after .%s", clsName)}
		}
		body, consumedLines, nextIdx, err := readBalancedBraces(s, i)
		if err != nil {
			return nil, &lineError{Line: ruleLine, Msg: fmt.Sprintf(".%s: %v", clsName, err)}
		}
		props, pseudos, err := parseRuleBody(body, ruleLine)
		if err != nil {
			return nil, err
		}
		rules = append(rules, StyleRuleDecl{
			ClassName: clsName,
			Props:     props,
			Pseudos:   pseudos,
			Line:      ruleLine,
		})
		line += consumedLines
		i = nextIdx
	}
	return rules, nil
}

type lineError struct {
	Line int
	Msg  string
}

func (e *lineError) Error() string {
	return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
}

func formatFileLineErr(filename string, fallbackLine int, err error) error {
	if le, ok := err.(*lineError); ok {
		return fmt.Errorf("%s:%d: %s", filename, le.Line, le.Msg)
	}
	return fmt.Errorf("%s:%d: %w", filename, fallbackLine, err)
}

func parseRuleBody(body string, startLine int) ([]StylePropDecl, []StylePseudoDecl, error) {
	var props []StylePropDecl
	var pseudos []StylePseudoDecl
	i := 0
	line := startLine

	skipWS := func() {
		for i < len(body) {
			if body[i] == '\n' {
				line++
				i++
			} else if body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == ';' {
				i++
			} else {
				break
			}
		}
	}

	for {
		skipWS()
		if i >= len(body) {
			break
		}
		// Nested pseudo-state block: `&:hover { ... }` or `:hover { ... }`
		if body[i] == '&' || body[i] == ':' {
			psLine := line
			if body[i] == '&' {
				i++
			}
			if i >= len(body) || body[i] != ':' {
				return nil, nil, &lineError{Line: psLine, Msg: "expected ':state' after '&'"}
			}
			i++
			stStart := i
			for i < len(body) && (isIdentChar(body[i]) || body[i] == '-') {
				i++
			}
			stateName := strings.TrimSpace(body[stStart:i])
			skipWS()
			if i >= len(body) || body[i] != '{' {
				return nil, nil, &lineError{Line: line, Msg: fmt.Sprintf("expected '{' after :%s", stateName)}
			}
			subBody, subLines, nextIdx, err := readBalancedBraces(body, i)
			if err != nil {
				return nil, nil, &lineError{Line: psLine, Msg: fmt.Sprintf(":%s: %v", stateName, err)}
			}
			subProps, _, err := parseRuleBody(subBody, line)
			if err != nil {
				return nil, nil, err
			}
			pseudos = append(pseudos, StylePseudoDecl{State: stateName, Props: subProps})
			line += subLines
			i = nextIdx
			continue
		}

		pLine := line
		kStart := i
		for i < len(body) && body[i] != ':' && body[i] != ';' && body[i] != '\n' {
			i++
		}
		if i >= len(body) || body[i] != ':' {
			return nil, nil, &lineError{Line: pLine, Msg: "expected ':' in style property"}
		}
		key := strings.TrimSpace(body[kStart:i])
		i++ // skip ':'
		vStart := i
		for i < len(body) && body[i] != ';' && body[i] != '\n' {
			i++
		}
		val := strings.Join(strings.Fields(body[vStart:i]), " ")
		if i < len(body) && body[i] == '\n' {
			line++
			i++
		} else if i < len(body) && body[i] == ';' {
			i++
		}
		if key != "" && val != "" {
			props = append(props, StylePropDecl{Key: key, Value: val, Line: pLine})
		}
	}
	return props, pseudos, nil
}

func stripCSSComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				if s[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			if i+1 < len(s) {
				i += 2
			}
			continue
		}
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// compileStyleRuleGo converts a StyleRuleDecl into Go style.NewClass expressions
// using cat's open token, style-property, and pseudo-state registries.
func compileStyleRuleGo(varName, debugName string, rule StyleRuleDecl, cat *Catalog, recordImport func(string)) (string, error) {
	if cat == nil {
		cat = DefaultCatalog()
	}
	var args []string
	args = append(args, strconv.Quote(debugName))
	for _, p := range rule.Props {
		recordColorTokenImports(p.Value, cat, recordImport)
		fn, ok := cat.LookupStyleProp(p.Key)
		if !ok {
			return "", &lineError{Line: p.Line, Msg: fmt.Sprintf("unknown <style> property %q", p.Key)}
		}
		expr, err := fn(p.Value, cat)
		if err != nil {
			return "", &lineError{Line: p.Line, Msg: err.Error()}
		}
		args = append(args, expr)
	}
	for _, ps := range rule.Pseudos {
		wrapperFn, ok := cat.LookupPseudoState(ps.State)
		if !ok {
			ln := rule.Line
			if len(ps.Props) > 0 {
				ln = ps.Props[0].Line
			}
			return "", &lineError{Line: ln, Msg: fmt.Sprintf("unsupported pseudo-state :%s", ps.State)}
		}
		var stateArgs []string
		for _, sp := range ps.Props {
			recordColorTokenImports(sp.Value, cat, recordImport)
			pfn, ok := cat.LookupPseudoProp(sp.Key)
			if !ok {
				return "", &lineError{Line: sp.Line, Msg: fmt.Sprintf("unsupported pseudo-state property %q in :%s", sp.Key, ps.State)}
			}
			se, err := pfn(sp.Value, cat)
			if err != nil {
				return "", &lineError{Line: sp.Line, Msg: fmt.Sprintf("(:%s) %v", ps.State, err)}
			}
			stateArgs = append(stateArgs, se)
		}
		if len(stateArgs) > 0 {
			args = append(args, fmt.Sprintf("%s(%s)", wrapperFn, strings.Join(stateArgs, ", ")))
		}
	}
	return fmt.Sprintf("var %s = style.NewClass(%s)", varName, strings.Join(args, ",\n\t")), nil
}

func recordColorTokenImports(val string, cat *Catalog, recordImport func(string)) {
	if recordImport == nil {
		return
	}
	for _, field := range strings.Fields(val) {
		if strings.HasPrefix(field, "$") {
			if pkg := cat.LookupColorTokenImport(field); pkg != "" {
				recordImport(pkg)
			}
		}
	}
}

// CompileColorExpr resolves a `#RRGGBB`, `#RRGGBBAA`, or `$token` value in a `<style>`
// rule against cat's registered color tokens.
func CompileColorExpr(val string, cat *Catalog) (isToken bool, expr string, err error) {
	val = strings.TrimSpace(val)
	if strings.HasPrefix(val, "$") {
		tokExpr, ok := cat.LookupColorTokenExpr(val)
		if !ok {
			return false, "", fmt.Errorf("unknown design token color %q (register custom tokens via Catalog.RegisterColorToken)", val)
		}
		return true, tokExpr, nil
	}
	if strings.HasPrefix(val, "#") {
		hex := strings.TrimPrefix(val, "#")
		if len(hex) == 6 {
			v, err := strconv.ParseUint(hex, 16, 32)
			if err != nil {
				return false, "", err
			}
			return false, fmt.Sprintf("style.Hex(0x%06X)", v), nil
		}
		if len(hex) == 8 {
			v, err := strconv.ParseUint(hex, 16, 32)
			if err != nil {
				return false, "", err
			}
			return false, fmt.Sprintf("style.HexA(0x%08X)", v), nil
		}
	}
	return false, "", fmt.Errorf("invalid color literal or $token %q", val)
}

func registerDefaultStyleRules(c *Catalog) {
	// Standard pseudo-states
	c.RegisterPseudoState("hover", "style.OnHover")
	c.RegisterPseudoState("pressed", "style.OnPressed")
	c.RegisterPseudoState("active", "style.OnPressed")
	c.RegisterPseudoState("focus", "style.OnFocused")
	c.RegisterPseudoState("focused", "style.OnFocused")
	c.RegisterPseudoState("disabled", "style.OnDisabled")
	c.RegisterPseudoState("selected", "style.OnSelected")

	// Base <style> properties
	bgFn := func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.BgToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.Bg(%s)", cExpr), nil
	}
	c.RegisterStyleProp("bg", bgFn)
	c.RegisterStyleProp("background", bgFn)

	fgFn := func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.FontColorToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.FontColor(%s)", cExpr), nil
	}
	c.RegisterStyleProp("color", fgFn)
	c.RegisterStyleProp("font-color", fgFn)

	c.RegisterStyleProp("border", func(val string, cat *Catalog) (string, error) {
		fields := strings.Fields(val)
		if len(fields) != 2 {
			return "", fmt.Errorf("border expects `<widthPx> <color|$token>`, got %q", val)
		}
		w, err := strconv.Atoi(fields[0])
		if err != nil {
			return "", err
		}
		isTok, cExpr, err := CompileColorExpr(fields[1], cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.BorderToken(%d, %s)", w, cExpr), nil
		}
		return fmt.Sprintf("style.Border(%d, %s)", w, cExpr), nil
	})

	c.RegisterStyleProp("radius", func(val string, _ *Catalog) (string, error) {
		r, err := strconv.Atoi(val)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.Radius(%d)", r), nil
	})

	c.RegisterStyleProp("padding", func(val string, _ *Catalog) (string, error) {
		fields := strings.Fields(val)
		switch len(fields) {
		case 1:
			px, err := strconv.Atoi(fields[0])
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("style.PaddingAll(%d)", px), nil
		case 2:
			py, err1 := strconv.Atoi(fields[0])
			px, err2 := strconv.Atoi(fields[1])
			if err1 != nil || err2 != nil {
				return "", fmt.Errorf("invalid padding %q", val)
			}
			return fmt.Sprintf("style.PaddingXY(%d, %d)", px, py), nil
		case 4:
			l, e1 := strconv.Atoi(fields[0])
			t, e2 := strconv.Atoi(fields[1])
			r, e3 := strconv.Atoi(fields[2])
			b, e4 := strconv.Atoi(fields[3])
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
				return "", fmt.Errorf("invalid 4-edge padding %q", val)
			}
			return fmt.Sprintf("style.Padding(style.Insets{Left: %d, Top: %d, Right: %d, Bottom: %d})", l, t, r, b), nil
		default:
			return "", fmt.Errorf("padding expects 1, 2, or 4 integers, got %q", val)
		}
	})

	c.RegisterStyleProp("padding-x", func(val string, _ *Catalog) (string, error) {
		px, err := strconv.Atoi(val)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.PaddingX(%d)", px), nil
	})

	c.RegisterStyleProp("padding-y", func(val string, _ *Catalog) (string, error) {
		py, err := strconv.Atoi(val)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.PaddingY(%d)", py), nil
	})

	c.RegisterStyleProp("font-size", func(val string, _ *Catalog) (string, error) {
		sz, err := strconv.Atoi(val)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.FontSize(%d)", sz), nil
	})

	c.RegisterStyleProp("bold", func(val string, _ *Catalog) (string, error) {
		if val == "true" || val == "1" {
			return "style.Bold()", nil
		}
		return "", fmt.Errorf("bold expects true, got %q", val)
	})

	c.RegisterStyleProp("gap", func(val string, _ *Catalog) (string, error) {
		g, err := strconv.Atoi(val)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.Gap(%d)", g), nil
	})

	c.RegisterStyleProp("expand", func(val string, _ *Catalog) (string, error) {
		switch val {
		case "h", "horizontal":
			return "style.ExpandH()", nil
		case "v", "vertical":
			return "style.ExpandV()", nil
		case "both", "hv", "all":
			return "style.ExpandBoth()", nil
		default:
			return "", fmt.Errorf("expand expects h, v, or both, got %q", val)
		}
	})

	c.RegisterStyleProp("min-size", func(val string, _ *Catalog) (string, error) {
		fields := strings.Fields(val)
		if len(fields) != 2 {
			return "", fmt.Errorf("min-size expects `<w> <h>`, got %q", val)
		}
		w, e1 := strconv.ParseFloat(fields[0], 32)
		h, e2 := strconv.ParseFloat(fields[1], 32)
		if e1 != nil || e2 != nil {
			return "", fmt.Errorf("invalid min-size %q", val)
		}
		return fmt.Sprintf("style.MinSize(%v, %v)", w, h), nil
	})

	// Pseudo-state properties
	psBgFn := func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateBgToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateBg(%s)", cExpr), nil
	}
	c.RegisterPseudoProp("bg", psBgFn)
	c.RegisterPseudoProp("background", psBgFn)

	c.RegisterPseudoProp("border-color", func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateBorderToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateBorderColor(%s)", cExpr), nil
	})

	psFgFn := func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateFontToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateFontColor(%s)", cExpr), nil
	}
	c.RegisterPseudoProp("color", psFgFn)
	c.RegisterPseudoProp("font-color", psFgFn)
}
