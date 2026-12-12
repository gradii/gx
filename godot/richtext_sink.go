package godot

import (
	"strings"

	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/style"
	"graphics.gd/classdb/GUI"
	"graphics.gd/classdb/RichTextLabel"
	"graphics.gd/classdb/Texture2D"
	"graphics.gd/variant/Color"
	"graphics.gd/variant/Float"
	"graphics.gd/variant/Rect2"
)

// TextureResolver resolves logical icon/image asset paths into Godot Texture2D instances.
type TextureResolver interface {
	ResolveTexture(key string) (Texture2D.Instance, bool)
}

// NineSliceTextureResolver extends TextureResolver with intrinsic 9-slice patch borders
// (for example, offline sprite-bank border metadata).
type NineSliceTextureResolver interface {
	TextureResolver
	ResolveNineSlice(key string) (tex Texture2D.Instance, border style.Insets, ok bool)
}

func resolveNineSliceAsset(r TextureResolver, key string) (tex Texture2D.Instance, border style.Insets, hasBorder bool, ok bool) {
	if r == nil || key == "" {
		return Texture2D.Nil, style.Insets{}, false, false
	}
	if nsr, isNS := r.(NineSliceTextureResolver); isNS {
		if t, b, found := nsr.ResolveNineSlice(key); found && t != Texture2D.Nil {
			return t, b, true, true
		}
	}
	if t, found := r.ResolveTexture(key); found && t != Texture2D.Nil {
		return t, style.Insets{}, false, true
	}
	return Texture2D.Nil, style.Insets{}, false, false
}

// RichTextSink renders a multi-node strongly-typed richtext.Doc directly into a
// Godot 4.7 RichTextLabel via balanced push/pop C++ calls with BBCode permanently
// disabled (zero raw string BBCode injection risk).
type RichTextSink struct {
	rtl      RichTextLabel.Instance
	textures TextureResolver

	boldDepth    int
	italicDepth  int
	listLevel    int
	linkHasHint  []bool
	cellHasAlign []bool
}

// RenderRichText clears rtl safely via SetText("") (avoiding Godot's Clear()-only
// old-buffer resurrection) and renders doc via balanced push/pop commands.
func RenderRichText(rtl RichTextLabel.Instance, doc richtext.Doc, textures TextureResolver) {
	if rtl == RichTextLabel.Nil {
		return
	}
	rtl.SetBbcodeEnabled(false)
	rtl.SetText("")
	if doc.IsEmpty() {
		return
	}
	sink := &RichTextSink{
		rtl:      rtl,
		textures: textures,
	}
	doc.Render(sink)
}

func toGDHorizAlign(a style.Align) GUI.HorizontalAlignment {
	switch a {
	case style.AlignCenter:
		return GUI.HorizontalAlignmentCenter
	case style.AlignEnd:
		return GUI.HorizontalAlignmentRight
	case style.AlignFill:
		return GUI.HorizontalAlignmentFill
	default:
		return GUI.HorizontalAlignmentLeft
	}
}

func (s *RichTextSink) AppendText(text string) {
	s.rtl.AddText(text)
}

func (s *RichTextSink) AppendBreak() {
	s.rtl.Newline()
}

func (s *RichTextSink) AppendRule(heightPx int, col style.RGBA) {
	_ = heightPx
	_ = col
	s.rtl.AddHr()
}

func (s *RichTextSink) AppendIcon(key string, sizePx int, tint style.RGBA) {
	if s.textures != nil && key != "" {
		if tex, ok := s.textures.ResolveTexture(key); ok && tex != Texture2D.Nil {
			gdCol := Color.RGBA{R: 1, G: 1, B: 1, A: 1}
			if tint != (style.RGBA{}) {
				gdCol = toGDColor(tint)
			}
			if sizePx < 0 {
				sizePx = 0
			}
			s.rtl.MoreArgs().AddImage(
				tex,
				Float.X(sizePx),
				Float.X(sizePx),
				gdCol,
				GUI.InlineAlignmentCenter,
				Rect2.PositionSize{},
				nil,
				false,
				"",
				0,
				0,
				key,
			)
			return
		}
	}
	if key != "" {
		s.rtl.AddText("[" + key + "]")
	}
}

func (s *RichTextSink) AppendImage(src string, widthPx, heightPx int, alt string) {
	if s.textures != nil && src != "" {
		if tex, ok := s.textures.ResolveTexture(src); ok && tex != Texture2D.Nil {
			if widthPx > 0 || heightPx > 0 {
				s.rtl.MoreArgs().AddImage(
					tex,
					Float.X(widthPx),
					Float.X(heightPx),
					Color.RGBA{R: 1, G: 1, B: 1, A: 1},
					GUI.InlineAlignmentCenter,
					Rect2.PositionSize{},
					nil,
					false,
					"",
					0,
					0,
					alt,
				)
			} else {
				s.rtl.AddImage(tex)
			}
			return
		}
	}
	if alt != "" {
		s.rtl.AddText(alt)
	}
}

