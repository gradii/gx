// Package headless implements zero-style UI behavior controllers and layout
// algorithms (16-way Height Block Tree for 100k-row virtual scrolling, 4-edge
// auto-flip popover geometry, LIFO Esc overlay stack, focus traps, and keyboard
// roving navigation) shared by gx/tkit and custom game components.
package headless

const heightChunkSize = 16

type heightNode struct {
	leaf       bool
	count      int     // total rows under this subtree
	totalH     float32 // active visible height sum (0 when whole group collapsed)
	rawTotalH  float32 // uncollapsed height sum
	collapsed  bool
	rowHeights [heightChunkSize]float32 // used when leaf == true
	rowLen     int
	children   []*heightNode // up to heightChunkSize children when leaf == false
	parent     *heightNode
}

// HeightTree maintains vertical row geometry for <TVirtualList> and <TTable>:
//   - Uniform Fixed-Height Fast Path: 0 tree nodes allocated, O(1) index*rowHeight math.
//   - Variable-Height / Collapsible Block Tree Mode: 16-way chunked B-tree in Go memory
//     (0 Godot container nodes), supporting O(log_16 N) (~3 steps for 100k rows)
//     measured height updates, offset-to-index binary lookup, middle insertions/deletions,
//     and 1-step subtree collapse.
type HeightTree struct {
	count     int
	estimateH float32
	uniform   bool
	root      *heightNode
}

// NewUniformHeightTree creates a fixed-height ledger (O(1) arithmetic, 0 chunk allocations).
func NewUniformHeightTree(count int, fixedRowHeight float32) *HeightTree {
	if count < 0 {
		count = 0
	}
	if fixedRowHeight <= 0 {
		fixedRowHeight = 28
	}
	return &HeightTree{
		count:     count,
		estimateH: fixedRowHeight,
		uniform:   true,
	}
}

// NewVariableHeightTree creates a variable-height ledger initialized to estimateH per row.
func NewVariableHeightTree(count int, estimateH float32) *HeightTree {
	if count < 0 {
		count = 0
	}
	if estimateH <= 0 {
		estimateH = 28
	}
	ht := &HeightTree{
		count:     count,
		estimateH: estimateH,
		uniform:   false,
	}
	ht.rebuildInitial(count)
	return ht
}

func (t *HeightTree) Count() int      { return t.count }
func (t *HeightTree) IsUniform() bool { return t.uniform }

func (t *HeightTree) TotalHeight() float32 {
	if t.count == 0 {
		return 0
	}
	if t.uniform {
		return float32(t.count) * t.estimateH
	}
	if t.root == nil {
		return 0
	}
	return t.root.totalH
}

func (t *HeightTree) materializeTree() {
	if !t.uniform {
		return
	}
	t.uniform = false
	t.rebuildInitial(t.count)
}

func (t *HeightTree) rebuildInitial(n int) {
	if n <= 0 {
		t.root = nil
		return
	}
	// Build leaf chunks of 16 rows each.
	numLeaves := (n + heightChunkSize - 1) / heightChunkSize
	level := make([]*heightNode, numLeaves)
	rem := n
	for i := 0; i < numLeaves; i++ {
		take := heightChunkSize
		if rem < take {
			take = rem
		}
		rem -= take
		leaf := &heightNode{
			leaf:   true,
			count:  take,
			rowLen: take,
		}
		for r := 0; r < take; r++ {
			leaf.rowHeights[r] = t.estimateH
		}
		h := float32(take) * t.estimateH
		leaf.rawTotalH = h
		leaf.totalH = h
		level[i] = leaf
	}
	// Group 16 nodes per internal block up to a single root.
	for len(level) > 1 {
		numParents := (len(level) + heightChunkSize - 1) / heightChunkSize
		nextLevel := make([]*heightNode, numParents)
		for i := 0; i < numParents; i++ {
			start := i * heightChunkSize
			end := start + heightChunkSize
			if end > len(level) {
				end = len(level)
			}
			kids := make([]*heightNode, end-start)
			copy(kids, level[start:end])
			p := &heightNode{
				leaf:     false,
				children: kids,
			}
			for _, k := range kids {
				k.parent = p
				p.count += k.count
				p.rawTotalH += k.totalH
			}
			p.totalH = p.rawTotalH
			nextLevel[i] = p
		}
		level = nextLevel
	}
	t.root = level[0]
}

