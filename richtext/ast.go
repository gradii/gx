// Package richtext defines an injection-proof, strongly-typed multi-node
// rich-text AST (modeled on go/ast and Goldmark) rendered via balanced host
// stack APIs and enforced by a configurable SanitizePolicy.
package richtext

import (
	"strings"

	"github.com/gradii/gx/style"
)

// NodeKind discriminates concrete AST node types for bitmask policies and fast checks.
type NodeKind uint8

const (
	KindText NodeKind = iota
	KindBreak
	KindRule
	KindStyle
	KindColor
	KindBgColor
	KindFontSize
	KindLink
	KindHint
	KindIcon
	KindImage
	KindParagraph
	KindHeading
	KindList
	KindTable
)

// NodeMask is a bitmask of permitted NodeKinds in a SanitizePolicy.
type NodeMask uint32

func MaskOf(kinds ...NodeKind) NodeMask {
	var m NodeMask
	for _, k := range kinds {
		m |= 1 << k
	}
	return m
}

func (m NodeMask) Has(k NodeKind) bool { return (m & (1 << k)) != 0 }

const (
	MaskPlain     NodeMask = (1 << KindText) | (1 << KindBreak)
	MaskSafeBasic NodeMask = MaskPlain | (1 << KindStyle) | (1 << KindColor) |
		(1 << KindFontSize) | (1 << KindLink) | (1 << KindHint)
	MaskAll NodeMask = 0xFFFFFFFF
)

// TextStyle identifies inline typographic emphasis on a StyleNode.
type TextStyle uint8

const (
	StyleBold TextStyle = iota
	StyleItalic
	StyleUnderline
	StyleStrike
	StyleCode
)

// Node is the sealed polymorphic AST node contract implemented by every concrete
// inline and block rich-text node type (zero runtime reflection).
type Node interface {
	isRichNode()
	Kind() NodeKind
	Render(sink Sink)
	Equal(other Node) bool
	writePlain(b *strings.Builder)
}

// Doc is an immutable rich-text document composed of strongly-typed AST Nodes.
type Doc struct {
	Nodes []Node
}

func New(nodes ...Node) Doc { return Doc{Nodes: nodes} }

func Plain(text string) Doc {
	if text == "" {
		return Doc{}
	}
	return Doc{Nodes: []Node{Text(text)}}
}

func (d Doc) IsEmpty() bool { return len(d.Nodes) == 0 }

func (d Doc) Render(sink Sink) {
	if sink == nil {
		return
	}
	renderNodes(d.Nodes, sink)
}

// Equal compares two Docs deeply without reflection.
func Equal(a, b Doc) bool { return equalNodeSlices(a.Nodes, b.Nodes) }

// PlainText extracts visible UTF-8 text from d without markup tags.
func PlainText(d Doc) string {
	if len(d.Nodes) == 0 {
		return ""
	}
	var b strings.Builder
	for _, n := range d.Nodes {
		if n != nil {
			n.writePlain(&b)
		}
	}
	return b.String()
}

func renderNodes(nodes []Node, sink Sink) {
	for _, n := range nodes {
		if n != nil {
			n.Render(sink)
		}
	}
}

func equalNodeSlices(a, b []Node) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] == nil || b[i] == nil {
			if a[i] != b[i] {
				return false
			}
			continue
		}
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func writePlainSlice(b *strings.Builder, nodes []Node) {
	for _, n := range nodes {
		if n != nil {
			n.writePlain(b)
		}
	}
}

// Sink receives strictly balanced push/pop drawing commands when rendering a Doc.
type Sink interface {
	AppendText(text string)
	AppendBreak()
	AppendRule(heightPx int, col style.RGBA)
	AppendIcon(key string, sizePx int, tint style.RGBA)
	AppendImage(src string, widthPx, heightPx int, alt string)

	PushStyle(s TextStyle)
	PopStyle(s TextStyle)
	PushColor(col style.RGBA)
	PopColor()
	PushBgColor(col style.RGBA)
	PopBgColor()
	PushFontSize(sizePx int)
	PopFontSize()
	PushLink(scheme, payload, tooltip string)
	PopLink()
	PushHint(tooltip string)
	PopHint()

	PushParagraph(align style.Align)
	PopParagraph()
	PushHeading(level int)
	PopHeading()
	PushList(ordered bool)
	PushListItem(index int)
	PopListItem()
	PopList()
	PushTable(columns int)
	PushTableCell(align style.Align)
	PopTableCell()
	PopTable()
}

// --- 1. Inline Leaf Nodes ---

// TextNode holds literal UTF-8 text (16 bytes, zero wasted fields).
type TextNode struct {
	Text string
}

