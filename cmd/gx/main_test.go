package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"testing"
)

func TestCLIFmtStdoutListStdinAndWriteInPlace(t *testing.T) {
	dir := t.TempDir()
	gxFile := filepath.Join(dir, "widget.gx")
	const unformatted = `package demo
component (u *Box) Box(in Gap:int=4) {
<VBox   gap={u.Gap.Get()}><Label   text="hi" /></VBox>
}
`
	if err := os.WriteFile(gxFile, []byte(unformatted), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. `gx fmt <file>` writes formatted output to stdout and leaves disk untouched.
	var out, errBuf bytes.Buffer
	code := run([]string{"fmt", gxFile}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("gx fmt exited %d: %s", code, errBuf.String())
	}
	formattedExpected := out.String()
	if !strings.Contains(formattedExpected, "\tin Gap: int = 4,\n") {
		t.Fatalf("unexpected stdout from gx fmt:\n%s", formattedExpected)
	}
	onDisk, _ := os.ReadFile(gxFile)
	if string(onDisk) != unformatted {
		t.Fatal("gx fmt without -w modified file on disk")
	}

	// 2. `gx fmt -l <dir>` lists the unformatted file.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"fmt", "-l", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("gx fmt -l exited %d: %s", code, errBuf.String())
	}
	if strings.TrimSpace(out.String()) != gxFile {
		t.Fatalf("gx fmt -l = %q, want %q", strings.TrimSpace(out.String()), gxFile)
	}

	// 3. `gx fmt -w <dir>` writes canonical formatting in-place; second `-l` reports 0 files.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"fmt", "-w", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("gx fmt -w exited %d: %s", code, errBuf.String())
	}
	afterWrite, _ := os.ReadFile(gxFile)
	if string(afterWrite) != formattedExpected {
		t.Fatalf("gx fmt -w wrote:\n%s\nwant:\n%s", string(afterWrite), formattedExpected)
	}
	out.Reset()
	if code := run([]string{"fmt", "-l", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatal(errBuf.String())
	}
	if strings.TrimSpace(out.String()) != "" {
		t.Fatalf("expected empty `gx fmt -l` after `-w`, got %q", out.String())
	}

	// 4. `gx fmt -` formats stdin to stdout; `gx fmt -w -` fails cleanly.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"fmt", "-"}, strings.NewReader(unformatted), &out, &errBuf); code != 0 {
		t.Fatalf("gx fmt - exited %d: %s", code, errBuf.String())
	}
	if out.String() != formattedExpected {
		t.Fatalf("gx fmt - stdout mismatch:\n%s", out.String())
	}
	if code := run([]string{"fmt", "-w", "-"}, strings.NewReader(unformatted), &out, &errBuf); code == 0 {
		t.Fatal("expected gx fmt -w - to fail")
	}
}

