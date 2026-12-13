package lsp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gradii/gx/compiler"
)

func labels(items []CompletionItem) map[string]CompletionItem {
	out := map[string]CompletionItem{}
	for _, it := range items {
		out[it.Label] = it
	}
	return out
}

func (tc *testClient) complete(uri string, p Position) map[string]CompletionItem {
	tc.t.Helper()
	var list CompletionList
	tc.call("textDocument/completion", CompletionParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri}, Position: p}}, &list)
	return labels(list.Items)
}

func (tc *testClient) change(uri string, version int, text string) {
	tc.notifyServer("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: version},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: text}}})
}

func requireLabels(t *testing.T, got map[string]CompletionItem, want ...string) {
	t.Helper()
	for _, w := range want {
		if _, ok := got[w]; !ok {
			keys := make([]string, 0, len(got))
			for k := range got {
				keys = append(keys, k)
			}
			t.Errorf("completion missing %q (got %d: %v)", w, len(got), keys)
		}
	}
}

func TestCompletionZones(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())
	path := filepath.Join(dir, "card.gx")
	uri := tc.open(path, cardGX)
	v := 1
	edit := func(old, repl string) string {
		v++
		text := strings.Replace(cardGX, old, repl, 1)
		tc.change(uri, v, text)
		return text
	}

	// `<` tag names: native widgets, own components, imported tkit components.
	text := edit("<slot />", "<slot />\n\t\t<")
	got := tc.complete(uri, posOf(t, text, "<slot />\n\t\t<", false))
	requireLabels(t, got, "VBox", "Button", "Panel", "Card", "tkit.TTabs", "slot", "Portal")
	if got["Panel"].Detail != "Godot PanelContainer" {
		t.Errorf("Panel detail = %q", got["Panel"].Detail)
	}

	// `<tkit.` qualified components only.
	text = edit("<slot />", "<slot />\n\t\t<tkit.")
	got = tc.complete(uri, posOf(t, text, "<tkit.", false))
	requireLabels(t, got, "tkit.TTabs", "tkit.TTab")
	if _, ok := got["VBox"]; ok {
		t.Error("native widgets offered after `tkit.`")
	}

	// `<:` named slots of the parent component.
	text = edit("<:Bar>", "<:")
	got = tc.complete(uri, posOf(t, text, "<:", false))
	requireLabels(t, got, "Bar")

	// Native attributes: props, events, model:, class:, layout, tween.
	text = edit(`<Label class="title"`, `<Button @`)
	got = tc.complete(uri, posOf(t, text, "<Button @", false))
	requireLabels(t, got, "@Click", "@KeyDown", "label", "model:Text", "class", "class:bar", "expand", "@tween:value", "@transition:fade", "ref")
	if got["@KeyDown"].Detail != "$event: schema.KeyEvent" {
		t.Errorf("@KeyDown detail = %q", got["@KeyDown"].Detail)
	}

	// class="..." local style classes.
	text = edit(`class="bar"`, `class="`)
	got = tc.complete(uri, posOf(t, text, `class="`, false))
	requireLabels(t, got, "bar", "title")

	// <style> $tokens and keys.
	text = edit("bg: $surface.input", "bg: $acc")
	got = tc.complete(uri, posOf(t, text, "bg: $acc", false))
	requireLabels(t, got, "$accent.primary", "$surface.card")
	if !strings.HasPrefix(got["$accent.primary"].Detail, "#") {
		t.Errorf("token detail = %q", got["$accent.primary"].Detail)
	}
	text = edit("padding: 4;", "padding: 4; ra")
	got = tc.complete(uri, posOf(t, text, "padding: 4; ra", false))
	requireLabels(t, got, "radius", "bg", "&:hover")

	// `@` directive snippets in the template body.
	text = edit("<slot />", "<slot />\n\t\t@f")
	got = tc.complete(uri, posOf(t, text, "@f", false))
	requireLabels(t, got, "@for", "@if", "@switch", "@let", "@key")
	if !strings.Contains(got["@for"].TextEdit.NewText, "track") {
		t.Errorf("@for snippet = %q", got["@for"].TextEdit.NewText)
	}

	// Go expression without gopls: implicit vars and receiver.
	text = edit(`text={u.Title.Get()}`, `@Click={$}`)
	got = tc.complete(uri, posOf(t, text, `@Click={$`, false))
	requireLabels(t, got, "$event")

	// Component attributes from the ComponentSig (in/out/model/raw + Mods).
	text = edit("<slot />", "<slot />\n\t\t<Card ")
	got = tc.complete(uri, posOf(t, text, "<Card ", false))
	requireLabels(t, got, "Title", "@Close", "class", "expand")
}

