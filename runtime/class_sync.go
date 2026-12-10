package runtime

import "github.com/gradii/gx/style"

// ExtCondMask evaluates external Mods.CondClasses into bits 16..31 of a packed uint32
// class bitmask (returning 0 immediately in 1 branch when ext.CondClasses is empty).
func ExtCondMask(ext Mods) uint32 {
	if len(ext.CondClasses) == 0 {
		return 0
	}
	return evalExtCondMask(ext.CondClasses)
}

func evalExtCondMask(conds []CondClass) uint32 {
	var mask uint32
	limit := len(conds)
	if limit > 16 {
		limit = 16
	}
	for i := 0; i < limit; i++ {
		if conds[i].Class != nil && conds[i].When.Get() {
			mask |= uint32(1) << (16 + uint(i))
		}
	}
	return mask
}

// SyncClassCombo applies a compile-time hoisted immutable []*style.Class combination
// entry and its merged LayoutSpec in 0 heap allocations with zero slice-aliasing risk.
func SyncClassCombo(
	host Host,
	id NodeID,
	baseTheme BaseThemeKind,
	combo []*style.Class,
	baseLayout style.LayoutSpec,
	isUpdate bool,
) {
	var classLayout style.LayoutSpec
	for _, c := range combo {
		if c != nil {
			classLayout = classLayout.Merge(c.Layout())
		}
	}
	if isUpdate || len(combo) > 0 {
		host.SetClasses(id, baseTheme, combo)
	}
	finalLayout := classLayout.Merge(baseLayout)
	if finalLayout.Mask != 0 {
		host.SetLayout(id, finalLayout)
	}
}

// SyncRootClassCombo applies a compile-time hoisted immutable []*style.Class combination
// entry on a single-root component widget when no external Mods classes are attached
// (0 heap allocations), falling back to SyncRootClasses with a fresh small slice when
// external Mods.Classes or Mods.CondClasses are dynamically merged.
func SyncRootClassCombo(
	host Host,
	id NodeID,
	baseTheme BaseThemeKind,
	combo []*style.Class,
	baseClasses []*style.Class,
	condClasses []*style.Class,
	mask uint32,
	baseLayout style.LayoutSpec,
	ext Mods,
	isUpdate bool,
) {
	if len(ext.Classes) == 0 && len(ext.CondClasses) == 0 {
		var classLayout style.LayoutSpec
		for _, c := range combo {
			if c != nil {
				classLayout = classLayout.Merge(c.Layout())
			}
		}
		if isUpdate || len(combo) > 0 {
			host.SetClasses(id, baseTheme, combo)
		}
		finalLayout := classLayout.Merge(baseLayout).Merge(ext.Layout)
		if finalLayout.Mask != 0 {
			host.SetLayout(id, finalLayout)
		}
		return
	}
	SyncRootClasses(host, id, baseTheme, baseClasses, condClasses, mask, baseLayout, ext, isUpdate)
}

// SyncClasses merges baseClasses and active condClasses (selected by mask) into an
// independent small slice (used as fallback when a widget has >4 dynamic class:* conditions)
// and writes SetClasses / SetLayout to host without mutating shared buffers.
func SyncClasses(
	host Host,
	id NodeID,
	baseTheme BaseThemeKind,
	baseClasses []*style.Class,
	condClasses []*style.Class,
	mask uint64,
	baseLayout style.LayoutSpec,
	isUpdate bool,
) {
	n := 0
	for _, c := range baseClasses {
		if c != nil {
			n++
		}
	}
	for i, c := range condClasses {
		if c != nil && (mask&(uint64(1)<<uint(i))) != 0 {
			n++
		}
	}
	var out []*style.Class
	var classLayout style.LayoutSpec
	if n > 0 {
		out = make([]*style.Class, 0, n)
		for _, c := range baseClasses {
			if c != nil {
				out = append(out, c)
				classLayout = classLayout.Merge(c.Layout())
			}
		}
		for i, c := range condClasses {
			if c != nil && (mask&(uint64(1)<<uint(i))) != 0 {
				out = append(out, c)
				classLayout = classLayout.Merge(c.Layout())
			}
		}
	}
	if isUpdate || len(out) > 0 {
		host.SetClasses(id, baseTheme, out)
	}
	finalLayout := classLayout.Merge(baseLayout)
	if finalLayout.Mask != 0 {
		host.SetLayout(id, finalLayout)
	}
}

