package schema

import (
	"fmt"
	stdruntime "runtime"
	"strconv"
	"strings"
)

// ShortcutChord represents a parsed keyboard shortcut combination (e.g. "CmdOrCtrl+Shift+K").
type ShortcutChord struct {
	Key       string
	Ctrl      bool
	Shift     bool
	Alt       bool
	Meta      bool
	CmdOrCtrl bool
}

// ParseShortcut parses a human-readable chord specification such as "CmdOrCtrl+Shift+K",
// "Ctrl+S", "Alt+1", "F5", "Escape", "CmdOrCtrl+/", or "CmdOrCtrl++" into a ShortcutChord.
func ParseShortcut(spec string) (ShortcutChord, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return ShortcutChord{}, fmt.Errorf("schema.ParseShortcut: empty shortcut specification")
	}

	var chord ShortcutChord
	var hasKey bool

	tokens := splitShortcutTokens(trimmed)
	for _, raw := range tokens {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			return ShortcutChord{}, fmt.Errorf("schema.ParseShortcut(%q): empty token", spec)
		}
		lower := strings.ToLower(tok)
		if len(tok) > 1 {
			switch lower {
			case "ctrl", "control":
				chord.Ctrl = true
				continue
			case "shift":
				chord.Shift = true
				continue
			case "alt", "opt", "option":
				chord.Alt = true
				continue
			case "meta", "cmd", "command", "super", "win":
				chord.Meta = true
				continue
			case "cmdorctrl", "mod", "primary":
				chord.CmdOrCtrl = true
				continue
			}
		}
		if hasKey {
			return ShortcutChord{}, fmt.Errorf("schema.ParseShortcut(%q): multiple non-modifier keys (%q and %q)", spec, chord.Key, tok)
		}
		canon, ok := canonicalizeKeyToken(tok)
		if !ok {
			return ShortcutChord{}, fmt.Errorf("schema.ParseShortcut(%q): unrecognized key %q", spec, tok)
		}
		chord.Key = canon
		hasKey = true
	}

	if !hasKey {
		return ShortcutChord{}, fmt.Errorf("schema.ParseShortcut(%q): missing target key", spec)
	}
	return chord, nil
}

// MustParseShortcut parses spec via ParseShortcut and panics if invalid.
func MustParseShortcut(spec string) ShortcutChord {
	c, err := ParseShortcut(spec)
	if err != nil {
		panic(err.Error())
	}
	return c
}

// IsZero reports whether c holds no target key.
func (c ShortcutChord) IsZero() bool {
	return c.Key == ""
}

// HasCommandMod reports whether c requires Ctrl, Meta, Alt, or CmdOrCtrl.
func (c ShortcutChord) HasCommandMod() bool {
	return c.Ctrl || c.Meta || c.Alt || c.CmdOrCtrl
}

// Match reports whether ev satisfies c on the current runtime.GOOS.
// When Ctrl or Meta is active and ev.Key does not match (for example under a non-Latin
// keyboard layout), Match automatically falls back to ev.Physical.
func (c ShortcutChord) Match(ev KeyEvent) bool {
	return c.MatchForOS(ev, stdruntime.GOOS)
}

// MatchForOS reports whether ev satisfies c on goos ("darwin", "linux", "windows", etc.).
func (c ShortcutChord) MatchForOS(ev KeyEvent, goos string) bool {
	if c.IsZero() {
		return false
	}
	wantCtrl := c.Ctrl || (c.CmdOrCtrl && goos != "darwin")
	wantMeta := c.Meta || (c.CmdOrCtrl && goos == "darwin")
	if ev.Ctrl != wantCtrl || ev.Meta != wantMeta || ev.Alt != c.Alt {
		return false
	}
	keyMatched := equalCanonicalKey(ev.Key, c.Key)
	physMatched := !keyMatched && (ev.Ctrl || ev.Meta) && ev.Physical != "" && equalCanonicalKey(ev.Physical, c.Key)
	if !keyMatched && !physMatched {
		return false
	}
	if ev.Shift != c.Shift {
		// Bare shifted punctuation chords like "?" or "+" naturally arrive with Shift=true on US keyboards.
		if keyMatched && !c.Shift && !wantCtrl && !wantMeta && !c.Alt && isShiftedPunctuationKey(c.Key) {
			return true
		}
		return false
	}
	return true
}

// ToKeyEvent synthesizes a normalized KeyEvent that satisfies c on goos (defaults to runtime.GOOS).
func (c ShortcutChord) ToKeyEvent(goos ...string) KeyEvent {
	if c.IsZero() {
		return KeyEvent{}
	}
	targetOS := stdruntime.GOOS
	if len(goos) > 0 && goos[0] != "" {
		targetOS = goos[0]
	}
	ctrl := c.Ctrl || (c.CmdOrCtrl && targetOS != "darwin")
	meta := c.Meta || (c.CmdOrCtrl && targetOS == "darwin")
	var txt string
	if !ctrl && !meta && !c.Alt && len(c.Key) == 1 {
		txt = c.Key
	}
	return KeyEvent{
		Key:      c.Key,
		Physical: c.Key,
		Text:     txt,
		Shift:    c.Shift,
		Ctrl:     ctrl,
		Alt:      c.Alt,
		Meta:     meta,
	}
}

