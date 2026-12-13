package compiler

import (
	"bytes"
	"fmt"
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
