// Command gx compiles declarative .gx single-file UI templates into zero-VDOM,
// zero-reflection *_gx.go instruction targets for github.com/gradii/gx.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gradii/gx/compiler"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	switch cmd {
	case "generate", "gen":
		fs := flag.NewFlagSet("generate", flag.ExitOnError)
		watch := fs.Bool("watch", false, "Watch .gx files and regenerate on modification")
		_ = fs.Parse(os.Args[2:])
		roots := fs.Args()
		if len(roots) == 0 {
			roots = []string{"."}
		}
		if err := runGenerate(roots, *watch); err != nil {
			fmt.Fprintf(os.Stderr, "gx generate: %v\n", err)
			os.Exit(1)
		}

	case "check":
		roots := os.Args[2:]
		if len(roots) == 0 {
			roots = []string{"."}
		}
		if err := runCheck(roots); err != nil {
			fmt.Fprintf(os.Stderr, "gx check: %v\n", err)
			os.Exit(1)
		}

	case "fmt":
		roots := os.Args[2:]
		if len(roots) == 0 {
			roots = []string{"."}
		}
		if err := runFmt(roots); err != nil {
			fmt.Fprintf(os.Stderr, "gx fmt: %v\n", err)
			os.Exit(1)
		}

	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: gx <generate [--watch] | check | fmt> [paths...]")
}

func collectGXFiles(roots []string) ([]string, error) {
	var files []string
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if strings.HasSuffix(root, ".gx") {
				files = append(files, root)
			}
			continue
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (strings.HasPrefix(d.Name(), ".") && d.Name() != "." && d.Name() != "..") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), ".gx") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func runGenerate(roots []string, watch bool) error {
	compileAll := func(mtimes map[string]time.Time) error {
		files, err := collectGXFiles(roots)
		if err != nil {
			return err
		}
		for _, f := range files {
			st, err := os.Stat(f)
			if err != nil {
				continue
			}
			if prev, ok := mtimes[f]; ok && !st.ModTime().After(prev) {
				continue
			}
			if _, err := compiler.CompileAndWrite(f); err != nil {
				return err
			}
			mtimes[f] = st.ModTime()
			fmt.Printf("compiled %s\n", f)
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
	fmt.Println("watching .gx files for changes...")
	for {
		time.Sleep(250 * time.Millisecond)
		if err := compileAll(mtimes); err != nil {
			fmt.Fprintf(os.Stderr, "gx watch error: %v\n", err)
		}
	}
}

func runCheck(roots []string) error {
	files, err := collectGXFiles(roots)
	if err != nil {
		return err
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err := compiler.CompileFile(filepath.Base(f), raw); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	return nil
}

func runFmt(roots []string) error {
	files, err := collectGXFiles(roots)
	if err != nil {
		return err
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		// Validate syntax before formatting whitespace normalization.
		if _, err := compiler.Parse(filepath.Base(f), string(raw)); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
		norm = strings.TrimRight(norm, " \t\n") + "\n"
		if norm != string(raw) {
			if err := os.WriteFile(f, []byte(norm), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
