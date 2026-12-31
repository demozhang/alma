package app

// 工作台内「自动化」管理抽屉（2026-12-31）：
// 创始人反馈右栏自动化组的「管理」跳到旧的「设置 / 自动化规则」页，且旧页报
// 「服务暂时不可用」。Orca 的自动化管理是工作区内的完整管理页；这里改成工作台内
// 右侧抽屉，复用已经加载到右栏的真实 automation-rules 数据，避免离开工作台/重复拉取。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBAutoManageOpen 打开工作台内管理抽屉，并把右栏已加载的规则交给原生 CRUD 页，
// 这样首帧不再重复请求（旧页的“服务暂时不可用”不再挡住管理）。右栏数据未就绪时
// 仍由 cosAutomationsContent 按真实错误/加载态显示，不编规则。
func (a *App) cosWBAutoManageOpen(s *cosPanel) {
	if s == nil {
		return
	}
	// 第1增量：从侧栏「自动调度」进来时也要有真实状态（不依赖右栏是否已展开过）。
	a.cosWBExecEnsure(s)
	wb := cosWBGet()
	wb.autoManageOpen = true
	cur := ""
	if s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	ex := cosWBExecGet()
	st := cosAutomationsGetState()
	if ex != nil && ex.tenant == cur && ex.rulesDone {
		st.tenant = cur
		st.fetching, st.loading = false, false
		st.err = ex.rulesErr
		if ex.rulesErr != "" {
			st.rules = nil
		} else {
			st.rules = append([]cosAutomationRule{}, ex.rules...)
		}
		st.confirm, st.actErr, st.note = "", "", ""
		if st.busy == "" {
			st.formOpen = false
		}
	}
}

// cosWBAutoManageOverlay 覆盖在工作台上的自动化管理抽屉，不切 section。
func (a *App) cosWBAutoManageOverlay(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if c == nil || s == nil || wb == nil || !wb.autoManageOpen {
		return
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key(s.key("wb-auto-back"))).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("Close").Background(p.Foreground.Alpha(0.18))
		if back.Clicked() {
			wb.autoManageOpen = false
			return
		}
		panel := ui.Column(c.Key(s.key("wb-auto-drawer"))).Absolute().Top(0).Right(0).Bottom(0).Width(620).
			Background(p.Background).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
			Shadow(-18, 0, 44, 0, ui.RGBA(15, 23, 42, 0.18)).Modal()
		if panel.OverlayShortcut(0, ui.KeyEscape) {
			wb.autoManageOpen = false
			return
		}
		panel.Children(func() {
			ui.Row(c).FillWidth().Shrink(0).Padding(12, 14, 4, 14).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "自动化管理").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				cb := mgBtn(c.Key(s.key("wb-auto-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0)
				if cb.Clicked() {
					wb.autoManageOpen = false
				}
			})
			ui.Text(c, "规则增删改查 · 订单巡检 Bot 报告").FontSize(textXs).TextColor(p.MutedForeground).
				Padding(0, 14, 8, 14).MaxLines(1)
			a.cosWBAutoStatusSummary(c, s, p)
			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
			a.cosAutomationsContent(c, s, p)
		})
	})
}

// cosWBAutoStatusSummary 自动化管理抽屉顶部：真实自动调度与订单巡检状态（只读；读不到如实说）。
// 数据来自右栏同一份 cosWBExecState，不另发一套请求、不编状态。
func (a *App) cosWBAutoStatusSummary(c *ui.Context, s *cosPanel, p *theme.Palette) {
	ex := cosWBExecGet()
	patrolLine := "订单巡检：报告读取中…"
	apLine := "自动调度：状态读取中…"
	if ex != nil {
		switch {
		case ex.patrol != nil && ex.patrol.Report != nil:
			rep := ex.patrol.Report
			patrolLine = fmt.Sprintf("订单巡检：最近 %s · 全部订单 %d · 命中 %d · 异常项 %d",
				cosalertsTime(rep.RanAt), rep.Orders.Total, rep.Rules.HitOrders, len(rep.Anomalies))
		case ex.patrolErr != "" && ex.patrolDone:
			patrolLine = "订单巡检：报告暂不可用"
		case ex.patrolDone:
			patrolLine = "订单巡检：尚未巡检，可打开报告页立即巡检"
		}
		switch {
		case ex.ap != nil:
			if raw := strings.TrimSpace(ex.ap.LastRunAt); raw != "" {
				apLine = fmt.Sprintf("自动调度：上次运行 %s · 未闭环自动委托 %d",
					cosalertsTime(ex.ap.LastRunAt), ex.ap.OpenAutoDelegations)
			} else {
				apLine = fmt.Sprintf("自动调度：尚未运行 · 未闭环自动委托 %d", ex.ap.OpenAutoDelegations)
			}
		case ex.apErr != "" && ex.apDone:
			apLine = "自动调度：状态暂不可用"
		}
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(0, 14, 8, 14).Children(func() {
		ui.Text(c, patrolLine).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, apLine).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		if mgBtn(c.Key(s.key("wb-auto-patrol-open")), p, btnOpt{
			V: btnGhost, Sm: true, Label: "查看订单巡检报告",
		}).Shrink(0).Clicked() {
			if wb := cosWBGet(); wb != nil {
				wb.autoManageOpen = false
			}
			a.cosPatrolOpen(s)
		}
	})
}
