package app

// 统一工作台 · 极窄全局功能 rail（2026-12-30 / Orca A1）。
//
// 非无人车统一壳：最左 54px rail 只承载 工作台 / 设置；其余功能模块（看板/订单/客户/库存/分析/
// 资料/全部任务）移入右栏顶部模块 tab（2026-12-30 创始人「功能模块点击都在右边栏里展示」）。
// 右侧紧挨岗位 Agent 侧栏。点 rail 只调用 cosEnterSection 切主工作区，壳/侧栏/会话状态
// （cosWBSt 包级状态）都不重挂。无人车租户保持原侧栏，不加 rail。

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosWorkbenchRailW = 54 // 原型 .rail 宽 54（任务要求 40–54）

type cosWorkbenchRailEntry struct {
	sec   string
	label string
}

// cosWorkbenchRailEntries 顺序即界面顺序；全部是既有真实分区，不新增假入口/角标。
var cosWorkbenchRailEntries = []cosWorkbenchRailEntry{
	{cosSecInbox, "工作台"},
	{cosSecSettings, "设置"},
}

// cosWorkbenchRailShown 当前是否为显示 rail 的非无人车统一壳。
func cosWorkbenchRailShown() bool {
	if cosMainSt == nil || !cosWorkbenchSidebarActive() {
		return false
	}
	return !cosTenantIsUnmanned(cosMainSt)
}

// cosSidebarWithWorkbenchRail 是 sbSimpleCard 的侧栏主体：非无人车统一壳把 rail 放在
// 岗位 Agent 侧栏左边（Orca 骨架）；其余壳（含无人车）原样只画侧栏主体。
func (a *App) cosSidebarWithWorkbenchRail(c *ui.Context, p *theme.Palette, workbench, collapsed bool, body func()) {
	if workbench && !collapsed && cosWorkbenchRailShown() {
		ui.Row(c.Key("sbRailRow")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			a.cosWorkbenchRail(c, p)
			ui.Column(c.Key("sbRailBody")).Grow(1).MinWidth(0).FillHeight().Children(body)
		})
		return
	}
	body()
}

// cosWorkbenchRail 画极窄全局功能 rail：底色比侧栏略深，图标 + 小字标签，
// 当前 section 反色高亮（对齐原型 .rail / .rail-btn）。
func (a *App) cosWorkbenchRail(c *ui.Context, p *theme.Palette) {
	s := cosMainSt
	if s == nil || s.client == nil {
		return
	}
	railBg := p.Muted
	if p.Dark {
		railBg = p.Background
	}
	rail := ui.Column(c.Key(s.key("wbs-rail"))).Width(cosWorkbenchRailW).Shrink(0).FillHeight().
		Padding(12, 0, 10, 0).Gap(2).AlignItems(ui.Center).
		Background(railBg).BorderWidth(0, 1, 0, 0).BorderColor(p.Border.Alpha(0.75))
	rail.Children(func() {
		for _, it := range cosWorkbenchRailEntries {
			it := it
			// 原型把「设置」放在 rail 底部；其余 7 个全局页面在上方。
			if it.sec == cosSecSettings {
				ui.Box(c).Grow(1).MinHeight(0)
			}
			a.cosWorkbenchRailItem(c, s, p, it)
		}
	})
}

// cosWorkbenchRailItem 单个 rail 入口：46×48、圆角 9，图标 + 小字（mgBtn 纵向排列）；
// 激活项深底白字，未激活 hover 用浅灰底。点击只切主工作区（cosEnterSection）。
func (a *App) cosWorkbenchRailItem(c *ui.Context, s *cosPanel, p *theme.Palette, it cosWorkbenchRailEntry) {
	active := s.section == it.sec
	// 模块全部在右栏展示（section 仍是看板/订单/... 等模块 section），此时左 rail 的「工作台」保持高亮。
	if it.sec == cosSecInbox && s.section != "" && s.section != cosSecInbox && cosWBRightSectionTab(s.section) != "" {
		active = true
	}
	v := btnGhost
	if active {
		// btnPrimary 的图标/文字是反色前景；底色再压成原型那种深色块。
		v = btnPrimary
	}
	b := mgBtn(c.Key(s.key("wbs-rail-"+it.sec)), p, btnOpt{
		V: v, Label: it.label, Icon: cosSectionIcon(it.sec),
	}).Column().Width(46).Height(48).Shrink(0).Padding(4, 2).Gap(3).Radius(9).Tooltip(it.label)
	if active {
		b.Background(p.Foreground)
	} else if b.Hovered() {
		b.Background(p.Accent)
	}
	if b.Clicked() {
		if it.sec == cosSecInbox {
			// 工作台=主页：清掉右栏「规则」单例摘要，回到待办（右栏当前模块 tab 由 section 派生，落 inbox 即待办）。
			if wb := cosWBGet(); wb != nil {
				wb.rightTab = ""
				wb.rightMenuOpen = false
			}
		}
		a.cosEnterSection(s, it.sec)
	}
}
