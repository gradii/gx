package compiler

import "strings"

// WidgetSpec describes a native 1:1 host widget tag recognized by the .gx compiler.
type WidgetSpec struct {
	SchemaExpr   string            // e.g. "schema.Button"
	DefaultProps map[string]string // optional static default props (e.g. RichText FitContent)
	NamedSubSlot map[string]string // optional named sub-slots (e.g. "Header" -> "runtime.SubSlotHeader")
	NeedsPkg     string            // optional import tag ("schema", "style", "richtext", "anim") or full Go import path
}

// PropSpec describes a typed native widget attribute in .gx templates.
type PropSpec struct {
	SchemaExpr   string // e.g. "schema.PropText"
	GoType       string // e.g. "string", "int", "float64", "bool", "style.RGBA", "richtext.Doc"
	HostSetter   string // e.g. "SetString", "SetInt", "" (when custom)
	NotEqFmt     string // optional custom inequality format e.g. "!richtext.Equal(%s, %s)"
	TweenEmitFmt string // optional anim.Tween constructor format taking (valExpr, durExpr) for @tween:<prop>
	NeedsPkg     string // optional import tag ("style", "richtext", "schema", "anim") or full Go import path
}

// EventSpec describes a native `@Event` attribute on host widgets.
type EventSpec struct {
	SchemaExpr  string // e.g. "schema.EvClick"
	IsAction    bool   // zero-payload Action event
	PayloadType string // e.g. "string", "bool", "float64", "schema.KeyEvent"
	NeedsPkg    string // optional import tag or full Go import path
}

// TransitionPresetSpec describes a `@transition:<name>=150ms` preset.
type TransitionPresetSpec struct {
	EmitFmt  string // format receiving duration Go expr, e.g. "anim.Fade(%s)"
	NeedsPkg string // optional import tag or full Go import path (defaults to "anim")
}

// StylePropCompiler compiles a `<style>` property value into a Go `style.Rule`
// (or `style.StateRule` for pseudo-state properties) expression.
type StylePropCompiler func(val string, cat *Catalog) (string, error)

// ComponentRootKind classifies a component's root element arity for compile-time Mods checks.
type ComponentRootKind uint8

const (
	RootUnknown ComponentRootKind = iota
	RootSingleWidget
	RootMultiFragment
)

// ComponentSig records a component's parameter kinds, generic type parameter names,
// package type imports, and root arity for intra-package and local cross-package
// compilation and validation.
type ComponentSig struct {
	Name              string
	PkgQualifier      string
	TypeParamNames    []string
	Params            map[string]ParamDecl
	TypeImports       map[string]string
	MethodReturns     map[string]string // single-return method types on component or companion state struct
	KnownMethods      map[string]bool   // all method names declared on component or companion state struct
	FieldTypes        map[string]string // field types on companion state struct
	PkgFuncReturns    map[string]string // package-level single-return helper function types
	KnownPkgSymbols   map[string]bool   // package-level var/const/func/type identifiers in peer .go files
	KnownInterfaces   map[string]bool   // package-level interface type names declared in peer .go files
	RootKind          ComponentRootKind
	HasEmbeddedFields bool
	rootDelegateTag   string
}

// Catalog holds the extensible native widget, property, two-way model, event,
// transition, color-token, and <style> rule tables used during .gx compilation.
// Open-source consumers and game engines can clone DefaultCatalog() and register
// custom widgets, properties, events, models, transitions, and design tokens
// without modifying compiler source.
type Catalog struct {
	widgets      map[string]WidgetSpec
	props        map[string]PropSpec
	models       map[string]string
	modelImports map[string]string
	events       map[string]EventSpec
	transitions  map[string]TransitionPresetSpec
	colorTokens  map[string]string // "$surface.card" -> "style.TokenSurfaceCard" (or custom Go expr)
	tokenImports map[string]string
	styleProps   map[string]StylePropCompiler
	pseudoProps  map[string]StylePropCompiler
	pseudoStates map[string]string // "hover" -> "style.OnHover" (or custom wrapper fn)
}

