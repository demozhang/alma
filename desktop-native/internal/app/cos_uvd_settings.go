package app

// 无人车设置首页（2026-12-31 P0，迁入新统一工作台壳）：
//   - 仅迁「设置首页」与适用设置项入口；设置成员页（成员与角色/规则/系统与安全等）
//     仍由既有页面渲染、既有权限闸不变（本轮不迁成员页）。
//   - 纯前端、无网络写入；复用 cosSettingsGroups() 的 5 组设置项，按租户可用性
//     （cosNavEntryHidden）过滤，整组不可用连组标题一起不渲染。
//   - 外壳：沿用 UVD 统一工作台的左「真实功能」栏 + 顶栏齿轮；设置首页本身用
//     cosOrcaHeader（标题/说明/返回）+ 居中 MaxWidth 920 的两列卡片，区别旧设置列表。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosSettingsHomeContent 设置中心首页分发：无人车租户走新统一壳设置首页；
// 其它租户继续既有 cosSettingsContent（不改旧页内容/行为）。
func (a *App) cosSettingsHomeContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if cosTenantIsUnmanned(s) {
		a.cosUVDSettingsContent(c, s, p)
		return
	}
	a.cosSettingsContent(c, s, p)
}

// cosUVDSettingsBackTarget 设置首页返回落点：回进入设置前的非设置分区
// （仅限 UVD 真实功能分区，避免回到旧导航/盛包专属数据源）；无效时回 UVD 工作台。
func cosUVDSettingsBackTarget(s *cosPanel) string {
	if s != nil {
		from := strings.TrimSpace(s.settingsFrom)
		if from != "" && from != cosSecSettings && !cosSettingsContains(from) && cosUVDWorkbenchSidebarActive(from) {
			return from
		}
	}
	return cosSecWorkbench
}

// cosUVDSettingsContent 无人车设置首页（纯前端无网络请求，所有角色可见）。
func (a *App) cosUVDSettingsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	curT, _ := s.client.tenantInfo()
	ui.Column(c.Key("cos-uvd-settings")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosOrcaHeader(c, s, p, "uvd-settings", "设置", "无人车工作台 · 规则、数据源、系统与团队管理", "← 返回",
			func() { a.cosEnterSection(s, cosUVDSettingsBackTarget(s)) }, nil, "", nil, nil)
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().MaxWidth(920).AlignSelf(ui.Center).Padding(18, 20, 28, 20).Children(func() {
				ui.Text(c, "以下为当前无人车租户可用的设置项；设置成员页沿用既有页面与权限。").
					FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				ui.Row(c).FillWidth().Margin(10, 0, 0, 0).Children(func() { cosSettingsSearchField(c, s, p) })
				groups := cosSettingsSearchGroups(curT, s.settingsQuery)
				cosSettingsSearchSummary(c, s, p, curT, groups)
				if len(groups) == 0 {
					cosEmptyLine(c, p, "没有匹配的设置项；试试：成员、模型、审计、规则、连接器")
				}
				for _, g := range groups {
					visible := g.Items
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(16, 0, 8, 0).Children(func() {
						ui.Text(c, g.Title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
						ui.Text(c, fmt.Sprintf("%d 项", len(visible))).FontSize(textXs).
							TextColor(p.MutedForeground).Shrink(0)
					})
					// 卡片式两列：Grow(1)+Basis(0) 平分宽度，奇数张补占位保持左对齐。
					for i := 0; i < len(visible); i += 2 {
						i := i
						ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(10).Margin(0, 0, 10, 0).Children(func() {
							a.cosUVDSettingsCard(c, s, p, visible[i])
							if i+1 < len(visible) {
								a.cosUVDSettingsCard(c, s, p, visible[i+1])
							} else {
								ui.Box(c).Grow(1).Basis(0).MinWidth(0)
							}
						})
					}
				}
			})
		})
	})
}

// cosUVDSettingsCard 一张设置卡片：图标块 + 名称/说明 + 箭头；整卡可点进既有设置成员页。
func (a *App) cosUVDSettingsCard(c *ui.Context, s *cosPanel, p *theme.Palette, it cosSettingsItem) {
	card := ui.ButtonBase(c.Key(s.key("uvd-settings-item-"+it.Sec))).Grow(1).Basis(0).MinWidth(0).Shrink(0).
		Padding(11, 12).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).
		AlignItems(ui.Start).Label(it.Label)
	if card.Hovered() {
		card.Background(rowHover(p))
	}
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Width(28).Height(28).Radius(8).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				Background(p.Muted.Alpha(0.65)).Children(func() {
				ui.Icon(c, cosSectionIcon(it.Sec)).Size(15, 15).TextColor(p.Foreground.Alpha(0.8))
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, it.Label).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
					MaxLines(1).Ellipsis("…")
				ui.Text(c, it.Desc).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
			})
			ui.Text(c, "›").FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
		})
	})
	card.OnClick(func() { s.settingsQuery = ""; a.cosEnterSection(s, it.Sec) })
}
