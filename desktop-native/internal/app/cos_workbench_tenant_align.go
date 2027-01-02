package app

// 统一工作台 · 租户功能对齐（2026-12-30）
//
// 统一的是「前壳」，不是把盛包的业务硬套给每个租户：
//   - 盛包（非无人车）：保留 岗位 Agent（运营/供应/财务/销售/数据运维/所有者/自动调度）+ 真实 work-inbox 计数；
//   - 无人车：没有盛包的 6 岗位/流程看板，不显示会全是 0 的岗位 Agent 角标；改为真实可用的业务功能
//     （今日运营·任务与车辆、报警/待卸确认、订单/任务、财务对账、车辆/排布/计费/线路车效、工作账本…）。
// 可用性沿用既有 cosNavEntryHidden（探针 404/403 的不显示）；不新增假入口，不硬编造计数。

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosUVDNavItem struct {
	sec   string
	label string
	desc  string // 盛包模板同款双行条目副文案：说明这一项能做什么，不放计数/假数据。
}

// 无人车真实功能（顺序=界面顺序）；只列统一壳内应保留的，不含盛包的流程看板/客户/库存/分析/订单中心等。
// 注意：cosSecOrders（订单中心）是盛包 shengbao-waylink 数据源，无人车 404，不列——
// 无人车的「任务跟踪」就在「今日运营 · 任务与车辆」里（platform/tasks）。
var cosUVDNavItems = []cosUVDNavItem{
	{cosSecWorkbench, "工作台", "与运营 Agent 对话"},
	{cosSecPatrol, "巡检", "今日巡检、待确认草稿与 AI 摘要"},
	{cosSecBrief, "今日运营 · 任务与车辆", "任务、车辆与今日运营看板"},
	{cosSecOpsAlerts, "报警 / 待卸确认", "低电、任务延误、待卸确认"},
	{cosSecNotify, "通知", "站内通知与待处理提醒"},
	{cosSecReconcile, "财务对账", "财务对账与差异"},
	{cosSecVehicles, "车辆", "车辆状态与档案"},
	{cosSecPlan, "排布", "排布计划"},
	{cosSecBilling, "计费", "计费"},
	{cosSecVehicleOps, "线路车效", "线路车效"},
	{cosSecWorkLedger, "工作账本", "工作项与催办记录"},
	{cosSecWorkspaceFiles, "工作区文件", "工作区文件"},
}

func cosUVDWorkbenchSidebarActive(sec string) bool {
	for _, it := range cosUVDNavItems {
		if it.sec == sec {
			return true
		}
	}
	return false
}

// cosWorkbenchHomeContent 「工作台」(cosSecWorkbench) 分区内容分发（cosMainShell 调用）：
// 无人车 → 无人车运营 Agent 会话（主区 AI 对话，复用 cosUVDChatWorkbench；今日运营等真实功能在右栏）；
// 盛包 → 岗位首页 cosRoleHomeContent（原样不动）。单独成函数便于守卫测试与 cosMainShell 共用同一分发口径。
func (a *App) cosWorkbenchHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if cosTenantIsUnmanned(s) {
		a.cosUVDChatWorkbench(c, s, p)
		return
	}
	a.cosRoleHomeContent(c, s, p)
}

// cosUVDWorkbenchSidebarNav 无人车租户的统一侧栏：按盛包模板的单标题 + 分组计数 +
// 左对齐双行图标条目（32px 图标块、标题/说明两行、选中态、有真实角标才画数字）。
// 只列真实功能；不渲染盛包岗位 Agent 的 0/0。
func (a *App) cosUVDWorkbenchSidebarNav(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	curT, _ := s.client.tenantInfo()
	items := make([]cosUVDNavItem, 0, len(cosUVDNavItems))
	for _, it := range cosUVDNavItems {
		if cosNavEntryHiddenFor(s, curT, it.sec) {
			continue
		}
		items = append(items, it)
	}
	activeSec := s.section
	if activeSec == "" {
		activeSec = cosSecWorkbench
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 8, 10, 8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(2, 6, 4, 6).Children(func() {
				ui.Text(c, "真实功能").FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1)
				if len(items) > 0 {
					ui.Text(c, fmt.Sprintf("%d 项", len(items))).FontSize(cosTextMeta).
						TextColor(p.MutedForeground).Shrink(0)
				}
			})
			for _, it := range items {
				item := it
				active := item.sec == activeSec
				row := ui.ButtonBase(c.Key(s.key("uvd-nav-"+item.sec))).FillWidth().Shrink(0).Height(52).Radius(8).
					Padding(4, 8).AlignItems(ui.Center).Gap(8).Margin(0, 0, 2, 0).Label(item.label)
				if active {
					row.Background(p.SidebarAccent).Border(1, cosNavActiveBorder(p))
				} else {
					row.Border(1, p.Border.Alpha(0))
					if row.Hovered() {
						row.Background(rowHover(p))
					}
				}
				row.Children(func() {
					cosNavIconTile(c, p, cosSectionIcon(item.sec), active)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ink, weight := cosNavTitleStyle(p, active)
						ui.Text(c, item.label).FontSize(cosTextRow).FontWeight(weight).TextColor(ink).
							MaxLines(1).Ellipsis("…")
						ui.Text(c, item.desc).FontSize(cosTextMeta).TextColor(p.MutedForeground).
							MaxLines(1).Ellipsis("…")
					})
					if b := cosNavItemBadge(s, item.sec); b > 0 {
						ui.Text(c, cosWBNeedsYouText(b)).FontSize(cosTextMeta).FontWeight(600).
							TextColor(cosWBOrangeInk(p)).Padding(2, 6).Radius(6).
							Background(cosWBOrangeBg(p)).Shrink(0)
					}
				})
				if row.Clicked() {
					a.cosEnterSection(s, item.sec)
				}
			}
			// 协同：已交事项的跟进看板画在承诺 OS 工作台内（cos_kanban.go），
			// 不再跳 Alma/Herdr 遗留页；统一壳隐藏旧「小诺助理」组后这里保留常驻入口。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(10, 6, 4, 6).Children(func() {
				ui.Text(c, "协同").FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1)
			})
			boardActive := activeSec == cosSecKanban
			boardRow := ui.ButtonBase(c.Key(s.key("uvd-nav-board"))).FillWidth().Shrink(0).Height(52).Radius(8).
				Padding(4, 8).AlignItems(ui.Center).Gap(8).Margin(0, 0, 2, 0).Label("看板")
			if boardActive {
				boardRow.Background(p.SidebarAccent).Border(1, cosNavActiveBorder(p))
			} else {
				boardRow.Border(1, p.Border.Alpha(0))
				if boardRow.Hovered() {
					boardRow.Background(rowHover(p))
				}
			}
			boardRow.Children(func() {
				cosNavIconTile(c, p, cosSectionIcon(cosSecKanban), boardActive)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ink, weight := cosNavTitleStyle(p, boardActive)
					ui.Text(c, "看板").FontSize(cosTextRow).FontWeight(weight).TextColor(ink).MaxLines(1)
					ui.Text(c, "已交事项与跟进看板").FontSize(cosTextMeta).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…")
				})
			})
			if boardRow.Clicked() {
				a.cosEnterSection(s, cosSecKanban)
			}
			// 对话转任务：最小工具入口（聊天/会议记录 → 候选任务）。
			a.cosChatImportWorkbenchToolRows(c, s, p)
		})
	})
}

func cosUVDSectionLabel(sec string) string {
	for _, it := range cosUVDNavItems {
		if it.sec == sec {
			return it.label
		}
	}
	return ""
}
