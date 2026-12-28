package app

// COS × Alma 平台功能融合（2026-12-28）：
//   - 侧栏「承诺 OS」入口显示与 COS 工作台同口径的「要你办」角标；
//   - COS 分区侧栏加入「Alma 助理」组：COS 助手（当前分区线程或 bot DM）、
//     COS 值班（bot DM）、深挖今天（Alma 原生协作房间）；
//   - COS 抽屉「在 Alma 打开」：把页内对话提升为 Alma 完整线程视图（文件/变更/终端等）。
//
// 只用 Alma 原生既有能力：api.ListBots / OpenBotDM / navigate(threadID)；
// 不新建后端 API，不写企业数据（只读跳转/开房间已有）。

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosAlmaBotIDBySlug 按 slug 找 Alma 机器人 id（cos / cos-duty 等；含禁用由
// ListBots(includeDisabled=true) 返回，不硬编码某个环境的 bot id 后缀）。
func (a *App) cosAlmaBotIDBySlug(slug string) (string, error) {
	c := a.client
	if c == nil {
		return "", errAlmaNotReady()
	}
	ctx, cancel := context.WithTimeout(a.ctxOrBg(), 12*time.Second)
	defer cancel()
	list, err := c.ListBots(ctx, true)
	if err != nil {
		return "", err
	}
	for _, b := range list.Bots {
		if b.Slug == slug || b.ID == slug {
			return b.ID, nil
		}
	}
	return "", errAlmaBotMissing(slug)
}

type cosAlmaErr string

func (e cosAlmaErr) Error() string { return string(e) }
func errAlmaNotReady() error       { return cosAlmaErr("Orvia 服务未就绪") }
func errAlmaBotMissing(slug string) error {
	return cosAlmaErr("没找到 Alma 机器人：" + slug + "（可在侧栏「管理」里确认）")
}

// cosOpenAlmaBotThread 在 Alma 主界面打开某机器人的 DM 线程（异步找 id → OpenBotDM → navigate）。
// 失败时把原因写到 s.note（不弹窗、不吞错）。
func (a *App) cosOpenAlmaBotThread(s *cosPanel, slug, label string) {
	go func() {
		id, err := a.cosAlmaBotIDBySlug(slug)
		if err != nil {
			a.cosMutateState(s, func() { s.note = label + " 打开失败：" + err.Error() })
			return
		}
		c := a.client
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 12*time.Second)
		tid, err := c.OpenBotDM(ctx, id)
		cancel()
		if err != nil {
			a.cosMutateState(s, func() { s.note = label + " 打开失败：" + err.Error() })
			return
		}
		a.update(func() { a.navigate(tid) })
	}()
}

// cosOpenCurrentAskInAlma 打开本分区 COS 助手对话：
// 已有页内线程 → 直接跳该 Alma 线程；没有 → 打开 COS 助手 bot DM（不新造线程）。
func (a *App) cosOpenCurrentAskInAlma(s *cosPanel) {
	if st := cosAskSt; st != nil {
		if tid := st.thr[s.section]; tid != "" {
			a.navigate(tid)
			return
		}
	}
	a.cosOpenAlmaBotThread(s, "cos", "COS 助手")
}

// cosOpenDutyInAlma 打开 COS 值班 bot 的 Alma DM 线程。
func (a *App) cosOpenDutyInAlma(s *cosPanel) {
	a.cosOpenAlmaBotThread(s, "cos-duty", "COS 值班")
}

// cosWorkbenchBadgeTotal 工作台「要你办」总数：可见审批 + 待办 L2/通知三桶 + 未读提及
// （与 cosNavList 的工作台角标同口径；cosEntry 侧栏入口也复用它）。
func cosWorkbenchBadgeTotal(s *cosPanel) int {
	if s == nil || !s.authed {
		return 0
	}
	todoBadge := 0
	if s.inbox != nil {
		todoBadge = cosTodoBadgeCount(s.inbox.Levels, s.inbox.Items)
	}
	mt, _ := s.client.tenantInfo()
	unread := 0
	if mst := cosmentionsGetState(); mst.data != nil && mst.tenant == mt {
		ids := make([]string, 0, len(mst.data.Items))
		for _, it := range mst.data.Items {
			ids = append(ids, it.ID)
		}
		unread = cosUnreadCount(cosReadsGet().readsFor(mt), ids)
	}
	return cosWbVisibleApprovalCount(s, time.Now()) + todoBadge + unread
}

// ---- 融合导航图标（与 Alma 侧栏图标同描边粗细）----

