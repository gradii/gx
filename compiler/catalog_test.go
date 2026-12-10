package compiler

import (
	"fmt"
	"strings"
	"testing"
)

func TestOpenCatalogCustomWidgetsPropsModelsEventsTokensAndStyleRules(t *testing.T) {
	base := DefaultCatalog()
	cat := base.Clone()

	// Register custom native widget, prop, two-way model, event, transition, color token, and <style> rules
	// from hypothetical third-party packages — zero compiler source edits required.
	cat.RegisterWidget("RadarCanvas", WidgetSpec{
		SchemaExpr:   "radar.Widget",
		DefaultProps: map[string]string{"radar.PropAntialias": "true"},
		NamedSubSlot: map[string]string{"Legend": "radar.SubSlotLegend"},
		NeedsPkg:     "example.com/radar",
	})
	cat.RegisterWidgetProp("sweepAngle", PropSpec{
		SchemaExpr: "radar.PropSweepAngle",
		GoType:     "float64",
		HostSetter: "SetFloat",
		NeedsPkg:   "example.com/radar",
	})
	cat.RegisterWidgetProp(" blipSet", PropSpec{}) // ensure exact key isolation
	cat.RegisterWidgetProp("blipSet", PropSpec{
		SchemaExpr: "radar.PropBlipSet",
		GoType:     "radar.BlipSet",
		NotEqFmt:   "!radar.EqualBlips(%s, %s)",
		NeedsPkg:   "example.com/radar",
	})
	cat.RegisterWidgetModel("Zoom", "radar.ModelZoom", "example.com/radar")
	cat.RegisterWidgetEvent("Ping", EventSpec{
		SchemaExpr:  "radar.EvPing",
		IsAction:    false,
		PayloadType: "radar.PingEvent",
		NeedsPkg:    "example.com/radar",
	})
	cat.RegisterTransition("warp", TransitionPresetSpec{
		EmitFmt:  "radar.WarpTransition(%s)",
		NeedsPkg: "example.com/radar",
	})
	cat.RegisterColorToken("$brand.gold", "brand.TokenGold", "example.com/brand")
	cat.RegisterColorToken("brand.cyan", "brand.TokenCyan", "example.com/brand")
	cat.RegisterStyleProp("glow", func(val string, _ *Catalog) (string, error) {
		return fmt.Sprintf("brand.Glow(%s)", val), nil
	})
	cat.RegisterPseudoState("armed", "brand.OnArmed")
	cat.RegisterPseudoProp("outline", func(val string, c *Catalog) (string, error) {
		_, expr, err := CompileColorExpr(val, c)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("brand.StateOutline(%s)", expr), nil
	})

	// Ensure DefaultCatalog was NOT mutated by Clone modifications.
	if _, leaked := base.LookupWidget("RadarCanvas"); leaked {
		t.Fatal("Catalog.Clone leaked RegisterWidget mutation back into base catalog")
	}
	if _, leaked := base.LookupColorToken("$brand.gold"); leaked {
		t.Fatal("Catalog.Clone leaked RegisterColorToken mutation back into base catalog")
	}
	if fSpec, ok := cat.LookupWidget("Foldable"); ok {
		fSpec.NamedSubSlot["Extra"] = "runtime.SubSlotHeader"
	}
	if origFold, ok := base.LookupWidget("Foldable"); ok {
		if _, leaked := origFold.NamedSubSlot["Extra"]; leaked {
			t.Fatal("Catalog.Clone shallow-copied WidgetSpec.NamedSubSlot map")
		}
	}

	const src = `package hud

component (u *RadarHUD) RadarHUD(
	in Angle: float64 = 45.0,
	model Zoom: float64 = 1.0,
) state {
	<style>
		.hud {
			bg: $brand.gold;
			color: $brand.cyan;
			glow: 12;
			&:armed { outline: $brand.gold; }
		}
	</style>

	<RadarCanvas
		class="hud"
		sweepAngle={u.Angle.Get()}
		blipSet={u.blips()}
		model:Zoom={u.Zoom}
		@transition:warp=200ms
		@Ping={u.onPing($event)}
	>
		<:Legend>
			<Label text="Contacts" />
		</:Legend>
	</RadarCanvas>
}
`
	res, err := CompileFileWithOptions("radar_hud.gx", []byte(src), CompileOptions{Catalog: cat})
	if err != nil {
		t.Fatalf("CompileFileWithOptions with extended Catalog failed: %v", err)
	}
	mustParseValidGo(t, "radar_hud_gx.go", res.GoCode)
	code := string(res.GoCode)

	for _, needle := range []string{
		`"example.com/radar"`,
		`"example.com/brand"`,
		`"github.com/gradii/gx/runtime"`,
		"style.BgToken(brand.TokenGold)",
		"style.FontColorToken(brand.TokenCyan)",
		"brand.Glow(12)",
		"brand.OnArmed(brand.StateOutline(brand.TokenGold))",
		"m.ElemBegin(radar.Widget)",
		"runtime.SetStatic(m, _b.n0, radar.PropAntialias, true)",
		"runtime.BindModel(m, _b.n0, radar.ModelZoom, u.Zoom)",
		"runtime.On(m, _b.n0, radar.EvPing, func(_ev radar.PingEvent)",
		"radar.WarpTransition(200 * 1_000_000)",
		"m.SubSlotBegin(radar.SubSlotLegend)",
		"!radar.EqualBlips(_v1, _b.prev1)",
		"radar.PropBlipSet.Apply(_host, _b.n0, _v1)",
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("generated code missing custom Catalog output %q:\n%s", needle, code)
		}
	}
}
