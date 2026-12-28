//go:build race || sigdebug

package runtime

import "fmt"

type treeDebugState struct {
	diStack      []string
	diOriginPath string
}

type blockDebugState struct {
	debugLabel string
}

func (b *BlockHead) canProvide() bool { return (b.flags & flagCanProvide) != 0 }
func (b *BlockHead) canInject() bool  { return (b.flags & flagCanInject) != 0 }

func runConstructorScope(head *BlockHead, fn func()) {
	if fn == nil {
		return
	}
	head.flags |= flagCanProvide | flagCanInject
	defer func() {
		head.flags &^= flagCanProvide | flagCanInject
	}()
	fn()
}

func openProvideScope(head *BlockHead) {
	head.flags |= flagCanProvide | flagCanInject
}

func closeProvideScope(head *BlockHead) {
	head.flags &^= flagCanProvide | flagCanInject
}

func assertAfterRenderScope(b *BlockHead, method string) {
	if b == nil || !b.canInject() {
		var path string
		if b != nil {
			path = b.Path()
		}
		panic(fmt.Sprintf("gx/runtime: Ctx.%s called outside component constructor/init context (NG0203) at %s", method, path))
	}
}

func formatDebugSignalName(c *Ctx, suffix string) string {
	if c == nil || c.block == nil {
		return suffix
	}
	return c.Path() + "." + suffix
}

func setBlockDebugName(b *BlockHead, name string) {
	if b != nil {
		b.debugLabel = name
	}
}

func setBlockDebugKey[K any](b *BlockHead, key K) {
	if b != nil {
		b.debugLabel = fmt.Sprint(key)
	}
}

func setBlockDebugIndex(b *BlockHead, idx int) {
	if b != nil {
		b.debugLabel = fmt.Sprintf("#%d", idx)
	}
}

// copyBlockDebugLabel reuses the retained branch label without formatting a new
// string on every visibility switch in race/sigdebug builds.
func copyBlockDebugLabel(dst, src *BlockHead) {
	if dst != nil && src != nil {
		dst.debugLabel = src.debugLabel
	}
}

func (b *BlockHead) formatBlockLabel(includeRootKind bool) string {
	if b.debugLabel != "" && b.tview != nil && b.tview.Kind != "" && b.tview.Kind != "Comp" {
		return b.tview.Kind + ":" + b.debugLabel
	}
	return b.tview.label(includeRootKind)
}
