package runtime

import (
	"fmt"
	"runtime/debug"
	"strings"
)

// DefaultMaxFlushIterations is the circuit-breaker cap on oscillating UI Watch <-> Effect
// cycles within a single Tree.Flush() pass (modeled on Angular NG0103).
const DefaultMaxFlushIterations = 100

// FlushCycleError is panicked (or routed to an enclosing ErrorBoundary) when reactive
// UI Watch blocks, Effects, or AfterRender Write phases continuously re-dirty each other
// beyond MaxFlushIterations.
type FlushCycleError struct {
	Iterations int
	Paths      []string
}

func (e *FlushCycleError) Error() string {
	if len(e.Paths) == 0 {
		return fmt.Sprintf("gx/runtime: infinite reactive flush cycle (NG0103): exceeded %d iterations", e.Iterations)
	}
	return fmt.Sprintf("gx/runtime: infinite reactive flush cycle (NG0103): exceeded %d iterations; oscillating blocks: [%s]",
		e.Iterations, strings.Join(e.Paths, ", "))
}

func (t *Tree) tripFlushCycle(limit int) (isolated bool) {
	var paths []string
	seen := make(map[string]struct{})
	var deepestEB *errorBoundaryState
	deepestDepth := -1

	for d := 0; d < len(t.buckets); d++ {
		for idx, b := range t.buckets[d] {
			t.buckets[d][idx] = nil
			if b == nil {
				continue
			}
			b.flags &^= flagQueued
			if (b.flags & flagDestroyed) != 0 {
				continue
			}
			p := b.Path()
			if _, dup := seen[p]; !dup {
				seen[p] = struct{}{}
				paths = append(paths, p)
			}
			if b.errBoundary != nil && int(b.depth) > deepestDepth {
				deepestEB = b.errBoundary
				deepestDepth = int(b.depth)
			}
		}
		t.buckets[d] = t.buckets[d][:0]
	}
	t.maxQueuedDepth = -1

	err := &FlushCycleError{
		Iterations: limit,
		Paths:      paths,
	}
	if deepestEB != nil && !deepestEB.tripped {
		deepestEB.trip(err, debug.Stack())
		return true
	}
	panic(err)
}
