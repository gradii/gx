// Package headless provides host-agnostic, zero-style UI algorithms and controllers
// (16-way HeightTree virtualization, 4-edge auto-flipping popup anchors, LIFO
// OverlayStack Escape/outside-click/focus-trap coordination, and roving keyboard navigation).
package headless

import (
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
)

// Placement specifies preferred anchor placement of a floating popover/dropdown/tooltip.
type Placement uint8

const (
	BottomStart Placement = iota
	BottomCenter
	BottomEnd
	TopStart
	TopCenter
	TopEnd
	RightStart
	LeftStart
)

// AnchorConfig configures floating overlay spacing, viewport clamping margins, and an
// optional position-change observer (1:1 Angular CDK FlexibleConnectedPositionStrategy.positionChanges).
type AnchorConfig struct {
	Placement        Placement
	Gap              float32
	ViewportMargin   float32
	OnPositionChange func(PlacementResult)
}

// DefaultAnchorConfig returns standard popup spacing for preferred placement.
func DefaultAnchorConfig(preferred Placement) AnchorConfig {
	return AnchorConfig{
		Placement:      preferred,
		Gap:            6,
		ViewportMargin: 8,
	}
}

// AnchorConfigToken allows an application or subtree to customize default popup gap/margins via DI.
var AnchorConfigToken = runtime.NewTokenWithDefault[AnchorConfig]("gx.AnchorConfig", func() AnchorConfig {
	return DefaultAnchorConfig(BottomStart)
})

// PlacementResult holds the final screen position and resolved placement after
// 4-edge viewport collision flipping and margin clamping.
type PlacementResult struct {
	Pos       style.Vec2
	Placement Placement
	Flipped   bool
}

// ComputePlacement solves zero-flicker floating overlay placement using the
// popup's same-frame CombinedMinSize() against viewportRect (auto-flipping
// Bottom <-> Top or Right <-> Left when overflowing and clamping inside marginPx).
func ComputePlacement(
	trigger style.Rect,
	popupSize style.Vec2,
	viewport style.Rect,
	preferred Placement,
	gapPx float32,
	marginPx float32,
) PlacementResult {
	minX := viewport.Pos.X + marginPx
	minY := viewport.Pos.Y + marginPx
	maxX := viewport.Right() - marginPx
	maxY := viewport.Bottom() - marginPx

	placeCoords := func(p Placement) style.Vec2 {
		switch p {
		case BottomCenter:
			return style.V2(trigger.Pos.X+(trigger.Size.X-popupSize.X)*0.5, trigger.Bottom()+gapPx)
		case BottomEnd:
			return style.V2(trigger.Right()-popupSize.X, trigger.Bottom()+gapPx)
		case TopStart:
			return style.V2(trigger.Pos.X, trigger.Pos.Y-gapPx-popupSize.Y)
		case TopCenter:
			return style.V2(trigger.Pos.X+(trigger.Size.X-popupSize.X)*0.5, trigger.Pos.Y-gapPx-popupSize.Y)
		case TopEnd:
			return style.V2(trigger.Right()-popupSize.X, trigger.Pos.Y-gapPx-popupSize.Y)
		case RightStart:
			return style.V2(trigger.Right()+gapPx, trigger.Pos.Y)
		case LeftStart:
			return style.V2(trigger.Pos.X-gapPx-popupSize.X, trigger.Pos.Y)
		default:
			return style.V2(trigger.Pos.X, trigger.Bottom()+gapPx)
		}
	}

	opposite := func(p Placement) Placement {
		switch p {
		case BottomStart:
			return TopStart
		case BottomCenter:
			return TopCenter
		case BottomEnd:
			return TopEnd
		case TopStart:
			return BottomStart
		case TopCenter:
			return BottomCenter
		case TopEnd:
			return BottomEnd
		case RightStart:
			return LeftStart
		case LeftStart:
			return RightStart
		default:
			return TopStart
		}
	}

	pos := placeCoords(preferred)
	resolved := preferred
	flippedX := false
	flippedY := false

	switch preferred {
	case BottomStart, BottomCenter, BottomEnd:
		if pos.Y+popupSize.Y > maxY {
			alt := opposite(preferred)
			altPos := placeCoords(alt)
			if altPos.Y >= minY || (trigger.Pos.Y-minY) > (maxY-trigger.Bottom()) {
				pos = altPos
				resolved = alt
				flippedY = true
			}
		}
	case TopStart, TopCenter, TopEnd:
		if pos.Y < minY {
			alt := opposite(preferred)
			altPos := placeCoords(alt)
			if altPos.Y+popupSize.Y <= maxY || (maxY-trigger.Bottom()) > (trigger.Pos.Y-minY) {
				pos = altPos
				resolved = alt
				flippedY = true
			}
		}
	case RightStart:
		if pos.X+popupSize.X > maxX {
			alt := LeftStart
			altPos := placeCoords(alt)
			if altPos.X >= minX {
				pos = altPos
				resolved = alt
				flippedX = true
			}
		}
	case LeftStart:
		if pos.X < minX {
			alt := RightStart
			altPos := placeCoords(alt)
			if altPos.X+popupSize.X <= maxX {
				pos = altPos
				resolved = alt
				flippedX = true
			}
		}
	}

	if pos.X+popupSize.X > maxX {
		pos.X = maxX - popupSize.X
	}
	if pos.X < minX {
		pos.X = minX
	}
	if pos.Y+popupSize.Y > maxY {
		pos.Y = maxY - popupSize.Y
	}
	if pos.Y < minY {
		pos.Y = minY
	}
	return PlacementResult{
		Pos:       pos,
		Placement: resolved,
		Flipped:   flippedX || flippedY,
	}
}

