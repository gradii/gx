// Package schema defines the canonical 1:1 Godot 4 native widget, property,
// two-way model, and event descriptors built atop gx/rt's open registry.
package schema

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/rt"
	"github.com/gradii/gx/style"
	"github.com/gradii/signals"
)

// ThemeToken is the standard hierarchical DI token holding a reactive design-token
// signal (defaulting to a standalone DarkTokens signal when no root Env overrides it).
var ThemeToken = rt.NewTokenWithDefault[rt.Getter[style.Tokens]]("gx.Theme", func() rt.Getter[style.Tokens] {
	return rt.V(style.DarkTokens())
})

// NewThemeSignal creates a writable root *signals.Signal[style.Tokens] for hot-swapping themes.
func NewThemeSignal(srt *signals.Runtime, initial style.Tokens) *signals.Signal[style.Tokens] {
	return srt.NewSignal(initial, signals.SignalOptions[style.Tokens]{DebugName: "gx.ThemeSignal"})
}

// --- 1:1 Native Godot 4 Widget Descriptors ---

var (
	// Layout Containers
	VBox        = rt.RegisterWidget("VBox", rt.BaseControl)
	HBox        = rt.RegisterWidget("HBox", rt.BaseControl)
	Flow        = rt.RegisterWidget("Flow", rt.BaseControl)
	Grid        = rt.RegisterWidget("Grid", rt.BaseControl)
	Margin      = rt.RegisterWidget("Margin", rt.BaseControl)
	Center      = rt.RegisterWidget("Center", rt.BaseControl)
	Panel       = rt.RegisterWidget("Panel", rt.BasePanel)
	Scroll      = rt.RegisterWidget("Scroll", rt.BaseScroll)
	HSplit      = rt.RegisterWidget("HSplit", rt.BaseSplit)
	VSplit      = rt.RegisterWidget("VSplit", rt.BaseSplit)
	Foldable    = rt.RegisterWidget("Foldable", rt.BaseFoldable)
	AspectRatio = rt.RegisterWidget("AspectRatio", rt.BaseControl)
	Control     = rt.RegisterWidget("Control", rt.BaseControl)

	// Display & Separators
	Label              = rt.RegisterWidget("Label", rt.BaseLabel)
	RichText           = rt.RegisterWidget("RichText", rt.BaseRichText)
	TextureRect        = rt.RegisterWidget("TextureRect", rt.BaseControl)
	NinePatchRect      = rt.RegisterWidget("NinePatchRect", rt.BaseControl)
	ColorRect          = rt.RegisterWidget("ColorRect", rt.BaseControl)
	HSeparator         = rt.RegisterWidget("HSeparator", rt.BaseSeparator)
	VSeparator         = rt.RegisterWidget("VSeparator", rt.BaseSeparator)
	ProgressBar        = rt.RegisterWidget("ProgressBar", rt.BaseProgressBar)
	TextureProgressBar = rt.RegisterWidget("TextureProgressBar", rt.BaseProgressBar)

	// Interactive & Structured Controls
	Button        = rt.RegisterWidget("Button", rt.BaseButton)
	TextureButton = rt.RegisterWidget("TextureButton", rt.BaseButton)
	LinkButton    = rt.RegisterWidget("LinkButton", rt.BaseButton)
	CheckBox      = rt.RegisterWidget("CheckBox", rt.BaseCheckBox)
	CheckButton   = rt.RegisterWidget("CheckButton", rt.BaseCheckButton)
	TabBar        = rt.RegisterWidget("TabBar", rt.BaseTabBar)
	TabContainer  = rt.RegisterWidget("TabContainer", rt.BaseTabContainer)
	SpinBox       = rt.RegisterWidget("SpinBox", rt.BaseSpinBox)
	HSlider       = rt.RegisterWidget("HSlider", rt.BaseSlider)
	VSlider       = rt.RegisterWidget("VSlider", rt.BaseSlider)
	LineEdit      = rt.RegisterWidget("LineEdit", rt.BaseLineEdit)
	TextEdit      = rt.RegisterWidget("TextEdit", rt.BaseTextEdit)
	OptionButton  = rt.RegisterWidget("OptionButton", rt.BaseOptionButton)
	Tree          = rt.RegisterWidget("Tree", rt.BaseTree)
	ItemList      = rt.RegisterWidget("ItemList", rt.BaseItemList)
)

// --- Structured Data Types for Native Multi-Row Controls ---

type ListItem struct {
	ID       string
	Text     string
	Icon     string
	Tooltip  string
	Disabled bool
}

