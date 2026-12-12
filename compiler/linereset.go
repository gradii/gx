// New code (no direct C# counterpart): post-gofmt `//line` reset pass that
// keeps DWARF / panic-stack attribution of synthetic compiler plumbing on the
// generated *_gx.go file instead of drifting onto .gx lines.

package compiler

import (
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"strconv"
	"strings"
)

// insertLineResets rewrites formatted *_gx.go source so every `//line <gxFile>:N`
// directive covers exactly ONE generated Go line. Go's compiler treats `//line`
// as sticky (it rebinds the filename and an incrementing line counter until the
// next directive), so without a reset all following synthetic lines - including
// whole subsequent functions - were attributed to phantom .gx lines (e.g.
// `tabs.gx:95` in a 63-line file, or boilerplate landing on `<style>` lines).
//
// After each mapped line a reset directive `//line <goFile>:<nextLine>` is
// inserted where <nextLine> is the exact 1-based line number of the following
// line in the final formatted output, so the remaining plumbing maps back onto
// itself. The result is re-run through go/format and stays gofmt-clean
// (go/printer keeps column-1 `//line` comments at column 1).
func insertLineResets(formatted []byte, gxFilename, goFilename string) ([]byte, error) {
	gxPrefix := "//line " + gxFilename + ":"
	goPrefix := "//line " + goFilename + ":"

	lines := strings.Split(string(formatted), "\n")
	unsafe := multiLineTokenInteriorLines(formatted)

	out := make([]string, 0, len(lines)+len(lines)/4)
	awaitingTarget := false // a gx directive was seen; the next code line is its target
	pendingReset := false   // the target was emitted; reset before the next safe line
	for i, ln := range lines {
		isDirective := strings.HasPrefix(ln, "//line ")
		lastArtifact := i == len(lines)-1 && ln == ""
		if pendingReset {
			switch {
			case isDirective:
				pendingReset = false // the next directive takes over attribution
			case lastArtifact, unsafe[i]:
				// keep pending: never split a raw string / block comment
			default:
				out = append(out, goPrefix+"1")
				pendingReset = false
			}
		}
		out = append(out, ln)
		if isDirective {
			awaitingTarget = strings.HasPrefix(ln, gxPrefix)
			continue
		}
		if awaitingTarget {
			awaitingTarget = false
			pendingReset = true
		}
	}

	reformatted, err := format.Source([]byte(strings.Join(out, "\n")))
	if err != nil {
		return nil, fmt.Errorf("formatting //line-reset Go code failed: %w", err)
	}
	return renumberLineResets(reformatted, goPrefix), nil
}

// renumberLineResets rewrites every `//line <goFile>:N` so N is the exact 1-based
// number of the line that follows the directive. Only digits change, so the
// gofmt layout is preserved.
func renumberLineResets(src []byte, goPrefix string) []byte {
	lines := strings.Split(string(src), "\n")
	for i, ln := range lines {
		if strings.HasPrefix(ln, goPrefix) {
			lines[i] = goPrefix + strconv.Itoa(i+2)
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// multiLineTokenInteriorLines reports 0-based line indexes whose line start lies
// inside a multi-line token (raw string literal or block comment); inserting a
// directive there would change program text.
func multiLineTokenInteriorLines(src []byte) map[int]bool {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)
	out := make(map[int]bool)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if (tok == token.STRING || tok == token.COMMENT) && strings.Contains(lit, "\n") {
			start := fset.Position(pos).Line // 1-based
			end := start + strings.Count(lit, "\n")
			for l := start + 1; l <= end; l++ {
				out[l-1] = true
			}
		}
	}
	return out
}
