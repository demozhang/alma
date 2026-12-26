package app

// COS 驾驶舱窗口（2026-12-26 嵌入提案切片 1，创始人批「批」后动工）。
//
// 为什么有：COS 驾驶舱（网关 cockpit 页）此前只在浏览器/app 模式窗口里；
// 本文件让 Alma 桌面本体菜单能直接开驾驶舱窗口，审批动作仍走网关 COS 会话鉴权
// （decided_by=登录人本人），窗口本身不持任何业务写口、不存凭据。
//
// 边界：只读视图 + 网关代理的批准/驳回；不直连 COS API；URL 走环境变量可配。
//
// 三个踩坑固化（2026-12-27 真机调试，别回退）：
//  1. 菜单项必须包进 Submenu——macOS 菜单栏顶层项无子菜单不渲染（见 menus_app.go）。
//  2. webview 必须由 Content 用 ui.WebView 渲染——mygo 按 Content 的 frame 摆放
//     webview（placeWebViews），空 Content 会让 webview 隐形成白窗（照抄 gwlive_window.go）。
//  3. 必须挂命名持久会话——否则 cookie 临时、关窗即丢、每次重登。

import (
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// cockpitWin / cockpitView：驾驶舱窗口单例及其 webview。
var cockpitWin *mygo.Window
var cockpitView *mygo.WebView

func cosCockpitURL() string {
	if u := os.Getenv("COS_COCKPIT_URL"); u != "" {
		return u
	}
	return "http://127.0.0.1:8790/cockpit"
}

// cockpitContentView 是窗口的 Content：webview 建好后用它撑满整窗；
// 建好之前什么都不画，透出窗口的深色底。
func (a *App) cockpitContentView(c *ui.Context) {
	if cockpitView != nil {
		ui.WebView(c, cockpitView).Grow(1)
	}
}

// OpenCockpitWindow 打开（或前置）COS 驾驶舱窗口。
func (a *App) OpenCockpitWindow() {
	if cockpitWin != nil {
		cockpitWin.Show()
		cockpitWin.Focus()
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "COS 驾驶舱",
		Width:           960,
		Height:          720,
		MinWidth:        480,
		MinHeight:       400,
		BackgroundColor: "#0f1420",
		Content:         ui.View(a.cockpitContentView),
	})
	cockpitWin = win
	win.OnClosed(func() { cockpitWin = nil; cockpitView = nil })
	v, err := win.NewWebView(mygo.WebViewOptions{
		URL: cosCockpitURL(),
		// 持久会话：cookie（cos_session）存磁盘，登录一次后关窗/重启都还在，
		// 不用每次重登（mygo.NewSession 按名字持久化，session.go:31）。
		Page: mygo.PageOptions{Session: mygo.NewSession("cos-cockpit")},
	})
	if err != nil {
		cockpitWin = nil
		win.Close()
		return
	}
	cockpitView = v
	win.Invalidate() // 让 Content 重渲染，把刚建好的 webview 摆上去
	win.Show()
}

// ---- 完整 COS 控制台窗口（2026-12-27，Alma 客户端改造第二步）----
// 驾驶舱是审批小窗；控制台是完整 COS 客户端（今日运营/待办/订单监控/报警/KPI）。
// 两窗共用同一个持久会话 cos-cockpit：登录一次，两边都认（cookie 按主机共享）。

var cosConsoleWin *mygo.Window
var cosConsoleView *mygo.WebView

func cosConsoleURL() string {
	if u := os.Getenv("COS_CONSOLE_URL"); u != "" {
		return u
	}
	return "http://127.0.0.1:8010/console/slack.html"
}

func (a *App) cosConsoleContentView(c *ui.Context) {
	if cosConsoleView != nil {
		ui.WebView(c, cosConsoleView).Grow(1)
	}
}

// OpenCosConsoleWindow 打开（或前置）完整 COS 控制台窗口。
func (a *App) OpenCosConsoleWindow() {
	if cosConsoleWin != nil {
		cosConsoleWin.Show()
		cosConsoleWin.Focus()
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "COS 控制台",
		Width:           1280,
		Height:          860,
		MinWidth:        900,
		MinHeight:       600,
		BackgroundColor: "#0f1420",
		Content:         ui.View(a.cosConsoleContentView),
	})
	cosConsoleWin = win
	win.OnClosed(func() { cosConsoleWin = nil; cosConsoleView = nil })
	v, err := win.NewWebView(mygo.WebViewOptions{
		URL: cosConsoleURL(),
		// 与驾驶舱同一个持久会话：登录态共享。
		Page: mygo.PageOptions{Session: mygo.NewSession("cos-cockpit")},
	})
	if err != nil {
		cosConsoleWin = nil
		win.Close()
		return
	}
	cosConsoleView = v
	win.Invalidate()
	win.Show()
}
