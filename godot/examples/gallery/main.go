// Command gallery boots the standalone Godot 4.8 interactive Component Gallery
// for github.com/gradii/gx.
//
// Run interactively from this directory with:
//
//	go tool gd run
//
// Or run headless smoke verification with:
//
//	godot --headless --path ./graphics -- --smoke-quit
package main

import (
	"os"

	"github.com/gradii/gx/godot"
	"github.com/gradii/gx/godot/examples/gallery/app"
	"github.com/gradii/gx/runtime"
	"github.com/gradii/gx/schema"
	"github.com/gradii/gx/style"
	"github.com/gradii/gx/tkit"
	"graphics.gd/classdb/Control"
	"graphics.gd/classdb/OS"
	"graphics.gd/classdb/SceneTree"
	"graphics.gd/startup"
)

func hasSmokeQuitFlag() bool {
	for _, a := range os.Args {
		if a == "--smoke-quit" {
			return true
		}
	}
	for _, a := range OS.GetCmdlineUserArgs() {
		if a == "--smoke-quit" {
			return true
		}
	}
	return false
}

func main() {
	godot.RegisterClasses()
	startup.LoadingScene()

	srt := godot.NewRuntime()
	themeSig := schema.NewThemeSignal(srt, style.DarkTokens())
	toastSvc := tkit.NewToastService(srt)

	quitFrames := 0
	if hasSmokeQuitFlag() {
		quitFrames = 2
	}

	gxApp := godot.MountApp(Control.Nil, app.BuildGalleryRoot(srt), godot.MountOptions{
		Runtime:             srt,
		ThemeSig:            themeSig,
		AutoQuitAfterFrames: quitFrames,
		Bindings: []runtime.Binding{
			app.ThemeControllerToken.Bind(themeSig),
			tkit.ToastToken.Bind(toastSvc),
		},
	})
	SceneTree.Add(gxApp.RootNode())

	startup.Scene()
	gxApp.Destroy()
}
