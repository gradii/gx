// Command gx compiles declarative .gx single-file UI templates into zero-VDOM,
// zero-reflection *_gx.go instruction targets for github.com/gradii/gx.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gradii/gx/compiler"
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
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		roots := fs.Args()
		if len(roots) == 0 {
			roots = []string{"."}
		}
		if err := runCheck(roots); err != nil {
			fmt.Fprintf(stderr, "gx check: %v\n", err)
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

	default:
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage: gx <generate [--watch] | check | fmt [-w] [-l]> [paths...]")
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
			if d.IsDir() && strings.HasPrefix(d.Name(), ".") && d.Name() != "." && d.Name() != ".." {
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

func runCheck(roots []string) error {
	files, err := collectGXFiles(roots)
	if err != nil {
		return err
	}
	peersByDir := make(map[string]map[string]compiler.ComponentSig)
	cat := compiler.DefaultCatalog()
	for _, f := range files {
		dir := filepath.Dir(f)
		peers, ok := peersByDir[dir]
		if !ok {
			peers, err = compiler.IndexDirectoryPeers(dir, cat)
			if err != nil {
				return err
			}
			peersByDir[dir] = peers
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		baseName := filepath.Base(f)
		if _, err := compiler.CompileFileWithOptions(baseName, raw, compiler.CompileOptions{
			Catalog:        cat,
			PeerComponents: peers,
		}); err != nil {
			return compiler.QualifyFileError(f, baseName, err)
		}
	}
	return nil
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
