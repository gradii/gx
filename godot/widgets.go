package godot

import (
	"sync"
	"sync/atomic"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"graphics.gd/classdb/AspectRatioContainer"
	"graphics.gd/classdb/Button"
	"graphics.gd/classdb/CenterContainer"
	"graphics.gd/classdb/CheckBox"
	"graphics.gd/classdb/CheckButton"
	"graphics.gd/classdb/ColorRect"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/FoldableContainer"
	"graphics.gd/classdb/GridContainer"
	"graphics.gd/classdb/HBoxContainer"
	"graphics.gd/classdb/HFlowContainer"
	"graphics.gd/classdb/HSeparator"
	"graphics.gd/classdb/HSlider"
	"graphics.gd/classdb/HSplitContainer"
	"graphics.gd/classdb/ItemList"
	"graphics.gd/classdb/Label"
	"graphics.gd/classdb/LineEdit"
	"graphics.gd/classdb/LinkButton"
	"graphics.gd/classdb/MarginContainer"
	"graphics.gd/classdb/NinePatchRect"
	"graphics.gd/classdb/Node"
	"graphics.gd/classdb/OptionButton"
	"graphics.gd/classdb/PanelContainer"
	"graphics.gd/classdb/ProgressBar"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/ScrollContainer"
	"graphics.gd/classdb/SpinBox"
	"graphics.gd/classdb/TabBar"
	"graphics.gd/classdb/TabContainer"
	"graphics.gd/classdb/TextEdit"
	"graphics.gd/classdb/TextureButton"
	"graphics.gd/classdb/TextureProgressBar"
	"graphics.gd/classdb/TextureRect"
	"graphics.gd/classdb/Tree"
	"graphics.gd/classdb/VBoxContainer"
	"graphics.gd/classdb/VSeparator"
	"graphics.gd/classdb/VSlider"
	"graphics.gd/classdb/VSplitContainer"
	"graphics.gd/variant/Object"
)

// WidgetFactory constructs a native or custom Godot 4.7 Node/Control for a WidgetDesc.
type WidgetFactory func() Node.Instance

var (
	widgetMu    sync.Mutex
	widgetTable atomic.Pointer[[]WidgetFactory]

	customMu       sync.RWMutex
	customRegistry = make(map[runtime.WidgetID]CustomWidgetFactory)
)

// RegisterWidgetFactory registers or overrides the Godot node constructor for w so
// external open-source packages can mount custom Godot Controls without modifying gx/godot.
func RegisterWidgetFactory(w runtime.WidgetDesc, fn WidgetFactory) {
	if w.ID == 0 || fn == nil {
		return
	}
	widgetMu.Lock()
	defer widgetMu.Unlock()

	var cur []WidgetFactory
	if p := widgetTable.Load(); p != nil {
		cur = *p
	}
	need := int(w.ID) + 1
	if need < len(cur) {
		need = len(cur)
	}
	next := make([]WidgetFactory, need)
	copy(next, cur)
	next[w.ID] = fn
	widgetTable.Store(&next)
}

func lookupWidgetFactory(id runtime.WidgetID) WidgetFactory {
	p := widgetTable.Load()
	if p == nil {
		return nil
	}
	tbl := *p
	if int(id) >= len(tbl) {
		return nil
	}
	return tbl[id]
}

// CustomWidgetInstance wraps a custom Godot Control registered via DefineControl
// (such as a custom _Draw sparkline, shader canvas, or 3D SubViewport preview).
type CustomWidgetInstance struct {
	Node         Node.Instance
	SetCustom    func(prop runtime.PropID, val any)
	BindCustomEv func(ev runtime.EventID, handler any)
	Destroy      func()
}

// CustomWidgetFactory instantiates a CustomWidgetInstance for a registered WidgetDesc.
type CustomWidgetFactory func() CustomWidgetInstance

// DefineControl registers a custom Godot Control factory into gx/runtime's open widget
// registry alongside per-instance property/event/destroy hooks.
func DefineControl(name string, baseTheme runtime.BaseThemeKind, factory CustomWidgetFactory) runtime.WidgetDesc {
	desc := runtime.RegisterWidget(name, baseTheme)
	if factory != nil {
		customMu.Lock()
		customRegistry[desc.ID] = factory
		customMu.Unlock()
	}
	return desc
}

func (h *Host) instantiateWidget(desc runtime.WidgetDesc) (Node.Instance, Control.Instance, CustomWidgetInstance) {
	if fn := lookupWidgetFactory(desc.ID); fn != nil {
		node := fn()
		ctrl, _ := Object.As[Control.Instance](node)
		return node, ctrl, CustomWidgetInstance{}
	}
	customMu.RLock()
	cf := customRegistry[desc.ID]
	customMu.RUnlock()
	if cf != nil {
		ci := cf()
		ctrl, _ := Object.As[Control.Instance](ci.Node)
		return ci.Node, ctrl, ci
	}
	n := Control.New()
	return n.AsNode(), n, CustomWidgetInstance{}
}

