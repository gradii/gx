// Command gx compiles declarative .gx single-file UI templates into zero-VDOM,
// zero-reflection *_gx.go instruction targets for github.com/gradii/gx.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gradii/gx/compiler"
	"github.com/gradii/gx/compiler/lsp"
	"github.com/gradii/gx/compiler/vet"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		usage(stderr)
		return 2
	}
	cmd := args[0]
	switch cmd {
	case "generate", "gen":
		fs := flag.NewFlagSet("generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		watch := fs.Bool("watch", false, "Watch .gx files and regenerate on modification")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		roots := fs.Args()
		if len(roots) == 0 {
			roots = []string{"."}
		}
		if err := runGenerate(roots, *watch, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "gx generate: %v\n", err)
			return 1
		}
		return 0

	case "check":
		fs := flag.NewFlagSet("check", flag.ContinueOnError)
		fs.SetOutput(stderr)
		noVet := fs.Bool("no-vet", false, "skip static role-flow vet analysis")
		includeTests := fs.Bool("tests", false, "include *_test.go files in static vet analysis")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		roots := fs.Args()
		if len(roots) == 0 {
			roots = []string{"."}
		}
		hasDiags, err := runCheck(roots, *noVet, *includeTests, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "gx check: %v\n", err)
			return 1
		}
		if hasDiags {
			return 1
		}
		return 0

	case "fmt":
		fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
		fs.SetOutput(stderr)
		write := fs.Bool("w", false, "write result to (source) file instead of stdout")
		list := fs.Bool("l", false, "list files whose formatting differs from gx fmt's")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		roots := fs.Args()
		if err := runFmt(roots, *write, *list, stdin, stdout); err != nil {
			fmt.Fprintf(stderr, "gx fmt: %v\n", err)
			return 1
		}
		return 0

	case "lsp":
		if err := runLSP(args[1:], stdin, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "gx lsp: %v\n", err)
			return 1
		}
		return 0

	default:
		usage(stderr)
		return 2
	}
}

