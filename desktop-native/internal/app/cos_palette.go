package app

// COS 内 ⌘K 命令面板（大厂取经 P1·Linear）：跳分区 / 刷新 / 换租户 / 逐条处理 /
// 深挖今天 / 收起对话 —— 全是 COS 内本地动作，不依赖后端；不抢 Alma 的 ⌘F 面板。
// mygo：TextInput 有状态 → Key 构造前 Context.Key 设；overlay 照 g2Dialog 的写法。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosPalState struct {
	open     bool
	query    string
	sel      int
	selQuery string
	// 本机会话搜索：打开面板时读一次快照（当前租户+当前账号），输入时只在内存过滤，不每帧读盘。
	sessTenant string
	sessUser   string
	sessions   []cosWBThreadSearchHit
}

var cosPalSt *cosPalState

func cosPalGet() *cosPalState {
	if cosPalSt == nil {
		cosPalSt = &cosPalState{}
	}
	return cosPalSt
}

// cosPaletteOpen 打开搜索/命令面板并清空上次查询：顶栏「搜索」按钮与 ⌘K 共用同一入口。
// 同时读取当前租户+当前账号的本机会话快照（只此一次；无会话/读失败不影响命令搜索）。
func (a *App) cosPaletteOpen(s *cosPanel) {
	st := cosPalGet()
	st.open = true
	st.query, st.sel, st.selQuery = "", 0, ""
	st.sessTenant, st.sessUser, st.sessions = "", "", nil
	if s == nil || s.client == nil {
		return
	}
	tenant, _ := s.client.tenantInfo()
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return
	}
	uid, email, _, _, _ := s.client.myIdentity()
	user := cosWBThreadsAccount(uid, email)
	st.sessTenant, st.sessUser = tenant, user
	st.sessions = cosWBThreadsSearchSnapshot(tenant, user)
}

type cosPalItem struct {
	key, label string
	run        func()
}

// cosPalSel 把选中项夹到合法范围；输入变了就回到第一项。
func cosPalSel(st *cosPalState, n int) int {
	if st.selQuery != st.query {
		st.selQuery, st.sel = st.query, 0
	}
	if st.sel >= n {
		st.sel = n - 1
	}
	if st.sel < 0 {
		st.sel = 0
	}
	return st.sel
}

// cosPalSectionByKey ⌘K 里「跳分区」条目 → 目标 section（岗位过滤用；刷新/深挖/退出等本地动作不在表里）。
var cosPalSectionByKey = map[string]string{
	"wb":              cosSecWorkbench,
	"mywork":          cosSecWork,
	"follow":          cosSecFollow,
	"ai":              cosSecAI,
	"brief":           cosSecBrief,
	"alerts":          cosSecAlerts,
	"rules":           cosSecRules,
	"approval-center": cosSecApprovalCenter,
	"connectors":      cosSecConnectors,
	"capabilities":    cosSecCapabilities,
	"plugin-tools":    cosSecPluginTools,
	"work-ledger":     cosSecWorkLedger,
	"automations":     cosSecAutomations,
	"workflows":       cosSecWorkflows,
	"apps":            cosSecApps,
	"notices":         cosSecNotices,
	"workspace-files": cosSecWorkspaceFiles,
	"proprietary":     cosSecProprietary,
	"onboarding":      cosSecOnboarding,
	"order-monitor":   cosSecOrderMonitor,
	"config-center":   cosSecConfigCenter,
	"system-security": cosSecSystem,
	"system-extra":    cosSecSysExtra,
	"sso-groups":      cosSecSsoGroups,
	"ops-intel":       cosSecOpsIntel,
	"settings":        cosSecSettings,
	"my-2fa":          cosSecMy2FA,
	"vehicle-ops":     cosSecVehicleOps,
	"vehicles":        cosSecVehicles,
	"reconcile":       cosSecReconcile,
	"plan":            cosSecPlan,
	"patrol":          cosSecPatrol,
	"billing":         cosSecBilling,
	"sources":         cosSecSources,
	"members":         cosSecMembers,
	"orders":          cosSecOrders,
	"all-tasks":       cosSecBoard,
	"kpi":             cosSecKPI,
	"learning":        cosSecLearning,
	"ledger":          cosSecLedger,
	"approvals":       cosSecApprovals,
	"todo":            cosSecTodo,
	"mentions":        cosSecMentions,
	"analysis":        cosSecAnalysis,
	"work-inbox":      cosSecInbox,
	"uvd-alerts":      cosSecOpsAlerts,
	"notifications":   cosSecNotify,
	"platform-admin":  cosSecPlatformAdmin,
}

