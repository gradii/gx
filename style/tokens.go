package style

import (
	"maps"
	"sync"
)

// Tokens defines a semantic design-system palette (dark, light, or custom game theme).
type Tokens struct {
	Name string

	SurfaceCanvas   RGBA
	SurfaceCard     RGBA
	SurfaceElevated RGBA
	SurfaceInput    RGBA
	SurfaceHover    RGBA
	SurfaceActive   RGBA

	TextPrimary   RGBA
	TextSecondary RGBA
	TextMuted     RGBA
	TextInverse   RGBA

	BorderSubtle  RGBA
	BorderDefault RGBA
	BorderFocus   RGBA

	AccentPrimary RGBA
	AccentHover   RGBA
	Success       RGBA
	Warning       RGBA
	Danger        RGBA

	RadiusSM int
	RadiusMD int
	RadiusLG int

	SpaceXS int
	SpaceSM int
	SpaceMD int
	SpaceLG int

	FontSizeSM int
	FontSizeMD int
	FontSizeLG int
	FontSizeXL int

	// Custom stores open user/game-registered color tokens created via RegisterColorToken.
	Custom map[TokenColorID]RGBA
}

// WithCustom returns a copy of t overriding a custom registered TokenColorID.
func (t Tokens) WithCustom(id TokenColorID, col RGBA) Tokens {
	cp := make(map[TokenColorID]RGBA, len(t.Custom)+1)
	for k, v := range t.Custom {
		cp[k] = v
	}
	cp[id] = col
	t.Custom = cp
	return t
}

// Equal reports whether t and other have identical built-in and custom token values.
func (t Tokens) Equal(other Tokens) bool {
	return t.Name == other.Name &&
		t.SurfaceCanvas == other.SurfaceCanvas &&
		t.SurfaceCard == other.SurfaceCard &&
		t.SurfaceElevated == other.SurfaceElevated &&
		t.SurfaceInput == other.SurfaceInput &&
		t.SurfaceHover == other.SurfaceHover &&
		t.SurfaceActive == other.SurfaceActive &&
		t.TextPrimary == other.TextPrimary &&
		t.TextSecondary == other.TextSecondary &&
		t.TextMuted == other.TextMuted &&
		t.TextInverse == other.TextInverse &&
		t.BorderSubtle == other.BorderSubtle &&
		t.BorderDefault == other.BorderDefault &&
		t.BorderFocus == other.BorderFocus &&
		t.AccentPrimary == other.AccentPrimary &&
		t.AccentHover == other.AccentHover &&
		t.Success == other.Success &&
		t.Warning == other.Warning &&
		t.Danger == other.Danger &&
		t.RadiusSM == other.RadiusSM &&
		t.RadiusMD == other.RadiusMD &&
		t.RadiusLG == other.RadiusLG &&
		t.SpaceXS == other.SpaceXS &&
		t.SpaceSM == other.SpaceSM &&
		t.SpaceMD == other.SpaceMD &&
		t.SpaceLG == other.SpaceLG &&
		t.FontSizeSM == other.FontSizeSM &&
		t.FontSizeMD == other.FontSizeMD &&
		t.FontSizeLG == other.FontSizeLG &&
		t.FontSizeXL == other.FontSizeXL &&
		maps.Equal(t.Custom, other.Custom)
}