type globalMinSizer interface {
	GlobalMinSize(id runtime.NodeID) style.Vec2
}

func measurePopupSize(popup runtime.Measurable) style.Vec2 {
	var popSize style.Vec2
	if host := popup.Host(); host != nil {
		if gms, ok := host.(globalMinSizer); ok {
			popSize = gms.GlobalMinSize(popup.NodeID())
		}
	}
	if popSize.X <= 0 && popSize.Y <= 0 {
		popSize = popup.CombinedMinSize()
	}
	if popSize.X <= 0 || popSize.Y <= 0 {
		curRect := popup.GlobalRect()
		if popSize.X <= 0 {
			popSize.X = curRect.Size.X
		}
		if popSize.Y <= 0 {
			popSize.Y = curRect.Size.Y
		}
	}
	return popSize
}

// PositionMeasurableNow synchronously measures popup & trigger via runtime.Measurable,
// solves 4-edge auto-flip against popup.Host().ViewportRect(), and writes
// popup.SetGlobalPosition(res.Pos) before first draw (0 flicker).
func PositionMeasurableNow(popup, trigger runtime.Measurable, cfg AnchorConfig) PlacementResult {
	if popup == nil || trigger == nil {
		return PlacementResult{}
	}
	host := popup.Host()
	if host == nil {
		return PlacementResult{}
	}
	popSize := measurePopupSize(popup)
	vp := host.ViewportRect()
	if vp.Size.X <= 0 || vp.Size.Y <= 0 {
		return PlacementResult{}
	}
	res := ComputePlacement(trigger.GlobalRect(), popSize, vp, cfg.Placement, cfg.Gap, cfg.ViewportMargin)
	popup.SetGlobalPosition(res.Pos)
	if cfg.OnPositionChange != nil {
		cfg.OnPositionChange(res)
	}
	return res
}

