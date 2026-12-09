package compiler

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// CompileResult holds the generated Go source, optional one-time state scaffold, and SourceMap.
type CompileResult struct {
	GoCode           []byte
	StateScaffold    []byte // non-nil when any component has `state`
	StateFilename    string // e.g. "player_row.go"
	HasStatefulComps bool
	SourceMap        SourceMap
}

// CompileFile parses and compiles a .gx file into formatted Go code targeting gx/rt.
func CompileFile(filename string, src []byte) (*CompileResult, error) {
	ast, err := Parse(filename, string(src))
	if err != nil {
		return nil, err
	}
	return Generate(ast)
}

// CompileAndWrite compiles gxPath to `<base>_gx.go` and scaffolds `<base>.go` ONCE if
// the file declares `state` and `<base>.go` does not yet exist on disk.
func CompileAndWrite(gxPath string) (*CompileResult, error) {
	raw, err := os.ReadFile(gxPath)
	if err != nil {
		return nil, err
	}
	baseName := filepath.Base(gxPath)
	res, err := CompileFile(baseName, raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", gxPath, err)
	}
	dir := filepath.Dir(gxPath)
	stem := strings.TrimSuffix(baseName, filepath.Ext(baseName))
	outGoPath := filepath.Join(dir, stem+"_gx.go")
	if err := os.WriteFile(outGoPath, res.GoCode, 0o644); err != nil {
		return nil, err
	}
	if res.HasStatefulComps && len(res.StateScaffold) > 0 {
		companionPath := filepath.Join(dir, stem+".go")
		if _, statErr := os.Stat(companionPath); os.IsNotExist(statErr) {
			if err := os.WriteFile(companionPath, res.StateScaffold, 0o644); err != nil {
				return nil, err
			}
		}
	}
	return res, nil
}

type nativePropSpec struct {
	schemaVar string
	goType    string // "string", "int", "float64", "bool", "style.RGBA", "richtext.Doc", "style.Insets"
	hostSet   string // "SetString", "SetInt", "SetFloat", "SetBool", "SetColor", "SetInsets", "" (custom)
	eqExpr    string // "" -> `!=`, or `!richtext.Equal(%s, %s)`
}

var nativeWidgetMap = map[string]string{
	"VBox":               "schema.VBox",
	"HBox":               "schema.HBox",
	"Flow":               "schema.Flow",
	"Grid":               "schema.Grid",
	"Margin":             "schema.Margin",
	"Center":             "schema.Center",
	"Panel":              "schema.Panel",
	"Scroll":             "schema.Scroll",
	"HSplit":             "schema.HSplit",
	"VSplit":             "schema.VSplit",
	"Foldable":           "schema.Foldable",
	"AspectRatio":        "schema.AspectRatio",
	"Control":            "schema.Control",
	"Label":              "schema.Label",
	"RichText":           "schema.RichText",
	"TextureRect":        "schema.TextureRect",
	"NinePatchRect":      "schema.NinePatchRect",
	"ColorRect":          "schema.ColorRect",
	"HSeparator":         "schema.HSeparator",
	"VSeparator":         "schema.VSeparator",
	"ProgressBar":        "schema.ProgressBar",
	"TextureProgressBar": "schema.TextureProgressBar",
	"Button":             "schema.Button",
	"TextureButton":      "schema.TextureButton",
	"LinkButton":         "schema.LinkButton",
	"CheckBox":           "schema.CheckBox",
	"CheckButton":        "schema.CheckButton",
	"TabBar":             "schema.TabBar",
	"TabContainer":       "schema.TabContainer",
	"SpinBox":            "schema.SpinBox",
	"HSlider":            "schema.HSlider",
	"VSlider":            "schema.VSlider",
	"LineEdit":           "schema.LineEdit",
	"TextEdit":           "schema.TextEdit",
	"OptionButton":       "schema.OptionButton",
	"Tree":               "schema.Tree",
	"ItemList":           "schema.ItemList",
}

var nativePropMap = map[string]nativePropSpec{
	"name":            {schemaVar: "schema.PropCustomName", goType: "string", hostSet: "SetString"},
	"variation":       {schemaVar: "schema.PropThemeVariation", goType: "string", hostSet: "SetString"},
	"tooltip":         {schemaVar: "schema.PropTooltip", goType: "string", hostSet: "SetString"},
	"modulate":        {schemaVar: "schema.PropModulate", goType: "style.RGBA", hostSet: "SetColor"},
	"gap":             {schemaVar: "schema.PropGap", goType: "int", hostSet: "SetInt"},
	"columns":         {schemaVar: "schema.PropColumns", goType: "int", hostSet: "SetInt"},
	"margins":         {schemaVar: "schema.PropMargins", goType: "style.Insets", hostSet: "SetInsets"},
	"splitOffset":     {schemaVar: "schema.PropSplitOffset", goType: "int", hostSet: "SetInt"},
	"folded":          {schemaVar: "schema.PropFolded", goType: "bool", hostSet: "SetBool"},
	"title":           {schemaVar: "schema.PropTitle", goType: "string", hostSet: "SetString"},
	"ratio":           {schemaVar: "schema.PropRatio", goType: "float64", hostSet: "SetFloat"},
	"text":            {schemaVar: "schema.PropText", goType: "string", hostSet: "SetString"},
	"label":           {schemaVar: "schema.PropText", goType: "string", hostSet: "SetString"},
	"doc":             {schemaVar: "schema.PropRichDoc", goType: "richtext.Doc", eqExpr: "!richtext.Equal(%s, %s)"},
	"fitContent":      {schemaVar: "schema.PropFitContent", goType: "bool", hostSet: "SetBool"},
	"scrollActive":    {schemaVar: "schema.PropScrollActive", goType: "bool", hostSet: "SetBool"},
	"scrollFollowing": {schemaVar: "schema.PropScrollFollowing", goType: "bool", hostSet: "SetBool"},
	"autowrap":        {schemaVar: "schema.PropAutowrap", goType: "bool", hostSet: "SetBool"},
	"fontSize":        {schemaVar: "schema.PropFontSize", goType: "int", hostSet: "SetInt"},
	"fontColor":       {schemaVar: "schema.PropFontColor", goType: "style.RGBA", hostSet: "SetColor"},
	"placeholder":     {schemaVar: "schema.PropPlaceholder", goType: "string", hostSet: "SetString"},
	"editable":        {schemaVar: "schema.PropEditable", goType: "bool", hostSet: "SetBool"},
	"maxLength":       {schemaVar: "schema.PropMaxLength", goType: "int", hostSet: "SetInt"},
	"secret":          {schemaVar: "schema.PropSecret", goType: "bool", hostSet: "SetBool"},
	"color":           {schemaVar: "schema.PropColor", goType: "style.RGBA", hostSet: "SetColor"},
	"texture":         {schemaVar: "schema.PropTexture", goType: "string", hostSet: "SetString"},
	"icon":            {schemaVar: "schema.PropIcon", goType: "string", hostSet: "SetString"},
	"disabled":        {schemaVar: "schema.PropDisabled", goType: "bool", hostSet: "SetBool"},
	"toggleMode":      {schemaVar: "schema.PropToggleMode", goType: "bool", hostSet: "SetBool"},
	"pressed":         {schemaVar: "schema.PropPressed", goType: "bool", hostSet: "SetBool"},
	"flat":            {schemaVar: "schema.PropFlat", goType: "bool", hostSet: "SetBool"},
	"expandIcon":      {schemaVar: "schema.PropExpandIcon", goType: "bool", hostSet: "SetBool"},
	"value":           {schemaVar: "schema.PropValue", goType: "float64", hostSet: "SetFloat"},
	"minValue":        {schemaVar: "schema.PropMinValue", goType: "float64", hostSet: "SetFloat"},
	"maxValue":        {schemaVar: "schema.PropMaxValue", goType: "float64", hostSet: "SetFloat"},
	"step":            {schemaVar: "schema.PropStep", goType: "float64", hostSet: "SetFloat"},
	"showPercentage":  {schemaVar: "schema.PropShowPercentage", goType: "bool", hostSet: "SetBool"},
	"currentTab":      {schemaVar: "schema.PropCurrentTab", goType: "int", hostSet: "SetInt"},
	"selectedIndex":   {schemaVar: "schema.PropSelectedIndex", goType: "int", hostSet: "SetInt"},
	"scrollX":         {schemaVar: "schema.PropScrollX", goType: "int", hostSet: "SetInt"},
	"scrollY":         {schemaVar: "schema.PropScrollY", goType: "int", hostSet: "SetInt"},
	"treeSpec":        {schemaVar: "schema.PropTreeSpec", goType: "schema.TreeSpec", eqExpr: "!schema.EqualTreeSpec(%s, %s)"},
}