// cosPalRestrictedLocalKeys 受限岗位（非 owner/platform 且非无人车租户）⌘K 里允许保留的
// 本地动作（不在 cosPalSectionByKey 里的条目）。集成审阅：alma/ask-alma/duty/board/digest/legion
// 等会绕过岗位导航的 Alma/协作入口不再给受限岗位；wb/ask/refresh/focus/logout 保留。
var cosPalRestrictedLocalKeys = map[string]bool{
	"ask": true, "refresh": true, "focus": true, "logout": true,
}

// cosPalSectionAllowedForUVD 无人车 ⌘K 允许的「跳分区」目标：真实功能（与 cosUVDNavItems 一致）+
// 跨租户共享设置/管理类。盛包专属业务分区（订单/客户/库存/分析/全部任务/流程看板/规则/异常/跟单/
// 订单监控/学习/决策账/专有智能账/岗位收件箱/待办/审批双栏/今日工作）一律不显示。
func cosPalSectionAllowedForUVD(sec string) bool {
	for _, it := range cosUVDNavItems {
		if it.sec == sec {
			return true
		}
	}
	switch sec {
	case cosSecSettings, cosSecMembers, cosSecSources, cosSecConnectors, cosSecCapabilities,
		cosSecPluginTools, cosSecAutomations, cosSecWorkflows, cosSecApps, cosSecNotices,
		cosSecOnboarding, cosSecConfigCenter, cosSecSystem, cosSecSysExtra, cosSecSsoGroups,
		cosSecOpsIntel, cosSecMy2FA, cosSecApprovalCenter, cosSecMentions, cosSecAI:
		return true
	}
	return false
}

// cosPalUVDForbiddenLocalKeys 无人车 ⌘K 里需要隐藏的本地动作（不在 cosPalSectionByKey 里）。
// focus（逐条处理）是盛包岗位收件箱的一次一张，无人车没有 work-inbox，不显示。
var cosPalUVDForbiddenLocalKeys = map[string]bool{"focus": true}

// cosConsolePaletteItems 控制台专用 ⌘K 命令集：只列系统管理页签 + 租户级只读页 + 控制台动作
// （不列租户业务页：订单/跟单/今日工作等；避免从控制台误入无租户上下文的业务页面）。
func (a *App) cosConsolePaletteItems(s *cosPanel) []cosPalItem {
	items := make([]cosPalItem, 0, 24)
	for _, t := range cosPlatformTabs() {
		id, label := t.id, t.label
		items = append(items, cosPalItem{key: "console-tab-" + id, label: "系统管理 · " + label, run: func() {
			st := cosPlatformAdminGetState()
			st.tab = id
			st.confirm, st.actErr, st.note = "", "", ""
			a.cosEnterSection(s, cosSecPlatformAdmin)
		}})
	}
	for _, e := range cosConsoleNav() {
		if e.Sec == cosSecPlatformAdmin {
			continue
		}
		sec := e.Sec
		items = append(items, cosPalItem{key: "console-sec-" + e.Key, label: e.Label, run: func() {
			a.cosEnterSection(s, sec)
		}})
	}
	items = append(items,
		cosPalItem{key: "console-new-tenant", label: "新建租户", run: func() {
			st := cosPlatformAdminGetState()
			st.tab = "tenants"
			st.confirm, st.actErr, st.note = "", "", ""
			a.cosEnterSection(s, cosSecPlatformAdmin)
		}},
		cosPalItem{key: "console-new-user", label: "新建账号（账号与角色）", run: func() {
			st := cosPlatformAdminGetState()
			st.tab = "users"
			st.confirm, st.actErr, st.note = "", "", ""
			a.cosEnterSection(s, cosSecPlatformAdmin)
		}},
	)
	st := cosPlatformAdminGetState()
	for _, t := range st.tenants {
		t := t
		items = append(items, cosPalItem{key: "console-tenant-" + t.ID, label: "切换目标租户 · " + cosConsoleDrillTenantLabel(t.ID, t.Name), run: func() {
			cosConsoleDrillSelect(t)
			if st.tab == "governance" && s.section == cosSecPlatformAdmin {
				st.govTenant = t.ID
				st.confirm, st.actErr, st.note = "", "", ""
				a.cosPlatformAdminLoadGov(s, t.ID)
			}
		}})
	}
	items = append(items,
		cosPalItem{key: "console-refresh", label: "刷新系统管理数据", run: func() { a.cosPlatformAdminRefresh(s) }},
		cosPalItem{key: "console-logout", label: "退出登录", run: func() { a.cosLogout(s) }},
	)
	return items
}

