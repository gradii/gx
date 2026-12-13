package lsp

// <style> key/value completions, structural tag (<Portal>, <PortalOutlet>,
// <PortalTemplate>, <slot>) attribute completions, and workspace harvesting of
// 9-slice texture keys and custom <Portal layer="..."> names.

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/gradii/gx/compiler"
)

var builtinPortalLayers = []string{"modal", "popover", "tooltip", "toast"}

func (c *completer) stylePropKeys() {
	cat := c.s.opts.Catalog
	if c.cc.AttrName == "pseudo" {
		for _, k := range cat.PseudoPropNames() {
			detail, ins := stylePropCompletion(k)
			c.add(k, KindProperty, detail, ins, true, c.wordStart("-"))
		}
		return
	}
	for _, k := range cat.BaseStylePropNames() {
		detail, ins := stylePropCompletion(k)
		c.add(k, KindProperty, detail, ins, true, c.wordStart("-"))
	}
	for _, st := range cat.PseudoStateNames() {
		c.add("&:"+st, KindKeyword, "pseudo-state", "&:"+st+" { $0 }", true, c.wordStart("&:"))
	}
}

func stylePropCompletion(key string) (detail, insert string) {
	switch key {
	case "nine-slice":
		return `9-slice texture "<key>" [L T R B]`, `nine-slice: "${1:key}"$0;`
	case "nine-slice-center":
		return "9-slice draw center (true|false)", "nine-slice-center: ${1|true,false|};"
	case "nine-slice-stretch":
		return "9-slice axis stretch (stretch|tile|tile-fit)", "nine-slice-stretch: ${1|stretch,tile,tile-fit|};"
	case "nine-slice-tint", "tint":
		return "9-slice modulate color or $token", key + ": $0;"
	case "expand":
		return "layout fill (both|h|v)", "expand: ${1|both,h,v|};"
	case "bold":
		return "bold font weight (true|false)", "bold: ${1|true,false|};"
	default:
		return "<style> property", key + ": $0;"
	}
}

func (c *completer) styleValues() {
	from := c.wordStart("-")
	switch strings.TrimSpace(c.cc.AttrName) {
	case "nine-slice":
		qOpen, qClose, inQuote := quoteSpanInLine(c.d.text, c.off)
		textures, _ := c.s.harvestWorkspaceGXKeys(c.d)
		for i, k := range textures {
			if inQuote {
				end := c.off
				ins := k + `"`
				if qClose >= c.off {
					end = qClose
					ins = k
				}
				it := CompletionItem{
					Label:      k,
					Kind:       KindValue,
					Detail:     "workspace 9-slice texture key",
					FilterText: k,
					SortText:   sortRank(i),
					TextEdit:   &TextEdit{Range: rangeAt(c.d.text, qOpen+1, end), NewText: ins},
				}
				c.items = append(c.items, it)
			} else {
				q := strconv.Quote(k)
				c.add(q, KindValue, "workspace 9-slice texture key", q, false, from)
			}
		}
		if !inQuote {
			c.add(`"key"`, KindSnippet, "9-slice texture key", `"${1:texture_key}"`, true, from)
			c.add(`"key" margins`, KindSnippet, "9-slice texture key + content margins", `"${1:texture_key}" ${2:8}`, true, from)
		}
		return
	case "nine-slice-stretch":
		for _, mode := range []string{"stretch", "tile", "tile-fit"} {
			c.add(mode, KindEnum, "9-slice axis stretch mode", mode, false, from)
		}
		return
	case "nine-slice-center", "bold":
		for _, b := range []string{"true", "false"} {
			c.add(b, KindKeyword, "boolean", b, false, from)
		}
		return
	case "expand":
		for _, v := range []string{"both", "h", "v"} {
			c.add(v, KindEnum, "expand fill", v, false, from)
		}
		return
	case "padding", "padding-x", "padding-y", "radius", "font-size", "gap", "min-size":
		if !strings.Contains(c.prefix, "$") {
			return
		}
	}
	c.tokens()
}

func (c *completer) structuralTagAttrs(tag string, from int, have map[string]bool) bool {
	cat := c.s.opts.Catalog
	addTransitions := func() {
		for _, t := range cat.TransitionNames() {
			c.add("@transition:"+t, KindProperty, "enter/leave transition", "@transition:"+t+"=${1:150ms}", true, from)
		}
	}
	switch tag {
	case "Portal":
		if !have["layer"] {
			c.add("layer", KindProperty, "target portal layer (modal|popover|tooltip|toast|custom)", `layer="${1:modal}"`, true, from)
		}
		addTransitions()
		return true
	case "PortalOutlet":
		if !have["portal"] {
			c.add("portal", KindProperty, "active portal.Portal expression", "portal={$1}", true, from)
		}
		if !have["ref"] {
			c.add("ref", KindProperty, "capture *portal.InlineOutlet handle", "ref={&${1:u}.$2}", true, from)
		}
		if !have["Attached"] {
			c.add("@Attached", KindEvent, "$event: portal.AttachedRef", "@Attached={$1}", true, from)
		}
		return true
	case "PortalTemplate":
		if !have["ref"] {
			c.add("ref", KindProperty, "capture *portal.TemplatePortal[C] handle", "ref={&${1:u}.$2}", true, from)
		}
		if !have["context"] {
			c.add("context", KindProperty, "default template context C", "context={$1}", true, from)
		}
		if !have["injector"] {
			c.add("injector", KindProperty, "custom *runtime.Injector", "injector={$1}", true, from)
		}
		c.add("let:ctx", KindKeyword, "bind template context variable", "let:${1:ctx}", true, from)
		addTransitions()
		return true
	case "slot":
		if !have["name"] {
			c.add("name", KindProperty, "named slot parameter", `name="$1"`, true, from)
		}
		if !have["context"] {
			c.add("context", KindProperty, "scoped slot context value", "context={$1}", true, from)
		}
		return true
	}
	return false
}