var nativeModelMap = map[string]string{
	"Text":     "schema.ModelText",
	"text":     "schema.ModelText",
	"Pressed":  "schema.ModelPressed",
	"pressed":  "schema.ModelPressed",
	"Value":    "schema.ModelValue",
	"value":    "schema.ModelValue",
	"Folded":   "schema.ModelFolded",
	"folded":   "schema.ModelFolded",
	"Tab":      "schema.ModelTab",
	"tab":      "schema.ModelTab",
	"Selected": "schema.ModelSelected",
	"selected": "schema.ModelSelected",
	"ScrollX":  "schema.ModelScrollX",
	"scrollX":  "schema.ModelScrollX",
	"ScrollY":  "schema.ModelScrollY",
	"scrollY":  "schema.ModelScrollY",
}

type nativeEventSpec struct {
	schemaVar   string
	action      bool
	payloadType string
}

var nativeEventMap = map[string]nativeEventSpec{
	"Click":        {schemaVar: "schema.EvClick", action: true},
	"click":        {schemaVar: "schema.EvClick", action: true},
	"DoubleClick":  {schemaVar: "schema.EvDoubleClick", action: true},
	"doubleClick":  {schemaVar: "schema.EvDoubleClick", action: true},
	"RightClick":   {schemaVar: "schema.EvRightClick", action: true},
	"rightClick":   {schemaVar: "schema.EvRightClick", action: true},
	"PointerEnter": {schemaVar: "schema.EvPointerEnter", action: true},
	"PointerExit":  {schemaVar: "schema.EvPointerExit", action: true},
	"Resized":      {schemaVar: "schema.EvResized", action: true},
	"Toggle":       {schemaVar: "schema.EvToggle", payloadType: "bool"},
	"toggle":       {schemaVar: "schema.EvToggle", payloadType: "bool"},
	"FoldChange":   {schemaVar: "schema.EvFoldChange", payloadType: "bool"},
	"FocusChange":  {schemaVar: "schema.EvFocusChange", payloadType: "bool"},
	"ValueChange":  {schemaVar: "schema.EvValueChange", payloadType: "float64"},
	"TextChange":   {schemaVar: "schema.EvTextChange", payloadType: "string"},
	"Submit":       {schemaVar: "schema.EvTextSubmit", payloadType: "string"},
	"TextSubmit":   {schemaVar: "schema.EvTextSubmit", payloadType: "string"},
	"TabSelect":    {schemaVar: "schema.EvTabSelect", payloadType: "int"},
	"ItemSelect":   {schemaVar: "schema.EvItemSelect", payloadType: "int"},
	"KeyDown":      {schemaVar: "schema.EvKeyDown", payloadType: "schema.KeyEvent"},
	"MetaClick":    {schemaVar: "schema.EvMetaClick", payloadType: "schema.MetaLinkEvent"},
	"TreeSelect":   {schemaVar: "schema.EvTreeSelect", payloadType: "string"},
	"TreeCollapse": {schemaVar: "schema.EvTreeCollapse", payloadType: "schema.TreeCollapseEvent"},
	"TreeButton":   {schemaVar: "schema.EvTreeButton", payloadType: "schema.TreeButtonEvent"},
}

type flatWatchBinding struct {
	nodeField string // e.g. "b.n1"
	prevField string // e.g. "b.prev0"
	goType    string
	expr      string
	line      int
	spec      nativePropSpec
}

type livePropSync struct {
	sigVar string // e.g. "_lp1"
	expr   string
	line   int
}

type forLoopCtx struct {
	rowVar     string // "_row0"
	witnessVar string // "_items0[0]"
	itemVar    string // user variable e.g. "item"
}

type genCtx struct {
	file            *FileAST
	comp            *ComponentDecl
	styleVars       map[string]string // className -> Go package variable name
	slotParams      map[string]ParamDecl
	needSchema      bool
	needsSchema     bool
	needsStyle      bool
	needsAnim       bool
	needsRichText   bool
	blockCounter    int
	forCounter      int
	livePropCounter int
	extraDecls      bytes.Buffer
}

