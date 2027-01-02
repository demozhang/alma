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

// cosOrcaHeaderFrameW 当前帧 cosOrcaHeader 可用的内容宽（由主壳/右栏模块设置；0 = 用窗口宽）。
// 宽度感知溢出（C-03）靠它判断是否需要收起页签/动作，不靠猜容器布局。
var (
	cosOrcaHeaderFrameW   float32
	cosOrcaHeaderMenuOpen = map[string]bool{}
)

// cosSetHeaderFrameW 设置/恢复当前帧标题带可用宽（返回值用于 defer）。
func cosSetHeaderFrameW(w float32) func() {
	old := cosOrcaHeaderFrameW
	cosOrcaHeaderFrameW = w
	return func() { cosOrcaHeaderFrameW = old }
}

func cosOrcaHeaderAvailW(c *ui.Context) float32 {
	if cosOrcaHeaderFrameW > 0 {
		return cosOrcaHeaderFrameW
	}
	if c != nil {
		if w, _ := c.Size(); w > 0 {
			return w
		}
	}
	return 0
}

func cosOrcaHeaderTextW(c *ui.Context, text string, size float32, weight int) float32 {
	if c == nil || strings.TrimSpace(text) == "" {
		return 0
	}
	w, _ := c.MeasureText(0, ui.Span{Text: text, Size: size, Weight: weight})
	return w
}

// cosOrcaHeaderCompactTabs 窄屏页签降级：当前页签 + 下拉（列全部页签，行高 44）。
func cosOrcaHeaderCompactTabs(c *ui.Context, s *cosPanel, p *theme.Palette, key string, tabs []cosIATab, active string, onTab func(string)) {
	cur := active
	for _, tb := range tabs {
		if tb.id == active {
			cur = tb.label
		}
	}
	if cur == "" && len(tabs) > 0 {
		cur = tabs[0].label
	}
	mk := "hdr-tabs-" + key
	open := cosOrcaHeaderMenuOpen[mk]
	trig := ui.ButtonBase(c.Key(s.key(key+"-tabs-menu"))).Shrink(0).Height(44).Radius(6).Padding(0, 10).
		AlignItems(ui.Center).Gap(4).Label("切换页签").Tooltip("切换页签（当前：" + cur + "）").KeepFocus()
	trig.Border(1, p.Border).Background(p.Background)
	if open || trig.Hovered() {
		trig.Background(p.Muted)
	}
	trig.Children(func() {
		ui.Text(c, cur).FontSize(cosTextMeta).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
		ui.Icon(c, luChevronDown).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
	})
	if trig.Clicked() {
		open = !open
	}
	ui.PopoverBase(c, trig, &open, func(panel ui.Element) {
		panel.Margin(sgMenuGap, 0, 0, 0)
		mgMaterialPanel(panel.Width(224).Clip(), p, mgMatPopover)
		panel.Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				ui.Text(c, "页签").FontSize(cosTextMeta).TextColor(p.MutedForeground).Padding(2, 8, 3, 8)
				for _, tb := range tabs {
					tb := tb
					on := tb.id == active
					row := ui.ButtonBase(c.Key(s.key(key+"-tabs-menu-"+tb.id))).FillWidth().Shrink(0).
						Height(44).Padding(0, 10).Radius(6).AlignItems(ui.Center).Gap(8).Label(tb.label).KeepFocus()
					if on {
						row.Background(p.Muted)
					} else if row.Hovered() {
						row.Background(rowHover(p))
					}
					row.Children(func() {
						fg, fw := p.Foreground, 500
						if on {
							fw = 600
						}
						ui.Text(c, tb.label).FontSize(textSm).FontWeight(fw).TextColor(fg).Grow(1).MinWidth(0).MaxLines(1)
						if on {
							ui.Text(c, "当前").FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0)
						}
					})
					if row.Clicked() && !on && onTab != nil {
						onTab(tb.id)
						open = false
					}
				}
			})
		})
	})
	cosOrcaHeaderMenuOpen[mk] = open
}

// cosOrcaHeaderCompactActions 窄屏动作降级：动作收进「更多操作」菜单（仍由 actions 回调生成，真实可点）。
func cosOrcaHeaderCompactActions(c *ui.Context, s *cosPanel, p *theme.Palette, key string, actions func()) {
	mk := "hdr-acts-" + key
	open := cosOrcaHeaderMenuOpen[mk]
	more := ui.ButtonBase(c.Key(s.key(key+"-actions-menu"))).Shrink(0).Size(44, 44).Radius(7).
		Justify(ui.Center).AlignItems(ui.Center).Label("更多操作").Tooltip("更多操作").KeepFocus()
	if open {
		more.Background(p.Muted)
	} else if more.Hovered() {
		more.Background(rowHover(p))
	}
	more.Children(func() {
		ui.Icon(c, luEllipsis).Size(15, 15).TextColor(p.MutedForeground)
	})
	if more.Clicked() {
		open = !open
	}
	ui.PopoverBase(c, more, &open, func(panel ui.Element) {
		panel.Margin(sgMenuGap, 0, 0, 0)
		mgMaterialPanel(panel.Width(208).Clip(), p, mgMatPopover)
		// 菜单行按触控口径 ≥44 高；点任意动作后自动关闭（mgBtnAfterClick 由 mgBtn 的 OnClick 触发）。
		oldH, oldAfter := mgBtnTouchH, mgBtnAfterClick
		mgBtnTouchH = 44
		mgBtnAfterClick = func() {
			cosOrcaHeaderMenuOpen[mk] = false
			open = false
		}
		defer func() { mgBtnTouchH, mgBtnAfterClick = oldH, oldAfter }()
		panel.Children(func() {
			ui.Column(c).Padding(4).Children(func() {
				ui.Text(c, "操作").FontSize(cosTextMeta).TextColor(p.MutedForeground).Padding(2, 8, 3, 8)
				ui.Column(c).Gap(4).Children(actions)
			})
		})
	})
	cosOrcaHeaderMenuOpen[mk] = open
}

