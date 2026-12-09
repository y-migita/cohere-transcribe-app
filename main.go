package main

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "Live Transcribe",
		Width:     1100,
		Height:    780,
		MinWidth:  720,
		MinHeight: 520,
		AssetServer: &assetserver.Options{
			Assets: assets,
			// 埋め込みにないパスは App に回す(録音の音声を返す)
			Handler: audioServer{app},
		},
		// WebView 自体は透明にして、画面が描かれるまではウィンドウの背景色を見せる。
		// WebView の既定の白が出ないので、ダークのとき起動直後に白くちらつかない
		BackgroundColour: windowBackground(systemIsDark()),
		// DisableZoom は mac.Options を渡す前と同じ(緑のボタンは押せない)にするため
		Mac:           &mac.Options{WebviewIsTransparent: true, DisableZoom: true},
		OnStartup:     app.startup,
		OnShutdown:    app.shutdown,
		OnBeforeClose: app.beforeClose,
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}