// DarkTokens returns the built-in modern dark design tokens.
func DarkTokens() Tokens {
	return Tokens{
		Name:            "gx-dark",
		SurfaceCanvas:   Hex(0x0F1117),
		SurfaceCard:     Hex(0x181B24),
		SurfaceElevated: Hex(0x202430),
		SurfaceInput:    Hex(0x141720),
		SurfaceHover:    Hex(0x282D3C),
		SurfaceActive:   Hex(0x32384A),
		TextPrimary:     Hex(0xF1F5F9),
		TextSecondary:   Hex(0xCBD5E1),
		TextMuted:       Hex(0x64748B),
		TextInverse:     Hex(0x0F172A),
		BorderSubtle:    Hex(0x262B38),
		BorderDefault:   Hex(0x333A4B),
		BorderFocus:     Hex(0x6366F1),
		AccentPrimary:   Hex(0x6366F1),
		AccentHover:     Hex(0x818CF8),
		Success:         Hex(0x22C55E),
		Warning:         Hex(0xF59E0B),
		Danger:          Hex(0xEF4444),
		RadiusSM:        4,
		RadiusMD:        6,
		RadiusLG:        10,
		SpaceXS:         4,
		SpaceSM:         8,
		SpaceMD:         12,
		SpaceLG:         16,
		FontSizeSM:      12,
		FontSizeMD:      14,
		FontSizeLG:      16,
		FontSizeXL:      20,
	}
}

// LightTokens returns the built-in modern light design tokens.
func LightTokens() Tokens {
	return Tokens{
		Name:            "gx-light",
		SurfaceCanvas:   Hex(0xF8FAFC),
		SurfaceCard:     Hex(0xFFFFFF),
		SurfaceElevated: Hex(0xFFFFFF),
		SurfaceInput:    Hex(0xF1F5F9),
		SurfaceHover:    Hex(0xF1F5F9),
		SurfaceActive:   Hex(0xE2E8F0),
		TextPrimary:     Hex(0x0F172A),
		TextSecondary:   Hex(0x334155),
		TextMuted:       Hex(0x64748B),
		TextInverse:     Hex(0xFFFFFF),
		BorderSubtle:    Hex(0xE2E8F0),
		BorderDefault:   Hex(0xCBD5E1),
		BorderFocus:     Hex(0x4F46E5),
		AccentPrimary:   Hex(0x4F46E5),
		AccentHover:     Hex(0x4338CA),
		Success:         Hex(0x16A34A),
		Warning:         Hex(0xD97706),
		Danger:          Hex(0xDC2626),
		RadiusSM:        4,
		RadiusMD:        6,
		RadiusLG:        10,
		SpaceXS:         4,
		SpaceSM:         8,
		SpaceMD:         12,
		SpaceLG:         16,
		FontSizeSM:      12,
		FontSizeMD:      14,
		FontSizeLG:      16,
		FontSizeXL:      20,
	}
}

// ColorRef holds either a literal RGBA or a named TokenColorID resolved against
// the active Tokens palette during ThemeCache compilation and hot-swap.
type TokenColorID uint16

const (
	TokenColorLiteral TokenColorID = iota
	TokenSurfaceCanvas
	TokenSurfaceCard
	TokenSurfaceElevated
	TokenSurfaceInput
	TokenSurfaceHover
	TokenSurfaceActive
	TokenTextPrimary
	TokenTextSecondary
	TokenTextMuted
	TokenTextInverse
	TokenBorderSubtle
	TokenBorderDefault
	TokenBorderFocus
	TokenAccentPrimary
	TokenAccentHover
	TokenSuccess
	TokenWarning
	TokenDanger
	tokenFirstCustom TokenColorID = 64
)

type customTokenEntry struct {
	id       TokenColorID
	name     string
	fallback RGBA
}

var (
	customTokMu     sync.RWMutex
	nextCustomTokID = tokenFirstCustom
	customByName    = make(map[string]customTokenEntry)
	customByID      = make(map[TokenColorID]customTokenEntry)
)

// RegisterColorToken registers a custom design-system color token (e.g. "$brand.gold")
// usable in both Go `style.BgToken(id)` rules and `.gx` `<style>` blocks without
// modifying gx/style source code.
func RegisterColorToken(name string, fallback RGBA) TokenColorID {
	if name != "" && name[0] != '$' {
		name = "$" + name
	}
	customTokMu.Lock()
	defer customTokMu.Unlock()
	if existing, ok := customByName[name]; ok {
		return existing.id
	}
	id := nextCustomTokID
	nextCustomTokID++
	entry := customTokenEntry{id: id, name: name, fallback: fallback}
	customByName[name] = entry
	customByID[id] = entry
	return id
}

