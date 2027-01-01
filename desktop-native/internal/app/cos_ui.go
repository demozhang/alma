package app

// COS 分区公共三态行（2026-12-27 阶段一打磨：加载/空态/错误三口径统一）。
// 口径：加载/空态行 = 13号 MutedForeground Padding12；错误行 = 13号 Foreground Padding12。
// 布局不同的行不走这里（如独立窗登录视图的 Margin 错误行、报警列表流的行内空态），各分区自行内联。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// COS 统一工作台专用字号（Orca 审计 G3）：meta 12 / 行标题 13 / 表体 13。
// 不直接改全局 textXs/textSm 或 mgBtn，避免影响 Alma 旧壳与旧页面。
const (
	cosTextMeta  = float32(12)
	cosTextRow   = float32(13)
	cosTextTable = float32(13)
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

// cosEmptyState 统一空态（Orca AutomationListEmptyView 对齐）：居中标题 + 说明 + 可选动作。
// 主列表/独立面板用；紧凑子面板仍可用 cosEmptyLine。
func cosEmptyState(c *ui.Context, p *theme.Palette, title, detail, actionLabel string, onAction func()) {
	ui.Column(c).FillWidth().Padding(28, 16).AlignItems(ui.Center).Justify(ui.Center).Gap(5).Children(func() {
		ui.Text(c, title).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).TextAlign(ui.Center).Wrap()
		if strings.TrimSpace(detail) != "" {
			ui.Text(c, detail).FontSize(textSm).TextColor(p.MutedForeground).TextAlign(ui.Center).Wrap()
		}
		if strings.TrimSpace(actionLabel) != "" && onAction != nil {
			if mgBtn(c.Key("empty-action"), p, btnOpt{V: btnOutlineSm, Sm: true, Label: actionLabel}).Shrink(0).Clicked() {
				onAction()
			}
		}
	})
}

// cosErrLine 错误行：主文案统一走中文人话（cosHumanErrorText），原始错误留在状态/日志/技术详情。
// 有 HTTP 状态 / RFC7807 code / request_id·trace_id 时另起一行可复制的诊断标识（不混进主文案，
// 主文案不露英文技术枚举；标识保留原文并带复制回执）。
func cosErrLine(c *ui.Context, p *theme.Palette, text string) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return
	}
	cosErrLineWithMessage(c, p, cosHumanErrorText(raw), raw)
}

// cosErrLineWithMessage 错误行（主文案可显式指定，如 403 无权限专用中文人话；诊断/技术详情仍取原始错误）。
// 复制回执按原始错误的 hash 分开记录：不同错误行之间不串「已复制」，只有本行点过才显示。
func cosErrLineWithMessage(c *ui.Context, p *theme.Palette, msg, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = cosHumanErrorText(raw)
	}
	ui.Text(c, msg).FontSize(textBody).TextColor(p.Destructive).Padding(10, 12).
		Radius(radiusSm).Background(p.Destructive.Alpha(0.06)).BorderWidth(1, 0, 0, 0).
		BorderColor(p.Destructive.Alpha(0.45)).Wrap()
	// 诊断信息一行：显式 trace_id/request_id 才在正文露「追踪号」；HTTP 状态码/错误码不直接展示
	// （沿用既有守卫：主文案不露 HTTP/英文枚举），用「复制诊断信息」按钮复制（含 HTTP 状态/错误码/追踪号），
	// 原文仍折叠在「查看技术详情」。
	if ref := cosErrRefLine(raw); ref != "" {
		tid := cosHumanTraceID(raw)
		note := "已复制诊断信息:" + cosHumanKeyHash(raw)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Padding(2, 2, 2, 2).Children(func() {
			if tid != "" {
				ui.Text(c, "追踪号 "+tid).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1).Ellipsis("…")
			}
			cosUXCopyButton(c, "err-ref-copy-"+cosHumanKeyHash(raw), p, "复制诊断信息", ref, note, nil)
			if cosUXCopyNote == note {
				ui.Text(c, "已复制").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
			}
		})
	}
	if msg != raw {
		cosHumanTechFoldWithLabel(c, p, "err-"+cosHumanKeyHash(raw), "查看技术详情", raw)
	}
}

// cosStatTile 已迁至 cos_ui_cards.go（共用卡片组件，2026-12-29）：新增副注与可点
// 扩展；本文件只留三态行（加载/空态/错误）。