func (s *RichTextSink) PushStyle(st richtext.TextStyle) {
	switch st {
	case richtext.StyleBold:
		s.boldDepth++
		if s.italicDepth > 0 {
			s.rtl.PushBoldItalics()
		} else {
			s.rtl.PushBold()
		}
	case richtext.StyleItalic:
		s.italicDepth++
		if s.boldDepth > 0 {
			s.rtl.PushBoldItalics()
		} else {
			s.rtl.PushItalics()
		}
	case richtext.StyleUnderline:
		s.rtl.PushUnderline()
	case richtext.StyleStrike:
		s.rtl.PushStrikethrough()
	case richtext.StyleCode:
		s.rtl.PushMono()
	}
}

func (s *RichTextSink) PopStyle(st richtext.TextStyle) {
	switch st {
	case richtext.StyleBold:
		if s.boldDepth > 0 {
			s.boldDepth--
		}
	case richtext.StyleItalic:
		if s.italicDepth > 0 {
			s.italicDepth--
		}
	}
	s.rtl.Pop()
}

func (s *RichTextSink) PushColor(col style.RGBA) {
	s.rtl.PushColor(toGDColor(col))
}

func (s *RichTextSink) PopColor() {
	s.rtl.Pop()
}

func (s *RichTextSink) PushBgColor(col style.RGBA) {
	s.rtl.PushBgcolor(toGDColor(col))
}

func (s *RichTextSink) PopBgColor() {
	s.rtl.Pop()
}

func (s *RichTextSink) PushFontSize(sizePx int) {
	if sizePx <= 0 {
		sizePx = 14
	}
	s.rtl.PushFontSize(sizePx)
}

func (s *RichTextSink) PopFontSize() {
	s.rtl.Pop()
}

func (s *RichTextSink) PushLink(scheme, payload, tooltip string) {
	hasHint := tooltip != ""
	s.linkHasHint = append(s.linkHasHint, hasHint)
	if hasHint {
		s.rtl.PushHint(tooltip)
	}
	encoded := payload
	if scheme != "" {
		encoded = scheme + ":" + payload
	}
	s.rtl.PushMeta(encoded)
}

func (s *RichTextSink) PopLink() {
	s.rtl.Pop() // pop PushMeta
	if n := len(s.linkHasHint); n > 0 {
		hasHint := s.linkHasHint[n-1]
		s.linkHasHint = s.linkHasHint[:n-1]
		if hasHint {
			s.rtl.Pop() // pop PushHint
		}
	}
}

func (s *RichTextSink) PushHint(tooltip string) {
	s.rtl.PushHint(tooltip)
}

func (s *RichTextSink) PopHint() {
	s.rtl.Pop()
}

func (s *RichTextSink) PushParagraph(align style.Align) {
	s.rtl.PushParagraph(toGDHorizAlign(align))
}

func (s *RichTextSink) PopParagraph() {
	s.rtl.Pop()
}

func (s *RichTextSink) PushHeading(level int) {
	px := 22
	switch level {
	case 2:
		px = 18
	case 3:
		px = 16
	}
	s.rtl.PushParagraph(GUI.HorizontalAlignmentLeft)
	s.rtl.PushFontSize(px)
	s.boldDepth++
	s.rtl.PushBold()
}

func (s *RichTextSink) PopHeading() {
	if s.boldDepth > 0 {
		s.boldDepth--
	}
	s.rtl.Pop() // Bold
	s.rtl.Pop() // FontSize
	s.rtl.Pop() // Paragraph
}

func (s *RichTextSink) PushList(ordered bool) {
	s.listLevel++
	lt := RichTextLabel.ListDots
	if ordered {
		lt = RichTextLabel.ListNumbers
	}
	s.rtl.PushList(s.listLevel, lt, false)
}

func (s *RichTextSink) PushListItem(index int) {
	_ = index
}

func (s *RichTextSink) PopListItem() {
	s.rtl.Newline()
}

func (s *RichTextSink) PopList() {
	if s.listLevel > 0 {
		s.listLevel--
	}
	s.rtl.Pop()
}

func (s *RichTextSink) PushTable(columns int) {
	if columns <= 0 {
		columns = 1
	}
	s.rtl.PushTable(columns)
}

func (s *RichTextSink) PushTableCell(align style.Align) {
	s.rtl.PushCell()
	hasAlign := align != style.AlignStart
	s.cellHasAlign = append(s.cellHasAlign, hasAlign)
	if hasAlign {
		s.rtl.PushParagraph(toGDHorizAlign(align))
	}
}

func (s *RichTextSink) PopTableCell() {
	if n := len(s.cellHasAlign); n > 0 {
		hasAlign := s.cellHasAlign[n-1]
		s.cellHasAlign = s.cellHasAlign[:n-1]
		if hasAlign {
			s.rtl.Pop()
		}
	}
	s.rtl.Pop() // PopCell
}

func (s *RichTextSink) PopTable() {
	s.rtl.Pop()
}

func splitMetaLinkPayload(raw string) (kind, payload string) {
	if idx := strings.IndexByte(raw, ':'); idx > 0 {
		return raw[:idx], raw[idx+1:]
	}
	return "", raw
}
