package compiler

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

type condBitExpr struct {
	expr string
	line int
}

type classWatchSync struct {
	nodeField      string
	prevField      string
	maskType       string
	baseThemeExpr  string
	baseClsExpr    string
	condClsExpr    string
	comboTableExpr string
	layoutExpr     string
	isRoot         bool
	conds          []condBitExpr
}

const maxHoistedCondClasses = 4

type hoistedPoolEntry struct {
	varName string
	expr    string
}

func (gc *genCtx) hoistClassSlice(classVars []string) string {
	if len(classVars) == 0 {
		return "nil"
	}
	gc.needsStyle = true
	expr := "[]*style.Class{" + strings.Join(classVars, ", ") + "}"
	if existing, ok := gc.classPoolIndex[expr]; ok {
		return existing
	}
	varName := fmt.Sprintf("_gxClasses_%s_%d", gc.comp.Name, len(gc.classPoolIndex))
	gc.classPoolIndex[expr] = varName
	gc.hoistedPools = append(gc.hoistedPools, hoistedPoolEntry{varName: varName, expr: expr})
	return varName
}

func (gc *genCtx) hoistCondClassSlice(classVars []string) string {
	if len(classVars) == 0 {
		return "nil"
	}
	gc.needsStyle = true
	expr := "[]*style.Class{" + strings.Join(classVars, ", ") + "}"
	if existing, ok := gc.condPoolIndex[expr]; ok {
		return existing
	}
	varName := fmt.Sprintf("_gxCondClasses_%s_%d", gc.comp.Name, len(gc.condPoolIndex))
	gc.condPoolIndex[expr] = varName
	gc.hoistedPools = append(gc.hoistedPools, hoistedPoolEntry{varName: varName, expr: expr})
	return varName
}

func (gc *genCtx) hoistClassComboTable(baseVars, condVars []string) string {
	k := len(condVars)
	if k == 0 || k > maxHoistedCondClasses {
		return ""
	}
	gc.needsStyle = true
	total := 1 << k
	entries := make([]string, total)
	for mask := 0; mask < total; mask++ {
		var items []string
		items = append(items, baseVars...)
		for i, cv := range condVars {
			if (mask & (1 << i)) != 0 {
				items = append(items, cv)
			}
		}
		if len(items) == 0 {
			entries[mask] = "nil"
		} else {
			entries[mask] = "{" + strings.Join(items, ", ") + "}"
		}
	}
	expr := fmt.Sprintf("[%d][]*style.Class{%s}", total, strings.Join(entries, ", "))
	if existing, ok := gc.comboPoolIndex[expr]; ok {
		return existing
	}
	varName := fmt.Sprintf("_gxClassCombos_%s_%d", gc.comp.Name, len(gc.comboPoolIndex))
	gc.comboPoolIndex[expr] = varName
	gc.hoistedPools = append(gc.hoistedPools, hoistedPoolEntry{varName: varName, expr: expr})
	return varName
}

func (gc *genCtx) emitHoistedPools() string {
	if len(gc.hoistedPools) == 0 {
		return ""
	}
	if len(gc.hoistedPools) == 1 {
		p := gc.hoistedPools[0]
		return fmt.Sprintf("var %s = %s\n\n", p.varName, p.expr)
	}
	var b bytes.Buffer
	b.WriteString("var (\n")
	for _, p := range gc.hoistedPools {
		fmt.Fprintf(&b, "\t%s = %s\n", p.varName, p.expr)
	}
	b.WriteString(")\n\n")
	return b.String()
}

type layoutAccum struct {
	hasH            bool
	hasV            bool
	hasMinW         bool
	hasMinH         bool
	hasFlex         bool
	hasClip         bool
	hasFocusMode    bool
	hasPreset       bool
	hasMouseFilter  bool
	minWExpr        string
	minHExpr        string
	flexExpr        string
	clipExpr        string
	focusModeExpr   string
	presetExpr      string
	mouseFilterExpr string
	allHoistable    bool
}

func newLayoutAccum() layoutAccum {
	return layoutAccum{allHoistable: true}
}

