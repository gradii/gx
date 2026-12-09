package style

import "testing"

func TestTailwindMergeClassCascade(t *testing.T) {
	// Base button class defines padding (8, 16), radius 6, font-size 14, and card background.
	baseBtn := NewClass("btn",
		PaddingXY(16, 8),
		Radius(6),
		FontSize(14),
		BgToken(TokenSurfaceCard),
		OnHover(StateBgToken(TokenSurfaceHover)),
	)
	// Caller override class ONLY defines danger background and horizontal padding 24.
	dangerOverride := NewClass("danger",
		BgToken(TokenDanger),
		PaddingX(24),
	)

	_, states := MergeClasses(baseBtn, dangerOverride)
	base := states[StateBase]
	dark := DarkTokens()

	if got := base.Bg.Resolve(dark); got != dark.Danger {
		t.Fatalf("expected bg overridden to Danger %+v, got %+v", dark.Danger, got)
	}
	// Radius 6, FontSize 14, and Top/Bottom padding 8 MUST be preserved!
	if base.Radius != RadiiAll(6) {
		t.Fatalf("expected radius 6 preserved, got %+v", base.Radius)
	}
	if base.FontSize != 14 {
		t.Fatalf("expected font-size 14 preserved, got %d", base.FontSize)
	}
	if base.Padding != (Insets{Left: 24, Top: 8, Right: 24, Bottom: 8}) {
		t.Fatalf("expected PaddingX(24) to preserve vertical padding 8, got %+v", base.Padding)
	}
	// Hover state from baseBtn must also survive if dangerOverride didn't touch hover.
	if got := states[StateHover].Bg.Resolve(dark); got != dark.SurfaceHover {
		t.Fatalf("expected hover bg preserved, got %+v", got)
	}
}