func TestHoverRich(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, baseOpts())
	text := strings.Replace(cardGX, `<Label text="tab" />`, `<LineEdit @KeyDown={u.key($event)} />`, 1)
	uri := tc.open(filepath.Join(dir, "card.gx"), text)
	hover := func(marker string) string {
		var h *Hover
		tc.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri},
			Position: posOf(t, text, marker, true)}, &h)
		if h == nil {
			return ""
		}
		return h.Contents.Value
	}
	cases := map[string][]string{
		"Panel class":    {"PanelContainer", "schema.Panel"},
		"$surface.input": {"Dark", "Light", "style.TokenSurfaceInput", "#"},
		"KeyDown":        {"schema.KeyEvent"},
		"tkit.TTabs>":    {"model", "Active", "slot", "Bar"},
		`bar" expand`:    {".bar", "padding: 4"},
		"text={u.Title":  {"string"},
		"gap=10":         {"gap", "int"},
		"$event":         {"$event", "payload"},
	}
	for marker, wants := range cases {
		got := hover(marker)
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("hover(%q) missing %q:\n%s", marker, w, got)
			}
		}
	}
}

func TestDefinitionReferencesRename(t *testing.T) {
	child := "package ui\n\n// Child is a sibling component.\ncomponent (u *Child) Child(\n\tin Name: string,\n\tslot Extra,\n) {\n\t<Label text={u.Name.Get()} />\n}\n"
	dir := writeFixture(t, map[string]string{"child.gx": child})
	tc := newTestClient(t, baseOpts())
	text := strings.Replace(cardGX, "<slot />", "<Child Name=\"x\">\n\t\t\t<:Extra><Label text=\"e\" /></:Extra>\n\t\t</Child>\n\t\t<slot />", 1)
	uri := tc.open(filepath.Join(dir, "card.gx"), text)
	def := func(marker string) []Location {
		var locs []Location
		tc.call("textDocument/definition", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri},
			Position: posOf(t, text, marker, true)}, &locs)
		return locs
	}
	// class="bar" -> `.bar` in <style>.
	locs := def(`bar" expand`)
	if len(locs) != 1 || locs[0].URI != uri || locs[0].Range.Start != posOf(t, text, "bar {", true) {
		t.Fatalf("class definition = %+v", locs)
	}
	// <tkit.TTabs> -> component in tkit/tabs.gx, never tabs_gx.go.
	locs = def("TTabs>")
	if len(locs) != 1 || !strings.HasSuffix(locs[0].URI, "/tkit/tabs.gx") {
		t.Fatalf("cross-package definition = %+v", locs)
	}
	tabs, _ := os.ReadFile(filepath.Join(repoRoot(t), "tkit", "tabs.gx"))
	if got := posOf(t, string(tabs), "TTabs(", true); locs[0].Range.Start != got {
		t.Errorf("TTabs range %+v, want %+v", locs[0].Range.Start, got)
	}
	// <Child> -> sibling .gx, attribute -> param, <:Extra> -> slot param.
	childURI := pathToURI(filepath.Join(dir, "child.gx"))
	if locs = def("Child Name"); len(locs) != 1 || locs[0].URI != childURI || locs[0].Range.Start != posOf(t, child, "Child(", true) {
		t.Fatalf("sibling definition = %+v", locs)
	}
	if locs = def(`Name="x"`); len(locs) != 1 || locs[0].Range.Start != posOf(t, child, "Name:", true) {
		t.Fatalf("param definition = %+v", locs)
	}
	if locs = def("Extra><Label"); len(locs) != 1 || locs[0].Range.Start != posOf(t, child, "Extra,", true) {
		t.Fatalf("slot definition = %+v", locs)
	}

	// References + rename of a local style class.
	var refs []Location
	tc.call("textDocument/references", ReferenceParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri}, Position: posOf(t, text, "title {", true)},
		Context: struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		}{IncludeDeclaration: true}}, &refs)
	if len(refs) != 2 {
		t.Fatalf("references = %+v", refs)
	}
	var we WorkspaceEdit
	tc.call("textDocument/rename", RenameParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri}, Position: posOf(t, text, `title" text`, true)}, NewName: "heading"}, &we)
	if len(we.Changes[uri]) != 2 || we.Changes[uri][0].NewText != "heading" {
		t.Fatalf("rename = %+v", we)
	}
	if err := tc.callErr("textDocument/rename", RenameParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri}, Position: posOf(t, text, `title" text`, true)}, NewName: "bar"}, &we); err == nil {
		t.Error("rename onto an existing class should fail")
	}
}

