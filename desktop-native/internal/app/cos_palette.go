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
}

var cosPalSt *cosPalState

func cosPalGet() *cosPalState {
	if cosPalSt == nil {
		cosPalSt = &cosPalState{}
	}
	return cosPalSt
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

// cosPaletteItems 命令集（本地动作；搜索词大小写不敏感子串）。
func (a *App) cosPaletteItems(s *cosPanel) []cosPalItem {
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
		{"sources", "数据源与同步状态（只读）", func() { a.cosEnterSection(s, cosSecSources) }},
		{"members", "成员与角色（只读）", func() { a.cosEnterSection(s, cosSecMembers) }},
		{"orders", "订单（订单中心）", func() { a.cosEnterSection(s, cosSecOrders) }},
		{"all-tasks", "全部任务（流程看板 / 按规则 / 跟单）", func() { a.cosEnterSection(s, cosSecBoard) }},
		{"analysis", "分析（运营 KPI / 工作账本 / 学习闭环 / 决策账 / 专有智能账）", func() { a.cosEnterSection(s, cosSecAnalysis) }},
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
		{"board", "看板（交给 Agent 长期跟踪）", func() { a.cosOpenBoardPage() }},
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
				if !cosPalSectionAllowedForUVD(sec) {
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

// cosPaletteKey 在 cosMainShell 里每帧调：⌘K 开合约命令面板。
func (a *App) cosPaletteKey(c *ui.Context) {
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		st := cosPalGet()
		st.open = !st.open
		if st.open {
			st.query, st.sel, st.selQuery = "", 0, ""
		}
	}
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
			panel := ui.Column(c.Key("cos-pal")).Width(440).Padding(10).Radius(radiusMd).
				Border(1, p.Border).Background(p.Popover)
			panel.Children(func() {
				q := ui.TextInput(c.Key("cos-pal-q"), &st.query).FillWidth().AutoFocus().
					Placeholder("跳到分区 / 动作…（↑↓ 选择 · Enter 执行 · Esc 关）")
				// 输入框聚焦时方向键/Enter 会先被它拿到；这里显式接住，否则键盘选择只在失焦时生效。
				q.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods != 0 || k.Composing() || k.Key == ui.KeyEscape {
						return false
					}
					items := cosPalFilter(a.cosPaletteItems(s), st.query)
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
				if len(items) == 0 {
					ui.Text(c, "没有匹配的命令").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 2, 0, 0)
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
				ui.Row(c).FillWidth().Margin(8, 2, 0, 0).Gap(10).Children(func() {
					ui.Text(c, "↑↓ 选择").FontSize(textXs).TextColor(p.MutedForeground)
					ui.Text(c, "Enter 执行").FontSize(textXs).TextColor(p.MutedForeground)
					ui.Text(c, "Esc 关闭").FontSize(textXs).TextColor(p.MutedForeground)
				})
			})
		})
	})
}
