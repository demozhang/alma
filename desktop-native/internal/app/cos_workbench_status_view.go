package app

// Orca 式右栏状态清单的渲染辅助：组头、已计划行、自动化行、已关闭时间。
// 重点是顺序和折叠，不把工程字段直接上屏；所有点击都开统一处理窗口，不再跳页面。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBGroupHead Orca 式分组头（2027-01-02）：可折叠时整行是按钮（点任意位置展开/收起，
// hover 有行底、右侧小箭头提示方向），不再是右侧一个独立「展开/收起」小按钮；
// 组内动作（如「管理」）做行内小按钮，内层先拿点击，不触发展开。
func (a *App) cosWBGroupHead(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, count int,
	foldable, open bool, toggleKey string, onToggle func(), actionLabel string, onAction func()) {
	body := func() {
		dot := p.MutedForeground.Alpha(0.6)
		switch key {
		case "need":
			dot = cosWBOrangeInk(p)
		case "active":
			dot = p.Primary
		case "closed":
			dot = cosIndGreen(p)
		}
		ui.Box(c).Width(6).Height(6).Radius(3).Background(dot).Shrink(0)
		ui.Text(c, label).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).Grow(1).MinWidth(0)
		ui.Text(c, fmt.Sprintf("%d", count)).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
		if foldable {
			glyph := "▸"
			if open {
				glyph = "▾"
			}
			ui.Text(c, glyph).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
		}
		if actionLabel != "" {
			if mgBtn(c.Key(s.key(toggleKey+"-act")), p, btnOpt{V: btnGhost, Sm: true, Label: actionLabel}).Shrink(0).Clicked() && onAction != nil {
				onAction()
			}
		}
	}
	if !foldable {
		ui.Row(c).FillWidth().Shrink(0).Height(30).Padding(0, 6).AlignItems(ui.Center).Gap(6).Children(body)
		return
	}
	b := ui.ButtonBase(c.Key(s.key(toggleKey))).FillWidth().Shrink(0).Height(30).Radius(radiusSm).
		Padding(0, 6).AlignItems(ui.Center).Gap(6).Label(label).KeepFocus()
	tip := "展开"
	if open {
		tip = "收起"
	}
	b.Tooltip(tip)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(body)
	b.OnClick(func() {
		if onToggle != nil {
			onToggle()
		}
	})
}

func cosWBMutedLine(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(cosTextMeta).TextColor(p.MutedForeground).
		Padding(0, 10, 5, 3).MaxLines(2).Wrap()
}

func cosWBAgoLabel(raw string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	d := time.Since(t)
	if d < 0 {
		return ""
	}
	if d < time.Minute {
		return "刚刚"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d分钟前", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d小时前", int(d.Hours()))
	}
	return t.In(time.Local).Format("01-02")
}

func (a *App) cosWBPlanRow(c *ui.Context, s *cosPanel, p *theme.Palette, ev cosWBPlannedEvent, idx int) {
	primary, secondary := cosWIRowDisplay(ev.Item)
	line := primary
	if ev.Item.Kind == "delegation" && strings.TrimSpace(ev.Item.ObjectID) != "" &&
		!strings.Contains(line, ev.Item.ObjectID) {
		line += " #" + ev.Item.ObjectID
	}
	if secondary != "" && !strings.Contains(primary, secondary) {
		line += " · " + secondary
	}
	ui.Row(c).FillWidth().Padding(5, 8, 2, 4).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, ev.Kind+" · "+ev.TimeLabel).FontSize(cosTextMeta).FontWeight(600).
				TextColor(p.Foreground).MaxLines(1)
			ui.Text(c, line).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		})
		if mgBtn(c.Key(s.key("wb-plan-"+itoa(idx))), p, btnOpt{V: btnGhost, Sm: true, Label: "处理"}).Shrink(0).Clicked() {
			cosWBGet().selectedID = ev.Item.ID
			a.cosTreatOpen(s, ev.Item, "planned")
		}
	})
}