// NewEmptyCatalog creates a blank Catalog with zero entries.
func NewEmptyCatalog() *Catalog {
	return &Catalog{
		widgets:      make(map[string]WidgetSpec),
		props:        make(map[string]PropSpec),
		models:       make(map[string]string),
		modelImports: make(map[string]string),
		events:       make(map[string]EventSpec),
		transitions:  make(map[string]TransitionPresetSpec),
		colorTokens:  make(map[string]string),
		tokenImports: make(map[string]string),
		styleProps:   make(map[string]StylePropCompiler),
		pseudoProps:  make(map[string]StylePropCompiler),
		pseudoStates: make(map[string]string),
	}
}

// Clone returns an independent deep copy of c for safe extension.
func (c *Catalog) Clone() *Catalog {
	out := NewEmptyCatalog()
	for k, v := range c.widgets {
		cp := v
		if v.DefaultProps != nil {
			cp.DefaultProps = make(map[string]string, len(v.DefaultProps))
			for pk, pv := range v.DefaultProps {
				cp.DefaultProps[pk] = pv
			}
		}
		if v.NamedSubSlot != nil {
			cp.NamedSubSlot = make(map[string]string, len(v.NamedSubSlot))
			for sk, sv := range v.NamedSubSlot {
				cp.NamedSubSlot[sk] = sv
			}
		}
		out.widgets[k] = cp
	}
	for k, v := range c.props {
		out.props[k] = v
	}
	for k, v := range c.models {
		out.models[k] = v
	}
	for k, v := range c.modelImports {
		out.modelImports[k] = v
	}
	for k, v := range c.events {
		out.events[k] = v
	}
	for k, v := range c.transitions {
		out.transitions[k] = v
	}
	for k, v := range c.colorTokens {
		out.colorTokens[k] = v
	}
	for k, v := range c.tokenImports {
		out.tokenImports[k] = v
	}
	for k, v := range c.styleProps {
		out.styleProps[k] = v
	}
	for k, v := range c.pseudoProps {
		out.pseudoProps[k] = v
	}
	for k, v := range c.pseudoStates {
		out.pseudoStates[k] = v
	}
	return out
}

func normalizeTokenKey(name string) string {
	name = strings.TrimSpace(name)
	if name != "" && name[0] != '$' {
		return "$" + name
	}
	return name
}

// RegisterWidget registers or overrides a native host widget tag in the catalog.
func (c *Catalog) RegisterWidget(tag string, spec WidgetSpec) { c.widgets[tag] = spec }

// RegisterWidgetProp registers or overrides a native widget property attribute in the catalog.
func (c *Catalog) RegisterWidgetProp(attr string, spec PropSpec) { c.props[attr] = spec }

// RegisterProp is a shorthand alias for RegisterWidgetProp.
func (c *Catalog) RegisterProp(attr string, spec PropSpec) { c.RegisterWidgetProp(attr, spec) }

// RegisterWidgetModel registers or overrides a two-way `model:<name>` binding descriptor.
func (c *Catalog) RegisterWidgetModel(name, schemaExpr string, needsPkg ...string) {
	c.models[name] = schemaExpr
	if len(needsPkg) > 0 && needsPkg[0] != "" {
		c.modelImports[name] = needsPkg[0]
	} else {
		delete(c.modelImports, name)
	}
}

// RegisterModel is a shorthand alias for RegisterWidgetModel.
func (c *Catalog) RegisterModel(name, schemaExpr string, needsPkg ...string) {
	c.RegisterWidgetModel(name, schemaExpr, needsPkg...)
}

// RegisterWidgetEvent registers or overrides a native `@<name>` event descriptor.
func (c *Catalog) RegisterWidgetEvent(name string, spec EventSpec) { c.events[name] = spec }

// RegisterEvent is a shorthand alias for RegisterWidgetEvent.
func (c *Catalog) RegisterEvent(name string, spec EventSpec) { c.RegisterWidgetEvent(name, spec) }

// RegisterTransition registers or overrides a `@transition:<name>` animation preset.
func (c *Catalog) RegisterTransition(name string, spec TransitionPresetSpec) {
	c.transitions[name] = spec
}

// RegisterColorToken registers or overrides a `$token` color mapping for `<style>` blocks.
func (c *Catalog) RegisterColorToken(tokenName, goTokenExpr string, needsPkg ...string) {
	key := normalizeTokenKey(tokenName)
	c.colorTokens[key] = goTokenExpr
	if len(needsPkg) > 0 && needsPkg[0] != "" {
		c.tokenImports[key] = needsPkg[0]
	} else {
		delete(c.tokenImports, key)
	}
}