// cosPaletteItems 命令集（本地动作；搜索词大小写不敏感子串）。
func (a *App) cosPaletteItems(s *cosPanel) []cosPalItem {
	if cosConsoleMode(s) {
		return a.cosConsolePaletteItems(s)
	}
	profile := cosRoleProfileOf(s)
	wbLabel := cosNavWorkbenchLabel(s)
	items := []cosPalItem{
		{"wb", wbLabel, func() { a.cosEnterSection(s, cosSecWorkbench) }},
		{"mywork", "今日工作（角色进展/明日计划/重点订单）", func() { a.cosEnterSection(s, cosSecWork) }},
		{"follow", "跟单工作台（跟单记录/客户聚合）", func() { a.cosEnterSection(s, cosSecFollow) }},
		{"ai", "AI 助手（业务助手目录与只读对话）", func() { a.cosEnterSection(s, cosSecAI) }},
		{"brief", "总览（今日运营 / 订单监控 / 今日工作）", func() { a.cosEnterSection(s, cosSecBrief) }},
		{"alerts", "全部任务 · 按规则（异常 / 报警通知）", func() { a.cosEnterSection(s, cosSecAlerts) }},
		{"rules", "业务规则（只读清单/详情）", func() { a.cosEnterRules(s, "") }},
		{"approval-center", "审批分工与动作规则（只读）", func() { a.cosEnterSection(s, cosSecApprovalCenter) }},
		{"connectors", "连接器与渠道（状态/配置/测试）", func() { a.cosEnterSection(s, cosSecConnectors) }},
		{"capabilities", "能力版本（验收/推进/回滚）", func() { a.cosEnterSection(s, cosSecCapabilities) }},
		{"plugin-tools", "插件工具（字段发现/预览对齐/Skill 文档）", func() { a.cosEnterSection(s, cosSecPluginTools) }},
		{"work-ledger", "工作账本（列表/汇总/详情/写操作）", func() { a.cosEnterSection(s, cosSecWorkLedger) }},
		{"automations", "自动化规则（频道/应用触发 CRUD）", func() { a.cosEnterSection(s, cosSecAutomations) }},
		{"workflows", "工作流程（列表/高级编辑 JSON/变更审批）", func() { a.cosEnterSection(s, cosSecWorkflows) }},
		{"apps", "应用市场（自定义应用/安装/治理申请）", func() { a.cosEnterSection(s, cosSecApps) }},
		{"notices", "自定义通知（插件 notices CRUD）", func() { a.cosEnterSection(s, cosSecNotices) }},
		{"workspace-files", "资料与规则（工作区文件 / 规则口径）", func() { a.cosEnterSection(s, cosSecWorkspaceFiles) }},
		{"proprietary", "专有智能账（决策/对象字典/结果回写）", func() { a.cosEnterSection(s, cosSecProprietary) }},
		{"onboarding", "开通向导（四件套/Agent 岗位配置/阶段推进）", func() { a.cosEnterSection(s, cosSecOnboarding) }},
		{"order-monitor", "订单监控（今日/存量/任务/动态组合只读）", func() { a.cosEnterSection(s, cosSecOrderMonitor) }},
		{"config-center", "映射与权限（字段映射/权限约束 config_patch）", func() { a.cosEnterSection(s, cosSecConfigCenter) }},
		{"system-security", "系统与安全（安全策略/审计/设备/留存导出/DLP）", func() { a.cosEnterSection(s, cosSecSystem) }},
		{"system-extra", "系统扩展（每日应收定时/AI 模型/数据驻留/SCIM）", func() { a.cosEnterSection(s, cosSecSysExtra) }},
		{"sso-groups", "SSO 与用户组（用户组/OIDC/SAML）", func() { a.cosEnterSection(s, cosSecSsoGroups) }},
		{"ops-intel", "运维与智能（可观测案例/主动智能体/健康度/用量）", func() { a.cosEnterSection(s, cosSecOpsIntel) }},
		{"settings", "设置（规则/数据源/系统/团队）", func() { a.cosEnterSection(s, cosSecSettings) }},
		{"my-2fa", "我的 2FA（TOTP 设置/恢复码）", func() { a.cosEnterSection(s, cosSecMy2FA) }},
		{"vehicle-ops", "线路车效（平台 30 天报告，只读）", func() { a.cosEnterSection(s, cosSecVehicleOps) }},
		{"vehicles", "车辆管理（只读）", func() { a.cosEnterSection(s, cosSecVehicles) }},
		{"reconcile", "对账（平台账/运营对账·只读）", func() { a.cosEnterSection(s, cosSecReconcile) }},
		{"plan", "排布表（无人车·只读）", func() { a.cosEnterSection(s, cosSecPlan) }},
		{"billing", "计费（无价责任/规则源·只读）", func() { a.cosEnterSection(s, cosSecBilling) }},
		{"sources", "数据源与同步（状态/探测/同步/配置）", func() { a.cosEnterSection(s, cosSecSources) }},
		{"members", "成员与角色（只读）", func() { a.cosEnterSection(s, cosSecMembers) }},
		{"orders", "订单（订单中心）", func() { a.cosEnterSection(s, cosSecOrders) }},
		{"all-tasks", "全部任务（流程看板 / 按规则 / 跟单）", func() { a.cosEnterSection(s, cosSecBoard) }},
		{"analysis", "分析（运营 KPI / 延迟归因 / 工作账本 / 学习闭环 / 决策账 / 专有智能账）", func() { a.cosEnterSection(s, cosSecAnalysis) }},
		{"work-inbox", "工作台（岗位 Agent 会话 + 待办）", func() { a.cosEnterSection(s, cosSecInbox) }},
		{"kpi", "分析 · 运营 KPI", func() { a.cosEnterSection(s, cosSecKPI) }},
		{"learning", "分析 · 学习闭环", func() { a.cosEnterSection(s, cosSecLearning) }},
		{"ledger", "分析 · 决策账", func() { a.cosEnterSection(s, cosSecLedger) }},
		{"approvals", "审批双栏", func() { a.cosEnterSection(s, cosSecApprovals) }},
		{"todo", "待办分区", func() { a.cosEnterSection(s, cosSecTodo) }},
		{"mentions", "通知归档（@ 你的消息）", func() { a.cosEnterSection(s, cosSecMentions) }},
		{"refresh", "刷新当前数据", func() { a.cosRefreshMain(s) }},
		{"focus", "逐条处理（" + wbLabel + "一次一张）", func() {
			st := cosapprUI()
			st.wbFocus, st.wbFocusKey = true, ""
			a.cosEnterSection(s, cosSecWorkbench)
		}},
		{"digest", "深挖今天（开协作房间）", func() { a.cosDigestStart(s) }},
		{"ask-alma", "COS 助手（查 COS 台账）", func() { a.cosOpenCurrentAskInAlma(s) }},
		{"duty", "COS 值班（在小诺打开）", func() { a.cosOpenDutyInAlma(s) }},
		{"alma", "返回小诺对话", func() { a.navigate("") }},
		{"board", "看板（跟进已交事项）", func() { a.cosOpenBoardPage() }},
		{"legion", "军团（项目多 Agent 并行）", func() { a.cosOpenLegionPage() }},
		{"ask", "展开/收起对话抽屉", func() {
			ask := cosAskGet()
			if ask.open {
				a.cosAskClose()
			} else {
				a.cosAskOpenData(s, s.section, "")
			}
		}},
		{"logout", "退出登录", func() { a.cosLogout(s) }},
	}
	// 无人车旧控制台的两个独立入口（2026-12-29 用户反馈恢复）：报警、通知。
	if cosTenantIsUnmanned(s) {
		items = append(items,
			cosPalItem{"patrol", "巡检（今日巡检/待确认草稿/AI 摘要）", func() { a.cosEnterSection(s, cosSecPatrol) }},
			cosPalItem{"uvd-alerts", "报警（无人车低电量与任务延误）", func() { a.cosEnterSection(s, cosSecOpsAlerts) }},
			cosPalItem{"notifications", "通知（待回复 / 接力闸 / 待复核）", func() { a.cosEnterSection(s, cosSecNotify) }},
		)
		// 无人车 ⌘K 按租户裁剪：只留真实功能 + 共享设置/管理类，盛包专属分区不显示；
		// 只影响 ⌘K 可见性，不拦截 cosEnterSection 的详情/去处理跳转。
		filtered := make([]cosPalItem, 0, len(items))
		for _, it := range items {
			if sec, ok := cosPalSectionByKey[it.key]; ok {
				// 旧静态 UVD 白名单 + 能力注册表（只裁 UVD 会话可见入口）：
				// 非 UVD 租户的 owner ⌘K 旧口径本来就不裁车辆/对账等 UVD 分区，
				// 这里不额外隐藏，开/关能力门控前后外观与现网一致。
				if !cosPalSectionAllowedForUVD(sec) || !cosTenantCapSectionAllowed(s, sec) {
					continue
				}
			} else if cosPalUVDForbiddenLocalKeys[it.key] {
				continue
			}
			filtered = append(filtered, it)
		}
		items = filtered
	}
	// 平台管理入口仅平台管理员可见（条件追加，不改变既有键/顺序）。
	if s != nil && s.client != nil && s.client.platform {
		items = append(items, cosPalItem{"platform-admin", "系统管理（租户列表 / 新建租户 / 平台治理）", func() { a.cosEnterSection(s, cosSecPlatformAdmin) }})
	}
	// 岗位命令面板收口：非 owner/platform 且非无人车租户（无人车导航/入口保持原样）按
	// ProfileAllows 过滤「跳分区」条目；本地动作只保留白名单（wb/ask/refresh/focus/logout
	// 与设置等 allowed 分区），去掉 alma/ask-alma/duty/board/digest/legion 这类会绕过岗位
	// 导航的 Alma/协作入口。只影响 ⌘K 可见性，不拦截 cosEnterSection 的详情/去处理跳转。
	if ProfileNav(profile) != nil && !cosTenantIsUnmanned(s) {
		filtered := make([]cosPalItem, 0, len(items))
		for _, it := range items {
			if sec, ok := cosPalSectionByKey[it.key]; ok {
				if !ProfileAllows(profile, sec) {
					continue
				}
			} else if !cosPalRestrictedLocalKeys[it.key] {
				continue
			}
			filtered = append(filtered, it)
		}
		items = filtered
	}
	return items
}

