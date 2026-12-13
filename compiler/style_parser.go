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
			if body[i] == '"' || body[i] == '`' {
				if next := skipStringOrCommentInSlice(body, i); next > i {
					i = next
					continue
				}
			}
			i++
		}
		val := normalizeStylePropValue(body[vStart:i])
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

func normalizeStylePropValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	inSpace := false
	for i := 0; i < len(raw); {
		if raw[i] == '"' || raw[i] == '`' {
			if inSpace && b.Len() > 0 {
				b.WriteByte(' ')
				inSpace = false
			}
			next := skipStringOrCommentInSlice(raw, i)
			if next <= i {
				b.WriteByte(raw[i])
				i++
				continue
			}
			b.WriteString(raw[i:next])
			i = next
			continue
		}
		ch := raw[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			inSpace = true
			i++
			continue
		}
		if inSpace && b.Len() > 0 {
			b.WriteByte(' ')
			inSpace = false
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func compileNineSliceRule(fnName, val string) (string, error) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", fmt.Errorf("nine-slice expects `\"<key>\" [margins]`, got empty value")
	}
	var key string
	var rest string
	if val[0] == '"' || val[0] == '`' {
		end := skipStringOrCommentInSlice(val, 0)
		if end <= 1 || (val[0] == '"' && val[end-1] != '"') || (val[0] == '`' && val[end-1] != '`') {
			return "", fmt.Errorf("unterminated string key in nine-slice %q", val)
		}
		unq, err := strconv.Unquote(val[:end])
		if err != nil {
			return "", fmt.Errorf("invalid string key in nine-slice %q: %w", val, err)
		}
		key = unq
		rest = strings.TrimSpace(val[end:])
	} else {
		fields := strings.Fields(val)
		key = fields[0]
		rest = strings.Join(fields[1:], " ")
	}
	if key == "" {
		return "", fmt.Errorf("nine-slice texture key must not be empty")
	}
	if rest == "" {
		return fmt.Sprintf("%s(%s)", fnName, strconv.Quote(key)), nil
	}
	fields := strings.Fields(rest)
	switch len(fields) {
	case 1:
		px, err := strconv.Atoi(fields[0])
		if err != nil {
			return "", fmt.Errorf("invalid nine-slice margin %q", val)
		}
		if px < 0 {
			return "", fmt.Errorf("nine-slice margin must be >= 0, got %d", px)
		}
		return fmt.Sprintf("%s(%s, style.InsetsAll(%d))", fnName, strconv.Quote(key), px), nil
	case 2:
		py, err1 := strconv.Atoi(fields[0])
		px, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			return "", fmt.Errorf("invalid nine-slice 2-value margins %q", val)
		}
		if px < 0 || py < 0 {
			return "", fmt.Errorf("nine-slice margins must be >= 0, got %q", val)
		}
		return fmt.Sprintf("%s(%s, style.InsetsXY(%d, %d))", fnName, strconv.Quote(key), px, py), nil
	case 4:
		l, e1 := strconv.Atoi(fields[0])
		t, e2 := strconv.Atoi(fields[1])
		r, e3 := strconv.Atoi(fields[2])
		b, e4 := strconv.Atoi(fields[3])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			return "", fmt.Errorf("invalid nine-slice 4-edge margins %q", val)
		}
		if l < 0 || t < 0 || r < 0 || b < 0 {
			return "", fmt.Errorf("nine-slice margins must be >= 0, got %q", val)
		}
		return fmt.Sprintf("%s(%s, style.Insets{Left: %d, Top: %d, Right: %d, Bottom: %d})",
			fnName, strconv.Quote(key), l, t, r, b), nil
	default:
		return "", fmt.Errorf("nine-slice expects `\"<key>\"` followed by 0, 1, 2, or 4 integer margins, got %q", val)
	}
}

func parseAxisStretchToken(tok string) (string, error) {
	switch tok {
	case "stretch", "scale":
		return "style.StretchScale", nil
	case "tile":
		return "style.StretchTile", nil
	case "tile-fit":
		return "style.StretchTileFit", nil
	default:
		return "", fmt.Errorf("nine-slice-stretch expects stretch, tile, or tile-fit, got %q", tok)
	}
}

