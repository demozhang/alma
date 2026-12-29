package app

// 工作台「异常摘要（只读指引）」（2026-12-28 派单②·创始人「工作台的功能太少 报警、
// 通知等是不是要有」）：三源（审批+待办+提及）之外，在工作台底部给一块只读摘要——
// 报警规则命中前 5（按严重度 error>warn>info、同级条数降序）+ 最近通知 3 条，
// 各带「去异常 →」跳异常分区。
//
// 边界：**不计入「要你办」计数 / 分诊 chips**（那是需要你亲手办的；这是只读指引）；
// 只盛包租户有报警数据源（无人车 404 → cosAvailHiddenFor 已裁分区）→ 该租户不出现。
// 数据取 cosalertsSt.data（同一份 alerts/workflows 缓存）；工作台直接看时没拉过就
// 幂等 cosalertsEnsure（只读 GET，不新造请求面）。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWbAlertsTop 报警摘要取前 n 条（排序沿用 cosalertsSortRules：error>warn>info、
// 同级 count 降序）+ 剩余条数。纯函数，测试靶。
func cosWbAlertsTop(rules []cosAlertRule, n int) (top []cosAlertRule, rest int) {
	sorted := cosalertsSortRules(rules)
	if n < 0 {
		n = 0
	}
	if len(sorted) > n {
		return sorted[:n], len(sorted) - n
	}
	return sorted, 0
}

// cosWbSeverityInk 报警严重度 → 语义色（词汇表：error 红 / warn 琥珀 / 其余灰）。
func cosWbSeverityInk(p *theme.Palette, sev string) ui.Color {
	switch sev {
	case "error":
		return p.Destructive
	case "warn":
		return cvIndAmber(p)
	}
	return p.MutedForeground
}

// cosWbNoteGroup 同标题通知合并组。
type cosWbNoteGroup struct {
	Title  string
	N      int
	Latest cosWfNote
	Failed bool // 组内有失败巡检 → 红点（L2 排前判据）
}

// cosWbNotesGrouped 同类告警合并计数（创始人 2026-12-29 截图：值班 Agent 的
// 「流程进展」通知刷屏——同标题合并成一行 ×N，取最新一条的摘要/时间；组序沿用
// 输入序（调用方先 cosalertsSortNotes：失败在前、新→旧）。纯函数，测试靶。
func cosWbNotesGrouped(notes []cosWfNote) []cosWbNoteGroup {
	var out []cosWbNoteGroup
	idx := map[string]int{}
	for _, n := range notes {
		t := strings.TrimSpace(n.Title)
		if t == "" {
			t = "通知"
		}
		if i, ok := idx[t]; ok {
			out[i].N++
			if n.Status != "ok" {
				out[i].Failed = true
			}
			continue
		}
		idx[t] = len(out)
		out = append(out, cosWbNoteGroup{Title: t, N: 1, Latest: n, Failed: n.Status != "ok"})
	}
	return out
}

// cosWbAlertsSection 工作台底部异常摘要区：报警前 5 + 通知最近 3；无数据源/无数据不画。
func (a *App) cosWbAlertsSection(c *ui.Context, s *cosPanel, p *theme.Palette) {
	cur, _ := s.client.tenantInfo()
	if cur == "" || cosAvailHiddenFor(cur, cosSecAlerts) {
		return // 只盛包租户有报警数据源（可用性裁剪）
	}
	a.cosalertsEnsure(s) // 幂等只读 GET（不依赖先点进异常分区）
	st := cosalertsGetState()
	if st.err != "" || st.data == nil {
		return
	}
	var rules []cosAlertRule
	if st.data.Alerts != nil {
		rules = st.data.Alerts.Alerts
	}
	var notes []cosWfNote
	if st.data.Wf != nil {
		notes = cosalertsSortNotes(st.data.Wf.Notifications)
	}
	if len(rules) == 0 && len(notes) == 0 {
		return
	}
	ui.Column(c).FillWidth().Margin(14, 0, 2, 0).Children(func() {
		// 头：如实标注「只读指引」+ 去异常 →
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "异常摘要（只读指引）").FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1)
			jump := ui.ButtonBase(c.Key(s.key("wb-alerts-go"))).Shrink(0).Label("去异常 →")
			jump.Children(func() { ui.Text(c, "去异常 →").FontSize(textXs).TextColor(p.Primary) })
			if jump.Clicked() {
				a.cosEnterSection(s, cosSecAlerts)
			}
		})
		if len(rules) > 0 {
			top, rest := cosWbAlertsTop(rules, 5)
			for _, r := range top {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(cosWbSeverityInk(p, r.Severity))
					ui.Text(c, r.Rule+" "+r.Title).FontSize(textXs).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, fmt.Sprintf("%d 条", r.Count)).FontSize(textXs).TextColor(p.MutedForeground).
						Shrink(0).MaxLines(1)
				})
			}
			if rest > 0 {
				lbl := fmt.Sprintf("查看全部 %d 类报警 →", len(rules))
				more := ui.ButtonBase(c.Key(s.key("wb-alerts-all"))).Shrink(0).Label(lbl)
				more.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
				if more.Clicked() {
					a.cosEnterSection(s, cosSecAlerts)
				}
			}
		}
		if len(notes) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("最近通知（合并同类 %d 条）", len(notes))).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				jump2 := ui.ButtonBase(c.Key(s.key("wb-alerts-notes-go"))).Shrink(0).Label("去异常 →")
				jump2.Children(func() { ui.Text(c, "去异常 →").FontSize(textXs).TextColor(p.Primary) })
				if jump2.Clicked() {
					a.cosEnterSection(s, cosSecAlerts)
				}
			})
			for _, g := range cosWbNotesGrouped(notes) {
				g := g
				ink := p.MutedForeground
				if g.Failed {
					ink = p.Destructive // 失败巡检 = 红
				}
				ti := ""
				if g.N > 1 {
					ti = fmt.Sprintf(" ×%d", g.N)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(ink)
					ui.Text(c, orDash(g.Title)+ti).FontSize(textXs).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, cosalertsTime(g.Latest.At)).FontSize(textXs).TextColor(p.MutedForeground).
						Shrink(0).MaxLines(1)
				})
				// 通知内容（创始人 2026-12-28「通知内容太简单了」）：标题全是
				// 「流程进展 · 履约值班 Agent」，真正说什么在 summary 里
				// （「推进 29（本轮未变 10530）」「已关单 4…」）——补一行如实显示
				// （合并组取最新一条），空不发（不编）。
				if sum := strings.TrimSpace(g.Latest.Summary); sum != "" {
					ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(0, -2, 0, 0).Padding(0, 12, 0, 0).MaxLines(2).Wrap()
				}
			}
		}
	})
}