// BindPopupAnchorInTree positions popup immediately relative to trigger, registers a
// phased EarlyRead -> Write AfterRender hook on m so same-frame dynamic content growth
// or shrinkage re-anchors and 4-edge auto-flips before pixels are drawn, and attaches
// an out-of-band EvResized listener.
func BindPopupAnchorInTree(
	m *runtime.Assembler,
	popupRef, triggerRef *runtime.Ref[runtime.ControlHandle],
	cfg AnchorConfig,
) (detach func()) {
	userNotify := cfg.OnPositionChange
	var (
		hasLastPlacement bool
		lastPlacement    Placement
	)
	notifyPlacement := func(res PlacementResult) {
		if userNotify == nil {
			return
		}
		if !hasLastPlacement || res.Placement != lastPlacement {
			hasLastPlacement = true
			lastPlacement = res.Placement
			userNotify(res)
		}
	}
	wrappedCfg := cfg
	wrappedCfg.OnPositionChange = notifyPlacement

	baseDetach := BindPopupAnchor(popupRef, triggerRef, wrappedCfg)
	if m == nil {
		return baseDetach
	}
	var (
		valid    bool
		pop      runtime.ControlHandle
		trigRect style.Rect
		popSize  style.Vec2
		vp       style.Rect
		hasLast  bool
		lastPos  style.Vec2
		lastSize style.Vec2
	)
	if popupRef != nil && triggerRef != nil {
		if p, ok1 := popupRef.Get(); ok1 {
			if _, ok2 := triggerRef.Get(); ok2 && p.Host() != nil {
				lastSize = measurePopupSize(p)
				lastPos = p.GlobalRect().Pos
				hasLast = true
			}
		}
	}
	unreg := m.AfterEveryRender(runtime.AfterRenderSpec{
		EarlyRead: func() {
			valid = false
			if popupRef == nil || triggerRef == nil {
				return
			}
			p, ok1 := popupRef.Get()
			t, ok2 := triggerRef.Get()
			if !ok1 || !ok2 || p.Host() == nil {
				return
			}
			vp = p.Host().ViewportRect()
			if vp.Size.X <= 0 || vp.Size.Y <= 0 {
				return
			}
			pop = p
			trigRect = t.GlobalRect()
			popSize = measurePopupSize(p)
			valid = true
		},
		Write: func() {
			if !valid {
				return
			}
			res := ComputePlacement(trigRect, popSize, vp, cfg.Placement, cfg.Gap, cfg.ViewportMargin)
			if !hasLast || res.Pos != lastPos || popSize != lastSize {
				hasLast = true
				lastPos = res.Pos
				lastSize = popSize
				pop.SetGlobalPosition(res.Pos)
			}
			notifyPlacement(res)
		},
	})
	return func() {
		unreg()
		if baseDetach != nil {
			baseDetach()
		}
	}
}

// BindPopupAnchor positions popup immediately relative to trigger and re-anchors
// automatically whenever popup resizes (e.g. searchable dropdown filtering).
func BindPopupAnchor(popupRef, triggerRef *runtime.Ref[runtime.ControlHandle], cfg AnchorConfig) (detach func()) {
	active := true
	userNotify := cfg.OnPositionChange
	var (
		hasLastPlacement bool
		lastPlacement    Placement
	)
	stepCfg := cfg
	stepCfg.OnPositionChange = func(res PlacementResult) {
		if userNotify == nil {
			return
		}
		if !hasLastPlacement || res.Placement != lastPlacement {
			hasLastPlacement = true
			lastPlacement = res.Placement
			userNotify(res)
		}
	}
	reanchor := func() {
		if !active || popupRef == nil || triggerRef == nil {
			return
		}
		pop, ok1 := popupRef.Get()
		trig, ok2 := triggerRef.Get()
		if !ok1 || !ok2 {
			return
		}
		PositionMeasurableNow(pop, trig, stepCfg)
	}
	reanchor()
	if popupRef != nil && runtime.ResizedEventID != 0 {
		if pop, ok := popupRef.Get(); ok && pop.Host() != nil {
			pop.Host().BindEvent(pop.NodeID(), runtime.ResizedEventID, reanchor)
		}
	}
	return func() {
		active = false
	}
}
