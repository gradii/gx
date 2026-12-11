package compiler

import (
	"strings"
	"testing"
)

func TestPortalTemplateAndPortalOutletCodegenSingleRootFormatAndCollision(t *testing.T) {
	const src = `package demo

import (
	"example.com/custom/portal"
)

component (u *PortalWorkbench) PortalWorkbench(
	in Title: string = "Workbench",
) state {
	<style>
		.root { gap: 8; }
	</style>

	@let banner = u.Title.Get() + "!"

	<PortalTemplate ref={&u.cakePortal}>
		<Label text={banner + " Cake"} />
	</PortalTemplate>

	<PortalTemplate[portal.SnackCtx] ref={&u.snackPortal} context={portal.SnackCtx{Status: "fresh"}} injector={u.customInj} @transition:fade=120ms let:data>
		@let badge = banner + ":" + data.Status
		<Label text={badge} />
	</PortalTemplate>

	<VBox class="root">
		<PortalOutlet ref={&u.outlet} portal={u.selected.Get()} @Attached={u.onAttached($event)} />
	</VBox>
}
`

	// 1. Strict gx fmt idempotency (including valueless `let:data` and `[portal.SnackCtx]`):
	formatted1, err := Format("workbench.gx", []byte(src))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	if strings.Contains(string(formatted1), "let:data=") {
		t.Fatalf("expected valueless let:data without '=true', got:\n%s", formatted1)
	}
	formatted2, err := Format("workbench.gx", formatted1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if string(formatted1) != string(formatted2) {
		t.Fatalf("Format not idempotent:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", formatted1, formatted2)
	}

	// 2. Compile & check import collision avoidance (`_gxportal`), single-root ElemBeginRoot, and SourceMap:
	res, err := CompileFile("workbench.gx", formatted1)
	if err != nil {
		t.Fatalf("CompileFile failed: %v", err)
	}
	code := string(res.GoCode)

	for _, want := range []string{
		`_gxportal "github.com/gradii/gx/portal"`,
		`"example.com/custom/portal"`,
		`_gxportal.BindTemplateRef(m,`,
		`_gxportal.NewTemplatePortal(func(_ struct{}) runtime.View`,
		`_gxportal.NewTemplatePortalWithContext(func(data portal.SnackCtx) runtime.View`,
		`_gxportal.WithInjector(u.customInj)`,
		`_gxportal.WithTransition(anim.Fade(120*1_000_000))`,
		`_gxportal.BindOutletRef(_gxportal.OutletView{`,
		`OnAttached: func(_ev _gxportal.AttachedRef)`,
		`m.ElemBeginRoot(&_b.BlockHead, schema.VBox`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("expected generated Go code to contain %q, got:\n%s", want, code)
		}
	}

	// Single-root inspection must classify PortalWorkbench as RootSingleWidget despite 2 top-level <PortalTemplate>s:
	ast, err := Parse("workbench.gx", string(formatted1))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	sig := InspectComponentSig(ast.Components[0], DefaultCatalog())
	if sig.RootKind != RootSingleWidget {
		t.Fatalf("expected RootSingleWidget when <PortalTemplate> precedes single <VBox>, got %v", sig.RootKind)
	}

	// SourceMap must map key .gx lines (PortalTemplate ref & PortalOutlet) bidirectionally:
	gxLines := strings.Split(string(formatted1), "\n")
	for i, line := range gxLines {
		if strings.Contains(line, "<PortalOutlet") || strings.Contains(line, "cakePortal") {
			gxLineNum := i + 1
			goLine, ok := res.SourceMap.MapGXLineToGo(gxLineNum)
			if !ok || goLine <= 0 {
				t.Fatalf("expected SourceMap mapping for .gx line %d (%s)", gxLineNum, strings.TrimSpace(line))
			}
			backGX, ok := res.SourceMap.MapGoLineToGX(goLine)
			if !ok || backGX != gxLineNum {
				t.Fatalf("expected reverse SourceMap line %d -> %d, got %d (ok=%v)", goLine, gxLineNum, backGX, ok)
			}
		}
	}
}

func TestPortalTemplateAndPortalOutletValidationDiagnostics(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name:    "missing_ref_on_template",
			body:    `<PortalTemplate><Label text="x" /></PortalTemplate>`,
			wantErr: `<PortalTemplate> requires a ref={...} attribute`,
		},
		{
			name:    "let_without_context_type",
			body:    `<PortalTemplate ref={&u.p} let:data><Label text="x" /></PortalTemplate>`,
			wantErr: `requires a context type argument`,
		},
		{
			name:    "context_without_context_type",
			body:    `<PortalTemplate ref={&u.p} context={123}><Label text="x" /></PortalTemplate>`,
			wantErr: `with context={...} requires a context type argument`,
		},
		{
			name:    "multiple_type_args",
			body:    `<PortalTemplate[int, string] ref={&u.p}><Label text="x" /></PortalTemplate>`,
			wantErr: `expects exactly 1 context type argument`,
		},
		{
			name:    "let_var_collides_with_receiver",
			body:    `<PortalTemplate[int] ref={&u.p} let:u><Label text="x" /></PortalTemplate>`,
			wantErr: `conflicts with component receiver`,
		},
		{
			name: "inner_let_collides_with_template_let_var",
			body: `<PortalTemplate[int] ref={&u.p} let:data>
				@let data = 1
				<Label text="x" />
			</PortalTemplate>`,
			wantErr: `conflicts with enclosing loop or slot variable`,
		},
		{
			name:    "unknown_attr_on_template",
			body:    `<PortalTemplate ref={&u.p} foo="bar"><Label text="x" /></PortalTemplate>`,
			wantErr: `unknown attribute "foo" on <PortalTemplate>`,
		},
		{
			name:    "children_inside_outlet",
			body:    `<PortalOutlet portal={u.p}><Label text="x" /></PortalOutlet>`,
			wantErr: `<PortalOutlet> is an empty projection anchor and cannot have child nodes`,
		},
		{
			name:    "type_args_on_outlet",
			body:    `<PortalOutlet[int] portal={u.p} />`,
			wantErr: `<PortalOutlet> does not take type arguments`,
		},
		{
			name:    "unknown_event_on_outlet",
			body:    `<PortalOutlet portal={u.p} @Click={u.onClick()} />`,
			wantErr: `unknown event @Click on <PortalOutlet>`,
		},
		{
			name:    "static_string_portal_on_outlet",
			body:    `<PortalOutlet portal="bad" />`,
			wantErr: `portal on <PortalOutlet> must be a Go expression portal={...}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package demo\n\ncomponent (u *Demo) Demo() state {\n\t" + tc.body + "\n}\n"
			_, err := CompileFile("demo.gx", []byte(src))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