func compileNineSliceStretchRule(fnName, val string) (string, error) {
	fields := strings.Fields(val)
	switch len(fields) {
	case 1:
		m, err := parseAxisStretchToken(fields[0])
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s, %s)", fnName, m, m), nil
	case 2:
		mh, err1 := parseAxisStretchToken(fields[0])
		if err1 != nil {
			return "", err1
		}
		mv, err2 := parseAxisStretchToken(fields[1])
		if err2 != nil {
			return "", err2
		}
		return fmt.Sprintf("%s(%s, %s)", fnName, mh, mv), nil
	default:
		return "", fmt.Errorf("nine-slice-stretch expects 1 or 2 modes (stretch|tile|tile-fit), got %q", val)
	}
}

func compileNineSliceCenterRule(fnName, val string) (string, error) {
	switch strings.TrimSpace(val) {
	case "true", "1":
		return fmt.Sprintf("%s(true)", fnName), nil
	case "false", "0":
		return fmt.Sprintf("%s(false)", fnName), nil
	default:
		return "", fmt.Errorf("nine-slice-center expects true or false, got %q", val)
	}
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

// CompileColorExpr resolves a `#RGB`, `#RGBA`, `#RRGGBB`, `#RRGGBBAA`, or `$token`
// value in a `<style>` rule against cat's registered color tokens.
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
		switch len(hex) {
		case 3:
			v, err := strconv.ParseUint(hex, 16, 16)
			if err != nil {
				return false, "", err
			}
			r, g, b := ((v>>8)&0xF)*0x11, ((v>>4)&0xF)*0x11, (v&0xF)*0x11
			return false, fmt.Sprintf("style.Hex(0x%02X%02X%02X)", r, g, b), nil
		case 4:
			v, err := strconv.ParseUint(hex, 16, 16)
			if err != nil {
				return false, "", err
			}
			r, g, b, a := ((v>>12)&0xF)*0x11, ((v>>8)&0xF)*0x11, ((v>>4)&0xF)*0x11, (v&0xF)*0x11
			return false, fmt.Sprintf("style.HexA(0x%02X%02X%02X%02X)", r, g, b, a), nil
		case 6:
			v, err := strconv.ParseUint(hex, 16, 32)
			if err != nil {
				return false, "", err
			}
			return false, fmt.Sprintf("style.Hex(0x%06X)", v), nil
		case 8:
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

	c.RegisterStyleProp("nine-slice", func(val string, _ *Catalog) (string, error) {
		return compileNineSliceRule("style.NineSlice", val)
	})
	c.RegisterStyleProp("nine-slice-center", func(val string, _ *Catalog) (string, error) {
		return compileNineSliceCenterRule("style.NineSliceDrawCenter", val)
	})
	c.RegisterStyleProp("nine-slice-stretch", func(val string, _ *Catalog) (string, error) {
		return compileNineSliceStretchRule("style.NineSliceStretch", val)
	})
	nsTintFn := func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.NineSliceTintToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.NineSliceTint(%s)", cExpr), nil
	}
	c.RegisterStyleProp("nine-slice-tint", nsTintFn)
	c.RegisterStyleProp("tint", nsTintFn)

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
	c.RegisterPseudoProp("nine-slice", func(val string, _ *Catalog) (string, error) {
		return compileNineSliceRule("style.StateNineSlice", val)
	})
	c.RegisterPseudoProp("nine-slice-center", func(val string, _ *Catalog) (string, error) {
		return compileNineSliceCenterRule("style.StateNineSliceDrawCenter", val)
	})
	c.RegisterPseudoProp("nine-slice-stretch", func(val string, _ *Catalog) (string, error) {
		return compileNineSliceStretchRule("style.StateNineSliceStretch", val)
	})
	psNsTintFn := func(val string, cat *Catalog) (string, error) {
		isTok, cExpr, err := CompileColorExpr(val, cat)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateNineSliceTintToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateNineSliceTint(%s)", cExpr), nil
	}
	c.RegisterPseudoProp("nine-slice-tint", psNsTintFn)
	c.RegisterPseudoProp("tint", psNsTintFn)
}