// Generate lowers a parsed FileAST into formatted *_gx.go and optional companion state scaffold.
func Generate(file *FileAST) (*CompileResult, error) {
	var bodyBuf bytes.Buffer
	var stateBuf bytes.Buffer
	hasStateful := false

	usedImports := make(map[string]ImportDecl)
	for _, imp := range file.Imports {
		usedImports[imp.Alias+":"+imp.Path] = imp
	}

	needSchema, needStyle, needAnim, needRichText := false, false, false, false

	for i := range file.Components {
		comp := &file.Components[i]
		gc := &genCtx{
			file:       file,
			comp:       comp,
			styleVars:  make(map[string]string),
			slotParams: make(map[string]ParamDecl),
		}
		for _, p := range comp.Params {
			if p.Kind == ParamSlot {
				gc.slotParams[p.Name] = p
			}
		}

		// 1. Emit scoped <style> classes
		for _, sr := range comp.Styles {
			gc.needsStyle = true
			varName := fmt.Sprintf("_gxStyle_%s_%s", comp.Name, sanitizeIdent(sr.ClassName))
			gc.styleVars[sr.ClassName] = varName
			code, err := compileStyleRuleGo(varName, comp.Name+"."+sr.ClassName, sr)
			if err != nil {
				return nil, fmt.Errorf("%s (%s): %w", file.Filename, comp.Name, err)
			}
			bodyBuf.WriteString(code + "\n\n")
		}

		// 2. Emit Component struct + fluent setters + flat AOT Block + Mount
		compCode, err := gc.emitComponent()
		if err != nil {
			return nil, err
		}
		bodyBuf.WriteString(gc.extraDecls.String())
		bodyBuf.WriteString(compCode + "\n")

		if comp.HasState {
			hasStateful = true
			stateName := lowerFirst(comp.Name) + "State"
			fmt.Fprintf(&stateBuf, "type %s%s struct {\n\t// Add component-private *signals.Signal / *signals.Computed fields here.\n}\n\n", stateName, comp.TypeParams)
			fmt.Fprintf(&stateBuf, "func (%s *%s%s) Init(c *rt.Ctx) {\n\t// Initialize local signals, DI injections, and lifecycle hooks here.\n}\n\n",
				comp.Receiver, comp.Name, comp.TypeArgs)
		}

		needSchema = needSchema || gc.needsSchema
		needStyle = needStyle || gc.needsStyle
		needAnim = needAnim || gc.needsAnim
		needRichText = needRichText || gc.needsRichText
	}

	var header bytes.Buffer
	fmt.Fprintf(&header, "// Code generated by gx from %s; DO NOT EDIT.\n\n", file.Filename)
	fmt.Fprintf(&header, "package %s\n\n", file.Package)
	header.WriteString("import (\n")
	header.WriteString("\t\"github.com/gradii/gx/rt\"\n")
	if needSchema {
		header.WriteString("\t\"github.com/gradii/gx/schema\"\n")
	}
	if needStyle {
		header.WriteString("\t\"github.com/gradii/gx/style\"\n")
	}
	if needAnim {
		header.WriteString("\t\"github.com/gradii/gx/anim\"\n")
	}
	if needRichText {
		header.WriteString("\t\"github.com/gradii/gx/richtext\"\n")
	}
	for _, imp := range file.Imports {
		if imp.Alias != "" {
			fmt.Fprintf(&header, "\t%s %q\n", imp.Alias, imp.Path)
		} else {
			fmt.Fprintf(&header, "\t%q\n", imp.Path)
		}
	}
	header.WriteString(")\n\n")
	header.Write(bodyBuf.Bytes())

	formatted, err := format.Source(header.Bytes())
	if err != nil {
		// Return raw with line context on syntax error in user Go expression.
		return nil, fmt.Errorf("formatting generated Go code failed: %w\n--- raw generated source ---\n%s", err, header.String())
	}

	var scaffoldBytes []byte
	if hasStateful {
		var sf bytes.Buffer
		fmt.Fprintf(&sf, "package %s\n\nimport \"github.com/gradii/gx/rt\"\n\n", file.Package)
		sf.Write(stateBuf.Bytes())
		scaffoldBytes, _ = format.Source(sf.Bytes())
	}

	return &CompileResult{
		GoCode:           formatted,
		StateScaffold:    scaffoldBytes,
		HasStatefulComps: hasStateful,
		SourceMap:        SourceMap{GXFile: file.Filename},
	}, nil
}

func (gc *genCtx) emitComponent() (string, error) {
	c := gc.comp
	var b bytes.Buffer

	// 1. Public Component Struct
	fmt.Fprintf(&b, "type %s%s struct {\n", c.Name, c.TypeParams)
	for _, p := range c.Params {
		switch p.Kind {
		case ParamIn:
			fmt.Fprintf(&b, "\t%s rt.In[%s]\n", p.Name, p.TypeExpr)
		case ParamModel:
			fmt.Fprintf(&b, "\t%s rt.Model[%s]\n", p.Name, p.TypeExpr)
		case ParamOut:
			if p.OutArgType == "" {
				fmt.Fprintf(&b, "\t%s rt.Action\n", p.Name)
			} else {
				fmt.Fprintf(&b, "\t%s rt.Out[%s]\n", p.Name, p.OutArgType)
			}
		case ParamSlot:
			if p.SlotArgType == "" {
				fmt.Fprintf(&b, "\t%s rt.View\n", p.Name)
			} else {
				fmt.Fprintf(&b, "\t%s func(%s) rt.View\n", p.Name, p.SlotArgType)
			}
		}
	}
	fmt.Fprintf(&b, "\tMods rt.Mods\n")
	if c.HasState {
		fmt.Fprintf(&b, "\t%sState%s\n", lowerFirst(c.Name), c.TypeArgs)
	}
	b.WriteString("}\n\n")

	// 2. Fluent Modifier Method `.WithMods`
	fmt.Fprintf(&b, "func (_v %s%s) WithMods(mods rt.Mods) %s%s {\n\t_v.Mods = _v.Mods.Merge(mods)\n\treturn _v\n}\n\n",
		c.Name, c.TypeArgs, c.Name, c.TypeArgs)

	// 3. Compile Root AOT Block & Mount Method
	blockTypeName := fmt.Sprintf("_%sRootBlock%s", lowerFirst(c.Name), c.TypeParams)
	blockInstType := fmt.Sprintf("_%sRootBlock%s", lowerFirst(c.Name), c.TypeArgs)

	mountBody, nodeCount, bindings, liveProps, err := gc.compileBlockBody("_b", c.Body, nil)
	if err != nil {
		return "", err
	}

	// Emit custom flat AOT Block struct (1 allocation for all NodeIDs + typed prev values!)
	fmt.Fprintf(&gc.extraDecls, "type %s struct {\n\trt.BlockHead\n", blockTypeName)
	for i := 0; i < nodeCount; i++ {
		fmt.Fprintf(&gc.extraDecls, "\tn%d rt.NodeID\n", i)
	}
	if len(bindings) > 0 {
		gc.extraDecls.WriteString("\tinit bool\n")
		for i, bd := range bindings {
			fmt.Fprintf(&gc.extraDecls, "\tprev%d %s\n", i, bd.goType)
		}
	}
	gc.extraDecls.WriteString("}\n\n")

	recv := c.Receiver
	fmt.Fprintf(&b, "func (%s %s%s) Mount(m *rt.Assembler) {\n", recv, c.Name, c.TypeArgs)
	// Apply `in` and `model` default values before Init/Render!
	for _, p := range c.Params {
		if p.Kind == ParamIn && p.DefaultExpr != "" {
			fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, p.Line)
			fmt.Fprintf(&b, "\t%s.%s = %s.%s.WithDefault(%s)\n", recv, p.Name, recv, p.Name, p.DefaultExpr)
		}
	}

	fmt.Fprintf(&b, "\t_b := &%s{}\n", blockInstType)
	if c.HasState || hasDefaultModels(c.Params) {
		fmt.Fprintf(&b, "\t_ctx, _finish := m.InitAOTBlock(&_b.BlockHead, rt.CompMeta{Kind: \"Comp\", Name: %q, File: %q, Line: %d}, func(_ctx *rt.Ctx) {\n",
			c.Name, gc.file.Filename, c.Line)
		for _, p := range c.Params {
			if p.Kind == ParamModel {
				defVal := p.DefaultExpr
				if defVal == "" {
					defVal = fmt.Sprintf("*new(%s)", p.TypeExpr)
				}
				fmt.Fprintf(&b, "\t\t%s.%s = rt.UseModel(_ctx, %s.%s, %s)\n", recv, p.Name, recv, p.Name, defVal)
			}
		}
		if c.HasState {
			fmt.Fprintf(&b, "\t\t%s.Init(_ctx)\n", recv)
		}
		b.WriteString("\t})\n\t_ = _ctx\n")
	} else {
		fmt.Fprintf(&b, "\t_, _finish := m.InitAOTBlock(&_b.BlockHead, rt.CompMeta{Kind: \"Comp\", Name: %q, File: %q, Line: %d}, nil)\n",
			c.Name, gc.file.Filename, c.Line)
	}

	b.WriteString(mountBody)
	fmt.Fprintf(&b, "\tm.ApplyExternalMods(&_b.BlockHead, nil, %s.Mods)\n", recv)
	if len(bindings) > 0 || len(liveProps) > 0 {
		b.WriteString(gc.emitWatchBlock("_b", bindings, liveProps, nil))
	}
	b.WriteString("\t_finish()\n}\n")
	return b.String(), nil
}

