package runtime

// longestIncreasingSubsequence returns a boolean keep-in-place mask over seq
// (ignoring negative entries, which represent newly inserted items) in O(W log W)
// time so keyed list reconciliation issues the mathematical minimum MoveChild calls.
func longestIncreasingSubsequence(seq []int) []bool {
	n := len(seq)
	keep := make([]bool, n)
	if n == 0 {
		return keep
	}
	tails := make([]int, 0, n) // indices into seq
	prev := make([]int, n)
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
			keep[k] = true
		}
	}
	return keep
}
