package app

// COS 分区公共三态行（2026-12-27 阶段一打磨：加载/空态/错误三口径统一）。
// 口径：加载/空态行 = 13号 MutedForeground Padding12；错误行 = 13号 Foreground Padding12。
// 布局不同的行不走这里（如独立窗登录视图的 Margin 错误行、报警列表流的行内空态），各分区自行内联。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosLoadingLine 加载骨架位（设计基准 §3：不用内容中间的转圈/文本行）：
// 三条渐变占位条模拟内容轮廓，加载完自然被真内容替换。
func cosLoadingLine(c *ui.Context, p *theme.Palette) {
	col := ui.Column(c).FillWidth().Padding(14)
	col.Children(func() {
		for _, w := range []float32{56, 38, 72, 30} {
			track := ui.Row(c).FillWidth().Height(10).Radius(6).Background(p.Muted.Alpha(0.55)).Margin(0, 0, 9, 0)
			track.Children(func() {
				ui.Box(c).WidthPercent(w).Height(10).Radius(6).Background(p.MutedForeground.Alpha(0.12))
			})
		}
	})
}

// cosEmptyLine 空态行：文案由各分区原样传入（本函数不改字）；
// Wrap 保底——长文案（学习/决策账空态）不截断。
func cosEmptyLine(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(textBody).TextColor(p.MutedForeground).Padding(14).Wrap()
}

// cosErrLine 错误行：主文案统一走中文人话（cosHumanErrorText），原始错误留在状态/日志/技术详情。
func cosErrLine(c *ui.Context, p *theme.Palette, text string) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return
	}
	msg := cosHumanErrorText(raw)
	ui.Text(c, msg).FontSize(textBody).TextColor(p.Destructive).Padding(10, 12).
		Radius(radiusSm).Background(p.Destructive.Alpha(0.06)).BorderWidth(1, 0, 0, 0).
		BorderColor(p.Destructive.Alpha(0.45)).Wrap()
	if msg != raw {
		cosHumanTechFoldWithLabel(c, p, "err-"+cosHumanKeyHash(raw), "查看技术详情", raw)
	}
}

// cosStatTile 统一统计小卡（标签 muted 小字在上、数值加粗在下），用于统计块/阶段网格。
func cosStatTile(c *ui.Context, p *theme.Palette, label, value string, accent ui.Color) {
	valCol := p.Foreground
	if accent != (ui.Color{}) {
		valCol = accent
	}
	ui.Column(c).MinWidth(108).Padding(8, 10).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.8)).Background(p.Card).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		ui.Text(c, value).FontSize(textSm).FontWeight(600).TextColor(valCol).MaxLines(1)
	})
}