func hasDefaultModels(params []ParamDecl) bool {
	for _, p := range params {
		if p.Kind == ParamModel {
			return true
		}
	}
	return false
}

type subBlockBuilder struct {
	gc        *genCtx
	blockVar  string
	nodeCount int
	bindings  []flatWatchBinding
	liveProps []livePropSync
	loops     []forLoopCtx
	buf       bytes.Buffer
}

func (gc *genCtx) compileBlockBody(blockVar string, nodes []Node, loops []forLoopCtx) (code string, nodeCount int, bindings []flatWatchBinding, liveProps []livePropSync, err error) {
	sb := &subBlockBuilder{
		gc:       gc,
		blockVar: blockVar,
		loops:    loops,
	}
	for _, n := range nodes {
		if err := sb.emitNode(n); err != nil {
			return "", 0, nil, nil, err
		}
	}
	return sb.buf.String(), sb.nodeCount, sb.bindings, sb.liveProps, nil
}

func (gc *genCtx) emitSubBlockView(nodes []Node, loops []forLoopCtx) (string, error) {
	gc.blockCounter++
	id := gc.blockCounter
	bVar := fmt.Sprintf("_sb%d", id)
	code, nCnt, binds, lps, err := gc.compileBlockBody(bVar, nodes, loops)
	if err != nil {
		return "", err
	}
	bType := fmt.Sprintf("_%sSubBlock%d%s", lowerFirst(gc.comp.Name), id, gc.comp.TypeParams)
	bInst := fmt.Sprintf("_%sSubBlock%d%s", lowerFirst(gc.comp.Name), id, gc.comp.TypeArgs)

	fmt.Fprintf(&gc.extraDecls, "type %s struct {\n\trt.BlockHead\n", bType)
	for i := 0; i < nCnt; i++ {
		fmt.Fprintf(&gc.extraDecls, "\tn%d rt.NodeID\n", i)
	}
	if len(binds) > 0 {
		gc.extraDecls.WriteString("\tinit bool\n")
		for i, bd := range binds {
			fmt.Fprintf(&gc.extraDecls, "\tprev%d %s\n", i, bd.goType)
		}
	}
	gc.extraDecls.WriteString("}\n\n")

	var out bytes.Buffer
	out.WriteString("rt.ViewFunc(func(m *rt.Assembler) {\n")
	fmt.Fprintf(&out, "\t%s := &%s{}\n", bVar, bInst)
	fmt.Fprintf(&out, "\t_, _fin := m.InitAOTBlock(&%s.BlockHead, rt.CompMeta{Kind: \"Branch\"}, nil)\n", bVar)
	out.WriteString(emitLoopPreamble(loops))
	out.WriteString(code)
	if len(binds) > 0 || len(lps) > 0 {
		out.WriteString(gc.emitWatchBlock(bVar, binds, lps, loops))
	}
	out.WriteString("\t_fin()\n})")
	return out.String(), nil
}

func (gc *genCtx) emitWatchBlock(blockVar string, bindings []flatWatchBinding, liveProps []livePropSync, loops []forLoopCtx) string {
	var b bytes.Buffer
	if len(bindings) > 0 {
		b.WriteString("\t_host := m.Host()\n")
	}
	allowWrites := len(liveProps) > 0
	fmt.Fprintf(&b, "\tm.WatchBlock(&%s.BlockHead, %v, func() {\n", blockVar, allowWrites)
	b.WriteString(emitLoopPreamble(loops))
	for i, bd := range bindings {
		expr := rewriteDollarVars(bd.expr, loops)
		fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, bd.line)
		fmt.Fprintf(&b, "\t\t_v%d := %s\n", i, expr)
	}
	for i, lp := range liveProps {
		expr := rewriteDollarVars(lp.expr, loops)
		fmt.Fprintf(&b, "//line %s:%d\n", gc.file.Filename, lp.line)
		fmt.Fprintf(&b, "\t\t_lpv%d := %s\n", i, expr)
	}
	for i, bd := range bindings {
		var neq string
		if bd.spec.eqExpr != "" {
			neq = fmt.Sprintf(bd.spec.eqExpr, fmt.Sprintf("_v%d", i), fmt.Sprintf("%s.prev%d", blockVar, i))
		} else {
			neq = fmt.Sprintf("_v%d != %s.prev%d", i, blockVar, i)
		}
		fmt.Fprintf(&b, "\t\tif !%s.init || %s {\n", blockVar, neq)
		fmt.Fprintf(&b, "\t\t\t%s.prev%d = _v%d\n", blockVar, i, i)
		if bd.spec.hostSet != "" {
			fmt.Fprintf(&b, "\t\t\t_host.%s(%s, %s.ID, _v%d)\n", bd.spec.hostSet, bd.nodeField, bd.spec.schemaVar, i)
		} else {
			fmt.Fprintf(&b, "\t\t\t%s.Apply(_host, %s, _v%d)\n", bd.spec.schemaVar, bd.nodeField, i)
		}
		b.WriteString("\t\t}\n")
	}
	if len(bindings) > 0 {
		fmt.Fprintf(&b, "\t\t%s.init = true\n", blockVar)
	}
	if len(liveProps) > 0 {
		b.WriteString("\t\tm.Runtime().UntrackDo(func() {\n")
		for i, lp := range liveProps {
			fmt.Fprintf(&b, "\t\t\t%s.Set(_lpv%d)\n", lp.sigVar, i)
		}
		b.WriteString("\t\t})\n")
	}
	b.WriteString("\t})\n")
	return b.String()
}

func emitLoopPreamble(loops []forLoopCtx) string {
	if len(loops) == 0 {
		return ""
	}
	var b strings.Builder
	for _, lp := range loops {
		fmt.Fprintf(&b, "\t\t%s := rt.RowVal(%s, %s)\n\t\t_ = %s\n", lp.itemVar, lp.rowVar, lp.witnessVar, lp.itemVar)
	}
	return b.String()
}

func rewriteDollarVars(expr string, loops []forLoopCtx) string {
	if len(loops) == 0 || !strings.Contains(expr, "$") {
		return expr
	}
	inner := loops[len(loops)-1].rowVar
	replacer := strings.NewReplacer(
		"$index", inner+".Index()",
		"$count", inner+".Count()",
		"$first", inner+".First()",
		"$last", inner+".Last()",
		"$even", inner+".Even()",
		"$odd", inner+".Odd()",
	)
	return replacer.Replace(expr)
}

