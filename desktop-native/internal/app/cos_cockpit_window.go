package app

// COS 完整控制台窗口（2026-12-27，Alma 客户端改造第二步）。
//
// 为什么有：把完整 COS 客户端（今日运营/待办/订单监控/报警/KPI）搬进 Alma 桌面本体
// 菜单的一个窗口，作深度功能兜底/下钻。高频的审批流已原生成 mygo UI 面板
// （见 cos_native_panel.go，不再是网页套壳）。
//
// 边界：控制台是 WebView 加载 web 控制台（功能全）；会话用命名持久会话 cos-cockpit
// （cookie 按主机共享）。原生审批面板另走自己的会话持久化（~/.alma-cos-session.json），
// 两者登录态各自独立——统一会话是后续项。
//
// 踩坑固化（2026-12-27 真机调试，别回退）：
//  1. webview 必须由 Content 用 ui.WebView 渲染——mygo 按 Content 的 frame 摆放
//     webview（placeWebViews），空 Content 会让 webview 隐形成白窗（照抄 gwlive_window.go）。
//  2. 必须挂命名持久会话——否则 cookie 临时、关窗即丢、每次重登。

import (
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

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

// cosConsoleDeepURL 拼控制台上下文深链：?tenant=<tid>#<fragment>（fragment 例：approval=APV-… / rule=R4）。
// 已有 query 保留，只覆盖 tenant；不传 tenant 保留原 URL。
func cosConsoleDeepURL(base, fragment, tenant string) string {
	base = strings.TrimSpace(base)
	if i := strings.Index(base, "#"); i >= 0 {
		base = base[:i]
	}
	if tenant != "" {
		sep := "?"
		if strings.Contains(base, "?") {
			sep = "&"
		}
		// 粗暴替换已有 tenant 参数（避免重复）
		if strings.Contains(base, "tenant=") {
			// 用 strings 简单清理：拆 query
			parts := strings.SplitN(base, "?", 2)
			qs := []string{}
			for _, kv := range strings.Split(parts[1], "&") {
				if strings.HasPrefix(kv, "tenant=") || kv == "" {
					continue
				}
				qs = append(qs, kv)
			}
			qs = append(qs, "tenant="+tenant)
			base = parts[0] + "?" + strings.Join(qs, "&")
		} else {
			base = base + sep + "tenant=" + tenant
		}
	}
	if fragment != "" {
		base += "#" + fragment
	}
	return base
}

// OpenCosConsoleWindow 打开（或前置）完整 COS 控制台窗口（无上下文）。
func (a *App) OpenCosConsoleWindow() {
	if cosMainSt != nil && cosMainSt.client != nil {
		if tid, _ := cosMainSt.client.tenantInfo(); tid != "" {
			a.OpenCosConsoleAt("", tid)
			return
		}
	}
	a.OpenCosConsoleAt("", "")
}

// OpenCosConsoleAt 打开（或前置）完整 COS 控制台并定位到上下文：
// fragment 例 "approval=APV-…" / "rule=R4"；tenant 非空会拼 ?tenant= 让控制台选对租户。
// Web 构建（8011 统一入口）不能开 WebView 独立窗：改为同标签全页跳转
// /console/slack.html?tenant=<tid>#<fragment>（一个入口、两个模式，不用 iframe）。
func (a *App) OpenCosConsoleAt(fragment, tenant string) {
	base := cosConsoleURL()
	if webBuild {
		base = cosWebConsoleBaseURL()
	}
	target := cosConsoleDeepURL(base, fragment, tenant)
	if webBuild {
		cosOpenSameTabURL(target)
		return
	}
	if cosConsoleWin != nil && cosConsoleView != nil {
		cosConsoleWin.Show()
		cosConsoleWin.Focus()
		if fragment != "" || tenant != "" {
			_ = cosConsoleView.Page().LoadURL(target)
		}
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
		URL: target,
		// 命名持久会话：cookie 存磁盘，登录一次后关窗/重启都还在。
		Page: mygo.PageOptions{Session: mygo.NewSession("cos-cockpit")},
	})
	if err != nil {
		cosConsoleWin = nil
		win.Close()
		return
	}
	cosConsoleView = v
	win.Invalidate() // 让 Content 重渲染，把刚建好的 webview 摆上去
	win.Show()
}
