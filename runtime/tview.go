package runtime

// TViewType classifies a static TView blueprint (modeled 1:1 on Angular TViewType
// in packages/core/src/render3/interfaces/view.ts).
type TViewType uint8

const (
	TViewRoot TViewType = iota
	TViewComponent
	TViewEmbedded
)

// TView holds static, immutable template metadata shared across all mounted instances
// of a component or structural directive block (replacing the 56-byte inline CompMeta
// value on every BlockHead with a single 8-byte *TView pointer).
//
// TView instances MUST be treated as strictly read-only after initialization so multiple
// UI Trees can execute concurrently on separate goroutines with zero synchronization.
type TView struct {
	Kind string
	Name string
	File string
	Line int
	Type TViewType
}

func (tv *TView) label(includeRootKind bool) string {
	if tv == nil {
		return ""
	}
	label := tv.Name
	if label == "" {
		return tv.Kind
	}
	if tv.Kind != "" && tv.Kind != "Comp" && (includeRootKind || tv.Kind != "Root") {
		return tv.Kind + ":" + label
	}
	return label
}

// Shared immutable TView descriptors for built-in runtime blocks (0 mount allocations).
var (
	TViewRootBlock     = TView{Type: TViewRoot, Kind: "Root", Name: "Root"}
	TViewDynamicComp   = TView{Type: TViewComponent, Kind: "Comp"}
	TViewBranch        = TView{Type: TViewEmbedded, Kind: "Branch"}
	TViewBranchSome    = TView{Type: TViewEmbedded, Kind: "Branch", Name: "some"}
	TViewBranchElse    = TView{Type: TViewEmbedded, Kind: "Branch", Name: "else"}
	TViewWhen          = TView{Type: TViewEmbedded, Kind: "When"}
	TViewShow          = TView{Type: TViewEmbedded, Kind: "Show"}
	TViewWhenVal       = TView{Type: TViewEmbedded, Kind: "WhenVal"}
	TViewSwitch        = TView{Type: TViewEmbedded, Kind: "Switch"}
	TViewCase          = TView{Type: TViewEmbedded, Kind: "Case"}
	TViewFor           = TView{Type: TViewEmbedded, Kind: "For"}
	TViewRow           = TView{Type: TViewEmbedded, Kind: "Row"}
	TViewEmpty         = TView{Type: TViewEmbedded, Kind: "Empty"}
	TViewKey           = TView{Type: TViewEmbedded, Kind: "Key"}
	TViewKeyed         = TView{Type: TViewEmbedded, Kind: "Keyed"}
	TViewPortal        = TView{Type: TViewEmbedded, Kind: "Portal"}
	TViewPortalModal   = TView{Type: TViewEmbedded, Kind: "Portal", Name: "modal"}
	TViewPortalPopover = TView{Type: TViewEmbedded, Kind: "Portal", Name: "popover"}
	TViewPortalTooltip = TView{Type: TViewEmbedded, Kind: "Portal", Name: "tooltip"}
	TViewPortalToast   = TView{Type: TViewEmbedded, Kind: "Portal", Name: "toast"}
	TViewErrorBoundary = TView{Type: TViewEmbedded, Kind: "ErrorBoundary"}
	TViewTry           = TView{Type: TViewEmbedded, Kind: "Try"}
	TViewFallback      = TView{Type: TViewEmbedded, Kind: "Fallback"}
	TViewClassCond     = TView{Type: TViewEmbedded, Kind: "ClassCond"}
	TViewTooltip       = TView{Type: TViewEmbedded, Kind: "Tooltip"}
	TViewHidden        = TView{Type: TViewEmbedded, Kind: "Hidden"}
	TViewCompHidden    = TView{Type: TViewEmbedded, Kind: "CompHidden"}
	TViewHiddenScope   = TView{Type: TViewEmbedded, Kind: "HiddenScope"}
	TViewHiddenCtrl    = TView{Type: TViewEmbedded, Kind: "HiddenCtrl"}
	TViewBind          = TView{Type: TViewEmbedded, Kind: "Bind"}
	TViewModel         = TView{Type: TViewEmbedded, Kind: "Model"}
	TViewProvideScope  = TView{Type: TViewEmbedded, Kind: "Provide", Name: "Scope"}
	TViewInjector      = TView{Type: TViewEmbedded, Kind: "Injector", Name: "Injector"}
	TViewPortalOutlet  = TView{Type: TViewEmbedded, Kind: "PortalOutlet"}
)

type subtreeFrame struct {
	prevBlock    *BlockHead
	prevDyn      *DynamicBlock
	prevSlot     *Slot
	prevStyle    rootStyleInfo
	prevElemBase int
	prevRootBase int
	curElemBase  int
	curRootBase  int
	curAOTBase   int
}

// enterSubtree switches Tree's shared Assembler onto (block, slot) without allocating
// a new Assembler struct (modeled on Angular's pooled LFrame enterView/leaveView in state.ts).
func (t *Tree) enterSubtree(block *BlockHead, slot *Slot) (*Assembler, subtreeFrame) {
	m := &t.asm
	m.tree = t
	m.ensureScratchSlices()
	curElem := len(m.elemStack)
	curRoot := len(m.rootNodes)
	f := subtreeFrame{
		prevBlock:    m.curBlock,
		prevDyn:      m.curDyn,
		prevSlot:     m.curSlot,
		prevStyle:    m.rootStyle,
		prevElemBase: m.elemBase,
		prevRootBase: m.rootBase,
		curElemBase:  curElem,
		curRootBase:  curRoot,
		curAOTBase:   len(m.aotStack),
	}
	m.curBlock = block
	m.curDyn = nil
	m.curSlot = slot
	m.elemBase = curElem
	m.rootBase = curRoot
	m.rootStyle = rootStyleInfo{}
	return m, f
}

// leaveSubtree restores Tree's shared Assembler to f (safely unwinding any unpopped
// AOT/element frames if a child panicked inside an ErrorBoundary) and clears pointers
// so idle slices never retain unmounted *BlockHead or *Slot references.
func (t *Tree) leaveSubtree(f subtreeFrame) {
	m := &t.asm
	if len(m.aotStack) > f.curAOTBase {
		clear(m.aotStack[f.curAOTBase:])
		m.aotStack = m.aotStack[:f.curAOTBase]
	}
	if len(m.elemStack) > f.curElemBase {
		clear(m.elemStack[f.curElemBase:])
		m.elemStack = m.elemStack[:f.curElemBase]
	}
	m.rootNodes = m.rootNodes[:f.curRootBase]
	m.curBlock = f.prevBlock
	m.curDyn = f.prevDyn
	m.curSlot = f.prevSlot
	m.rootStyle = f.prevStyle
	m.elemBase = f.prevElemBase
	m.rootBase = f.prevRootBase
}

func portalTView(layer string) *TView {
	switch layer {
	case "modal":
		return &TViewPortalModal
	case "popover":
		return &TViewPortalPopover
	case "tooltip":
		return &TViewPortalTooltip
	case "toast":
		return &TViewPortalToast
	case "":
		return &TViewPortal
	default:
		return &TView{Type: TViewEmbedded, Kind: "Portal", Name: layer}
	}
}
