package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStdlibGoParserPeerScanLazyPropAndCrossPackageImports(t *testing.T) {
	rootDir := t.TempDir()
	// Create a local go.mod so cross-package imports resolve via 0-dependency stdlib scanner.
	if err := os.WriteFile(filepath.Join(rootDir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	widgetsDir := filepath.Join(rootDir, "widgets")
	pagesDir := filepath.Join(rootDir, "pages")
	if err := os.MkdirAll(widgetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pagesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Hand-written .go component struct (with generic type param, In[T], Model[T], Out[E], Action, scoped slot, plain field)
	handWrittenGo := `package widgets

import (
	"github.com/gradii/gx/richtext"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
)

type BadgeTone int

const (
	ToneInfo BadgeTone = iota
	ToneWarn
)

type RowCtx[T any] struct {
	Item runtime.In[T]
}

// Helper non-component struct (must NOT be misclassified as a component).
type NonCompConfig struct {
	Limit int
}

type HandGrid[T any] struct {
	Items      runtime.In[[]T]
	Tone       runtime.In[BadgeTone]
	Doc        runtime.In[richtext.Doc]
	Filter     runtime.Model[string]
	RowHeight  float32
	Scrollable bool
	OnSelect   runtime.Out[schema.MetaLinkEvent]
	OnReset    runtime.Action
	Row        func(RowCtx[T]) runtime.View
	Empty      runtime.View
	Mods       runtime.Mods
}

func (g HandGrid[T]) Mount(m *runtime.Assembler) {}
`
	if err := os.WriteFile(filepath.Join(widgetsDir, "hand_grid.go"), []byte(handWrittenGo), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Intra-package .gx component consuming the sibling hand-written .go component
	intraGX := `package widgets

component (u *IntraHost) IntraHost(
	in Names: []string = nil,
) state {
	<HandGrid[string]
		Items={u.Names.Get()}
		Tone={u.currentTone()}
		Doc={u.currentDoc()}
		model:Filter={u.filterSig}
		RowHeight=36
		Scrollable=true
		@OnSelect={u.handleLink($event)}
		@OnReset={u.resetGrid()}
	>
		<:Row let:ctx>
			<Label text={ctx.Item.Get()} />
		</:Row>
		<:Empty>
			<Label text="Empty" />
		</:Empty>
	</HandGrid>
}
`
	intraPath := filepath.Join(widgetsDir, "intra_host.gx")
	if err := os.WriteFile(intraPath, []byte(intraGX), 0o644); err != nil {
		t.Fatal(err)
	}

	peers, err := IndexDirectoryPeers(widgetsDir, DefaultCatalog())
	if err != nil {
		t.Fatalf("IndexDirectoryPeers failed: %v", err)
	}
	if _, leaked := peers["NonCompConfig"]; leaked {
		t.Fatal("NonCompConfig helper struct must not be indexed as a gx component")
	}
	gridSig, ok := peers["HandGrid"]
	if !ok {
		t.Fatal("expected hand-written HandGrid[T] indexed by stdlib go/parser")
	}
	if gridSig.RootKind != RootSingleWidget {
		t.Fatalf("expected HandGrid RootSingleWidget (has Mods), got %v", gridSig.RootKind)
	}

	intraRes, err := CompileAndWrite(intraPath)
	if err != nil {
		t.Fatalf("CompileAndWrite(intra_host.gx) failed: %v", err)
	}
	mustParseValidGo(t, "intra_host_gx.go", intraRes.GoCode)
	intraCode := string(intraRes.GoCode)
	if strings.Contains(intraCode, "NewLiveProp") {
		t.Fatalf("expected 0 NewLiveProp when sibling .go component signature is known, got:\n%s", intraCode)
	}
	for _, needle := range []string{
		"Items: runtime.LazyProp(m, func() []string",
		"Tone: runtime.LazyProp(m, func() BadgeTone",
		"Doc: runtime.LazyProp(m, func() richtext.Doc",
		"RowHeight: 36",
		"Scrollable: true",
		"OnSelect: func(_ev schema.MetaLinkEvent)",
		"Row: func(ctx RowCtx[string]) runtime.View",
	} {
		if !strings.Contains(intraCode, needle) {
			t.Fatalf("intra_host_gx.go missing %q:\n%s", needle, intraCode)
		}
	}

	// 3. Cross-package .gx component importing "example.com/demo/widgets"
	crossGX := `package pages

import "example.com/demo/widgets"

component (p *UserPage) UserPage() state {
	<widgets.HandGrid[UserRecord]
		Items={p.users()}
		Tone={p.tone()}
		Doc={p.doc()}
		Scrollable={p.isScrollable()}
		@OnSelect={p.onLink($event)}
	>
		<:Row let:row>
			<Label text={row.Item.Get().ID} />
		</:Row>
	</widgets.HandGrid>
}
`
	crossPath := filepath.Join(pagesDir, "user_page.gx")
	if err := os.WriteFile(crossPath, []byte(crossGX), 0o644); err != nil {
		t.Fatal(err)
	}
	crossRes, err := CompileAndWrite(crossPath)
	if err != nil {
		t.Fatalf("CompileAndWrite(user_page.gx) failed: %v", err)
	}
	mustParseValidGo(t, "user_page_gx.go", crossRes.GoCode)
	crossCode := string(crossRes.GoCode)
	if strings.Contains(crossCode, "NewLiveProp") {
		t.Fatalf("expected 0 NewLiveProp on cross-package resolved HandGrid, got:\n%s", crossCode)
	}
	for _, needle := range []string{
		`"github.com/gradii/gx/richtext"`,
		`"github.com/gradii/gx/schema"`,
		"Items: runtime.LazyProp(m, func() []UserRecord",
		"Tone: runtime.LazyProp(m, func() widgets.BadgeTone",
		"Doc: runtime.LazyProp(m, func() richtext.Doc",
		"Scrollable: p.isScrollable()",
		"OnSelect: func(_ev schema.MetaLinkEvent)",
		"Row: func(row widgets.RowCtx[UserRecord]) runtime.View",
	} {
		if !strings.Contains(crossCode, needle) {
			t.Fatalf("user_page_gx.go missing %q:\n%s", needle, crossCode)
		}
	}

	// 4. Verify known peer component rejects unknown prop / model: typos with exact file.gx:LINE errors.
	for _, bad := range []struct {
		name string
		attr string
	}{
		{"unknownLiteralProp", `TypoProp="oops"`},
		{"unknownExprProp", `TypoProp={p.x()}`},
		{"unknownModelProp", `model:TypoModel={p.s}`},
	} {
		badSrc := `package pages
import "example.com/demo/widgets"
component (p *Bad) Bad() {
	<widgets.HandGrid[string] ` + bad.attr + ` />
}
`
		_, err := CompileFileWithOptions("bad_prop.gx", []byte(badSrc), CompileOptions{BaseDir: pagesDir})
		if err == nil || !strings.Contains(err.Error(), "bad_prop.gx:4:") {
			t.Fatalf("%s: expected bad_prop.gx:4 compile error, got: %v", bad.name, err)
		}
	}
}

func TestGoWorkAndGoModCachePeerResolutionAndStrictMountRequirement(t *testing.T) {
	wsDir := t.TempDir()
	modCacheDir := filepath.Join(t.TempDir(), "modcache")
	t.Setenv("GOMODCACHE", modCacheDir)
	t.Setenv("GOWORK", "")

	// 1. Third-party module in $GOMODCACHE with uppercase path escaping (!third!party/!chart!kit@v0.3.1)
	escapedChartDir := filepath.Join(modCacheDir, "github.com", "!third!party", "!chart!kit@v0.3.1", "spark")
	if err := os.MkdirAll(escapedChartDir, 0o755); err != nil {
		t.Fatal(err)
	}
	thirdPartyGo := `package spark

import "github.com/gradii/gx/runtime"

// HelperWithMods has a Mods field but NO Mount(*runtime.Assembler) -> must NOT be indexed as a component!
type HelperWithMods struct {
	Mods runtime.Mods
}

type SparkLine struct {
	Points     runtime.In[[]float64]
	Smooth     bool
	LineWidth  float32
	Mods       runtime.Mods
}

func (s SparkLine) Mount(m *runtime.Assembler) {}
`
	if err := os.WriteFile(filepath.Join(escapedChartDir, "spark.go"), []byte(thirdPartyGo), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Sibling workspace module resolved via go.work (NO replace in appmod/go.mod, matching OxgenGD + ../gx)
	sharedDir := filepath.Join(wsDir, "sharedkit")
	appDir := filepath.Join(wsDir, "appmod")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "go.work"), []byte("go 1.24\n\nuse (\n\t./appmod\n\t./sharedkit\n)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedDir, "go.mod"), []byte("module example.com/sharedkit\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedDir, "pill.gx"), []byte(`package sharedkit
component (u *Pill) Pill(in Count: int = 0) {
	<Label text="pill" />
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "go.mod"), []byte("module example.com/appmod\n\ngo 1.24\n\nrequire github.com/ThirdParty/ChartKit v0.3.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sparkPeers, err := IndexDirectoryPeers(escapedChartDir, DefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := sparkPeers["HelperWithMods"]; leaked {
		t.Fatal("HelperWithMods without Mount(*runtime.Assembler) must NOT be indexed as a component")
	}

	dashPath := filepath.Join(appDir, "dash.gx")
	dashGX := `package appmod

import (
	"example.com/sharedkit"
	"github.com/ThirdParty/ChartKit/spark"
)

component (d *Dash) Dash() state {
	<VBox>
		<sharedkit.Pill Count={d.total()} />
		<spark.SparkLine Points={d.series()} Smooth=true LineWidth={d.width()} />
	</VBox>
}
`
	if err := os.WriteFile(dashPath, []byte(dashGX), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := CompileAndWrite(dashPath)
	if err != nil {
		t.Fatalf("CompileAndWrite(dash.gx) failed: %v", err)
	}
	mustParseValidGo(t, "dash_gx.go", res.GoCode)
	code := string(res.GoCode)
	if strings.Contains(code, "NewLiveProp") {
		t.Fatalf("expected 0 NewLiveProp when resolving via go.work and $GOMODCACHE, got:\n%s", code)
	}
	for _, needle := range []string{
		"Count: runtime.LazyProp(m, func() int",
		"Points: runtime.LazyProp(m, func() []float64",
		"Smooth: true",
		"LineWidth: d.width()",
	} {
		if !strings.Contains(code, needle) {
			t.Fatalf("dash_gx.go missing %q:\n%s", needle, code)
		}
	}
}
