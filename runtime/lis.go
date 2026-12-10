package runtime

// longestIncreasingSubsequence returns a boolean keep-in-place mask over seq
// (ignoring negative entries, which represent newly inserted items) in O(W log W)
// time so keyed list reconciliation issues the mathematical minimum MoveChild calls.
func longestIncreasingSubsequence(seq []int) []bool {
	keep, _, _ := computeLISInto(seq, nil, nil, nil)
	return keep
}

// computeLISInto computes the LIS keep-in-place mask into caller-owned scratch slices
// (growing only when capacity is insufficient) for zero-allocation steady-state shuffles.
func computeLISInto(seq []int, keepBuf []bool, tailsBuf, prevBuf []int) ([]bool, []int, []int) {
	n := len(seq)
	if cap(keepBuf) < n {
		keepBuf = make([]bool, n)
	} else {
		keepBuf = keepBuf[:n]
		clear(keepBuf)
	}
	if n == 0 {
		return keepBuf, tailsBuf[:0], prevBuf[:0]
	}
	var tails []int
	if cap(tailsBuf) < n {
		tails = make([]int, 0, n)
	} else {
		tails = tailsBuf[:0]
	}
	var prev []int
	if cap(prevBuf) < n {
		prev = make([]int, n)
	} else {
		prev = prevBuf[:n]
	}
	for i := range prev {
		prev[i] = -1
	}

	for i, val := range seq {
		if val < 0 {
			continue
		}
		// Binary search first tail >= val.
		lo, hi := 0, len(tails)
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			if seq[tails[mid]] < val {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		if lo > 0 {
			prev[i] = tails[lo-1]
		}
		if lo == len(tails) {
			tails = append(tails, i)
		} else {
			tails[lo] = i
		}
	}

	if len(tails) > 0 {
		for k := tails[len(tails)-1]; k >= 0; k = prev[k] {
			keepBuf[k] = true
		}
	}
	return keepBuf, tails, prev
}
