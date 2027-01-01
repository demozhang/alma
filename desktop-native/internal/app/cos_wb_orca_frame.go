package app

// Orca 对齐的统一 rail 页面框架（2026-12-30 二次返工）
//
// 对照 Orca 源码（/tmp/orca-src/src/renderer/src/components/rail-page/RailPage.tsx、
// task-page/ListBands.tsx、automations/AutomationsPageFrame.tsx）：
//   所有 rail 页面统一为 flush 页面（不套圆角大卡片、不做每页自己的「一句话/建议」横幅）：
//     标题带（52px：标题 + 分段 tabs + 右侧动作/刷新）
//     工具栏带（搜索 / 真实筛选 chips）
//     可选提示带（数据计数/错误，一行）
//     通栏列表（表头 + 行，行间细线）；点行进入同区域的详情页（标题带出现「← 返回」），
//     不再列表+右侧详情并排，不再三栏 master-detail。
// 颜色只用主题 token（或深色可读的少数状态色），浅色/深色一致。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBEmbeddedModule 当前是否在右栏模块里画 RailPage 内容（由 cosWBRightTabsPanel 设置）。
// 嵌入态：顶部 tab 胶囊已显示模块名，52px 页标题带改为 44px、不再重复标题；详情页（有 backLabel）保持。
var cosWBEmbeddedModule bool

// cosOrcaHeader 统一标题带（Orca RailPageHeader：52px、标题 15px semibold、分段 scope、meta、右侧动作）。
func cosOrcaHeader(c *ui.Context, s *cosPanel, p *theme.Palette, key, title, meta, backLabel string, onBack func(),
	tabs []cosIATab, active string, onTab func(string), actions func()) {
	embedded := cosWBEmbeddedModule && strings.TrimSpace(backLabel) == ""
	height := float32(52)
	if embedded {
		height = 44
	}
	ui.Row(c).FillWidth().Height(height).Shrink(0).Padding(0, 24).AlignItems(ui.Center).Gap(12).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if backLabel != "" && onBack != nil {
			if mgBtn(c.Key(s.key(key+"-back")), p, btnOpt{V: btnGhost, Sm: true, Label: backLabel}).Shrink(0).Clicked() {
				onBack()
			}
		}
		if !embedded {
			ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
		}
		if len(tabs) > 0 {
			// Orca TaskPageSourceBar：rounded-md border border-border p-0.5 的分段控件，激活项用主题底。
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(1).Padding(2).Radius(6).
				Border(1, p.Border).Children(func() {
				for _, tb := range tabs {
					tb := tb
					on := tb.id == active
					b := ui.ButtonBase(c.Key(s.key(key+"-tab-"+tb.id))).Shrink(0).Height(24).Radius(4).
						Padding(0, 8).AlignItems(ui.Center).Label(tb.label)
					if on {
						b.Background(p.Muted)
					}
					b.Children(func() {
						fg := p.MutedForeground
						fw := 500
						if on {
							fg, fw = p.Foreground, 600
						}
						ui.Text(c, tb.label).FontSize(cosTextMeta).FontWeight(fw).TextColor(fg).MaxLines(1)
					})
					if b.Clicked() && onTab != nil {
						onTab(tb.id)
					}
				}
			})
		}
		if strings.TrimSpace(meta) != "" {
			ui.Text(c, meta).FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		} else {
			ui.Row(c).Grow(1).MinWidth(0)
		}
		if actions != nil {
			actions()
		}
	})
}

// cosOrcaToolbar 统一工具栏带（Orca RailPageToolbar：42px 高、左视图 right=工具/搜索、底边 hairline）。
func cosOrcaToolbar(c *ui.Context, p *theme.Palette, start, end func()) {
	ui.Row(c).FillWidth().Height(42).Shrink(0).Padding(0, 24).AlignItems(ui.Stretch).Gap(12).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		if start != nil {
			ui.ScrollHorizontal(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).Height(42).AlignItems(ui.Center).Gap(18).Children(start)
			})
		} else {
			ui.Row(c).Grow(1).MinWidth(0)
		}
		if end != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(end)
		}
	})
}

// cosOrcaViewTab 工具栏左侧的下划线视图/筛选（Orca ToggleGroup underline：text-xs、激活底部 2px 前景线）。
func cosOrcaViewTab(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, active bool, onPick func()) {
	b := ui.ButtonBase(c.Key(s.key("orcatab-"+key))).Shrink(0).Height(42).Padding(0, 0).
		AlignItems(ui.Center).Label(label).BorderWidth(0, 0, 2, 0)
	if active {
		b.BorderColor(p.Foreground)
	} else {
		b.BorderColor(p.Border.Alpha(0))
	}
	b.Children(func() {
		fg, fw := p.MutedForeground, 500
		if active {
			fg, fw = p.Foreground, 600
		}
		ui.Text(c, label).FontSize(cosTextMeta).FontWeight(fw).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() && onPick != nil {
		onPick()
	}
}

// cosOrcaNotice 可选提示带（计数/错误说明，一行，非「一句话」总结横幅）。
func cosOrcaNotice(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).AlignItems(ui.Center).Gap(6).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35)).Children(func() {
		ui.Text(c, text).FontSize(cosTextMeta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
	})
}