func (la *layoutAccum) addAttr(a AttrDecl, mountLets map[string]string, loops []forLoopCtx) bool {
	switch a.Name {
	case "expand", "flex", "clip", "minWidth", "minHeight", "focusMode", "preset", "mouseFilter":
	default:
		return false
	}
	val := a.Value
	if a.Kind == AttrExpr {
		la.allHoistable = false
		val = rewriteDollarVars(rewriteLetIdents(val, mountLets), loops)
	}
	switch a.Name {
	case "expand":
		switch a.Value {
		case "h", "horizontal":
			la.hasH = true
		case "v", "vertical":
			la.hasV = true
		default:
			la.hasH = true
			la.hasV = true
		}
		return true
	case "flex":
		la.hasFlex = true
		la.flexExpr = val
		return true
	case "clip":
		la.hasClip = true
		la.clipExpr = val
		return true
	case "minWidth":
		la.hasMinW = true
		la.minWExpr = val
		return true
	case "minHeight":
		la.hasMinH = true
		la.minHExpr = val
		return true
	case "focusMode":
		la.hasFocusMode = true
		if a.Kind == AttrExpr {
			la.focusModeExpr = val
		} else {
			switch strings.ToLower(strings.TrimSpace(a.Value)) {
			case "none":
				la.focusModeExpr = "style.FocusNone"
			case "click":
				la.focusModeExpr = "style.FocusClick"
			default:
				la.focusModeExpr = "style.FocusAll"
			}
		}
		return true
	case "preset":
		la.hasPreset = true
		if a.Kind == AttrExpr {
			la.presetExpr = val
		} else {
			switch strings.ToLower(strings.TrimSpace(a.Value)) {
			case "full", "full-rect":
				la.presetExpr = "style.PresetFullRect"
			case "center":
				la.presetExpr = "style.PresetCenter"
			case "center-left":
				la.presetExpr = "style.PresetCenterLeft"
			case "center-right":
				la.presetExpr = "style.PresetCenterRight"
			case "center-top":
				la.presetExpr = "style.PresetCenterTop"
			case "center-bottom":
				la.presetExpr = "style.PresetCenterBottom"
			case "top-right":
				la.presetExpr = "style.PresetTopRight"
			case "bottom-left":
				la.presetExpr = "style.PresetBottomLeft"
			case "bottom-right":
				la.presetExpr = "style.PresetBottomRight"
			case "left-wide":
				la.presetExpr = "style.PresetLeftWide"
			case "right-wide":
				la.presetExpr = "style.PresetRightWide"
			case "top-wide":
				la.presetExpr = "style.PresetTopWide"
			case "bottom-wide":
				la.presetExpr = "style.PresetBottomWide"
			default:
				la.presetExpr = "style.PresetTopLeft"
			}
		}
		return true
	case "mouseFilter":
		la.hasMouseFilter = true
		if a.Kind == AttrExpr {
			la.mouseFilterExpr = val
		} else {
			switch strings.ToLower(strings.TrimSpace(a.Value)) {
			case "auto":
				la.mouseFilterExpr = "style.MouseAuto"
			case "ignore":
				la.mouseFilterExpr = "style.MouseIgnore"
			case "pass":
				la.mouseFilterExpr = "style.MousePass"
			default:
				la.mouseFilterExpr = "style.MouseStop"
			}
		}
		return true
	default:
		return false
	}
}

func (la *layoutAccum) isEmpty() bool {
	return !la.hasH && !la.hasV && !la.hasMinW && !la.hasMinH && !la.hasFlex && !la.hasClip && !la.hasFocusMode && !la.hasPreset && !la.hasMouseFilter
}

