package style

import (
	"math"
	"testing"
)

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

func TestNineSliceStyleRulesAndMergeCascade(t *testing.T) {
	intrinsicCard := NewClass("oni.card",
		NineSlice("basic_bg_slices"),
		PaddingXY(12, 8),
	)
	base := intrinsicCard.Base()
	if (base.Mask & VisHasTexture9Slice) == 0 {
		t.Fatal("expected VisHasTexture9Slice set by NineSlice")
	}
	if base.Texture9Slice != "basic_bg_slices" || base.HasExplicitPatch {
		t.Fatalf("expected intrinsic 9-slice without explicit patch margins, got tex=%q explicit=%v",
			base.Texture9Slice, base.HasExplicitPatch)
	}
	if base.NoDrawCenter {
		t.Fatal("expected default NineSlice to draw center (NoDrawCenter=false)")
	}

	explicitFrame := NewClass("oni.frame",
		NineSlice("frame_slices", Insets{Left: 6, Top: 8, Right: 10, Bottom: 12}),
		NineSliceStretch(StretchTile, StretchTileFit),
		NineSliceDrawCenter(false),
		Bg(Hex(0x151F2E)),
		OnHover(
			StateNineSlice("frame_hover", InsetsAll(4)),
			StateNineSliceStretch(StretchTile, StretchTile),
			StateNineSliceDrawCenter(true),
			StateNineSliceTintToken(TokenAccentPrimary),
		),
		OnPressed(
			StateNineSlice("frame_pressed"),
			StateNineSliceTint(Hex(0xFF80AA)),
		),
	)

	// Bg-only override must NOT set VisHasNineSliceTint; NineSliceTintToken sets it independently.
	bgAndPadOverride := NewClass("oni.fallback_bg",
		BgToken(TokenDanger),
		PaddingX(20),
	)

	_, mergedWithoutTint := MergeClasses(intrinsicCard, explicitFrame, bgAndPadOverride)
	if (mergedWithoutTint[StateBase].Mask & VisHasNineSliceTint) != 0 {
		t.Fatal("Bg/BgToken must NOT set VisHasNineSliceTint on pre-colored 9-slice panels")
	}

	tintOverride := NewClass("oni.mask_tint",
		NineSliceTintToken(TokenSurfaceCard),
	)
	_, merged := MergeClasses(intrinsicCard, explicitFrame, bgAndPadOverride, tintOverride)
	mBase := merged[StateBase]
	if mBase.Texture9Slice != "frame_slices" || !mBase.HasExplicitPatch {
		t.Fatalf("expected explicit 9-slice preserved across Bg/Tint/Padding override, got %+v", mBase)
	}
	if mBase.PatchMargins != (Insets{Left: 6, Top: 8, Right: 10, Bottom: 12}) {
		t.Fatalf("unexpected PatchMargins: %+v", mBase.PatchMargins)
	}
	if mBase.AxisStretchH != StretchTile || mBase.AxisStretchV != StretchTileFit {
		t.Fatalf("expected StretchTile / StretchTileFit, got h=%v v=%v", mBase.AxisStretchH, mBase.AxisStretchV)
	}
	if !mBase.NoDrawCenter {
		t.Fatal("expected NineSliceDrawCenter(false) preserved as NoDrawCenter=true")
	}
	if mBase.Padding != (Insets{Left: 20, Top: 8, Right: 20, Bottom: 8}) {
		t.Fatalf("expected Padding merged to {20,8,20,8}, got %+v", mBase.Padding)
	}
	dark := DarkTokens()
	if got := mBase.Bg.Resolve(dark); got != dark.Danger {
		t.Fatalf("expected fallback Bg overridden to Danger, got %+v", got)
	}
	if (mBase.Mask&VisHasNineSliceTint) == 0 || mBase.NineSliceTint.Resolve(dark) != dark.SurfaceCard {
		t.Fatalf("expected NineSliceTint resolved to SurfaceCard independently of Bg, got %+v", mBase.NineSliceTint.Resolve(dark))
	}

	mHover := merged[StateHover]
	if mHover.Texture9Slice != "frame_hover" || !mHover.HasExplicitPatch || mHover.PatchMargins != InsetsAll(4) {
		t.Fatalf("unexpected hover 9-slice state: %+v", mHover)
	}
	if mHover.NoDrawCenter {
		t.Fatal("expected hover StateNineSliceDrawCenter(true) to override base NoDrawCenter=true")
	}
	if mHover.AxisStretchH != StretchTile || mHover.AxisStretchV != StretchTile {
		t.Fatalf("unexpected hover stretch modes: h=%v v=%v", mHover.AxisStretchH, mHover.AxisStretchV)
	}
	if (mHover.Mask&VisHasNineSliceTint) == 0 || mHover.NineSliceTint.Resolve(dark) != dark.AccentPrimary {
		t.Fatalf("unexpected hover NineSliceTint: %+v", mHover.NineSliceTint.Resolve(dark))
	}

	mPressed := merged[StatePressed]
	if mPressed.Texture9Slice != "frame_pressed" || mPressed.HasExplicitPatch {
		t.Fatalf("expected pressed 9-slice without margins to reset HasExplicitPatch=false, got %+v", mPressed)
	}
	if (mPressed.Mask&VisHasNineSliceTint) == 0 || mPressed.NineSliceTint.Resolve(dark) != Hex(0xFF80AA) {
		t.Fatalf("unexpected pressed literal NineSliceTint: %+v", mPressed.NineSliceTint.Resolve(dark))
	}
}

func TestEqVec2AndEqRectNaNSafety(t *testing.T) {
	nan := float32(math.NaN())
	if !EqVec2(V2(nan, 10), V2(nan, 10)) {
		t.Fatal("expected EqVec2 to treat NaN == NaN as equal")
	}
	if EqVec2(V2(nan, 10), V2(5, 10)) {
		t.Fatal("expected EqVec2(NaN, 5) to be false")
	}
	r1 := Rect{Pos: V2(nan, 4), Size: V2(20, nan)}
	r2 := Rect{Pos: V2(nan, 4), Size: V2(20, nan)}
	if !EqRect(r1, r2) {
		t.Fatal("expected EqRect to treat NaN == NaN as equal")
	}
}