func usesDollarLoopVars(nodes []Node) bool {
	for _, n := range nodes {
		switch tn := n.(type) {
		case *ElementNode:
			for _, a := range tn.Attrs {
				if strings.Contains(a.Value, "$index") || strings.Contains(a.Value, "$count") ||
					strings.Contains(a.Value, "$first") || strings.Contains(a.Value, "$last") ||
					strings.Contains(a.Value, "$even") || strings.Contains(a.Value, "$odd") {
					return true
				}
			}
			for _, ns := range tn.NamedSlots {
				if usesDollarLoopVars(ns.Content) {
					return true
				}
			}
			if usesDollarLoopVars(tn.Children) {
				return true
			}
		case *IfNode:
			for _, br := range tn.Branches {
				if strings.Contains(br.Cond, "$") || usesDollarLoopVars(br.Body) {
					return true
				}
			}
			if usesDollarLoopVars(tn.ElseBody) {
				return true
			}
		case *SwitchNode:
			if strings.Contains(tn.Expr, "$") || usesDollarLoopVars(tn.DefaultBody) {
				return true
			}
			for _, cs := range tn.Cases {
				if usesDollarLoopVars(cs.Body) {
					return true
				}
			}
		case *KeyNode:
			if strings.Contains(tn.KeyExpr, "$") || usesDollarLoopVars(tn.Body) {
				return true
			}
		}
	}
	return false
}

func (sb *subBlockBuilder) emitNode(n Node) error {
	switch tn := n.(type) {
	case *ElementNode:
		return sb.emitElement(tn)
	case *IfNode:
		return sb.emitIf(tn)
	case *SwitchNode:
		return sb.emitSwitch(tn)
	case *ForNode:
		return sb.emitFor(tn)
	case *KeyNode:
		return sb.emitKey(tn)
	default:
		return fmt.Errorf("unsupported AST node %T", n)
	}
}

func (sb *subBlockBuilder) emitElement(el *ElementNode) error {
	// 1. `<slot />` or `<slot name="Header">fallback</slot>`
	if el.Tag == "slot" {
		slotName := "Children"
		for _, a := range el.Attrs {
			if a.Name == "name" {
				slotName = a.Value
			}
		}
		if len(el.Children) == 0 {
			fmt.Fprintf(&sb.buf, "\tm.Project(%s.%s)\n", sb.gc.comp.Receiver, slotName)
			return nil
		}
		fbView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb.buf, "\tm.ProjectOr(%s.%s, %s)\n", sb.gc.comp.Receiver, slotName, fbView)
		return nil
	}

	// 2. `<Portal layer="modal">...</Portal>`
	if el.Tag == "Portal" {
		layer := "overlay"
		transExpr := "anim.Transition{}"
		sb.gc.needsAnim = true
		for _, a := range el.Attrs {
			if a.Name == "layer" {
				layer = a.Value
			} else if a.Kind == AttrTransition {
				te, err := compileTransitionAttr(a)
				if err != nil {
					return err
				}
				transExpr = te
			}
		}
		childView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb.buf, "\tm.MountPortal(%q, %s, %s)\n", layer, childView, transExpr)
		return nil
	}

	// 3. Native 1:1 Godot Widget (`<VBox>`, `<Button>`, `<LineEdit>`, ...)
	if schemaWidget, isNative := nativeWidgetMap[el.Tag]; isNative {
		return sb.emitNativeElement(el, schemaWidget)
	}

	// 4. Custom / `T*` Component (`<TButton ... />`, `<tkit.TCard ...>`)
	return sb.emitCustomComponent(el)
}

func (sb *subBlockBuilder) emitNativeElement(el *ElementNode, schemaWidget string) error {
	sb.gc.needsSchema = true
	nodeIdx := sb.nodeCount
	sb.nodeCount++
	nField := fmt.Sprintf("%s.n%d", sb.blockVar, nodeIdx)

	fmt.Fprintf(&sb.buf, "\t%s = m.ElemBegin(%s)\n", nField, schemaWidget)
	if el.Tag == "RichText" {
		// Default RichText to inline fit-content unless overridden by attributes.
		fmt.Fprintf(&sb.buf, "\trt.SetStatic(m, %s, schema.PropFitContent, true)\n", nField)
		fmt.Fprintf(&sb.buf, "\trt.SetStatic(m, %s, schema.PropScrollActive, false)\n", nField)
	}

	var (
		baseClasses  []string
		condClasses  []string
		layoutParts  []string
		modsFields   []string
		hiddenInExpr string
	)
	hasChildContent := len(el.Children) > 0 || len(el.NamedSlots) > 0

	for _, a := range el.Attrs {
		switch a.Kind {
		case AttrRef:
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, a.Pos.Line)
			fmt.Fprintf(&sb.buf, "\tm.BindControlRef(%s, %s)\n", a.Value, nField)

		case AttrTransition:
			sb.gc.needsAnim = true
			te, err := compileTransitionAttr(a)
			if err != nil {
				return err
			}
			modsFields = append(modsFields, "Transition: "+te)

		case AttrClassCond:
			clsVar, ok := sb.gc.styleVars[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: undefined <style> class %q in class:%s", sb.gc.file.Filename, a.Pos.Line, a.Name, a.Name)
			}
			expr := rewriteDollarVars(a.Value, sb.loops)
			preamble := emitInlineLoopCaptures(sb.loops)
			condClasses = append(condClasses, fmt.Sprintf("rt.CondClass{Class: %s, When: rt.Fn(func() bool { %sreturn %s })}", clsVar, preamble, expr))

		case AttrModel:
			mpVar, ok := nativeModelMap[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: unknown two-way model:%s on <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, a.Pos.Line)
			fmt.Fprintf(&sb.buf, "\trt.BindModel(m, %s, %s, %s)\n", nField, mpVar, wrapModelArg(a.Value, sb.gc.comp))

		case AttrEvent:
			evSpec, ok := nativeEventMap[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: unknown event @%s on <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
			}
			preamble := emitInlineLoopCaptures(sb.loops)
			expr := rewriteDollarVars(a.Value, sb.loops)
			fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, a.Pos.Line)
			if evSpec.action {
				fmt.Fprintf(&sb.buf, "\trt.OnAction(m, %s, %s, func() {\n\t\t%s%s\n\t})\n", nField, evSpec.schemaVar, preamble, expr)
			} else {
				body := strings.ReplaceAll(expr, "$event", "_ev")
				fmt.Fprintf(&sb.buf, "\trt.On(m, %s, %s, func(_ev %s) {\n\t\t_ = _ev\n\t\t%s%s\n\t})\n",
					nField, evSpec.schemaVar, evSpec.payloadType, preamble, body)
			}

		default:
			// Special layout/meta attributes: `class`, `testID`, `hidden`, `expand`, `minSize`, `flex`, `preset`, `clip`
			switch a.Name {
			case "class":
				for _, cn := range strings.Fields(a.Value) {
					clsVar, ok := sb.gc.styleVars[cn]
					if !ok {
						return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, cn)
					}
					baseClasses = append(baseClasses, clsVar)
				}
			case "testID":
				modsFields = append(modsFields, fmt.Sprintf("TestID: %q", a.Value))
			case "hidden":
				var hExpr string
				if a.Kind == AttrExpr {
					preamble := emitInlineLoopCaptures(sb.loops)
					expr := rewriteDollarVars(a.Value, sb.loops)
					hExpr = fmt.Sprintf("rt.Fn(func() bool { %sreturn %s })", preamble, expr)
				} else {
					hExpr = fmt.Sprintf("rt.V(%s)", a.Value)
				}
				if hasChildContent {
					hiddenInExpr = hExpr
				} else {
					modsFields = append(modsFields, "Hidden: "+hExpr)
				}
			case "expand":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, compileExpandSpec(a.Value))
			case "flex":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasStretchRatio, StretchRatio: %s}", a.Value))
			case "clip":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasClip, ClipContents: %s}", a.Value))
			case "minWidth":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.V2(%s, 0)}", a.Value))
			case "minHeight":
				sb.gc.needsStyle = true
				layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.V2(0, %s)}", a.Value))
			default:
				pSpec, ok := nativePropMap[a.Name]
				if !ok {
					return fmt.Errorf("%s:%d: unknown attribute %q on native <%s>", sb.gc.file.Filename, a.Pos.Line, a.Name, el.Tag)
				}
				if pSpec.goType == "richtext.Doc" {
					sb.gc.needsRichText = true
				} else if strings.HasPrefix(pSpec.goType, "style.") {
					sb.gc.needsStyle = true
				}
				if a.Kind == AttrExpr {
					prevIdx := len(sb.bindings)
					sb.bindings = append(sb.bindings, flatWatchBinding{
						nodeField: nField,
						prevField: fmt.Sprintf("%s.prev%d", sb.blockVar, prevIdx),
						goType:    pSpec.goType,
						expr:      a.Value,
						line:      a.Pos.Line,
						spec:      pSpec,
					})
				} else {
					lit := formatStaticLiteral(a, pSpec.goType)
					fmt.Fprintf(&sb.buf, "\trt.SetStatic(m, %s, %s, %s)\n", nField, pSpec.schemaVar, lit)
				}
			}
		}
	}

	if len(baseClasses) > 0 || len(condClasses) > 0 || len(layoutParts) > 0 || len(modsFields) > 0 {
		sb.gc.needsStyle = true
		layExpr := "style.LayoutSpec{}"
		for _, lp := range layoutParts {
			layExpr = fmt.Sprintf("(%s).Merge(%s)", layExpr, lp)
		}
		clsExpr := "nil"
		if len(baseClasses) > 0 {
			clsExpr = "[]*style.Class{" + strings.Join(baseClasses, ", ") + "}"
		}
		condExpr := "nil"
		if len(condClasses) > 0 {
			condExpr = "[]rt.CondClass{" + strings.Join(condClasses, ", ") + "}"
		}
		modsExpr := "rt.Mods{}"
		if len(modsFields) > 0 {
			modsExpr = "rt.Mods{" + strings.Join(modsFields, ", ") + "}"
		}
		fmt.Fprintf(&sb.buf, "\tm.ApplyStyleAndMods(%s, %s.BaseTheme, %s, %s, %s, %s, nil)\n",
			nField, schemaWidget, layExpr, clsExpr, condExpr, modsExpr)
	}

	if hiddenInExpr != "" {
		// Wrap children in a visibility-suspending child BlockHead so hidden={true}
		// suspends all descendant reactive watches (0 CPU) until shown!
		childView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		// Foldable header named slot support if present
		for _, ns := range el.NamedSlots {
			if el.Tag == "Foldable" && ns.Name == "Header" {
				sb.buf.WriteString("\t_prevSub := m.SubSlotBegin(rt.SubSlotHeader)\n")
				for _, ch := range ns.Content {
					if err := sb.emitNode(ch); err != nil {
						return err
					}
				}
				sb.buf.WriteString("\tm.SubSlotEnd(_prevSub)\n")
			}
		}
		fmt.Fprintf(&sb.buf, "\tm.MountHiddenChildren(%s, %s, %s)\n", nField, hiddenInExpr, childView)
	} else {
		// Foldable header named slot support (`<:Header>` on native `<Foldable>`)
		for _, ns := range el.NamedSlots {
			if el.Tag == "Foldable" && ns.Name == "Header" {
				sb.buf.WriteString("\t_prevSub := m.SubSlotBegin(rt.SubSlotHeader)\n")
				for _, ch := range ns.Content {
					if err := sb.emitNode(ch); err != nil {
						return err
					}
				}
				sb.buf.WriteString("\tm.SubSlotEnd(_prevSub)\n")
			}
		}

		for _, ch := range el.Children {
			if err := sb.emitNode(ch); err != nil {
				return err
			}
		}
	}
	sb.buf.WriteString("\tm.ElemEnd()\n")
	return nil
}

