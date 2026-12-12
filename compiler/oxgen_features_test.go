package compiler

import (
	"strings"
	"testing"
)

func TestCompileNineSliceStyleRulesAndFormatIdempotency(t *testing.T) {
	const src = `package oxui

component (u *KButton) KButton(
	in Label: string = "Construct",
) {
	<style>
		.kbtn {
			nine-slice: "btn_bg_normal" 6 8 6 10;
			nine-slice-center: true;
			nine-slice-stretch: tile tile-fit;
			nine-slice-tint: $surface.card;
			padding: 6 14;
			bg: #151F2E;
			&:hover { nine-slice: "btn_bg_hover"; nine-slice-stretch: tile; nine-slice-tint: $surface.hover; bg: $surface.hover; }
			&:pressed { nine-slice: "btn_bg_down" 8; nine-slice-center: false; tint: #FF80AA; }
			&:focus { nine-slice: "btn_bg_focus" 4 6; nine-slice-tint: $border.focus; }
			&:disabled { nine-slice: "btn_bg_disabled"; tint: #80808080; }
			&:selected { nine-slice: "btn_bg_selected"; tint: $accent.primary; }
		}
		.lit-tint {
			nine-slice: "mask_box";
			tint: #336699;
		}
	</style>

	<Button class="kbtn" label={u.Label.Get()} />
}
`
	res, err := CompileFile("k_button.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "k_button_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, want := range []string{
		`style.NineSlice("btn_bg_normal", style.Insets{Left: 6, Top: 8, Right: 6, Bottom: 10})`,
		`style.NineSliceDrawCenter(true)`,
		`style.NineSliceStretch(style.StretchTile, style.StretchTileFit)`,
		`style.NineSliceTintToken(style.TokenSurfaceCard)`,
		`style.Bg(style.Hex(0x151F2E))`,
		`style.OnHover(style.StateNineSlice("btn_bg_hover"), style.StateNineSliceStretch(style.StretchTile, style.StretchTile), style.StateNineSliceTintToken(style.TokenSurfaceHover), style.StateBgToken(style.TokenSurfaceHover))`,
		`style.OnPressed(style.StateNineSlice("btn_bg_down", style.InsetsAll(8)), style.StateNineSliceDrawCenter(false), style.StateNineSliceTint(style.Hex(0xFF80AA)))`,
		`style.OnFocused(style.StateNineSlice("btn_bg_focus", style.InsetsXY(6, 4)), style.StateNineSliceTintToken(style.TokenBorderFocus))`,
		`style.OnDisabled(style.StateNineSlice("btn_bg_disabled"), style.StateNineSliceTint(style.HexA(0x80808080)))`,
		`style.OnSelected(style.StateNineSlice("btn_bg_selected"), style.StateNineSliceTintToken(style.TokenAccentPrimary))`,
		`style.NineSliceTint(style.Hex(0x336699))`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("generated Go code missing %q:\n%s", want, code)
		}
	}

	fmt1, err := Format("k_button.gx", []byte(src))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	fmt2, err := Format("k_button.gx", fmt1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if string(fmt1) != string(fmt2) {
		t.Fatalf("Format is not idempotent:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", string(fmt1), string(fmt2))
	}

	// Verify invalid nine-slice syntax produces clean diagnostics.
	badCases := []struct {
		name string
		rule string
		want string
	}{
		{"empty_key", `nine-slice: "";`, "must not be empty"},
		{"bad_margins_arity", `nine-slice: "tex" 1 2 3;`, "0, 1, 2, or 4 integer margins"},
		{"negative_margin", `nine-slice: "tex" -2;`, "must be >= 0"},
		{"bad_center", `nine-slice-center: maybe;`, "expects true or false"},
		{"bad_stretch", `nine-slice-stretch: diagonal;`, "expects stretch, tile, or tile-fit"},
		{"bad_tint", `nine-slice-tint: not-a-color;`, "invalid color literal or $token"},
	}
	for _, tc := range badCases {
		badSrc := `package oxui
component (u *Bad) Bad() {
	<style>
		.x { ` + tc.rule + ` }
	</style>
	<Panel class="x" />
}
`
		if _, err := CompileFile("bad.gx", []byte(badSrc)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("case %s: expected error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestCompileNinePatchRectFreeCanvasPropsTweensAndPointerEvents(t *testing.T) {
	const src = `package oxui

import (
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

component (u *SkillGraph) SkillGraph(
	in Pan: style.Vec2 = style.V2(0, 0),
	in Zoom: style.Vec2 = style.V2(1, 1),
	in NodeSize: style.Vec2 = style.V2(120, 64),
	in Angle: float64 = 0,
	in Region: style.Rect = style.Rect{},
	out Moved(ev schema.PointerEvent),
	out Zoomed(ev schema.WheelEvent),
) {
	<Control
		expand="both"
		clip=true
		@PointerMove={u.Moved.Emit($event)}
		@Wheel={u.Zoomed.Emit($event)}
	>
		<Control
			pos={u.Pan.Get()}
			@tween:pos="120ms cubic out"
			scale={u.Zoom.Get()}
			@tween:scale="100ms quad out"
			pivot={style.V2(60, 32)}
			rotation={u.Angle.Get()}
		>
			<NinePatchRect
				texture="skill_node_bg"
				size={u.NodeSize.Get()}
				@tween:size="80ms"
				patchMargins={style.InsetsAll(8)}
				regionRect={u.Region.Get()}
				drawCenter=false
				axisStretchH=1
				axisStretchV=2
			/>
		</Control>
		<Portal layer="hud">
			<Label text="HUD Overlay" />
		</Portal>
	</Control>
}
`
	res, err := CompileFile("skill_graph.gx", []byte(src))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	mustParseValidGo(t, "skill_graph_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, want := range []string{
		`schema.EvPointerMove`,
		`schema.EvWheel`,
		`schema.PropPos.ID`,
		`schema.PropScale.ID`,
		`schema.PropSize.ID`,
		`schema.PropPivot`,
		`schema.PropRotation.ID`,
		`schema.PropPatchMargins`,
		`schema.PropRegionRect`,
		`schema.PropDrawCenter`,
		`schema.PropAxisStretchH`,
		`schema.PropAxisStretchV`,
		`anim.PositionVec2To(`,
		`anim.ScaleVec2To(`,
		`anim.SizeVec2To(`,
		`!style.EqVec2(`,
		`!style.EqRect(`,
		`m.MountPortal("hud"`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("generated Go code missing %q:\n%s", want, code)
		}
	}
}