// RegisterStyleProp registers or overrides a `<style>` base property compiler (e.g. "bg", "padding").
func (c *Catalog) RegisterStyleProp(key string, fn StylePropCompiler) {
	c.styleProps[key] = fn
}

// RegisterPseudoProp registers or overrides a `<style>` pseudo-state property compiler (e.g. "bg", "border-color").
func (c *Catalog) RegisterPseudoProp(key string, fn StylePropCompiler) {
	c.pseudoProps[key] = fn
}

// RegisterPseudoState registers or overrides a `<style>` `&:state` wrapper function (e.g. "hover" -> "style.OnHover").
func (c *Catalog) RegisterPseudoState(state, wrapperFn string) {
	c.pseudoStates[state] = wrapperFn
}

func (c *Catalog) LookupWidget(tag string) (WidgetSpec, bool) {
	v, ok := c.widgets[tag]
	return v, ok
}

func (c *Catalog) LookupWidgetProp(attr string) (PropSpec, bool) {
	v, ok := c.props[attr]
	return v, ok
}

func (c *Catalog) LookupProp(attr string) (PropSpec, bool) {
	return c.LookupWidgetProp(attr)
}

func (c *Catalog) LookupWidgetModel(name string) (string, bool) {
	v, ok := c.models[name]
	return v, ok
}

func (c *Catalog) LookupModel(name string) (string, bool) {
	return c.LookupWidgetModel(name)
}

func (c *Catalog) LookupModelImport(name string) string {
	return c.modelImports[name]
}

func (c *Catalog) LookupWidgetEvent(name string) (EventSpec, bool) {
	v, ok := c.events[name]
	return v, ok
}

func (c *Catalog) LookupEvent(name string) (EventSpec, bool) {
	return c.LookupWidgetEvent(name)
}

func (c *Catalog) LookupTransition(name string) (TransitionPresetSpec, bool) {
	v, ok := c.transitions[name]
	return v, ok
}

// LookupColorTokenExpr returns the Go expression registered for a `$token`
// color (e.g. "$accent.primary" -> "style.TokenAccentPrimary").
func (c *Catalog) LookupColorTokenExpr(tokenName string) (string, bool) {
	v, ok := c.colorTokens[normalizeTokenKey(tokenName)]
	return v, ok
}

func (c *Catalog) LookupColorTokenImport(tokenName string) string {
	return c.tokenImports[normalizeTokenKey(tokenName)]
}

func (c *Catalog) LookupStyleProp(key string) (StylePropCompiler, bool) {
	fn, ok := c.styleProps[key]
	return fn, ok
}

func (c *Catalog) LookupPseudoProp(key string) (StylePropCompiler, bool) {
	fn, ok := c.pseudoProps[key]
	return fn, ok
}

func (c *Catalog) LookupPseudoState(state string) (string, bool) {
	fn, ok := c.pseudoStates[state]
	return fn, ok
}

// defaultColorTokens lists the built-in `$token` -> gx/style TokenColorID Go
// expressions (read-only; shared by DefaultCatalog and catalog_query.go).
var defaultColorTokens = [...][2]string{
	{"$surface.canvas", "style.TokenSurfaceCanvas"},
	{"$surface.card", "style.TokenSurfaceCard"},
	{"$surface.elevated", "style.TokenSurfaceElevated"},
	{"$surface.input", "style.TokenSurfaceInput"},
	{"$surface.hover", "style.TokenSurfaceHover"},
	{"$surface.active", "style.TokenSurfaceActive"},
	{"$text.primary", "style.TokenTextPrimary"},
	{"$text.secondary", "style.TokenTextSecondary"},
	{"$text.muted", "style.TokenTextMuted"},
	{"$text.inverse", "style.TokenTextInverse"},
	{"$border.subtle", "style.TokenBorderSubtle"},
	{"$border.default", "style.TokenBorderDefault"},
	{"$border.focus", "style.TokenBorderFocus"},
	{"$accent.primary", "style.TokenAccentPrimary"},
	{"$accent.hover", "style.TokenAccentHover"},
	{"$success", "style.TokenSuccess"},
	{"$warning", "style.TokenWarning"},
	{"$danger", "style.TokenDanger"},
}

