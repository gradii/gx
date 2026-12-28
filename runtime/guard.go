//go:build !race && !sigdebug

package runtime

type treeDebugState struct{}
type blockDebugState struct{}

func runConstructorScope(_ *BlockHead, fn func()) {
	if fn != nil {
		fn()
	}
}

func openProvideScope(_ *BlockHead)                  {}
func closeProvideScope(_ *BlockHead)                 {}
func assertAfterRenderScope(_ *BlockHead, _ string)  {}
func formatDebugSignalName(_ *Ctx, _ string) string  { return "" }
func setBlockDebugName(_ *BlockHead, _ string)       {}
func setBlockDebugKey[K any](_ *BlockHead, _ K)      {}
func setBlockDebugIndex(_ *BlockHead, _ int)         {}
func copyBlockDebugLabel(_ *BlockHead, _ *BlockHead) {}

func (b *BlockHead) formatBlockLabel(includeRootKind bool) string {
	return b.tview.label(includeRootKind)
}
