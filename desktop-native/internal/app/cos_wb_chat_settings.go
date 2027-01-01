package app

// 统一工作台会话外观设置（Orca NativeChatSettingsButton 对齐）：
// 文字大小（12–28，源码默认 13px；截图中的 14px 是用户自己调过的值）、宽度（舒适/宽/全宽）。
// 设置是应用级 UI 状态，落 settings.ui，随窗口/重启保留；只影响会话区与 composer。

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	// Orca 源码 native-chat-appearance-settings.ts：默认 13px（不是截图中用户调过的 14px）。
	cosWBChatFontDefault = 13
	cosWBChatFontMin     = 12
	cosWBChatFontMax     = 28

	cosWBChatWidthComfortable = "comfortable"
	cosWBChatWidthWide        = "wide"
	cosWBChatWidthFull        = "full"

	cosWBChatFontSettingKey  = "cosWorkbenchChatFontSize"
	cosWBChatWidthSettingKey = "cosWorkbenchChatWidth"
)

var cosICMinus = lucide(`<path d="M5 12h14"/>`)

func cosWBChatFontSize(wb *cosWBState) int {
	fs := cosWBChatFontDefault
	if wb != nil && wb.chatFontSize != 0 {
		fs = wb.chatFontSize
	}
	if fs < cosWBChatFontMin {
		fs = cosWBChatFontMin
	}
	if fs > cosWBChatFontMax {
		fs = cosWBChatFontMax
	}
	return fs
}

// cosWBChatUISize Orca --chat-ui-size：默认字号时固定 14px，其它字号夹到 12–20。
// UI 标签、图标、间距按 14px 的三分之一为 4px。
func cosWBChatUISize(wb *cosWBState) float32 {
	fs := cosWBChatFontSize(wb)
	if fs == cosWBChatFontDefault {
		return 14
	}
	if fs < 12 {
		return 12
	}
	if fs > 20 {
		return 20
	}
	return float32(fs)
}

// cosWBChatMetaSize 会话里的时间/计数等次要字号（Orca --text-xs：
// min(chat-font-size, chat-ui-size * 12 / 14)）。
func cosWBChatMetaSize(wb *cosWBState) float32 {
	fs := float32(cosWBChatFontSize(wb))
	m := cosWBChatUISize(wb) * 12 / 14
	if m > fs {
		m = fs
	}
	return m
}

// cosWBChatLineHeight Orca 默认正文行高：round(fontSize * 20 / 13) 像素，再换成倍数。
// 13px → 20px（1.538），14px → 22px（1.571）。
func cosWBChatLineHeight(wb *cosWBState) float32 {
	fs := float32(cosWBChatFontSize(wb))
	px := float32(math.Round(float64(fs) * 20 / 13))
	if px < fs {
		px = fs
	}
	return px / fs
}

func cosWBChatWidth(wb *cosWBState) string {
	if wb == nil {
		return cosWBChatWidthComfortable
	}
	switch wb.chatWidth {
	case cosWBChatWidthComfortable, cosWBChatWidthWide, cosWBChatWidthFull:
		return wb.chatWidth
	}
	return cosWBChatWidthComfortable
}

func cosWBChatWidthLabel(id string) string {
	switch id {
	case cosWBChatWidthWide:
		return "宽"
	case cosWBChatWidthFull:
		return "全宽"
	}
	return "舒适"
}

// cosWBChatMaxWidth Orca：comfortable = 46rem(736), wide = 60rem(960), full = 100%。
func cosWBChatMaxWidth(wb *cosWBState) float32 {
	switch cosWBChatWidth(wb) {
	case cosWBChatWidthWide:
		return 960
	case cosWBChatWidthFull:
		return 100000
	}
	return 736
}

func cosWBChatFontStep(wb *cosWBState, delta int) {
	if wb == nil {
		return
	}
	fs := cosWBChatFontSize(wb) + delta
	if fs < cosWBChatFontMin {
		fs = cosWBChatFontMin
	}
	if fs > cosWBChatFontMax {
		fs = cosWBChatFontMax
	}
	wb.chatFontSize = fs
}

func cosWBChatFontReset(wb *cosWBState) {
	if wb != nil {
		wb.chatFontSize = cosWBChatFontDefault
	}
}

// cosWBSaveChatAppearanceUI 持久化会话字号/宽度到 settings.ui（与右栏宽度同一机制）。
func cosWBSaveChatAppearanceUI(a *App, wb *cosWBState) {
	if a == nil || wb == nil {
		return
	}
	if a.settingsTree == nil && a.launchTree == nil {
		return // 单元测试/未加载设置时不写
	}
	a.sbSaveUI(map[string]any{
		cosWBChatFontSettingKey:  float64(cosWBChatFontSize(wb)),
		cosWBChatWidthSettingKey: cosWBChatWidth(wb),
	})
}

