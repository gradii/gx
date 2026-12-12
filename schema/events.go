package schema

import "github.com/gradii/gx/runtime"

// Standard Event Descriptors.
var (
	EvClick        = runtime.RegisterActionEvent("click")
	EvDoubleClick  = runtime.RegisterActionEvent("double_click")
	EvRightClick   = runtime.RegisterActionEvent("right_click")
	EvPointerEnter = runtime.RegisterActionEvent("pointer_enter")
	EvPointerExit  = runtime.RegisterActionEvent("pointer_exit")
	EvResized      = runtime.RegisterActionEvent("resized")

	EvToggle       = runtime.RegisterEvent[bool]("toggle")
	EvFoldChange   = runtime.RegisterEvent[bool]("fold_change")
	EvFocusChange  = runtime.RegisterEvent[bool]("focus_change")
	EvValueChange  = runtime.RegisterEvent[float64]("value_change")
	EvTextChange   = runtime.RegisterEvent[string]("text_change")
	EvTextSubmit   = runtime.RegisterEvent[string]("text_submit")
	EvTabSelect    = runtime.RegisterEvent[int]("tab_select")
	EvItemSelect   = runtime.RegisterEvent[int]("item_select")
	EvScrollX      = runtime.RegisterEvent[int]("scroll_x_change")
	EvScrollY      = runtime.RegisterEvent[int]("scroll_y_change")
	EvKeyDown      = runtime.RegisterEvent[KeyEvent]("key_down")
	EvKeyUp        = runtime.RegisterEvent[KeyEvent]("key_up")
	EvMetaClick    = runtime.RegisterEvent[MetaLinkEvent]("meta_click")
	EvTreeSelect   = runtime.RegisterEvent[string]("tree_select")
	EvTreeCollapse = runtime.RegisterEvent[TreeCollapseEvent]("tree_collapse")
	EvTreeButton   = runtime.RegisterEvent[TreeButtonEvent]("tree_button")
	EvPointerMove  = runtime.RegisterEvent[PointerEvent]("pointer_move")
	EvWheel        = runtime.RegisterEvent[WheelEvent]("wheel")
)

// Two-Way Controlled/Uncontrolled Model Descriptors.
var (
	ModelText     = runtime.RegisterModelProp("model:text", PropText, EvTextChange, true /* CJK IME guard! */)
	ModelPressed  = runtime.RegisterModelProp("model:pressed", PropPressed, EvToggle, false)
	ModelValue    = runtime.RegisterModelProp("model:value", PropValue, EvValueChange, false)
	ModelFolded   = runtime.RegisterModelProp("model:folded", PropFolded, EvFoldChange, false)
	ModelTab      = runtime.RegisterModelProp("model:tab", PropCurrentTab, EvTabSelect, false)
	ModelSelected = runtime.RegisterModelProp("model:selected", PropSelectedIndex, EvItemSelect, false)
	ModelScrollX  = runtime.RegisterModelProp("model:scroll_x", PropScrollX, EvScrollX, false)
	ModelScrollY  = runtime.RegisterModelProp("model:scroll_y", PropScrollY, EvScrollY, false)
)

func init() {
	runtime.FocusBlurEventID = EvFocusChange.ID
	runtime.ResizedEventID = EvResized.ID
	runtime.TooltipPropID = PropTooltip.ID
}