// ColorVal represents either a fixed RGBA literal or a semantic TokenColorID
// (such as `$surface.card` in a .gx <style> block).
type ColorVal struct {
	Token   TokenColorID
	Literal RGBA
	Alpha   float32 // 0 means 1.0 (unscaled)
}

func LiteralColor(c RGBA) ColorVal { return ColorVal{Token: TokenColorLiteral, Literal: c} }
func TokenColor(id TokenColorID) ColorVal {
	return ColorVal{Token: id}
}

// Resolve evaluates ColorVal against tok.
func (cv ColorVal) Resolve(tok Tokens) RGBA {
	var c RGBA
	switch cv.Token {
	case TokenSurfaceCanvas:
		c = tok.SurfaceCanvas
	case TokenSurfaceCard:
		c = tok.SurfaceCard
	case TokenSurfaceElevated:
		c = tok.SurfaceElevated
	case TokenSurfaceInput:
		c = tok.SurfaceInput
	case TokenSurfaceHover:
		c = tok.SurfaceHover
	case TokenSurfaceActive:
		c = tok.SurfaceActive
	case TokenTextPrimary:
		c = tok.TextPrimary
	case TokenTextSecondary:
		c = tok.TextSecondary
	case TokenTextMuted:
		c = tok.TextMuted
	case TokenTextInverse:
		c = tok.TextInverse
	case TokenBorderSubtle:
		c = tok.BorderSubtle
	case TokenBorderDefault:
		c = tok.BorderDefault
	case TokenBorderFocus:
		c = tok.BorderFocus
	case TokenAccentPrimary:
		c = tok.AccentPrimary
	case TokenAccentHover:
		c = tok.AccentHover
	case TokenSuccess:
		c = tok.Success
	case TokenWarning:
		c = tok.Warning
	case TokenDanger:
		c = tok.Danger
	case TokenColorLiteral:
		c = cv.Literal
	default:
		if tok.Custom != nil {
			if customCol, ok := tok.Custom[cv.Token]; ok {
				c = customCol
				break
			}
		}
		customTokMu.RLock()
		entry, ok := customByID[cv.Token]
		customTokMu.RUnlock()
		if ok {
			c = entry.fallback
		} else {
			c = cv.Literal
		}
	}
	if cv.Alpha > 0 && cv.Alpha < 1 {
		c = c.WithAlpha(cv.Alpha)
	}
	return c
}

// ParseTokenColor maps a .gx <style> token name (e.g. "$surface.card") to a TokenColorID.
func ParseTokenColor(name string) (TokenColorID, bool) {
	switch name {
	case "$surface.canvas":
		return TokenSurfaceCanvas, true
	case "$surface.card":
		return TokenSurfaceCard, true
	case "$surface.elevated":
		return TokenSurfaceElevated, true
	case "$surface.input":
		return TokenSurfaceInput, true
	case "$surface.hover":
		return TokenSurfaceHover, true
	case "$surface.active":
		return TokenSurfaceActive, true
	case "$text.primary":
		return TokenTextPrimary, true
	case "$text.secondary":
		return TokenTextSecondary, true
	case "$text.muted":
		return TokenTextMuted, true
	case "$text.inverse":
		return TokenTextInverse, true
	case "$border.subtle":
		return TokenBorderSubtle, true
	case "$border.default":
		return TokenBorderDefault, true
	case "$border.focus":
		return TokenBorderFocus, true
	case "$accent.primary":
		return TokenAccentPrimary, true
	case "$accent.hover":
		return TokenAccentHover, true
	case "$success":
		return TokenSuccess, true
	case "$warning":
		return TokenWarning, true
	case "$danger":
		return TokenDanger, true
	default:
		customTokMu.RLock()
		entry, ok := customByName[name]
		customTokMu.RUnlock()
		if ok {
			return entry.id, true
		}
		return TokenColorLiteral, false
	}
}