func Text(s string) TextNode    { return TextNode{Text: s} }
func (TextNode) isRichNode()    {}
func (TextNode) Kind() NodeKind { return KindText }
func (n TextNode) Render(s Sink) {
	if n.Text != "" {
		s.AppendText(n.Text)
	}
}
func (n TextNode) writePlain(b *strings.Builder) { b.WriteString(n.Text) }
func (n TextNode) Equal(o Node) bool {
	on, ok := o.(TextNode)
	return ok && n.Text == on.Text
}

// BreakNode represents an explicit line break (\n).
type BreakNode struct{}

func Break() BreakNode                          { return BreakNode{} }
func (BreakNode) isRichNode()                   {}
func (BreakNode) Kind() NodeKind                { return KindBreak }
func (BreakNode) Render(s Sink)                 { s.AppendBreak() }
func (BreakNode) writePlain(b *strings.Builder) { b.WriteByte('\n') }
func (BreakNode) Equal(o Node) bool             { _, ok := o.(BreakNode); return ok }

// RuleNode represents a horizontal divider rule.
type RuleNode struct {
	HeightPx int
	Color    style.RGBA
}

func Rule(heightPx int, col style.RGBA) RuleNode {
	if heightPx <= 0 {
		heightPx = 1
	}
	return RuleNode{HeightPx: heightPx, Color: col}
}
func (RuleNode) isRichNode()                   {}
func (RuleNode) Kind() NodeKind                { return KindRule }
func (n RuleNode) Render(s Sink)               { s.AppendRule(n.HeightPx, n.Color) }
func (RuleNode) writePlain(b *strings.Builder) { b.WriteByte('\n') }
func (n RuleNode) Equal(o Node) bool {
	on, ok := o.(RuleNode)
	return ok && n == on
}

// IconNode represents an inline sprite/glyph icon (e.g. keycap badge or resource icon).
type IconNode struct {
	Key    string
	SizePx int
	Tint   style.RGBA
}

func Icon(key string, sizePx int, tint style.RGBA) IconNode {
	return IconNode{Key: key, SizePx: sizePx, Tint: tint}
}
func (IconNode) isRichNode()                 {}
func (IconNode) Kind() NodeKind              { return KindIcon }
func (n IconNode) Render(s Sink)             { s.AppendIcon(n.Key, n.SizePx, n.Tint) }
func (IconNode) writePlain(*strings.Builder) {}
func (n IconNode) Equal(o Node) bool {
	on, ok := o.(IconNode)
	return ok && n == on
}

// ImageNode represents an inline sized image with fallback alt text.
type ImageNode struct {
	Src      string
	WidthPx  int
	HeightPx int
	Alt      string
}

func Image(src string, widthPx, heightPx int, alt string) ImageNode {
	return ImageNode{Src: src, WidthPx: widthPx, HeightPx: heightPx, Alt: alt}
}
func (ImageNode) isRichNode()                     {}
func (ImageNode) Kind() NodeKind                  { return KindImage }
func (n ImageNode) Render(s Sink)                 { s.AppendImage(n.Src, n.WidthPx, n.HeightPx, n.Alt) }
func (n ImageNode) writePlain(b *strings.Builder) { b.WriteString(n.Alt) }
func (n ImageNode) Equal(o Node) bool {
	on, ok := o.(ImageNode)
	return ok && n == on
}

// --- 2. Inline Formatting & Interactive Container Nodes ---

// StyleNode applies typographic emphasis (Bold, Italic, Underline, Strike, Code).
type StyleNode struct {
	Style    TextStyle
	Children []Node
}

func Bold(ch ...Node) StyleNode      { return StyleNode{Style: StyleBold, Children: ch} }
func BoldText(s string) StyleNode    { return Bold(Text(s)) }
func Italic(ch ...Node) StyleNode    { return StyleNode{Style: StyleItalic, Children: ch} }
func Underline(ch ...Node) StyleNode { return StyleNode{Style: StyleUnderline, Children: ch} }
func Strike(ch ...Node) StyleNode    { return StyleNode{Style: StyleStrike, Children: ch} }
func Code(s string) StyleNode        { return StyleNode{Style: StyleCode, Children: []Node{Text(s)}} }

func (StyleNode) isRichNode()                     {}
func (StyleNode) Kind() NodeKind                  { return KindStyle }
func (n StyleNode) writePlain(b *strings.Builder) { writePlainSlice(b, n.Children) }
func (n StyleNode) Render(s Sink) {
	s.PushStyle(n.Style)
	renderNodes(n.Children, s)
	s.PopStyle(n.Style)
}
func (n StyleNode) Equal(o Node) bool {
	on, ok := o.(StyleNode)
	return ok && n.Style == on.Style && equalNodeSlices(n.Children, on.Children)
}