// cosWBLoadChatAppearanceFromUI 应用设置加载/广播时恢复会话字号与宽度。
func cosWBLoadChatAppearanceFromUI(tree map[string]any) {
	u, _ := tree["ui"].(map[string]any)
	if u == nil {
		return
	}
	wb := cosWBGet()
	if v, ok := u[cosWBChatFontSettingKey].(float64); ok {
		fs := int(v + 0.5)
		if fs < cosWBChatFontMin {
			fs = cosWBChatFontMin
		}
		if fs > cosWBChatFontMax {
			fs = cosWBChatFontMax
		}
		wb.chatFontSize = fs
	}
	if v, ok := u[cosWBChatWidthSettingKey].(string); ok {
		switch v {
		case cosWBChatWidthComfortable, cosWBChatWidthWide, cosWBChatWidthFull:
			wb.chatWidth = v
		}
	}
}

// cosWBMarkdownOptions 给会话正文一个独立 markdown Options（助手正文）：只改字号/行高/
// 标题/代码/表格/粗体，不污染其它页面的 a.md。来源 Orca native-chat-markdown.css 与
// NativeChatMarkdown.tsx：h1 1.2857em、h2 1.1429em、h3 1.0714em；行内代码 0.9em、
// 代码块行高 1.625；表格 0.9286em；助手回复 strong 700（用户消息 600）。
func (a *App) cosWBMarkdownOptions(wb *cosWBState) markdown.Options {
	return a.cosWBMarkdownOptionsFor(wb, true)
}

func (a *App) cosWBMarkdownOptionsFor(wb *cosWBState, agent bool) markdown.Options {
	o := a.md
	fs := float32(cosWBChatFontSize(wb))
	// COS 会话代码块单独走 cosWBCodeBlock（对齐 Orca NativeChatCodeBlock），
	// 不改 a.md，Alma 其它聊天页仍用原来的 w5CodeBlock。
	o.CodeBlock = a.cosWBCodeBlockFor(fs)
	if a.md.Theme != nil {
		th := *a.md.Theme
		uiSize := cosWBChatUISize(wb)
		th.FontSize = fs
		th.LineHeight = cosWBChatLineHeight(wb)
		th.CodeSize = 0.9
		th.CodeLineHeight = 1.625
		// 代码块由 cosWBCodeBlock 按 Orca px-3 / pt-0.5 / pb-3 自己排版，Body 的
		// CodeBlockPadding 置 0，避免再叠一层内边距。
		th.CodeBlockPadding = 0
		th.TableFontSize = 0.9285714286
		th.Headings[0].Size = 1.2857142857
		th.Headings[1].Size = 1.1428571429
		th.Headings[2].Size = 1.0714285714
		// Orca HEADING_SPACING：mt-5 / mb-2.5，随 UI 字号（默认 14 → 20/10px）。
		for i := 0; i < 3; i++ {
			th.Headings[i].Top = (uiSize * 10 / 7) / fs
			th.Headings[i].Bottom = (uiSize * 5 / 7) / fs
		}
		th.StrongWeight = 600
		if agent {
			th.StrongWeight = 700
		}
		// Orca comment-markdown document 块间距与造型：
		//   p my-2（8px）、ul/ol my-2 space-y-1（4px）、table/code my-3（12px）、
		//   blockquote my-3 border-s-2 ps-3 text-muted-foreground、
		//   表格圆角细边 + 表头 muted/60 + 单元格 px-2 py-1.5、
		//   行内代码圆角 4、padding 1px 4px、0.9em、前景 6%（深色 10%）透明底。
		th.BlockSpacing = 8 / fs
		th.FigureSpacing = 12 / fs
		th.ItemSpacing = 4 / fs
		th.ListItemPadding = 2 / fs
		th.QuoteBarWidth = 2
		th.QuotePadding = 12 / fs
		th.QuoteText = th.Muted
		th.TableCellPadding = [2]float32{8 / fs, 6 / fs}
		// Orca table：min-w-full 铺满列宽（fill），圆角边框（mygo fill 分支已配 radius+clip）。
		th.TableFill, th.TableFit, th.TableNoFrame = true, false, false
		codeSize := fs * th.CodeSize
		th.CodePadding = [2]float32{4 / codeSize, 1 / codeSize}
		th.CodeRadius = 4
		th.Code = th.Text
		wash := float32(0.06)
		if a.mdDark {
			wash = 0.10
		}
		if p := a.mdPal; p != nil {
			th.CodeBackground = p.Foreground.Alpha(wash)
			th.TableBorder = p.Border.Alpha(0.5)
			th.TableHeader = p.Muted.Alpha(0.6)
			th.QuoteBar = p.Border.Alpha(0.7)
		} else {
			th.CodeBackground = th.Text.Alpha(wash)
			th.TableBorder = th.Muted.Alpha(0.4)
			th.TableHeader = th.Text.Alpha(0.05)
			th.QuoteBar = th.Muted.Alpha(0.4)
		}
		o.Theme = &th
	}
	return o
}

