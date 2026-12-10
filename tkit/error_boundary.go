package tkit

import (
	"fmt"

	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/ui"
)

var errBoundaryStyle = style.NewClass("tkit.ErrorBoundary",
	style.PaddingAll(12),
	style.Radius(6),
	style.BgToken(style.TokenSurfaceCard),
	style.BorderToken(1, style.TokenDanger),
)

// TErrorBoundary isolates descendant Mount and Watch panics so a broken widget
// never crashes the host game/application process.
type TErrorBoundary struct {
	Fallback func(err any, reset func()) runtime.View
	OnError  func(err any, stack []byte)
	Children runtime.View
}

func (eb TErrorBoundary) Mount(m *runtime.Assembler) {
	fb := eb.Fallback
	if fb == nil {
		fb = func(err any, reset func()) runtime.View {
			return ui.Panel(
				ui.HBox(
					ui.Label(fmt.Sprintf("Widget Error: %v", err)).
						FontColor(style.Hex(0xEF4444)).
						ExpandH(),
					ui.Button("Retry").OnClick(reset),
				).Gap(8),
			).Class(errBoundaryStyle).TestID("gx-error-fallback")
		}
	}
	m.MountErrorBoundary(eb.Children, fb, eb.OnError)
}