// ResizeCount adjusts total row count while preserving already-measured heights of existing prefix rows.
func (t *HeightTree) ResizeCount(newCount int) {
	if newCount < 0 {
		newCount = 0
	}
	if newCount == t.count {
		return
	}
	if t.uniform {
		t.count = newCount
		return
	}
	if newCount == 0 {
		t.count = 0
		t.root = nil
		return
	}
	if newCount > t.count {
		t.InsertRange(t.count, newCount-t.count)
	} else {
		t.DeleteRange(newCount, t.count-newCount)
	}
}

// SetRowHeight updates row idx with its measured GetCombinedMinimumSize().Y height,
// propagating the delta up 2-3 ancestor blocks in O(log_16 N).
func (t *HeightTree) SetRowHeight(idx int, height float32) {
	if idx < 0 || idx >= t.count {
		return
	}
	if height < 0 {
		height = 0
	}
	if t.uniform {
		if height == t.estimateH {
			return
		}
		t.materializeTree()
	}
	leaf, localIdx := t.findLeaf(idx)
	if leaf == nil {
		return
	}
	old := leaf.rowHeights[localIdx]
	if old == height {
		return
	}
	leaf.rowHeights[localIdx] = height
	recomputeUp(leaf)
}

// RowHeight returns the current height of row idx (0 if inside a collapsed block).
func (t *HeightTree) RowHeight(idx int) float32 {
	if idx < 0 || idx >= t.count {
		return 0
	}
	if t.uniform {
		return t.estimateH
	}
	leaf, localIdx := t.findLeaf(idx)
	if leaf == nil {
		return 0
	}
	for cur := leaf; cur != nil; cur = cur.parent {
		if cur.collapsed {
			return 0
		}
	}
	return leaf.rowHeights[localIdx]
}

// OffsetOf returns the exact Y pixel offset of the top edge of row idx in O(log_16 N).
func (t *HeightTree) OffsetOf(idx int) float32 {
	if idx <= 0 || t.count == 0 {
		return 0
	}
	if idx >= t.count {
		return t.TotalHeight()
	}
	if t.uniform {
		return float32(idx) * t.estimateH
	}
	cur := t.root
	rem := idx
	var y float32
	for cur != nil {
		if cur.collapsed {
			return y
		}
		if cur.leaf {
			for i := 0; i < rem && i < cur.rowLen; i++ {
				y += cur.rowHeights[i]
			}
			return y
		}
		for _, ch := range cur.children {
			if rem < ch.count {
				cur = ch
				break
			}
			rem -= ch.count
			y += ch.totalH
		}
	}
	return y
}

// IndexAtOffset returns the 0-based row index covering vertical pixel scrollY
// and that row's exact top Y offset in O(log_16 N).
func (t *HeightTree) IndexAtOffset(scrollY float32) (index int, rowTopY float32) {
	if t.count == 0 || scrollY <= 0 {
		return 0, 0
	}
	total := t.TotalHeight()
	if scrollY >= total {
		last := t.count - 1
		return last, t.OffsetOf(last)
	}
	if t.uniform {
		idx := int(scrollY / t.estimateH)
		if idx >= t.count {
			idx = t.count - 1
		}
		return idx, float32(idx) * t.estimateH
	}

	cur := t.root
	var baseIdx int
	var baseY float32
	for cur != nil {
		if cur.collapsed {
			return baseIdx, baseY
		}
		if cur.leaf {
			for i := 0; i < cur.rowLen; i++ {
				h := cur.rowHeights[i]
				if baseY+h > scrollY || i == cur.rowLen-1 {
					return baseIdx + i, baseY
				}
				baseY += h
			}
			return baseIdx, baseY
		}
		picked := false
		for _, ch := range cur.children {
			if baseY+ch.totalH > scrollY {
				cur = ch
				picked = true
				break
			}
			baseY += ch.totalH
			baseIdx += ch.count
		}
		if !picked {
			last := cur.children[len(cur.children)-1]
			baseY -= last.totalH
			baseIdx -= last.count
			cur = last
		}
	}
	return baseIdx, baseY
}

