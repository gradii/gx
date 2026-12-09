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
			return nil, fmt.Errorf("line %d: expected '.className' in <style>, found %q", line, s[i])
		}
		ruleLine := line
		i++ // skip '.'
		start := i
		for i < len(s) && (isIdentChar(s[i]) || s[i] == '-') {
			i++
		}
		clsName := strings.TrimSpace(s[start:i])
		if clsName == "" {
			return nil, fmt.Errorf("line %d: empty class name in <style>", ruleLine)
		}
		skipWS()
		if i >= len(s) || s[i] != '{' {
			return nil, fmt.Errorf("line %d: expected '{' after .%s", line, clsName)
		}
		body, consumedLines, nextIdx, err := readBalancedBraces(s, i)
		if err != nil {
			return nil, fmt.Errorf("line %d: .%s: %w", ruleLine, clsName, err)
		}
		props, pseudos, err := parseRuleBody(body, ruleLine)
		if err != nil {
			return nil, fmt.Errorf("line %d (.%s): %w", ruleLine, clsName, err)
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
			if body[i] == '&' {
				i++
			}
			if i >= len(body) || body[i] != ':' {
				return nil, nil, fmt.Errorf("line %d: expected ':state' after '&'", line)
			}
			i++
			stStart := i
			for i < len(body) && (isIdentChar(body[i]) || body[i] == '-') {
				i++
			}
			stateName := strings.TrimSpace(body[stStart:i])
			skipWS()
			if i >= len(body) || body[i] != '{' {
				return nil, nil, fmt.Errorf("line %d: expected '{' after :%s", line, stateName)
			}
			subBody, subLines, nextIdx, err := readBalancedBraces(body, i)
			if err != nil {
				return nil, nil, err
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
			return nil, nil, fmt.Errorf("line %d: expected ':' in style property", pLine)
		}
		key := strings.TrimSpace(body[kStart:i])
		i++ // skip ':'
		vStart := i
		for i < len(body) && body[i] != ';' && body[i] != '\n' {
			i++
		}
		val := strings.TrimSpace(body[vStart:i])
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

// compileStyleRuleExpr converts a StyleRuleDecl into Go style.Rule expressions.
func compileStyleRuleGo(varName, debugName string, rule StyleRuleDecl) (string, error) {
	var args []string
	args = append(args, strconv.Quote(debugName))
	for _, p := range rule.Props {
		expr, err := compileBaseStyleProp(p)
		if err != nil {
			return "", fmt.Errorf("line %d: %w", p.Line, err)
		}
		args = append(args, expr)
	}
	for _, ps := range rule.Pseudos {
		fnName, err := pseudoWrapperName(ps.State)
		if err != nil {
			return "", err
		}
		var stateArgs []string
		for _, sp := range ps.Props {
			se, err := compilePseudoStyleProp(sp)
			if err != nil {
				return "", fmt.Errorf("line %d (:%s): %w", sp.Line, ps.State, err)
			}
			stateArgs = append(stateArgs, se)
		}
		if len(stateArgs) > 0 {
			args = append(args, fmt.Sprintf("style.%s(%s)", fnName, strings.Join(stateArgs, ", ")))
		}
	}
	return fmt.Sprintf("var %s = style.NewClass(%s)", varName, strings.Join(args, ",\n\t")), nil
}

func pseudoWrapperName(state string) (string, error) {
	switch state {
	case "hover":
		return "OnHover", nil
	case "pressed", "active":
		return "OnPressed", nil
	case "focus", "focused":
		return "OnFocused", nil
	case "disabled":
		return "OnDisabled", nil
	case "selected":
		return "OnSelected", nil
	default:
		return "", fmt.Errorf("unsupported pseudo-state :%s", state)
	}
}

func compileColorExpr(val string) (isToken bool, expr string, err error) {
	val = strings.TrimSpace(val)
	if strings.HasPrefix(val, "$") {
		tokName, ok := tokenColorConstName(val)
		if !ok {
			return false, "", fmt.Errorf("unknown design token color %q", val)
		}
		return true, "style." + tokName, nil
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

func tokenColorConstName(name string) (string, bool) {
	switch name {
	case "$surface.canvas":
		return "TokenSurfaceCanvas", true
	case "$surface.card":
		return "TokenSurfaceCard", true
	case "$surface.elevated":
		return "TokenSurfaceElevated", true
	case "$surface.input":
		return "TokenSurfaceInput", true
	case "$surface.hover":
		return "TokenSurfaceHover", true
	case "$surface.active":
		return "TokenSurfaceActive", true
	case "$text.primary":
		return "TokenTextPrimary", true
	case "$text.secondary":
		return "TokenTextSecondary", true
	case "$text.muted":
		return "TokenTextMuted", true
	case "$text.inverse":
		return "TokenTextInverse", true
	case "$border.subtle":
		return "TokenBorderSubtle", true
	case "$border.default":
		return "TokenBorderDefault", true
	case "$border.focus":
		return "TokenBorderFocus", true
	case "$accent.primary":
		return "TokenAccentPrimary", true
	case "$accent.hover":
		return "TokenAccentHover", true
	case "$success":
		return "TokenSuccess", true
	case "$warning":
		return "TokenWarning", true
	case "$danger":
		return "TokenDanger", true
	default:
		return "", false
	}
}

func compileBaseStyleProp(p StylePropDecl) (string, error) {
	switch p.Key {
	case "bg", "background":
		isTok, cExpr, err := compileColorExpr(p.Value)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.BgToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.Bg(%s)", cExpr), nil

	case "color", "font-color":
		isTok, cExpr, err := compileColorExpr(p.Value)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.FontColorToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.FontColor(%s)", cExpr), nil

	case "border":
		fields := strings.Fields(p.Value)
		if len(fields) != 2 {
			return "", fmt.Errorf("border expects `<widthPx> <color|$token>`, got %q", p.Value)
		}
		w, err := strconv.Atoi(fields[0])
		if err != nil {
			return "", err
		}
		isTok, cExpr, err := compileColorExpr(fields[1])
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.BorderToken(%d, %s)", w, cExpr), nil
		}
		return fmt.Sprintf("style.Border(%d, %s)", w, cExpr), nil

	case "radius":
		r, err := strconv.Atoi(p.Value)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.Radius(%d)", r), nil

	case "padding":
		fields := strings.Fields(p.Value)
		switch len(fields) {
		case 1:
			px, err := strconv.Atoi(fields[0])
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("style.PaddingAll(%d)", px), nil
		case 2:
			// CSS shorthand: `padding: <vertical> <horizontal>`
			py, err1 := strconv.Atoi(fields[0])
			px, err2 := strconv.Atoi(fields[1])
			if err1 != nil || err2 != nil {
				return "", fmt.Errorf("invalid padding %q", p.Value)
			}
			return fmt.Sprintf("style.PaddingXY(%d, %d)", px, py), nil
		case 4:
			l, e1 := strconv.Atoi(fields[0])
			t, e2 := strconv.Atoi(fields[1])
			r, e3 := strconv.Atoi(fields[2])
			b, e4 := strconv.Atoi(fields[3])
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
				return "", fmt.Errorf("invalid 4-edge padding %q", p.Value)
			}
			return fmt.Sprintf("style.Padding(style.Insets{Left: %d, Top: %d, Right: %d, Bottom: %d})", l, t, r, b), nil
		default:
			return "", fmt.Errorf("padding expects 1, 2, or 4 integers, got %q", p.Value)
		}

	case "padding-x":
		px, err := strconv.Atoi(p.Value)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.PaddingX(%d)", px), nil

	case "padding-y":
		py, err := strconv.Atoi(p.Value)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.PaddingY(%d)", py), nil

	case "font-size":
		sz, err := strconv.Atoi(p.Value)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.FontSize(%d)", sz), nil

	case "bold":
		if p.Value == "true" || p.Value == "1" {
			return "style.Bold()", nil
		}
		return "", fmt.Errorf("bold expects true, got %q", p.Value)

	case "gap":
		g, err := strconv.Atoi(p.Value)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("style.Gap(%d)", g), nil

	case "expand":
		switch p.Value {
		case "h", "horizontal":
			return "style.ExpandH()", nil
		case "v", "vertical":
			return "style.ExpandV()", nil
		case "both", "hv", "all":
			return "style.ExpandBoth()", nil
		default:
			return "", fmt.Errorf("expand expects h, v, or both, got %q", p.Value)
		}

	case "min-size":
		fields := strings.Fields(p.Value)
		if len(fields) != 2 {
			return "", fmt.Errorf("min-size expects `<w> <h>`, got %q", p.Value)
		}
		w, e1 := strconv.ParseFloat(fields[0], 32)
		h, e2 := strconv.ParseFloat(fields[1], 32)
		if e1 != nil || e2 != nil {
			return "", fmt.Errorf("invalid min-size %q", p.Value)
		}
		return fmt.Sprintf("style.MinSize(%v, %v)", w, h), nil

	default:
		return "", fmt.Errorf("unknown <style> property %q", p.Key)
	}
}

func compilePseudoStyleProp(p StylePropDecl) (string, error) {
	switch p.Key {
	case "bg", "background":
		isTok, cExpr, err := compileColorExpr(p.Value)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateBgToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateBg(%s)", cExpr), nil
	case "border-color":
		isTok, cExpr, err := compileColorExpr(p.Value)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateBorderToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateBorderColor(%s)", cExpr), nil
	case "color", "font-color":
		isTok, cExpr, err := compileColorExpr(p.Value)
		if err != nil {
			return "", err
		}
		if isTok {
			return fmt.Sprintf("style.StateFontToken(%s)", cExpr), nil
		}
		return fmt.Sprintf("style.StateFontColor(%s)", cExpr), nil
	default:
		return "", fmt.Errorf("unsupported pseudo-state property %q", p.Key)
	}
}
