// Fault-tolerant .gx parsing entry point for gx lsp (live diagnostics,
// completion, hover, and navigation while the buffer is mid-keystroke).
//
// Backed directly by the single-pass token-synchronized TemplateParser and
// StyleParser pipelines (zero line-blanking re-parse loops).

package compiler

// ParseDiagnostic is a syntax error reported by ParseRecover with a 1-based
// line/column, 0-based byte offset range in the original source.
type ParseDiagnostic struct {
	Pos     Pos
	EndPos  Pos
	Message string
}

// ParseRecover parses a possibly incomplete .gx buffer in a single pass across
// the decoupled Template and Style pipelines, preserving exact original source
// offsets and returning all non-cascading syntax diagnostics.
func ParseRecover(filename string, src string) (*FileAST, []ParseDiagnostic) {
	return parseAndAssemble(filename, []byte(src))
}
