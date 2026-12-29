package app

// COS 主栏视图（2026-12-27，设计：commitment-os docs/plans/2026-12-27-COS嵌入Alma主界面-设计.md）。
//
// 为什么有：独立弹窗没意义（要弹窗直接开浏览器）。COS 要做成 Alma 主界面的
// 一等公民——侧栏一个「承诺 OS」入口（跟 Boards/Legion 并列），点进去主栏
// 渲染 COS 视图（原生 mygo UI，非 WebView）。
//
// 怎么挂的（照 Boards/Legion 的现成口子，不加新机制）：
//   - 路由：/cos 是主栏页面路由（cv.page），cvPage() 分发到 cosPage；
//   - 入口：hdsNav（herdr 侧栏）与 sidebar()（Alma 侧栏）各摆一行 cosEntry；
//   - 数据：完全复用 cos_native_panel.go 的 cosClient 与 cosView 视图，
//     只是状态实例不同（cosMainSt，win == nil，重画走 App.update）。
//
// 红线：不改 Alma 原有结构（只加行/加 case）；不套壳；独立窗兜底保留。

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosRoute 是承诺 OS 页面的主栏路由（无线程时显示，同 /team、/agents/boards）。
const cosRoute = "/cos"

// cosIShield 是侧栏入口的图标（盾牌：审批/承诺）。
var cosIShield = lucide(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>`)

// cosMainSt 是主栏 COS 视图的状态（与独立窗的 cosPanelSt 各一份，
// 数据层各自的 cosClient；会话文件同一份，谁登录都算数）。
var cosMainSt *cosPanel

// cosMainEnsure 取（首次创建）主栏 COS 视图状态；有持久化会话就静默
// whoami 复核，有效直接进已登录态（同独立窗的开箱逻辑）。
// WebOpenCOS 在 Web 构建启动时调用：8011 登录页种下的同源 cookie 经 cosMainEnsure 的
// /auth/me hydrate 成功后，自动进入「承诺 OS」原生主栏（单壳落地页，无需用户再点侧栏）。
func (a *App) WebOpenCOS() {
	if !webBuild {
		return
	}
	a.cosMainEnsure()
}

// cosApplyLoginOpenSection Web 深链：/alma-tenant-select?open=platform-admin 在平台管理员
// 登录成功后初始直接进「系统管理」；普通租户账号/非 Web 构建一律忽略。
func (a *App) cosApplyLoginOpenSection(s *cosPanel) {
	if s == nil || s.client == nil || !cosWebMode() || !s.client.platform {
		return
	}
	if strings.TrimSpace(cosWebURLQuery("open")) == "platform-admin" {
		s.section = cosSecPlatformAdmin
	}
}

func (a *App) cosMainEnsure() *cosPanel {
	if cosMainSt != nil {
		return cosMainSt
	}
	s := &cosPanel{client: newCosClient(), prefix: "cosm-", origin: "经 Orvia 承诺 OS 视图"}
	cosMainSt = s
	a.cosPollStart(s) // 切片 2'5：主界面首次出现即启动 5 分钟低频轮询（角标+新待批 L2，见 cos_poll.go）
	if s.client.loadSession() {
		go func() {
			err := s.client.whoami()
			if err != nil {
				a.cosMutateState(s, func() { s.loading = false })
				if cosWebMode() {
					cosWebGoLogin() // Web：整页回独立登录页，不在壳内停登录表单
				}
				return // 会话过期，安静回登录页
			}
			a.cosMutateState(s, func() {
				s.loading, s.authed = false, true
				a.cosApplyLoginOpenSection(s)
			})
			// 网络请求不能占 UI 主线程（Web 构建会卡住渲染/回调）；放到后台 goroutine。
			go func() { a.cosAfterLoginMain(s); a.cosFetchInto(s) }()
			if webBuild {
				a.update(func() { a.navigate(cosRoute) }) // Web 单壳默认落承诺 OS 原生主栏（8011 登录后直达）
			}
		}()
	} else if webBuild {
		// Web 统一入口（8011）：浏览器已通过 HTML 登录页种下同源 cos_session cookie，
		// 这里自动 /auth/me 免二次登录（2026-12-28 创始人：登录窗口要用 web 的方式）。
		// Go WASM 的 fetch 同源自动带浏览器 cookie（含 HttpOnly cos_session）。
		s.loading = true
		go func() {
			err := s.client.whoami()
			if err != nil {
				a.cosMutateState(s, func() { s.loading = false })
				if cosWebMode() {
					cosWebGoLogin() // Web：整页回独立登录页，不在壳内停登录表单
				}
				return // 没登录/过期 → 显示登录视图
			}
			a.cosMutateState(s, func() {
				s.loading, s.authed = false, true
				a.cosApplyLoginOpenSection(s)
			})
			// 网络请求不能占 UI 主线程（Web 构建会卡住渲染/回调）；放到后台 goroutine。
			go func() { a.cosAfterLoginMain(s); a.cosFetchInto(s) }()
			if webBuild {
				a.update(func() { a.navigate(cosRoute) }) // Web 单壳默认落承诺 OS 原生主栏（8011 登录后直达）
			}
		}()
	}
	return s
}

// cosEntry 是侧栏的「承诺 OS」行：herdr 侧栏（Boards/Legion 之下）与
// Alma 侧栏共用。COS 是本机固定服务，不分 host，所以不接 hdsSel。
func (a *App) cosEntry(c *ui.Context, p *theme.Palette) {
	active := a.cvRoute() == cosRoute
	label := "承诺 OS"
	b := ui.ButtonBase(c.Key("cos-entry")).FillWidth().Shrink(0).Height(32).Gap(8).Radius(7).Padding(0, 8).
		AlignItems(ui.Center).Label(label).Margin(0, 0, 4, 0)
	fg := p.Foreground.Alpha(0.78)
	if active {
		fg = p.Foreground
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Transition(colorFade(150 * time.Millisecond))
	fg = fadeColor(b, fgKey{}, fg, 150*time.Millisecond)
	sc := float32(1)
	if b.Pressed() {
		sc = .985
	}
	if sc = b.AnimateWith(bdPressKey{}, sc, bdPressDur, bdEaseOut); sc != 1 {
		b.TransformOrigin(.5, .5).Scale(sc, sc)
	}
	b.Children(func() {
		if active && !w3On() {
			ui.Box(c.Key("hl")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(7).Background(p.Foreground.Alpha(0.07)).PassThrough().
				Transition(ui.ElementTransition{Animation: &hdsSpring, Match: hdsRowMatch{}})
		}
		ui.Icon(c, cosIShield).Size(14, 14).Shrink(0).TextColor(fg)
		ui.Text(c, label).Grow(1).MinWidth(0).TextAlign(ui.Start).FontSize(textSm).LineHeight(lhSm).TextColor(fg).MaxLines(1)
		if cosMainSt != nil {
			if n := cosWorkbenchBadgeTotal(cosMainSt); n > 0 {
				sbCountBadge(c, p, itoa(n), p.MutedForeground)
			}
		}
	})
	if b.Clicked() {
		if cur := a.cvRoute(); cur != cosRoute {
			cosScopeLastPersonalRoute = cur
		}
		a.navigate(cosRoute)
	}
}

// cosPage 是主栏的承诺 OS 页面（/cos）：未登录出登录表单（复用独立面板的），
// 登录后是功能区（顶栏 + 左窄导航 + 内容，cos_sections.go）。
func (a *App) cosPage(c *ui.Context, p *theme.Palette) {
	s := a.cosMainEnsure()
	ui.Column(c.Key("cos-page")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if !s.authed {
			if s.loading {
				ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, "正在检查登录状态…").FontSize(textSm).TextColor(p.MutedForeground)
				})
				return
			}
			if cosWebMode() {
				// Web 登录由独立登录页（/console/login.html）负责；壳内只给过渡文案，不渲染登录表单。
				ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, "正在前往登录页…").FontSize(textSm).TextColor(p.MutedForeground)
				})
				return
			}
			a.cosLoginView(c, s, p)
			return
		}
		a.cosMainShell(c, s, p)
	})
}