func TestFormattingColorsSemanticTokensLensesInlay(t *testing.T) {
	dir := writeFixture(t, map[string]string{"card_test.go": "package ui\n"})
	tc := newTestClient(t, baseOpts())
	messy := strings.Replace(cardGX, "\t<VBox gap=10 expand=\"both\">", "<VBox   gap=10    expand=\"both\">", 1)
	text := strings.Replace(messy, `<Label text="tab" />`, `<LineEdit @KeyDown={u.key($event)} />`, 1)
	uri := tc.open(filepath.Join(dir, "card.gx"), text)
	id := TextDocumentIdentifier{URI: uri}

	var edits []TextEdit
	tc.call("textDocument/formatting", DocumentFormattingParams{TextDocument: id}, &edits)
	want, err := compiler.Format("card.gx", []byte(text))
	if err != nil || len(edits) != 1 || edits[0].NewText != string(want) {
		t.Fatalf("formatting edits = %+v (err %v)", edits, err)
	}

	var colors []ColorInformation
	tc.call("textDocument/documentColor", map[string]any{"textDocument": id}, &colors)
	var hex, tok bool
	for _, c := range colors {
		if c.Color.Red == 1 && c.Range.Start == posOf(t, text, "#FF8800", true) {
			hex = true
		}
		if c.Range.Start == posOf(t, text, "$surface.input", true) {
			tok = true
		}
	}
	if !hex || !tok {
		t.Fatalf("documentColor = %+v", colors)
	}
	var pres []ColorPresentation
	tc.call("textDocument/colorPresentation", ColorPresentationParams{TextDocument: id, Color: Color{Red: 1, Green: 0.5333, Blue: 0, Alpha: 1}, Range: colors[0].Range}, &pres)
	if len(pres) == 0 || pres[len(pres)-1].Label != "#FF8800" {
		t.Fatalf("colorPresentation = %+v", pres)
	}

	var st SemanticTokens
	tc.call("textDocument/semanticTokens/full", map[string]any{"textDocument": id}, &st)
	if len(st.Data) == 0 || len(st.Data)%5 != 0 {
		t.Fatalf("semantic tokens = %v", st.Data)
	}
	types := map[uint32]bool{}
	for i := 3; i < len(st.Data); i += 5 {
		types[st.Data[i]] = true
	}
	for _, want := range []uint32{stClass, stEvent, stProperty, stKeyword, stVariable} {
		if !types[want] {
			t.Errorf("semantic token type %s missing", semanticTokenTypes[want])
		}
	}

	var lenses []CodeLens
	tc.call("textDocument/codeLens", map[string]any{"textDocument": id}, &lenses)
	cmds := map[string]bool{}
	for _, l := range lenses {
		cmds[l.Command.Command] = true
	}
	if !cmds[cmdOpenGenerated] || !cmds[cmdDebugTest] {
		t.Fatalf("code lenses = %+v", lenses)
	}

	// Verify Godot host package switches CodeLens to Debug in Godot 4.8, and smart testRun matching works.
	gdRoot := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(gdRoot, "graphics"), 0o755))
	must(t, os.WriteFile(filepath.Join(gdRoot, "graphics", "project.godot"), []byte("[application]\n"), 0o644))
	gdAppDir := filepath.Join(gdRoot, "app")
	must(t, os.MkdirAll(gdAppDir, 0o755))
	gdURI := tc.open(filepath.Join(gdAppDir, "hud.gx"), "package app\n\ncomponent Hud() {\n\t<Label text=\"x\" />\n}\n")
	var gdLenses []CodeLens
	tc.call("textDocument/codeLens", map[string]any{"textDocument": TextDocumentIdentifier{URI: gdURI}}, &gdLenses)
	hasGodotLens := false
	for _, l := range gdLenses {
		if l.Command != nil && l.Command.Command == cmdDebugGodot {
			hasGodotLens = true
		}
	}
	if !hasGodotLens {
		t.Fatalf("expected %s lens on Godot project .gx, got %+v", cmdDebugGodot, gdLenses)
	}
	if got := matchComponentTests([]goTestFunc{{name: "TestButtonClick", body: "TButton{}"}}, "TButton"); got != "^(TestButtonClick)$" {
		t.Fatalf("matchComponentTests(TButton) = %q", got)
	}
	if got := matchComponentTests([]goTestFunc{{name: "TestUnrelated", body: "nothing"}}, "StatCard"); got != "" {
		t.Fatalf("matchComponentTests fallback = %q, want empty", got)
	}

	var hints []InlayHint
	tc.call("textDocument/inlayHint", InlayHintParams{TextDocument: id, Range: Range{End: posAt([]byte(text), len(text))}}, &hints)
	found := false
	for _, h := range hints {
		found = found || h.Label == ": schema.KeyEvent"
	}
	if !found {
		t.Fatalf("inlay hints = %+v", hints)
	}
}