func EqualListItems(a, b []ListItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func EqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type TreeColumn struct {
	Title    string
	Expand   bool
	MinWidth int
}

type TreeButton struct {
	ID       int
	Icon     string
	Tooltip  string
	Disabled bool
}

type TreeRow struct {
	Key        string
	Cells      []string
	Icon       string
	Tooltip    string
	Collapsed  bool
	Selectable bool
	Buttons    []TreeButton
	Children   []TreeRow
}

type TreeSpec struct {
	Columns             []TreeColumn
	HideRoot            bool
	ColumnTitlesVisible bool
	SelectedKey         string
	Rows                []TreeRow
}

func EqualTreeSpec(a, b TreeSpec) bool {
	if a.HideRoot != b.HideRoot ||
		a.ColumnTitlesVisible != b.ColumnTitlesVisible ||
		a.SelectedKey != b.SelectedKey ||
		len(a.Columns) != len(b.Columns) ||
		len(a.Rows) != len(b.Rows) {
		return false
	}
	for i := range a.Columns {
		if a.Columns[i] != b.Columns[i] {
			return false
		}
	}
	return equalTreeRows(a.Rows, b.Rows)
}

func equalTreeRows(a, b []TreeRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ra, rb := &a[i], &b[i]
		if ra.Key != rb.Key ||
			ra.Icon != rb.Icon ||
			ra.Tooltip != rb.Tooltip ||
			ra.Collapsed != rb.Collapsed ||
			ra.Selectable != rb.Selectable ||
			len(ra.Cells) != len(rb.Cells) ||
			len(ra.Buttons) != len(rb.Buttons) {
			return false
		}
		for j := range ra.Cells {
			if ra.Cells[j] != rb.Cells[j] {
				return false
			}
		}
		for j := range ra.Buttons {
			if ra.Buttons[j] != rb.Buttons[j] {
				return false
			}
		}
		if !equalTreeRows(ra.Children, rb.Children) {
			return false
		}
	}
	return true
}

// KeyEvent carries keyboard press details.
type KeyEvent struct {
	Key   string // "Escape", "Enter", "ArrowUp", "ArrowDown", "Home", "End", "Tab", ...
	Shift bool
	Ctrl  bool
	Alt   bool
	Meta  bool
}

// MetaLinkEvent carries clicked/hovered richtext.Link payloads.
type MetaLinkEvent struct {
	Kind    string
	Payload string
}

// TreeCollapseEvent carries a native Tree row collapse toggle.
type TreeCollapseEvent struct {
	Key       string
	Collapsed bool
}

// TreeButtonEvent carries an inline Tree row action button click.
type TreeButtonEvent struct {
	Key      string
	Column   int
	ButtonID int
}

// --- Standard Property Descriptors ---

var (
	// Common & Container properties
	PropCustomName     = rt.RegisterStringProp("custom_name")
	PropThemeVariation = rt.RegisterStringProp("theme_variation")
	PropTooltip        = rt.RegisterStringProp("tooltip")
	PropModulate       = rt.RegisterColorProp("modulate")
	PropGap            = rt.RegisterIntProp("gap")
	PropAlign          = rt.RegisterIntProp("align")
	PropColumns        = rt.RegisterIntProp("columns")
	PropMargins        = rt.RegisterInsetsProp("margins")
	PropSplitOffset    = rt.RegisterIntProp("split_offset")
	PropFolded         = rt.RegisterBoolProp("folded")
	PropTitle          = rt.RegisterStringProp("title")
	PropRatio          = rt.RegisterFloatProp("aspect_ratio")
	PropScrollX        = rt.RegisterIntProp("scroll_x")
	PropScrollY        = rt.RegisterIntProp("scroll_y")
	PropHScrollMode    = rt.RegisterIntProp("h_scroll_mode")
	PropVScrollMode    = rt.RegisterIntProp("v_scroll_mode")

	// Text & Media properties
	PropText            = rt.RegisterStringProp("text")
	PropRichDoc         = rt.RegisterCustomProp[richtext.Doc]("rich_doc", richtext.Equal)
	PropFitContent      = rt.RegisterBoolProp("fit_content")
	PropScrollActive    = rt.RegisterBoolProp("scroll_active")
	PropScrollFollowing = rt.RegisterBoolProp("scroll_following")
	PropAutowrap        = rt.RegisterBoolProp("autowrap")
	PropFontSize        = rt.RegisterIntProp("font_size")
	PropFontColor       = rt.RegisterColorProp("font_color")
	PropPlaceholder     = rt.RegisterStringProp("placeholder")
	PropEditable        = rt.RegisterBoolProp("editable")
	PropMaxLength       = rt.RegisterIntProp("max_length")
	PropSecret          = rt.RegisterBoolProp("secret")
	PropColor           = rt.RegisterColorProp("color")
	PropTexture         = rt.RegisterStringProp("texture")
	PropIcon            = rt.RegisterStringProp("icon")
	PropPatchMargins    = rt.RegisterInsetsProp("patch_margins")
	PropStretchMode     = rt.RegisterIntProp("stretch_mode")

	// Interactive & Value properties
	PropDisabled       = rt.RegisterBoolProp("disabled")
	PropToggleMode     = rt.RegisterBoolProp("toggle_mode")
	PropPressed        = rt.RegisterBoolProp("pressed")
	PropFlat           = rt.RegisterBoolProp("flat")
	PropExpandIcon     = rt.RegisterBoolProp("expand_icon")
	PropButtonGroup    = rt.RegisterStringProp("button_group")
	PropURI            = rt.RegisterStringProp("uri")
	PropValue          = rt.RegisterFloatProp("value")
	PropMinValue       = rt.RegisterFloatProp("min_value")
	PropMaxValue       = rt.RegisterFloatProp("max_value")
	PropStep           = rt.RegisterFloatProp("step")
	PropShowPercentage = rt.RegisterBoolProp("show_percentage")
	PropTabs           = rt.RegisterCustomProp[[]string]("tabs", EqualStrings)
	PropCurrentTab     = rt.RegisterIntProp("current_tab")
	PropOptions        = rt.RegisterCustomProp[[]string]("options", EqualStrings)
	PropSelectedIndex  = rt.RegisterIntProp("selected_index")
	PropItems          = rt.RegisterCustomProp[[]ListItem]("items", EqualListItems)
	PropTreeSpec       = rt.RegisterCustomProp[TreeSpec]("tree_spec", EqualTreeSpec)
)

