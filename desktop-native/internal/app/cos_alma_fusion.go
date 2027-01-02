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
	// 兜底（2026-12-29）：部分租户（如 uvd）Alma 里尚未配 slug=cos 的机器人，
	// 若租户已有启用机器人则回退到默认/第一个启用 bot，避免整个 COS 助手/深挖完全不可用；
	// 一个启用 bot 都没有时仍明确报「尚未配置」。
	if strings.TrimSpace(slug) == "cos" {
		fallback := ""
		for _, b := range list.Bots {
			if !b.Enabled {
				continue
			}
			if b.IsDefault {
				return b.ID, nil
			}
			if fallback == "" {
				fallback = b.ID
			}
		}
		if fallback != "" {
			return fallback, nil
		}
	}
	return "", errAlmaBotMissing(slug)
}

type cosAlmaErr string

func (e cosAlmaErr) Error() string { return string(e) }
func errAlmaNotReady() error       { return cosAlmaErr("Orvia 服务未就绪") }
func errAlmaBotMissing(slug string) error {
	switch strings.TrimSpace(slug) {
	case "cos":
		return cosAlmaErr("当前租户尚未配置 COS 助手（Alma 里没有 slug=cos 的机器人）")
	case "cos-duty":
		return cosAlmaErr("当前租户尚未配置 COS 值班（Alma 里没有 slug=cos-duty 的机器人）")
	default:
		return cosAlmaErr("没找到小诺机器人：" + slug + "（可在侧栏「管理」里确认）")
	}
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

// cosOpenCurrentAskInAlma 打开本分区 COS 助手对话。
// 2026-12-30：原实现跳 Alma 的 cos 机器人线程（没有 COS 台账访问权，只能给指路）；
// 现统一打开底部的 COS 数据助手（POST /chat，只读真值），与底部输入框同一入口。
// 函数名/命令键（ask-alma）保留以兼容既有调用与测试。
func (a *App) cosOpenCurrentAskInAlma(s *cosPanel) {
	a.cosAskOpenData(s, s.section, "")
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
	return cosWbVisibleApprovalCount(s, time.Now()) + todoBadge + cosMentionsUnread(s)
}

// cosMentionsUnread 当前账号未读提及数：本地已读记忆 + 当前已加载条目计数，
// 进入通知归档不再自动清零；只有用户查看/操作某条或点「全部标为已读」才变。
func cosMentionsUnread(s *cosPanel) int {
	if s == nil || s.client == nil {
		return 0
	}
	mt, _ := s.client.tenantInfo()
	mst := cosmentionsSt
	if mst == nil || mst.data == nil || mst.tenant != mt {
		return 0
	}
	ids := make([]string, 0, len(mst.data.Items))
	for _, it := range mst.data.Items {
		ids = append(ids, it.ID)
	}
	return cosUnreadCount(cosReadsGet().readsFor(mt), ids)
}

// ---- 融合导航图标（与 Alma 侧栏图标同描边粗细）----

var (
	cosINavWorkbench = lucide(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)
	cosINavWork      = lucide(`<rect width="18" height="18" x="3" y="4" rx="2"/><path d="M16 2v4"/><path d="M8 2v4"/><path d="M3 10h18"/><path d="m9 16 2 2 4-4"/>`)
	cosINavBrief     = lucide(`<rect width="7" height="9" x="3" y="3" rx="1"/><rect width="7" height="5" x="14" y="3" rx="1"/><rect width="7" height="9" x="14" y="12" rx="1"/><rect width="7" height="5" x="3" y="16" rx="1"/>`)
	cosINavAlerts    = lucide(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>`)
	cosINavOrders    = lucide(`<path d="M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z"/><path d="M12 22V12"/><path d="m3.3 7 7.703 4.734a2 2 0 0 0 1.994 0L20.7 7"/><path d="m7.5 4.27 9 5.15"/>`)
	cosINavKPI       = lucide(`<path d="M3 3v18h18"/><path d="M18 17V9"/><path d="M13 17V5"/><path d="M8 17v-3"/>`)
	cosINavBoard     = lucide(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M8 7v7"/><path d="M12 7v4"/><path d="M16 7v9"/>`)
	cosINavMentions  = lucide(`<path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/>`)
	cosIAsk          = lucide(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`)
	cosIDuty         = lucide(`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>`)
	cosIDigest       = lucide(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/>`)
	cosIBoard        = lucide(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M8 7v7"/><path d="M12 7v4"/><path d="M16 7v9"/>`)
	cosISettings     = lucide(`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`)
	cosIFollow       = lucide(`<rect width="8" height="4" x="8" y="2" rx="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/><path d="m9 14 2 2 4-4"/>`)
	cosIAI           = lucide(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/><path d="M20 3v4"/><path d="M22 5h-4"/><path d="M4 17v2"/><path d="M5 18H3"/>`)
	cosILegion       = lucide(`<path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z"/><line x1="4" x2="4" y1="22" y2="15"/>`)
)

func cosSectionIcon(sec string) *ui.SVG {
	switch sec {
	case cosSecWorkbench:
		return luMessageSquare
	case cosSecWork:
		return cosINavWork
	case cosSecFollow:
		return cosIFollow
	case cosSecAI:
		return cosIAI
	case cosSecBrief:
		return cosINavBrief
	case cosSecPatrol:
		return cosINavPatrol
	case cosSecAlerts:
		return cosINavAlerts
	case cosSecOpsAlerts:
		return cosIconSiren
	case cosSecNotify:
		return hdsIBell
	case cosSecOrders:
		return cosINavOrders
	case cosSecCustomers:
		return cosINavCustomersIcon
	case cosSecInventory:
		return cosINavInventoryIcon
	case cosSecKPI:
		return cosINavKPI
	case cosSecAnalysis:
		// 新 IA「分析」单入口（内部 tabs 复用 KPI/账本/学习/决策/专有）。
		return cosIconChartPie
	case cosSecBoard:
		return cosINavBoard
	case cosSecMentions:
		return cosINavMentions
	case cosSecWorkspaceFiles:
		// 工作区文件与今日运营分开（C-04）：文件夹图标。
		return piFolderOpen
	case cosSecSettings:
		return cosISettings
	// 设置成员页图标：此前全部落到默认盾牌，所有设置卡长得一样；按语义分配。
	case cosSecRules:
		return artFIScrollText
	case cosSecApprovalCenter:
		return siMCCircleCheckBig
	case cosSecOnboarding:
		return sbICompass
	case cosSecWorkflows:
		return artFIGitBranch
	case cosSecAutomations:
		return c3iZap
	case cosSecNotices:
		return luMailDot
	case cosSecSources:
		return artFIDatabase
	case cosSecConnectors:
		return artFIGlobe
	case cosSecCapabilities:
		return hdsILayers
	case cosSecPluginTools:
		return artFIPackage
	case cosSecApps:
		return nwIAppWindow
	case cosSecConfigCenter:
		return artFIFileKey
	case cosSecSystem:
		return siAbShieldCheck
	case cosSecSysExtra:
		return smartISettings
	case cosSecSsoGroups:
		return cosIconUserCog
	case cosSecOpsIntel:
		return siChatSparkles
	case cosSecLlmGateway:
		return bpIKeyRound
	case cosSecMembers:
		return siTeamUserRoundCheck
	case cosSecMy2FA:
		return piMonitorSmartphone
	// ---- 补齐剩余 15 个此前落默认盾牌的分区（C-04）----
	case cosSecReconcile:
		return cosIconReceiptText
	case cosSecVehicles:
		return cosIconTruck
	case cosSecPlan:
		return cosIconMap
	case cosSecBilling:
		return cosIconCalculator
	case cosSecVehicleOps:
		return cosIconRoute
	case cosSecWorkLedger:
		return cosIconBookOpenTxt
	case cosSecKanban:
		return luFolderKanban
	case cosSecPlatformAdmin:
		return cosIShield
	case cosSecInbox:
		return cosIRuntimeInbox
	case cosSecTodo:
		return cosIconListTodo
	case cosSecApprovals:
		return cosIconClipboardList
	case cosSecOrderMonitor:
		return cosIconChartColumn
	case cosSecLearning:
		return sbIBookOpen
	case cosSecLedger:
		return cosWBIconFinance
	case cosSecProprietary:
		return cosIconGem
	case cosSecChatImport:
		return cosIconChatImport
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
//	alma://cos            → workbench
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
	case "assistant", "assistants":
		sec = cosSecAI
	case "followup", "followups":
		sec = cosSecFollow
	}
	switch sec {
	case cosSecWork, cosSecFollow, cosSecAI, cosSecWorkbench, cosSecBrief, cosSecAlerts, cosSecOrders, cosSecKPI,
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

// ---- 旧 COS web 链接 → 客户端分区 ----

// cosWebURLTarget 识别旧 web 控制台/手机页链接（127.0.0.1:8010 / localhost:8010 /
// cos.ccme.cc / agent.ccme.cc），把 hash 映射到客户端分区；带 ?tenant= 一并返回。
// 支持：#tasks #inbox #approval #alerts #orders #kpi #board #todo #brief #mentions #learning #ledger；
// 带 tenant 参数的根路径链接默认落工作台；其它 URL 不接管。
func cosWebURLTarget(raw string) (section, tenant string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	allowed := ((host == "127.0.0.1" || host == "localhost") && port == "8010") ||
		host == "cos.ccme.cc" || host == "agent.ccme.cc"
	if !allowed {
		return "", "", false
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path != "" && path != "/console" && !strings.HasPrefix(path, "/console/") && path != "/m" {
		return "", "", false
	}
	h := strings.ToLower(strings.Trim(u.Fragment, "/"))
	if i := strings.IndexAny(h, "=/"); i > 0 {
		h = h[:i]
	}
	switch h {
	case "work", "mywork", "todaywork":
		section = cosSecWork
	case "follow", "followup", "followups":
		section = cosSecFollow
	case "ai", "assistant", "assistants":
		section = cosSecAI
	case "tasks", "task", "vehicles", "brief", "today":
		section = cosSecBrief
	case "inbox", "home", "workbench":
		section = cosSecWorkbench
	case "approval", "approvals":
		section = cosSecApprovals
	case "todo":
		section = cosSecTodo
	case "alerts", "alert", "alarm", "alarms":
		section = cosSecAlerts
	case "orders", "order":
		section = cosSecOrders
	case "kpi":
		section = cosSecKPI
	case "board", "workflows", "flow", "flows":
		section = cosSecBoard
	case "mentions":
		section = cosSecMentions
	case "learning":
		section = cosSecLearning
	case "ledger":
		section = cosSecLedger
	}
	tenant = strings.TrimSpace(u.Query().Get("tenant"))
	if section == "" {
		if tenant == "" {
			return "", "", false
		}
		section = cosSecWorkbench
	}
	return section, tenant, true
}

// cosHandleLinkClick 聊天/文档里的链接点击统一入口（app.go 装到 a.md.OnLinkClick）：
// 1) 旧 COS web 链接 → 应用内承诺 OS 对应分区（必要时切租户）；
// 2) alma://cos/... 或 cos://... → 同上；
// 3) 应用内路径 /... → a.navigate；4) 其它 http(s)/mailto 照旧系统浏览器打开；
// 5) #锚点返回 false 让 markdown 自己滚动。
func (a *App) cosHandleLinkClick(dest string) bool {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return true
	}
	if sec, tenant, ok := cosWebURLTarget(dest); ok {
		a.cosOpenWebTarget(sec, tenant)
		return true
	}
	if sec, ok := cosDeepLinkSection(dest); ok {
		a.cosOpenWebTarget(sec, "")
		return true
	}
	if strings.HasPrefix(dest, "#") {
		return false
	}
	if strings.HasPrefix(dest, "/") {
		a.update(func() {
			a.updRestoreMarkExplicit()
			a.navigate(dest)
		})
		return true
	}
	go openExternal(dest)
	return true
}

// cosOpenWebTarget 在客户端打开 COS 分区；tenant 非空且与当前租户不同时尝试切租户
// （只切当前账号可访问列表里的租户；找不到就留在当前租户并提示）。
func (a *App) cosOpenWebTarget(section, tenant string) {
	a.update(func() {
		a.updRestoreMarkExplicit()
		s := a.cosMainEnsure()
		if tenant != "" {
			if cur, _ := s.client.tenantInfo(); cur != tenant {
				found := false
				for _, t := range s.tenants {
					if t.ID == tenant {
						a.cosSetTenant(s, t)
						found = true
						break
					}
				}
				if !found {
					a.cosMutateState(s, func() {
						s.note = "目标租户不在当前账号可访问列表里，已留在原租户"
					})
				}
			}
		}
		a.navigate(cosRoute)
		a.cosEnterSection(s, section)
	})
}

// ---- 规则 ↔ Alma Skill（SOP 可见化）----

type cosAlmaSkill struct {
	ID   string // ~/.config/alma/skills/<id>/SKILL.md
	Name string
}

var cosAlmaRuleSkills = map[string]cosAlmaSkill{
	"R4":  {"sop-r4-overdue-sign", "超期未签收催办"},
	"R5":  {"sop-r5-missing-customer", "缺客户名补名"},
	"R7":  {"sop-r7-reschedule", "工厂直配改期"},
	"R9":  {"sop-r9-picking-diff", "拣货差异处置"},
	"R10": {"sop-r10-partial-ship", "部分发货跟进"},
	"R11": {"sop-r11-sign-exception", "签收异常处置"},
}

func cosAlmaSkillForRule(rule string) (cosAlmaSkill, bool) {
	sk, ok := cosAlmaRuleSkills[strings.TrimSpace(rule)]
	return sk, ok
}
