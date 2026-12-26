package app

// COS 驾驶舱窗口（2026-12-26 嵌入提案切片 1，创始人批「批」后动工）。
//
// 为什么有：COS 驾驶舱（网关 cockpit 页）此前只在浏览器/app 模式窗口里；
// 本文件让 Alma 桌面本体菜单能直接开驾驶舱窗口，审批动作仍走网关 COS 会话鉴权
// （decided_by=登录人本人），窗口本身不持任何业务写口、不存凭据。
//
// 边界：只读视图 + 网关代理的批准/驳回；不直连 COS API；URL 走环境变量可配。

import (
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// cockpitWin 单例：已开则复用并前置，不叠窗口。
var cockpitWin *mygo.Window

func cosCockpitURL() string {
	if u := os.Getenv("COS_COCKPIT_URL"); u != "" {
		return u
	}
	return "http://127.0.0.1:8790/cockpit"
}

// OpenCockpitWindow 打开（或前置）COS 驾驶舱窗口。
func (a *App) OpenCockpitWindow() {
	if cockpitWin != nil {
		cockpitWin.Show()
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "COS 驾驶舱",
		Width:           960,
		Height:          720,
		MinWidth:        480,
		MinHeight:       400,
		BackgroundColor: "#0f1420",
		Content:         ui.View(func(_ *ui.Context) {}),
	})
	cockpitWin = win
	win.OnClosed(func() { cockpitWin = nil })
	v, err := win.NewWebView(mygo.WebViewOptions{
		Page: mygo.PageOptions{Untrusted: true},
	})
	if err != nil {
		cockpitWin = nil
		win.Close()
		return
	}
	_ = v.Page().LoadURL(cosCockpitURL())
	win.Show()
}