func (sb *subBlockBuilder) emitCustomComponent(el *ElementNode) error {
	var fields []string
	var modsFields []string
	var extClasses []string
	var extConds []string
	var layoutParts []string

	preamble := emitInlineLoopCaptures(sb.loops)

	for _, a := range el.Attrs {
		switch {
		case a.Name == "class":
			for _, cn := range strings.Fields(a.Value) {
				clsVar, ok := sb.gc.styleVars[cn]
				if !ok {
					return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, cn)
				}
				extClasses = append(extClasses, clsVar)
			}
		case a.Kind == AttrClassCond:
			clsVar, ok := sb.gc.styleVars[a.Name]
			if !ok {
				return fmt.Errorf("%s:%d: undefined <style> class %q", sb.gc.file.Filename, a.Pos.Line, a.Name)
			}
			expr := rewriteDollarVars(a.Value, sb.loops)
			extConds = append(extConds, fmt.Sprintf("rt.CondClass{Class: %s, When: rt.Fn(func() bool { %sreturn %s })}", clsVar, preamble, expr))
		case a.Name == "testID":
			modsFields = append(modsFields, fmt.Sprintf("TestID: %q", a.Value))
		case a.Name == "hidden":
			if a.Kind == AttrExpr {
				expr := rewriteDollarVars(a.Value, sb.loops)
				modsFields = append(modsFields, fmt.Sprintf("Hidden: rt.Fn(func() bool { %sreturn %s })", preamble, expr))
			} else {
				modsFields = append(modsFields, fmt.Sprintf("Hidden: rt.V(%s)", a.Value))
			}
		case a.Name == "expand":
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, compileExpandSpec(a.Value))
		case a.Name == "minWidth":
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinWidth, MinSize: style.V2(%s, 0)}", a.Value))
		case a.Name == "minHeight":
			sb.gc.needsStyle = true
			layoutParts = append(layoutParts, fmt.Sprintf("style.LayoutSpec{Mask: style.LayoutHasMinHeight, MinSize: style.V2(0, %s)}", a.Value))
		case a.Kind == AttrTransition:
			sb.gc.needsAnim = true
			te, err := compileTransitionAttr(a)
			if err != nil {
				return err
			}
			modsFields = append(modsFields, "Transition: "+te)

		case a.Kind == AttrModel:
			fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, wrapModelArg(a.Value, sb.gc.comp)))

		case a.Kind == AttrEvent:
			expr := rewriteDollarVars(a.Value, sb.loops)
			if strings.Contains(a.Value, "$event") {
				// Parameterized `Out[E]` callback: infer parameter via generic helper? No, user can pass method ref or closure, or if `$event` is absent emit zero-arg Action `func() { ... }`!
				return fmt.Errorf("%s:%d: on custom component <%s>, pass a typed callback `func(ev T) { ... }` to @%s={...} instead of untyped $event",
					sb.gc.file.Filename, a.Pos.Line, el.Tag, a.Name)
			}
			// If expression looks like a call `u.onSave(...)`, wrap in `func() { ... }`; if identifier/selector `u.onSave`, pass directly!
			if strings.HasSuffix(strings.TrimSpace(expr), ")") || strings.Contains(expr, ";") || strings.Contains(expr, "=") {
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: func() { %s%s }", sb.gc.file.Filename, a.Pos.Line, a.Name, preamble, expr))
			} else {
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr))
			}

		case a.Kind == AttrExpr:
			trimmed := strings.TrimSpace(a.Value)
			if isAlreadyInExpr(trimmed, sb.gc.comp) || isSlotOrViewParam(a.Name) {
				expr := rewriteDollarVars(trimmed, sb.loops)
				fields = append(fields, fmt.Sprintf("\n//line %s:%d\n\t\t%s: %s", sb.gc.file.Filename, a.Pos.Line, a.Name, expr))
			} else {
				// Arbitrary reactive Go expression of type T (e.g. `{u.user.Get().Name}` or `{item.Price}`):
				// Allocate type-inferred `_lpN := rt.NewLiveProp(m, expr)` and sync in parent WatchBlock!
				sb.gc.livePropCounter++
				lpVar := fmt.Sprintf("_lp%d", sb.gc.livePropCounter)
				expr := rewriteDollarVars(trimmed, sb.loops)
				fmt.Fprintf(&sb.buf, "//line %s:%d\n\t%s := rt.NewLiveProp(m, %s)\n", sb.gc.file.Filename, a.Pos.Line, lpVar, expr)
				sb.liveProps = append(sb.liveProps, livePropSync{sigVar: lpVar, expr: trimmed, line: a.Pos.Line})
				fields = append(fields, fmt.Sprintf("%s: rt.S(%s)", a.Name, lpVar))
			}

		default:
			lit := formatUntypedStaticLiteral(a)
			fields = append(fields, fmt.Sprintf("%s: rt.V(%s)", a.Name, lit))
		}
	}

	// Default children slot (`Children`)
	if len(el.Children) > 0 {
		chView, err := sb.gc.emitSubBlockView(el.Children, sb.loops)
		if err != nil {
			return err
		}
		fields = append(fields, "Children: "+chView)
	}

	// Named slots (`<:Header>`, `<:Footer>`, `<:Row let:r>`)
	for _, ns := range el.NamedSlots {
		if ns.LetVar != "" {
			return fmt.Errorf("%s:%d: scoped slot `<:%s let:%s>` requires explicit typed func prop `%s={func(%s Type) rt.View { ... }}`",
				sb.gc.file.Filename, ns.Line, ns.Name, ns.LetVar, ns.Name, ns.LetVar)
		}
		nsView, err := sb.gc.emitSubBlockView(ns.Content, sb.loops)
		if err != nil {
			return err
		}
		fields = append(fields, fmt.Sprintf("%s: %s", ns.Name, nsView))
	}

	if len(extClasses) > 0 {
		sb.gc.needsStyle = true
		modsFields = append(modsFields, "Classes: []*style.Class{"+strings.Join(extClasses, ", ")+"}")
	}
	if len(extConds) > 0 {
		modsFields = append(modsFields, "CondClasses: []rt.CondClass{"+strings.Join(extConds, ", ")+"}")
	}
	if len(layoutParts) > 0 {
		sb.gc.needsStyle = true
		layExpr := "style.LayoutSpec{}"
		for _, lp := range layoutParts {
			layExpr = fmt.Sprintf("(%s).Merge(%s)", layExpr, lp)
		}
		modsFields = append(modsFields, "Layout: "+layExpr)
	}
	if len(modsFields) > 0 {
		fields = append(fields, "Mods: rt.Mods{"+strings.Join(modsFields, ", ")+"}")
	}

	fmt.Fprintf(&sb.buf, "//line %s:%d\n", sb.gc.file.Filename, el.Pos.Line)
	fmt.Fprintf(&sb.buf, "\t(%s%s{%s}).Mount(m)\n", el.Tag, el.TypeArgs, strings.Join(fields, ", "))
	return nil
}

