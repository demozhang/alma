package app

// 设置中心（2026-12-29 侧栏精简）：纯前端、无网络请求。
// 5 组 18 个设置成员页；与侧栏顶层 8 项 + 两个折叠组 12 项合计覆盖全部既有分区。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecSettings = "settings"

type cosSettingsItem struct {
	Sec   string
	Label string
	Desc  string
}

type cosSettingsGroup struct {
	Key   string
	Title string
	Items []cosSettingsItem
}

// cosSettingsGroups 设置中心分组表（纯函数，供设置页/高亮/测试共用）。
func cosSettingsGroups() []cosSettingsGroup {
	return []cosSettingsGroup{
		{Key: "rules-approval", Title: "规则与审批", Items: []cosSettingsItem{
			{cosSecRules, "业务规则", "规则清单、启停、阈值与通知账号（写操作提交审批）"},
			{cosSecApprovalCenter, "审批分工", "默认审批人与动作指定人（仅所有者可修改）"},
			{cosSecOnboarding, "开通向导", "基础数据盘点、智能助手编制与岗位阶段推进"},
		}},
		{Key: "flow-automation", Title: "流程与自动化", Items: []cosSettingsItem{
			{cosSecWorkflows, "工作流程", "流程列表、流程编排与变更审批"},
			{cosSecAutomations, "自动化规则", "频道或应用触发的自动化规则管理"},
			{cosSecNotices, "自定义通知", "插件内的自定义通知管理"},
		}},
		{Key: "data-plugins", Title: "数据与插件", Items: []cosSettingsItem{
			{cosSecSources, "数据源", "插件同步状态、凭据探测、编辑与工作账本模式"},
			{cosSecConnectors, "连接器", "连接器状态与渠道配置/测试"},
			{cosSecCapabilities, "能力版本", "能力版本验收、推进与回滚"},
			{cosSecPluginTools, "插件工具", "字段发现、预览对齐、Skill 文档"},
			{cosSecApps, "应用市场", "内置应用只读展示、自定义应用与治理申请"},
			{cosSecConfigCenter, "映射与权限", "字段映射与权限约束"},
		}},
		{Key: "system-security", Title: "系统与安全", Items: []cosSettingsItem{
			{cosSecSystem, "系统与安全", "安全策略、审计日志、设备会话、留存导出、敏感数据防护"},
			{cosSecSysExtra, "系统扩展", "每日应收定时、AI 模型、数据驻留、用户同步令牌"},
			{cosSecSsoGroups, "SSO 与用户组", "用户组管理、单点登录配置与测试"},
			{cosSecOpsIntel, "运维与智能", "可观测案例、主动智能体、健康度与模型用量"},
			{cosSecLlmGateway, "LLM 网关", "虚拟密钥、钱包与用量账单"},
		}},
		{Key: "team-account", Title: "团队与账号", Items: []cosSettingsItem{
			{cosSecMembers, "成员与角色", "成员、邀请、角色与权限矩阵、工作区设置"},
			{cosSecMy2FA, "我的 2FA", "个人双重认证设置与恢复码"},
		}},
	}
}

func cosSettingsContains(sec string) bool {
	for _, g := range cosSettingsGroups() {
		for _, it := range g.Items {
			if it.Sec == sec {
				return true
			}
		}
	}
	return false
}

func cosSettingsItemLabel(sec string) string {
	for _, g := range cosSettingsGroups() {
		for _, it := range g.Items {
			if it.Sec == sec {
				return it.Label
			}
		}
	}
	return ""
}

// cosSettingsConfigured 返回设置成员总数（测试/文案用）。
func cosSettingsCount() int {
	n := 0
	for _, g := range cosSettingsGroups() {
		n += len(g.Items)
	}
	return n
}