// cosPalFilter 过滤（纯函数，测试靶）。
func cosPalFilter(items []cosPalItem, query string) []cosPalItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return items
	}
	var out []cosPalItem
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.label), q) || strings.Contains(strings.ToLower(it.key), q) {
			out = append(out, it)
		}
	}
	return out
}

// cosPaletteKey 在 cosMainShell 里每帧调：⌘K 开合搜索/命令面板。
func (a *App) cosPaletteKey(c *ui.Context, s *cosPanel) {
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		st := cosPalGet()
		if st.open {
			st.open = false
		} else {
			a.cosPaletteOpen(s)
		}
	}
}

// cosPaletteSessionItems 本机会话结果（追加在命令结果之后）：仅当前租户+当前账号；
// 空查询给最近 3 条，有查询时最多 8 条（匹配标题与消息正文，多词 AND）。
// 会话范围说明在面板底部展示；不跨租户/账号/设备，不访问服务端。
func (a *App) cosPaletteSessionItems(s *cosPanel, st *cosPalState) []cosPalItem {
	if s == nil || s.client == nil || st == nil {
		return nil
	}
	curT, _ := s.client.tenantInfo()
	uid, email, _, _, _ := s.client.myIdentity()
	if strings.TrimSpace(st.sessTenant) == "" || st.sessTenant != strings.TrimSpace(curT) ||
		st.sessUser != cosWBThreadsAccount(uid, email) {
		return nil
	}
	q := strings.TrimSpace(st.query)
	limit := 8
	if q == "" {
		limit = 3
	}
	hits := cosWBThreadSearchHits(st.sessions, q, limit)
	out := make([]cosPalItem, 0, len(hits))
	for _, h := range hits {
		role, sid := h.Role, h.SessionID
		label := "会话 · " + role + " · " + h.Title
		if h.Snippet != "" {
			label += " — " + h.Snippet
		}
		out = append(out, cosPalItem{
			key:   "session:" + role + ":" + sid,
			label: label,
			run:   func() { a.cosPaletteOpenSession(s, role, sid) },
		})
	}
	return out
}