// ColorNode applies foreground text color to Children.
type ColorNode struct {
	Color    style.RGBA
	Children []Node
}

func Colored(col style.RGBA, ch ...Node) ColorNode { return ColorNode{Color: col, Children: ch} }
func (ColorNode) isRichNode()                      {}
func (ColorNode) Kind() NodeKind                   { return KindColor }
func (n ColorNode) writePlain(b *strings.Builder)  { writePlainSlice(b, n.Children) }
func (n ColorNode) Render(s Sink) {
	s.PushColor(n.Color)
	renderNodes(n.Children, s)
	s.PopColor()
}
func (n ColorNode) Equal(o Node) bool {
	on, ok := o.(ColorNode)
	return ok && n.Color == on.Color && equalNodeSlices(n.Children, on.Children)
}

// BgColorNode applies background highlight color to Children.
type BgColorNode struct {
	Color    style.RGBA
	Children []Node
}

func BgColored(col style.RGBA, ch ...Node) BgColorNode { return BgColorNode{Color: col, Children: ch} }
func (BgColorNode) isRichNode()                        {}
func (BgColorNode) Kind() NodeKind                     { return KindBgColor }
func (n BgColorNode) writePlain(b *strings.Builder)    { writePlainSlice(b, n.Children) }
func (n BgColorNode) Render(s Sink) {
	s.PushBgColor(n.Color)
	renderNodes(n.Children, s)
	s.PopBgColor()
}
func (n BgColorNode) Equal(o Node) bool {
	on, ok := o.(BgColorNode)
	return ok && n.Color == on.Color && equalNodeSlices(n.Children, on.Children)
}

// FontSizeNode overrides font pixel size for Children (clamped by SanitizePolicy).
type FontSizeNode struct {
	SizePx   int
	Children []Node
}

func Sized(sizePx int, ch ...Node) FontSizeNode      { return FontSizeNode{SizePx: sizePx, Children: ch} }
func (FontSizeNode) isRichNode()                     {}
func (FontSizeNode) Kind() NodeKind                  { return KindFontSize }
func (n FontSizeNode) writePlain(b *strings.Builder) { writePlainSlice(b, n.Children) }
func (n FontSizeNode) Render(s Sink) {
	s.PushFontSize(n.SizePx)
	renderNodes(n.Children, s)
	s.PopFontSize()
}
func (n FontSizeNode) Equal(o Node) bool {
	on, ok := o.(FontSizeNode)
	return ok && n.SizePx == on.SizePx && equalNodeSlices(n.Children, on.Children)
}

// LinkNode represents a clickable inline action/reference (e.g. scheme="mention", payload="alice").
type LinkNode struct {
	Scheme   string
	Payload  string
	Tooltip  string
	Children []Node
}

func Link(scheme, payload, tooltip string, ch ...Node) LinkNode {
	return LinkNode{Scheme: scheme, Payload: payload, Tooltip: tooltip, Children: ch}
}
func (LinkNode) isRichNode()                     {}
func (LinkNode) Kind() NodeKind                  { return KindLink }
func (n LinkNode) writePlain(b *strings.Builder) { writePlainSlice(b, n.Children) }
func (n LinkNode) Render(s Sink) {
	s.PushLink(n.Scheme, n.Payload, n.Tooltip)
	renderNodes(n.Children, s)
	s.PopLink()
}
func (n LinkNode) Equal(o Node) bool {
	on, ok := o.(LinkNode)
	return ok && n.Scheme == on.Scheme && n.Payload == on.Payload &&
		n.Tooltip == on.Tooltip && equalNodeSlices(n.Children, on.Children)
}

// HintNode attaches an inline hover-tooltip explanation to Children without link navigation.
type HintNode struct {
	Tooltip  string
	Children []Node
}

func Hint(tooltip string, ch ...Node) HintNode   { return HintNode{Tooltip: tooltip, Children: ch} }
func (HintNode) isRichNode()                     {}
func (HintNode) Kind() NodeKind                  { return KindHint }
func (n HintNode) writePlain(b *strings.Builder) { writePlainSlice(b, n.Children) }
func (n HintNode) Render(s Sink) {
	s.PushHint(n.Tooltip)
	renderNodes(n.Children, s)
	s.PopHint()
}
func (n HintNode) Equal(o Node) bool {
	on, ok := o.(HintNode)
	return ok && n.Tooltip == on.Tooltip && equalNodeSlices(n.Children, on.Children)
}

// --- 3. Block & Layout Structure Nodes ---

// ParagraphNode groups inline nodes into an aligned block paragraph.
type ParagraphNode struct {
	Align    style.Align
	Children []Node
}