// cosSettingsSearchGroups 返回本租户可见且匹配 query 的设置分组（保持原组/项顺序）。
// 匹配范围：分组标题、设置项名称、说明、section key；多词按空白分隔、全部命中才算匹配（cosMatchText）。
// 空 query = 全部可见项；不修改原表，供设置中心（盛包/旧壳）与无人车设置首页共用。
func cosSettingsSearchGroups(curT, query string) []cosSettingsGroup {
	q := strings.TrimSpace(query)
	out := make([]cosSettingsGroup, 0, len(cosSettingsGroups()))
	for _, g := range cosSettingsGroups() {
		items := make([]cosSettingsItem, 0, len(g.Items))
		for _, it := range g.Items {
			if cosNavEntryHidden(curT, it.Sec) {
				continue
			}
			if q != "" && !cosMatchText(q, g.Title, it.Label, it.Desc, it.Sec) {
				continue
			}
			items = append(items, it)
		}
		if len(items) == 0 {
			continue
		}
		out = append(out, cosSettingsGroup{Key: g.Key, Title: g.Title, Items: items})
	}
	return out
}

// cosSettingsSearchField 设置项搜索框：真实绑定 s.settingsQuery，过滤当前设置分组（纯前端、无网络请求）。
func cosSettingsSearchField(c *ui.Context, s *cosPanel, p *theme.Palette) {
	frame := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 8, 0)
	frame.Children(func() {
		ui.TextInput(c.Key(s.key("settings-search")), &s.settingsQuery).Grow(1).MinWidth(0).Height(32).Radius(6).
			Placeholder("搜索设置项：名称 / 说明（如 成员、审计、模型）")
	})
}

// cosSettingsSearchSummary 非空查询时显示命中数/总数与「清空搜索」，让用户知道这是过滤后的目录。
func cosSettingsSearchSummary(c *ui.Context, s *cosPanel, p *theme.Palette, curT string, groups []cosSettingsGroup) {
	if strings.TrimSpace(s.settingsQuery) == "" {
		return
	}
	matched, total := 0, 0
	for _, g := range groups {
		matched += len(g.Items)
	}
	for _, g := range cosSettingsSearchGroups(curT, "") {
		total += len(g.Items)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 4, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("找到 %d 项（共 %d 项）", matched, total)).FontSize(textXs).
			TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		if mgBtn(c.Key(s.key("settings-search-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清空搜索"}).Shrink(0).Clicked() {
			s.settingsQuery = ""
		}
	})
}

// cosSettingsContent 设置中心页（纯前端无网络请求）。
func (a *App) cosSettingsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	ui.Column(c.Key("cos-settings")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "设置").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
		})
		ui.Text(c, "规则、数据源、系统与团队管理").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 12, 8, 6).Wrap()
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				curT, _ := s.client.tenantInfo()
				cosSettingsSearchField(c, s, p)
				groups := cosSettingsSearchGroups(curT, s.settingsQuery)
				cosSettingsSearchSummary(c, s, p, curT, groups)
				if len(groups) == 0 {
					cosEmptyLine(c, p, "没有匹配的设置项；试试：成员、模型、审计、规则、连接器")
					return
				}
				for _, g := range groups {
					ui.Text(c, g.Title).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(8, 0, 4, 0)
					for _, it := range g.Items {
						sec := it.Sec
						b := ui.ButtonBase(c.Key(s.key("settings-item-"+sec))).FillWidth().Shrink(0).
							Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).
							AlignItems(ui.Center).Gap(8)
						b.Children(func() {
							ui.Icon(c, cosSectionIcon(sec)).Size(15, 15).Shrink(0).TextColor(p.Foreground.Alpha(0.8))
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, it.Label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
								ui.Text(c, it.Desc).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
							})
							ui.Text(c, "›").FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
						})
						b.OnClick(func() { s.settingsQuery = ""; a.cosEnterSection(s, sec) })
					}
				}
			})
		})
	})
}

