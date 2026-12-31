package app

// 模型用量 v2 视觉：指标卡网格 + 当前路由胶囊 + 按天/按用途×模型两张表。
// 视觉沿用仓内现成惯用法：cosMetricStrip / cosStatTile 的圆角细边框与
// 灰标签+大数字，cosOrcaPill 的用途胶囊，cosSectionCard 类的表格卡片。
// 所有列宽合计在常见内容宽度内，窄窗用弹性列/截断/Wrap，不横向溢出。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosUsageTileSpec struct {
	label, value, unit, sub string
	accent                  ui.Color
}

// cosUsageTile 指标卡：灰色小标签 → 大数字 + 小单位 → 次要说明（最多两行）。
func cosUsageTile(c *ui.Context, p *theme.Palette, t cosUsageTileSpec) {
	valCol := p.Foreground
	if t.accent != (ui.Color{}) {
		valCol = t.accent
	}
	ui.Column(c).MinWidth(180).Grow(1).Basis(0).Padding(12).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Gap(2).Children(func() {
		ui.Text(c, t.label).FontSize(textXs).LineHeight(lhXs).FontWeight(600).
			TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		ui.Row(c).AlignItems(ui.Baseline).Gap(3).Margin(3, 0, 0, 0).Children(func() {
			ui.Text(c, t.value).FontSize(20).LineHeight(1.2).FontWeight(650).TextColor(valCol).
				Shrink(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if t.unit != "" {
				ui.Text(c, t.unit).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
					Shrink(0).MaxLines(1)
			}
		})
		if strings.TrimSpace(t.sub) != "" {
			ui.Text(c, t.sub).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
				Margin(3, 0, 0, 0).MaxLines(2).Wrap()
		}
	})
}

func cosUsageTileRow(c *ui.Context, p *theme.Palette, tiles []cosUsageTileSpec) {
	if len(tiles) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(8).Margin(6, 0, 0, 0).Children(func() {
		for _, t := range tiles {
			cosUsageTile(c, p, t)
		}
	})
}

func cosUsageCallsTile(agg cosUsageDayRow) cosUsageTileSpec {
	t := cosUsageTileSpec{label: "总调用次数", value: cosUsageNumText(agg.calls), sub: "近 7 天合计"}
	if agg.calls.ok {
		t.unit = "次"
	}
	return t
}

func cosUsageEstimateTile(agg cosUsageDayRow) cosUsageTileSpec {
	t := cosUsageTileSpec{label: "估算 / 未知（历史）调用"}
	if !agg.estimated.ok && !agg.unknown.ok {
		t.value = "—"
		t.sub = "当前服务未提供该项统计"
		return t
	}
	t.value = cosUsageNumText(agg.estimated) + " / " + cosUsageNumText(agg.unknown)
	t.unit = "次"
	switch {
	case agg.estimated.ok && agg.unknown.ok:
		t.sub = "估算 " + cosUsageCountText(agg.estimated, "次") + " · 未知 " + cosUsageCountText(agg.unknown, "次")
	case agg.estimated.ok:
		t.sub = "估算 " + cosUsageCountText(agg.estimated, "次") + " · 未知 —"
	default:
		t.sub = "估算 — · 未知 " + cosUsageCountText(agg.unknown, "次")
	}
	return t
}

func cosUsageLatencyTile(agg cosUsageDayRow) cosUsageTileSpec {
	t := cosUsageTileSpec{
		label: "平均延迟",
		value: cosUsageAvgValueText(agg.latencyAvg),
		sub:   "延迟调用 " + cosUsageCountText(agg.latencyCalls, "次"),
	}
	if agg.latencyAvg.ok {
		t.unit = "毫秒"
	}
	return t
}

func cosUsageTokenTile(agg cosUsageDayRow) cosUsageTileSpec {
	t := cosUsageTileSpec{
		label: "Token 用量",
		value: cosUsageNumText(agg.total),
		sub:   "输入 " + cosUsageNumText(agg.prompt) + " · 输出 " + cosUsageNumText(agg.completion),
	}
	if agg.total.ok {
		t.unit = "Token"
	}
	return t
}

func cosUsageTodayTile(v cosUsageView) cosUsageTileSpec {
	t := cosUsageTileSpec{label: "今日已用", value: cosUsageNumText(v.usedToday)}
	if v.usedToday.ok {
		t.unit = "Token"
	}
	budget := "日预算 —"
	if v.budget.ok {
		if v.budget.n <= 0 {
			budget = "日预算 不限"
		} else {
			budget = fmt.Sprintf("日预算 %d Token", v.budget.n)
		}
	}
	if v.today != "" {
		t.sub = v.today + " · " + budget
	} else {
		t.sub = budget
	}
	return t
}

func cosModelUsagePurposeTone(purpose string) string {
	switch strings.ToLower(strings.TrimSpace(purpose)) {
	case "chat", "dialog":
		return "blue"
	case "chat_deep":
		return "amber"
	case "agent":
		return "green"
	}
	return ""
}

func cosUsageRoutingBar(c *ui.Context, p *theme.Palette, routes []cosUsageRouteRow) {
	if len(routes) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, "当前路由").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).
			Shrink(0).MaxLines(1)
		for _, r := range routes {
			text := r.purpose + " → " + r.model
			if r.maxOutput.ok {
				text += fmt.Sprintf("（最大输出 %d Token）", r.maxOutput.n)
			}
			ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 8).
				Radius(999).Border(1, p.Border.Alpha(0.55)).Background(p.Muted.Alpha(0.22)).
				MaxWidthPercent(100).Shrink(1).MaxLines(1).Ellipsis("…")
		}
	})
}

