//go:build race || sigdebug

package gxtest

import (
	"strings"
	"testing"

	"github.com/gradii/gx/ui"
	"github.com/gradii/signals"
)

func TestShowDebugLabelsAndZeroAllocSwitch(t *testing.T) {
	rt := signals.NewRuntime()
	sel := rt.NewSignal(0)
	app := MountWithRuntime(rt, ui.Show(func() bool { return sel.Get() == 1 }, ui.Label("one")).
		ElseIf(func() bool { return sel.Get() == 2 }, ui.Label("two")))
	defer app.Destroy()

	if dump := app.Root.DumpTree(); !strings.Contains(dump, "[Show:none]") {
		t.Fatalf("expected initial [Show:none] in DumpTree, got:\n%s", dump)
	}

	sel.Set(1)
	app.Flush()
	if dump := app.Root.DumpTree(); !strings.Contains(dump, "[Show:#0]") {
		t.Fatalf("expected [Show:#0] in DumpTree, got:\n%s", dump)
	}

	sel.Set(2)
	app.Flush()
	if dump := app.Root.DumpTree(); !strings.Contains(dump, "[Show:#1]") {
		t.Fatalf("expected [Show:#1] in DumpTree, got:\n%s", dump)
	}

	sel.Set(0)
	app.Flush()
	if dump := app.Root.DumpTree(); !strings.Contains(dump, "[Show:none]") {
		t.Fatalf("expected [Show:none] after deselect in DumpTree, got:\n%s", dump)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		sel.Set(1)
		app.Flush()
		sel.Set(2)
		app.Flush()
	}); allocs != 0 {
		t.Fatalf("show switching allocated %.1f objects in debug build", allocs)
	}
}
