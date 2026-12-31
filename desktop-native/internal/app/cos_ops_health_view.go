package app

// 调度健康 v2 视觉：与模型用量同一视觉层级（标题 + 摘要 + 圆角卡片 + 状态胶囊）。
// 每个定时任务一行卡片：状态胶囊（正常/失败等）+ 任务名 + 上次运行 +
// 运行/成功/失败统计；有错误时显示红色错误行。说明文字收进小字卡片。
// 数据口径、空态/错误态、技术详情折叠与刷新按钮保持原样，不改接口。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosOpsHealthPanel(c *ui.Context, p *theme.Palette, h *cosOpsHealthResp) {
	if h == nil {
		return
	}
	ui.Text(c, "调度健康").FontSize(cosTitle).FontWeight(600).
		TextColor(p.Foreground).Margin(6, 0, 0, 0)

	okN, failN := 0, 0
	for _, job := range h.Jobs {
		switch cosSysJobStatusLabel(job.LastStatus) {
		case "正常":
			okN++
		case "失败":
			failN++
		}
	}
	meta := fmt.Sprintf("窗口 %d 小时 · 生成于 %s · 任务 %d 个",
		h.WindowHours, cosHumanTimeOrText(h.GeneratedAt), len(h.Jobs))
	if len(h.Jobs) > 0 {
		meta += fmt.Sprintf(" · 正常 %d / 失败 %d", okN, failN)
	}
	ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).
		Margin(2, 0, 0, 0).Wrap()

	if len(h.Jobs) == 0 {
		ui.Column(c).FillWidth().Padding(14, 12).Margin(6, 0, 0, 0).Radius(radiusMd).
			Border(1, p.Border.Alpha(0.85)).Background(p.Card).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "窗口内暂无定时任务运行记录。").FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).TextAlign(ui.Center).Wrap()
		})
	} else {
		for _, job := range h.Jobs {
			cosOpsHealthJobCard(c, p, job)
		}
	}

	var notes []string
	for _, n := range h.Notes {
		if txt := cosHumanDataText(n); txt != "" && txt != "暂无" && cosHumanHasHan(txt) {
			notes = append(notes, txt)
		}
	}
	if len(notes) > 0 {
		ui.Column(c).FillWidth().Padding(8, 10).Margin(6, 0, 0, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.18)).Children(func() {
			for _, txt := range notes {
				ui.Text(c, "说明："+txt).FontSize(textXs).LineHeight(lhXs).
					TextColor(p.MutedForeground).Wrap()
			}
		})
	}
}

func cosOpsHealthJobCard(c *ui.Context, p *theme.Palette, job cosOpsHealthJob) {
	label := strings.TrimSpace(job.Label)
	if label == "" {
		label = "定时任务"
	}
	status := cosSysJobStatusLabel(job.LastStatus)
	ui.Column(c).FillWidth().Padding(10, 12).Margin(6, 0, 0, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Gap(3).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			cosStatusPill(c, p, status)
			ui.Text(c, label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, "上次运行："+cosHumanTimeOrText(job.LastRunAt)).FontSize(textXs).
				TextColor(p.MutedForeground).Shrink(0).MaxWidthPercent(60).MaxLines(1).Ellipsis("…")
		})
		ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("运行 %d 次", job.Runs24h)).FontSize(textXs).
				FontWeight(600).TextColor(p.Foreground).MaxLines(1)
			ui.Text(c, fmt.Sprintf("成功 %d", job.OK24h)).FontSize(textXs).
				TextColor(p.MutedForeground).MaxLines(1)
			failInk := p.MutedForeground
			if job.Failed24h > 0 {
				failInk = p.Destructive
			}
			ui.Text(c, fmt.Sprintf("失败 %d", job.Failed24h)).FontSize(textXs).
				TextColor(failInk).MaxLines(1)
		})
		if strings.TrimSpace(job.LastError) != "" {
			ui.Text(c, "错误："+cosHumanErrorText(job.LastError)).FontSize(textXs).
				TextColor(p.Destructive).Margin(2, 0, 0, 0).Padding(6, 8).
				Radius(radiusSm).Background(p.Destructive.Alpha(0.06)).Wrap()
		}
	})
}