func cosUsageTableShell(c *ui.Context, p *theme.Palette, title, meta string, children func()) {
	ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			if meta != "" {
				ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		children()
	})
}

func cosUsageTableHead(c *ui.Context, p *theme.Palette, children func()) {
	ui.Row(c).FillWidth().Padding(6, 12).AlignItems(ui.Center).Gap(6).
		Background(p.Muted.Alpha(0.25)).BorderWidth(1, 0, 1, 0).
		BorderColor(p.Border.Alpha(0.45)).Children(children)
}

func cosUsageTableH(c *ui.Context, p *theme.Palette, text string) ui.Element {
	return ui.Text(c, text).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
}

func cosUsageDayTable(c *ui.Context, p *theme.Palette, days []cosUsageDayRow) {
	cosUsageTableShell(c, p, "按天", fmt.Sprintf("%d 天", len(days)), func() {
		cosUsageTableHead(c, p, func() {
			cosUsageTableH(c, p, "日期").Shrink(0).Width(88)
			cosUsageTableH(c, p, "调用").Shrink(0).Width(52).TextAlign(ui.End)
			cosUsageTableH(c, p, "估算").Shrink(0).Width(52).TextAlign(ui.End)
			cosUsageTableH(c, p, "未知（历史）").Shrink(0).Width(78).TextAlign(ui.End)
			cosUsageTableH(c, p, "Token 用量").Grow(1).MinWidth(0)
			cosUsageTableH(c, p, "延迟（调用 / 平均）").Shrink(0).Width(150).TextAlign(ui.End)
		})
		for i, d := range days {
			d := d
			row := ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(6)
			if i < len(days)-1 {
				row = row.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35))
			}
			row.Children(func() {
				day := strings.TrimSpace(d.day)
				if day == "" {
					day = "日期未提供"
				}
				ui.Text(c, day).FontSize(textSm).TextColor(p.Foreground).Shrink(0).Width(88).MaxLines(1)
				ui.Text(c, cosUsageNumText(d.calls)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
				ui.Text(c, cosUsageNumText(d.estimated)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
				ui.Text(c, cosUsageNumText(d.unknown)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(78).TextAlign(ui.End).MaxLines(1)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, "合计 "+cosUsageNumText(d.total)).FontSize(textSm).FontWeight(600).
						TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
					ui.Text(c, "输入 "+cosUsageNumText(d.prompt)+" · 输出 "+cosUsageNumText(d.completion)).
						FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
				})
				ui.Column(c).Shrink(0).Width(150).AlignItems(ui.End).Children(func() {
					ui.Text(c, cosUsageAvgText(d.latencyAvg)).FontSize(textSm).FontWeight(600).
						TextColor(p.Foreground).TextAlign(ui.End).MaxLines(1).Ellipsis("…")
					ui.Text(c, "调用 "+cosUsageCountText(d.latencyCalls, "次")).FontSize(textXs).
						TextColor(p.MutedForeground).TextAlign(ui.End).MaxLines(1).Ellipsis("…")
				})
			})
		}
	})
}

