package richtext

import "unicode/utf8"

// SanitizePolicy enforces NodeKind allowlists, font/icon/image/table bounds,
// and structural DoS caps (nesting depth, total nodes, line breaks, rune count)
// on any Doc AST prior to rendering.
type SanitizePolicy struct {
	AllowedKinds    NodeMask
	MinFontSize     int
	MaxFontSize     int
	MaxIconSize     int
	MaxImageWidth   int
	MaxImageHeight  int
	MaxTableColumns int
	MaxDepth        int
	MaxNodes        int
	MaxNewlines     int
	MaxRunes        int
	AllowLink       func(scheme, payload string) bool
	AllowIcon       func(key string) bool
	AllowImage      func(src string) bool
}

// PolicyPlainOnly strips all formatting, icons, images, tables, links, and sizes,
// preserving only bounded plain UTF-8 text and line breaks.
func PolicyPlainOnly() SanitizePolicy {
	return SanitizePolicy{
		AllowedKinds: MaskPlain,
		MaxDepth:     2,
		MaxNodes:     128,
		MaxNewlines:  16,
		MaxRunes:     4096,
	}
}

// PolicySafeUserMarkup allows emphasis, color, clamped font sizes (11..18px,
// blocking [size=9999] screen-flooding exploits), hints, and allowlisted links
// while stripping arbitrary images/tables and capping newlines/depth/runes.
func PolicySafeUserMarkup() SanitizePolicy {
	return SanitizePolicy{
		AllowedKinds: MaskSafeBasic,
		MinFontSize:  11,
		MaxFontSize:  18,
		MaxIconSize:  20,
		MaxDepth:     6,
		MaxNodes:     256,
		MaxNewlines:  12,
		MaxRunes:     2048,
		AllowLink: func(scheme, payload string) bool {
			return scheme == "mention" || scheme == "item" || scheme == "cell"
		},
	}
}

// PolicyTrustedUI permits full developer-authored UI rich text (tables, lists,
// headings, icons, images) while still clamping runaway sizes.
func PolicyTrustedUI() SanitizePolicy {
	return SanitizePolicy{
		AllowedKinds:    MaskAll,
		MinFontSize:     8,
		MaxFontSize:     72,
		MaxIconSize:     128,
		MaxImageWidth:   1024,
		MaxImageHeight:  1024,
		MaxTableColumns: 16,
		MaxDepth:        16,
		MaxNodes:        4096,
		MaxNewlines:     512,
		MaxRunes:        65536,
	}
}

type sanitizeState struct {
	policy   SanitizePolicy
	nodes    int
	newlines int
	runes    int
}

// Sanitize filters, unwraps disallowed wrapper nodes (preserving their safe inner
// text), clamps FontSize/IconSize/ImageSize/TableColumns, and enforces structural caps.
func Sanitize(doc Doc, p SanitizePolicy) Doc {
	if len(doc.Nodes) == 0 {
		return doc
	}
	st := sanitizeState{policy: p}
	return Doc{Nodes: st.walk(doc.Nodes, 0)}
}

func (st *sanitizeState) limitReached() bool {
	if st.policy.MaxNodes > 0 && st.nodes >= st.policy.MaxNodes {
		return true
	}
	if st.policy.MaxRunes > 0 && st.runes >= st.policy.MaxRunes {
		return true
	}
	return false
}

func (st *sanitizeState) clampText(s string) string {
	if s == "" {
		return ""
	}
	if st.policy.MaxRunes <= 0 {
		return s
	}
	rem := st.policy.MaxRunes - st.runes
	if rem <= 0 {
		return ""
	}
	rc := utf8.RuneCountInString(s)
	if rc <= rem {
		st.runes += rc
		return s
	}
	byteIdx := 0
	for count := 0; count < rem && byteIdx < len(s); count++ {
		_, w := utf8.DecodeRuneInString(s[byteIdx:])
		byteIdx += w
	}
	st.runes += rem
	return s[:byteIdx]
}

func clampInt(v, minV, maxV int) int {
	if minV > 0 && v < minV {
		v = minV
	}
	if maxV > 0 && v > maxV {
		v = maxV
	}
	return v
}