func (a *App) cosWBAutomationRows(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWBExecState) {
	// 订单巡检 Bot（每 30 分钟只读巡检全部订单状态与处理结果）。
	patrolSub := "每 30 分钟自动检查全部订单，只查看不改数据"
	running := st != nil && st.patrolRunning
	if st != nil {
		switch {
		case st.patrol != nil && st.patrol.Report != nil:
			rep := st.patrol.Report
			patrolSub = fmt.Sprintf("最近 %s · 全部订单 %d · 有异常 %d · 异常项 %d",
				cosalertsTime(rep.RanAt), rep.Orders.Total, rep.Rules.HitOrders, len(rep.Anomalies))
		case st.patrolErr != "" && st.patrolDone:
			patrolSub = "暂时没有拿到巡检报告"
		case st.patrolDone:
			patrolSub = "还没有检查过，可以点「立即巡检」"
		case !st.patrolDone:
			patrolSub = "正在读取上次检查结果…"
		}
	}
	ui.Column(c).FillWidth().Padding(4, 8, 3, 4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单巡检助手").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			if running {
				ui.Text(c, "巡检中…").FontSize(cosTextMeta).TextColor(cosWBOrangeInk(p)).Shrink(0)
			}
		})
		ui.Text(c, patrolSub).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(2).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(3, 0, 0, 0).Children(func() {
			if mgBtn(c.Key(s.key("wb-patrol-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "查看报告"}).Shrink(0).Clicked() {
				a.cosPatrolOpen(s)
			}
			if s != nil && s.client != nil && s.client.cosCanOperate() {
				lbl := "立即巡检"
				if running {
					lbl = "巡检中…"
				}
				if mgBtn(c.Key(s.key("wb-patrol-run")), p, btnOpt{V: btnGhost, Sm: true, Label: lbl, Disabled: running}).
					Shrink(0).Clicked() && !running {
					a.cosWBExecRunPatrol(s)
				}
			}
		})
	})
	sub := "系统自动派单、催办并核对结果"
	if st != nil {
		switch {
		case st.ap != nil:
			if raw := strings.TrimSpace(st.ap.LastRunAt); raw != "" {
				if t, err := time.Parse(time.RFC3339, raw); err == nil {
					sub = "上次运行 " + t.In(time.Local).Format("15:04") +
						fmt.Sprintf(" · 仍在处理的自动委托 %d", st.ap.OpenAutoDelegations)
				} else {
					sub = "上次运行 " + raw + fmt.Sprintf(" · 仍在处理的自动委托 %d", st.ap.OpenAutoDelegations)
				}
			} else {
				sub = fmt.Sprintf("还没有运行过 · 仍在处理的自动委托 %d", st.ap.OpenAutoDelegations)
			}
		case st.apErr != "":
			sub = "暂时读不到自动安排的状态"
		case !st.apDone:
			sub = "正在读取自动安排的状态…"
		}
	}
	ui.Column(c).FillWidth().Padding(4, 8, 3, 4).Children(func() {
		ui.Text(c, "自动安排处理").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
		ui.Text(c, sub).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
	})
	if st == nil {
		return
	}
	if st.rulesErr != "" && st.rulesDone {
		// 自动化规则接口不可用时只保留真实的自动调度状态，不把 500 原文/错误刷到右栏。
		return
	}
	if !st.rulesDone {
		cosWBMutedLine(c, p, "正在读取自动运行的规则…")
		return
	}
	rules := cosWBEnabledRules(st)
	if len(rules) == 0 {
		cosWBMutedLine(c, p, "暂时没有开启自动运行的规则")
		return
	}
	const limit = 5
	for i, r := range rules {
		if i >= limit {
			break
		}
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = r.ID
		}
		ui.Column(c).FillWidth().Padding(4, 8, 3, 4).Children(func() {
			ui.Text(c, name).FontSize(cosTextMeta).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
			ui.Text(c, cosWBTriggerLabel(r.TriggerType)+" · 已启用").FontSize(cosTextMeta).
				TextColor(p.MutedForeground).MaxLines(1)
		})
	}
	if len(rules) > limit {
		cosWBMutedLine(c, p, fmt.Sprintf("还有 %d 条自动运行的规则，可在「自动化规则」页查看", len(rules)-limit))
	}
}
