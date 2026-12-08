// Pingo is the window of the Pingo VPN client. It talks to the Pingo service, which owns the
// tunnel; closing the window does not disconnect.
package main

import (
	"embed"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

func main() {
	app := NewApp()
	app.link = linkFromArgs(os.Args[1:])
	err := wails.Run(&options.App{
		Title:     "Pingo",
		Width:     400,
		Height:    680,
		MinWidth:  360,
		MinHeight: 540,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		// Matches the page background in both themes closely enough to avoid a flash.
		BackgroundColour: &options.RGBA{R: 237, G: 241, B: 240, A: 1},
		OnStartup:        app.startup,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "pingo-vpn-window-6f1d2c",
			// Opening Pingo again, or a pingo:// link, brings this window forward.
			OnSecondInstanceLaunch: func(d options.SecondInstanceData) {
				runtime.WindowUnminimise(app.ctx)
				runtime.WindowShow(app.ctx)
				if l := linkFromArgs(d.Args); l != "" {
					runtime.EventsEmit(app.ctx, "link", l)
				}
			},
		},
		Windows: &windows.Options{
			Theme: windows.SystemDefault,
			// A small window gains nothing from GPU compositing; skipping it saves the
			// WebView2 GPU process (memory and power).
			WebviewGpuIsDisabled: true,
			// An app window does not zoom (Ctrl+scroll zoom is off by default; this is the
			// trackpad pinch).
			DisablePinchZoom:     true,
			DisableWindowIcon:    false,
			WebviewIsTransparent: false,
		},
		Linux: &linux.Options{
			Icon:        icon,
			ProgramName: "pingo", // matches pingo.desktop, so the dock shows Pingo's icon
			// As on Windows: no GPU process for a small window.
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
		Bind: []interface{}{app},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}