// cosWBMarkdownOptionsPalette 在会话正文里注入现有 Mermaid 渲染器（messages_md_ext 的
// msgMermaidBlock，复用主应用已验证的渲染）。只在非流式终态调用：流式期间仍按原文本，
// 既对齐 Orca「延迟到非流式再渲染」，也不让每帧增量的代码块反复起渲染。
func (a *App) cosWBMarkdownOptionsPalette(wb *cosWBState, agent bool, p *theme.Palette) markdown.Options {
	o := a.cosWBMarkdownOptionsFor(wb, agent)
	code := map[string]func(c *ui.Context, b *markdown.CodeBlockView){}
	for k, v := range a.md.Code {
		code[k] = v
	}
	code["mermaid"] = a.msgMermaidBlock(p != nil && p.Dark)
	o.Code = code
	return o
}

// cosWBChatSettingsButton 会话标题带右侧的齿轮：打开 Orca 同款字号/宽度菜单。
func (a *App) cosWBChatSettingsButton(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil {
		return
	}
	open := wb.chatSettingsOpen
	gear := ghostIcon{w: 26, radius: 6, icon: 14, fg: p.MutedForeground, hoverBg: rowHover(p)}.
		build(c.Key(s.key("wb-chat-settings")), p, cosSectionIcon(cosSecSettings), "聊天设置")
	if gear.Clicked() {
		open = !open
	}
	ui.PopoverBase(c, gear, &open, func(panel ui.Element) {
		panel.Margin(sgMenuGap, 0, 0, 0)
		mgMaterialPanel(panel.Width(252).Clip(), p, mgMatPopover)
		panel.Children(func() {
			ui.Column(c).Padding(5).Children(func() {
				fs := cosWBChatFontSize(wb)
				ui.Row(c).FillWidth().Padding(3, 8, 4, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "文字大小").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1)
					ui.Text(c, fmt.Sprintf("%d px", fs)).FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
				})
				item := func(key, label string, icon *ui.SVG, disabled bool, onClick func()) {
					b := ui.ButtonBase(c.Key(s.key("wb-chat-"+key))).FillWidth().Shrink(0).Height(30).
						Padding(0, 8).Radius(6).AlignItems(ui.Center).Gap(8).Label(label)
					if disabled {
						b.Disabled(true).Opacity(0.38)
					} else if b.Hovered() {
						b.Background(rowHover(p))
					}
					b.Children(func() {
						if icon != nil {
							ui.Icon(c, icon).Size(14, 14).TextColor(p.MutedForeground).Shrink(0)
						}
						ui.Text(c, label).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0)
					})
					if b.Clicked() && !disabled && onClick != nil {
						onClick()
						cosWBSaveChatAppearanceUI(a, wb)
					}
				}
				item("font-inc", "增大字体大小", cosICPlus, fs >= cosWBChatFontMax, func() { cosWBChatFontStep(wb, 1) })
				item("font-dec", "减小字体大小", cosICMinus, fs <= cosWBChatFontMin, func() { cosWBChatFontStep(wb, -1) })
				item("font-reset", "重置", luRotateCcw, fs == cosWBChatFontDefault, func() { cosWBChatFontReset(wb) })
				ui.Text(c, "仅影响聊天区字号").FontSize(textXs).TextColor(p.MutedForeground).Padding(1, 8, 4, 8)
				ui.Box(c).FillWidth().Height(1).Background(p.Border.Alpha(0.6)).Margin(4, 0, 4, 0)
				ui.Text(c, "宽度").FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 8, 3, 8)
				for _, id := range []string{cosWBChatWidthComfortable, cosWBChatWidthWide, cosWBChatWidthFull} {
					id := id
					on := cosWBChatWidth(wb) == id
					label := cosWBChatWidthLabel(id)
					b := ui.ButtonBase(c.Key(s.key("wb-chat-width-"+id))).FillWidth().Shrink(0).Height(30).
						Padding(0, 8).Radius(6).AlignItems(ui.Center).Gap(6).Label(label)
					if b.Hovered() {
						b.Background(rowHover(p))
					}
					b.Children(func() {
						if on {
							ui.Text(c, "●").FontSize(11).TextColor(p.Foreground).Width(14)
						} else {
							ui.Box(c).Width(14)
						}
						fw := 400
						if on {
							fw = 600
						}
						ui.Text(c, label).FontSize(textSm).FontWeight(fw).TextColor(p.Foreground).Grow(1).MinWidth(0)
					})
					if b.Clicked() {
						wb.chatWidth = id
						cosWBSaveChatAppearanceUI(a, wb)
					}
				}
			})
		})
	})
	wb.chatSettingsOpen = open
}