// cosOrcaListHead 统一表头行（与行同宽同 gutter，表头高度跟随数据表密度：紧凑 32 / 标准 40）。
func cosOrcaListHead(c *ui.Context, p *theme.Palette, body func()) {
	ui.Row(c).FillWidth().Shrink(0).Height(cosTableHeadH()).Padding(0, 24).AlignItems(ui.Center).Gap(8).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.55)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(body)
	})
}

// cosOrcaRow 统一列表行容器（整行可点，hover/选中用主题 token；行高跟随数据表密度）。
func cosOrcaRow(c *ui.Context, key string, p *theme.Palette, selected bool, label string, onClick func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).FillWidth().Shrink(0).MinHeight(cosTableRowH()).Padding(cosTablePadY(), 24).
		AlignItems(ui.Center).Label(label)
	if selected {
		b.Background(p.Muted.Alpha(0.55))
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	if b.Clicked() && onClick != nil {
		onClick()
	}
	return b
}

// cosOrcaTone 状态色：浅色/深色都返回可读的前景/背景（不再把浅奶油底写死在深色上）。
func cosOrcaTone(p *theme.Palette, tone string) (fg, bg ui.Color) {
	if p != nil && p.Dark {
		switch tone {
		case "red":
			return ui.Hex("#ffb4a8"), ui.Hex("#4a2420")
		case "amber":
			return ui.Hex("#f4cf7a"), ui.Hex("#443819")
		case "green":
			return ui.Hex("#8fd9ae"), ui.Hex("#1f3b2b")
		case "blue":
			return ui.Hex("#a8c3f7"), ui.Hex("#24344f")
		default:
			return p.MutedForeground, p.Muted.Alpha(0.65)
		}
	}
	switch tone {
	case "red":
		return ui.Hex("#b42318"), ui.Hex("#fde8e6")
	case "amber":
		return ui.Hex("#805500"), ui.Hex("#fff4d6")
	case "green":
		return ui.Hex("#1c7c4a"), ui.Hex("#e7f6ed")
	case "blue":
		return ui.Hex("#355ba5"), ui.Hex("#eef3ff")
	default:
		return ui.Hex("#5f5f66"), ui.Hex("#f2f1ed")
	}
}

// cosOrcaPill 状态/规则 pill（统一尺寸与主题适配）。
func cosOrcaPill(c *ui.Context, p *theme.Palette, text, tone string) ui.Element {
	fg, bg := cosOrcaTone(p, tone)
	return ui.Text(c, text).FontSize(10.5).FontWeight(600).TextColor(fg).Padding(1, 5).Radius(4).
		Background(bg).Shrink(0).MaxLines(1)
}

// cosOrcaChip 统一筛选 chip（激活=实心，未激活=细边）。
func cosOrcaChip(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, active bool, onPick func()) {
	v := btnOutlineSm
	if active {
		v = btnPrimary
	}
	if mgBtn(c.Key(s.key(key)), p, btnOpt{V: v, Sm: true, Label: label}).Shrink(0).Clicked() {
		if onPick != nil {
			onPick()
		}
	}
}

// cosOrcaSearchInput 统一搜索框（工具栏里用；真实绑定既有 state 字段）。
func cosOrcaSearchInput(c *ui.Context, s *cosPanel, p *theme.Palette, key string, value *string, placeholder string) ui.Element {
	return ui.TextInput(c.Key(s.key(key)), value).Grow(1).MinWidth(160).Height(30).Radius(6).
		Background(p.Background).Border(1, p.Input).Padding(0, 10).Placeholder(placeholder)
}

// cosWBOrcaSt 各 rail 页的详情页状态（Orca：列表页点行 → 详情页；返回回列表，不同时显示右详情栏）。
type cosWBOrcaState struct {
	tenant       string
	ordersDetail bool
	// 次要筛选默认收进「筛选」按钮（Orca：次要动作收进下拉/弹层，不把整行输入框铺在列表上）。
	ordersFiltersOpen bool
	invFiltersOpen    bool
}

var cosWBOrcaSt cosWBOrcaState

func cosWBOrcaSyncTenant(s *cosPanel) {
	cur := ""
	if s != nil && s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	if cosWBOrcaSt.tenant != cur {
		cosWBOrcaSt.tenant = cur
		cosWBOrcaSt.ordersDetail = false
		cosWBOrcaSt.ordersFiltersOpen = false
		cosWBOrcaSt.invFiltersOpen = false
	}
}

// cosWBOrcaSelect 工具栏下拉选择器（Orca 式：选项多时用一个带当前值的下拉代替一排横排 tab，
// 窄右栏（720–900）不再把选项挤出可视区）。current 为当前显示值，build 里用 m.Item(...).Radio/Chosen。
func cosWBOrcaSelect(c *ui.Context, p *theme.Palette, label string, build func(m *ui.Menu)) {
	ui.PopoverMenuButton(c, label, build).Shrink(0).Height(28).Radius(6).Padding(0, 10).
		Border(1, p.Input).Background(p.Background)
}
