package app

// COS 视觉语义层（排队单 Y，2026-12-28，Quorum 信息架构移植的反文字墙工具箱）。
//
// 状态色语义统一（创始人拍板）：绿=已解决/一致/成功、红=错误/异议、橙=警告。
// palette 无绿色字段——沿用仓内先例 cvIndAmber/cvIndRed（chatview_indicators.go，
// 深浅色各自的现成常量函数）加一个 cosIndGreen，不新写死一套 hex。
//
// 大数字字号 20：仓内现成先例（独立窗登录标题 FontSize(20)，cos_native_panel.go），
// 不发明新字阶。

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosSemantic 状态/链接语义色的唯一入口（C-02：值在 theme.Palette.Semantic，
// 页面与共享组件不再散写 hex；对比度由 TestCosSemanticContrastAA 守住）。
func cosSemantic(p *theme.Palette) theme.Semantic {
	if p == nil {
		p = theme.Light()
	}
	return p.Semantic()
}

// cosIndGreen 语义绿（成功/一致/达标）。
func cosIndGreen(p *theme.Palette) ui.Color { return cosSemantic(p).Success }

// cosWarnInk 语义琥珀文字（警告/待改善/过期）。
func cosWarnInk(p *theme.Palette) ui.Color { return cosSemantic(p).Warning }

// cosDangerInk 语义红文字（错误/失败/冲突/危险）。
func cosDangerInk(p *theme.Palette) ui.Color { return cosSemantic(p).Danger }

// cosPrimaryInk 品牌主色「作文字/图标」时的可读版本（深色 #5aa2ff；
// 实心按钮底仍用 p.Primary + p.PrimaryForeground，保证白字对比度）。
func cosPrimaryInk(p *theme.Palette) ui.Color { return cosSemantic(p).Link }

// cosRiskColor 风险/状态级语义色：高/error=红（错误/异议）、中/warn=橙（警告）、
// 低=绿（一致）。未知级灰（不猜）。
func cosRiskColor(p *theme.Palette, r string) ui.Color {
	switch r {
	case "high", "error":
		return cosDangerInk(p)
	case "medium", "warn":
		return cvIndAmber(p)
	case "low":
		return cosIndGreen(p)
	}
	return p.MutedForeground
}

// cosMoatColor 护城河色阶（实测取值：较低/中等/高/很高/最高）：越低越灰、越高越绿。
func cosMoatColor(p *theme.Palette, moat string) ui.Color {
	switch moat {
	case "较低":
		return p.MutedForeground
	case "中等":
		return cvIndAmber(p)
	case "高", "很高", "最高":
		return cosIndGreen(p)
	}
	return p.MutedForeground
}

// cosBar 细进度条（高 4 圆角；底 Muted，填充色参数化）——反文字墙的通用件
// （决策闭环漏斗/六要素/资产网格共用）。ratio 单位是 0-100，越界夹回。
func cosBar(c *ui.Context, p *theme.Palette, ratio float32, col ui.Color) {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 100 {
		ratio = 100
	}
	track := ui.Row(c).FillWidth().Height(4).Radius(2).Background(p.Muted)
	track.Children(func() {
		if ratio > 0 {
			ui.Box(c).WidthPercent(ratio).Height(4).Radius(2).Background(col)
		}
	})
}

// ---- 顶部指标带（Quorum 顶部 AGREEMENT/JUDGE CONF. 指标带的移植）----

// cosTitle 分区/卡片标题档（设计基准 §1 四级阶梯）：textBody 13 × 1.2 ≈ 15.6，
// 与 textBody(13)/textSm(12.5)/textXs(11) 拉开明显档位差——配 FontWeight(600) 用。
const cosTitle = 15.6

// cosMetric 一张指标卡的数据：小标签+大数字+一句环比/备注+可选迷你趋势。
// Delta 空=不显示（无数据不编）；趋势 Trend 空=不画迷你条（无 history 不编）。
type cosMetric struct {
	Label string
	Value string
	Delta string // 一句环比/备注（空=不显示，无数据不编）
	// Directional 只给真环比用：↑↓ + 涨跌语义色；中性备注（false）灰显不误导。
	Directional bool
	Up          bool      // 方向：↑/↓（Directional 时用）
	GoodUp      bool      // 涨是否好事（好涨绿/好跌红/坏涨红/坏跌绿）
	Trend       []float64 // 迷你趋势（空=不画，无 history 不编）
	// OnClick 非 nil = 整卡可点（2026-12-28 创始人「死数据」：数字要能跳去处理）；
	// Hint 是右上角跳转提示小字（「订单监控 ›」等；空=不显示）。
	OnClick func()
	Hint    string
}