func Paragraph(align style.Align, ch ...Node) ParagraphNode {
	return ParagraphNode{Align: align, Children: ch}
}
func (ParagraphNode) isRichNode()    {}
func (ParagraphNode) Kind() NodeKind { return KindParagraph }
func (n ParagraphNode) writePlain(b *strings.Builder) {
	writePlainSlice(b, n.Children)
	b.WriteByte('\n')
}
func (n ParagraphNode) Render(s Sink) {
	s.PushParagraph(n.Align)
	renderNodes(n.Children, s)
	s.PopParagraph()
}
func (n ParagraphNode) Equal(o Node) bool {
	on, ok := o.(ParagraphNode)
	return ok && n.Align == on.Align && equalNodeSlices(n.Children, on.Children)
}

// HeadingNode represents a semantic heading block (Level 1..6).
type HeadingNode struct {
	Level    int
	Children []Node
}

func Heading(level int, ch ...Node) HeadingNode {
	if level < 1 {
		level = 1
	} else if level > 6 {
		level = 6
	}
	return HeadingNode{Level: level, Children: ch}
}
func (HeadingNode) isRichNode()    {}
func (HeadingNode) Kind() NodeKind { return KindHeading }
func (n HeadingNode) writePlain(b *strings.Builder) {
	writePlainSlice(b, n.Children)
	b.WriteByte('\n')
}
func (n HeadingNode) Render(s Sink) {
	s.PushHeading(n.Level)
	renderNodes(n.Children, s)
	s.PopHeading()
}
func (n HeadingNode) Equal(o Node) bool {
	on, ok := o.(HeadingNode)
	return ok && n.Level == on.Level && equalNodeSlices(n.Children, on.Children)
}

// ListNode represents a bulleted or numbered list block.
type ListNode struct {
	Ordered bool
	Items   [][]Node
}

func BulletList(items ...[]Node) ListNode  { return ListNode{Ordered: false, Items: items} }
func OrderedList(items ...[]Node) ListNode { return ListNode{Ordered: true, Items: items} }
func ListItem(ch ...Node) []Node           { return ch }

func (ListNode) isRichNode()    {}
func (ListNode) Kind() NodeKind { return KindList }
func (n ListNode) writePlain(b *strings.Builder) {
	for i, item := range n.Items {
		if i > 0 {
			b.WriteByte('\n')
		}
		writePlainSlice(b, item)
	}
}
func (n ListNode) Render(s Sink) {
	s.PushList(n.Ordered)
	for i, item := range n.Items {
		s.PushListItem(i)
		renderNodes(item, s)
		s.PopListItem()
	}
	s.PopList()
}
func (n ListNode) Equal(o Node) bool {
	on, ok := o.(ListNode)
	if !ok || n.Ordered != on.Ordered || len(n.Items) != len(on.Items) {
		return false
	}
	for i := range n.Items {
		if !equalNodeSlices(n.Items[i], on.Items[i]) {
			return false
		}
	}
	return true
}

// TableCellNode represents one aligned cell inside a TableNode.
type TableCellNode struct {
	Align    style.Align
	Children []Node
}

func Cell(ch ...Node) TableCellNode { return TableCellNode{Align: style.AlignStart, Children: ch} }
func AlignedCell(align style.Align, ch ...Node) TableCellNode {
	return TableCellNode{Align: align, Children: ch}
}

// TableNode represents a multi-column structured rich-text table.
type TableNode struct {
	Columns int
	Cells   []TableCellNode
}

func Table(columns int, cells ...TableCellNode) TableNode {
	if columns < 1 {
		columns = 1
	}
	return TableNode{Columns: columns, Cells: cells}
}
func (TableNode) isRichNode()    {}
func (TableNode) Kind() NodeKind { return KindTable }
func (n TableNode) writePlain(b *strings.Builder) {
	for i, c := range n.Cells {
		if i > 0 {
			if n.Columns > 0 && i%n.Columns == 0 {
				b.WriteByte('\n')
			} else {
				b.WriteByte('\t')
			}
		}
		writePlainSlice(b, c.Children)
	}
}
func (n TableNode) Render(s Sink) {
	cols := n.Columns
	if cols < 1 {
		cols = 1
	}
	s.PushTable(cols)
	for _, c := range n.Cells {
		s.PushTableCell(c.Align)
		renderNodes(c.Children, s)
		s.PopTableCell()
	}
	s.PopTable()
}
func (n TableNode) Equal(o Node) bool {
	on, ok := o.(TableNode)
	if !ok || n.Columns != on.Columns || len(n.Cells) != len(on.Cells) {
		return false
	}
	for i := range n.Cells {
		if n.Cells[i].Align != on.Cells[i].Align || !equalNodeSlices(n.Cells[i].Children, on.Cells[i].Children) {
			return false
		}
	}
	return true
}
