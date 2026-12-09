package headless

import "github.com/gradii/gx/style"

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

// PlacementResult holds the final screen position and resolved placement after
// 4-edge viewport collision flipping and margin clamping.
type PlacementResult struct {
	Pos       style.Vec2
	Placement Placement
	Flipped   bool
}

// ComputePlacement solves zero-flicker floating overlay placement using the
// popup's same-frame GetCombinedMinimumSize() against viewportRect (auto-flipping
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
		default: // BottomStart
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
	flipped := false

	switch preferred {
	case BottomStart, BottomCenter, BottomEnd:
		if pos.Y+popupSize.Y > maxY {
			alt := opposite(preferred)
			altPos := placeCoords(alt)
			if altPos.Y >= minY || (trigger.Pos.Y-minY) > (maxY-trigger.Bottom()) {
				pos = altPos
				resolved = alt
				flipped = true
			}
		}
	case TopStart, TopCenter, TopEnd:
		if pos.Y < minY {
			alt := opposite(preferred)
			altPos := placeCoords(alt)
			if altPos.Y+popupSize.Y <= maxY || (maxY-trigger.Bottom()) > (trigger.Pos.Y-minY) {
				pos = altPos
				resolved = alt
				flipped = true
			}
		}
	case RightStart:
		if pos.X+popupSize.X > maxX {
			alt := LeftStart
			altPos := placeCoords(alt)
			if altPos.X >= minX {
				pos = altPos
				resolved = alt
				flipped = true
			}
		}
	case LeftStart:
		if pos.X < minX {
			alt := RightStart
			altPos := placeCoords(alt)
			if altPos.X+popupSize.X <= maxX {
				pos = altPos
				resolved = alt
				flipped = true
			}
		}
	}

	// Clamp orthogonally within viewport margins so popovers never clip off-screen.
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
		Flipped:   flipped,
	}
}