// cosMetricStrip 一排指标卡（Wrap 响应式窄窗换行）；OnClick 非 nil 的卡整卡
// 可点（hover 背色 + 右上角跳转提示小字）——创始人 2026-12-28「死数据」：
// 每个数字都是活入口（去订单监控/流程看板）。
func (a *App) cosMetricStrip(c *ui.Context, p *theme.Palette, metrics []cosMetric) {
	if len(metrics) == 0 {
		return
	}
	row := ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(10).Padding(12, 12, 6, 12)
	if cosWBEmbeddedModule {
		row = ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(7).Padding(2, 0, 4, 0)
	}
	row.Children(func() {
		for i, m := range metrics {
			m := m
			i := i
			clickable := m.OnClick != nil
			var card ui.Element
			if clickable {
				card = ui.ButtonBase(c.Key(fmt.Sprintf("cos-metric-%d", i))).MinWidth(180).Grow(1).Basis(0).
					Padding(12).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).AlignItems(ui.Start)
				if card.Hovered() {
					card.Background(rowHover(p))
				}
			} else {
				card = ui.Column(c).MinWidth(180).Grow(1).Basis(0).Padding(12).Radius(radiusMd).
					Border(1, p.Border.Alpha(0.85)).Background(p.Card)
			}
			if cosWBEmbeddedModule {
				card.Radius(0).Border(0, ui.Transparent).Background(ui.Transparent).Padding(7, 6, 7, 2)
				if clickable && card.Hovered() {
					card.Background(rowHover(p))
				}
			}
			card.Children(func() {
				// 统计卡统一纵向三段：标签（muted 小字）→ 大数字 → 次要说明（最多两行），
				// 不再把面包屑/数字/说明挤在同一行。
				ui.Column(c).FillWidth().Children(func() {
					ui.Text(c, m.Label).FontSize(textXs).LineHeight(lhXs).FontWeight(600).
						TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					ui.Text(c, m.Value).FontSize(20).LineHeight(1.2).FontWeight(650).
						TextColor(p.Foreground).Margin(4, 0, 0, 0).MaxLines(1).Ellipsis("…")
					line, col := "—", p.MutedForeground
					if m.Delta != "" {
						if !m.Directional {
							line = m.Delta
						} else {
							arrow := "↓"
							col = cosIndGreen(p)
							if m.Up {
								arrow = "↑"
								if !m.GoodUp {
									col = p.Destructive
								}
							} else if m.GoodUp {
								col = p.Destructive
							}
							line = arrow + " " + m.Delta
						}
					}
					ui.Text(c, line).FontSize(textXs).LineHeight(lhXs).
						TextColor(col).Margin(4, 0, 0, 0).MaxLines(2).Wrap()
					if len(m.Trend) > 1 {
						maxv := 0.0
						for _, v := range m.Trend {
							if v > maxv {
								maxv = v
							}
						}
						if maxv > 0 {
							trend := ui.Row(c).FillWidth().Height(16).AlignItems(ui.End).Gap(2).Margin(6, 0, 0, 0)
							trend.Children(func() {
								for _, v := range m.Trend {
									hh := float32(v / maxv * 16)
									if hh < 1 {
										hh = 1
									}
									ui.Box(c).Width(3).Height(hh).Radius(1).
										Background(p.MutedForeground.Alpha(0.45))
								}
							})
						}
					}
				})
			})
			if clickable && card.Clicked() {
				m.OnClick()
			}
		}
	})
}

// cosMetricDelta 环比一句（无上一期数据返回空，不编）；pct 为百分比变化。
func cosMetricDelta(cur, prev int, pct float64) string {
	if prev == 0 {
		return "" // 上一期 0：环比无意义，不编
	}
	sign := "+"
	if cur < prev {
		sign = ""
	}
	return fmt.Sprintf("%s%d（%s%.1f%%）vs 上期", sign, cur-prev, sign, pct)
}