func sortRank(i int) string {
	s := strconv.Itoa(i)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

func quoteSpanInLine(text []byte, off int) (qOpen, qClose int, inQuote bool) {
	ls := off
	for ls > 0 && text[ls-1] != '\n' {
		ls--
	}
	inQ := false
	qPos := 0
	for i := ls; i < off; i++ {
		if inQ && text[i] == '\\' {
			i++
			continue
		}
		if text[i] == '"' {
			inQ = !inQ
			if inQ {
				qPos = i
			}
		}
	}
	if !inQ {
		return 0, -1, false
	}
	for j := off; j < len(text) && text[j] != '\n'; j++ {
		if text[j] == '\\' {
			j++
			continue
		}
		if text[j] == '"' {
			return qPos, j, true
		}
	}
	return qPos, -1, true
}

func extractLeadingQuotedKey(val string) string {
	val = strings.TrimSpace(val)
	if len(val) < 2 || (val[0] != '"' && val[0] != '`') {
		return ""
	}
	q := val[0]
	for i := 1; i < len(val); i++ {
		if q == '"' && val[i] == '\\' {
			i++
			continue
		}
		if val[i] == q {
			if s, err := strconv.Unquote(val[:i+1]); err == nil {
				return s
			}
			return val[1:i]
		}
	}
	return ""
}

// harvestWorkspaceGXKeys collects 9-slice/texture keys and <Portal layer="...">
// names used across open .gx buffers and sibling/module .gx files on disk.
func (s *server) harvestWorkspaceGXKeys(cur *document) (textures []string, layers []string) {
	texSet := make(map[string]struct{})
	layerSet := make(map[string]struct{})
	collect := func(ast *compiler.FileAST) {
		if ast == nil {
			return
		}
		for i := range ast.Components {
			for _, r := range ast.Components[i].Styles {
				for _, p := range r.Props {
					if p.Key == "nine-slice" {
						if k := extractLeadingQuotedKey(p.Value); k != "" {
							texSet[k] = struct{}{}
						}
					}
				}
				for _, ps := range r.Pseudos {
					for _, p := range ps.Props {
						if p.Key == "nine-slice" {
							if k := extractLeadingQuotedKey(p.Value); k != "" {
								texSet[k] = struct{}{}
							}
						}
					}
				}
			}
		}
		walkElements(ast, func(_ *compiler.ComponentDecl, el *compiler.ElementNode) {
			for _, a := range el.Attrs {
				if a.Kind != compiler.AttrStaticString || a.Value == "" {
					continue
				}
				switch {
				case el.Tag == "Portal" && a.Name == "layer":
					layerSet[a.Value] = struct{}{}
				case a.Name == "texture" || a.Name == "icon":
					texSet[a.Value] = struct{}{}
				}
			}
		})
	}

	seenPaths := make(map[string]bool)
	for _, od := range s.ws.allOpenGXDocs() {
		seenPaths[od.path] = true
		ast, _ := od.parse()
		collect(ast)
	}

	roots := []string{moduleRoot(cur.dir())}
	if curAST, _ := cur.parse(); curAST != nil {
		for _, imp := range curAST.Imports {
			if dir, ok := s.ws.resolveImport(cur.dir(), imp.Path); ok && dir != "" {
				roots = append(roots, dir)
			}
		}
	}
	scanned := 0
	seenDirs := make(map[string]bool)
	for _, root := range roots {
		if root == "" || seenDirs[root] {
			continue
		}
		seenDirs[root] = true
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if path != root && (strings.HasPrefix(name, ".") ||
					name == "node_modules" || name == "vendor" || name == "testdata" ||
					name == "build" || name == "editors") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".gx") || seenPaths[path] {
				return nil
			}
			if scanned >= 256 {
				return filepath.SkipAll
			}
			scanned++
			seenPaths[path] = true
			if raw, rerr := os.ReadFile(path); rerr == nil {
				ast, _ := compiler.ParseRecover(d.Name(), string(raw))
				collect(ast)
			}
			return nil
		})
	}

	textures = make([]string, 0, len(texSet))
	for k := range texSet {
		textures = append(textures, k)
	}
	sort.Strings(textures)

	builtinSet := make(map[string]bool, len(builtinPortalLayers))
	layers = append(layers, builtinPortalLayers...)
	for _, b := range builtinPortalLayers {
		builtinSet[b] = true
	}
	var extraLayers []string
	for l := range layerSet {
		if !builtinSet[l] {
			extraLayers = append(extraLayers, l)
		}
	}
	sort.Strings(extraLayers)
	layers = append(layers, extraLayers...)
	return textures, layers
}