// SyncRootClasses merges baseClasses, active internal condClasses (bits 0..15 of mask),
// external Mods.Classes, and active external Mods.CondClasses (bits 16..31 of mask) in
// deterministic cascade order. When no dynamic conditional or external classes are present,
// baseClasses is forwarded directly with 0 allocations; otherwise an independent small
// slice is allocated so custom Host implementations may safely retain classes.
func SyncRootClasses(
	host Host,
	id NodeID,
	baseTheme BaseThemeKind,
	baseClasses []*style.Class,
	condClasses []*style.Class,
	mask uint32,
	baseLayout style.LayoutSpec,
	ext Mods,
	isUpdate bool,
) {
	if len(condClasses) == 0 && len(ext.Classes) == 0 && len(ext.CondClasses) == 0 {
		var classLayout style.LayoutSpec
		hasClass := false
		for _, c := range baseClasses {
			if c != nil {
				hasClass = true
				classLayout = classLayout.Merge(c.Layout())
			}
		}
		if isUpdate || hasClass {
			host.SetClasses(id, baseTheme, baseClasses)
		}
		finalLayout := classLayout.Merge(baseLayout).Merge(ext.Layout)
		if finalLayout.Mask != 0 {
			host.SetLayout(id, finalLayout)
		}
		return
	}

	var extGt16Mask uint64
	n := 0
	for _, c := range baseClasses {
		if c != nil {
			n++
		}
	}
	for i, c := range condClasses {
		if c != nil && (mask&(uint32(1)<<uint(i))) != 0 {
			n++
		}
	}
	for _, c := range ext.Classes {
		if c != nil {
			n++
		}
	}
	for i := range ext.CondClasses {
		c := ext.CondClasses[i].Class
		if c == nil {
			continue
		}
		var active bool
		if i < 16 {
			active = (mask & (uint32(1) << (16 + uint(i)))) != 0
		} else {
			active = ext.CondClasses[i].When.Get()
			if active && i-16 < 64 {
				extGt16Mask |= uint64(1) << uint(i-16)
			}
		}
		if active {
			n++
		}
	}

	var out []*style.Class
	var classLayout style.LayoutSpec
	if n > 0 {
		out = make([]*style.Class, 0, n)
		for _, c := range baseClasses {
			if c != nil {
				out = append(out, c)
				classLayout = classLayout.Merge(c.Layout())
			}
		}
		for i, c := range condClasses {
			if c != nil && (mask&(uint32(1)<<uint(i))) != 0 {
				out = append(out, c)
				classLayout = classLayout.Merge(c.Layout())
			}
		}
		for _, c := range ext.Classes {
			if c != nil {
				out = append(out, c)
				classLayout = classLayout.Merge(c.Layout())
			}
		}
		for i := range ext.CondClasses {
			c := ext.CondClasses[i].Class
			if c == nil {
				continue
			}
			var active bool
			if i < 16 {
				active = (mask & (uint32(1) << (16 + uint(i)))) != 0
			} else if i-16 < 64 {
				active = (extGt16Mask & (uint64(1) << uint(i-16))) != 0
			}
			if active {
				out = append(out, c)
				classLayout = classLayout.Merge(c.Layout())
			}
		}
	}
	if isUpdate || len(out) > 0 {
		host.SetClasses(id, baseTheme, out)
	}
	finalLayout := classLayout.Merge(baseLayout).Merge(ext.Layout)
	if finalLayout.Mask != 0 {
		host.SetLayout(id, finalLayout)
	}
}
