package richtext

import (
	"strconv"
	"strings"

	"github.com/gradii/gx/style"
)

// ParseSafeMarkup parses a BBCode-like markup string ([b], [i], [u], [s], [code],
// [size=N], [color=#RRGGBB], [bgcolor=#RRGGBB], [hint=tip], [link=scheme:payload])
// into strongly-typed balanced AST Nodes and immediately enforces policy.
func ParseSafeMarkup(input string, policy SanitizePolicy) Doc {
	if input == "" {
		return Doc{}
	}
	if policy.AllowedKinds == MaskPlain {
		return Sanitize(parseLinesPlain(input), policy)
	}
	raw := Doc{Nodes: parseMarkupNodes(input)}
	return Sanitize(raw, policy)
}

func parseLinesPlain(s string) Doc {
	parts := strings.Split(s, "\n")
	nodes := make([]Node, 0, len(parts)*2)
	for i, p := range parts {
		if i > 0 {
			nodes = append(nodes, Break())
		}
		if p != "" {
			nodes = append(nodes, Text(p))
		}
	}
	return Doc{Nodes: nodes}
}

type openTagFrame struct {
	tag      string
	wrapFn   func(children []Node) Node
	children []Node
}

func parseMarkupNodes(src string) []Node {
	stack := []openTagFrame{{tag: ""}}
	appendText := func(txt string) {
		if txt == "" {
			return
		}
		parts := strings.Split(txt, "\n")
		top := &stack[len(stack)-1]
		for i, p := range parts {
			if i > 0 {
				top.children = append(top.children, Break())
			}
			if p != "" {
				top.children = append(top.children, Text(p))
			}
		}
	}

	i := 0
	for i < len(src) {
		openIdx := strings.IndexByte(src[i:], '[')
		if openIdx < 0 {
			appendText(src[i:])
			break
		}
		if openIdx > 0 {
			appendText(src[i : i+openIdx])
			i += openIdx
		}
		closeIdx := strings.IndexByte(src[i:], ']')
		if closeIdx < 0 {
			appendText(src[i:])
			break
		}
		rawTag := src[i+1 : i+closeIdx]
		if strings.HasPrefix(rawTag, "/") {
			closeName := strings.ToLower(strings.TrimSpace(rawTag[1:]))
			match := -1
			for s := len(stack) - 1; s >= 1; s-- {
				if stack[s].tag == closeName {
					match = s
					break
				}
			}
			if match < 0 {
				appendText(src[i : i+closeIdx+1])
				i += closeIdx + 1
				continue
			}
			for len(stack)-1 >= match {
				popped := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if len(popped.children) > 0 && popped.wrapFn != nil {
					parent := &stack[len(stack)-1]
					parent.children = append(parent.children, popped.wrapFn(popped.children))
				}
			}
			i += closeIdx + 1
			continue
		}

		name, arg, _ := strings.Cut(rawTag, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		arg = strings.TrimSpace(arg)

		wrapFn, ok := buildTagWrapper(name, arg)
		if !ok {
			appendText(src[i : i+closeIdx+1])
			i += closeIdx + 1
			continue
		}
		stack = append(stack, openTagFrame{tag: name, wrapFn: wrapFn})
		i += closeIdx + 1
	}

	// Auto-close any remaining open frames to guarantee a balanced AST.
	for len(stack) > 1 {
		popped := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(popped.children) > 0 && popped.wrapFn != nil {
			parent := &stack[len(stack)-1]
			parent.children = append(parent.children, popped.wrapFn(popped.children))
		}
	}
	return stack[0].children
}

func buildTagWrapper(name, arg string) (func([]Node) Node, bool) {
	switch name {
	case "b":
		return func(ch []Node) Node { return StyleNode{Style: StyleBold, Children: ch} }, true
	case "i":
		return func(ch []Node) Node { return StyleNode{Style: StyleItalic, Children: ch} }, true
	case "u":
		return func(ch []Node) Node { return StyleNode{Style: StyleUnderline, Children: ch} }, true
	case "s":
		return func(ch []Node) Node { return StyleNode{Style: StyleStrike, Children: ch} }, true
	case "code":
		return func(ch []Node) Node { return StyleNode{Style: StyleCode, Children: ch} }, true
	case "size":
		px, err := strconv.Atoi(arg)
		if err != nil {
			return nil, false
		}
		return func(ch []Node) Node { return FontSizeNode{SizePx: px, Children: ch} }, true
	case "color":
		col, ok := parseHexColor(arg)
		if !ok {
			return nil, false
		}
		return func(ch []Node) Node { return ColorNode{Color: col, Children: ch} }, true
	case "bgcolor":
		col, ok := parseHexColor(arg)
		if !ok {
			return nil, false
		}
		return func(ch []Node) Node { return BgColorNode{Color: col, Children: ch} }, true
	case "hint":
		if arg == "" {
			return nil, false
		}
		return func(ch []Node) Node { return HintNode{Tooltip: arg, Children: ch} }, true
	case "link":
		scheme, payload, has := strings.Cut(arg, ":")
		if !has || scheme == "" {
			return nil, false
		}
		return func(ch []Node) Node { return LinkNode{Scheme: scheme, Payload: payload, Children: ch} }, true
	default:
		return nil, false
	}
}

func parseHexColor(s string) (style.RGBA, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) == 6 {
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return style.RGBA{}, false
		}
		return style.Hex(uint32(v)), true
	}
	if len(s) == 8 {
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return style.RGBA{}, false
		}
		return style.HexA(uint32(v)), true
	}
	return style.RGBA{}, false
}
