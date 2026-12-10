package main

import (
	"bytes"
	"os"
	"path/filepath"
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

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", dir}, strings.NewReader(""), &out, &errBuf); code != 0 {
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
