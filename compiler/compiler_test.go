package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleShopGX = `package shop

import "fmt"

component (u *Badge) Badge(
	in Text: string = "NEW",
) {
	<style>
		.pill { padding: 2 6; radius: 4; bg: $accent.primary; color: $text.inverse; font-size: 11; }
	</style>
	<Panel class="pill">
		<Label text={u.Text.Get()} />
	</Panel>
}

component (u *ShopPanel) ShopPanel(
	in Title: string = "Shop",
	model Search: string = "",
	out Close(),
	slot HeaderExtra,
) state {
	<style>
		.panel { padding: 12; radius: 8; bg: $surface.card; border: 1 $border.subtle; }
		.row   { padding: 6 10; radius: 4; &:hover { bg: $surface.hover; } }
		.zebra { bg: $surface.elevated; }
	</style>

	<Panel class="panel" expand="both">
		<VBox gap=8 expand="both">
			<HBox gap=6>
				<Label text={u.Title.Get()} fontSize=18 expand="h" />
				<LineEdit model:Text={u.Search} placeholder="Filter..." />
				<slot name="HeaderExtra" />
				<Button label="Close" @Click={u.Close.Emit(nil)} />
			</HBox>

			@if u.loading.Get() {
				<Label text="Loading..." />
			} @else {
				@for (item of u.items.Get(); track item.ID) {
					<HBox class="row" class:zebra={$odd} gap=6>
						<Label text={fmt.Sprintf("#%d %s", $index+1, item.Name)} expand="h" />
						<Badge Text={fmt.Sprintf("$%d", item.Price)} />
						<Button label="Buy" @Click={u.buy(item, $index)} />
					</HBox>
					@if !$last {
						<HSeparator />
					}
				} @empty {
					<Label text="No items" />
				}
			}
		</VBox>
	</Panel>
}
`

func TestCompileGXGeneratesFlatAOTBlocksStylesAndOneTimeScaffold(t *testing.T) {
	res, err := CompileFile("shop_panel.gx", []byte(sampleShopGX))
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	code := string(res.GoCode)

	// 1. Verify flat AOT Block struct specialization (node fields + typed prev fields, 0 []any!).
	for _, needle := range []string{
		"type _badgeRootBlock struct",
		"type _shopPanelRootBlock struct",
		"prev0 string",
		"//line shop_panel.gx:",
		"_gxStyle_ShopPanel_panel = style.NewClass(",
		"style.OnHover(style.StateBgToken(style.TokenSurfaceHover))",
		"rt.RowVal(_row1, _items1[0])",
		"_row1.Odd()",
		"_row1.Index()",
		"_row1.Last()",
		"rt.NewLiveProp(m,",
		"m.ApplyExternalMods(&_b.BlockHead, nil, u.Mods)",
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("generated Go code missing %q:\n%s", needle, code)
		}
	}

	// 2. Verify one-time companion .go state scaffolding NEVER overwrites existing hand-written logic!
	tmpDir := t.TempDir()
	gxPath := filepath.Join(tmpDir, "shop_panel.gx")
	goPath := filepath.Join(tmpDir, "shop_panel.go")
	if err := os.WriteFile(gxPath, []byte(sampleShopGX), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CompileAndWrite(gxPath); err != nil {
		t.Fatalf("CompileAndWrite failed: %v", err)
	}
	scaffolded, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatalf("expected companion shop_panel.go scaffolded on first run: %v", err)
	}
	if !strings.Contains(string(scaffolded), "type shopPanelState struct") {
		t.Fatalf("unexpected scaffold content:\n%s", string(scaffolded))
	}

	// Simulate user writing custom signal fields in shop_panel.go, then re-running CompileAndWrite:
	customUserLogic := "// MY HAND-WRITTEN LOGIC — MUST NEVER BE OVERWRITTEN\npackage shop\n"
	if err := os.WriteFile(goPath, []byte(customUserLogic), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CompileAndWrite(gxPath); err != nil {
		t.Fatal(err)
	}
	afterRecompile, _ := os.ReadFile(goPath)
	if string(afterRecompile) != customUserLogic {
		t.Fatalf("CompileAndWrite overwrote hand-written companion .go file!\ngot:\n%s", string(afterRecompile))
	}
}
