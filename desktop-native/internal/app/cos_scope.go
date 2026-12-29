package app

// 个人区 / 工作区（承诺 OS）范围切换（2026-12-29 用户确认 A 方案）：
//   · 侧栏顶部一个明显的「个人 | 工作区」分段切换；个人模式只显示 Orvia/Herdr 与个人会话，
//     工作区模式只显示租户标题 + 分区导航，两者互斥、不再上下堆叠；
//   · 个人区用紫色、工作区用青色；内容区顶栏各放一个范围胶囊（个人 / 工作区）。
// 只改变导航呈现，不改路由业务数据/接口/权限。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

var (
	cosScopePersonalInk  = ui.Hex("#6D5BD0")
	cosScopeWorkspaceInk = ui.Hex("#0E7490")
	cosIScopePersonal    = lucide(`<path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/>`)
	cosIScopeWorkspace   = lucide(`<path d="M3 21h18"/><path d="M5 21V7l7-4 7 4v14"/><path d="M9 21v-6h6v6"/>`)
	// 上一次个人区路由：从个人对话/项目切进工作区后，点「个人」回到原处；空=新对话。
	cosScopeLastPersonalRoute string
)

func cosScopeIsWorkspace(a *App) bool {
	return a != nil && a.cvRoute() == cosRoute
}

// cosScopeSwitch 侧栏顶部唯一的一等切换：个人 | 工作区。
func (a *App) cosScopeSwitch(c *ui.Context, p *theme.Palette) {
	inWS := cosScopeIsWorkspace(a)
	ui.Column(c).FillWidth().Shrink(0).Padding(0, 10, 4, 10).Children(func() {
		ui.Row(c).FillWidth().Padding(3).Radius(11).Background(p.Muted.Alpha(0.55)).
			Border(1, p.Border.Alpha(0.7)).Gap(3).Children(func() {
			a.cosScopeTab(c, p, true, inWS)
			a.cosScopeTab(c, p, false, inWS)
		})
	})
}

func (a *App) cosScopeTab(c *ui.Context, p *theme.Palette, personal, inWS bool) {
	active := personal != inWS
	label, key, icon, ink := "工作区", "cos-scope-workspace", cosIScopeWorkspace, cosScopeWorkspaceInk
	if personal {
		label, key, icon, ink = "个人", "cos-scope-personal", cosIScopePersonal, cosScopePersonalInk
	}
	b := ui.ButtonBase(c.Key(key)).Grow(1).Basis(0).Height(34).Radius(8).AlignItems(ui.Center).
		Justify(ui.Center).Gap(6).Label(label)
	fg := ink
	if active {
		b.Background(ink)
		fg = ui.Hex("#FFFFFF")
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Icon(c, icon).Size(14, 14).Shrink(0).TextColor(fg)
		ui.Text(c, label).FontSize(textSm).FontWeight(600).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() && !active {
		a.cosScopeSwitchTo(personal)
	}
}

// cosScopeSwitchTo 切换空间：进入工作区记住来源；回个人区恢复上次个人路由（默认新对话）。
func (a *App) cosScopeSwitchTo(personal bool) {
	cur := a.cvRoute()
	if personal {
		if cur != cosRoute {
			return
		}
		a.navigate(cosScopeLastPersonalRoute)
		return
	}
	if cur != cosRoute {
		cosScopeLastPersonalRoute = cur
		a.navigate(cosRoute)
	}
}

// cosWorkspaceSidebarHeader 工作区侧栏头：范围名 + 当前租户 + 账号/角色（只显示在工作区模式）。
func (a *App) cosWorkspaceSidebarHeader(c *ui.Context, p *theme.Palette) {
	tname, who, rl := "", "", ""
	if s := cosMainSt; s != nil && s.client != nil {
		_, tname = s.client.tenantInfo()
		who, _, _ = s.client.cosWhoAmI()
		rl = s.client.cosRoleDisplay()
	}
	if strings.TrimSpace(tname) == "" {
		tname = "企业工作区"
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(2, 10, 4, 10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Width(4).Height(15).Radius(2).Background(cosScopeWorkspaceInk)
			ui.Text(c, "工作区").FontSize(textXs).FontWeight(600).TextColor(cosScopeWorkspaceInk)
		})
		ui.Text(c, tname).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0).MaxLines(1).Ellipsis("…")
		line := strings.TrimSpace(strings.Trim(strings.TrimSpace(who)+" · "+strings.TrimSpace(rl), " ·"))
		if line != "" {
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
	})
}

// cosScopePill 内容区顶栏的范围胶囊：个人（紫）/ 工作区（青）。
func (a *App) cosScopePill(c *ui.Context, p *theme.Palette, personal bool) {
	label, ink := "工作区", cosScopeWorkspaceInk
	if personal {
		label, ink = "个人", cosScopePersonalInk
	}
	ui.Row(c).Shrink(0).Padding(2, 7).Radius(999).Background(ink.Alpha(0.10)).
		Border(1, ink.Alpha(0.32)).AlignItems(ui.Center).Gap(4).Children(func() {
		ui.Box(c).Width(6).Height(6).Radius(3).Background(ink)
		ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(ink).MaxLines(1)
	})
}