func TestGoplsAbsentFallback(t *testing.T) {
	dir := writeFixture(t, map[string]string{})
	tc := newTestClient(t, Options{GoplsPath: "definitely-not-a-gopls-binary", DisableVet: true})
	text := strings.Replace(cardGX, `text={u.Title.Get()}`, `text={u.}`, 1)
	uri := tc.open(filepath.Join(dir, "card.gx"), text)
	dd := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) > 0 })
	if want := posOf(t, text, "text={u.}", true).Line; dd[0].Range.Start.Line != want {
		t.Errorf("dangling selector diagnostic on line %d, want %d: %+v", dd[0].Range.Start.Line, want, dd[0])
	}
	got := tc.complete(uri, posOf(t, text, "text={u.", false))
	if len(got) != 0 {
		t.Logf("fallback completion offered %d items", len(got))
	}
	var h *Hover
	tc.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri},
		Position: posOf(t, text, "u.}", true)}, &h)
	var locs []Location
	tc.call("textDocument/definition", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri},
		Position: posOf(t, text, "u.}", true)}, &locs)
}

// TestGoplsProxyIntegration exercises the real gopls sidecar when available.
func TestGoplsProxyIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
	src := "package ui\n\ncomponent (u *G) G() state {\n\t<Label text={u.greeting()} tooltip={u.Title()} />\n}\n"
	companion := "package ui\n\nimport \"github.com/gradii/gx/runtime\"\n\ntype gState struct{ count int }\n\n// greeting returns the label text.\nfunc (u *G) greeting() string { return \"hi\" }\n\nfunc (u *G) Title() string { return \"t\" }\n\nfunc (u *G) Init(c *runtime.Ctx) {}\n"
	dir := writeFixture(t, map[string]string{"g.go": companion, "g.gx": src})
	tc := newTestClient(t, Options{GoplsPath: "gopls", DisableVet: true})
	uri := tc.open(filepath.Join(dir, "g.gx"), src)

	var h *Hover
	tc.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri},
		Position: posOf(t, src, "greeting()", true)}, &h)
	if h == nil || !strings.Contains(h.Contents.Value, "greeting") {
		t.Fatalf("gopls hover = %+v", h)
	}
	var locs []Location
	tc.call("textDocument/definition", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri},
		Position: posOf(t, src, "greeting()", true)}, &locs)
	if len(locs) == 0 || !strings.HasSuffix(locs[0].URI, "/ui/g.go") {
		t.Fatalf("gopls definition = %+v", locs)
	}

	// Mid-keystroke `{u.}` completion uses the sentinel overlay; internals are filtered.
	typing := strings.Replace(src, "{u.Title()}", "{u.}", 1)
	tc.change(uri, 2, typing)
	got := tc.complete(uri, posOf(t, typing, "tooltip={u.", false))
	requireLabels(t, got, "greeting", "Title", "count")
	for l := range got {
		if strings.HasPrefix(l, "_") {
			t.Errorf("internal completion leaked: %s", l)
		}
	}
	raw, _ := json.Marshal(got["greeting"].TextEdit)
	if got["greeting"].TextEdit == nil || got["greeting"].TextEdit.Range.Start != posOf(t, typing, "tooltip={u.", false) {
		t.Errorf("greeting edit = %s", raw)
	}
}