// FormatDisplay formats c for UI badges (e.g. "⌘⇧K" on darwin, "Ctrl+Shift+K" elsewhere).
func (c ShortcutChord) FormatDisplay(goos ...string) string {
	if c.IsZero() {
		return ""
	}
	targetOS := stdruntime.GOOS
	if len(goos) > 0 && goos[0] != "" {
		targetOS = goos[0]
	}
	ctrl := c.Ctrl || (c.CmdOrCtrl && targetOS != "darwin")
	meta := c.Meta || (c.CmdOrCtrl && targetOS == "darwin")

	if targetOS == "darwin" {
		var b strings.Builder
		if ctrl {
			b.WriteString("⌃")
		}
		if c.Alt {
			b.WriteString("⌥")
		}
		if c.Shift {
			b.WriteString("⇧")
		}
		if meta {
			b.WriteString("⌘")
		}
		b.WriteString(darwinKeyGlyph(c.Key))
		return b.String()
	}

	parts := make([]string, 0, 5)
	if ctrl {
		parts = append(parts, "Ctrl")
	}
	if c.Alt {
		parts = append(parts, "Alt")
	}
	if c.Shift {
		parts = append(parts, "Shift")
	}
	if meta {
		parts = append(parts, "Meta")
	}
	parts = append(parts, standardKeyLabel(c.Key))
	return strings.Join(parts, "+")
}

func splitShortcutTokens(spec string) []string {
	if spec == "+" {
		return []string{"+"}
	}
	var out []string
	start := 0
	for i := 0; i < len(spec); i++ {
		if spec[i] == '+' {
			// A '+' right after another '+' (e.g. "CmdOrCtrl++") is the '+' key itself.
			if i == start && i == len(spec)-1 {
				out = append(out, "+")
				return out
			}
			out = append(out, spec[start:i])
			start = i + 1
		}
	}
	out = append(out, spec[start:])
	return out
}

func canonicalizeKeyToken(tok string) (string, bool) {
	if len(tok) == 1 {
		ch := tok[0]
		switch {
		case ch >= 'a' && ch <= 'z':
			return string(ch - ('a' - 'A')), true
		case ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
			return tok, true
		case strings.IndexByte("/-=[]\\;',.`~+*?!@#$%^&()_{}|:\"<>", ch) >= 0:
			return tok, true
		default:
			return "", false
		}
	}

	lower := strings.ToLower(tok)
	if len(lower) >= 2 && lower[0] == 'f' {
		if n, err := strconv.Atoi(lower[1:]); err == nil && n >= 1 && n <= 35 {
			return "F" + strconv.Itoa(n), true
		}
	}

	switch lower {
	case "esc", "escape":
		return "Escape", true
	case "enter", "return":
		return "Enter", true
	case "tab":
		return "Tab", true
	case "space", "spacebar":
		return "Space", true
	case "backspace":
		return "Backspace", true
	case "del", "delete":
		return "Delete", true
	case "ins", "insert":
		return "Insert", true
	case "home":
		return "Home", true
	case "end":
		return "End", true
	case "pgup", "pageup":
		return "PageUp", true
	case "pgdn", "pagedown":
		return "PageDown", true
	case "up", "arrowup":
		return "ArrowUp", true
	case "down", "arrowdown":
		return "ArrowDown", true
	case "left", "arrowleft":
		return "ArrowLeft", true
	case "right", "arrowright":
		return "ArrowRight", true
	case "pause":
		return "Pause", true
	case "print", "printscreen":
		return "Print", true
	case "menu", "contextmenu":
		return "Menu", true
	case "plus":
		return "+", true
	case "minus":
		return "-", true
	case "equal", "equals":
		return "=", true
	case "slash":
		return "/", true
	case "backslash":
		return "\\", true
	case "comma":
		return ",", true
	case "period", "dot":
		return ".", true
	case "semicolon":
		return ";", true
	case "quote", "apostrophe":
		return "'", true
	case "backquote", "grave":
		return "`", true
	case "bracketleft":
		return "[", true
	case "bracketright":
		return "]", true
	default:
		return "", false
	}
}

func equalCanonicalKey(a, b string) bool {
	if a == b {
		return true
	}
	if len(a) == 1 && len(b) == 1 {
		ca, cb := a[0], b[0]
		if ca >= 'a' && ca <= 'z' {
			ca -= 'a' - 'A'
		}
		if cb >= 'a' && cb <= 'z' {
			cb -= 'a' - 'A'
		}
		return ca == cb
	}
	return strings.EqualFold(a, b)
}

func isShiftedPunctuationKey(k string) bool {
	return len(k) == 1 && strings.IndexByte("~!@#$%^&*()_+{}|:\"<>?", k[0]) >= 0
}

func darwinKeyGlyph(k string) string {
	switch k {
	case "Escape":
		return "⎋"
	case "Enter":
		return "↩"
	case "Tab":
		return "⇥"
	case "Backspace":
		return "⌫"
	case "Delete":
		return "⌦"
	case "ArrowUp":
		return "↑"
	case "ArrowDown":
		return "↓"
	case "ArrowLeft":
		return "←"
	case "ArrowRight":
		return "→"
	default:
		return k
	}
}

func standardKeyLabel(k string) string {
	if k == "Escape" {
		return "Esc"
	}
	return k
}