// cosPaletteAllResults 命令/动作结果（保持旧顺序与旧键）+ 本机会话结果（追加在后）。
func (a *App) cosPaletteAllResults(s *cosPanel, st *cosPalState) []cosPalItem {
	items := cosPalFilter(a.cosPaletteItems(s), st.query)
	if !cosConsoleMode(s) {
		items = append(items, a.cosPaletteSessionItems(s, st)...)
	}
	return items
}

// cosPaletteOpenSession 从 ⌘K 会话结果打开本机会话：切到对应岗位（盛包）与线程，并进入工作台。
// 正在回答时拒绝切换（避免流式回答丢失/串写）并提示；只读打开，线程按需从本机存储加载，不发写请求。
func (a *App) cosPaletteOpenSession(s *cosPanel, role, sessionID string) {
	if s == nil || s.client == nil {
		return
	}
	wb := cosWBGet()
	if wb.busy {
		s.note = "正在回答中，等本轮结束再切换会话"
		return
	}
	wi := cosWIGet()
	isUVD := cosTenantIsUnmanned(s)
	// 第 1 批合入：⌘K 打开会话同样按「岗位 + 会话」存旧草稿、载入目标草稿，避免草稿串到别的会话。
	oldRoleKey := cosWBChatRoleKey(s)
	oldSession := strings.TrimSpace(wb.sessionID)
	a.cosWBDraftStorePersist(s, wb, oldRoleKey, oldSession)
	wb.rolePinned = true
	wb.sessionID, wb.sessionTitle = sessionID, ""
	wb.chatErr = ""
	wb.findJumpKey = ""
	wb.scrollToEnd = true
	wb.selectedID = ""
	wb.queue = map[string][]string{}
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
	wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	target := cosSecInbox
	if isUVD {
		target = cosSecWorkbench
	}
	a.cosEnterSection(s, target)
	// 进入工作台分区可能会因租户首次加载调用 cosWIFetch（内部重置岗位），所以岗位在进入分区之后再设置。
	// 线程 key 里空岗位记为「全部」；恢复时映射回空岗位，保持与岗位过滤同一口径。
	if !isUVD {
		if role == "全部" {
			wi.role = ""
		} else {
			wi.role = role
		}
	}
	cosWBDraftRestore(wb, cosWBChatRoleKey(s), strings.TrimSpace(wb.sessionID))
}