func (gc *genCtx) finishLayoutExpr(la layoutAccum, forceStyleExpr bool) (expr string, nonEmpty bool) {
	if la.isEmpty() {
		if forceStyleExpr {
			gc.needsStyle = true
		}
		return "style.LayoutSpec{}", false
	}
	gc.needsStyle = true
	var masks []string
	var fields []string

	if la.hasMinW {
		masks = append(masks, "style.LayoutHasMinWidth")
	}
	if la.hasMinH {
		masks = append(masks, "style.LayoutHasMinHeight")
	}
	if la.hasH {
		masks = append(masks, "style.LayoutHasSizeFlagsH")
	}
	if la.hasV {
		masks = append(masks, "style.LayoutHasSizeFlagsV")
	}
	if la.hasFlex {
		masks = append(masks, "style.LayoutHasStretchRatio")
	}
	if la.hasClip {
		masks = append(masks, "style.LayoutHasClip")
	}
	if la.hasFocusMode {
		masks = append(masks, "style.LayoutHasFocusMode")
	}
	if la.hasPreset {
		masks = append(masks, "style.LayoutHasPreset")
	}
	if la.hasMouseFilter {
		masks = append(masks, "style.LayoutHasMouseFilter")
	}

	fields = append(fields, "Mask: "+strings.Join(masks, " | "))
	if la.hasMinW || la.hasMinH {
		x := "0"
		if la.hasMinW {
			x = la.minWExpr
		}
		y := "0"
		if la.hasMinH {
			y = la.minHExpr
		}
		fields = append(fields, fmt.Sprintf("MinSize: style.Vec2{X: %s, Y: %s}", x, y))
	}
	if la.hasH {
		fields = append(fields, "SizeFlagsH: style.SizeExpandFill")
	}
	if la.hasV {
		fields = append(fields, "SizeFlagsV: style.SizeExpandFill")
	}
	if la.hasFlex {
		fields = append(fields, "StretchRatio: "+la.flexExpr)
	}
	if la.hasClip {
		fields = append(fields, "ClipContents: "+la.clipExpr)
	}
	if la.hasFocusMode {
		fields = append(fields, "FocusMode: "+la.focusModeExpr)
	}
	if la.hasPreset {
		fields = append(fields, "Preset: "+la.presetExpr)
	}
	if la.hasMouseFilter {
		fields = append(fields, "MouseFilter: "+la.mouseFilterExpr)
	}

	lit := "style.LayoutSpec{" + strings.Join(fields, ", ") + "}"
	if !la.allHoistable {
		return lit, true
	}
	if existing, ok := gc.layoutPoolIndex[lit]; ok {
		return existing, true
	}
	varName := fmt.Sprintf("_gxLayout_%s_%d", gc.comp.Name, len(gc.layoutPoolIndex))
	gc.layoutPoolIndex[lit] = varName
	gc.hoistedPools = append(gc.hoistedPools, hoistedPoolEntry{varName: varName, expr: lit})
	return varName, true
}

func pickCondMaskType(count int, isRoot bool) string {
	if isRoot {
		return "uint32"
	}
	switch {
	case count <= 8:
		return "uint8"
	case count <= 16:
		return "uint16"
	case count <= 32:
		return "uint32"
	default:
		return "uint64"
	}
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

func compileNineSliceRule(fnName, val string) (string, error) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", fmt.Errorf("nine-slice expects `\"<key>\" [margins]`, got empty value")
	}
	var key string
	var rest string
	if val[0] == '"' || val[0] == '`' {
		end, ok := scanQuotedBytes([]byte(val), 0, len(val), false)
		if !ok || end <= 1 {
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

// compileStyleRuleGo converts a StyleRuleDecl into Go style.NewClass expressions
// using cat's open token, style-property, and pseudo-state registries.
func compileStyleRuleGo(varName, debugName string, rule StyleRuleDecl, cat *Catalog, recordImport func(string)) (string, error) {
	if cat == nil {
		cat = DefaultCatalog()
	}
	var args []string
	args = append(args, strconv.Quote(debugName))
	for _, p := range rule.Props {
		recordColorTokenImports(p, cat, recordImport)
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
			recordColorTokenImports(sp, cat, recordImport)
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

func recordColorTokenImports(prop StylePropDecl, cat *Catalog, recordImport func(string)) {
	if recordImport == nil {
		return
	}
	for _, field := range strings.Fields(prop.Value) {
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