// cosOrcaHeader 统一标题带（Orca RailPageHeader：52px、标题 15px semibold、分段 scope、meta、右侧动作）。
// C-03：宽度感知——页签放不下时降级为「当前页签 + 下拉」（行高 44），动作放不下时收进「更多操作」，窄屏不再裁切。
func cosOrcaHeader(c *ui.Context, s *cosPanel, p *theme.Palette, key, title, meta, backLabel string, onBack func(),
	tabs []cosIATab, active string, onTab func(string), actions func()) {
	embedded := cosWBEmbeddedModule && strings.TrimSpace(backLabel) == ""
	height := float32(52)
	if embedded {
		height = 44
	}
	availW := cosOrcaHeaderAvailW(c)
	titleW := float32(0)
	if !embedded {
		titleW = cosOrcaHeaderTextW(c, title, 15, 600)
	}
	tabsW := float32(0)
	if len(tabs) > 0 {
		tabsW = 4 // p-0.5*2
		for _, tb := range tabs {
			tabsW += cosOrcaHeaderTextW(c, tb.label, cosTextMeta, 500) + 16 + 1
		}
	}
	items := 0
	if backLabel != "" && onBack != nil {
		items++
	}
	if !embedded {
		items++
	}
	if len(tabs) > 0 {
		items++
	}
	if strings.TrimSpace(meta) != "" {
		items++
	}
	if actions != nil {
		items++
	}
	gaps := float32(0)
	if items > 1 {
		gaps = float32(items-1) * 12
	}
	actionReserve := float32(0)
	if actions != nil {
		actionReserve = 140 // 常见两枚文字动作的预算；真宽不足则收起
	}
	requiredWide := 48 + titleW + tabsW + gaps + actionReserve
	compactTabs := len(tabs) > 1 && availW > 0 && requiredWide > availW
	compactActions := actions != nil && availW > 0 && (availW < 400 || compactTabs)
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
		if len(tabs) > 1 && compactTabs {
			cosOrcaHeaderCompactTabs(c, s, p, key, tabs, active, onTab)
		} else if len(tabs) > 0 {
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
			if compactActions {
				cosOrcaHeaderCompactActions(c, s, p, key, actions)
			} else {
				actions()
			}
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

// cosOrcaTone 状态色：全部读统一语义 token（C-02），浅/深色都满足 AA。
func cosOrcaTone(p *theme.Palette, tone string) (fg, bg ui.Color) {
	sem := cosSemantic(p)
	switch tone {
	case "red":
		return sem.PillRed, sem.PillRedBg
	case "amber":
		return sem.PillAmber, sem.PillAmberBg
	case "green":
		return sem.PillGreen, sem.PillGreenBg
	case "blue":
		return sem.PillBlue, sem.PillBlueBg
	default:
		return sem.PillNeutral, sem.PillNeutralBg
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

// cosOrcaSegTabs 二级页签统一 Orca 分段控件（容器圆角 6 + 1px 边；项高 24/圆角 4/12px；
// 激活 = Muted 底 + Foreground 600），与标题带页签同款，替代旧胶囊。
func cosOrcaSegTabs(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix string, tabs []cosIATab, active string, onPick func(string)) {
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(1).Padding(2).Radius(6).Border(1, p.Border).Children(func() {
			for _, tb := range tabs {
				tb := tb
				on := tb.id == active
				b := ui.ButtonBase(c.Key(s.key(keyPrefix+"-tab-"+tb.id))).Shrink(0).Height(24).Radius(4).
					Padding(0, 8).AlignItems(ui.Center).Label(tb.label)
				if on {
					b.Background(p.Muted)
				}
				b.Children(func() {
					fg, fw := p.MutedForeground, 500
					if on {
						fg, fw = p.Foreground, 600
					}
					ui.Text(c, tb.label).FontSize(cosTextMeta).FontWeight(fw).TextColor(fg).MaxLines(1)
				})
				if b.Clicked() && onPick != nil {
					onPick(tb.id)
				}
			}
		})
	})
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
