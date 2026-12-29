// Alma in a browser: the same native UI compiled to WebAssembly (GOOS=js
// GOARCH=wasm), drawn by MyGo's WebGL backend, and served by alma-server,
// whose API it talks to on the page's own origin. There is no local
// backend, updater, tray or child process: the server is the computer.
package main

import (
	"log"
	"syscall/js"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/app"
	"github.com/yetone/alma/desktop-native/internal/webfiles"
)

// version is the release this page was built from (almapack -web-only).
var version string

func main() {
	if version != "" {
		mygo.App.SetVersion(version)
	}
	a := app.New()
	webfiles.Arrived = a.WebFileArrived
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "Alma",
			BackgroundColor: "light-dark(#ffffff, #282c34)",
			Content:         ui.View(a.View),
		})
		a.Attach(win)
		a.Connect(js.Global().Get("location").Get("origin").String())
		// Web 统一入口（8011）：登录页 cookie 已在浏览器；启动即尝试 hydrate 并直落承诺 OS 主栏。
		a.WebOpenCOS()
	})
	mygo.App.OnQuit(a.Close)
	if err := mygo.App.Run(); err != nil {
		log.Println(err)
	}
}