func (sb *subBlockBuilder) emitIf(n *IfNode) error {
	sb.gc.needsAnim = true
	preamble := emitInlineLoopCaptures(sb.loops)
	var clauses []string
	for _, br := range n.Branches {
		vCode, err := sb.gc.emitSubBlockView(br.Body, sb.loops)
		if err != nil {
			return err
		}
		cond := rewriteDollarVars(br.Cond, sb.loops)
		clauses = append(clauses, fmt.Sprintf("{\n//line %s:%d\n\t\tCond: rt.Fn(func() bool { %sreturn %s }),\n\t\tRender: %s,\n\t}",
			sb.gc.file.Filename, br.Pos.Line, preamble, cond, vCode))
	}
	elseCode := "nil"
	if len(n.ElseBody) > 0 {
		ev, err := sb.gc.emitSubBlockView(n.ElseBody, sb.loops)
		if err != nil {
			return err
		}
		elseCode = ev
	}
	fmt.Fprintf(&sb.buf, "\tm.MountConditional([]rt.CondClause{%s}, %s, anim.Transition{})\n",
		strings.Join(clauses, ", "), elseCode)
	return nil
}

func (sb *subBlockBuilder) emitSwitch(n *SwitchNode) error {
	// Lower `@switch expr { @case a: ... @case b: ... @default: ... }` into
	// `MountConditional` (`_sw := expr; _sw == a`, `_sw == b`) so we never need
	// to spell out `expr`'s Go type name in `map[K]rt.View`!
	sb.gc.needsAnim = true
	preamble := emitInlineLoopCaptures(sb.loops)
	swExpr := rewriteDollarVars(n.Expr, sb.loops)
	var clauses []string
	for _, cs := range n.Cases {
		vCode, err := sb.gc.emitSubBlockView(cs.Body, sb.loops)
		if err != nil {
			return err
		}
		caseExpr := rewriteDollarVars(cs.Expr, sb.loops)
		clauses = append(clauses, fmt.Sprintf("{\n//line %s:%d\n\t\tCond: rt.Fn(func() bool { %sreturn (%s) == (%s) }),\n\t\tRender: %s,\n\t}",
			sb.gc.file.Filename, cs.Pos.Line, preamble, swExpr, caseExpr, vCode))
	}
	defCode := "nil"
	if len(n.DefaultBody) > 0 {
		dv, err := sb.gc.emitSubBlockView(n.DefaultBody, sb.loops)
		if err != nil {
			return err
		}
		defCode = dv
	}
	fmt.Fprintf(&sb.buf, "\tm.MountConditional([]rt.CondClause{%s}, %s, anim.Transition{})\n",
		strings.Join(clauses, ", "), defCode)
	return nil
}

func (sb *subBlockBuilder) emitKey(n *KeyNode) error {
	// Zero-type-name `@key expr` using type-inferred helper `rt.WatchKey`!
	sb.gc.needsAnim = true
	preamble := emitInlineLoopCaptures(sb.loops)
	keyExpr := rewriteDollarVars(n.KeyExpr, sb.loops)
	bodyView, err := sb.gc.emitSubBlockView(n.Body, sb.loops)
	if err != nil {
		return err
	}
	fmt.Fprintf(&sb.buf, "\t{\n\t\tvar _ks rt.KeyScope\n\t\t_ks.Init(m, anim.Transition{})\n\t\t_ks.Watch(func() {\n\t\t\t%s", preamble)
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t\t\t_k := %s\n", sb.gc.file.Filename, n.Pos.Line, keyExpr)
	fmt.Fprintf(&sb.buf, "\t\t\trt.SyncKey(&_ks, _k, func() rt.View { return %s })\n\t\t})\n\t}\n", bodyView)
	return nil
}