// TestNineSliceAndOxgenUIFeatures verifies 9-slice <style> properties, #RGB/#RGBA
// shorthand colors, base-vs-pseudo <style> completion filtering, single-line
// multi-prop diagnostic spans, workspace texture/layer harvesting, structural tag
// completions, NinePatchRect, free-canvas props/tweens, and @PointerMove/@Wheel.
func TestNineSliceAndOxgenUIFeatures(t *testing.T) {
	peer := `package ui

component PeerSkin() {
	<style>
		.frame { nine-slice: "klei_frame_dark" 8; }
	</style>
	<Portal layer="colony_hud">
		<NinePatchRect texture="klei_badge_icon" />
	</Portal>
}
`
	valid := `package ui

import (
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
)

component (u *SkinCard) SkinCard(
	out Moved(ev schema.PointerEvent),
	out Scrolled(ev schema.WheelEvent),
	slot Header,
) {
	<style>
		.skin {
			nine-slice: "ui:panel_$main" 6 8 6 10;
			nine-slice-center: true;
			nine-slice-stretch: tile tile-fit;
			nine-slice-tint: $surface.card;
			bg: #123;
			&:hover { nine-slice: "ui:panel_hover"; nine-slice-stretch: stretch; tint: #F80A; }
			&:pressed { nine-slice: "ui:panel_down" 8; nine-slice-center: false; nine-slice-tint: $accent.primary; }
		}
	</style>

	<Control
		class="skin"
		pos={style.V2(10, 20)}
		@tween:pos="120ms cubic"
		size={style.V2(200, 80)}
		@tween:size="120ms cubic"
		scale={style.V2(1, 1)}
		@tween:scale="100ms linear"
		rotation={0.25}
		pivot={style.V2(100, 40)}
		@PointerMove={u.Moved.Emit(m.Runtime(), $event)}
		@Wheel={u.Scrolled.Emit(m.Runtime(), $event)}
	>
		<slot name="Header" />
		<Portal layer="modal" @transition:fade=120ms>
			<NinePatchRect
				texture="icon_frame"
				patchMargins={style.UniformInsets(4)}
				regionRect={style.R(0, 0, 32, 32)}
				drawCenter={true}
				axisStretchH={1}
				axisStretchV={2}
			/>
		</Portal>
	</Control>
}
`
	dir := writeFixture(t, map[string]string{"peer.gx": peer, "skin.gx": valid})
	tc := newTestClient(t, baseOpts())
	uri := tc.open(filepath.Join(dir, "skin.gx"), valid)
	dd := tc.waitDiags(uri, func(d []Diagnostic) bool { return d != nil })
	if len(dd) != 0 {
		t.Fatalf("expected 0 diagnostics on valid nine-slice + #RGB/#RGBA + NinePatchRect .gx, got: %+v", dd)
	}

	// Hover on `nine-slice` property key returns rich 9-slice documentation.
	var h *Hover
	tc.call("textDocument/hover", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     posOf(t, valid, "nine-slice:", true),
	}, &h)
	if h == nil || !strings.Contains(h.Contents.Value, "StyleBoxTexture") {
		t.Fatalf("expected nine-slice hover doc, got: %+v", h)
	}

	// Base `.skin { ... }` offers base props + `&:hover`, and excludes pseudo-only `border-color`.
	baseKeyComp := tc.complete(uri, posOf(t, valid, "nine-slice:", true))
	requireLabels(t, baseKeyComp, "nine-slice", "nine-slice-center", "nine-slice-stretch", "nine-slice-tint", "tint", "padding", "&:hover")
	if _, leaked := baseKeyComp["border-color"]; leaked {
		t.Fatalf("pseudo-only border-color must not be offered in base .skin rule")
	}

	// Pseudo `&:hover { ... }` offers pseudo props (including border-color & nine-slice*), and excludes base-only `padding` & nested `&:hover`.
	pseudoKeyComp := tc.complete(uri, posOf(t, valid, `nine-slice: "ui:panel_hover"`, true))
	requireLabels(t, pseudoKeyComp, "nine-slice", "nine-slice-stretch", "nine-slice-tint", "tint", "border-color")
	if _, leaked := pseudoKeyComp["padding"]; leaked {
		t.Fatalf("base-only padding must not be offered inside &:hover")
	}
	if _, leaked := pseudoKeyComp["&:hover"]; leaked {
		t.Fatalf("nested &:hover must not be offered inside &:hover")
	}

	// Value completions:
	//  - `nine-slice-stretch: ` -> stretch | tile | tile-fit
	//  - `nine-slice: "` -> workspace-harvested keys ("klei_frame_dark", "klei_badge_icon", "icon_frame") without double-quoting
	//  - `<NinePatchRect texture="` -> workspace-harvested keys
	//  - `<Portal ` -> layer + @transition:fade; `<Portal layer="` -> modal, popover, tooltip, toast + harvested "colony_hud"
	//  - `<slot name="` -> declared `Header`
	stretchValComp := tc.complete(uri, posOf(t, valid, "nine-slice-stretch: ", false))
	requireLabels(t, stretchValComp, "stretch", "tile", "tile-fit")

	nsQuoteComp := tc.complete(uri, posOf(t, valid, `nine-slice: "`, false))
	requireLabels(t, nsQuoteComp, "klei_frame_dark", "klei_badge_icon", "icon_frame")
	if edit := nsQuoteComp["klei_frame_dark"].TextEdit; edit == nil || strings.Contains(edit.NewText, `"`) {
		t.Fatalf("expected unquoted insert inside existing quotes, got: %+v", edit)
	}

	texAttrComp := tc.complete(uri, posOf(t, valid, `texture="`, false))
	requireLabels(t, texAttrComp, "klei_frame_dark", "klei_badge_icon")

	portalAttrComp := tc.complete(uri, posOf(t, valid, "<Portal ", false))
	requireLabels(t, portalAttrComp, "@transition:fade")

	portalLayerComp := tc.complete(uri, posOf(t, valid, `<Portal layer="`, false))
	requireLabels(t, portalLayerComp, "modal", "popover", "tooltip", "toast", "colony_hud")

	slotNameComp := tc.complete(uri, posOf(t, valid, `<slot name="`, false))
	requireLabels(t, slotNameComp, "Header")

	// documentColor reports #123 (#RGB), #F80A (#RGBA), $surface.card, and $accent.primary (ignoring `$main` inside `"ui:panel_$main"`).
	var colors []ColorInformation
	tc.call("textDocument/documentColor", struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}{TextDocument: TextDocumentIdentifier{URI: uri}}, &colors)
	if len(colors) != 4 {
		t.Fatalf("expected 4 style color swatches (#123, #F80A, 2 tokens; quoted $main ignored), got %d: %+v", len(colors), colors)
	}

	// Single-line multi-prop diagnostic precision: `tint: bad` after `nine-slice-tint: $surface.hover` must pinpoint `bad` (not `nine-slice-tint`).
	broken := strings.Replace(valid,
		`&:hover { nine-slice: "ui:panel_hover"; nine-slice-stretch: stretch; tint: #F80A; }`,
		`&:hover { nine-slice-tint: $surface.hover; tint: not-a-color; }`,
		1,
	)
	tc.change(uri, 2, broken)
	bdd := tc.waitDiags(uri, func(d []Diagnostic) bool { return len(d) > 0 })
	wantStart := posOf(t, broken, "not-a-color", true)
	wantEnd := posOf(t, broken, "not-a-color", false)
	if bdd[0].Range.Start != wantStart || bdd[0].Range.End != wantEnd {
		t.Fatalf("expected exact diagnostic range %v..%v on 'not-a-color', got %+v", wantStart, wantEnd, bdd[0])
	}
}

func TestMouseFilterPassEditStaysWithinEnclosingTag(t *testing.T) {
	src := []byte(`package demo

component (u *Card) Card(in Tip: string) {
	<VBox>
		<Label
			mouseFilter="ignore"
			text="target"
			tooltip={u.Tip.Get()}
		/>
		<TextureRect texture="icon" mouseFilter="ignore" />
	</VBox>
}
`)
	// Diagnostic points at `tooltip={u.Tip.Get()}` on line 8; sibling TextureRect on line 10 also has mouseFilter="ignore".
	tipPos := posOf(t, string(src), "tooltip=", true)
	edit, ok := mouseFilterPassEdit(src, Range{Start: tipPos, End: tipPos})
	if !ok {
		t.Fatal("expected mouseFilterPassEdit to locate enclosing <Label>'s mouseFilter=\"ignore\"")
	}
	wantPos := posOf(t, string(src), `mouseFilter="ignore"`, true)
	if edit.Range.Start != wantPos || edit.NewText != `mouseFilter="pass"` {
		t.Fatalf("expected edit on <Label> at %+v, got %+v", wantPos, edit)
	}
}
