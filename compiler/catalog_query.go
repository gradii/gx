// New code (no direct C# counterpart): read-only Catalog introspection API used
// by gx lsp for completion, hover, diagnostics, and color swatches.

package compiler

import (
	"sort"

	"github.com/gradii/gx/style"
)

// TokenColorInfo describes a registered `$token` color with its Go expression and
// its resolved colors in the built-in dark and light gx/style palettes.
type TokenColorInfo struct {
	Name      string // e.g. "$accent.primary"
	GoExpr    string // e.g. "style.TokenAccentPrimary"
	DarkRGBA  style.RGBA
	LightRGBA style.RGBA
}

func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// WidgetNames returns all registered native widget tags, sorted.
func (c *Catalog) WidgetNames() []string { return sortedMapKeys(c.widgets) }

// PropNames returns all registered native widget property attribute names, sorted.
func (c *Catalog) PropNames() []string { return sortedMapKeys(c.props) }

// ModelNames returns all registered two-way `model:<name>` binding names, sorted.
func (c *Catalog) ModelNames() []string { return sortedMapKeys(c.models) }

// EventNames returns all registered native `@<Event>` names, sorted.
func (c *Catalog) EventNames() []string { return sortedMapKeys(c.events) }

// TransitionNames returns all registered `@transition:<preset>` names, sorted.
func (c *Catalog) TransitionNames() []string { return sortedMapKeys(c.transitions) }

// StylePropNames returns all `<style>` property keys accepted in base rules or
// pseudo-state blocks, sorted and de-duplicated.
func (c *Catalog) StylePropNames() []string {
	set := make(map[string]struct{}, len(c.styleProps)+len(c.pseudoProps))
	for k := range c.styleProps {
		set[k] = struct{}{}
	}
	for k := range c.pseudoProps {
		set[k] = struct{}{}
	}
	return sortedMapKeys(set)
}

// BaseStylePropNames returns `<style>` property keys accepted in base `.class` rules, sorted.
func (c *Catalog) BaseStylePropNames() []string { return sortedMapKeys(c.styleProps) }

// PseudoPropNames returns `<style>` property keys accepted in `&:state` blocks, sorted.
func (c *Catalog) PseudoPropNames() []string { return sortedMapKeys(c.pseudoProps) }

// PseudoStateNames returns all `&:<state>` pseudo-state names, sorted.
func (c *Catalog) PseudoStateNames() []string { return sortedMapKeys(c.pseudoStates) }

// ColorTokens returns every registered `$token` color with resolved dark/light
// RGBA previews, sorted by name.
func (c *Catalog) ColorTokens() []TokenColorInfo {
	names := sortedMapKeys(c.colorTokens)
	out := make([]TokenColorInfo, 0, len(names))
	for _, n := range names {
		out = append(out, c.tokenInfo(n, c.colorTokens[n]))
	}
	return out
}

// LookupColorToken returns the TokenColorInfo for a `$token` name ("$" optional).
func (c *Catalog) LookupColorToken(name string) (TokenColorInfo, bool) {
	key := normalizeTokenKey(name)
	expr, ok := c.colorTokens[key]
	if !ok {
		return TokenColorInfo{}, false
	}
	return c.tokenInfo(key, expr), true
}

// tokenInfo resolves a token's dark/light preview colors: by its own name for
// built-in (or runtime style.RegisterColorToken) tokens, otherwise by the
// built-in token its Go expression aliases. Unknown custom expressions resolve
// to the zero RGBA.
func (c *Catalog) tokenInfo(name, goExpr string) TokenColorInfo {
	info := TokenColorInfo{Name: name, GoExpr: goExpr}
	id, ok := style.ParseTokenColor(name)
	if !ok {
		for _, bt := range defaultColorTokens {
			if bt[1] == goExpr {
				id, ok = style.ParseTokenColor(bt[0])
				break
			}
		}
	}
	if ok {
		cv := style.TokenColor(id)
		info.DarkRGBA = cv.Resolve(style.DarkTokens())
		info.LightRGBA = cv.Resolve(style.LightTokens())
	}
	return info
}

// ResolveImportDir resolves a Go import path to a local source directory (go.work
// use/replace, go.mod replace, current-module subpackage, or $GOMODCACHE), the
// same lookup the compiler uses for cross-package `.gx` component signatures.
func ResolveImportDir(fromDir, importPath string) (string, bool) {
	return resolveLocalImportDir(fromDir, importPath)
}
