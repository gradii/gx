package ui

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

// --- 1:1 Native Godot 4 Shorthand Widget Constructors ---

func VBox(children ...runtime.View) Elem { return NewElem(schema.VBox, children...) }
func HBox(children ...runtime.View) Elem { return NewElem(schema.HBox, children...) }
func Flow(children ...runtime.View) Elem { return NewElem(schema.Flow, children...) }
func Grid(cols int, children ...runtime.View) Elem {
	return NewElem(schema.Grid, children...).Columns(cols)
}
func Margin(in style.Insets, children ...runtime.View) Elem {
	return NewElem(schema.Margin, children...).Margins(in)
}
func Center(children ...runtime.View) Elem   { return NewElem(schema.Center, children...) }
func Panel(children ...runtime.View) Elem    { return NewElem(schema.Panel, children...) }
func Scroll(child ...runtime.View) Elem      { return NewElem(schema.Scroll, child...) }
func HSplit(first, second runtime.View) Elem { return NewElem(schema.HSplit, first, second) }
func VSplit(first, second runtime.View) Elem { return NewElem(schema.VSplit, first, second) }
func Foldable(title string, children ...runtime.View) Elem {
	return NewElem(schema.Foldable, children...).Title(title)
}
func AspectRatio(ratio float64, child ...runtime.View) Elem {
	return Set(NewElem(schema.AspectRatio, child...), schema.PropRatio, ratio)
}
func Control(children ...runtime.View) Elem { return NewElem(schema.Control, children...) }
func Spacer() Elem                          { return Control().ExpandBoth().MouseFilter(style.MouseIgnore) }

func Label(text ...string) Elem {
	e := NewElem(schema.Label)
	if len(text) > 0 {
		e = e.Text(text[0])
	}
	return e
}

func RichText(doc ...richtext.Doc) Elem {
	e := NewElem(schema.RichText).FitContent(true).ScrollActive(false)
	if len(doc) > 0 {
		e = e.Doc(doc[0])
	}
	return e
}

func TextureRect(tex ...string) Elem {
	e := NewElem(schema.TextureRect)
	if len(tex) > 0 {
		e = e.Texture(tex[0])
	}
	return e
}

func NinePatchRect(tex string, patch style.Insets) Elem {
	return Set(NewElem(schema.NinePatchRect).Texture(tex), schema.PropPatchMargins, patch)
}

func ColorRect(col style.RGBA) Elem { return NewElem(schema.ColorRect).Color(col) }
func HSeparator() Elem              { return NewElem(schema.HSeparator) }
func VSeparator() Elem              { return NewElem(schema.VSeparator) }
func ProgressBar() Elem             { return NewElem(schema.ProgressBar) }
func TextureProgressBar() Elem      { return NewElem(schema.TextureProgressBar) }

func Button(label ...string) Elem {
	e := NewElem(schema.Button)
	if len(label) > 0 {
		e = e.Text(label[0])
	}
	return e
}

func TextureButton() Elem          { return NewElem(schema.TextureButton) }
func LinkButton(label string) Elem { return NewElem(schema.LinkButton).Text(label) }

func CheckBox(label ...string) Elem {
	e := NewElem(schema.CheckBox)
	if len(label) > 0 {
		e = e.Text(label[0])
	}
	return e
}

func CheckButton(label ...string) Elem {
	e := NewElem(schema.CheckButton)
	if len(label) > 0 {
		e = e.Text(label[0])
	}
	return e
}

func TabBar() Elem                               { return NewElem(schema.TabBar) }
func TabContainer(children ...runtime.View) Elem { return NewElem(schema.TabContainer, children...) }
func SpinBox() Elem                              { return NewElem(schema.SpinBox) }
func HSlider() Elem                              { return NewElem(schema.HSlider) }
func VSlider() Elem                              { return NewElem(schema.VSlider) }
func LineEdit() Elem                             { return NewElem(schema.LineEdit) }
func TextEdit() Elem                             { return NewElem(schema.TextEdit) }
func OptionButton() Elem                         { return NewElem(schema.OptionButton) }
func Tree() Elem                                 { return NewElem(schema.Tree) }
func ItemList() Elem                             { return NewElem(schema.ItemList) }