func (sb *subBlockBuilder) emitFor(n *ForNode) error {
	sb.gc.needsAnim = true
	sb.gc.forCounter++
	fid := sb.gc.forCounter
	forVar := fmt.Sprintf("_for%d", fid)
	itemsVar := fmt.Sprintf("_items%d", fid)
	rowVar := fmt.Sprintf("_row%d", fid)
	trackIdx := usesDollarLoopVars(n.Body)

	emptyFn := "nil"
	if len(n.EmptyBody) > 0 {
		ev, err := sb.gc.emitSubBlockView(n.EmptyBody, sb.loops)
		if err != nil {
			return err
		}
		emptyFn = fmt.Sprintf("func(m *rt.Assembler) { (%s).Mount(m) }", ev)
	}

	nextLoops := append([]forLoopCtx(nil), sb.loops...)
	nextLoops = append(nextLoops, forLoopCtx{
		rowVar:     rowVar,
		witnessVar: itemsVar + "[0]",
		itemVar:    n.ItemVar,
	})
	rowView, err := sb.gc.emitSubBlockView(n.Body, nextLoops)
	if err != nil {
		return err
	}

	outerPreamble := emitInlineLoopCaptures(sb.loops)
	itemsExpr := rewriteDollarVars(n.ItemsExpr, sb.loops)

	fmt.Fprintf(&sb.buf, "\t{\n\t\tvar %s rt.ForScope\n", forVar)
	fmt.Fprintf(&sb.buf, "\t\t%s.Init(m, %v, %s, anim.Transition{})\n", forVar, trackIdx, emptyFn)
	fmt.Fprintf(&sb.buf, "\t\t%s.Watch(func() {\n\t\t\t%s", forVar, outerPreamble)
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t\t\t%s := %s\n", sb.gc.file.Filename, n.Pos.Line, itemsVar, itemsExpr)
	fmt.Fprintf(&sb.buf, "\t\t\tif len(%s) == 0 {\n\t\t\t\t%s.ClearToEmpty()\n\t\t\t\treturn\n\t\t\t}\n", itemsVar, forVar)
	fmt.Fprintf(&sb.buf, "\t\t\t%s := %s[0]\n\t\t\t_ = %s\n", n.ItemVar, itemsVar, n.ItemVar)
	fmt.Fprintf(&sb.buf, "//line %s:%d\n\t\t\t_firstKey := %s\n", sb.gc.file.Filename, n.Pos.Line, n.TrackExpr)
	fmt.Fprintf(&sb.buf, "\t\t\t_keys := rt.AcquireKeyBuf(&%s, _firstKey, len(%s))\n", forVar, itemsVar)
	fmt.Fprintf(&sb.buf, "\t\t\tfor _i := range %s {\n\t\t\t\t%s := %s[_i]\n\t\t\t\t_ = %s\n\t\t\t\t_keys[_i] = %s\n\t\t\t}\n",
		itemsVar, n.ItemVar, itemsVar, n.ItemVar, n.TrackExpr)
	fmt.Fprintf(&sb.buf, "\t\t\trt.SyncFor(&%s, %s, _keys, func(m *rt.Assembler, %s *rt.ForRow) {\n\t\t\t\t(%s).Mount(m)\n\t\t\t})\n",
		forVar, itemsVar, rowVar, rowView)
	sb.buf.WriteString("\t\t})\n\t}\n")
	return nil
}

func emitInlineLoopCaptures(loops []forLoopCtx) string {
	if len(loops) == 0 {
		return ""
	}
	var b strings.Builder
	for _, lp := range loops {
		fmt.Fprintf(&b, "%s := rt.RowVal(%s, %s); _ = %s; ", lp.itemVar, lp.rowVar, lp.witnessVar, lp.itemVar)
	}
	return b.String()
}

func wrapModelArg(expr string, comp *ComponentDecl) string {
	trimmed := strings.TrimSpace(expr)
	for _, p := range comp.Params {
		if p.Kind == ParamModel && trimmed == comp.Receiver+"."+p.Name {
			return trimmed
		}
	}
	if strings.HasPrefix(trimmed, "rt.Bind(") || strings.HasPrefix(trimmed, "rt.Controlled(") || strings.HasPrefix(trimmed, "rt.ToModel(") {
		return trimmed
	}
	return fmt.Sprintf("rt.ToModel(%s)", trimmed)
}

func isAlreadyInExpr(trimmed string, comp *ComponentDecl) bool {
	if strings.HasPrefix(trimmed, "rt.V(") ||
		strings.HasPrefix(trimmed, "rt.S(") ||
		strings.HasPrefix(trimmed, "rt.Fn(") ||
		strings.HasPrefix(trimmed, "rt.Map(") {
		return true
	}
	for _, p := range comp.Params {
		if p.Kind == ParamIn && trimmed == comp.Receiver+"."+p.Name {
			return true
		}
	}
	return false
}

func isSlotOrViewParam(name string) bool {
	return name == "Children" || name == "Row" || strings.HasSuffix(name, "Slot") || strings.HasSuffix(name, "View")
}

func compileTransitionAttr(a AttrDecl) (string, error) {
	durExpr := a.Value
	if strings.HasSuffix(durExpr, "ms") {
		n, err := strconv.Atoi(strings.TrimSuffix(durExpr, "ms"))
		if err != nil {
			return "", err
		}
		durExpr = fmt.Sprintf("%d * 1_000_000", n) // time.Duration nanoseconds without requiring "time" import!
	}
	switch a.Name {
	case "fade":
		return fmt.Sprintf("anim.Fade(%s)", durExpr), nil
	case "scale":
		return fmt.Sprintf("anim.Scale(%s, 0.95)", durExpr), nil
	case "slide":
		return fmt.Sprintf("anim.Slide(%s, 0, 8)", durExpr), nil
	default:
		return "", fmt.Errorf("unknown @transition:%s (expected fade, scale, or slide)", a.Name)
	}
}

func compileExpandSpec(val string) string {
	switch val {
	case "h", "horizontal":
		return "style.LayoutSpec{Mask: style.LayoutHasSizeFlagsH, SizeFlagsH: style.SizeExpandFill}"
	case "v", "vertical":
		return "style.LayoutSpec{Mask: style.LayoutHasSizeFlagsV, SizeFlagsV: style.SizeExpandFill}"
	default:
		return "style.LayoutSpec{Mask: style.LayoutHasSizeFlagsH | style.LayoutHasSizeFlagsV, SizeFlagsH: style.SizeExpandFill, SizeFlagsV: style.SizeExpandFill}"
	}
}

func formatStaticLiteral(a AttrDecl, goType string) string {
	switch goType {
	case "string":
		return strconv.Quote(a.Value)
	case "float64", "int", "bool":
		return a.Value
	default:
		return a.Value
	}
}

func formatUntypedStaticLiteral(a AttrDecl) string {
	switch a.Kind {
	case AttrStaticInt, AttrStaticFloat, AttrStaticBool:
		return a.Value
	default:
		return strconv.Quote(a.Value)
	}
}

func sanitizeIdent(s string) string {
	return strings.ReplaceAll(s, "-", "_")
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}
