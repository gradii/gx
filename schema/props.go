package schema

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
)

// Standard Typed Property Descriptors.
var (
	// Common & Container properties
	PropCustomName     = runtime.RegisterStringProp("custom_name")
	PropThemeVariation = runtime.RegisterStringProp("theme_variation")
	PropTooltip        = runtime.RegisterStringProp("tooltip")
	PropModulate       = runtime.RegisterColorProp("modulate")
	PropGap            = runtime.RegisterIntProp("gap")
	PropAlign          = runtime.RegisterIntProp("align")
	PropColumns        = runtime.RegisterIntProp("columns")
	PropMargins        = runtime.RegisterInsetsProp("margins")
	PropSplitOffset    = runtime.RegisterIntProp("split_offset")
	PropFolded         = runtime.RegisterBoolProp("folded")
	PropTitle          = runtime.RegisterStringProp("title")
	PropRatio          = runtime.RegisterFloatProp("aspect_ratio")
	PropScrollX        = runtime.RegisterIntProp("scroll_x")
	PropScrollY        = runtime.RegisterIntProp("scroll_y")
	PropHScrollMode    = runtime.RegisterIntProp("h_scroll_mode")
	PropVScrollMode    = runtime.RegisterIntProp("v_scroll_mode")

	// Free-canvas 2D Control geometry properties
	PropPos      = runtime.RegisterVec2Prop("pos")
	PropSize     = runtime.RegisterVec2Prop("size")
	PropScale    = runtime.RegisterVec2Prop("scale")
	PropRotation = runtime.RegisterFloatProp("rotation")
	PropPivot    = runtime.RegisterVec2Prop("pivot")

	// Text & Media properties
	PropText            = runtime.RegisterStringProp("text")
	PropRichDoc         = runtime.RegisterCustomProp[richtext.Doc]("rich_doc", richtext.Equal)
	PropFitContent      = runtime.RegisterBoolProp("fit_content")
	PropScrollActive    = runtime.RegisterBoolProp("scroll_active")
	PropScrollFollowing = runtime.RegisterBoolProp("scroll_following")
	PropAutowrap        = runtime.RegisterBoolProp("autowrap")
	PropFontSize        = runtime.RegisterIntProp("font_size")
	PropFontColor       = runtime.RegisterColorProp("font_color")
	PropPlaceholder     = runtime.RegisterStringProp("placeholder")
	PropEditable        = runtime.RegisterBoolProp("editable")
	PropMaxLength       = runtime.RegisterIntProp("max_length")
	PropSecret          = runtime.RegisterBoolProp("secret")
	PropColor           = runtime.RegisterColorProp("color")
	PropTexture         = runtime.RegisterStringProp("texture")
	PropIcon            = runtime.RegisterStringProp("icon")
	PropPatchMargins    = runtime.RegisterInsetsProp("patch_margins")
	PropRegionRect      = runtime.RegisterCustomProp[style.Rect]("region_rect", style.EqRect)
	PropDrawCenter      = runtime.RegisterBoolProp("draw_center")
	PropAxisStretchH    = runtime.RegisterIntProp("axis_stretch_h")
	PropAxisStretchV    = runtime.RegisterIntProp("axis_stretch_v")
	PropStretchMode     = runtime.RegisterIntProp("stretch_mode")

	// Interactive, Focus, Accessibility & Value properties
	PropDisabled        = runtime.RegisterBoolProp("disabled")
	PropAutoFocus       = runtime.RegisterBoolProp("autofocus")
	PropAriaLabel       = runtime.RegisterStringProp("aria_label")
	PropAriaDescription = runtime.RegisterStringProp("aria_description")
	PropAriaLive        = runtime.RegisterStringProp("aria_live")
	PropToggleMode      = runtime.RegisterBoolProp("toggle_mode")
	PropPressed         = runtime.RegisterBoolProp("pressed")
	PropFlat            = runtime.RegisterBoolProp("flat")
	PropExpandIcon      = runtime.RegisterBoolProp("expand_icon")
	PropButtonGroup     = runtime.RegisterStringProp("button_group")
	PropURI             = runtime.RegisterStringProp("uri")
	PropValue           = runtime.RegisterFloatProp("value")
	PropMinValue        = runtime.RegisterFloatProp("min_value")
	PropMaxValue        = runtime.RegisterFloatProp("max_value")
	PropStep            = runtime.RegisterFloatProp("step")
	PropShowPercentage  = runtime.RegisterBoolProp("show_percentage")
	PropTabs            = runtime.RegisterCustomProp[[]string]("tabs", EqualStrings)
	PropCurrentTab      = runtime.RegisterIntProp("current_tab")
	PropOptions         = runtime.RegisterCustomProp[[]string]("options", EqualStrings)
	PropSelectedIndex   = runtime.RegisterIntProp("selected_index")
	PropItems           = runtime.RegisterCustomProp[[]ListItem]("items", EqualListItems)
	PropTreeSpec        = runtime.RegisterCustomProp[TreeSpec]("tree_spec", EqualTreeSpec)
)
