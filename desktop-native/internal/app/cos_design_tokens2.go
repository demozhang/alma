package app

// 第二批设计基座（2027-01-01）：
//   - Fluent 2：语义字阶 + 4px 间距阶梯（只取语义，不借 Windows 直角/亚克力）；
//   - IBM Carbon：数据表两档密度（紧凑 32 / 标准 40），表头与行同高；
//   - Linear：安静 chrome（未选中项降权、去掉常驻图标底块）；
//   - Raycast：命令/动作旁的键帽提示（不替代可点按钮）。
//
// 密度复用现有「界面密度」设置（ui.density）：compact → 32，comfortable/spacious → 40。
// 这样不新增偏好项，也不会出现两个互相打架的密度开关。

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 语义字阶（CSS px）：caption/label/body/title/display。
const (
	cosTypeCaption float32 = 11
	cosTypeLabel   float32 = 12
	cosTypeBody    float32 = 13
	cosTypeTitle   float32 = 15
	cosTypeDisplay float32 = 20
)

// 4px 间距阶梯（CSS px）。
const (
	cosSpace1 float32 = 4
	cosSpace2 float32 = 8
	cosSpace3 float32 = 12
	cosSpace4 float32 = 16
	cosSpace6 float32 = 24
)

// 数据表两档行高（Carbon：紧凑 32 / 标准 40）。
const (
	cosTableRowCompact  float32 = 32
	cosTableRowStandard float32 = 40
)

// cosTableCompact 当前是否紧凑档：沿用既有界面密度设置，compact 为紧凑，其余为标准。
func cosTableCompact() bool {
	d, _ := polDensity.Load().(string)
	return d == "compact"
}

// cosTableRowH 数据表行最小高度（紧凑 32 / 标准 40）。
func cosTableRowH() float32 {
	if cosTableCompact() {
		return cosTableRowCompact
	}
	return cosTableRowStandard
}

// cosTableHeadH 表头高度：与行同高（Carbon 表头与行同高）。
func cosTableHeadH() float32 {
	return cosTableRowH()
}

// cosTablePadY 表格行上下内边距：紧凑 4、标准 6；单行行高由 cosTableRowH 兜底。
func cosTablePadY() float32 {
	if cosTableCompact() {
		return cosSpace1
	}
	return 6
}

// cosCardPadY 数据卡片（车辆/排布/计费）上下内边距：紧凑 8、标准 12，落在 4px 阶梯。
func cosCardPadY() float32 {
	if cosTableCompact() {
		return cosSpace2
	}
	return cosSpace3
}

// cosCardGap 数据卡片之间的垂直间距：紧凑 4、标准 8。
func cosCardGap() float32 {
	if cosTableCompact() {
		return cosSpace1
	}
	return cosSpace2
}

// cosKeycap 小型键帽（Raycast：动作旁直接标快捷键；只是提示，按钮本身仍可点）。
func cosKeycap(c *ui.Context, p *theme.Palette, label string) ui.Element {
	return ui.Text(c, label).Font(theme.FontMono).FontSize(10).LineHeight(1.2).
		FontWeight(500).TextColor(p.MutedForeground).Padding(1, 4).Radius(4).
		Background(p.Muted.Alpha(0.7)).Border(1, p.Border.Alpha(0.55)).Shrink(0).MaxLines(1)
}

// cosKeycapHint 键帽 + 语义说明（命令面板底部用）。
func cosKeycapHint(c *ui.Context, p *theme.Palette, key, label string) ui.Element {
	return ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(cosSpace1).Children(func() {
		cosKeycap(c, p, key)
		ui.Text(c, label).FontSize(cosTypeCaption).TextColor(p.MutedForeground).MaxLines(1)
	})
}

// cosNavTitleStyle Linear 安静导航：未选中标题降权（500 + 稍柔和前景），选中保持 600 前景。
func cosNavTitleStyle(p *theme.Palette, active bool) (ui.Color, int) {
	if active {
		return p.Foreground, 600
	}
	return p.Foreground.Alpha(0.86), 500
}

// cosNavActiveBorder 选中行边框：比常规描边更柔和（Structure should be felt not seen）。
func cosNavActiveBorder(p *theme.Palette) ui.Color {
	return p.Border.Alpha(0.55)
}

// cosNavIconTile 侧栏图标：未选中不再铺常驻底块；选中才给很淡的主色底与主色图标。
func cosNavIconTile(c *ui.Context, p *theme.Palette, icon *ui.SVG, active bool) ui.Element {
	tile := ui.Column(c).Width(32).Height(32).Radius(8).Shrink(0).AlignItems(ui.Center).Justify(ui.Center)
	fg := p.MutedForeground
	if active {
		tile.Background(p.Primary.Alpha(0.10))
		fg = p.Primary
	}
	return tile.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(fg)
	})
}

// cosOpsAlertShortcutTab 数字键 1..4 对应的报警分类（数量为 0 的类不可切，与点击一致）。
func cosOpsAlertShortcutTab(key ui.Key, execN, idleN, delayN, unloadN int) string {
	switch key {
	case ui.Key1:
		if execN > 0 {
			return cosOpsAlertTabExecuting
		}
	case ui.Key2:
		if idleN > 0 {
			return cosOpsAlertTabOnlineIdle
		}
	case ui.Key3:
		if delayN > 0 {
			return cosOpsAlertTabDelay
		}
	case ui.Key4:
		if unloadN > 0 {
			return cosOpsAlertTabUnload
		}
	}
	return ""
}

// cosOpsAlertShortcutHint KPI 卡上显示的键位（与 cosOpsAlertShortcutTab 同序）；不可切时为空。
func cosOpsAlertShortcutHint(tab string, count int) string {
	if count <= 0 {
		return ""
	}
	switch tab {
	case cosOpsAlertTabExecuting:
		return "1"
	case cosOpsAlertTabOnlineIdle:
		return "2"
	case cosOpsAlertTabDelay:
		return "3"
	case cosOpsAlertTabUnload:
		return "4"
	}
	return ""
}
