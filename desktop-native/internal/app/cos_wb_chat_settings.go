package app

// 统一工作台会话外观设置（Orca NativeChatSettingsButton 对齐）：
// 文字大小（12–28，默认 14 px，与创始人截图中的 Orca 设置一致）、宽度（舒适/宽/全宽）。
// 设置是应用级 UI 状态，落 settings.ui，随窗口/重启保留；只影响会话区与 composer。

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBChatFontDefault = 14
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

// cosWBChatMetaSize 会话里的状态行/工具行等 UI 字号（Orca --text-xs ≈ chat-ui * 12/14）。
func cosWBChatMetaSize(wb *cosWBState) float32 {
	m := float32(cosWBChatFontSize(wb)) * 6 / 7
	if m < 11 {
		m = 11
	}
	if m > 20 {
		m = 20
	}
	return m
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

// cosWBMarkdownOptions 给会话正文一个独立 markdown Options：只改字号/行高，不污染其它页面的 a.md。
func (a *App) cosWBMarkdownOptions(wb *cosWBState) markdown.Options {
	o := a.md
	if a.md.Theme != nil {
		th := *a.md.Theme
		th.FontSize = float32(cosWBChatFontSize(wb))
		th.LineHeight = 1.5 // Orca 默认聊天行高（13px 时 20px）
		o.Theme = &th
	}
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
		popShadow(panel.Width(252).Radius(12).Clip().Background(p.Popover).Border(1, p.Border), p)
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
