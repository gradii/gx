//go:build !race && !sigdebug

package runtime

type treeDebugState struct{}

func runConstructorScope(_ *BlockHead, fn func()) {
	if fn != nil {
		fn()
	}
}

func openProvideScope(_ *BlockHead)  {}
func closeProvideScope(_ *BlockHead) {}
