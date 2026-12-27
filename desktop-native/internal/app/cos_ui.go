package app

// COS 分区公共三态行（2026-12-27 阶段一打磨：加载/空态/错误三口径统一）。
// 口径：加载/空态行 = 13号 MutedForeground Padding12；错误行 = 13号 Foreground Padding12。
// 布局不同的行不走这里（如独立窗登录视图的 Margin 错误行、报警列表流的行内空态），各分区自行内联。

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosLoadingLine 加载行：分区数据未到位时的占位。
func cosLoadingLine(c *ui.Context, p *theme.Palette) {
	ui.Text(c, "加载中…").FontSize(textBody).TextColor(p.MutedForeground).Padding(12)
}

// cosEmptyLine 空态行：文案由各分区原样传入（本函数不改字）；
// Wrap 保底——长文案（学习/决策账空态）不截断。
func cosEmptyLine(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(textBody).TextColor(p.MutedForeground).Padding(12).Wrap()
}

// cosErrLine 错误行：错误原文前台色展示（如实示错，不吞原因）。
func cosErrLine(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(textBody).TextColor(p.Foreground).Padding(12)
}