// cosSettingsBreadcrumb 设置成员页顶部细面包屑：← 设置 / <当前页面名>（仅设置成员页显示）。
// 控制台模式把「← 设置」换成「← 系统管理」：平台控制台没有「设置」导航，点「← 设置」
// 会跳出控制台（app-mgmt 提供控制台内导航、mapping 禁掉跳出路径的合并口径，2026-12-30）。
func (a *App) cosSettingsBreadcrumb(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if !cosSettingsContains(s.section) {
		return
	}
	// 右栏模块（如运维与智能）在统一工作台新壳里渲染：模块自带标题/页签，不再在
	// 主区会话上方挂旧「← 设置 / …」面包屑。
	if !cosTenantIsUnmanned(s) && cosWBRightSectionTab(s.section) != "" {
		return
	}
	label := cosSettingsItemLabel(s.section)
	if strings.TrimSpace(label) == "" {
		return
	}
	// 控制台模式下「← 设置」会跳出控制台（平台管理员没有租户上下文，设置页无数据）：
	// 改「← 系统管理」，停留在控制台内（mapping 线的诉求：控制台不提供跳出路径）。
	backLabel, backSec := "← 设置", cosSecSettings
	if cosConsoleMode(s) {
		backLabel, backSec = "← 系统管理", cosSecPlatformAdmin
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(6, 12, 2, 12).AlignItems(ui.Center).Gap(4).Children(func() {
		ui.ButtonBase(c.Key(s.key("settings-crumb-back"))).Shrink(0).Height(24).Radius(5).Padding(0, 6).
			AlignItems(ui.Center).Children(func() {
			ui.Text(c, backLabel).FontSize(textXs).TextColor(p.Primary).MaxLines(1)
		}).OnClick(func() { a.cosEnterSection(s, backSec) })
		ui.Text(c, "/ "+label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
	})
}

// cosTopGhostButton 顶栏统一幽灵按钮（刷新/设置/退出）：同高 28、圆角 7、细边框、hover 统一；
// active=true 为柔和品牌高亮（设置按钮在设置中心/设置成员页时）。
func cosTopGhostButton(c *ui.Context, key, label string, active bool, icon *ui.SVG, p *theme.Palette, onClick func()) {
	// Raycast：搜索按钮旁标 ⌘K（按钮本身仍可点）；窄窗口不显示键帽，避免挤掉租户/账号信息。
	hint := ""
	if strings.HasSuffix(key, "topbar-search") {
		hint = "⌘K"
	}
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Height(28).Radius(7).Padding(0, 10).
		Gap(5).AlignItems(ui.Center).Border(1, p.Border.Alpha(0.7)).Label(label)
	fg := p.Foreground.Alpha(0.82)
	bg := ui.Color{}
	if active {
		fg = p.Primary
		bg = p.Primary.Alpha(0.12)
		b.BorderColor(p.Primary.Alpha(0.35))
	} else if b.Hovered() {
		bg = rowHover(p)
	}
	if bg != (ui.Color{}) {
		b.Background(bg)
	}
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(13.5, 13.5).Shrink(0).TextColor(fg)
		}
		ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(fg).MaxLines(1)
		if hint != "" {
			if w, _ := c.Size(); w >= 760 {
				cosKeycap(c, p, hint)
			}
		}
	})
	if b.Clicked() {
		onClick()
	}
}

// cosTopRefreshButton 顶栏刷新：忙碌时转圈并禁用，避免重复点击/误以为没刷新。
func cosTopRefreshButton(c *ui.Context, key, label string, busy bool, p *theme.Palette, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Height(28).Radius(7).Padding(0, 10).
		Gap(5).AlignItems(ui.Center).Border(1, p.Border.Alpha(0.7)).Label(label).Disabled(busy)
	fg := p.Foreground.Alpha(0.82)
	if busy {
		fg = p.MutedForeground
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		if busy {
			mcIconSwap(c, key+"-spin", luLoaderCircle, 13, fg, 0, 0, 900*time.Millisecond)
			return
		}
		ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() && !busy {
		onClick()
	}
}