var (
	cosINavWorkbench = lucide(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)
	cosINavBrief     = lucide(`<rect width="7" height="9" x="3" y="3" rx="1"/><rect width="7" height="5" x="14" y="3" rx="1"/><rect width="7" height="9" x="14" y="12" rx="1"/><rect width="7" height="5" x="3" y="16" rx="1"/>`)
	cosINavAlerts    = lucide(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>`)
	cosINavOrders    = lucide(`<path d="M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z"/><path d="M12 22V12"/><path d="m3.3 7 7.703 4.734a2 2 0 0 0 1.994 0L20.7 7"/><path d="m7.5 4.27 9 5.15"/>`)
	cosINavKPI       = lucide(`<path d="M3 3v18h18"/><path d="M18 17V9"/><path d="M13 17V5"/><path d="M8 17v-3"/>`)
	cosINavBoard     = lucide(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M8 7v7"/><path d="M12 7v4"/><path d="M16 7v9"/>`)
	cosINavMentions  = lucide(`<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>`)
	cosIAsk          = lucide(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`)
	cosIDuty         = lucide(`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>`)
	cosIDigest       = lucide(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/>`)
)

func cosSectionIcon(sec string) *ui.SVG {
	switch sec {
	case cosSecWorkbench:
		return cosINavWorkbench
	case cosSecBrief:
		return cosINavBrief
	case cosSecAlerts:
		return cosINavAlerts
	case cosSecOrders:
		return cosINavOrders
	case cosSecKPI:
		return cosINavKPI
	case cosSecBoard:
		return cosINavBoard
	case cosSecMentions:
		return cosINavMentions
	}
	return cosIShield
}

// cosAlmaLinkRow Alma 协作入口行（侧栏「Alma 助理」组）：与 COS 分区行同尺寸/同 hover，
// 但非分区选中态（点击=打开 Alma 线程 / 房间，路由切走后正常回到 Alma）。
func (a *App) cosAlmaLinkRow(c *ui.Context, s *cosPanel, p *theme.Palette, key, label, tip string, icon *ui.SVG, onClick func()) {
	b := ui.ButtonBase(c.Key("cos-alma-"+key)).FillWidth().Shrink(0).Height(30).Radius(6).Padding(0, 8).
		Gap(6).AlignItems(ui.Center).Label(label).Tooltip(tip).Margin(0, 0, 2, 0)
	fg := p.Foreground.Alpha(0.78)
	if b.Hovered() {
		b.Background(rowHover(p))
		fg = p.Foreground
	}
	b.Children(func() {
		ui.Icon(c, icon).Size(14, 14).Shrink(0).TextColor(fg)
		ui.Text(c, label).Grow(1).MinWidth(0).TextAlign(ui.Start).FontSize(textSm).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() {
		onClick()
	}
}

// cosDeepLinkSection 解析 Alma 聊天里的承诺 OS 深链：
//
//	alter://cos            → workbench
//	alma://cos/brief       → brief
//	cos://alerts           → alerts
//
// 其它 / 非法 → ("", false)。纯函数，测试靶。
func cosDeepLinkSection(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	var route string
	switch u.Scheme {
	case "alma":
		route = strings.Trim(u.Host+u.Path, "/")
	case "cos":
		route = "cos/" + strings.Trim(u.Host+u.Path, "/")
	default:
		return "", false
	}
	if route == "cos" || route == "cos/" {
		return cosSecWorkbench, true
	}
	if !strings.HasPrefix(route, "cos/") {
		return "", false
	}
	sec := strings.TrimPrefix(route, "cos/")
	sec = strings.Trim(sec, "/")
	if sec == "" {
		return cosSecWorkbench, true
	}
	switch sec {
	case cosSecWorkbench, cosSecBrief, cosSecAlerts, cosSecOrders, cosSecKPI,
		cosSecBoard, cosSecApprovals, cosSecTodo, cosSecMentions, cosSecLearning, cosSecLedger:
		return sec, true
	}
	return "", false
}

// cosDeepLinkSectionFromOS alma://cos/<sec> / cos://<sec> 的 OS 入口（CVTeamOpenURL 调）。
func (a *App) cosDeepLinkOpen(raw string) bool {
	sec, ok := cosDeepLinkSection(raw)
	if !ok {
		return false
	}
	a.update(func() {
		a.updRestoreMarkExplicit()
		a.navigate(cosRoute)
		s := a.cosMainEnsure()
		a.cosEnterSection(s, sec)
	})
	return true
}