func (st *sanitizeState) walk(in []Node, depth int) []Node {
	if len(in) == 0 || st.limitReached() {
		return nil
	}
	out := make([]Node, 0, len(in))
	for _, raw := range in {
		if raw == nil {
			continue
		}
		if st.limitReached() {
			break
		}
		tooDeep := st.policy.MaxDepth > 0 && depth >= st.policy.MaxDepth
		allowed := !tooDeep && st.policy.AllowedKinds.Has(raw.Kind())

		switch n := raw.(type) {
		case TextNode:
			if !st.policy.AllowedKinds.Has(KindText) {
				continue
			}
			txt := st.clampText(n.Text)
			if txt != "" {
				st.nodes++
				out = append(out, TextNode{Text: txt})
			}

		case BreakNode:
			if !st.policy.AllowedKinds.Has(KindBreak) {
				continue
			}
			if st.policy.MaxNewlines > 0 && st.newlines >= st.policy.MaxNewlines {
				if txt := st.clampText(" "); txt != "" {
					st.nodes++
					out = append(out, TextNode{Text: txt})
				}
				continue
			}
			st.newlines++
			st.nodes++
			out = append(out, BreakNode{})

		case RuleNode:
			if allowed {
				st.nodes++
				out = append(out, Rule(clampInt(n.HeightPx, 1, 8), n.Color))
			}

		case IconNode:
			if !allowed || (st.policy.AllowIcon != nil && !st.policy.AllowIcon(n.Key)) {
				continue
			}
			sz := n.SizePx
			if sz <= 0 {
				sz = 16
			}
			st.nodes++
			out = append(out, IconNode{Key: n.Key, SizePx: clampInt(sz, 8, st.policy.MaxIconSize), Tint: n.Tint})

		case ImageNode:
			if !allowed || (st.policy.AllowImage != nil && !st.policy.AllowImage(n.Src)) {
				if n.Alt != "" {
					if txt := st.clampText(n.Alt); txt != "" {
						st.nodes++
						out = append(out, TextNode{Text: txt})
					}
				}
				continue
			}
			st.nodes++
			out = append(out, ImageNode{
				Src:      n.Src,
				WidthPx:  clampInt(n.WidthPx, 0, st.policy.MaxImageWidth),
				HeightPx: clampInt(n.HeightPx, 0, st.policy.MaxImageHeight),
				Alt:      n.Alt,
			})

		case StyleNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, StyleNode{Style: n.Style, Children: kids})
			}

		case ColorNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, ColorNode{Color: n.Color, Children: kids})
			}

		case BgColorNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, BgColorNode{Color: n.Color, Children: kids})
			}

		case FontSizeNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			clamped := clampInt(n.SizePx, st.policy.MinFontSize, st.policy.MaxFontSize)
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, FontSizeNode{SizePx: clamped, Children: kids})
			}

		case LinkNode:
			if !allowed || (st.policy.AllowLink != nil && !st.policy.AllowLink(n.Scheme, n.Payload)) {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, LinkNode{Scheme: n.Scheme, Payload: n.Payload, Tooltip: n.Tooltip, Children: kids})
			}

		case HintNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, HintNode{Tooltip: n.Tooltip, Children: kids})
			}

		case ParagraphNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, ParagraphNode{Align: n.Align, Children: kids})
			}

		case HeadingNode:
			if !allowed {
				out = append(out, st.walk(n.Children, depth)...)
				continue
			}
			st.nodes++
			if kids := st.walk(n.Children, depth+1); len(kids) > 0 {
				out = append(out, Heading(n.Level, kids...))
			}

		case ListNode:
			if !allowed {
				for _, item := range n.Items {
					out = append(out, st.walk(item, depth)...)
				}
				continue
			}
			st.nodes++
			items := make([][]Node, 0, len(n.Items))
			for _, item := range n.Items {
				if kids := st.walk(item, depth+1); len(kids) > 0 {
					items = append(items, kids)
				}
			}
			if len(items) > 0 {
				out = append(out, ListNode{Ordered: n.Ordered, Items: items})
			}

		case TableNode:
			if !allowed {
				for _, cell := range n.Cells {
					out = append(out, st.walk(cell.Children, depth)...)
				}
				continue
			}
			st.nodes++
			cols := clampInt(n.Columns, 1, st.policy.MaxTableColumns)
			cells := make([]TableCellNode, 0, len(n.Cells))
			for _, cell := range n.Cells {
				cells = append(cells, TableCellNode{
					Align:    cell.Align,
					Children: st.walk(cell.Children, depth+1),
				})
			}
			if len(cells) > 0 {
				out = append(out, TableNode{Columns: cols, Cells: cells})
			}
		}
	}
	return out
}
