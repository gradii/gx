package runtime

import "fmt"

// DiagCode identifies a structured runtime diagnostic (modeled on Angular RuntimeErrorCode).
type DiagCode string

const (
	// DiagDuplicateTrackKey matches Angular NG0955: emitted when an @for / MountRepeater
	// track expression produces duplicate keys within the same collection.
	DiagDuplicateTrackKey DiagCode = "NG0955"
)

// Diagnostic describes a non-fatal runtime invariant warning (unless WithStrictDiagnostics is enabled).
type Diagnostic struct {
	Code    DiagCode
	Path    string
	Message string
}

// DiagnosticError is panicked when WithStrictDiagnostics() is enabled on a Tree and a diagnostic fires.
type DiagnosticError struct {
	Diagnostic
}

func (e *DiagnosticError) Error() string {
	if e.Path != "" {
		return fmt.Sprintf("gx/runtime [%s] at %s: %s", e.Code, e.Path, e.Message)
	}
	return fmt.Sprintf("gx/runtime [%s]: %s", e.Code, e.Message)
}

// WithDiagnosticHandler registers a structured callback for runtime diagnostics (such as NG0955
// duplicate @for track keys). When unset and WithStrictDiagnostics is false, zero diagnostic
// strings or component paths are formatted on the production fast path.
func WithDiagnosticHandler(fn func(Diagnostic)) MountOption {
	return func(t *Tree) { t.onDiag = fn }
}

// WithStrictDiagnostics escalates runtime diagnostics (such as NG0955 duplicate @for track keys)
// into immediate *DiagnosticError panics for strict unit and CI testing.
func WithStrictDiagnostics() MountOption {
	return func(t *Tree) { t.strictDiag = true }
}

func (t *Tree) hasDiagnostics() bool {
	return t != nil && (t.strictDiag || t.onDiag != nil)
}

func reportDuplicateTrackKey[K comparable](t *Tree, block *BlockHead, key K) {
	if !t.hasDiagnostics() {
		return
	}
	var path string
	if block != nil {
		path = block.Path()
	}
	d := Diagnostic{
		Code: DiagDuplicateTrackKey,
		Path: path,
		Message: fmt.Sprintf(
			"The provided @for track expression resulted in duplicated key %v; disambiguating by occurrence index",
			key,
		),
	}
	if t.strictDiag {
		panic(&DiagnosticError{Diagnostic: d})
	}
	if t.onDiag != nil {
		t.rt.UntrackDo(func() {
			t.onDiag(d)
		})
	}
}
