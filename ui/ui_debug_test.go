//go:build race || sigdebug

package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gradii/gx/gxtest"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/ui"
)

func TestDebugFunctionalCompClosesDIWindowBeforeWatches(t *testing.T) {
	var panicMsg string
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicMsg = fmt.Sprint(rec)
			}
		}()
		gxtest.Mount(ui.Comp("LeakyComp", func(c *runtime.Ctx) runtime.View {
			return ui.Label().BindText(runtime.Fn(func() string {
				return prefixToken.Inject(c) // Illegal inside reactive binding!
			}))
		}))
	}()
	if !strings.Contains(panicMsg, "outside component Init/Build context") {
		t.Fatalf("expected reactive binding Inject inside ui.Comp to panic in debug mode, got %q", panicMsg)
	}
}
