package headless

import "strings"

// RovingMove advances active list/menu/tab index skipping disabled items, with
// wrapping or clamping support for ArrowUp/ArrowDown/Home/End.
func RovingMove(current, count, delta int, wrap bool, isDisabled func(int) bool) int {
	if count <= 0 {
		return -1
	}
	idx := current
	if idx < 0 || idx >= count {
		if delta >= 0 {
			idx = -1
		} else {
			idx = count
		}
	}
	for steps := 0; steps < count; steps++ {
		idx += delta
		if wrap {
			idx = ((idx % count) + count) % count
		} else {
			if idx < 0 {
				idx = 0
			}
			if idx >= count {
				idx = count - 1
			}
		}
		if isDisabled == nil || !isDisabled(idx) {
			return idx
		}
		if !wrap && (idx == 0 || idx == count-1) {
			break
		}
	}
	return current
}

// RovingFirst returns the index of the first non-disabled item (for Home key), or -1.
func RovingFirst(count int, isDisabled func(int) bool) int {
	for i := 0; i < count; i++ {
		if isDisabled == nil || !isDisabled(i) {
			return i
		}
	}
	return -1
}

// RovingLast returns the index of the last non-disabled item (for End key), or -1.
func RovingLast(count int, isDisabled func(int) bool) int {
	for i := count - 1; i >= 0; i-- {
		if isDisabled == nil || !isDisabled(i) {
			return i
		}
	}
	return -1
}

// TypeaheadMatch finds the next enabled item starting after current whose label
// begins with query (case-insensitive).
func TypeaheadMatch(current, count int, query string, labelOf func(int) string, isDisabled func(int) bool) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || count <= 0 || labelOf == nil {
		return current
	}
	for step := 1; step <= count; step++ {
		idx := (current + step) % count
		if idx < 0 {
			idx = 0
		}
		if isDisabled != nil && isDisabled(idx) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(labelOf(idx)), q) {
			return idx
		}
	}
	return current
}
