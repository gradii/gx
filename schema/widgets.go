package schema

import "github.com/gradii/gx/runtime"

// Standard 1:1 Native Godot 4 Widget Descriptors.
var (
	// Layout Containers
	VBox        = runtime.RegisterWidget("VBox", runtime.BaseControl)
	HBox        = runtime.RegisterWidget("HBox", runtime.BaseControl)
	Flow        = runtime.RegisterWidget("Flow", runtime.BaseControl)
	Grid        = runtime.RegisterWidget("Grid", runtime.BaseControl)
	Margin      = runtime.RegisterWidget("Margin", runtime.BaseControl)
	Center      = runtime.RegisterWidget("Center", runtime.BaseControl)
	Panel       = runtime.RegisterWidget("Panel", runtime.BasePanel)
	Scroll      = runtime.RegisterWidget("Scroll", runtime.BaseScroll)
	HSplit      = runtime.RegisterWidget("HSplit", runtime.BaseSplit)
	VSplit      = runtime.RegisterWidget("VSplit", runtime.BaseSplit)
	Foldable    = runtime.RegisterWidget("Foldable", runtime.BaseFoldable)
	AspectRatio = runtime.RegisterWidget("AspectRatio", runtime.BaseControl)
	Control     = runtime.RegisterWidget("Control", runtime.BaseControl)

	// Display & Separators
	Label              = runtime.RegisterWidget("Label", runtime.BaseLabel)
	RichText           = runtime.RegisterWidget("RichText", runtime.BaseRichText)
	TextureRect        = runtime.RegisterWidget("TextureRect", runtime.BaseControl)
	NinePatchRect      = runtime.RegisterWidget("NinePatchRect", runtime.BaseControl)
	ColorRect          = runtime.RegisterWidget("ColorRect", runtime.BaseControl)
	HSeparator         = runtime.RegisterWidget("HSeparator", runtime.BaseSeparator)
	VSeparator         = runtime.RegisterWidget("VSeparator", runtime.BaseSeparator)
	ProgressBar        = runtime.RegisterWidget("ProgressBar", runtime.BaseProgressBar)
	TextureProgressBar = runtime.RegisterWidget("TextureProgressBar", runtime.BaseProgressBar)

	// Interactive & Structured Controls
	Button        = runtime.RegisterWidget("Button", runtime.BaseButton)
	TextureButton = runtime.RegisterWidget("TextureButton", runtime.BaseButton)
	LinkButton    = runtime.RegisterWidget("LinkButton", runtime.BaseButton)
	CheckBox      = runtime.RegisterWidget("CheckBox", runtime.BaseCheckBox)
	CheckButton   = runtime.RegisterWidget("CheckButton", runtime.BaseCheckButton)
	TabBar        = runtime.RegisterWidget("TabBar", runtime.BaseTabBar)
	TabContainer  = runtime.RegisterWidget("TabContainer", runtime.BaseTabContainer)
	SpinBox       = runtime.RegisterWidget("SpinBox", runtime.BaseSpinBox)
	HSlider       = runtime.RegisterWidget("HSlider", runtime.BaseSlider)
	VSlider       = runtime.RegisterWidget("VSlider", runtime.BaseSlider)
	LineEdit      = runtime.RegisterWidget("LineEdit", runtime.BaseLineEdit)
	TextEdit      = runtime.RegisterWidget("TextEdit", runtime.BaseTextEdit)
	OptionButton  = runtime.RegisterWidget("OptionButton", runtime.BaseOptionButton)
	Tree          = runtime.RegisterWidget("Tree", runtime.BaseTree)
	ItemList      = runtime.RegisterWidget("ItemList", runtime.BaseItemList)
)