// cosPaletteOverlay 命令面板浮层（open 时才画）。
func (a *App) cosPaletteOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosPalGet()
	if !st.open {
		return
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key("cos-pal-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Label("Close").Modal()
		back.Center()
		if back.Clicked() || back.OverlayShortcut(0, ui.KeyEscape) || back.OverlayShortcut(ui.Cmd, ui.KeyK) {
			st.open = false
		}
		back.Children(func() {
			panel := mgMaterialPanel(ui.Column(c.Key("cos-pal")).Width(440).Padding(10), p, mgMatModal)
			panel.Children(func() {
				q := ui.TextInput(c.Key("cos-pal-q"), &st.query).FillWidth().AutoFocus().
					Placeholder("搜索功能、设置、动作、本机会话…（↑↓ 选择 · Enter 执行 · Esc 关闭）")
				// 输入框聚焦时方向键/Enter 会先被它拿到；这里显式接住，否则键盘选择只在失焦时生效。
				q.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods != 0 || k.Composing() || k.Key == ui.KeyEscape {
						return false
					}
					items := a.cosPaletteAllResults(s, st)
					if len(items) == 0 {
						return false
					}
					switch k.Key {
					case ui.KeyDown:
						st.sel = (cosPalSel(st, len(items)) + 1) % len(items)
						return true
					case ui.KeyUp:
						st.sel = (cosPalSel(st, len(items)) - 1 + len(items)) % len(items)
						return true
					case ui.KeyEnter:
						it := items[cosPalSel(st, len(items))]
						st.open, st.sel = false, 0
						it.run()
						return true
					}
					return false
				})
				items := cosPalFilter(a.cosPaletteItems(s), st.query)
				sessItems := a.cosPaletteSessionItems(s, st)
				items = append(items, sessItems...)
				if len(items) == 0 {
					ui.Text(c, "没有匹配的功能、动作或本机会话").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 2, 0, 0)
					return
				}
				st.sel = cosPalSel(st, len(items))
				if back.OverlayShortcut(0, ui.KeyDown) {
					st.sel = (st.sel + 1) % len(items)
				}
				if back.OverlayShortcut(0, ui.KeyUp) {
					st.sel = (st.sel - 1 + len(items)) % len(items)
				}
				if back.OverlayShortcut(0, ui.KeyEnter) {
					it := items[st.sel]
					st.open, st.sel = false, 0
					it.run()
				}
				// 列表限高可滚动：命令很多时带后续的「本机会话」/设置入口也能滚到，不会溢出窗口。
				ui.Scroll(c).MaxHeight(360).Shrink(0).FillWidth().Children(func() {
					for i, it := range items {
						it := it
						// 文本命令行走 mgBtn（统一字号/颜色/hover），宽度与高度按弹层行拉满。
						b := mgBtn(c.Key("cos-pal-"+it.key), p, btnOpt{V: btnGhost, Label: it.label}).
							FillWidth().Shrink(0).Height(30).Radius(radiusXs).
							Padding(5, 8).Justify(ui.Start).AlignItems(ui.Center).Margin(2, 0, 0, 0)
						if i == st.sel || b.Hovered() {
							b.Background(p.Muted)
						}
						if b.Clicked() {
							st.open = false
							it.run()
						}
					}
				})
				if len(sessItems) > 0 {
					ui.Text(c, "会话结果仅来自当前账号本机已保存的会话（最多 50 个 / 每个最近 100 条消息）；不搜服务端或其他设备。").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 2, 0, 0).Wrap()
				}
				ui.Row(c).FillWidth().Margin(8, 2, 0, 0).Gap(10).AlignItems(ui.Center).Children(func() {
					cosKeycapHint(c, p, "↑↓", "选择")
					cosKeycapHint(c, p, "↵", "执行")
					cosKeycapHint(c, p, "esc", "关闭")
				})
			})
		})
	})
}