// VisibleRange computes the clamped [startIdx, endIdx) row window (including overscan)
// visible inside [scrollY, scrollY + viewportH].
func (t *HeightTree) VisibleRange(scrollY, viewportH float32, overscan int) (startIdx, endIdx int) {
	if t.count == 0 || viewportH <= 0 {
		return 0, 0
	}
	first, _ := t.IndexAtOffset(scrollY)
	last, _ := t.IndexAtOffset(scrollY + viewportH)
	startIdx = first - overscan
	if startIdx < 0 {
		startIdx = 0
	}
	endIdx = last + 1 + overscan
	if endIdx > t.count {
		endIdx = t.count
	}
	return startIdx, endIdx
}

// SetChunkCollapsed collapses or expands the leaf block containing startRow in O(log_16 N).
func (t *HeightTree) SetChunkCollapsed(startRow int, collapsed bool) {
	if startRow < 0 || startRow >= t.count {
		return
	}
	if t.uniform {
		if !collapsed {
			return
		}
		t.materializeTree()
	}
	leaf, _ := t.findLeaf(startRow)
	if leaf == nil || leaf.collapsed == collapsed {
		return
	}
	leaf.collapsed = collapsed
	recomputeUp(leaf)
}

// InsertRange inserts n new rows at index atIdx (each initialized to estimateH).
func (t *HeightTree) InsertRange(atIdx, n int) {
	if n <= 0 {
		return
	}
	if atIdx < 0 {
		atIdx = 0
	}
	if atIdx > t.count {
		atIdx = t.count
	}
	if t.uniform {
		t.count += n
		return
	}
	if t.root == nil {
		t.count = n
		t.rebuildInitial(n)
		return
	}
	for i := 0; i < n; i++ {
		t.insertOne(atIdx+i, t.estimateH)
	}
}

// DeleteRange removes n rows starting at atIdx in O(n * log_16 N).
func (t *HeightTree) DeleteRange(atIdx, n int) {
	if n <= 0 || atIdx < 0 || atIdx >= t.count {
		return
	}
	if atIdx+n > t.count {
		n = t.count - atIdx
	}
	if t.uniform {
		t.count -= n
		return
	}
	for i := 0; i < n; i++ {
		t.deleteOne(atIdx)
	}
}

func (t *HeightTree) findLeaf(idx int) (*heightNode, int) {
	cur := t.root
	rem := idx
	for cur != nil {
		if cur.leaf {
			return cur, rem
		}
		for _, ch := range cur.children {
			if rem < ch.count {
				cur = ch
				break
			}
			rem -= ch.count
		}
	}
	return nil, 0
}

func (t *HeightTree) insertOne(atIdx int, h float32) {
	var leaf *heightNode
	var local int
	if atIdx == t.count {
		leaf, local = t.findLeaf(t.count - 1)
		local++
	} else {
		leaf, local = t.findLeaf(atIdx)
	}
	t.count++
	if leaf.rowLen < heightChunkSize {
		copy(leaf.rowHeights[local+1:leaf.rowLen+1], leaf.rowHeights[local:leaf.rowLen])
		leaf.rowHeights[local] = h
		leaf.rowLen++
		recomputeUp(leaf)
		return
	}
	// Split full leaf of 16 + 1 = 17 rows into two balanced leaves (8 + 9).
	var tmp [heightChunkSize + 1]float32
	copy(tmp[:local], leaf.rowHeights[:local])
	tmp[local] = h
	copy(tmp[local+1:], leaf.rowHeights[local:leaf.rowLen])

	mid := (heightChunkSize + 1) / 2
	leaf.rowLen = mid
	for i := range leaf.rowHeights {
		if i < mid {
			leaf.rowHeights[i] = tmp[i]
		} else {
			leaf.rowHeights[i] = 0
		}
	}
	right := &heightNode{
		leaf:      true,
		collapsed: leaf.collapsed,
		rowLen:    (heightChunkSize + 1) - mid,
	}
	copy(right.rowHeights[:right.rowLen], tmp[mid:])
	recomputeNode(leaf)
	recomputeNode(right)
	t.insertSiblingAfter(leaf, right)
}

