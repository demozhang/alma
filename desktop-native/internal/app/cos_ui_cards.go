package app

// COS 共用卡片组件（2026-12-29 界面/内容优化收尾，创始人多轮截图反馈）：
// 指标 tile / 分区卡片 / 指标行 / 中文状态徽标 / 进度条——各页复用同一套视觉惯用法。
// 视觉沿用现有先例（radiusSm/Md、p.Card 底、textXs/Sm、语义色 cosIndGreen/cvIndAmber/
// p.Destructive），不新发明字阶与色板。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosTileOpts cosStatTile 可选参数：Sub=副注（空不画）；OnClick 非 nil → 整卡可点
// （hover 背色 + 点击跳转；Key 给有状态按钮定位用）。
type cosTileOpts struct {
	Sub     string
	OnClick func()
	Key     string
}

// cosStatTile 指标 tile：标题（xs muted）→ 值（sm 600，趋势色 accent；空色=默认）→
// 副注（xs muted，可选）。首版只有标题+值（cos_ui.go），本次加副注与可点扩展，
// 老调用方（5 参数）不动也编译。
func cosStatTile(c *ui.Context, p *theme.Palette, label, value string, accent ui.Color, opts ...cosTileOpts) {
	var o cosTileOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	valCol := p.Foreground
	if accent != (ui.Color{}) {
		valCol = accent
	}
	body := func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		ui.Text(c, value).FontSize(textSm).FontWeight(600).TextColor(valCol).MaxLines(1).Ellipsis("…")
		if strings.TrimSpace(o.Sub) != "" {
			ui.Text(c, o.Sub).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		}
	}
	if o.OnClick != nil {
		b := ui.ButtonBase(c.Key(o.Key)).MinWidth(108).Padding(8, 10).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).AlignItems(ui.Start)
		if b.Hovered() {
			b.Background(rowHover(p))
		}
		b.Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(body)
		})
		if b.Clicked() {
			o.OnClick()
		}
		return
	}
	ui.Column(c).MinWidth(108).Padding(8, 10).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.8)).Background(p.Card).Gap(2).Children(body)
}

// cosSectionCard 分区卡片：标题行（sm 600）+ 右侧操作区（可选，nil 不画）+ 内容；
// 同 cosBriefCard 惯用法（radiusMd、Card 底、Border 0.85），多一个标题/操作行。
func cosSectionCard(c *ui.Context, p *theme.Palette, title string, actions func(), children func()) {
	var card ui.Element
	if cosWBEmbeddedModule {
		card = ui.Column(c).FillWidth().Padding(4, 0, 7, 0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.45))
		card.Margin(0, 0, 8, 0)
	} else {
		card = ui.Column(c).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).Padding(12)
		card.Margin(0, 0, 10, 0)
	}
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if actions != nil {
				actions()
			}
		})
		children()
	})
}

// cosMetricRow 指标行：标签（左，xs muted，可截断）+ 值（右，sm 600，色 ink；空色=默认）。
func cosMetricRow(c *ui.Context, p *theme.Palette, label, value string, ink ui.Color) {
	if ink == (ui.Color{}) {
		ink = p.Foreground
	}
	ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		ui.Text(c, value).FontSize(textSm).FontWeight(600).TextColor(ink).Shrink(0).MaxLines(1)
	})
}

// cosStatusPillInk 中文状态徽标语义色（纯函数，测试靶）：
// 达标/正常/成功/已解决/一致 → 绿；未达标/需改善/卡点/警告 → 琥珀；
// 失败/错误/异常 → 红；其余（无目标/缺/未知…）→ 灰（不猜）。
func cosStatusPillInk(p *theme.Palette, status string) ui.Color {
	switch status {
	case "达标", "正常", "成功", "已解决", "一致":
		return cosIndGreen(p)
	case "未达标", "需改善", "卡点", "警告":
		return cvIndAmber(p)
	case "失败", "错误", "异常":
		return p.Destructive
	}
	return p.MutedForeground
}

// cosStatusPill 中文状态徽标：语义色文字 + 同色淡底 + 同色淡描边（比裸 g2Badge 更
// 像一个「徽标」，空串不画）。
func cosStatusPill(c *ui.Context, p *theme.Palette, status string) {
	if strings.TrimSpace(status) == "" {
		return
	}
	ink := cosStatusPillInk(p, status)
	g2Badge(c, status, ink, ink.Alpha(0.08), ink.Alpha(0.35))
}

// cosProgressBar 带轨道进度条（6 高圆角；ratio 单位 0-100，越界夹回）。
func cosProgressBar(c *ui.Context, p *theme.Palette, ratio float32, ink ui.Color) {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 100 {
		ratio = 100
	}
	track := ui.Row(c).FillWidth().Height(6).Radius(3).Background(p.MutedForeground.Alpha(0.12))
	track.Children(func() {
		if ratio > 0 {
			ui.Box(c).WidthPercent(ratio).Height(6).Radius(3).Background(ink)
		}
	})
}

// g2Badge 上游 0.4.31xx 期间从 settings_g2_widgets.go 删除的徽标小件（无替代），
// COS 45 个页面仍引用它：按原实现迁到本文件继续供 COS 使用，避免动 152 个调用点。
func g2Badge(c *ui.Context, label string, fg, bg, border ui.Color) ui.Element {
	b := ui.Row(c).Padding(sgStep2, sgStep6).Radius(radiusMd).AlignItems(ui.Center).Gap(sgStep4).Shrink(0).Border(1, border)
	if bg != (ui.Color{}) {
		b.Background(bg)
	}
	return b.Children(func() {
		ui.Text(c, label).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(fg).MaxLines(1)
	})
}
