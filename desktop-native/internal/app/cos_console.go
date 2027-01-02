package app

// 平台控制台模式（2026-12-29 创始人方案 B：平台管理员全局系统管理台）。
//
// 判定：Web URL ?open=platform-admin 且 s.client.platform（网关 feat/platform-admin-console
// 对 tenant_id 为空的管理员代理到平台实例并追加该参数，COS commit 01bd0b10 / 设计计划
// docs/plans/2026-12-29-平台管理员全局系统管理台-设计计划.md）。非平台身份或无参数一律
// 维持现状（租户业务视图）。
//
// 控制台模式下：
//   · 侧栏只渲染系统级导航（cosConsoleNavRows）：租户管理/平台治理/账号与角色（系统管理页
//     内 tab）+ 应用上线（能力版本/应用市场）+ 数据对齐（数据源/映射与权限/运维与智能/对账）
//     ——全部深链到既有 section，不重写业务页面（创始人最终口径）；
//   · 不启动租户业务轮询（cosPollTick / 报警轮 / 可用性探针在 cosConsoleMode 下跳过）。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosConsoleMode 是否平台控制台模式（纯函数，测试靶；nil 安全）。
func cosConsoleMode(s *cosPanel) bool {
	if s == nil || s.client == nil || !s.client.platform {
		return false
	}
	if !cosWebMode() {
		return false
	}
	return strings.TrimSpace(cosWebURLQuery("open")) == "platform-admin"
}

// cosConsoleNavEntry 控制台侧栏一行：sec=目标分区，tab=系统管理页内 tab（空=不区分）。
type cosConsoleNavEntry struct {
	Key   string
	Group string
	Label string
	Sec   string
	Tab   string
}

// cosConsoleNav 控制台侧栏系统导航（纯表，测试靶）：三组深链聚合既有 section。
// 「系统管理」组直接由 cosPlatformTabs() 生成（单一真源：与系统管理页头页签同名同序，含 LLM 网关）。
func cosConsoleNav() []cosConsoleNavEntry {
	nav := make([]cosConsoleNavEntry, 0, 11)
	for _, t := range cosPlatformTabs() {
		nav = append(nav, cosConsoleNavEntry{Key: t.id, Group: "系统管理", Label: t.label, Sec: cosSecPlatformAdmin, Tab: t.id})
	}
	nav = append(nav,
		cosConsoleNavEntry{Key: "capabilities", Group: "应用上线", Label: "能力版本", Sec: cosSecCapabilities},
		cosConsoleNavEntry{Key: "apps", Group: "应用上线", Label: "应用市场", Sec: cosSecApps},
		cosConsoleNavEntry{Key: "sources", Group: "数据对齐", Label: "数据源", Sec: cosSecSources},
		cosConsoleNavEntry{Key: "config-center", Group: "数据对齐", Label: "映射与权限", Sec: cosSecConfigCenter},
		cosConsoleNavEntry{Key: "ops-intel", Group: "数据对齐", Label: "运维与智能", Sec: cosSecOpsIntel},
		cosConsoleNavEntry{Key: "reconcile", Group: "数据对齐", Label: "对账", Sec: cosSecReconcile},
	)
	return nav
}

// cosConsoleNavActive 该行是否当前高亮（纯函数，测试靶）。
func cosConsoleNavActive(s *cosPanel, st *cosPlatformAdminState, e cosConsoleNavEntry) bool {
	if s == nil || s.section != e.Sec {
		return false
	}
	if e.Tab == "" {
		return true
	}
	tab := "tenants"
	if st != nil && strings.TrimSpace(st.tab) != "" {
		tab = st.tab
	}
	return tab == e.Tab
}

// cosConsoleNavRows 控制台模式侧栏行：组名作小字分组题（不可点），行为普通导航行样式。
func (a *App) cosConsoleNavRows(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosPlatformAdminGetState()
	lastGroup := ""
	for _, e := range cosConsoleNav() {
		if e.Group != lastGroup {
			ui.Text(c, e.Group).FontSize(textXs).FontWeight(600).
				TextColor(p.MutedForeground.Alpha(0.85)).Margin(8, 8, 3, 8).MaxLines(1)
			lastGroup = e.Group
		}
		e := e
		active := cosConsoleNavActive(s, st, e)
		b := ui.ButtonBase(c.Key("cos-cnav-"+e.Key)).FillWidth().Shrink(0).Height(30).Radius(6).
			Padding(0, 8).Gap(6).AlignItems(ui.Center).Label(e.Label).Margin(0, 0, 2, 0).
			BorderWidth(2, 0, 0, 0)
		ink := p.Foreground.Alpha(0.76)
		if active {
			b.BorderColor(p.Primary)
			b.Background(p.Primary.Alpha(0.10))
			ink = p.Foreground
		} else {
			b.BorderColor(p.Border.Alpha(0))
			if b.Hovered() {
				b.Background(rowHover(p))
				ink = p.Foreground
			}
		}
		b.Children(func() {
			ui.Text(c, e.Label).Grow(1).MinWidth(0).TextAlign(ui.Start).FontSize(textSm).TextColor(ink).MaxLines(1)
		})
		b.OnClick(func() {
			if e.Tab != "" && st != nil {
				st.tab = e.Tab
				st.confirm, st.actErr, st.note = "", "", ""
			}
			a.cosEnterSection(s, e.Sec)
		})
	}
}