func TestCLICheckAndGenerateCrossFileValidation(t *testing.T) {
	dir := t.TempDir()
	fragPath := filepath.Join(dir, "frag.gx")
	cardPath := filepath.Join(dir, "card.gx")
	pagePath := filepath.Join(dir, "page.gx")

	if err := os.WriteFile(fragPath, []byte(`package demo

component (u *MultiFrag) MultiFrag() {
	<Label text="A" />
	<Label text="B" />
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cardPath, []byte(`package demo

component (u *SingleCard) SingleCard(
	out Saved(msg string),
	slot Header,
	slot Children,
) state {
	<Panel>
		<VBox>
			<slot name="Header" />
			<slot />
		</VBox>
	</Panel>
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Passing `expand="h"` to cross-file MultiFrag must fail in BOTH `gx check` and `gx generate` with page.gx:LINE.
	badPage := `package demo

component (u *Page) Page() {
	<SingleCard>
		<MultiFrag expand="h" />
	</SingleCard>
}
`
	if err := os.WriteFile(pagePath, []byte(badPage), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"check", dir}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected gx check exit 1 on multi-root Mods, got %d (%s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "page.gx:5:") {
		t.Fatalf("expected page.gx:5: in gx check error, got: %s", errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "page_gx.go")); !os.IsNotExist(err) {
		t.Fatal("gx check must never write *_gx.go files")
	}

	errBuf.Reset()
	if code := run([]string{"generate", dir}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected gx generate exit 1 on multi-root Mods, got %d", code)
	}
	if !strings.Contains(errBuf.String(), "page.gx:5:") {
		t.Fatalf("expected page.gx:5: in gx generate error, got: %s", errBuf.String())
	}

	// 2. Fix page.gx -> `gx check` and `gx generate` both succeed and emit runtime-imported *_gx.go + one-time card.go.
	goodPage := `package demo

component (u *Page) Page() {
	<SingleCard expand="both" tooltip="Main card" @Saved={u.onSaved($event)}>
		<:Header>
			<Label text="Title" />
		</:Header>
		<MultiFrag />
	</SingleCard>
}
`
	if err := os.WriteFile(pagePath, []byte(goodPage), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "page.go"), []byte("package demo\n\nfunc (u *Page) onSaved(string) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	checkArgs := []string{"check", dir}
	if stdruntime.GOOS == "js" || stdruntime.GOOS == "wasip1" {
		checkArgs = []string{"check", "-no-vet", dir}
	}
	if code := run(checkArgs, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("gx check failed on valid cross-file dir: %s", errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"generate", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("gx generate failed on valid cross-file dir: %s", errBuf.String())
	}

	pageGo, err := os.ReadFile(filepath.Join(dir, "page_gx.go"))
	if err != nil {
		t.Fatalf("expected page_gx.go generated: %v", err)
	}
	if !strings.Contains(string(pageGo), `"github.com/gradii/gx/runtime"`) {
		t.Fatalf("expected page_gx.go to import github.com/gradii/gx/runtime:\n%s", string(pageGo))
	}
	if _, err := os.Stat(filepath.Join(dir, "card.go")); err != nil {
		t.Fatalf("expected one-time stateful companion card.go scaffolded: %v", err)
	}

	// 3. Unknown subcommand returns exit code 2.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"unknown-subcmd"}, strings.NewReader(""), &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for unknown command, got %d", code)
	}
}

func TestCLICheckVetDiagnosticsAndNoVetFlag(t *testing.T) {
	if stdruntime.GOOS == "js" || stdruntime.GOOS == "wasip1" {
		t.Skip("go list subprocess unavailable under wasm test runner")
	}
	dir := t.TempDir()
	gxPath := filepath.Join(dir, "bad_list.gx")
	goPath := filepath.Join(dir, "bad_list.go")

	if err := os.WriteFile(gxPath, []byte(`package demo

component (u *BadList) BadList(in Items: []string) state {
	<VBox>
		@for (it of u.Items.Get(); track "dup") {
			<Label text={it} />
		}
	</VBox>
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goPath, []byte(`package demo

import "github.com/gradii/gx/runtime"

type badListState struct{}

func (u *BadList) Init(c *runtime.Ctx) {
	_ = u.Items.Get()
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"check", dir}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected gx check exit 1 on vet findings, got %d (stderr=%s)", code, errBuf.String())
	}
	gotErr := errBuf.String()
	if !strings.Contains(gotErr, "bad_list.go:8:6: [GX1001]") {
		t.Fatalf("expected bad_list.go:8:6: [GX1001] in stderr, got:\n%s", gotErr)
	}
	if !strings.Contains(gotErr, "bad_list.gx:5:") || !strings.Contains(gotErr, "[GX1006]") {
		t.Fatalf("expected bad_list.gx:5: [GX1006] in stderr, got:\n%s", gotErr)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad_list_gx.go")); !os.IsNotExist(err) {
		t.Fatal("gx check must never write *_gx.go files")
	}

	// `-no-vet` skips static role-flow analysis and validates only .gx template contracts.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", "-no-vet", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("expected gx check -no-vet exit 0, got %d: %s", code, errBuf.String())
	}
}

func lspFrame(body string) string {
	return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
}

func TestCLILSPStdioLifecycle(t *testing.T) {
	in := lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`) +
		lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`) +
		lspFrame(`{"jsonrpc":"2.0","id":2,"method":"shutdown"}`) +
		lspFrame(`{"jsonrpc":"2.0","method":"exit"}`)
	var out, errBuf bytes.Buffer
	if code := run([]string{"lsp", "--stdio", "--gopls=off", "--generate-on-save=false", "--no-vet"}, strings.NewReader(in), &out, &errBuf); code != 0 {
		t.Fatalf("gx lsp exit %d: %s", code, errBuf.String())
	}
	got := out.String()
	for _, want := range []string{"Content-Length:", `"completionProvider"`, `"semanticTokensProvider"`, `"name":"gx-lsp"`, `"id":2`} {
		if !strings.Contains(got, want) {
			t.Errorf("gx lsp output missing %q:\n%s", want, got)
		}
	}

	// `--stdio` is optional; exit without shutdown is a non-zero exit (LSP spec).
	out.Reset()
	if code := run([]string{"lsp", "--gopls=off"}, strings.NewReader(lspFrame(`{"jsonrpc":"2.0","method":"exit"}`)), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit code 1 for exit-before-shutdown, got %d", code)
	}
	if code := run([]string{"lsp", "--bogus"}, strings.NewReader(""), &out, &errBuf); code == 0 {
		t.Fatal("expected non-zero exit for unknown flag")
	}

	errBuf.Reset()
	usage(&errBuf)
	if !strings.Contains(errBuf.String(), "gx lsp [--stdio]") {
		t.Errorf("usage missing lsp: %s", errBuf.String())
	}
}

func TestCLILSPLogFile(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "gx-lsp.log")
	in := lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`) +
		lspFrame(`{"jsonrpc":"2.0","id":2,"method":"bogus/method"}`) +
		lspFrame(`{"jsonrpc":"2.0","id":3,"method":"shutdown"}`) + lspFrame(`{"jsonrpc":"2.0","method":"exit"}`)
	var out, errBuf bytes.Buffer
	if code := run([]string{"lsp", "--gopls=off", "--log=" + logPath}, strings.NewReader(in), &out, &errBuf); code != 0 {
		t.Fatalf("exit %d: %s", code, errBuf.String())
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("log file not created: %v", err)
	}
	if !strings.Contains(out.String(), "-32601") {
		t.Errorf("expected MethodNotFound reply: %s", out.String())
	}
}