func (t *HeightTree) insertSiblingAfter(left, right *heightNode) {
	p := left.parent
	if p == nil {
		newRoot := &heightNode{
			leaf:     false,
			children: []*heightNode{left, right},
		}
		left.parent = newRoot
		right.parent = newRoot
		recomputeNode(newRoot)
		t.root = newRoot
		return
	}
	pos := 0
	for i, ch := range p.children {
		if ch == left {
			pos = i + 1
			break
		}
	}
	p.children = append(p.children, nil)
	copy(p.children[pos+1:], p.children[pos:])
	p.children[pos] = right
	right.parent = p
	if len(p.children) <= heightChunkSize {
		recomputeUp(p)
		return
	}
	// Split overflowing internal node.
	mid := len(p.children) / 2
	rightInternal := &heightNode{
		leaf:     false,
		children: make([]*heightNode, len(p.children)-mid),
	}
	copy(rightInternal.children, p.children[mid:])
	for _, k := range rightInternal.children {
		k.parent = rightInternal
	}
	for i := mid; i < len(p.children); i++ {
		p.children[i] = nil
	}
	p.children = p.children[:mid]
	recomputeNode(p)
	recomputeNode(rightInternal)
	t.insertSiblingAfter(p, rightInternal)
}

func (t *HeightTree) deleteOne(atIdx int) {
	leaf, local := t.findLeaf(atIdx)
	if leaf == nil {
		return
	}
	t.count--
	if t.count == 0 {
		t.root = nil
		return
	}
	copy(leaf.rowHeights[local:leaf.rowLen-1], leaf.rowHeights[local+1:leaf.rowLen])
	leaf.rowHeights[leaf.rowLen-1] = 0
	leaf.rowLen--
	if leaf.rowLen > 0 {
		recomputeUp(leaf)
		return
	}
	// Remove empty leaf from ancestor chain.
	cur := leaf
	for cur.parent != nil {
		p := cur.parent
		for i, ch := range p.children {
			if ch == cur {
				copy(p.children[i:], p.children[i+1:])
				p.children[len(p.children)-1] = nil
				p.children = p.children[:len(p.children)-1]
				break
			}
		}
		cur.parent = nil
		if len(p.children) > 0 {
			recomputeUp(p)
			break
		}
		cur = p
	}
	for t.root != nil && !t.root.leaf && len(t.root.children) == 1 {
		only := t.root.children[0]
		only.parent = nil
		t.root = only
	}
}

func recomputeNode(n *heightNode) {
	if n.leaf {
		n.count = n.rowLen
		var sum float32
		for i := 0; i < n.rowLen; i++ {
			sum += n.rowHeights[i]
		}
		n.rawTotalH = sum
		if n.collapsed {
			n.totalH = 0
		} else {
			n.totalH = sum
		}
		return
	}
	var cnt int
	var sum float32
	for _, ch := range n.children {
		cnt += ch.count
		sum += ch.totalH
	}
	n.count = cnt
	n.rawTotalH = sum
	if n.collapsed {
		n.totalH = 0
	} else {
		n.totalH = sum
	}
}

func recomputeUp(n *heightNode) {
	for cur := n; cur != nil; cur = cur.parent {
		recomputeNode(cur)
	}
}
