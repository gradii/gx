package schema_test

import (
	"testing"

	"github.com/gradii/gx/schema"
)

func TestParseShortcutAndFormatDisplayAcrossPlatforms(t *testing.T) {
	cases := []struct {
		spec       string
		wantKey    string
		wantDarwin string
		wantLinux  string
	}{
		{"CmdOrCtrl+Shift+k", "K", "⇧⌘K", "Ctrl+Shift+K"},
		{"ctrl+alt+backspace", "Backspace", "⌃⌥⌫", "Ctrl+Alt+Backspace"},
		{"CmdOrCtrl+/", "/", "⌘/", "Ctrl+/"},
		{"CmdOrCtrl++", "+", "⌘+", "Ctrl++"},
		{"CmdOrCtrl+Plus", "+", "⌘+", "Ctrl++"},
		{"Escape", "Escape", "⎋", "Esc"},
		{"f5", "F5", "F5", "F5"},
		{"Alt+ArrowRight", "ArrowRight", "⌥→", "Alt+ArrowRight"},
		{"?", "?", "?", "?"},
	}

	for _, tc := range cases {
		chord, err := schema.ParseShortcut(tc.spec)
		if err != nil {
			t.Fatalf("ParseShortcut(%q) unexpected error: %v", tc.spec, err)
		}
		if chord.Key != tc.wantKey {
			t.Fatalf("ParseShortcut(%q).Key = %q, want %q", tc.spec, chord.Key, tc.wantKey)
		}
		if got := chord.FormatDisplay("darwin"); got != tc.wantDarwin {
			t.Fatalf("ParseShortcut(%q).FormatDisplay(darwin) = %q, want %q", tc.spec, got, tc.wantDarwin)
		}
		if got := chord.FormatDisplay("linux"); got != tc.wantLinux {
			t.Fatalf("ParseShortcut(%q).FormatDisplay(linux) = %q, want %q", tc.spec, got, tc.wantLinux)
		}
	}

	for _, bad := range []string{"", "   ", "CmdOrCtrl+", "Ctrl+Shift", "Ctrl+A+B", "Ctrl+NotAKey"} {
		if _, err := schema.ParseShortcut(bad); err == nil {
			t.Fatalf("expected ParseShortcut(%q) to return an error", bad)
		}
	}
}

func TestShortcutChordMatchOSAndNonLatinPhysicalFallback(t *testing.T) {
	palette := schema.MustParseShortcut("CmdOrCtrl+K")

	// macOS expects Meta, rejects Ctrl:
	if !palette.MatchForOS(schema.KeyEvent{Key: "K", Meta: true}, "darwin") {
		t.Fatal("expected CmdOrCtrl+K to match Meta+K on darwin")
	}
	if palette.MatchForOS(schema.KeyEvent{Key: "K", Ctrl: true}, "darwin") {
		t.Fatal("expected CmdOrCtrl+K NOT to match Ctrl+K on darwin")
	}

	// Linux/Windows expects Ctrl, rejects Meta:
	if !palette.MatchForOS(schema.KeyEvent{Key: "K", Ctrl: true}, "linux") {
		t.Fatal("expected CmdOrCtrl+K to match Ctrl+K on linux")
	}
	if palette.MatchForOS(schema.KeyEvent{Key: "K", Meta: true}, "linux") {
		t.Fatal("expected CmdOrCtrl+K NOT to match Meta+K on linux")
	}

	// Non-Latin IME layout (e.g. Cyrillic "Л" on physical US "K" key):
	// Fallback to Physical MUST succeed when Ctrl/Meta is held, and MUST NOT trigger without Ctrl/Meta!
	nonLatinCmd := schema.KeyEvent{Key: "Л", Physical: "K", Meta: true}
	if !palette.MatchForOS(nonLatinCmd, "darwin") {
		t.Fatal("expected non-Latin layout Meta+Physical(K) to match CmdOrCtrl+K")
	}
	bareChord := schema.MustParseShortcut("K")
	if bareChord.MatchForOS(schema.KeyEvent{Key: "Л", Physical: "K"}, "darwin") {
		t.Fatal("bare single-key shortcut must not match Physical fallback without Ctrl/Meta")
	}

	// Bare shifted punctuation "?" naturally carries Shift=true on US keyboards:
	help := schema.MustParseShortcut("?")
	if !help.MatchForOS(schema.KeyEvent{Key: "?", Text: "?", Shift: true}, "darwin") {
		t.Fatal("expected '?' chord to match Shift+'?' key event")
	}
}

func BenchmarkKeyEventConsumeZeroAlloc(b *testing.B) {
	var consumed bool
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		consumed = false
		ev := (schema.KeyEvent{Key: "K", Meta: true}).BindConsumedFlag(&consumed)
		if ev.IsConsumed() {
			b.Fatal("unexpected initial consumed")
		}
		ev.Consume()
		if !ev.IsConsumed() || !consumed {
			b.Fatal("expected consumed flag mutated in place")
		}
	}
}