// DefaultCatalog returns a new Catalog pre-populated with gx/schema's standard
// Godot 4 native controls, properties, models, events, transitions, design tokens,
// and <style> rule compilers.
func DefaultCatalog() *Catalog {
	c := NewEmptyCatalog()

	for _, tag := range []string{
		"VBox", "HBox", "Flow", "Grid", "Margin", "Center", "Panel", "Scroll",
		"HSplit", "VSplit", "AspectRatio", "Control", "Label", "TextureRect",
		"NinePatchRect", "ColorRect", "HSeparator", "VSeparator", "ProgressBar",
		"TextureProgressBar", "Button", "TextureButton", "LinkButton", "CheckBox",
		"CheckButton", "TabBar", "TabContainer", "SpinBox", "HSlider", "VSlider",
		"LineEdit", "TextEdit", "OptionButton", "Tree", "ItemList",
	} {
		c.RegisterWidget(tag, WidgetSpec{SchemaExpr: "schema." + tag, NeedsPkg: "schema"})
	}
	c.RegisterWidget("Foldable", WidgetSpec{
		SchemaExpr:   "schema.Foldable",
		NamedSubSlot: map[string]string{"Header": "runtime.SubSlotHeader"},
		NeedsPkg:     "schema",
	})
	c.RegisterWidget("RichText", WidgetSpec{
		SchemaExpr:   "schema.RichText",
		DefaultProps: map[string]string{"schema.PropFitContent": "true", "schema.PropScrollActive": "false"},
		NeedsPkg:     "schema",
	})

	// Standard Props
	c.RegisterWidgetProp("name", PropSpec{SchemaExpr: "schema.PropCustomName", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("variation", PropSpec{SchemaExpr: "schema.PropThemeVariation", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("tooltip", PropSpec{SchemaExpr: "schema.PropTooltip", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("modulate", PropSpec{SchemaExpr: "schema.PropModulate", GoType: "style.RGBA", HostSetter: "SetColor", TweenEmitFmt: "anim.ModulateTo(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("gap", PropSpec{SchemaExpr: "schema.PropGap", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("align", PropSpec{SchemaExpr: "schema.PropAlign", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("columns", PropSpec{SchemaExpr: "schema.PropColumns", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("margins", PropSpec{SchemaExpr: "schema.PropMargins", GoType: "style.Insets", HostSetter: "SetInsets", NeedsPkg: "style"})
	c.RegisterWidgetProp("pos", PropSpec{SchemaExpr: "schema.PropPos", GoType: "style.Vec2", HostSetter: "SetVec2", NotEqFmt: "!style.EqVec2(%s, %s)", TweenEmitFmt: "anim.PositionVec2To(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("size", PropSpec{SchemaExpr: "schema.PropSize", GoType: "style.Vec2", HostSetter: "SetVec2", NotEqFmt: "!style.EqVec2(%s, %s)", TweenEmitFmt: "anim.SizeVec2To(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("scale", PropSpec{SchemaExpr: "schema.PropScale", GoType: "style.Vec2", HostSetter: "SetVec2", NotEqFmt: "!style.EqVec2(%s, %s)", TweenEmitFmt: "anim.ScaleVec2To(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("rotation", PropSpec{SchemaExpr: "schema.PropRotation", GoType: "float64", HostSetter: "SetFloat"})
	c.RegisterWidgetProp("pivot", PropSpec{SchemaExpr: "schema.PropPivot", GoType: "style.Vec2", HostSetter: "SetVec2", NotEqFmt: "!style.EqVec2(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("splitOffset", PropSpec{SchemaExpr: "schema.PropSplitOffset", GoType: "int", HostSetter: "SetInt", TweenEmitFmt: "anim.SplitOffsetTo(%s, %s)"})
	c.RegisterWidgetProp("folded", PropSpec{SchemaExpr: "schema.PropFolded", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("title", PropSpec{SchemaExpr: "schema.PropTitle", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("ratio", PropSpec{SchemaExpr: "schema.PropRatio", GoType: "float64", HostSetter: "SetFloat", TweenEmitFmt: "anim.RatioTo(%s, %s)"})
	c.RegisterWidgetProp("text", PropSpec{SchemaExpr: "schema.PropText", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("label", PropSpec{SchemaExpr: "schema.PropText", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("doc", PropSpec{SchemaExpr: "schema.PropRichDoc", GoType: "richtext.Doc", NotEqFmt: "!richtext.Equal(%s, %s)", NeedsPkg: "richtext"})
	c.RegisterWidgetProp("fitContent", PropSpec{SchemaExpr: "schema.PropFitContent", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("scrollActive", PropSpec{SchemaExpr: "schema.PropScrollActive", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("scrollFollowing", PropSpec{SchemaExpr: "schema.PropScrollFollowing", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("autowrap", PropSpec{SchemaExpr: "schema.PropAutowrap", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("fontSize", PropSpec{SchemaExpr: "schema.PropFontSize", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("fontColor", PropSpec{SchemaExpr: "schema.PropFontColor", GoType: "style.RGBA", HostSetter: "SetColor", NeedsPkg: "style"})
	c.RegisterWidgetProp("placeholder", PropSpec{SchemaExpr: "schema.PropPlaceholder", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("editable", PropSpec{SchemaExpr: "schema.PropEditable", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("maxLength", PropSpec{SchemaExpr: "schema.PropMaxLength", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("secret", PropSpec{SchemaExpr: "schema.PropSecret", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("color", PropSpec{SchemaExpr: "schema.PropColor", GoType: "style.RGBA", HostSetter: "SetColor", TweenEmitFmt: "anim.ColorTo(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("texture", PropSpec{SchemaExpr: "schema.PropTexture", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("icon", PropSpec{SchemaExpr: "schema.PropIcon", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("patchMargins", PropSpec{SchemaExpr: "schema.PropPatchMargins", GoType: "style.Insets", HostSetter: "SetInsets", NeedsPkg: "style"})
	c.RegisterWidgetProp("regionRect", PropSpec{SchemaExpr: "schema.PropRegionRect", GoType: "style.Rect", NotEqFmt: "!style.EqRect(%s, %s)", NeedsPkg: "style"})
	c.RegisterWidgetProp("drawCenter", PropSpec{SchemaExpr: "schema.PropDrawCenter", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("axisStretchH", PropSpec{SchemaExpr: "schema.PropAxisStretchH", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("axisStretchV", PropSpec{SchemaExpr: "schema.PropAxisStretchV", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("stretchMode", PropSpec{SchemaExpr: "schema.PropStretchMode", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("disabled", PropSpec{SchemaExpr: "schema.PropDisabled", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("autofocus", PropSpec{SchemaExpr: "schema.PropAutoFocus", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("ariaLabel", PropSpec{SchemaExpr: "schema.PropAriaLabel", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("ariaDescription", PropSpec{SchemaExpr: "schema.PropAriaDescription", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("ariaLive", PropSpec{SchemaExpr: "schema.PropAriaLive", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("toggleMode", PropSpec{SchemaExpr: "schema.PropToggleMode", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("pressed", PropSpec{SchemaExpr: "schema.PropPressed", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("flat", PropSpec{SchemaExpr: "schema.PropFlat", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("expandIcon", PropSpec{SchemaExpr: "schema.PropExpandIcon", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("buttonGroup", PropSpec{SchemaExpr: "schema.PropButtonGroup", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("uri", PropSpec{SchemaExpr: "schema.PropURI", GoType: "string", HostSetter: "SetString"})
	c.RegisterWidgetProp("value", PropSpec{SchemaExpr: "schema.PropValue", GoType: "float64", HostSetter: "SetFloat", TweenEmitFmt: "anim.ValueTo(%s, %s)"})
	c.RegisterWidgetProp("minValue", PropSpec{SchemaExpr: "schema.PropMinValue", GoType: "float64", HostSetter: "SetFloat"})
	c.RegisterWidgetProp("maxValue", PropSpec{SchemaExpr: "schema.PropMaxValue", GoType: "float64", HostSetter: "SetFloat"})
	c.RegisterWidgetProp("step", PropSpec{SchemaExpr: "schema.PropStep", GoType: "float64", HostSetter: "SetFloat"})
	c.RegisterWidgetProp("showPercentage", PropSpec{SchemaExpr: "schema.PropShowPercentage", GoType: "bool", HostSetter: "SetBool"})
	c.RegisterWidgetProp("currentTab", PropSpec{SchemaExpr: "schema.PropCurrentTab", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("selectedIndex", PropSpec{SchemaExpr: "schema.PropSelectedIndex", GoType: "int", HostSetter: "SetInt"})
	c.RegisterWidgetProp("scrollX", PropSpec{SchemaExpr: "schema.PropScrollX", GoType: "int", HostSetter: "SetInt", TweenEmitFmt: "anim.ScrollXTo(%s, %s)"})
	c.RegisterWidgetProp("scrollY", PropSpec{SchemaExpr: "schema.PropScrollY", GoType: "int", HostSetter: "SetInt", TweenEmitFmt: "anim.ScrollYTo(%s, %s)"})
	c.RegisterWidgetProp("treeSpec", PropSpec{SchemaExpr: "schema.PropTreeSpec", GoType: "schema.TreeSpec", NotEqFmt: "!schema.EqualTreeSpec(%s, %s)", NeedsPkg: "schema"})

	// Standard Two-Way Models
	for _, m := range [][2]string{
		{"Text", "schema.ModelText"}, {"text", "schema.ModelText"},
		{"Pressed", "schema.ModelPressed"}, {"pressed", "schema.ModelPressed"},
		{"Value", "schema.ModelValue"}, {"value", "schema.ModelValue"},
		{"Folded", "schema.ModelFolded"}, {"folded", "schema.ModelFolded"},
		{"Tab", "schema.ModelTab"}, {"tab", "schema.ModelTab"},
		{"Selected", "schema.ModelSelected"}, {"selected", "schema.ModelSelected"},
		{"ScrollX", "schema.ModelScrollX"}, {"scrollX", "schema.ModelScrollX"},
		{"ScrollY", "schema.ModelScrollY"}, {"scrollY", "schema.ModelScrollY"},
	} {
		c.RegisterWidgetModel(m[0], m[1], "schema")
	}

	// Standard Events
	for _, ev := range []struct {
		name, expr, payload string
		action              bool
	}{
		{"Click", "schema.EvClick", "", true},
		{"click", "schema.EvClick", "", true},
		{"DoubleClick", "schema.EvDoubleClick", "", true},
		{"doubleClick", "schema.EvDoubleClick", "", true},
		{"RightClick", "schema.EvRightClick", "", true},
		{"rightClick", "schema.EvRightClick", "", true},
		{"PointerEnter", "schema.EvPointerEnter", "", true},
		{"PointerExit", "schema.EvPointerExit", "", true},
		{"Resized", "schema.EvResized", "", true},
		{"Toggle", "schema.EvToggle", "bool", false},
		{"toggle", "schema.EvToggle", "bool", false},
		{"FoldChange", "schema.EvFoldChange", "bool", false},
		{"FocusChange", "schema.EvFocusChange", "bool", false},
		{"ValueChange", "schema.EvValueChange", "float64", false},
		{"TextChange", "schema.EvTextChange", "string", false},
		{"Submit", "schema.EvTextSubmit", "string", false},
		{"TextSubmit", "schema.EvTextSubmit", "string", false},
		{"TabSelect", "schema.EvTabSelect", "int", false},
		{"ItemSelect", "schema.EvItemSelect", "int", false},
		{"ScrollX", "schema.EvScrollX", "int", false},
		{"ScrollY", "schema.EvScrollY", "int", false},
		{"KeyDown", "schema.EvKeyDown", "schema.KeyEvent", false},
		{"keyDown", "schema.EvKeyDown", "schema.KeyEvent", false},
		{"KeyUp", "schema.EvKeyUp", "schema.KeyEvent", false},
		{"keyUp", "schema.EvKeyUp", "schema.KeyEvent", false},
		{"MetaClick", "schema.EvMetaClick", "schema.MetaLinkEvent", false},
		{"TreeSelect", "schema.EvTreeSelect", "string", false},
		{"TreeCollapse", "schema.EvTreeCollapse", "schema.TreeCollapseEvent", false},
		{"TreeButton", "schema.EvTreeButton", "schema.TreeButtonEvent", false},
		{"PointerMove", "schema.EvPointerMove", "schema.PointerEvent", false},
		{"pointerMove", "schema.EvPointerMove", "schema.PointerEvent", false},
		{"Wheel", "schema.EvWheel", "schema.WheelEvent", false},
		{"wheel", "schema.EvWheel", "schema.WheelEvent", false},
	} {
		c.RegisterWidgetEvent(ev.name, EventSpec{SchemaExpr: ev.expr, IsAction: ev.action, PayloadType: ev.payload, NeedsPkg: "schema"})
	}

	// Standard Transition Presets
	c.RegisterTransition("fade", TransitionPresetSpec{EmitFmt: "anim.Fade(%s)", NeedsPkg: "anim"})
	c.RegisterTransition("scale", TransitionPresetSpec{EmitFmt: "anim.Scale(%s, 0.95)", NeedsPkg: "anim"})
	c.RegisterTransition("slide", TransitionPresetSpec{EmitFmt: "anim.Slide(%s, 0, 8)", NeedsPkg: "anim"})

	// Standard Design-System Color Tokens
	for _, tok := range defaultColorTokens {
		c.RegisterColorToken(tok[0], tok[1], "style")
	}

	registerDefaultStyleRules(c)
	return c
}

// InspectComponentSig extracts a ComponentSig (parameter map, generic type params,
// and static single/multi-root classification) from a parsed ComponentDecl.
func InspectComponentSig(c ComponentDecl, cat *Catalog) ComponentSig {
	if cat == nil {
		cat = DefaultCatalog()
	}
	pm := make(map[string]ParamDecl, len(c.Params))
	for _, p := range c.Params {
		pm[p.Name] = p
	}
	rk, delegate := classifyRootNodes(c.Body, cat)
	return ComponentSig{
		Name:            c.Name,
		TypeParamNames:  parseTypeArgIdentList(c.TypeArgs),
		Params:          pm,
		TypeImports:     defaultGXTypeImports(nil),
		RootKind:        rk,
		rootDelegateTag: delegate,
	}
}

func parseTypeArgIdentList(typeArgs string) []string {
	trimmed := strings.TrimSpace(typeArgs)
	if len(trimmed) < 2 || trimmed[0] != '[' || trimmed[len(trimmed)-1] != ']' {
		return nil
	}
	parts := splitTopLevel(trimmed[1:len(trimmed)-1], ',')
	var out []string
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func filterVisualRootNodes(nodes []Node) []Node {
	var out []Node
	for _, n := range nodes {
		if _, isLet := n.(*LetNode); isLet {
			continue
		}
		if el, ok := n.(*ElementNode); ok && el.Tag == "PortalTemplate" {
			continue
		}
		out = append(out, n)
	}
	return out
}

func classifyRootNodes(nodes []Node, cat *Catalog) (ComponentRootKind, string) {
	visual := filterVisualRootNodes(nodes)
	if len(visual) == 0 || len(visual) > 1 {
		return RootMultiFragment, ""
	}
	switch root := visual[0].(type) {
	case *ElementNode:
		if root.Tag == "slot" || root.Tag == "Portal" || root.Tag == "PortalOutlet" || root.Tag == "PortalTemplate" {
			return RootMultiFragment, ""
		}
		if _, isNative := cat.LookupWidget(root.Tag); isNative {
			return RootSingleWidget, ""
		}
		if !strings.Contains(root.Tag, ".") {
			return RootUnknown, root.Tag
		}
		return RootUnknown, ""
	case *ForNode, *IfNode, *SwitchNode, *KeyNode:
		// Control-flow directives mount dynamic 0..N sub-slots without a static
		// root host widget in ApplyExternalMods.
		return RootMultiFragment, ""
	default:
		return RootUnknown, ""
	}
}

func resolveTransitiveRootKinds(peers map[string]ComponentSig) {
	for pass := 0; pass < len(peers); pass++ {
		changed := false
		for name, sig := range peers {
			if sig.RootKind != RootUnknown || sig.rootDelegateTag == "" {
				continue
			}
			target, ok := peers[sig.rootDelegateTag]
			if !ok || target.RootKind == RootUnknown {
				continue
			}
			if target.RootKind == RootMultiFragment {
				sig.RootKind = RootMultiFragment
				peers[name] = sig
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}
