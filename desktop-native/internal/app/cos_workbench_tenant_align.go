package app

// 统一工作台 · 租户功能对齐（2026-12-30）
//
// 统一的是「前壳」，不是把盛包的业务硬套给每个租户：
//   - 盛包（非无人车）：保留 岗位 Agent（运营/供应/财务/销售/数据运维/所有者/自动调度）+ 真实 work-inbox 计数；
//   - 无人车：没有盛包的 6 岗位/流程看板，不显示会全是 0 的岗位 Agent 角标；改为真实可用的业务功能
//     （今日运营·任务与车辆、报警/待卸确认、订单/任务、财务对账、车辆/排布/计费/线路车效、工作账本…）。
// 可用性沿用既有 cosNavEntryHidden（探针 404/403 的不显示）；不新增假入口，不硬编造计数。

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosUVDNavItem struct {
	sec   string
	label string
}

// 无人车真实功能（顺序=界面顺序）；只列统一壳内应保留的，不含盛包的流程看板/客户/库存/分析/订单中心等。
// 注意：cosSecOrders（订单中心）是盛包 shengbao-waylink 数据源，无人车 404，不列——
// 无人车的「任务跟踪」就在「今日运营 · 任务与车辆」里（platform/tasks）。
var cosUVDNavItems = []cosUVDNavItem{
	{cosSecWorkbench, "工作台"},
	{cosSecBrief, "今日运营 · 任务与车辆"},
	{cosSecOpsAlerts, "报警 / 待卸确认"},
	{cosSecNotify, "通知"},
	{cosSecReconcile, "财务对账"},
	{cosSecVehicles, "车辆"},
	{cosSecPlan, "排布"},
	{cosSecBilling, "计费"},
	{cosSecVehicleOps, "线路车效"},
	{cosSecWorkLedger, "工作账本"},
	{cosSecWorkspaceFiles, "工作区文件"},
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
// 无人车 → 无人车版今日运营（真实任务/车辆/值班解释，复用 cosUnmannedBriefContent，不拉盛包
// work-inbox / 订单任务闭环台 / 流程看板）；盛包 → 岗位首页 cosRoleHomeContent（原样不动）。
// 单独成函数便于守卫测试与 cosMainShell 共用同一分发口径。
func (a *App) cosWorkbenchHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if cosTenantIsUnmanned(s) {
		a.cosUnmannedBriefContent(c, s, p)
		return
	}
	a.cosRoleHomeContent(c, s, p)
}

// cosUVDWorkbenchSidebarNav 无人车租户的统一侧栏：只列真实功能；不渲染盛包岗位 Agent 的 0/0。
func (a *App) cosUVDWorkbenchSidebarNav(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	curT, _ := s.client.tenantInfo()
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 8, 10, 8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(2, 6, 4, 6).Children(func() {
				ui.Text(c, "无人车运营").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
				ui.Text(c, "真实功能").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			})
			for _, it := range cosUVDNavItems {
				item := it
				if cosNavEntryHidden(curT, item.sec) {
					continue
				}
				if mgBtn(c.Key(s.key("uvd-nav-"+item.sec)), p, btnOpt{
					V: btnGhost, Sm: true, Label: item.label, Icon: cosSectionIcon(item.sec),
				}).FillWidth().Shrink(0).Clicked() {
					a.cosEnterSection(s, item.sec)
				}
			}
			ui.Box(c).Height(1).FillWidth().Background(p.Border.Alpha(0.6)).Margin(9, 0, 7, 0)
			ui.Text(c, "仅显示当前租户真实可用的功能；盛包专属岗位/流程不在这里。计数以各页真实数据为准，不显示假的 0。").
				FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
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