// --- Standard Event Descriptors ---

var (
	EvClick        = rt.RegisterActionEvent("click")
	EvDoubleClick  = rt.RegisterActionEvent("double_click")
	EvRightClick   = rt.RegisterActionEvent("right_click")
	EvPointerEnter = rt.RegisterActionEvent("pointer_enter")
	EvPointerExit  = rt.RegisterActionEvent("pointer_exit")
	EvResized      = rt.RegisterActionEvent("resized")

	EvToggle       = rt.RegisterEvent[bool]("toggle")
	EvFoldChange   = rt.RegisterEvent[bool]("fold_change")
	EvFocusChange  = rt.RegisterEvent[bool]("focus_change")
	EvValueChange  = rt.RegisterEvent[float64]("value_change")
	EvTextChange   = rt.RegisterEvent[string]("text_change")
	EvTextSubmit   = rt.RegisterEvent[string]("text_submit")
	EvTabSelect    = rt.RegisterEvent[int]("tab_select")
	EvItemSelect   = rt.RegisterEvent[int]("item_select")
	EvScrollX      = rt.RegisterEvent[int]("scroll_x_change")
	EvScrollY      = rt.RegisterEvent[int]("scroll_y_change")
	EvKeyDown      = rt.RegisterEvent[KeyEvent]("key_down")
	EvMetaClick    = rt.RegisterEvent[MetaLinkEvent]("meta_click")
	EvTreeSelect   = rt.RegisterEvent[string]("tree_select")
	EvTreeCollapse = rt.RegisterEvent[TreeCollapseEvent]("tree_collapse")
	EvTreeButton   = rt.RegisterEvent[TreeButtonEvent]("tree_button")
)

func init() {
	rt.FocusBlurEventID = EvFocusChange.ID
}

// --- Two-Way Controlled/Uncontrolled Model Descriptors ---

var (
	ModelText     = rt.RegisterModelProp("model:text", PropText, EvTextChange, true /* CJK IME guard! */)
	ModelPressed  = rt.RegisterModelProp("model:pressed", PropPressed, EvToggle, false)
	ModelValue    = rt.RegisterModelProp("model:value", PropValue, EvValueChange, false)
	ModelFolded   = rt.RegisterModelProp("model:folded", PropFolded, EvFoldChange, false)
	ModelTab      = rt.RegisterModelProp("model:tab", PropCurrentTab, EvTabSelect, false)
	ModelSelected = rt.RegisterModelProp("model:selected", PropSelectedIndex, EvItemSelect, false)
	ModelScrollX  = rt.RegisterModelProp("model:scroll_x", PropScrollX, EvScrollX, false)
	ModelScrollY  = rt.RegisterModelProp("model:scroll_y", PropScrollY, EvScrollY, false)
)