func newPassthroughLayout(c Control.Instance) Node.Instance {
	c.SetMouseFilter(Control.MouseFilterIgnore)
	return c.AsNode()
}

func init() {
	// Pure non-visual Layout Containers default to MouseFilterIgnore so empty gaps and
	// stacked sibling wrappers inside PanelContainer/Portal overlays never swallow pointer
	// events meant for siblings behind them or underlying 2D/3D worlds. Binding pointer
	// events (@Click, @PointerEnter, @PointerMove, @Wheel) or a non-empty tooltip
	// automatically upgrades MouseFilterIgnore -> MouseFilterPass unless mouseFilter was
	// explicitly set.
	RegisterWidgetFactory(schema.VBox, func() Node.Instance { return newPassthroughLayout(VBoxContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.HBox, func() Node.Instance { return newPassthroughLayout(HBoxContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.Flow, func() Node.Instance { return newPassthroughLayout(HFlowContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.Grid, func() Node.Instance { return newPassthroughLayout(GridContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.Margin, func() Node.Instance { return newPassthroughLayout(MarginContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.Center, func() Node.Instance { return newPassthroughLayout(CenterContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.Panel, func() Node.Instance { return PanelContainer.New().AsNode() })
	RegisterWidgetFactory(schema.Scroll, func() Node.Instance { return ScrollContainer.New().AsNode() })
	RegisterWidgetFactory(schema.HSplit, func() Node.Instance { return HSplitContainer.New().AsNode() })
	RegisterWidgetFactory(schema.VSplit, func() Node.Instance { return VSplitContainer.New().AsNode() })
	RegisterWidgetFactory(schema.Foldable, func() Node.Instance { return FoldableContainer.New().AsNode() })
	RegisterWidgetFactory(schema.AspectRatio, func() Node.Instance { return newPassthroughLayout(AspectRatioContainer.New().AsControl()) })
	RegisterWidgetFactory(schema.Control, func() Node.Instance { return newPassthroughLayout(Control.New()) })

	// Display & Separators
	RegisterWidgetFactory(schema.Label, func() Node.Instance { return Label.New().AsNode() })
	RegisterWidgetFactory(schema.RichText, func() Node.Instance {
		n := RichTextLabel.New()
		n.SetBbcodeEnabled(false)
		return n.AsNode()
	})
	RegisterWidgetFactory(schema.TextureRect, func() Node.Instance { return TextureRect.New().AsNode() })
	RegisterWidgetFactory(schema.NinePatchRect, func() Node.Instance { return NinePatchRect.New().AsNode() })
	RegisterWidgetFactory(schema.ColorRect, func() Node.Instance { return ColorRect.New().AsNode() })
	RegisterWidgetFactory(schema.HSeparator, func() Node.Instance { return HSeparator.New().AsNode() })
	RegisterWidgetFactory(schema.VSeparator, func() Node.Instance { return VSeparator.New().AsNode() })
	RegisterWidgetFactory(schema.ProgressBar, func() Node.Instance { return ProgressBar.New().AsNode() })
	RegisterWidgetFactory(schema.TextureProgressBar, func() Node.Instance { return TextureProgressBar.New().AsNode() })

	// Interactive & Structured Controls
	RegisterWidgetFactory(schema.Button, func() Node.Instance { return Button.New().AsNode() })
	RegisterWidgetFactory(schema.TextureButton, func() Node.Instance { return TextureButton.New().AsNode() })
	RegisterWidgetFactory(schema.LinkButton, func() Node.Instance { return LinkButton.New().AsNode() })
	RegisterWidgetFactory(schema.CheckBox, func() Node.Instance { return CheckBox.New().AsNode() })
	RegisterWidgetFactory(schema.CheckButton, func() Node.Instance { return CheckButton.New().AsNode() })
	RegisterWidgetFactory(schema.TabBar, func() Node.Instance { return TabBar.New().AsNode() })
	RegisterWidgetFactory(schema.TabContainer, func() Node.Instance { return TabContainer.New().AsNode() })
	RegisterWidgetFactory(schema.SpinBox, func() Node.Instance { return SpinBox.New().AsNode() })
	RegisterWidgetFactory(schema.HSlider, func() Node.Instance { return HSlider.New().AsNode() })
	RegisterWidgetFactory(schema.VSlider, func() Node.Instance { return VSlider.New().AsNode() })
	RegisterWidgetFactory(schema.LineEdit, func() Node.Instance { return LineEdit.New().AsNode() })
	RegisterWidgetFactory(schema.TextEdit, func() Node.Instance { return TextEdit.New().AsNode() })
	RegisterWidgetFactory(schema.OptionButton, func() Node.Instance {
		n := OptionButton.New()
		n.SetFitToLongestItem(false)
		return n.AsNode()
	})
	RegisterWidgetFactory(schema.Tree, func() Node.Instance { return Tree.New().AsNode() })
	RegisterWidgetFactory(schema.ItemList, func() Node.Instance { return ItemList.New().AsNode() })
}
