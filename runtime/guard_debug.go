//go:build race || sigdebug

package runtime

type treeDebugState struct {
	diStack      []string
	diOriginPath string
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