// runLSP parses `gx lsp` flags and serves LSP 3.17 over stdio (the default
// transport, so `--stdio` is accepted but optional).
func runLSP(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("lsp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.Bool("stdio", true, "communicate over stdin/stdout (default transport)")
	_ = fs.Int("clientProcessId", 0, "editor process id (accepted for vscode-languageclient compatibility)")
	gopls := fs.String("gopls", "gopls", `gopls executable used for Go expression intelligence ("off" disables)`)
	genOnSave := fs.Bool("generate-on-save", true, "regenerate <stem>_gx.go on disk after saving a valid .gx file")
	logPath := fs.String("log", "", "append server trace logs to this file")
	noVet := fs.Bool("no-vet", false, "skip go/types + GX1001-GX1008 vet diagnostics")
	if err := fs.Parse(args); err != nil {
		return err
	}
	opts := lsp.Options{
		GoplsPath:       *gopls,
		GenerateOnSave:  *genOnSave,
		DiagnosticDelay: 150 * time.Millisecond,
		DisableVet:      *noVet,
	}
	if *logPath != "" {
		f, err := lsp.OpenLog(*logPath)
		if err != nil {
			return err
		}
		defer f.Close()
		opts.Log = f
	}
	return lsp.Serve(context.Background(), stdin, stdout, opts)
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage: gx <generate [--watch] | check [-no-vet] [-tests] | fmt [-w] [-l]> [paths...]")
	fmt.Fprintln(w, "       gx lsp [--stdio] [--gopls=gopls] [--generate-on-save=true] [--log=<path>] [--no-vet]")
}

func normalizeRootPattern(raw string) (dir string, wildcard bool) {
	switch {
	case raw == "...", raw == "./...":
		return ".", true
	case strings.HasSuffix(raw, "/..."):
		trimmed := strings.TrimSuffix(raw, "/...")
		if trimmed == "" {
			trimmed = "."
		}
		return trimmed, true
	case strings.HasSuffix(raw, string(filepath.Separator)+"..."):
		trimmed := strings.TrimSuffix(raw, string(filepath.Separator)+"...")
		if trimmed == "" {
			trimmed = "."
		}
		return trimmed, true
	default:
		return raw, false
	}
}

func collectGXFiles(roots []string) ([]string, error) {
	var files []string
	seen := make(map[string]bool)
	for _, rawRoot := range roots {
		root, wildcard := normalizeRootPattern(rawRoot)
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if strings.HasSuffix(root, ".gx") {
				clean := filepath.Clean(root)
				if !seen[clean] {
					seen[clean] = true
					files = append(files, root)
				}
			}
			continue
		}
		cleanRoot := filepath.Clean(root)
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") && name != "." && name != ".." {
					return filepath.SkipDir
				}
				if filepath.Clean(path) != cleanRoot {
					if name == "testdata" || name == "vendor" || name == "node_modules" {
						return filepath.SkipDir
					}
					if wildcard {
						if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
							return filepath.SkipDir
						}
					}
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".gx") {
				clean := filepath.Clean(path)
				if !seen[clean] {
					seen[clean] = true
					files = append(files, path)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func runGenerate(roots []string, watch bool, stdout, stderr io.Writer) error {
	cat := compiler.DefaultCatalog()
	compileAll := func(mtimes map[string]time.Time) error {
		files, err := collectGXFiles(roots)
		if err != nil {
			return err
		}
		peersByDir := make(map[string]map[string]compiler.ComponentSig)
		for _, f := range files {
			st, err := os.Stat(f)
			if err != nil {
				continue
			}
			if prev, ok := mtimes[f]; ok && !st.ModTime().After(prev) {
				continue
			}
			dir := filepath.Dir(f)
			peers, ok := peersByDir[dir]
			if !ok {
				peers, err = compiler.IndexDirectoryPeers(dir, cat)
				if err != nil {
					return err
				}
				peersByDir[dir] = peers
			}
			if _, err := compiler.CompileAndWrite(f, compiler.CompileOptions{
				Catalog:        cat,
				PeerComponents: peers,
			}); err != nil {
				return err
			}
			mtimes[f] = st.ModTime()
			fmt.Fprintf(stdout, "compiled %s\n", f)
		}
		return nil
	}

	mtimes := make(map[string]time.Time)
	if err := compileAll(mtimes); err != nil {
		return err
	}
	if !watch {
		return nil
	}
	fmt.Fprintln(stdout, "watching .gx files for changes...")
	for {
		time.Sleep(250 * time.Millisecond)
		if err := compileAll(mtimes); err != nil {
			fmt.Fprintf(stderr, "gx watch error: %v\n", err)
		}
	}
}

func runCheck(roots []string, noVet, includeTests bool, stderr io.Writer) (bool, error) {
	cat := compiler.DefaultCatalog()
	if noVet {
		files, err := collectGXFiles(roots)
		if err != nil {
			return false, err
		}
		peersByDir := make(map[string]map[string]compiler.ComponentSig)
		for _, f := range files {
			dir := filepath.Dir(f)
			peers, ok := peersByDir[dir]
			if !ok {
				peers, err = compiler.IndexDirectoryPeers(dir, cat)
				if err != nil {
					return false, err
				}
				peersByDir[dir] = peers
			}
			raw, err := os.ReadFile(f)
			if err != nil {
				return false, err
			}
			baseName := filepath.Base(f)
			if _, err := compiler.CompileFileWithOptions(baseName, raw, compiler.CompileOptions{
				Catalog:        cat,
				PeerComponents: peers,
				BaseDir:        dir,
			}); err != nil {
				return false, compiler.QualifyFileError(f, baseName, err)
			}
		}
		return false, nil
	}
	diags, err := vet.Check(roots, vet.Options{
		IncludeTests: includeTests,
		Catalog:      cat,
	})
	if err != nil {
		return false, err
	}
	for _, d := range diags {
		fmt.Fprintln(stderr, d.String())
	}
	return len(diags) > 0, nil
}

func runFmt(roots []string, write, list bool, stdin io.Reader, stdout io.Writer) error {
	if len(roots) == 1 && roots[0] == "-" {
		if write {
			return fmt.Errorf("cannot use -w with standard input")
		}
		raw, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		formatted, err := compiler.Format("<standard input>.gx", raw)
		if err != nil {
			return err
		}
		if list {
			if !bytes.Equal(formatted, raw) {
				fmt.Fprintln(stdout, "<standard input>")
			}
			return nil
		}
		_, err = stdout.Write(formatted)
		return err
	}

	if len(roots) == 0 {
		roots = []string{"."}
	}
	files, err := collectGXFiles(roots)
	if err != nil {
		return err
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		baseName := filepath.Base(f)
		formatted, err := compiler.Format(baseName, raw)
		if err != nil {
			return compiler.QualifyFileError(f, baseName, err)
		}
		changed := !bytes.Equal(formatted, raw)
		if list && changed {
			fmt.Fprintln(stdout, f)
		}
		if write {
			if changed {
				if err := os.WriteFile(f, formatted, 0o644); err != nil {
					return err
				}
			}
		} else if !list {
			if _, err := stdout.Write(formatted); err != nil {
				return err
			}
		}
	}
	return nil
}