func cosUsageByTable(c *ui.Context, p *theme.Palette, rows []cosUsageByRow, max int) {
	cosUsageTableShell(c, p, "按用途 × 模型", fmt.Sprintf("%d 项", len(rows)), func() {
		cosUsageTableHead(c, p, func() {
			cosUsageTableH(c, p, "用途").Shrink(0).Width(76)
			cosUsageTableH(c, p, "模型").Grow(1).MinWidth(0)
			cosUsageTableH(c, p, "调用").Shrink(0).Width(52).TextAlign(ui.End)
			cosUsageTableH(c, p, "估算").Shrink(0).Width(52).TextAlign(ui.End)
			cosUsageTableH(c, p, "Token 用量").Grow(1).MinWidth(0)
			cosUsageTableH(c, p, "延迟（调用 / 平均）").Shrink(0).Width(150).TextAlign(ui.End)
		})
		if len(rows) == 0 {
			ui.Text(c, "暂无用途明细。").FontSize(textXs).TextColor(p.MutedForeground).
				Padding(10, 12).Wrap()
			return
		}
		shown := rows
		if max > 0 && len(shown) > max {
			shown = shown[:max]
		}
		for _, r := range shown {
			r := r
			ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(6).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35)).Children(func() {
				ui.Row(c).Shrink(0).Width(76).AlignItems(ui.Center).Children(func() {
					cosOrcaPill(c, p, cosModelUsagePurposeLabel(r.purpose), cosModelUsagePurposeTone(r.purpose))
				})
				ui.Text(c, cosModelUsageModelLabel(r.model)).FontSize(textSm).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, cosUsageNumText(r.calls)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
				ui.Text(c, cosUsageNumText(r.estimated)).FontSize(textSm).TextColor(p.Foreground).
					Shrink(0).Width(52).TextAlign(ui.End).MaxLines(1)
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, "合计 "+cosUsageNumText(r.total)).FontSize(textSm).FontWeight(600).
						TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
					ui.Text(c, "输入 "+cosUsageNumText(r.prompt)+" · 输出 "+cosUsageNumText(r.completion)).
						FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
				})
				ui.Column(c).Shrink(0).Width(150).AlignItems(ui.End).Children(func() {
					ui.Text(c, cosUsageAvgText(r.latencyAvg)).FontSize(textSm).FontWeight(600).
						TextColor(p.Foreground).TextAlign(ui.End).MaxLines(1).Ellipsis("…")
					ui.Text(c, "调用 "+cosUsageCountText(r.latencyCalls, "次")).FontSize(textXs).
						TextColor(p.MutedForeground).TextAlign(ui.End).MaxLines(1).Ellipsis("…")
				})
			})
		}
		if len(rows) > len(shown) {
			ui.Text(c, fmt.Sprintf("其余 %d 项见下方技术详情。", len(rows)-len(shown))).
				FontSize(textXs).TextColor(p.MutedForeground).Padding(8, 12).Wrap()
		}
	})
}

// cosModelUsagePanel 渲染「模型用量（近 7 天）」：新版结构化响应走指标卡+
// 两张表；更早的旧响应（没有 days 数组等）退回旧的通用中文摘要。
func cosModelUsagePanel(c *ui.Context, p *theme.Palette, usage map[string]any, max int) {
	v, structured := cosUsageViewOf(usage)
	if !structured {
		ui.Text(c, "模型用量（近 7 天）：").FontSize(textXs).FontWeight(600).
			TextColor(p.Foreground).Margin(6, 0, 0, 0)
		lines := cosModelUsageLegacyLines(usage, max)
		if len(lines) == 0 {
			lines = []string{"近 7 天暂无模型调用记录。"}
		}
		for _, line := range lines {
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
		return
	}
	data := v.summary()
	ui.Text(c, "模型用量（近 7 天）").FontSize(cosTitle).FontWeight(600).
		TextColor(p.Foreground).Margin(6, 0, 0, 0)

	if len(data.days) == 0 {
		ui.Column(c).FillWidth().Padding(18, 16).Margin(8, 0, 0, 0).Radius(radiusMd).
			Border(1, p.Border.Alpha(0.85)).Background(p.Card).AlignItems(ui.Center).Gap(3).Children(func() {
			ui.Text(c, "近 7 天暂无模型调用记录。").FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).TextAlign(ui.Center).Wrap()
			ui.Text(c, "有调用后这里会显示指标卡、按天和按用途×模型明细。").FontSize(textXs).
				TextColor(p.MutedForeground).TextAlign(ui.Center).Wrap()
		})
		cosUsageTileRow(c, p, []cosUsageTileSpec{cosUsageTodayTile(data.view)})
		ui.Text(c, "口径：估算=上游没给用量按字符估算；未知=历史行（未记录是否估算）；平均延迟仅统计有效调用。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		cosUsageRoutingBar(c, p, data.view.routing)
		return
	}

	cosUsageTileRow(c, p, []cosUsageTileSpec{
		cosUsageCallsTile(data.agg),
		cosUsageEstimateTile(data.agg),
		cosUsageLatencyTile(data.agg),
		cosUsageTokenTile(data.agg),
		cosUsageTodayTile(data.view),
	})
	ui.Text(c, "口径：估算=上游没给用量按字符估算；未知=历史行（未记录是否估算）；平均延迟仅统计有效调用。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
	if data.missingNew {
		ui.Text(c, "当前服务未提供估算或延迟统计，缺失项以「—」表示。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	cosUsageRoutingBar(c, p, data.view.routing)
	cosUsageDayTable(c, p, data.days)
	cosUsageByTable(c, p, data.byRows, max)
}
